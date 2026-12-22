package main

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

// A decision stores references, never a duplicate of a customer's conversation.
// Unreviewed candidates are derived from inbound messages, not model output.
type preference struct {
	ID         string `json:"id"`
	CustomerID string `json:"customerId"`
	Status     string `json:"status"`
	Label      string `json:"label,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	Revision   int    `json:"revision"`
	UpdatedBy  string `json:"updatedBy,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	ActorID    string `json:"actorId,omitempty"`
	// A manually linked example is evidence only. MessageID remains the
	// scope of an actual customer request and never changes on linking.
	LinkID       string `json:"linkId,omitempty"`
	LinkRevision int    `json:"linkRevision,omitempty"`
	LinkedBy     string `json:"linkedBy,omitempty"`
	LinkedAt     string `json:"linkedAt,omitempty"`
	// Inclusive date, using the workspace's business timezone. A replacement
	// can restore one prior decision by ID, never a copied customer message.
	ExpiresOn  string `json:"expiresOn,omitempty"`
	ReplacedID string `json:"replacedId,omitempty"`
}

type preferenceView struct {
	preference
	Source   string            `json:"source,omitempty"`
	Scope    string            `json:"scope"`
	CanOnce  bool              `json:"canOnce"`
	Conflict string            `json:"conflict,omitempty"`
	Origin   *preferenceOrigin `json:"origin,omitempty"`
	Prior    *preferenceView   `json:"prior,omitempty"`
}

type preferenceCommand struct {
	Action         string `json:"action"`
	ID             string `json:"id"`
	CustomerID     string `json:"customerId"`
	Revision       int    `json:"revision"`
	Label          string `json:"label"`
	LinkRevision   int    `json:"linkRevision"`
	SourceID       string `json:"sourceId"`
	SourceRevision int    `json:"sourceRevision"`
	Confirm        bool   `json:"confirm"`
	Days           int    `json:"days"`
}

func canEditPreference(who Member) bool {
	return who.Role == "admin" || who.Role == "sales" || who.Role == "demo"
}

func mountPreferences(api *gin.RouterGroup) {
	mountCustomers(api)
	api.GET("/preferences", func(c *gin.Context) {
		sc := scope(c)
		w, err := readWorkspace(c, sc.store)
		if err != nil {
			fail(c, errors.New("暂时无法读取客户偏好"))
			return
		}
		customer, ok := w.customer(c.Query("customerId"))
		if !ok {
			fail(c, stale)
			return
		}
		items := w.listPreferences(customer)
		for i := range items {
			w.describeDecision(customer, &items[i])
		}
		c.JSON(http.StatusOK, gin.H{"items": items, "canEdit": canEditPreference(sc.actor), "choices": preferenceChoices})
	})
	api.POST("/preferences", func(c *gin.Context) {
		sc := scope(c)
		if !canEditPreference(sc.actor) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "当前成员仅可查看客户偏好"})
			return
		}
		var in preferenceCommand
		if !commandJSON(c, &in) {
			return
		}
		err := writeWorkspace(c, sc.store, func(w *Workspace) error {
			if err := w.changePreference(in, sc.actor, record(c)); err != nil {
				return err
			}
			w.chats.Revision++
			return nil
		})
		if err != nil {
			fail(c, err)
			return
		}
		sc.store.wakeChat()
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
}

// A changed contact must not acquire an old contact's habits. The boundary
// stops older inbound messages from being re-proposed under the new identity.
func (w *Workspace) invalidateContactPreferences(old, next domain.Customer) {
	if old.Name == next.Name && old.Contact == next.Contact && old.Phone == next.Phone &&
		strings.EqualFold(old.Email, next.Email) && slices.Equal(old.Contacts, next.Contacts) {
		return
	}
	w.preferences = slices.DeleteFunc(w.preferences, func(p preference) bool {
		return p.CustomerID == old.ID && (old.Name != next.Name || p.MessageID != "")
	})
	for _, m := range w.Messages {
		if m.CustomerID == old.ID {
			w.preferences = append(w.preferences, preference{CustomerID: old.ID, Status: "boundary", MessageID: m.ID})
			break
		}
	}
}

var teamMailbox = regexp.MustCompile("公共|共用|公用|共享|通用")

// A shared or unmatched email address is never a verified individual. For
// non-email sources a customer assignment is scoped to the same channel.
// When multiple contacts could have used one link, only manual company-wide
// preferences are eligible.
func (w *Workspace) preferenceScope(customer domain.Customer, m *inboxMessage) string {
	if m == nil || m.CustomerID != customer.ID || m.Status == "archived" {
		return ""
	}
	switch m.Channel {
	case "email":
		if !validMailbox(m.Sender) {
			return ""
		}
		owner, count := "", 0
		for _, c := range w.Customers {
			if strings.EqualFold(c.Email, m.Sender) {
				owner, count = c.ID, count+1
			}
			for _, person := range c.Contacts {
				if strings.EqualFold(person.Email, m.Sender) {
					if teamMailbox.MatchString(person.Role) || person.Name == "" {
						return ""
					}
					owner, count = c.ID, count+1
				}
			}
		}
		if owner != customer.ID || count != 1 {
			return ""
		}
		return "邮箱 · " + strings.ToLower(m.Sender)
	case "web":
		room := w.chats.find(m.RoomID)
		if m.RoomID == "" || room == nil || room.CustomerID != customer.ID || len(customer.Contacts) > 0 {
			return ""
		}
		// An invite identifies one conversation, not every visitor from the
		// same company. Never match a different link on the customer alone.
		return "web:" + room.ID
	case wechatLabChannel:
		if !w.Demo {
			return ""
		}
		return "微信模拟 · " + m.Sender
	case "wechat", "phone", "other":
		if len(customer.Contacts) > 0 || m.Sender == "" {
			return ""
		}
		return map[string]string{"wechat": "微信", "phone": "电话", "other": "其他"}[m.Channel] + " · " + m.Sender
	}
	return ""
}

const accountScope = "该客户全部会话"

func (w *Workspace) preferenceDetail(customer domain.Customer, p preference) (preferenceView, bool) {
	view := preferenceView{preference: p, Scope: accountScope}
	if p.MessageID == "" {
		return view, true
	}
	m := w.inboxByID(p.MessageID)
	view.Scope = w.preferenceScope(customer, m)
	if view.Scope == "" || (p.Status == "temporary" && m.Status != "open") {
		return preferenceView{}, false
	}
	view.Source = m.Text
	return view, true
}

func (w *Workspace) listPreferences(customer domain.Customer) []preferenceView {
	var items []preferenceView
	pending := []preferenceView{}
	decided := make(map[string]bool)
	confirmed := make(map[string]preference)
	today := day(0)
	boundary := ""
	for _, p := range w.preferences {
		if p.CustomerID != customer.ID {
			continue
		}
		decided[p.ID] = true
		if p.Status == "boundary" {
			boundary = p.MessageID
		}
		if (p.Status != "confirmed" && p.Status != "temporary") || !p.activeOn(today) {
			continue
		}
		v, ok := w.preferenceDetail(customer, p)
		if !ok {
			continue
		}
		if p.Status == "confirmed" {
			confirmed[v.Scope+"|"+preferenceKind(p.Label)] = p
		}
		items = append(items, v)
	}

	// Newest message wins within each category. Ignoring or forgetting a
	// suggestion also suppresses older proposals for the same preference.
	seen := make(map[string]bool)
	examined := 0
	for i := range w.Messages {
		m := &w.Messages[i]
		if m.CustomerID != customer.ID {
			continue
		}
		if m.ID == boundary || examined >= 50 {
			break
		}
		examined++
		if m.Channel == "web" {
			if r := w.chats.find(m.RoomID); r == nil || r.Closed {
				continue
			}
		}
		for _, label := range durableSuggestions(m.Text) {
			source := w.preferenceScope(customer, m)
			if source == "" {
				continue
			}
			k := source + "|" + preferenceKind(label)
			if seen[k] {
				continue
			}
			seen[k] = true
			key := "pref-" + tokenHash(customer.ID+"|"+m.ID+"|"+label)
			prior := confirmed[k]
			if prior.ID == "" {
				prior = confirmed[accountScope+"|"+preferenceKind(label)]
			}
			if decided[key] || prior.Label == label {
				continue
			}
			p := preference{ID: key, CustomerID: customer.ID, Status: "pending", Label: label, MessageID: m.ID, Revision: m.Revision}
			proposal := preferenceView{preference: p, Source: m.Text, Scope: source, CanOnce: m.Status == "open"}
			if prior.ID != "" {
				old, ok := w.preferenceDetail(customer, prior)
				if !ok {
					continue
				}
				proposal.Prior = &old
				proposal.Conflict = prior.Label
				// Bind every decision to the exact previous rule and evidence
				// the reviewer saw. Another tab may have changed either.
				proposal.ID += "." + tokenHash(fmt.Sprintf("%s|%d|%d|%s", prior.ID, prior.Revision, prior.LinkRevision, source))
			}
			pending = append(pending, proposal)
		}
	}
	return append(pending, items...)
}

func (w *Workspace) changePreference(in preferenceCommand, who Member, r *RunRecord) error {
	customer, ok := w.customer(in.CustomerID)
	if !ok {
		return stale
	}
	r.CustomerID = customer.ID
	if in.Days != 0 && (in.Days != 30 || !slices.Contains([]string{"create", "confirm", "replace", "override"}, in.Action)) {
		return errors.New("请选择长期保留或记住 30 天")
	}
	items := w.listPreferences(customer)
	var target preferenceView
	if in.Action == "create" {
		if in.ID != "" || in.Revision != 0 || !slices.Contains(preferenceChoices, in.Label) {
			return errors.New("请从支持的偏好中选择")
		}
		for _, v := range items {
			if v.Status == "confirmed" && v.Scope == accountScope && preferenceKind(v.Label) == preferenceKind(in.Label) {
				return errors.New("这类客户偏好已存在，请先核对或移除原偏好")
			}
		}
		target.preference = preference{ID: id("pref-"), CustomerID: customer.ID, Label: in.Label}
	} else {
		idx := slices.IndexFunc(items, func(v preferenceView) bool { return v.ID == in.ID })
		if idx < 0 || items[idx].Revision != in.Revision {
			return stale
		}
		target = items[idx]
		if target.LinkRevision != in.LinkRevision {
			return stale
		}
		if in.Label != "" && target.Label != in.Label {
			return stale
		}
		r.MessageID = target.MessageID
		if m := w.inboxByID(target.MessageID); m != nil {
			r.ParentTraceID = m.TraceID
		}
	}
	switch in.Action {
	case "link_source", "unlink_source":
		return w.changePreferenceSource(target.preference, in, who, r)
	case "undo_replace":
		return w.undoPreference(customer, target, in, who, r)
	case "create":
		target.Status = "confirmed"
	case "confirm", "replace", "override", "ignore", "once":
		if target.Status != "pending" {
			return stale
		}
		if in.Action == "ignore" {
			target.Status, target.Label = "ignored", ""
		} else if in.Action == "once" {
			if m := w.inboxByID(target.MessageID); m == nil || m.Status != "open" {
				return stale
			}
			target.Status = "temporary"
		} else {
			switch {
			case target.Prior == nil:
				if in.Action != "confirm" {
					return stale
				}
			case target.Prior.Scope == accountScope:
				// The customer's other contacts keep the company-wide rule.
				if in.Action != "override" || !in.Confirm {
					return stale
				}
			default:
				if in.Action != "replace" || target.Prior.Scope != target.Scope {
					return stale
				}
				if err := w.supersedePreference(target.Prior.preference); err != nil {
					return err
				}
				target.ReplacedID = target.Prior.ID
			}
			target.Status = "confirmed"
		}
		// Persist only the stable source ID, so a different prior decision
		// never brings this dismissed or superseded message back as new.
		target.ID, _, _ = strings.Cut(target.ID, ".")
	case "forget":
		if target.Status != "confirmed" && target.Status != "temporary" {
			return stale
		}
		if target.ReplacedID != "" {
			w.discardPrevious(target.preference)
		}
		w.forgetPreference(target.ID)
		r.Action = "forget"
		return nil
	default:
		return errors.New("未知的偏好操作")
	}
	r.Action = in.Action
	if in.Days == 30 {
		target.ExpiresOn = day(29)
	}
	target.Revision++
	target.ActorID, target.UpdatedBy, target.UpdatedAt = who.ID, who.Name, now().Format(time.RFC3339)
	w.preferences = append(w.preferences, target.preference)
	return nil
}

func (w *Workspace) forgetPreference(key string) {
	for i, p := range w.preferences {
		if p.ID == key {
			// A tombstone stops an old message from silently recreating the rule.
			w.preferences[i] = preference{ID: p.ID, CustomerID: p.CustomerID, MessageID: p.MessageID, Revision: p.Revision + 1, Status: "forgotten"}
			return
		}
	}
}

// Stable across unrelated team updates. Include the active scope to invalidate
// a proposal when an address becomes shared or stops matching.
func preferenceBasis(w *Workspace, customerID string) string {
	customer, ok := w.customer(customerID)
	if !ok {
		return ""
	}
	if !slices.ContainsFunc(w.preferences, func(p preference) bool {
		return p.CustomerID == customerID && (p.Status == "confirmed" || p.Status == "temporary")
	}) {
		return ""
	}
	var b strings.Builder
	for _, v := range w.listPreferences(customer) {
		if v.Status == "pending" {
			if v.Conflict != "" {
				// An analysis can touch the source message without changing its
				// text. Hash the conflict itself, not that bookkeeping revision.
				source, _, _ := strings.Cut(v.ID, ".")
				fmt.Fprintf(&b, "conflict:%s;", source)
			}
			continue
		}
		fmt.Fprintf(&b, "%s:%d:%s;", v.ID, v.Revision, v.Scope)
	}
	if b.Len() == 0 {
		return ""
	}
	return tokenHash(b.String())
}
