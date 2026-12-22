package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/observe"
)

// Persist only live reminder identities and acknowledgements. Every read
// joins back to current business data to avoid exposing an obsolete balance,
// a closed quote, or a contact recommendation after a customer asks to wait.
type reminderState map[string]reminderStamp

type reminderStamp struct {
	ID      string                  `json:"id"`
	At      string                  `json:"at"`
	TraceID string                  `json:"traceId"`
	Marks   map[string]reminderMark `json:"marks,omitempty"`
}

type reminderMark struct {
	Read  bool  `json:"read,omitempty"`
	Until int64 `json:"until,omitempty"`
}

// The heartbeat is not a business change. Idle minutes never rewrite a workspace.
type reminderHealth struct {
	mu   sync.RWMutex
	last reminderPulse
}

type reminderPulse struct {
	CheckedAt string `json:"checkedAt,omitempty"`
	Failed    bool   `json:"failed"`
	TraceID   string `json:"traceId,omitempty"`
}

func (h *reminderHealth) get() reminderPulse {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.last
}

func (h *reminderHealth) set(p reminderPulse) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last = p
}

type reminderTarget struct {
	agendaItem
	event string
}

func (w *Workspace) reminderTargets(today string) []reminderTarget {
	return w.workspaceTargets(today, false)
}
func (w *Workspace) workspaceTargets(today string, personal bool) []reminderTarget {
	var out []reminderTarget
	add := func(row agendaItem, part string) {
		// Renew once on overdue transition or a change in contact restrictions.
		// An outstanding amount changing alone must not keep resetting "read".
		parts := []string{row.Kind, row.Key, row.Due, part}
		if row.Internal {
			parts = append(parts, "internal")
		}
		if row.Kind != "quiet" && row.Due != "" && row.Due < today {
			parts = append(parts, "late")
		}
		out = append(out, reminderTarget{row, tokenHash(strings.Join(parts, "\x00"))})
	}
	for _, row := range w.agenda(Member{Personal: personal}, today) {
		switch row.Kind {
		case "quiet":
			add(row, row.followIdentity)
		case "follow", "restock":
			add(row, "")
		case "ship":
			if row.Due != "" && row.Due <= today {
				add(row, "")
			}
		}
	}
	// Deposit and balance can be due on the same day. Use the actual instalment
	// identity, not the translated text or the whole outstanding order balance.
	for _, r := range w.receivables(today).Rows {
		if r.Due == "" || r.Due > today || !validCollectionDate(r.Due) {
			continue
		}
		row := agendaItem{Kind: "collect", Key: r.OrderID, Title: r.Customer, Detail: r.Kind + "未收 " + agendaYuan(r.Amount-r.Paid), Due: r.Due, Priority: 20}
		if r.Due < today {
			row.Priority = 10
		}
		if r.Blocked != "" {
			row.Internal = true
			row.Priority = 40
			row.Detail += " · " + r.Blocked
		}
		add(row, r.Kind)
	}
	slices.SortStableFunc(out, func(a, b reminderTarget) int {
		if a.Priority != b.Priority {
			return a.Priority - b.Priority
		}
		return strings.Compare(a.Due, b.Due)
	})
	return out
}

func (w *Workspace) syncReminders(due []reminderTarget, t time.Time, trace string) bool {
	next := make(reminderState, len(due))
	changed := len(w.reminders) != len(due)
	for _, target := range due {
		stamp, ok := w.reminders[target.event]
		if !ok {
			stamp = reminderStamp{ID: id("REM-"), At: t.Format(time.RFC3339), TraceID: trace}
			changed = true
		}
		for member, mark := range stamp.Marks {
			if mark.Until > 0 && mark.Until <= t.Unix() {
				delete(stamp.Marks, member)
				changed = true
			}
		}
		next[target.event] = stamp
	}
	if changed {
		w.reminders = next
	}
	return changed
}

func reminderViewer(who Member) string {
	// A viewer in a real team has a stable account. Demo logins use random IDs
	// and share all business data, so use one durable mark for the demo too.
	if who.Role == "demo" {
		return "demo"
	}
	return who.ID
}

type reminderItem struct {
	agendaItem
	ID      string `json:"id"`
	At      string `json:"at"`
	TraceID string `json:"traceId"`
	Status  string `json:"status"`
	Until   string `json:"until,omitempty"`
}

type reminderPage struct {
	Pulse   reminderPulse  `json:"pulse"`
	Today   string         `json:"today"`
	Unread  int            `json:"unread"`
	Pending int            `json:"pending"`
	Items   []reminderItem `json:"items"`
}

func (w *Workspace) reminderPage(who Member, t time.Time, pulse reminderPulse, summary bool) reminderPage {
	page := reminderPage{Pulse: pulse, Today: t.Format(ymd), Items: []reminderItem{}}
	for _, target := range w.workspaceTargets(page.Today, who.Personal) {
		stamp, ok := w.reminders[target.event]
		if !ok {
			page.Pending++
			continue
		}
		row := reminderItem{agendaItem: target.agendaItem, ID: stamp.ID, TraceID: stamp.TraceID, At: stamp.At}
		mark := stamp.Marks[reminderViewer(who)]
		switch {
		case mark.Read:
			row.Status = "read"
		case mark.Until > t.Unix():
			row.Status = "later"
			row.Until = time.Unix(mark.Until, 0).In(zone).Format(time.RFC3339)
		default:
			row.Status = "unread"
			page.Unread++
		}
		if !summary {
			page.Items = append(page.Items, row)
		}
	}
	return page
}

type reminderCommand struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Status string `json:"status"`
}

var unchangedReminders = errors.New("reminders unchanged")

func (w *Workspace) changeReminder(in reminderCommand, who Member, t time.Time, run *RunRecord) error {
	if who.ID == "" || (who.Role == "demo") != w.Demo {
		return denied
	}
	due := w.workspaceTargets(t.Format(ymd), who.Personal)
	run.ItemCount = len(due)
	if in.Action == "scan" {
		run.Action = "scan"
		if !w.syncReminders(due, t, run.ID) {
			return unchangedReminders
		}
		return nil
	}
	viewer := reminderViewer(who)
	for _, target := range due {
		stamp, ok := w.reminders[target.event]
		if !ok || stamp.ID != in.ID {
			continue
		}
		mark := stamp.Marks[viewer]
		status := "unread"
		if mark.Read {
			status = "read"
		} else if mark.Until > t.Unix() {
			status = "later"
		}
		if status != in.Status {
			return stale
		}
		if stamp.Marks == nil {
			stamp.Marks = map[string]reminderMark{}
		}
		switch in.Action {
		case "done":
			run.Action, run.ParentTraceID, run.ItemCount = in.Action, stamp.TraceID, 1
			return w.finishQuiet(target, who, run)
		case "read":
			if status == "read" {
				return stale
			}
			stamp.Marks[viewer] = reminderMark{Read: true}
		case "snooze":
			if status != "unread" {
				return stale
			}
			stamp.Marks[viewer] = reminderMark{Until: t.Add(30 * time.Minute).Unix()}
		case "restore":
			if status == "unread" {
				return stale
			}
			delete(stamp.Marks, viewer)
		default:
			return errors.New("请选择有效的提醒操作")
		}
		run.Action, run.ParentTraceID, run.ItemCount = in.Action, stamp.TraceID, 1
		if target.Kind == "follow" || target.Kind == "quiet" {
			run.QuoteID = target.Key
		}
		if target.Kind == "collect" || target.Kind == "ship" {
			run.OrderID = target.Key
		}
		w.reminders[target.event] = stamp
		return nil
	}
	return stale
}

func mountReminders(api *gin.RouterGroup) {
	api.GET("/reminders", func(c *gin.Context) {
		sc := scope(c)
		w, err := sc.store.read()
		if err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "提醒暂时无法读取，请检查工作区后重试。"})
			return
		}
		c.JSON(200, w.reminderPage(sc.actor, now(), sc.store.reminderHealth.get(), c.Query("summary") == "1"))
	})
	api.POST("/reminders", func(c *gin.Context) {
		var in reminderCommand
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		dec.DisallowUnknownFields()
		if c.ContentType() != "application/json" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			fail(c, errors.New("请检查提醒操作与编号"))
			return
		}
		sc := scope(c)
		s := sc.store
		ctx := c.Request.Context()
		span := observe.Begin(ctx, "store", "update_reminders")
		var rejected error
		err := s.update(func(w *Workspace) error {
			if rejected = w.changeReminder(in, sc.actor, now(), record(c)); rejected != nil {
				return rejected
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.stageTrace(c, w)
			return nil
		})
		if err == nil {
			record(c).Committed = true
		} else if !errors.Is(err, unchangedReminders) {
			s.acknowledge(record(c).ID, false)
			if rejected == nil && !errors.Is(err, stale) {
				record(c).Code = "persist"
			}
			span.End("error", "reminder_update")
			fail(c, err)
			return
		}
		span.End("success", "")
		c.JSON(200, gin.H{"changed": err == nil})
	})
}

// Run one atomic reconciliation per workspace. A no-op checks the durable
// outbox after a crash, but never writes the workspace or an idle trace.
func scanTeamReminders(ctx context.Context, s *Store, j *journal, team string, t time.Time) bool {
	return scanWorkspaceReminders(ctx, s, j, team, t, false)
}
func scanWorkspaceReminders(ctx context.Context, s *Store, j *journal, team string, t time.Time, personal bool) bool {
	ctx, run := observe.Start(ctx, "reminders")
	span := observe.Begin(ctx, "scheduler", "scan_due")
	actor := Member{ID: "system", Role: "system", TeamID: team}
	rec := RunRecord{ActorID: actor.ID, ActorRole: actor.Role, Action: "scheduler"}
	failedOutbox := false
	err := s.update(func(w *Workspace) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		due := w.workspaceTargets(t.Format(ymd), personal)
		rec.ItemCount = len(due)
		span.SetItems(len(due))
		if !w.syncReminders(due, t, run.ID) {
			for _, undelivered := range s.undelivered(j, team, w.pending) {
				if !s.sending[undelivered.ID] {
					failedOutbox = true
					break
				}
			}
			return unchangedReminders
		}
		s.stageRun(w, j, actor, rec, run)
		return nil
	})
	previous := s.reminderHealth.get()
	pulse := reminderPulse{CheckedAt: t.Format(time.RFC3339), TraceID: previous.TraceID}
	if errors.Is(err, unchangedReminders) && !failedOutbox && !previous.Failed {
		s.reminderHealth.set(pulse)
		return true
	}
	state, code := "success", ""
	switch {
	case failedOutbox:
		state, code = "error", "journal"
	case errors.Is(err, stale):
		state, code = "error", "stale"
	case err != nil && !errors.Is(err, unchangedReminders):
		state, code = "error", "persist"
	}
	if err != nil {
		s.acknowledge(run.ID, false)
	}
	span.End(state, code)
	rec.Trace = run.Finish(state, code)
	rec.Committed = err == nil
	stored := j.append(team, rec) == nil
	if rec.Committed {
		s.acknowledge(run.ID, stored)
	}
	pulse.Failed = state == "error" || !stored
	if stored {
		pulse.TraceID = run.ID
	} else {
		pulse.TraceID = ""
	}
	s.reminderHealth.set(pulse)
	logReminderRun(rec, stored)
	return !pulse.Failed
}

func logReminderRun(r RunRecord, stored bool) {
	log.Printf("trace_id=%s op=reminders status=%s code=%s http=0 duration_ms=%.2f model_calls=0 tool_calls=0 stored=%t", r.ID, r.Status, r.Code, r.DurationMS, stored)
}

func reminderDiscoveryFailure(ctx context.Context, j *journal, code string) {
	_, run := observe.Start(ctx, "reminders")
	r := RunRecord{ActorID: "system", ActorRole: "system", Action: "scheduler", Trace: run.Finish("error", code)}
	logReminderRun(r, j.append("_system", r) == nil)
}

func sweepReminders(ctx context.Context, registry *workspaces, auth *authService, j *journal, t time.Time) bool {
	// Release the account lock before touching any workspace or its journal.
	auth.mu.Lock()
	book, err := auth.loadBook()
	demo := auth.demo
	auth.mu.Unlock()
	good := err == nil
	if !good {
		reminderDiscoveryFailure(ctx, j, "accounts")
	}
	if demo && ctx.Err() == nil {
		if !scanTeamReminders(ctx, registry.base, j, "demo", t) {
			good = false
		}
	}
	if err != nil {
		return false
	}
	seen := map[string]bool{}
	for _, a := range book.Accounts {
		if ctx.Err() != nil {
			return false
		}
		team := a.User.TeamID
		if seen[team] {
			continue
		}
		seen[team] = true
		if !validJournalTeam(team) || team == "demo" || team == "_system" || (team == "legacy" && demo) {
			reminderDiscoveryFailure(ctx, j, "team")
			good = false
			continue
		}
		s, e := registry.forMember(a.User)
		if e != nil {
			reminderDiscoveryFailure(ctx, j, "workspace")
			good = false
			continue
		}
		if !scanWorkspaceReminders(ctx, s, j, team, t, a.User.Personal) {
			good = false
		}
	}
	return good
}

// No browser session, credentials, customer contact or outbound provider is
// needed. Scans run sequentially. Retrying re-derives the work, never replays
// a receipt, a shipment or an external send.
func runReminders(ctx context.Context, registry *workspaces, auth *authService, history *journal) {
	if os.Getenv("QUOTEFLOW_DISABLE_REMINDERS") == "1" {
		return
	}
	wait := 5 * time.Second
	for ctx.Err() == nil {
		delay := time.Minute
		if sweepReminders(ctx, registry, auth, history, now()) {
			wait = 5 * time.Second
		} else {
			delay = wait
			wait = min(wait*2, time.Minute)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
