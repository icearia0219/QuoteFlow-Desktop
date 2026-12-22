package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/textproto"
	"slices"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/mailbox"
)

// Preview carries no raw Message-ID to the browser. Sign the derived envelope,
// the decoded original text, and the actor's preview trace. An operator may edit
// the inquiry, but may not turn that edit into an attributed original.
type mailSourceReceipt struct {
	Original   string   `json:"original"`
	References []string `json:"references,omitempty"`
	Proof      string   `json:"proof"`
}

var mailPreviewKey = []byte(authToken(32))

func mailProof(who Member, trace string, preview MailPreview) string {
	h := hmac.New(sha256.New, mailPreviewKey)
	_ = json.NewEncoder(h).Encode([]any{who.TeamID, who.ID, trace, preview.Sender, preview.ExternalID, preview.SentAt, preview.Subject, preview.Text, preview.References})
	return hex.EncodeToString(h.Sum(nil))
}

func (s mailSourceReceipt) valid(in messageCommand, who Member) bool {
	if !traceKeyRE.MatchString(in.PreviewID) || len(s.Original) > maxMailText || len(s.References) > 24 {
		return false
	}
	v := MailPreview{Sender: in.Sender, ExternalID: in.ExternalID, SentAt: in.SentAt, Subject: in.Subject, Text: s.Original, References: s.References}
	return hmac.Equal([]byte(s.Proof), []byte(mailProof(who, in.PreviewID, v)))
}

// One-way aliases for inbound and outbound IDs share the original buyer's
// address namespace. Do not compare subjects or trust a header to pick an
// account, sender, customer, recipient, or quote.
func mailExternalID(sender, mid string) string {
	digest := sha256.Sum256([]byte(strings.ToLower(sender) + "\x00" + mid))
	return "eml:" + hex.EncodeToString(digest[:])
}

func mailReferences(h textproto.MIMEHeader, sender string) []string {
	var result []string
	for _, header := range []string{"In-Reply-To", "References"} {
		values := h.Values(header)
		if len(values) != 1 || len(values[0]) > 16384 {
			continue
		}
		parts := strings.Fields(values[0])
		if len(parts) == 0 || (header == "In-Reply-To" && len(parts) != 1) || slices.ContainsFunc(parts, func(s string) bool { return !mailbox.ValidReplyID(s) }) {
			continue
		}
		for i := len(parts) - 1; i >= 0 && len(result) < 24; i-- {
			key := mailExternalID(sender, parts[i])
			if !slices.Contains(result, key) {
				result = append(result, key)
			}
		}
	}
	return result
}

// Only the channel store holds these fields. The shared workspace and model
// context contain the operator-reviewed inquiry instead of quoted history.
type mailEvidence struct {
	MessageID    string   `json:",omitempty"`
	References   []string `json:",omitempty"`
	Outgoing     string   `json:",omitempty"`
	Trimmed      bool     `json:",omitempty"`
	Original     string   `json:",omitempty"`
	ArchiveGroup string   `json:",omitempty"`
}

func (w *Workspace) saveMailSource(m *inboxMessage, original string, refs []string, mid string, keep bool) {
	if w.channels.Mail == nil {
		w.channels.Mail = map[string]mailEvidence{}
	}
	e := mailEvidence{References: refs, Trimmed: m.Text != original}
	if m.Connected && mailbox.ValidReplyID(mid) && m.ExternalID == mailExternalID(m.Sender, mid) {
		e.MessageID = mid
	}
	if e.Trimmed && keep {
		e.Original = original
	}
	w.channels.Mail[m.ID] = e
}

// An archive contains only the read-only transcript. Give each original
// mailbox a new, unrelated grouping ID and remove the SMTP reply header.
func (w *Workspace) archivedMail() map[string]mailEvidence {
	if len(w.channels.Mail) == 0 {
		return nil
	}
	out := map[string]mailEvidence{}
	groups := map[string]string{}
	for _, m := range w.Messages {
		e, ok := w.channels.Mail[m.ID]
		if !ok || m.Channel != "email" {
			continue
		}
		bucket := "eml"
		if e.ArchiveGroup != "" {
			bucket = "older:" + e.ArchiveGroup
		}
		if m.Connected {
			binding := w.channels.Bindings[m.ID]
			if binding == "" {
				continue
			}
			bucket = "bound:" + binding
		}
		if groups[bucket] == "" {
			groups[bucket] = id("archive-")
		}
		e.ArchiveGroup = groups[bucket]
		e.MessageID = ""
		if m.Status != "replied" || (m.Connected && m.Delivery != "accepted" && m.Delivery != "verified") {
			e.Outgoing = ""
		}
		out[m.ID] = e
	}
	return out
}

type mailThreadView struct {
	IDs      []string `json:"ids"`
	Original string   `json:"original,omitempty"`
	Trimmed  bool     `json:"trimmed,omitempty"`
	Restored bool     `json:"restored,omitempty"`
}

func readMailThread(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	w, err := readWorkspace(c, scope(c).store)
	if err != nil {
		fail(c, errors.New("暂时无法读取邮件往来"))
		return
	}
	m := w.inboxByID(c.Query("id"))
	if m == nil || m.Channel != "email" {
		fail(c, stale)
		return
	}
	c.JSON(200, w.mailThread(m))
}

func (w *Workspace) mailThread(m *inboxMessage) mailThreadView {
	meta, ok := w.channels.Mail[m.ID]
	out := mailThreadView{IDs: []string{m.ID}, Original: meta.Original, Trimmed: meta.Trimmed, Restored: meta.ArchiveGroup != ""}
	if !ok || !validMailbox(m.Sender) || m.Channel != "email" || m.Status == "archived" {
		return out
	}
	binding := w.channels.Bindings[m.ID]
	if m.Connected && binding == "" {
		return out
	}
	// Index first so a child assigned before its parent can be reconstructed
	// later. Never use an unconfirmed send as a thread parent.
	index := map[string]string{}
	selected := map[string]*inboxMessage{}
	positions := map[string]int{}
	for i := range w.Messages {
		row := &w.Messages[i]
		evidence, known := w.channels.Mail[row.ID]
		if !known || row.Channel != "email" || row.Status == "archived" || row.CustomerID != m.CustomerID || !strings.EqualFold(row.Sender, m.Sender) || row.Connected != m.Connected ||
			w.channels.Bindings[row.ID] != binding || evidence.ArchiveGroup != meta.ArchiveGroup {
			continue
		}
		selected[row.ID] = row
		positions[row.ID] = i
		if strings.HasPrefix(row.ExternalID, "eml:") {
			index[row.ExternalID] = row.ID
		}
		if evidence.Outgoing != "" && row.Status == "replied" && (row.Delivery == "accepted" || row.Delivery == "verified" || meta.ArchiveGroup != "") {
			index[evidence.Outgoing] = row.ID
		}
	}
	links := map[string][]string{}
	for row := range selected {
		for _, ref := range w.channels.Mail[row].References {
			if parent := index[ref]; parent != "" && parent != row {
				links[row] = append(links[row], parent)
				links[parent] = append(links[parent], row)
				break
			}
		}
	}
	seen := map[string]bool{m.ID: true}
	for i := 0; i < len(out.IDs); i++ {
		for _, next := range links[out.IDs[i]] {
			if !seen[next] {
				seen[next] = true
				out.IDs = append(out.IDs, next)
			}
		}
	}
	at := func(row *inboxMessage) string {
		if row.SentAt != "" {
			return row.SentAt
		}
		return row.CreatedAt
	}
	sort.Slice(out.IDs, func(i, j int) bool {
		a, b := selected[out.IDs[i]], selected[out.IDs[j]]
		if at(a) == at(b) {
			return positions[a.ID] > positions[b.ID]
		}
		return at(a) < at(b)
	})
	return out
}
