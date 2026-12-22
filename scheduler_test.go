package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"quoteflow/internal/domain"
	"slices"
	"sync"
	"testing"
	"time"
)

func reminderTime(t *testing.T, day string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation(ymd, day, zone)
	if err != nil {
		t.Fatal(err)
	}
	return d.Add(10 * time.Hour)
}

func TestReminderTransitionsAndPrivacy(t *testing.T) {
	t0 := reminderTime(t, "2026-12-14")
	w := Workspace{
		Customers: []domain.Customer{{ID: "c1", Name: "sample", Phone: "private-phone", Contact: "private-contact"}},
		Quotes: []domain.Quote{
			{ID: "q", CustomerID: "c1", Status: "sent", Title: "private-title", Note: "private-note", FollowUp: "2026-12-14"},
			{ID: "tomorrow", CustomerID: "c2", Status: "sent", FollowUp: "2026-12-15"},
			{ID: "closed", CustomerID: "c1", Status: "won", FollowUp: "2026-12-13"},
		},
		Products: []domain.Product{{ID: "stock", Name: "P", Stock: 2, Unit: "个"}},
		stock:    stockLedger{"stock": {{After: stockBalance{Unit: "个", Safety: 4}}}},
		Orders: []domain.Order{
			{ID: "o", CustomerID: "c1", Status: "reserved", Total: 244000, Deposit: 40000, Paid: 25001, Delivery: "2026-12-14"},
			{ID: "ship", Status: "reserved", Total: 100, Paid: 100, Delivery: "2026-12-15"},
		},
		CollectionPlans: map[string]CollectionPlan{"o": {DepositDue: "2026-12-14", FinalDue: "2026-12-14", Note: "private-plan"}},
	}
	viewer := Member{ID: "a", Role: "sales"}
	items := func() reminderPage { return w.reminderPage(viewer, t0, reminderPulse{}, false) }
	syncNow := func() bool { return w.syncReminders(w.reminderTargets(t0.Format(ymd)), t0, "fixed-trace") }
	if items().Pending != 4 || !syncNow() || syncNow() {
		t.Fatal("missing or repeated reminders")
	}
	start := items()
	if start.Unread != 4 || start.Pending != 0 || len(start.Items) != 4 {
		t.Fatalf("unexpected list %+v", start)
	}
	seen := map[string]bool{}
	for _, item := range start.Items {
		if item.ID == "" || seen[item.ID] || item.TraceID != "fixed-trace" {
			t.Fatal("event identity collision")
		}
		seen[item.ID] = true
	}
	data, _ := json.Marshal(start)
	if bytes.Contains(data, []byte("private-")) || !bytes.Contains(data, []byte("定金未收 149.99 元")) || !bytes.Contains(data, []byte("尾款未收 2040.00 元")) || !bytes.Contains(data, []byte("先核对定金")) {
		t.Fatal("unexpected public data or amount")
	}
	raw, _ := json.Marshal(w.reminders)
	if bytes.Contains(raw, []byte("private-")) || bytes.Contains(raw, []byte("sample")) {
		t.Fatal("stored user detail in stamp")
	}
	f := slices.IndexFunc(start.Items, func(r reminderItem) bool { return r.Kind == "follow" })
	if f < 0 {
		t.Fatal("no follow-up")
	}
	cmd := reminderCommand{Action: "read", ID: start.Items[f].ID, Status: "unread"}
	if err := w.changeReminder(cmd, viewer, t0, &RunRecord{}); err != nil {
		t.Fatal(err)
	}
	if items().Unread != 3 || w.reminderPage(Member{ID: "b"}, t0, reminderPulse{}, false).Unread != 4 {
		t.Fatal("another viewer inherited the mark")
	}
	w.Quotes = append(w.Quotes, domain.Quote{ID: "pause", Status: "sent", CustomerID: "c1", AwaitCustomer: true})
	if err := w.changeReminder(cmd, viewer, t0, &RunRecord{}); err != stale {
		t.Fatal("no stale protection for new contact hold")
	}
	for _, r := range items().Items {
		if (r.Key == "q" || r.Key == "o") && !r.Internal {
			t.Fatal("stale contact before rescan")
		}
	}
	if !syncNow() || items().Unread != 4 {
		t.Fatal("hold not projected")
	}
	for _, r := range items().Items {
		if (r.Key == "q" || r.Key == "o") && !r.Internal {
			t.Fatal("unprotected follow-up")
		}
	}
	w.Orders[0].Paid = 40000
	if !syncNow() || len(items().Items) != 4 {
		t.Fatal("missing dispatch or settled deposit still active")
	}
	w.Quotes[0].Status = "won"
	w.Orders[0].Status = "completed"
	w.Products[0].Stock = 4
	if len(items().Items) != 0 || !syncNow() || len(w.reminders) != 0 {
		t.Fatal("completion not projected or stale marker persisted")
	}
	t0 = t0.AddDate(0, 0, 1)
	if !syncNow() || items().Unread != 2 || syncNow() {
		t.Fatal("missing next day reminder")
	}
}

func TestReminderDeliveryOnceAndRestart(t *testing.T) {
	t0 := reminderTime(t, "2026-12-14")
	path := filepath.Join(t.TempDir(), "ws.json")
	store, err := openStore(path, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.update(func(w *Workspace) error {
		w.Quotes = []domain.Quote{{ID: "q", Status: "draft", FollowUp: "2026-12-14", Title: "private-title"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	j := newJournal(store)
	team := "legacy"
	ctx := context.Background()
	scan := func(ti time.Time) bool { return scanTeamReminders(ctx, store, j, team, ti) }
	var g sync.WaitGroup
	for range 5 {
		g.Add(1)
		go func() {
			defer g.Done()
			if !scan(t0) {
				t.Error("concurrent scheduler failed")
			}
		}()
	}
	g.Wait()
	w, err := store.read()
	if err != nil || len(w.reminders) != 1 || w.Revision != 3 {
		t.Fatalf("repeat commit: %v v%d", err, w.Revision)
	}
	who := Member{ID: "a", TeamID: team, Role: "sales"}
	row := w.reminderPage(who, t0, reminderPulse{}, false).Items[0]
	detail, err := j.get(team, row.TraceID)
	if err != nil || detail.Status != "success" || detail.ActorRole != "system" || detail.Action != "scheduler" || !detail.Committed || len(detail.Spans) != 1 {
		t.Fatalf("bad background Trace %+v %v", detail, err)
	}
	data, _ := json.Marshal(detail)
	if bytes.Contains(data, []byte("private-")) || bytes.Contains(data, []byte(row.Title)) {
		t.Fatal("reminder trace leak")
	}
	count := 0
	if _, err = j.scan(ctx, team, func(r RunRecord) bool { count++; return false }); err != nil || count != 1 {
		t.Fatal("idle or duplicate journal writes")
	}
	if err = store.update(func(w *Workspace) error {
		return w.changeReminder(reminderCommand{Action: "snooze", ID: row.ID, Status: "unread"}, who, t0, &RunRecord{})
	}); err != nil {
		t.Fatal(err)
	}
	store, err = openStore(path, "", false)
	if err != nil || !scan(t0.Add(29*time.Minute)) {
		t.Fatal("restart failed")
	}
	w, err = store.read()
	if err != nil || w.Revision != 4 || w.reminderPage(who, t0, reminderPulse{}, false).Items[0].Status != "later" {
		t.Fatal("snooze lost at restart")
	}
	if !scan(t0.Add(30 * time.Minute)) {
		t.Fatal("wake-up failed")
	}
	w, _ = store.read()
	if w.Revision != 5 || w.reminderPage(who, t0.Add(30*time.Minute), reminderPulse{}, false).Unread != 1 {
		t.Fatal("deferral did not expire")
	}
	if !scan(t0.AddDate(0, 0, 1)) || !scan(t0.AddDate(0, 0, 7)) {
		t.Fatal("overdue scan failed")
	}
	w, _ = store.read()
	late := w.reminderPage(who, t0.AddDate(0, 0, 7), reminderPulse{}, false).Items
	if w.Revision != 6 || len(late) != 1 || late[0].ID == row.ID {
		t.Fatal("overdue reminder should only be renewed once")
	}
}

func TestReminderTraceOutboxRecovery(t *testing.T) {
	store, err := openStore(filepath.Join(t.TempDir(), "ws.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	j := newJournal(store)
	// A directory in place of the log file simulates a local write failure.
	blocked := filepath.Join(j.path, "demo", day(0)+".jsonl")
	if err = os.MkdirAll(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	scan := func() bool { return scanTeamReminders(context.Background(), store, j, "demo", now()) }
	if scan() || !store.reminderHealth.get().Failed {
		t.Fatal("failure not reported")
	}
	w, err := store.read()
	if err != nil || len(w.pending) != 1 || len(w.reminders) == 0 {
		t.Fatal("missing durable pending trace")
	}
	if err = os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if !scan() || store.reminderHealth.get().Failed {
		t.Fatal("recovery failed")
	}
	d, err := j.get("demo", w.pending[0].ID)
	if err != nil || !d.Recovered || !d.Committed || d.ActorRole != "system" {
		t.Fatal("recovery lost or repeated event")
	}
	after, _ := store.read()
	if after.Revision != w.Revision || len(after.reminders) != len(w.reminders) {
		t.Fatal("recovery should not replay business state")
	}
}

func TestReminderRegisteredTeamsWithoutSessions(t *testing.T) {
	f := newAuthFixture(t, true)
	x, _ := f.authCall(nil, "/register", testRegistration("remindera"), 200)
	y, _ := f.authCall(nil, "/register", testRegistration("reminderb"), 200)
	reg := &workspaces{base: f.store, teams: map[string]*Store{}}
	for _, u := range []*Member{x.User, y.User} {
		s, e := reg.forMember(*u)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.update(func(w *Workspace) error {
			w.Quotes = []domain.Quote{{ID: "same", Status: "sent", FollowUp: day(-2)}}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	auth := newAuth(f.store)
	registry := &workspaces{base: f.store, teams: map[string]*Store{}}
	j := newJournal(f.store)
	if !sweepReminders(context.Background(), registry, auth, j, now()) {
		t.Fatal("sweep failed")
	}
	read := func(u *Member) reminderItem {
		s, e := registry.forMember(*u)
		if e != nil {
			t.Fatal(e)
		}
		w, e := s.read()
		if e != nil || len(w.reminders) != 1 {
			t.Fatal("team missing")
		}
		return w.reminderPage(*u, now(), reminderPulse{}, false).Items[0]
	}
	a, b := read(x.User), read(y.User)
	if a.ID == b.ID || a.TraceID == b.TraceID {
		t.Fatal("workspaces mixed")
	}
	if _, e := j.get(y.User.TeamID, a.TraceID); e == nil {
		t.Fatal("cross-team trace")
	}
	base, _ := f.store.read()
	if len(base.reminders) == 0 || len(auth.sessions) != 0 {
		t.Fatal("demo not scanned or sessions required")
	}
}

func TestReminderHTTPIdempotentAndIsolated(t *testing.T) {
	a := localAPI(t)
	a.call("reminders", map[string]string{"action": "scan", "user": "other"}, 400)
	a.call("reminders", map[string]string{"action": "scan"}, 200)
	before := a.state()
	list := func() reminderPage { return decoded[reminderPage](t, a.call("reminders", nil, 200)) }
	v := list()
	if v.Unread < 1 || v.Unread != len(v.Items) {
		t.Fatal("bad list")
	}
	if bytes.Contains(a.call("state", nil, 200), []byte(v.Items[0].ID)) {
		t.Fatal("workspace exposed scheduler state")
	}
	summary := decoded[reminderPage](t, a.call("reminders?summary=1", nil, 200))
	if len(summary.Items) != 0 || summary.Unread != v.Unread {
		t.Fatal("summary leaked details")
	}
	a.call("reminders", map[string]string{"action": "scan"}, 200)
	if a.state().Revision != before.Revision {
		t.Fatal("idle scan updated workspace")
	}
	row := v.Items[0]
	read := reminderCommand{Action: "read", ID: row.ID, Status: "unread"}
	a.call("reminders", read, 200)
	a.call("reminders", read, 409)
	if list().Unread != v.Unread-1 {
		t.Fatal("stale read changed counters")
	}
	a.call("reminders", reminderCommand{Action: "restore", ID: row.ID, Status: "read"}, 200)
	if list().Unread != v.Unread {
		t.Fatal("mark not restored")
	}
	a.call("reminders", reminderCommand{Action: "restore", ID: "unknown", Status: "read"}, 409)
	a.cookie = nil
	a.call("reminders", nil, 401)
}

func TestReminderRuntimeStartAndStop(t *testing.T) {
	s, err := openStore(filepath.Join(t.TempDir(), "ws.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	j := newJournal(s)
	registry := &workspaces{base: s, teams: map[string]*Store{}}
	a := newAuth(s)
	t.Setenv("QUOTEFLOW_DISABLE_REMINDERS", "1")
	runReminders(context.Background(), registry, a, j)
	if s.reminderHealth.get().CheckedAt != "" {
		t.Fatal("disabled scheduler started")
	}
	t.Setenv("QUOTEFLOW_DISABLE_REMINDERS", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); runReminders(ctx, registry, a, j) }()
	until := time.Now().Add(4 * time.Second)
	for s.reminderHealth.get().CheckedAt == "" && time.Now().Before(until) {
		time.Sleep(5 * time.Millisecond)
	}
	if s.reminderHealth.get().CheckedAt == "" {
		t.Fatal("missing startup sweep")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("scheduler did not stop")
	}
}
