package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"quoteflow/internal/domain"
)

func quietSample(today time.Time) Workspace {
	earlier := today.AddDate(0, 0, -4)
	return Workspace{
		Customers:     []domain.Customer{{ID: "a", Name: "甲", Contact: "甲方"}, {ID: "b", Name: "乙"}},
		Quotes:        []domain.Quote{{ID: "QT-1001", Version: 1, Revision: 4, CustomerID: "a", ClientName: "甲", ClientContact: "甲方", Status: "sent", Date: earlier.Format(ymd), SentAt: earlier.Format(time.RFC3339), FollowUp: today.Format(ymd)}},
		Messages:      []inboxMessage{{ID: "first", Channel: "web", RoomID: "room", CustomerID: "a", Status: "replied", CreatedAt: earlier.Add(-time.Hour).Format(time.RFC3339), QuoteID: "QT-1001", Version: 1, Text: "测试客户隐私"}},
		chats:         chatBook{Rooms: []chatRoom{{ID: "room", CustomerID: "a", Lines: []chatLine{{MessageID: "first"}}}}},
		conversations: map[string]*conversation{"room": {CustomerID: "a", Latest: "first", Sources: []string{"first"}, Status: "done"}},
		preferences:   []preference{{ID: "p", CustomerID: "a", MessageID: "first", Label: prefWeekday, Status: "confirmed"}},
	}
}

func TestQuietPersonalEligibilityAndContactBoundaries(t *testing.T) {
	today := reminderTime(t, "2026-12-15")
	due := today.Format(ymd)
	solo := Member{ID: "me", Role: "admin", Personal: true}
	baseline := quietSample(today)
	targets := baseline.agenda(solo, due)
	if len(targets) != 1 || targets[0].Kind != "quiet" || targets[0].MessageID != "first" || targets[0].RoomID != "room" || !strings.Contains(targets[0].Detail, prefWeekday) || !strings.Contains(targets[0].Detail, "4 天") {
		t.Fatalf("missing contextual reminder %+v", targets)
	}
	if row := baseline.agenda(Member{ID: "owner", Role: "admin"}, due); len(row) != 1 || row[0].Kind != "follow" {
		t.Fatal("team policy changed")
	}
	if data, _ := json.Marshal(targets); strings.Contains(string(data), "测试客户隐私") || strings.Contains(string(data), "甲方") {
		t.Fatal("leaked message or contact detail")
	}
	for _, tc := range []struct {
		name   string
		change func(*Workspace)
	}{
		{"demo", func(w *Workspace) { w.Demo = true }},
		{"not yet due", func(w *Workspace) { w.Quotes[0].FollowUp = "2026-12-16" }},
		{"already handled", func(w *Workspace) { w.Quotes[0].FollowUp = "" }},
		{"too soon", func(w *Workspace) { w.Quotes[0].SentAt = "2026-12-13T00:00:00+08:00" }},
		{"invalid sent time", func(w *Workspace) { w.Quotes[0].SentAt = "bad" }},
		{"customer missing", func(w *Workspace) { w.Customers = w.Customers[1:] }},
		{"contact changed", func(w *Workspace) { w.Customers[0].Contact = "新联系人" }},
		{"won", func(w *Workspace) { w.Quotes[0].Status = "won" }},
		{"lost", func(w *Workspace) { w.Quotes[0].Status = "lost" }},
		{"await customer", func(w *Workspace) { w.Quotes[0].AwaitCustomer = true }},
		{"await on sibling", func(w *Workspace) {
			w.Quotes = append(w.Quotes, domain.Quote{ID: "sibling", CustomerID: "a", Status: "draft", AwaitCustomer: true})
		}},
		{"newer draft", func(w *Workspace) {
			w.Quotes = append(w.Quotes, domain.Quote{ID: "draft", CustomerID: "a", Status: "draft", Date: "2026-12-14"})
		}},
		{"newer quote", func(w *Workspace) {
			w.Quotes = append(w.Quotes, domain.Quote{ID: "second", CustomerID: "a", Status: "sent", SentAt: "2026-12-13T00:00:00+08:00"})
		}},
		{"new order", func(w *Workspace) {
			w.Orders = []domain.Order{{ID: "o", CustomerID: "a", CreatedAt: "2026-12-14T00:00:00+08:00", Status: "completed"}}
		}},
		{"open order", func(w *Workspace) {
			w.Orders = []domain.Order{{ID: "o", CustomerID: "a", CreatedAt: "2026-11-01T00:00:00+08:00", Status: "reserved"}}
		}},
		{"recent followup", func(w *Workspace) {
			w.Logs = []Entry{{CustomerID: "a", Action: "调整跟进", At: today.Format(time.RFC3339)}}
		}},
		{"customer response", func(w *Workspace) {
			w.Messages = append(w.Messages, inboxMessage{CustomerID: "a", Channel: "email", Status: "replied", CreatedAt: today.Format(time.RFC3339)})
		}},
		{"customer response archived", func(w *Workspace) {
			w.Messages = append(w.Messages, inboxMessage{CustomerID: "a", Channel: "email", Status: "archived", CreatedAt: today.Format(time.RFC3339)})
		}},
		{"outbound reply", func(w *Workspace) { w.Messages[0].RepliedAt = today.Format(time.RFC3339) }},
		{"refusal", func(w *Workspace) { w.Messages[0].Text = "不要再联系我" }},
		{"customer controls followup", func(w *Workspace) { w.Messages[0].Text = "这周不用催我，下周三我联系你" }},
		{"recent unlinked pause", func(w *Workspace) { w.Messages[0].QuoteID = ""; w.Messages[0].Text = "先等我回复" }},
		{"delivery uncertain", func(w *Workspace) { w.Messages[0].Delivery = "unknown" }},
		{"paused conversation", func(w *Workspace) { w.conversations["room"].Pause = "已暂停辅助" }},
		{"refusal in another room", func(w *Workspace) { w.conversations["other"] = &conversation{CustomerID: "a", NoContact: true} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quietSample(today)
			tc.change(&w)
			for _, r := range w.agenda(solo, due) {
				if r.Kind == "quiet" {
					t.Fatal("silence incorrectly inferred")
				}
			}
		})
	}
	w := quietSample(today)
	w.Messages = append(w.Messages, inboxMessage{CustomerID: "b", Text: "请不要再联系我", Status: "open", CreatedAt: today.Format(time.RFC3339)})
	w.conversations["another"] = &conversation{CustomerID: "b", NoContact: true}
	w.Orders = []domain.Order{{ID: "other", CustomerID: "b", Status: "reserved"}}
	w.preferences[0].ExpiresOn = "2026-12-14"
	w.preferences = append(w.preferences, preference{CustomerID: "b", Status: "confirmed", Label: prefPM})
	w.chats.Rooms[0].CustomerID = "b"
	rows := w.agenda(solo, due)
	i := slices.IndexFunc(rows, func(row agendaItem) bool { return row.Kind == "quiet" })
	if i < 0 || rows[i].RoomID != "" || rows[i].MessageID != "" || strings.Contains(rows[i].Detail, "电话") {
		t.Fatal("foreign message, preference, or restriction leaked across customers")
	}
}

func TestQuietWorkerSnoozeAndFinish(t *testing.T) {
	f := teamTestServer(t)
	owner := f.personalUser("owner")
	_ = owner.state() // materialize the isolated workspace before seeding
	actor := decoded[accountView](t, owner.call("auth", nil, 200)).User
	path := filepath.Join(f.store.path+".teams", actor.TeamID+".json")
	store := &Store{path: path}
	today := now()
	if err := store.update(func(w *Workspace) error {
		v := quietSample(today)
		v.Revision, v.assistEnabled = w.Revision, true
		*w = v
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	original, _ := store.read()
	registry := &workspaces{base: f.store, teams: map[string]*Store{}}
	j := newJournal(f.store)
	if !sweepReminders(context.Background(), registry, newAuth(f.store), j, today) {
		t.Fatal("worker failed")
	}
	list := func() []reminderItem { return decoded[reminderPage](t, owner.call("reminders", nil, 200)).Items }
	rows := list()
	if len(rows) != 1 || rows[0].Kind != "quiet" || rows[0].Status != "unread" {
		t.Fatalf("wrong reminder list %+v", rows)
	}
	first := rows[0]
	do := func(action, status string, expected int) {
		t.Helper()
		owner.call("reminders", reminderCommand{ID: first.ID, Action: action, Status: status}, expected)
	}
	do("snooze", "unread", 200)
	do("done", "unread", 409)
	if list()[0].Status != "later" {
		t.Fatal("snooze lost")
	}
	after, _ := store.read()
	if page := after.reminderPage(*actor, today.Add(31*time.Minute), reminderPulse{}, false); page.Unread != 1 || page.Items[0].ID != first.ID {
		t.Fatal("snooze did not expire")
	}
	do("restore", "later", 200)
	do("read", "unread", 200)
	if !sweepReminders(context.Background(), registry, newAuth(f.store), j, today) {
		t.Fatal("second worker pass failed")
	}
	if len(list()) != 1 || list()[0].Status != "read" || list()[0].ID != first.ID {
		t.Fatal("worker reset read state")
	}
	do("done", "read", 200)
	do("done", "read", 409)
	final, _ := store.read()
	if len(list()) != 0 || len(final.reminders) != 0 || final.Quotes[0].FollowUp != "" || final.Quotes[0].Status != "sent" || final.Quotes[0].Revision != original.Quotes[0].Revision+1 {
		t.Fatal("finished follow-up returned")
	}
	if !reflect.DeepEqual(original.Messages, final.Messages) || !reflect.DeepEqual(original.chats, final.chats) {
		t.Fatal("reminder contacted customer")
	}
	if len(final.Logs) != 1 || final.Logs[0].ActorID != owner.userID || final.Logs[0].Action != "完成跟进" {
		t.Fatal("missing business log")
	}
	rec := readRecord(t, owner, final.Logs[0].TraceID)
	if rec.Operation != "reminders" || rec.Action != "done" || rec.ParentTraceID != first.TraceID || rec.QuoteID != "QT-1001" || rec.CustomerID != "a" || rec.ModelCalls != 0 || !rec.Committed {
		t.Fatal("missing action trace")
	}
}

func TestQuietStaleAndSingleCustomer(t *testing.T) {
	today := reminderTime(t, "2026-12-15")
	owner := Member{ID: "owner", Role: "admin", Personal: true}
	w := quietSample(today)
	older := w.Quotes[0]
	older.ID = "prior"
	older.SentAt = "2026-12-08T10:00:00+08:00"
	w.Quotes = append(w.Quotes, older)
	if err := w.changeReminder(reminderCommand{Action: "scan"}, owner, today, &RunRecord{}); err != nil {
		t.Fatal(err)
	}
	list := w.reminderPage(owner, today, reminderPulse{}, false)
	quiet := slices.DeleteFunc(slices.Clone(list.Items), func(r reminderItem) bool { return r.Kind != "quiet" })
	if len(quiet) != 1 || quiet[0].Key != "QT-1001" {
		t.Fatal("duplicate quiet reminders for one customer")
	}
	cmd := reminderCommand{ID: quiet[0].ID, Status: "unread", Action: "done"}
	w.Quotes[0].Revision++
	if err := w.changeReminder(cmd, owner, today, &RunRecord{}); err != stale {
		t.Fatal("old reminder closed a revised quote")
	}
	w.Quotes[0].Revision--
	w.Messages[0].CreatedAt = today.Format(time.RFC3339)
	if err := w.changeReminder(cmd, owner, today, &RunRecord{}); err != stale || w.Quotes[0].FollowUp == "" {
		t.Fatal("new inbound did not invalidate old action")
	}
}
