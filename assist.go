package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

// This record lives only inside the workspace store. Never append suggestions
// to the visitor feed. A member's edited text is separate from a team reply.
type conversation struct {
	CustomerID string
	Latest     string
	Epoch      int
	Pause      string
	NoContact  bool
	Status     string
	Due        int64
	First      int64
	Attempts   int
	Sources    []string
	Selected   string
	Reference  *quoteBinding
	Result     *domain.Result
	Basis      string
	Drafts     map[string]personalDraft
	Reads      map[string]string
}
type personalDraft struct {
	Text     string `json:"text"`
	For      string `json:"for"`
	Basis    string `json:"basis"`
	Revision int    `json:"revision"`
}

func (m inboxMessage) conversationID() string {
	if m.Channel == "web" {
		return m.RoomID
	}
	if m.Channel == wechatLabChannel {
		if m.ThreadID != "" {
			return m.ThreadID
		}
		return "lab-" + m.CustomerID
	}
	return ""
}
func (w *Workspace) thread(m *inboxMessage) *conversation {
	if w.conversations == nil {
		w.conversations = map[string]*conversation{}
	}
	key := m.conversationID()
	if w.conversations[key] == nil {
		w.conversations[key] = &conversation{CustomerID: m.CustomerID}
	}
	return w.conversations[key]
}

var handoffRequest = regexp.MustCompile("转(接|到|为)?(真人|人工)|找(个)?(人工|真人)|真人客服|人工客服|要真人|(和|跟|由|想要)(真人|人工)(来)?(沟通|联系|接待|聊|回复)|(不要|别|不想|不用|拒绝)(再)?(让|用)?(机器人|AI|智能客服)|停止自动回复")
var declineHandoff = regexp.MustCompile("(不需要|无需|不用|不必|不要|别)(再)?(转接?|找|叫|让|安排)?(个)?(人工|真人)(客服)?")

func requestsHuman(text string) bool {
	return handoffRequest.MatchString(declineHandoff.ReplaceAllString(strings.ToUpper(text), ""))
}

var refuseContact = regexp.MustCompile("(不要|别|停止|禁止|拒绝)(再)?(联系我|给我发(消息|信息)|发消息给我|打扰我)")
var reviseRequest = regexp.MustCompile("改成|改为|换成|增加|追加|减掉|改到|不要了|先不要|再加|改数量")
var priceFollowup = regexp.MustCompile("昨天的价|按昨天|按前天|上次的价|还是老价")
var otherRequest = regexp.MustCompile("另外(再|我?想|有|要|需|还|问|报|开|一)|另问|另报|再问|另开|单独报|新询价|新的?一单|另一单|换个问题")
var helpRequired = regexp.MustCompile("投诉|退款|退货|索赔|已转账|已付款|已打款|已支付|开发票|催发货")
var compareReply = regexp.MustCompile("二选一|^对[，,。！ ]|两种(都|方案)|两档都|两组都")

// Enqueue in the inbound transaction. A newer message changes the token
// even if the selected inboxMessage itself was never modified.
func (w *Workspace) enqueue(m *inboxMessage, t time.Time) {
	c := w.thread(m)
	previous := w.inboxByID(c.Latest)
	priorOpen := previous != nil && previous.Status == "open"
	referenced := quoteMarker.MatchString(m.Text)
	fresh := otherRequest.MatchString(m.Text)
	revision := (reviseRequest.MatchString(m.Text) || priceFollowup.MatchString(m.Text)) && !fresh
	prevResult := c.Result
	previousPending := c.Status == "pending"
	// A number supplied in response to "which quote?" completes the current
	// correction. A fully worded request with a number starts on its own.
	answer := priorOpen && isReferenceOnly(m.Text) && (c.Status == "select" || previousPending && reviseRequest.MatchString(previous.Text))
	join := priorOpen && !fresh && (previousPending || revision || answer || isReferenceOnly(previous.Text) || compareReply.MatchString(m.Text) ||
		(prevResult != nil && len(prevResult.Draft.Questions) > 0))
	if (referenced && !answer) || (join && !revision && w.separatePriceQuestion(c, m.Text)) {
		join = false
	}
	// Once the first batch has a saved quote, its text is already represented
	// by that version. Never apply an earlier "add N" to the quote a second time.
	linked := priorOpen && previous.QuoteID != ""
	if linked {
		join = false
	}
	if !join || len(c.Sources) >= 12 {
		join = false
		c.Selected = ""
		c.Reference = nil
		if linked && revision && !referenced && c.Pause == "" {
			_, q := w.quote(previous.QuoteID)
			if q.Version == previous.Version && q.CustomerID == m.CustomerID {
				c.Selected = q.ID
			}
		}
		c.Sources = nil
	}
	if referenced {
		c.Selected, c.Reference = "", nil
		if !fresh && c.Pause == "" && w.automatic() {
			c.Reference = w.bindReference(m, t)
			if c.Reference != nil {
				c.Selected = c.Reference.ID
			}
		}
	}
	c.Sources = append(c.Sources, m.ID)
	if !previousPending || !join {
		c.First = t.UnixMilli()
	}
	c.Latest = m.ID
	c.Epoch++
	c.Attempts = 0
	c.Basis = ""
	c.Result = nil
	if refuseContact.MatchString(m.Text) {
		c.Pause = "客户要求停止联系"
		c.NoContact = true
	} else if requestsHuman(m.Text) && !c.NoContact {
		c.Pause = "客户要求真人接待"
	}
	switch {
	case c.Pause != "":
		c.Status = "paused"
	case w.requiresHuman(c):
		c.Status = "human"
	case w.assistDisabled || (!w.Demo && !w.assistEnabled):
		c.Status = "manual"
	default:
		c.Status = "pending"
		c.Due = min(t.Add(2*time.Second).UnixMilli(), c.First+6000)
	}
}

// Re-evaluate before replay so a retry or a selected quote cannot turn a
// complaint, payment notification or handoff into a sales suggestion.
func (w *Workspace) requiresHuman(c *conversation) bool {
	for _, id := range c.Sources {
		m := w.inboxByID(id)
		if m == nil || helpRequired.MatchString(m.Text) || requestsHuman(m.Text) || refuseContact.MatchString(m.Text) {
			return true
		}
	}
	return false
}

func comparisonResult(ctx context.Context, req domain.Request, o *domain.OptionComparison) domain.Result {
	span := observe.Begin(ctx, "tool", "compare_options")
	span.SetItems(len(o.Options))
	span.End("success", "")
	d := domain.Quote{Version: 1, CustomerID: req.Customer.ID, Title: "商品询价", Status: "draft", Date: req.Now.Format(ymd), Items: []domain.Item{}, Questions: []string{}, Warnings: []string{}}
	if req.Current != nil {
		d = *req.Current
	}
	if o.Question != "" {
		d.Questions = append(slices.Clone(d.Questions), o.Question)
	}
	return domain.Result{Engine: "local", Mode: "compare", Draft: d, Comparison: o, Reply: o.Reply, Trace: []domain.Step{{Tool: "分档核价", Detail: fmt.Sprintf("独立试算 %d 个方案，不合并数量", len(o.Options))}}}
}

func (w *Workspace) suggestion(ctx context.Context, c *conversation) (*domain.Result, string, error) {
	m := w.inboxByID(c.Latest)
	customer, ok := w.customer(c.CustomerID)
	if !ok || m == nil || m.Status != "open" {
		return nil, "closed", nil
	}
	at, err := time.Parse(time.RFC3339Nano, m.CreatedAt)
	if err != nil {
		return nil, "human", nil
	}
	if c.Pause != "" || c.NoContact || w.requiresHuman(c) {
		return nil, "human", nil
	}
	var current *domain.Quote
	if c.Selected != "" {
		_, v := w.quote(c.Selected)
		if v.CustomerID != m.CustomerID || v.Status == "won" || v.Status == "lost" || w.orderForQuote(v.ID) != nil {
			return nil, "select", nil
		}
		if ref := c.Reference; ref != nil && ref.ID == v.ID && (ref.Version != v.Version || ref.Revision != v.Revision || v.Status != "sent") {
			return nil, "select", nil
		}
		current = &v
	}
	var parts []string
	for _, key := range c.Sources {
		prev := w.inboxByID(key)
		if prev == nil || prev.Status != "open" || prev.CustomerID != customer.ID || prev.conversationID() != m.conversationID() {
			return nil, "human", nil
		}
		// A late correction can cross midnight. Do not silently move the
		// earlier customer's relative price date or contact window by a day.
		if len(c.Sources) > 1 {
			sent, parseErr := time.Parse(time.RFC3339Nano, prev.CreatedAt)
			if parseErr != nil || sent.In(zone).Format(ymd) != at.In(zone).Format(ymd) {
				return nil, "human", nil
			}
		}
		if quoteMarker.MatchString(prev.Text) {
			if current == nil {
				return nil, "select", nil
			}
			if !isReferenceOnly(prev.Text) {
				parts = append(parts, withoutReference(prev.Text))
			}
		} else {
			parts = append(parts, prev.Text)
		}
	}
	text := strings.Join(parts, "，")
	if len(text) > 12000 || len(parts) == 0 {
		return nil, "human", nil
	}
	if current == nil && reviseRequest.MatchString(parts[0]) {
		return nil, "select", nil
	}
	if current != nil && len(current.Items) > 1 && reviseRequest.MatchString(text) {
		found := false
		for _, it := range current.Items {
			p, ok := w.product(it.ProductID)
			if ok && mentionsProduct(text, p) {
				found = true
			}
		}
		if !found {
			return nil, "select", nil
		}
	}
	req := analysisRequest(*w, customer, current, text, at.In(zone))
	res, err := analyzeFragments(ctx, req, parts)
	if err != nil {
		return nil, "failed", err
	}
	res.MessageID = m.ID
	if ref := c.Reference; ref != nil && current != nil && ref.ID == current.ID {
		res.Trace = append([]domain.Step{{Tool: "核对引用报价", Detail: fmt.Sprintf("来信明确引用 %s，已核对客户和 V%d 版本。", current.ID, current.Version)}}, res.Trace...)
	}
	applyPreferences(w, customer.ID, &res, strings.Join(parts, "。"))
	if len(res.Draft.Items) == 0 && res.Comparison == nil && res.Draft.FollowUp == "" &&
		(res.Reply == "" || strings.Contains(res.Reply, "补充商品名称") || strings.Contains(res.Reply, "核对一下细节")) {
		return nil, "human", nil
	}
	if res.Reply == "" {
		return nil, "human", nil
	}
	if len(res.Draft.Questions) > 0 {
		return &res, "clarify", nil
	}
	if len(res.Draft.Warnings) > 0 {
		return &res, "review", nil
	}
	return &res, "ready", nil
}

// One local, bounded consumer. The wakeup channel is a hint, the durable
// head in the workspace is the job. Retries and startup scans use that head.
type assistTarget struct {
	store *Store
	team  string
}

func (r *workspaces) wakeAssist(s *Store, team string) {
	select {
	case r.jobs <- assistTarget{s, team}:
	default:
	}
}
func runAssist(ctx context.Context, r *workspaces, auth *authService, j *journal) {
	active := map[assistTarget]time.Time{}
	discover := func() {
		auth.mu.Lock()
		book, err := auth.loadBook()
		demo := auth.demo
		auth.mu.Unlock()
		if demo {
			active[assistTarget{r.base, "demo"}] = time.Time{}
		}
		if err != nil {
			return
		}
		for _, a := range book.Accounts {
			team := a.User.TeamID
			if team == "demo" || team == "_system" || !validJournalTeam(team) || (team == "legacy" && demo) {
				continue
			}
			if s, e := r.forMember(a.User); e == nil {
				active[assistTarget{s, team}] = time.Time{}
			}
		}
	}
	discover()
	tick := time.NewTicker(250 * time.Millisecond)
	scan := time.NewTicker(time.Minute)
	defer tick.Stop()
	defer scan.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case target := <-r.jobs:
			active[target] = time.Time{}
		case <-scan.C:
			discover()
		case <-tick.C:
			for target, due := range active {
				if ctx.Err() != nil {
					return
				}
				if now().Before(due) {
					continue
				}
				next := processAssist(ctx, target, j)
				if next.IsZero() {
					delete(active, target)
				} else {
					active[target] = next
				}
			}
		}
	}
}
func processAssist(ctx context.Context, target assistTarget, j *journal) time.Time {
	s := target.store
	w, err := s.read()
	if err != nil {
		return now().Add(10 * time.Second)
	}
	next := time.Time{}
	for key, c := range w.conversations {
		if c.Status != "pending" {
			continue
		}
		due := time.UnixMilli(c.Due)
		if now().Before(due) {
			if next.IsZero() || due.Before(next) {
				next = due
			}
			continue
		}
		executeSuggestion(ctx, target, j, w, key, c)
		return now().Add(200 * time.Millisecond)
	}
	return next
}
func executeSuggestion(ctx context.Context, t assistTarget, j *journal, w Workspace, key string, c *conversation) {
	ctx, run := observe.Start(ctx, "conversation")
	actor := Member{ID: "system", Role: "system", TeamID: t.team}
	rec := RunRecord{ActorID: actor.ID, ActorRole: actor.Role, Action: "suggest", MessageID: c.Latest, CustomerID: c.CustomerID, Engine: "local"}
	if m := w.inboxByID(c.Latest); m != nil {
		rec.ParentTraceID = m.TraceID
	}
	basis := w.basis(c.CustomerID, true)
	epoch, attempt := c.Epoch, c.Attempts
	res, status, problem := w.suggestion(ctx, c)
	if res != nil {
		res.TraceID = run.ID
		rec.quote(res.Draft)
		rec.Mode = res.Mode
	}
	if ctx.Err() != nil {
		return
	}
	s := t.store
	err := s.update(func(live *Workspace) error {
		job := live.conversations[key]
		if job == nil || job.Latest != c.Latest || job.Epoch != epoch || job.Status != "pending" || job.Attempts != attempt || live.basis(c.CustomerID, true) != basis {
			return stale
		}
		m := live.inboxByID(c.Latest)
		if m == nil || m.Status != "open" {
			live.activateRemaining(key, job, "")
			live.chats.Revision++
			return nil
		}
		job.Result = res
		job.Status = status
		if status == "select" {
			job.Selected, job.Reference = "", nil
		}
		job.Basis = live.conversationBasis(job)
		job.Attempts++
		if problem != nil && job.Attempts < 3 {
			job.Status = "pending"
			job.Due = now().Add([]time.Duration{2 * time.Second, 10 * time.Second}[job.Attempts-1]).UnixMilli()
		}
		live.chats.Revision++
		s.stageRun(live, j, actor, rec, run)
		return nil
	})
	out, code := "success", ""
	if err != nil {
		out, code = "error", "persist"
		if errors.Is(err, stale) {
			out, code = "cancelled", "stale"
		}
	}
	if problem != nil {
		out, code = "error", "local_analysis"
	}
	rec.Committed = err == nil
	rec.Trace = run.Finish(out, code)
	stored := j.append(t.team, rec) == nil
	if rec.Committed {
		s.acknowledge(run.ID, stored)
		s.wakeChat()
	}
	log.Printf("trace_id=%s op=conversation status=%s code=%s http=0 duration_ms=%.2f model_calls=%d tool_calls=%d stored=%t", run.ID, rec.Status, rec.Code, rec.DurationMS, rec.ModelCalls, rec.ToolCalls, stored)
}
