package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
	"quoteflow/internal/eval"
	"quoteflow/internal/observe"
)

// Only deterministic, synthetic cases are retained with the evaluation run.
type evaluationSummary struct {
	Suite       string                `json:"suite"`
	Total       int                   `json:"total"`
	Passed      int                   `json:"passed"`
	FailedCases []int                 `json:"failedCases,omitempty"`
	Trajectory  eval.TrajectoryReport `json:"trajectory"`
}

func evaluationRecord(report eval.Report) *evaluationSummary {
	out := &evaluationSummary{Suite: "quote-2026-12-14-v10", Total: report.Total, Passed: report.Passed, Trajectory: report.Trajectory}
	for i, c := range report.Cases {
		if !c.OK {
			out.FailedCases = append(out.FailedCases, i+1)
		}
	}
	return out
}

// Use route templates, never request URLs, query parameters or client labels.
var operations = map[string]string{
	"POST /api/personal/backup": "personal_backup",
	"POST /api/preferences":     "customer_preference",
	"POST /api/workbench":       "conversation",
	"POST /api/workbench/quote": "conversation",
	"POST /api/workbench/model": "conversation",
	"POST /api/wechat-lab":      "wechat_lab",
	"POST /api/reminders":       "reminders",
	"POST /api/channels":        "channel",
	"POST /api/chats":           "chat", "POST /api/visitor": "visitor",
	"POST /api/mail/preview": "mail_preview",
	"POST /api/stock":        "stock", "GET /api/stock/:id": "stock_history",
	"POST /api/receivables":     "receivable",
	"GET /api/receivables.xlsx": "receivable_export",
	"GET /api/receivables":      "receivable_list",
	"POST /api/messages":        "message",
	"POST /api/orders":          "order",
	"GET /api/inquiries/:id":    "inquiry_resume", "POST /api/inquiries/:id/discard": "inquiry_discard",
	"POST /api/compare": "compare",
	"POST /api/analyze": "analyze", "POST /api/deepseek": "deepseek", "POST /api/eval": "eval",
	"POST /api/quotes": "quote", "GET /api/quotes/:id/export": "export", "GET /api/quotes/:id/review": "review",
	"POST /api/products": "product", "POST /api/customers": "customer",
	"POST /api/catalog.xlsx": "catalog_import", "GET /api/catalog.xlsx": "catalog_export",
	"POST /api/inquiry.xlsx": "inquiry_import", "GET /api/inquiry.xlsx": "inquiry_export",
	"POST /api/auth/login": "login", "POST /api/auth/logout": "logout", "POST /api/auth/demo": "demo",
	"POST /api/auth/register": "register", "POST /api/auth/invite": "invite",
}

// Persist immediately before the first body byte. A caller can follow the
// returned ID immediately, and can see storage failure without retrying a write.
type runWriter struct {
	gin.ResponseWriter
	finish func()
}

func (w *runWriter) Write(b []byte) (int, error) { w.finish(); return w.ResponseWriter.Write(b) }
func (w *runWriter) WriteString(s string) (int, error) {
	w.finish()
	return w.ResponseWriter.WriteString(s)
}
func (w *runWriter) WriteHeaderNow() { w.finish(); w.ResponseWriter.WriteHeaderNow() }

func record(c *gin.Context) *RunRecord {
	if x, ok := c.Get("auditRecord"); ok {
		return x.(*RunRecord)
	}
	return &RunRecord{}
}

func requestOutcome(ctx context.Context, status int, code string) (string, string) {
	if errors.Is(ctx.Err(), context.Canceled) || code == "cancelled" {
		return "cancelled", "cancelled"
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "error", "timeout"
	}
	if code != "" {
		return "error", code
	}
	switch status {
	case 401:
		return "error", "session"
	case 403:
		return "error", "denied"
	case 409:
		return "error", "stale"
	}
	if status >= 500 {
		return "error", "internal"
	}
	if status >= 400 {
		return "error", "validation"
	}
	return "success", ""
}

func recordRequests(j *journal) gin.HandlerFunc {
	return func(c *gin.Context) {
		op := operations[c.Request.Method+" "+c.FullPath()]
		if op == "" {
			c.Next()
			return
		}
		ctx, run := observe.Start(c.Request.Context(), op)
		root := observe.Begin(ctx, "http", op)
		c.Request = c.Request.WithContext(root.Context(ctx))
		r := &RunRecord{}
		r.ID = run.ID
		r.Operation = op
		c.Set("auditRecord", r)
		c.Set("auditRun", run)
		c.Set("journal", j)
		c.Header("X-Trace-ID", run.ID)
		log.Printf("trace_id=%s op=%s status=started", run.ID, op)
		finish := sync.OnceFunc(func() {
			var actor Member
			if v, ok := c.Get("requestScope"); ok {
				actor = v.(requestScope).actor
			} else if v, ok := c.Get("auditMember"); ok {
				actor = v.(Member)
			}
			team := actor.TeamID
			if team == "" {
				team = "_system"
			}
			r.ActorID, r.ActorRole = actor.ID, actor.Role
			r.HTTPStatus = c.Writer.Status()
			state, code := requestOutcome(ctx, r.HTTPStatus, r.Code)
			root.SetHTTPStatus(r.HTTPStatus)
			root.End(state, code)
			r.Trace = run.Finish(state, code)
			r.comparisonUsage()
			stored := j.append(team, *r) == nil
			if r.Committed {
				scope(c).store.acknowledge(run.ID, stored)
			}
			if !stored {
				c.Header("X-Trace-Storage", "failed")
			}
			log.Printf("trace_id=%s op=%s status=%s code=%s http=%d duration_ms=%.2f model_calls=%d tool_calls=%d stored=%t", run.ID, op, r.Status, r.Code, r.HTTPStatus, r.DurationMS, r.ModelCalls, r.ToolCalls, stored)
		})
		c.Writer = &runWriter{c.Writer, finish}
		defer finish()
		c.Next()
	}
}

func (r *RunRecord) quote(q domain.Quote) {
	r.CustomerID, r.QuoteID, r.Version = q.CustomerID, q.ID, q.Version
	r.ItemCount, r.WarningCount, r.QuestionCount = len(q.Items), len(q.Warnings), len(q.Questions)
	r.TotalFen = q.Total
}
func (r *RunRecord) result(res *domain.Result) {
	res.TraceID = r.ID
	r.quote(res.Draft)
	r.Engine, r.Mode = res.Engine, res.Mode
}
func (r *RunRecord) previous(w *Workspace, q domain.Quote) {
	if q.ID == "" {
		return
	}
	r.quote(q)
	for _, row := range w.Logs {
		if row.QuoteID == q.ID && row.Action != "解析询价" {
			r.ParentTraceID = row.TraceID
			return
		}
	}
}

// A source link documents a suggestion. It is not evidence of identity
// between the proposal and the final editable draft, or an approval.
func (j *journal) proposal(who Member, source string, q domain.Quote) string {
	if !traceKeyRE.MatchString(source) {
		return ""
	}
	src, err := j.get(who.TeamID, source)
	if err != nil || (src.Operation != "analyze" && src.Operation != "review") ||
		(src.Status != "success" && src.Status != "fallback") || src.ActorID != who.ID ||
		src.CustomerID != q.CustomerID || src.QuoteID != q.ID || src.Version != q.Version {
		return ""
	}
	return src.ID
}
func changeQuote(c *gin.Context, j *journal, in Change) (domain.Quote, error) {
	r := record(c)
	who := scope(c).actor
	switch in.Action {
	case "save", "submit", "approve", "confirm", "reject", "sent", "won", "lost", "followup":
		r.Action = in.Action
	}
	var sourceID string
	if in.Action == "save" || in.Action == "followup" {
		sourceID = j.proposal(who, in.SourceTraceID, in.Quote)
	}
	var q domain.Quote
	err := writeWorkspace(c, scope(c).store, func(w *Workspace) error {
		_, prior := w.quote(in.Quote.ID)
		r.previous(w, prior)
		var message *inboxMessage
		var prepared *inquirySnapshot
		if in.Action == "save" || in.Action == "followup" {
			if _, p := w.inquiry(who.ID, in.SourceTraceID, now()); p != nil && p.Result.MessageID != "" {
				snapshot := *p
				prepared = &snapshot
				message = w.inboxByID(p.Result.MessageID)
				if message == nil || !message.accepts(in.SourceTraceID) {
					return stale
				}
				r.MessageID = message.ID
			}
		}
		consumed, err := w.consumeTurn(who, in)
		if err != nil {
			return err
		}
		if consumed != "" {
			sourceID = consumed
		}
		q, err = w.changeAs(in, who)
		if err == nil {
			if sourceID != "" {
				r.ParentTraceID = sourceID
			}
			r.quote(q)
			w.Logs[0].TraceID = r.ID
			w.Logs[0].SourceTraceID = sourceID
			if message != nil {
				message.QuoteID, message.Version = q.ID, q.Version
				message.touch(r, who)
				w.syncDeskQuote(message, prepared, q)
			}
		}
		return err
	})
	return q, err
}

func readWorkspace(c *gin.Context, s *Store) (Workspace, error) {
	span := observe.Begin(c.Request.Context(), "store", "read_workspace")
	w, err := s.read()
	if err != nil {
		span.End("error", "read")
		record(c).Code = "read"
	} else {
		span.End("success", "")
	}
	return w, err
}
func writeWorkspace(c *gin.Context, s *Store, fn func(*Workspace) error) error {
	span := observe.Begin(c.Request.Context(), "store", "update_workspace")
	var rejected error
	var notifyChat bool
	err := s.update(func(w *Workspace) error {
		revision := w.chats.Revision
		finishStock := watchStock(c, w)
		if rejected = fn(w); rejected != nil {
			return rejected
		}
		if c.Request.Context().Err() != nil {
			rejected = c.Request.Context().Err()
			return rejected
		}
		finishStock()
		switch record(c).Operation {
		case "product", "catalog_import", "quote", "order", "stock", "customer", "customer_preference", "analyze", "inquiry_discard":
			if len(w.conversations) > 0 {
				if w.chats.Revision == revision {
					w.chats.Revision++
				}
				notifyChat = true
			}
		}
		s.stageTrace(c, w)
		return nil
	})
	if err == nil {
		record(c).Committed = true
		if notifyChat {
			s.wakeChat()
		}
	} else {
		s.acknowledge(record(c).ID, false)
	}
	switch {
	case err == nil:
		span.End("success", "")
	case errors.Is(err, stale):
		span.End("error", "stale")
	case errors.Is(err, denied):
		span.End("error", "denied")
	case rejected != nil:
		span.End("error", "validation")
	default:
		span.End("error", "persist")
		record(c).Code = "persist"
	}
	return err
}

func recoverRequest(c *gin.Context, _ any) {
	record(c).Code = "panic"
	c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "服务异常，请按追踪编号核对运行记录。"})
}
