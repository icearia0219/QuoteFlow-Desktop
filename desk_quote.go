package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

// The transferable part of a suggestion is an inquiry snapshot, not a quote.
// No customer, SKU, price or text can be supplied by the browser here.
type deskQuoteCommand struct {
	MessageID string `json:"messageId"`
	Token     string `json:"token"`
	Choice    int    `json:"choice"` // 0 for a normal inquiry, 1 or 2 for options
	Replace   bool   `json:"replace"`
}
type deskOrigin struct {
	Room    string `json:"room"`
	Epoch   int    `json:"epoch"`
	TraceID string `json:"traceId"`
	Choice  int    `json:"choice,omitempty"`
}

func quoteEligible(res *domain.Result) bool {
	if res.Comparison != nil {
		return res.Comparison.Question == "" && len(res.Comparison.Options) == 2
	}
	return (res.Mode == "new" || res.Mode == "update") && len(res.Draft.Items) > 0
}

func (o deskOrigin) active(w *Workspace, actor string, m *inboxMessage, at time.Time) bool {
	c := w.conversations[o.Room]
	if m == nil || m.conversationID() != o.Room || m.Status != "open" || m.QuoteID != "" || c == nil || c.Latest != m.ID || c.CustomerID != m.CustomerID || c.Pause != "" || c.NoContact || c.Epoch != o.Epoch || c.Result == nil || c.Result.TraceID != o.TraceID || !w.automatic() || w.conversationBasis(c) != c.Basis {
		return false
	}
	if m.Channel == wechatLabChannel {
		return w.Demo
	}
	r := w.chats.find(o.Room)
	return r != nil && !r.Closed && r.CustomerID == m.CustomerID && r.Owner == actor && r.Lease > at.Unix()
}

type deskQuoteResult struct {
	Res      domain.Result `json:"res"`
	Source   *domain.Quote `json:"source,omitempty"`
	Thread   []string      `json:"thread"`
	Message  string        `json:"message"`
	DeskRoom string        `json:"deskRoom"`
	Choice   int           `json:"choice,omitempty"`
	Restored bool          `json:"restored,omitempty"`
}

func (w *Workspace) prepareDeskQuote(in deskQuoteCommand, actor Member, rec *RunRecord, at time.Time) (deskQuoteResult, error) {
	var out deskQuoteResult
	m := w.inboxByID(in.MessageID)
	if m == nil || m.conversationID() == "" || m.Status != "open" || m.QuoteID != "" {
		return out, stale
	}
	if m.Channel == wechatLabChannel && (!w.Demo || actor.Role != "demo") {
		return out, denied
	}
	key := m.conversationID()
	c := w.conversations[key]
	if c == nil || c.Latest != m.ID || c.Result == nil || c.Result.MessageID != m.ID || c.Result.Draft.CustomerID != m.CustomerID {
		return out, stale
	}
	origin := deskOrigin{Room: key, Epoch: c.Epoch, TraceID: c.Result.TraceID, Choice: in.Choice}
	if !origin.active(w, actor.ID, m, at) {
		return out, fmt.Errorf("请重新接管会话或刷新核价。%w", stale)
	}
	v := w.conversationView(key, c, actor)
	if v.QuoteToken == "" || in.Token != v.QuoteToken {
		return out, stale
	}
	rec.Action = "prepare_quote"
	rec.ParentTraceID = c.Result.TraceID
	rec.MessageID = m.ID
	out.DeskRoom = key
	out.Choice = in.Choice
	if c.Selected != "" {
		_, q := w.quote(c.Selected)
		if q.ID == "" || q.CustomerID != c.CustomerID || q.ID != c.Result.Draft.ID || q.Revision != c.Result.Draft.Revision || q.Version != c.Result.Draft.Version || q.Status == "won" || q.Status == "lost" || w.orderForQuote(q.ID) != nil {
			return out, stale
		}
		out.Source = &q
	}
	for _, id := range c.Sources {
		source := w.inboxByID(id)
		if source == nil || source.CustomerID != m.CustomerID || source.conversationID() != key || source.Status != "open" || source.QuoteID != "" {
			return out, stale
		}
		out.Thread = append(out.Thread, source.Text)
	}
	if len(out.Thread) == 0 || c.Sources[len(c.Sources)-1] != m.ID {
		return out, stale
	}
	out.Message = m.Text
	if m.AnalysisID != "" {
		_, prior := w.inquiry(actor.ID, m.AnalysisID, at)
		if prior != nil && prior.Desk != nil && *prior.Desk == origin && prior.staleReason(w, at) == "" {
			out.Res = prior.Result
			out.Thread = prior.Thread
			out.Message = prior.Thread[len(prior.Thread)-1]
			out.Restored = true
			rec.quote(out.Res.Draft)
			rec.ParentTraceID = prior.Result.TraceID
			return out, nil
		}
		if !in.Replace {
			return out, errors.New("已有其他解析，请先确认是否替换")
		}
	}
	result := *c.Result
	result.Trace = slices.Clone(result.Trace)
	if cmp := result.Comparison; cmp != nil {
		if in.Choice < 1 || in.Choice > len(cmp.Options) || out.Source != nil {
			return out, stale
		}
		chosen := cmp.Options[in.Choice-1]
		if chosen.CustomerID != m.CustomerID || chosen.ID != "" || len(chosen.Items) == 0 || len(chosen.Questions) > 0 || len(chosen.Warnings) > 0 {
			return out, stale
		}
		result.Draft = chosen
		result.Mode = "new"
		result.Comparison = nil
		cust, _ := w.customer(m.CustomerID)
		text := strings.Join(out.Thread, "。")
		result.Reply = agent.ChosenOptionReply(analysisRequest(*w, cust, nil, text, at), chosen)
		applyPreferences(w, cust.ID, &result, text)
		result.Trace = append(result.Trace, domain.Step{Tool: "选定报价方案", Detail: fmt.Sprintf("选择方案 %c，仅带入该方案明细。", 'A'+in.Choice-1)})
	} else if in.Choice != 0 || (out.Source == nil) != (result.Draft.ID == "") {
		return out, stale
	}
	// Validation may normalize the quote. Do not mutate the persisted suggestion.
	result.Draft.Items = slices.Clone(result.Draft.Items)
	expected := result.Draft.Total
	if err := checkQuote(w, &result.Draft); err != nil {
		return out, err
	}
	if result.Draft.Total != expected {
		return out, stale
	}
	rec.result(&result)
	out.Res = result
	m.AnalysisID = result.TraceID
	m.BaseID = result.Draft.ID
	m.touch(rec, actor)
	w.rememberTurn(actor, inquirySnapshot{Desk: &origin, FromSuggestion: true, ActorID: actor.ID, At: at, Result: result, Thread: out.Thread}, "")
	w.log(result.Draft, "解析询价", strings.Join(out.Thread, "\n"), result.Trace, result.Engine)
	w.attribute(actor)
	w.Logs[0].TraceID = result.TraceID
	w.chats.Revision++
	return out, nil
}

// Project only the saved version back to the desk. In particular a single
// selected option must not leave the old two-option reply ready to send.
func (w *Workspace) syncDeskQuote(m *inboxMessage, p *inquirySnapshot, q domain.Quote) {
	c := w.conversations[m.conversationID()]
	if c == nil || c.Latest != m.ID || c.Pause != "" || !w.automatic() || m.Status != "open" || p == nil {
		return
	}
	res := p.Result
	original := res.Draft
	same := slices.Equal(original.Items, q.Items) && original.Total == q.Total && original.Note == q.Note && original.Delivery == q.Delivery && original.FollowUp == q.FollowUp && original.AwaitCustomer == q.AwaitCustomer && slices.Equal(original.Questions, q.Questions)
	res.Draft = q
	res.Comparison = nil
	c.Status = "ready"
	if !same || p.Result.Comparison != nil || res.Mode == "simulate" {
		res.Mode = "manual"
		res.Reply = ""
		res.PriceLookups = nil
		c.Status = "review"
	} else if len(q.Questions) > 0 {
		c.Status = "clarify"
	} else if len(q.Warnings) > 0 {
		c.Status = "review"
	}
	c.Result = &res
	c.Selected = q.ID
	c.Reference = nil
	c.Epoch++
	c.Basis = w.conversationBasis(c)
}

func deskQuote(ctx *gin.Context) {
	var in deskQuoteCommand
	if !commandJSON(ctx, &in) {
		return
	}
	sc := scope(ctx)
	var result deskQuoteResult
	err := writeWorkspace(ctx, sc.store, func(w *Workspace) error {
		var err error
		result, err = w.prepareDeskQuote(in, sc.actor, record(ctx), now())
		return err
	})
	if err != nil {
		fail(ctx, err)
		return
	}
	sc.store.wakeChat()
	ctx.JSON(200, result)
}
