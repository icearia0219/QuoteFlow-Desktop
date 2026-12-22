package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

type conversationView struct {
	ModelPreview *deskModelPreview `json:"modelPreview,omitempty"`
	Latest       string            `json:"latest"`
	Status       string            `json:"status"`
	Pause        string            `json:"pause,omitempty"`
	NoContact    bool              `json:"noContact,omitempty"`
	Result       *domain.Result    `json:"result,omitempty"`
	Sources      []string          `json:"sources,omitempty"`
	Check        string            `json:"check"`
	Basis        string            `json:"basis"`
	Draft        personalDraft     `json:"draft"`
	Unread       bool              `json:"unread"`
	Selected     string            `json:"selected,omitempty"`
	Reason       string            `json:"reason,omitempty"`
	QuoteToken   string            `json:"quoteToken,omitempty"`
	DraftIssue   string            `json:"draftIssue,omitempty"`
}
type assistCommand struct {
	Action    string `json:"action"`
	MessageID string `json:"messageId"`
	QuoteID   string `json:"quoteId"`
	Text      string `json:"text"`
	Check     string `json:"check"`
	Revision  int    `json:"revision"`
	Confirm   bool   `json:"confirm"`
}

func (w *Workspace) automatic() bool { return !w.assistDisabled && (w.Demo || w.assistEnabled) }
func (w *Workspace) conversationView(key string, c *conversation, actor Member) conversationView {
	d := c.Drafts[actor.ID]
	b := w.conversationBasis(c)
	view := conversationView{Latest: c.Latest, Status: c.Status, Pause: c.Pause, NoContact: c.NoContact, Sources: c.Sources, Result: c.Result, Draft: d, Unread: c.Latest != "" && c.Reads[actor.ID] != c.Latest, Selected: c.Selected}
	view.Basis = tokenHash(c.Latest + "|" + b + "|" + c.Selected)
	if c.Basis != "" && b != c.Basis && c.Result != nil {
		view.Status = "stale"
		view.Reason = w.staleExplanation(c)
		view.Result = nil
	}
	m := w.inboxByID(c.Latest)
	if m == nil || m.Status != "open" {
		view.Status = "done"
		view.Result = nil
		view.Unread = false
	}
	var revision int
	if m != nil {
		revision = m.Revision
	}
	var traceID string
	if view.Result != nil {
		if view.Result.Mode == "manual" {
			view.Reason = "请按已保存的商品和条款人工核对。需要回复金额时，请先重新核价。"
		}
		traceID = view.Result.TraceID
		if m.QuoteID == "" && c.Pause == "" && !c.NoContact && quoteEligible(view.Result) {
			view.QuoteToken = tokenHash(fmt.Sprintf("%s|%s|%s|%d|%s|%s", actor.ID, key, view.Basis, c.Epoch, traceID, m.AnalysisID))
		}
		if d.Basis == view.Basis && d.For == m.ID && d.Text != "" {
			if err := checkReplyClaims(view.Result, d.Text); err != nil {
				view.DraftIssue = err.Error()
			}
		}
	}
	view.Check = tokenHash(fmt.Sprintf("%s|%s|%s|%d|%s|%d|%s|%d|%s|%s", key, actor.ID, view.Basis, c.Epoch, view.Status, d.Revision, c.Pause, revision, traceID, tokenHash(d.Text)))
	view.ModelPreview, _ = w.previewDeskModel(key, c, actor, view)
	if view.ModelPreview != nil {
		view.Check = tokenHash(view.Check + "|" + view.ModelPreview.Text)
	}
	return view
}

// Inbox records remain the source of truth. When an independent inquiry
// finishes, expose the most recent unanswered record to the operator. Never
// silently reuse a previous suggestion or send a reply to the older inquiry.
func (w *Workspace) activateRemaining(key string, c *conversation, skip string) {
	c.Epoch++
	c.Status = "done"
	c.Sources = nil
	c.Selected = ""
	c.Reference = nil
	c.Result = nil
	c.Basis = ""
	c.Attempts = 0
	if room := w.chats.find(key); room != nil && room.Closed {
		c.Status = "closed"
		return
	}
	for i := range w.Messages {
		m := &w.Messages[i]
		if m.ID == skip || m.CustomerID != c.CustomerID || m.Status != "open" || m.conversationID() != key {
			continue
		}
		c.Latest = m.ID
		c.Sources = []string{m.ID}
		c.Status = "manual"
		if c.Pause != "" {
			c.Status = "paused"
		} else if w.requiresHuman(c) {
			c.Status = "human"
		}
		return
	}
}

func (w *Workspace) finishConversation(m *inboxMessage, check string, who Member, text string, rec *RunRecord) error {
	key := m.conversationID()
	c := w.conversations[key]
	if c == nil {
		return nil
	} // pre-upgrade, explicit manual replies only
	if c.NoContact {
		return errors.New("客户要求停止联系，不能发送回复")
	}
	if c.Latest != m.ID {
		return stale
	}
	v := w.conversationView(key, c, who)
	if v.Status == "stale" || (check != "" && check != v.Check) {
		return stale
	}
	if check == "" && v.Draft.Text != "" {
		return stale
	}
	if v.Draft.Text != "" && (v.Draft.Basis != v.Basis || v.Draft.For != m.ID || v.Draft.Text != text) {
		return stale
	}
	if v.Result != nil && v.Result.TraceID != "" {
		if err := checkReplyClaims(v.Result, text); err != nil {
			return err
		}
		if check != "" && m.QuoteID == "" {
			rec.ParentTraceID = v.Result.TraceID
		} else if m.TraceID != "" && m.QuoteID != "" {
			rec.ParentTraceID = m.TraceID
		}
	}
	if check != "" && v.Result != nil {
		for _, source := range c.Sources {
			covered := w.inboxByID(source)
			if covered == nil || covered.CustomerID != m.CustomerID || covered.conversationID() != key || covered.Status != "open" {
				return stale
			}
			if covered.ID != m.ID {
				covered.Status = "replied"
				covered.RepliedAt = now().Format(time.RFC3339)
				covered.RepliedBy = who.Name
				covered.touch(rec, who)
			}
		}
	}
	w.activateRemaining(key, c, m.ID)
	delete(c.Drafts, who.ID)
	return nil
}

func mountWorkbench(api *gin.RouterGroup, r *workspaces) {
	api.POST("/workbench/quote", deskQuote)
	api.POST("/workbench/model", deskModel)
	api.GET("/workbench", func(ctx *gin.Context) {
		sc := scope(ctx)
		w, err := sc.store.read()
		if err != nil {
			fail(ctx, errors.New("暂时无法读取会话"))
			return
		}
		views := map[string]conversationView{}
		for key, c := range w.conversations {
			if strings.HasPrefix(key, "lab-") && (!w.Demo || sc.actor.Role != "demo") {
				continue
			}
			views[key] = w.conversationView(key, c, sc.actor)
		}
		ctx.JSON(200, gin.H{"automatic": w.automatic(), "threads": views})
	})
	api.POST("/workbench", func(ctx *gin.Context) {
		var in assistCommand
		if !commandJSON(ctx, &in) {
			return
		}
		sc := scope(ctx)
		who := sc.actor
		rec := record(ctx)
		var view conversationView
		err := writeWorkspace(ctx, sc.store, func(w *Workspace) error {
			if in.Action == "enable" || in.Action == "disable" {
				if who.Role != "admin" && who.Role != "demo" {
					return denied
				}
				rec.Action = in.Action
				w.assistEnabled = in.Action == "enable"
				w.assistDisabled = !w.assistEnabled
				if !w.assistEnabled {
					for _, c := range w.conversations {
						if c.Status != "done" && c.Pause == "" {
							c.Epoch++
							c.Result = nil
							c.Status = "manual"
						}
					}
				}
				w.chats.Revision++
				return nil
			}
			m := w.inboxByID(in.MessageID)
			if m == nil || m.conversationID() == "" {
				return stale
			}
			if m.Channel == wechatLabChannel && (!w.Demo || who.Role != "demo") {
				return denied
			}
			key := m.conversationID()
			c := w.conversations[key]
			if c == nil || c.Latest != m.ID {
				return stale
			}
			v := w.conversationView(key, c, who)
			rec.MessageID = m.ID
			rec.CustomerID = m.CustomerID
			rec.ParentTraceID = m.TraceID
			if v.Result != nil {
				rec.ParentTraceID = v.Result.TraceID
			}
			if in.Action == "seen" {
				if c.Reads == nil {
					c.Reads = map[string]string{}
				}
				c.Reads[who.ID] = m.ID
				rec.Action = "seen"
				view = w.conversationView(key, c, who)
				return nil
			}
			room := w.chats.find(key)
			if m.Channel == "web" && (room == nil || room.Closed || room.Owner != who.ID || room.Lease <= now().Unix()) {
				return errors.New("请先领取接待权")
			}
			if in.Check != v.Check {
				return stale
			}
			switch in.Action {
			case "draft":
				if m.Status != "open" || c.NoContact || in.Revision != v.Draft.Revision {
					return stale
				}
				text := strings.TrimSpace(strings.ReplaceAll(in.Text, "\r\n", "\n"))
				if text != "" && !validMailString(text, 3000, true) {
					return errors.New("草稿限 3000 字纯文本")
				}
				if text != "" && v.Draft.Text == text && v.Draft.Basis != v.Basis && (v.Result == nil || v.Result.Reply != text || !in.Confirm) {
					return errors.New("原草稿已过期，请根据最新来信修改")
				}
				if c.Drafts == nil {
					c.Drafts = map[string]personalDraft{}
				}
				c.Drafts[who.ID] = personalDraft{Text: text, For: m.ID, Revision: in.Revision + 1, Basis: v.Basis}
			case "pause":
				if c.Pause == "" {
					c.Pause = "已暂停辅助"
				}
				c.Epoch++
				c.Status = "paused"
				c.Result = nil
			case "resume":
				if c.NoContact || !w.automatic() {
					return errors.New("暂时不能恢复辅助")
				}
				if c.Pause == "客户要求真人接待" && !in.Confirm {
					return errors.New("请确认客户已同意恢复辅助")
				}
				c.Pause = ""
				c.Epoch++
				c.Status = "manual"
				c.Result = nil
				c.Sources = nil

				c.Selected = ""
				c.Reference = nil
			case "review_saved":
				// Do not replay a relative edit (e.g. "再加 100") on top of
				// the already-saved result. Refresh the persisted rows only.
				if v.Status != "stale" || c.Pause != "" || c.NoContact || m.QuoteID == "" || !in.Confirm || in.QuoteID != m.QuoteID || !w.automatic() {
					return stale
				}
				_, q := w.quote(m.QuoteID)
				if q.ID == "" || q.CustomerID != m.CustomerID || q.Version < m.Version {
					return stale
				}
				rec.quote(q)
				m.Version = q.Version
				m.touch(rec, who)
				c.Selected = q.ID
				c.Reference = nil
				c.Epoch++
				c.Status = "review"
				c.Result = &domain.Result{Draft: q, Mode: "manual", MessageID: m.ID, TraceID: rec.ID}
				c.Basis = w.conversationBasis(c)
			case "retry", "select":
				if c.Pause != "" || c.NoContact || m.Status != "open" || m.QuoteID != "" || !w.automatic() || w.requiresHuman(c) || helpRequired.MatchString(m.Text) || requestsHuman(m.Text) {
					return stale
				}
				switch v.Status {
				case "failed", "manual", "select", "stale", "review", "clarify":
				default:
					return stale
				}
				if in.Action == "select" {
					_, q := w.quote(in.QuoteID)
					if q.ID == "" || q.CustomerID != m.CustomerID || q.Status == "won" || q.Status == "lost" || w.orderForQuote(q.ID) != nil {
						return stale
					}
					c.Selected = q.ID
					c.Reference = nil

				}
				c.Attempts = 0
				c.Due = now().UnixMilli()
				c.First = c.Due
				c.Epoch++
				c.Status = "pending"
				c.Result = nil
				if len(c.Sources) == 0 {
					c.Sources = []string{m.ID}
				}
			default:
				return errors.New("无效的会话操作")
			}
			rec.Action = in.Action
			w.chats.Revision++
			view = w.conversationView(key, c, who)
			return nil
		})
		if err != nil {
			fail(ctx, err)
			return
		}
		if in.Action != "seen" {
			sc.store.wakeChat()
		}
		if in.Action == "retry" || in.Action == "select" {
			r.wakeAssist(sc.store, who.TeamID)
		}
		ctx.JSON(200, view)
	})
}
