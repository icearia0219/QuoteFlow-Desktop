package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

const inquiryLifetime = 7 * 24 * time.Hour
const perMemberLimit = 10
const threadLimit = 20

var errNoInquiry = errors.New("未找到可继续的询价，可能已保存、移除或到期。")
var errOldTurn = errors.New("询价快照已失效，请恢复最新一轮或重新解析。")
var errSourceUsed = errors.New("这次询价已经保存，请刷新后核对报价。")

// A completed turn, not an executable job. Only storedWorkspace serializes it.
// Keep one head per conversation. No model credentials or provider messages.
type inquirySnapshot struct {
	Desk           *deskOrigin   `json:"desk,omitempty"`
	FromSuggestion bool          `json:"fromSuggestion,omitempty"`
	ActorID        string        `json:"actorId"`
	At             time.Time     `json:"at"`
	Basis          string        `json:"basis"`
	Result         domain.Result `json:"result"`
	Thread         []string      `json:"thread"`
}

type inquirySummary struct {
	TraceID    string    `json:"traceId"`
	At         time.Time `json:"at"`
	CustomerID string    `json:"customerId"`
	QuoteID    string    `json:"quoteId,omitempty"`
	Message    string    `json:"message"`
	Mode       string    `json:"mode"`
	ItemCount  int       `json:"itemCount"`
	TotalFen   int64     `json:"totalFen"`
	Stale      bool      `json:"stale"`
	Reason     string    `json:"reason,omitempty"`
}

func (p inquirySnapshot) available(actor string, at time.Time) bool {
	return p.ActorID == actor && p.ActorID != "" && len(p.Thread) > 0 && traceKeyRE.MatchString(p.Result.TraceID) && at.Before(p.At.Add(inquiryLifetime))
}

func (w *Workspace) inquiry(actor, id string, at time.Time) (int, *inquirySnapshot) {
	if traceKeyRE.MatchString(id) {
		for i := range w.open {
			p := &w.open[i]
			if p.Result.TraceID == id && p.available(actor, at) {
				return i, p
			}
		}
	}
	return -1, nil
}

// Exclude unrelated workflow changes, logs and pending traces. Include catalog
// aliases because a catalog change can turn an unambiguous match into two.
func (w *Workspace) basis(customerID string, history bool) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	customer, _ := w.customer(customerID)
	_ = enc.Encode(customer)
	if prefs := preferenceBasis(w, customerID); prefs != "" {
		_ = enc.Encode(prefs)
	}
	_ = enc.Encode(w.Products)
	if history {
		for _, rows := range [][]domain.Quote{w.Quotes, w.History} {
			for _, q := range rows {
				if q.CustomerID == customerID {
					_ = enc.Encode(q)
				}
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func dependsOnHistory(r domain.Result) bool {
	if len(r.PriceLookups) > 0 {
		return true
	}
	return slices.ContainsFunc(r.Trace, func(s domain.Step) bool {
		return s.Tool == "客户历史" || s.Tool == "previous_quotes"
	})
}

func (p inquirySnapshot) staleReason(w *Workspace, at time.Time) string {
	d := p.Result.Draft
	if key := p.Result.MessageID; key != "" {
		m := w.inboxByID(key)
		if m == nil || !m.accepts(p.Result.TraceID) {
			return "来源消息已归档、重新解析或关联报价，请回到消息中心查看。"
		}
		if p.Desk != nil && !p.Desk.active(w, p.ActorID, m, at) {
			return "会话有新消息、建议已更新或接待权已改变，请回到会话核对后再建稿。"
		}
	}
	if d.ID != "" {
		_, q := w.quote(d.ID)
		if q.CustomerID != d.CustomerID || q.Revision != d.Revision || q.Version != d.Version || q.Status == "won" || q.Status == "lost" {
			return "原报价已更新或结单，请先查看最新版本。"
		}
	}
	if at.In(zone).Format(ymd) != p.At.In(zone).Format(ymd) && (dependsOnHistory(p.Result) || d.Delivery != "" || d.FollowUp != "") {
		return "询价日期已变化，请核实原消息中的价格和日期。"
	}
	// The original desk result was already checked by Desk.active against
	// the relevant SKUs. A follow-up turn can introduce additional products.
	if !(p.Desk != nil && p.FromSuggestion && p.Result.MessageID != "") && p.Basis != w.basis(d.CustomerID, dependsOnHistory(p.Result)) {
		return "商品目录、客户资料或查价依据已变化，请重新核价。"
	}
	return ""
}

// A successful follow-up turn supersedes the old head in the same commit.
// Never consume the previous turn when an analysis fails or is cancelled.
func (w *Workspace) rememberTurn(who Member, p inquirySnapshot, source string) {
	_, prev := w.inquiry(who.ID, source, p.At)
	if prev != nil && prev.Result.Draft.ID == p.Result.Draft.ID && prev.Result.Draft.CustomerID == p.Result.Draft.CustomerID {
		p.Desk = prev.Desk
		prior := prev.Thread
		if len(prior) >= threadLimit {
			prior = prior[len(prior)-threadLimit+1:]
		}
		p.Thread = append(slices.Clone(prior), p.Thread...)
	} else {
		source = ""
	}
	kept := []inquirySnapshot{p}
	count := 1
	for _, q := range w.open {
		if !q.available(q.ActorID, p.At) {
			continue
		}
		if q.ActorID == who.ID {
			if q.Result.TraceID == source || count >= perMemberLimit {
				continue
			}
			count++
		}
		// Demo sessions use ephemeral identities. Bound the shared demo too.
		if w.Demo && len(kept) >= 2*perMemberLimit {
			break
		}
		kept = append(kept, q)
	}
	w.open = kept
}

func listInquiries(c *gin.Context) {
	sc := scope(c)
	w, err := sc.store.read()
	if err != nil {
		fail(c, errors.New("暂时无法读取待续询价。"))
		return
	}
	t := now()
	items := []inquirySummary{}
	for _, p := range w.open {
		if !p.available(sc.actor.ID, t) {
			continue
		}
		reason := p.staleReason(&w, t)
		d := p.Result.Draft
		items = append(items, inquirySummary{TraceID: p.Result.TraceID, At: p.At, CustomerID: d.CustomerID, QuoteID: d.ID, Mode: p.Result.Mode, Message: p.Thread[len(p.Thread)-1], ItemCount: len(d.Items), TotalFen: d.Total, Stale: reason != "", Reason: reason})
	}
	c.JSON(200, gin.H{"items": items})
}

func resumeInquiry(c *gin.Context) {
	sc := scope(c)
	w, err := readWorkspace(c, sc.store)
	if err != nil {
		fail(c, errors.New("读取工作区失败。"))
		return
	}
	t := now()
	_, p := w.inquiry(sc.actor.ID, c.Param("id"), t)
	if p == nil {
		fail(c, errNoInquiry)
		return
	}
	r := record(c)
	r.ParentTraceID = p.Result.TraceID
	r.MessageID = p.Result.MessageID
	r.quote(p.Result.Draft)
	r.Mode = p.Result.Mode
	if reason := p.staleReason(&w, t); reason != "" {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": reason})
		return
	}
	result := gin.H{"res": p.Result, "thread": p.Thread, "message": p.Thread[len(p.Thread)-1]}
	if p.Desk != nil {
		result["deskRoom"] = p.Desk.Room
	}
	if key := p.Result.Draft.ID; key != "" {
		_, q := w.quote(key)
		result["source"] = q
	}
	c.JSON(200, result)
}

func discardInquiry(c *gin.Context) {
	sc := scope(c)
	err := writeWorkspace(c, sc.store, func(w *Workspace) error {
		i, p := w.inquiry(sc.actor.ID, c.Param("id"), now())
		if p == nil {
			return errNoInquiry
		}
		r := record(c)
		r.ParentTraceID = p.Result.TraceID
		r.quote(p.Result.Draft)
		w.open = slices.Delete(w.open, i, i+1)
		return nil
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// Only the active head may be extended. Check once before spending model
// tokens and again under the workspace write lock after the provider returns.
func (w *Workspace) verifyContinuation(actor, source string, current *domain.Quote, at time.Time) error {
	if source == "" {
		return nil
	}
	_, p := w.inquiry(actor, source, at)
	if p == nil {
		return errOldTurn
	}
	d := p.Result.Draft
	if current == nil || current.CustomerID != d.CustomerID || current.ID != d.ID || current.Version != d.Version || current.Revision != d.Revision || p.staleReason(w, at) != "" {
		return stale
	}
	return nil
}

// Prevent a second click or an old tab from creating another quote for an
// already-consumed analysis. Manual drafts have no source ID.
func (w *Workspace) consumeTurn(who Member, in Change) (string, error) {
	if (in.Action != "save" && in.Action != "followup") || !traceKeyRE.MatchString(in.SourceTraceID) {
		return "", nil
	}
	knownTurn := false
	for _, e := range w.Logs {
		if e.ActorID != who.ID {
			continue
		}
		if e.SourceTraceID == in.SourceTraceID {
			return "", errSourceUsed
		}
		if e.TraceID == in.SourceTraceID && e.Action == "解析询价" {
			knownTurn = true
			break
		}
	}
	t := now()
	i, p := w.inquiry(who.ID, in.SourceTraceID, t)
	if p == nil {
		// A desk analysis belongs to its operator, even if another member
		// has since taken over the conversation or the snapshot has expired.
		for _, m := range w.Messages {
			if m.AnalysisID == in.SourceTraceID && m.conversationID() != "" {
				return "", errOldTurn
			}
		}
		for _, other := range w.open {
			if other.Desk != nil && other.Result.TraceID == in.SourceTraceID {
				return "", errOldTurn
			}
		}
		if knownTurn {
			return "", errOldTurn
		}
		return "", nil
	}
	d := p.Result.Draft
	if d.CustomerID != in.Quote.CustomerID || d.ID != in.Quote.ID || d.Version != in.Quote.Version || d.Revision != in.Quote.Revision || p.staleReason(w, t) != "" {
		return "", stale
	}
	w.open = slices.Delete(w.open, i, i+1)
	return in.SourceTraceID, nil
}
