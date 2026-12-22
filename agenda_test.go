package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

const agendaToday = "2026-12-14"

func TestAgendaWorkspaceProjection(t *testing.T) {
	w := Workspace{
		Customers: []domain.Customer{{ID: "c", Name: "青禾", Phone: "private-phone", Contact: "private-contact", Note: "private-note"}},
		Messages: []inboxMessage{
			{ID: "new", CustomerID: "c", Channel: "email", Status: "open", Text: "private-text", Reply: "private-reply", Sender: "private-sender", Subject: "private-subject"},
			{ID: "closed", Status: "replied"}, {ID: "archive", Status: "archived"},
		},
		Quotes: []domain.Quote{
			{ID: "review", CustomerID: "c", Title: "private-title", Status: "pending", Total: 10201, Version: 3, AuthorID: "author", SubmittedBy: "sales"},
			{ID: "today", CustomerID: "c", Status: "sent", FollowUp: agendaToday, Note: "private-sales-note"},
			{ID: "tomorrow", Status: "sent", FollowUp: "2026-12-15"},
			{ID: "won", Status: "won", FollowUp: agendaToday},
			{ID: "lost", Status: "lost", FollowUp: agendaToday},
		},
		Products: []domain.Product{
			{ID: "low", Name: "纸袋", Unit: "个", Stock: 30, Reserved: 20},
			{ID: "off", Name: "未设阈值", Unit: "个", Stock: 0},
			{ID: "ok", Name: "库存充足", Unit: "个", Stock: 15},
		},
		stock: stockLedger{
			"low": {{After: stockBalance{Unit: "个", Safety: 15}}},
			"ok":  {{After: stockBalance{Unit: "个", Safety: 15}}},
		},
		Orders: []domain.Order{
			{ID: "paid", CustomerID: "c", Status: "reserved", Total: 20000, Paid: 20000, Delivery: agendaToday},
			{ID: "shipped", CustomerID: "c", Status: "shipped", Total: 30001, Deposit: 1000, Paid: 30000},
			{ID: "cancelled", Status: "cancelled", Total: 200, Paid: 0},
			{ID: "done", Status: "completed", Total: 200, Paid: 200},
		},
		CollectionPlans: map[string]CollectionPlan{
			"shipped":   {FinalDue: "2026-12-13", Note: "private-plan", OwnerName: "private-owner"},
			"cancelled": {FinalDue: agendaToday},
		},
	}
	snapshot := func() string {
		t.Helper()
		data, err := json.Marshal(storedWorkspace{Workspace: w, Stock: w.stock})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := snapshot()
	who := Member{ID: "approver", Role: "reviewer"}
	got := w.agenda(who, agendaToday)
	if len(got) != 6 || !slices.Equal(got, w.agenda(who, agendaToday)) || snapshot() != before {
		t.Fatalf("inconsistent or mutating agenda %+v", got)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "private-") {
		t.Fatal("raw content, contact information or internal notes leaked")
	}
	want := map[string][2]string{
		"message": {"new", "草稿"},
		"review":  {"review", "102.01 元"},
		"follow":  {"today", "今日"},
		"restock": {"low", "补货 5 个"},
		"ship":    {"paid", "全款"},
		"collect": {"shipped", "尾款未收 0.01 元"},
	}
	for i, r := range got {
		if i > 0 && r.Priority < got[i-1].Priority {
			t.Fatal("wrong priority order")
		}
		title := "青禾"
		if r.Kind == "restock" {
			title = "纸袋"
		}
		if r.Title != title || r.Key != want[r.Kind][0] || !strings.Contains(r.Detail, want[r.Kind][1]) || r.Internal {
			t.Fatalf("unexpected item %+v", r)
		}
		delete(want, r.Kind)
	}
	if len(want) > 0 || got[0].Due != "2026-12-13" || got[1].Due != agendaToday {
		t.Fatal("bad chronology or missing task")
	}
}

func TestAgendaReviewScope(t *testing.T) {
	w := Workspace{Quotes: []domain.Quote{{ID: "pending", Version: 1, Status: "pending", AuthorID: "writer", SubmittedBy: "sender"}}}
	for _, tc := range []struct {
		demo     bool
		role, id string
		want     int
	}{
		{false, "sales", "other", 0},
		{false, "admin", "writer", 0},
		{false, "reviewer", "sender", 0},
		{false, "admin", "other", 1},
		{false, "reviewer", "other", 1},
		{false, "demo", "other", 0},
		{true, "demo", "writer", 1},
		{true, "admin", "other", 0},
	} {
		w.Demo = tc.demo
		got := w.agenda(Member{ID: tc.id, Role: tc.role}, agendaToday)
		if got == nil || len(got) != tc.want {
			t.Fatalf("unexpected review for %+v: %+v", tc, got)
		}
	}
	// Legacy pending quotes can be returned to the author but not approved.
	w.Demo = false
	w.Quotes[0].SubmittedBy = ""
	got := w.agenda(Member{ID: "other", Role: "admin"}, agendaToday)
	if len(got) != 1 || !strings.Contains(got[0].Detail, "退回") {
		t.Fatal("legacy review should require resubmission")
	}
}

func TestAgendaSplitPaymentAndDispatch(t *testing.T) {
	w := Workspace{
		Orders: []domain.Order{
			{ID: "split", Status: "reserved", Total: 244000, Deposit: 40000, Paid: 25001},
			{ID: "full", Status: "reserved", Total: 1000, Paid: 999},
			{ID: "no-date", Status: "reserved", Total: 1000},
			{ID: "future", Status: "reserved", Total: 1000},
		},
		CollectionPlans: map[string]CollectionPlan{
			"split":  {DepositDue: agendaToday, FinalDue: agendaToday},
			"full":   {FinalDue: "2026-12-13"},
			"future": {FinalDue: "2026-12-15"},
		},
	}
	items := func() []agendaItem { return w.agenda(Member{ID: "viewer", Role: "sales"}, agendaToday) }
	got := items()
	if len(got) != 3 || !strings.Contains(got[0].Detail, "全款未收 0.01 元") ||
		!strings.Contains(got[1].Detail, "定金未收 149.99 元") || got[1].Internal ||
		!strings.Contains(got[2].Detail, "尾款未收 2040.00 元") || !got[2].Internal {
		t.Fatalf("overlapping or premature collection %+v", got)
	}
	w.Orders[0].Paid = 40001
	w.Orders[1].Paid = 1000
	got = items()
	if len(got) != 3 || got[0].Kind != "collect" || got[0].Internal || !strings.Contains(got[0].Detail, "2039.99 元") || got[1].Kind != "ship" || got[2].Kind != "ship" {
		t.Fatalf("incorrect ready-to-ship transition %+v", got)
	}
	w.Orders[0].Status = "shipped"
	w.Orders[1].Status = "completed"
	if len(items()) != 1 {
		t.Fatal("already shipped order offered for dispatch")
	}
	w.Orders[0].Paid = w.Orders[0].Total
	if len(items()) != 0 {
		t.Fatal("settled order still in queue")
	}
}

func TestAgendaContactProtection(t *testing.T) {
	w := Workspace{
		Messages: []inboxMessage{{ID: "m", CustomerID: "a", Status: "open", Channel: "wechat"}},
		Quotes: []domain.Quote{
			{ID: "wait", CustomerID: "a", Status: "sent", AwaitCustomer: true},
			{ID: "follow", CustomerID: "a", Status: "sent", FollowUp: agendaToday},
			{ID: "past", CustomerID: "b", Status: "sent", FollowUp: "2026-12-13", AwaitCustomer: true},
		},
		Orders: []domain.Order{
			{ID: "order", CustomerID: "a", Status: "reserved", Total: 500, Deposit: 100},
			{ID: "paused", CustomerID: "c", Status: "reserved", Total: 100},
		},
		CollectionPlans: map[string]CollectionPlan{
			"order":  {DepositDue: agendaToday, FinalDue: agendaToday},
			"paused": {FinalDue: agendaToday, OnHold: true},
		},
	}
	agenda := func(today string) []agendaItem { return w.agenda(Member{ID: "agent", Role: "sales"}, today) }
	got := agenda(agendaToday)
	if len(got) != 6 {
		t.Fatalf("unexpected reminder for indefinite wait %+v", got)
	}
	for _, m := range got {
		if !m.Internal || m.Key == "wait" || strings.Contains(m.Detail, "催") {
			t.Fatalf("unsafe reminder %+v", m)
		}
	}
	instalments := slices.DeleteFunc(got, func(r agendaItem) bool { return r.Key != "order" })
	if len(instalments) != 2 || !strings.Contains(instalments[0].Detail, "定金") || !strings.Contains(instalments[1].Detail, "尾款") {
		t.Fatalf("instalments out of order %+v", got)
	}
	w.Quotes[0].FollowUp = agendaToday
	if got = agenda(agendaToday); len(got) != 7 || !slices.ContainsFunc(got, func(r agendaItem) bool { return r.Key == "wait" && r.Internal }) {
		t.Fatal("dated internal reminder missing")
	}
	w.Quotes[0].Status = "won"
	w.Quotes[0].AwaitCustomer = false
	w.Orders[0].WaitForCustomer = true
	w.Orders[0].ContactAfter = agendaToday
	for _, m := range agenda(agendaToday) {
		if !m.Internal {
			t.Fatalf("order hold lost on promised day %+v", m)
		}
	}
	tomorrow := agenda("2026-12-15")
	for _, m := range tomorrow {
		expected := m.Key == "paused" || m.Key == "past" || strings.Contains(m.Detail, "尾款")
		if m.Internal != expected {
			t.Fatalf("unexpected protection after hold expired %+v", m)
		}
	}
}
