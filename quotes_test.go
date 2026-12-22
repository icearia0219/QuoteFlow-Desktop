package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

// Model a fresh HTTP request. Edits to a returned draft should not mutate
// the previous snapshot through a shared slice in the test process.
func copyQuote(q domain.Quote) domain.Quote {
	q.Items = slices.Clone(q.Items)
	q.Warnings = slices.Clone(q.Warnings)
	q.Questions = slices.Clone(q.Questions)
	return q
}

func bagQuote(t *testing.T, w *Workspace) domain.Quote {
	t.Helper()
	p, ok := w.product("BG-01")
	if !ok {
		t.Fatal("missing demo SKU BG-01")
	}
	return domain.Quote{
		CustomerID: w.Customers[0].ID,
		Title:      "  纸袋订购  ",
		Delivery:   day(15),
		Items: []domain.Item{{
			ProductID: p.ID, SKU: p.SKU, Name: p.Name, Unit: p.Unit,
			Qty: 500, Price: 200, Standard: 200,
		}},
	}
}

// Direct domain tests below run only against the simulated workspace.
func (w *Workspace) change(in Change) (domain.Quote, error) {
	return w.changeAs(in, Member{ID: "demo", Name: "演示用户", Role: "demo", TeamID: "demo"})
}

func mustChange(t *testing.T, w *Workspace, action string, q domain.Quote) domain.Quote {
	t.Helper()
	result, err := w.change(Change{Action: action, Quote: copyQuote(q)})
	if err != nil {
		t.Fatalf("%s %s: %v", action, q.ID, err)
	}
	if w.Quotes[0].ID != result.ID || w.Logs[0].QuoteID != result.ID {
		t.Fatal("latest quote and audit entry out of sync")
	}
	return copyQuote(result)
}

func TestSaveAndReviseQuote(t *testing.T) {
	w := seed(true)
	before := len(w.Quotes)
	input := bagQuote(t, &w)
	input.Status, input.Total, input.Version, input.Revision = "approved", 1, 8, 24
	first := mustChange(t, &w, "save", input)
	if first.ID == "" || first.Title != "纸袋订购" || first.Status != "draft" || first.Version != 1 || first.Revision != 1 || first.Total != 100000 || first.Date != day(0) {
		t.Fatalf("server did not establish canonical draft: %+v", first)
	}
	pending := mustChange(t, &w, "submit", first)
	if pending.Status != "pending" || pending.Version != 1 || pending.Revision != 2 {
		t.Fatalf("pending: %+v", pending)
	}
	revised := copyQuote(pending)
	revised.Items[0].Qty = 300
	if _, err := w.change(Change{Action: "save", Quote: revised}); err == nil {
		t.Fatal("accepted old 500-unit tier for 300 units")
	}
	revised.Items[0].Standard = 240
	second := mustChange(t, &w, "save", revised)
	if second.Status != "draft" || second.ID != first.ID || second.Version != 2 || second.Revision != 3 || second.Total != 60000 {
		t.Fatalf("revision did not restart approval: %+v", second)
	}
	if len(second.Warnings) != 1 || !strings.Contains(second.Warnings[0], "120.00") {
		t.Fatalf("missing discount warning: %v", second.Warnings)
	}
	if len(w.Quotes) != before+1 || len(w.History) != 1 || !reflect.DeepEqual(w.History[0], pending) {
		t.Fatal("history lost the original submitted prices or duplicated quote")
	}
	latest := mustChange(t, &w, "submit", second)
	logs := len(w.Logs)
	for _, action := range []string{"save", "approve", "followup"} {
		if _, err := w.change(Change{Action: action, Quote: pending, Acknowledge: true}); !errors.Is(err, stale) {
			t.Fatalf("old %s should be rejected as stale, got %v", action, err)
		}
	}
	if len(w.Logs) != logs || !reflect.DeepEqual(w.Quotes[0], latest) {
		t.Fatal("stale requests altered latest version")
	}
}

func TestQuoteLifecycle(t *testing.T) {
	for _, end := range []string{"won", "lost"} {
		t.Run(end, func(t *testing.T) {
			w := seed(true)
			q := bagQuote(t, &w)
			if end == "lost" {
				q.FollowUp = day(7)
			}
			q = mustChange(t, &w, "save", q)
			for _, action := range []string{"approve", "sent", "reject", "won", "unknown"} {
				if _, err := w.change(Change{Action: action, Quote: q}); err == nil {
					t.Fatalf("draft allowed %s", action)
				}
			}
			q = mustChange(t, &w, "submit", q)
			q = mustChange(t, &w, "reject", q)
			if q.Status != "draft" {
				t.Fatal("reject did not return to draft")
			}
			q = mustChange(t, &w, "submit", q)
			// Only save can edit terms. Approving a request with a forged
			// payload must preserve the actual submitted amount.
			q.Items[0].Price = 1
			q.Total = 500
			q = mustChange(t, &w, "approve", q)
			if q.Status != "approved" || q.Total != 100000 || q.Items[0].Price != 200 {
				t.Fatalf("terms changed through approval: %+v", q)
			}
			if _, err := w.change(Change{Action: "won", Quote: q}); err == nil {
				t.Fatal("won allowed before sent")
			}
			q = mustChange(t, &w, "sent", q)
			expected := day(3)
			if end == "lost" {
				expected = day(7)
			}
			if q.Status != "sent" || q.FollowUp != expected {
				t.Fatalf("expected follow-up %s, got %+v", expected, q)
			}
			q.FollowUp = ""
			q = mustChange(t, &w, "followup", q)
			if q.FollowUp != "" {
				t.Fatal("follow-up was not completed")
			}
			q.FollowUp = day(12)
			q = mustChange(t, &w, "followup", q)
			if q.FollowUp != day(12) || q.Status != "sent" {
				t.Fatalf("follow-up altered deal state: %+v", q)
			}
			q = mustChange(t, &w, end, q)
			if q.Status != end || q.FollowUp != "" || q.Version != 1 || len(w.History) != 0 {
				t.Fatalf("invalid close: %+v", q)
			}
			for _, action := range []string{"followup", "save", "submit", "sent", "lost", "won"} {
				if _, err := w.change(Change{Action: action, Quote: q}); err == nil {
					t.Fatalf("closed quote accepted %s", action)
				}
			}
		})
	}
}

func TestQuoteValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		modify func(*domain.Quote)
	}{
		{"missing title", func(q *domain.Quote) { q.Title = "    " }},
		{"unknown customer", func(q *domain.Quote) { q.CustomerID = "none" }},
		{"invalid date", func(q *domain.Quote) { q.Delivery = "2026-02-29" }},
		{"invalid reminder", func(q *domain.Quote) { q.FollowUp = "tomorrow" }},
		{"zero quantity", func(q *domain.Quote) { q.Items[0].Qty = 0 }},
		{"negative price", func(q *domain.Quote) { q.Items[0].Price = -1 }},
		{"unknown product", func(q *domain.Quote) { q.Items[0].ProductID = "none" }},
		{"renamed product", func(q *domain.Quote) { q.Items[0].Name = "假商品" }},
		{"duplicate product", func(q *domain.Quote) { q.Items = append(q.Items, q.Items[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := seed(true)
			q := bagQuote(t, &w)
			tc.modify(&q)
			if _, err := w.change(Change{Action: "save", Quote: q}); err == nil {
				t.Fatal("invalid quote accepted")
			}
		})
	}
	w := seed(true)
	q := mustChange(t, &w, "save", bagQuote(t, &w))
	q.CustomerID = w.Customers[1].ID
	if _, err := w.change(Change{Action: "save", Quote: q}); err == nil {
		t.Fatal("allowed changing customer after save")
	}
}

func TestUnresolvedQuotesStayDraft(t *testing.T) {
	for _, missing := range []string{"questions", "items"} {
		t.Run(missing, func(t *testing.T) {
			w := seed(true)
			q := bagQuote(t, &w)
			if missing == "questions" {
				q.Questions = []string{"请确认礼盒规格"}
			} else {
				q.Items = nil
			}
			q = mustChange(t, &w, "save", q)
			q.Items = bagQuote(t, &w).Items
			q.Questions = nil
			if _, err := w.change(Change{Action: "submit", Quote: q, Acknowledge: true}); err == nil {
				t.Fatal("submitted unresolved draft without saving corrections")
			}
			if w.Quotes[0].Status != "draft" {
				t.Fatal("failed submission changed status")
			}
		})
	}
}

func TestApprovalBindsCustomerAndVersion(t *testing.T) {
	for _, mismatch := range []string{"customer", "version", "unknown author", "unknown submitter"} {
		t.Run(mismatch, func(t *testing.T) {
			w := seed(true)
			w.Demo = false
			seller := Member{ID: "u1", Role: "sales"}
			reviewer := Member{ID: "u2", Role: "reviewer"}
			q, err := w.changeAs(Change{Action: "save", Quote: bagQuote(t, &w)}, seller)
			if err != nil {
				t.Fatal(err)
			}
			q, err = w.changeAs(Change{Action: "submit", Quote: q}, seller)
			if err != nil {
				t.Fatal(err)
			}
			switch mismatch {
			case "customer":
				q.CustomerID = w.Customers[1].ID
			case "version":
				q.Version++
			case "unknown author":
				w.Quotes[0].AuthorID = ""
			case "unknown submitter":
				w.Quotes[0].SubmittedBy = ""
			}
			before, count := copyQuote(w.Quotes[0]), len(w.Logs)
			_, err = w.changeAs(Change{Action: "approve", Quote: q, Acknowledge: true}, reviewer)
			if err == nil || !reflect.DeepEqual(before, w.Quotes[0]) || len(w.Logs) != count {
				t.Fatal("unexpected approval or side effect")
			}
			if mismatch == "unknown author" || mismatch == "unknown submitter" {
				if _, err = w.changeAs(Change{Action: "reject", Quote: before}, reviewer); err != nil {
					t.Fatal("a legacy record must still be returnable for correction")
				}
			}
		})
	}
}

func TestApprovalRequiresCurrentRiskAcknowledgement(t *testing.T) {
	w := seed(true)
	q := bagQuote(t, &w)
	q.Delivery = day(0)
	q.Items[0].Price = 190
	q.Items[0].Qty = 7000
	q = mustChange(t, &w, "save", q)
	q = mustChange(t, &w, "submit", q)
	if len(q.Warnings) != 3 {
		t.Fatalf("expected stock, price and lead time warning, got %v", q.Warnings)
	}
	if _, err := w.change(Change{Action: "approve", Quote: q}); err == nil {
		t.Fatal("approved risky quote without acknowledgement")
	}
	approved, err := w.change(Change{Action: "approve", Quote: q, Acknowledge: true})
	if err != nil || approved.Status != "approved" {
		t.Fatalf("approval after risk review: %+v %v", approved, err)
	}
}

func TestCatalogChangesInvalidatePendingApproval(t *testing.T) {
	for _, reason := range []string{"tier", "stock"} {
		t.Run(reason, func(t *testing.T) {
			w := seed(true)
			q := mustChange(t, &w, "save", bagQuote(t, &w))
			q = mustChange(t, &w, "submit", q)
			p, _ := w.product(q.Items[0].ProductID)
			p.Tiers = slices.Clone(p.Tiers)
			if reason == "tier" {
				p.Tiers[len(p.Tiers)-1].Price = 230
			} else {
				p.Stock = 20
			}
			p.ID = ""
			p.SKU = "  bg-01 "
			oldCount := len(w.Products)
			if err := w.putProduct(p, true); err != nil {
				t.Fatal(err)
			}
			if len(w.Products) != oldCount {
				t.Fatal("import created a duplicate SKU")
			}
			if _, ok := w.product(q.Items[0].ProductID); !ok {
				t.Fatal("import changed product ID")
			}
			if _, err := w.change(Change{Action: "approve", Quote: q, Acknowledge: true}); err == nil {
				t.Fatal("approved after catalog changed")
			}
			if !reflect.DeepEqual(w.Quotes[0], q) {
				t.Fatal("failed approval changed pending quote")
			}
		})
	}
}

func TestStorePersistenceAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "workspace.json")
	store, err := openStore(path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	var saved domain.Quote
	err = store.update(func(w *Workspace) error {
		var e error
		saved, e = w.change(Change{Action: "save", Quote: bagQuote(t, w), Message: "  门店补货 "})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.read()
	if err != nil {
		t.Fatal(err)
	}
	if before.Logs[0].Message != "门店补货" {
		t.Fatal("missing quote audit log")
	}
	rollback := errors.New("second write rejected")
	err = store.update(func(w *Workspace) error {
		if _, e := w.change(Change{Action: "submit", Quote: saved}); e != nil {
			return e
		}
		w.Products = nil
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("rollback error: %v", err)
	}
	reopened, err := openStore(path, "", false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopened.read()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("reopen lost data or rollback changed persisted state")
	}
	_, q := after.quote(saved.ID)
	if !reflect.DeepEqual(q, saved) {
		t.Fatal("saved draft was not restored")
	}
}

func TestStoreConcurrentApprovalOnlyCommitsOnce(t *testing.T) {
	store, err := openStore(filepath.Join(t.TempDir(), "workspace.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	var pending domain.Quote
	err = store.update(func(w *Workspace) error {
		draft := mustChange(t, w, "save", bagQuote(t, w))
		pending = mustChange(t, w, "submit", draft)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			done <- store.update(func(w *Workspace) error {
				_, e := w.change(Change{Action: "approve", Quote: pending})
				return e
			})
		}()
	}
	close(start)
	a, b := <-done, <-done
	if !((a == nil && errors.Is(b, stale)) || (b == nil && errors.Is(a, stale))) {
		t.Fatalf("wanted one commit and one stale request, got %v and %v", a, b)
	}
	current, err := store.read()
	if err != nil {
		t.Fatal(err)
	}
	_, result := current.quote(pending.ID)
	if result.Status != "approved" || result.Revision != pending.Revision+1 {
		t.Fatalf("incorrect final approval: %+v", result)
	}
}
