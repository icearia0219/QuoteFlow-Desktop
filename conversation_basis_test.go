package main

import (
	"slices"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func pricedConversation(t *testing.T, w *Workspace, text, selected string) *conversation {
	t.Helper()
	m := inboxMessage{ID: "m1", CustomerID: "c01", RoomID: "room", Channel: "web", Status: "open", Text: text, CreatedAt: "2026-12-15T14:12:00+08:00"}
	w.Messages = []inboxMessage{m}
	c := &conversation{CustomerID: m.CustomerID, Latest: m.ID, Sources: []string{m.ID}, Selected: selected}
	res, status, err := w.suggestion(t.Context(), c)
	if err != nil || res == nil || status != "ready" {
		t.Fatalf("expected priced suggestion, got %s: %+v %v", status, res, err)
	}
	c.Result, c.Status = res, status
	c.Basis = w.conversationBasis(c)
	if c.Basis == w.basis(c.CustomerID, true) || w.staleExplanation(c) != "" {
		t.Fatalf("expected scoped basis for %q", text)
	}
	return c
}

func TestConversationBasisRelevantChanges(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*Workspace)
	}{
		{"stock", "库存", func(w *Workspace) { w.Products[2].Stock-- }},
		{"reservation", "库存", func(w *Workspace) { w.Products[2].Reserved++ }},
		{"tier", "阶梯价", func(w *Workspace) { w.Products[2].Tiers[0].Price++ }},
		{"changed product", "规格", func(w *Workspace) { w.Products[2].Unit = "件" }},
		{"removed product", "规格", func(w *Workspace) { w.Products = slices.Delete(w.Products, 2, 3) }},
		{"ambiguous alias", "规格", func(w *Workspace) { w.Products[0].Aliases = append(w.Products[0].Aliases, "小号白色礼盒") }},
		{"customer details", "客户资料", func(w *Workspace) { w.Customers[0].Email = "desk@example.com" }},
		{"preference", "偏好", func(w *Workspace) {
			w.preferences = []preference{{ID: "p", CustomerID: "c01", Label: prefUnit, Status: "confirmed", Revision: 1}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := seed(true)
			c := pricedConversation(t, &w, "小号白色礼盒100个多少钱", "")
			tc.change(&w)
			if w.conversationBasis(c) == c.Basis || !strings.Contains(w.staleExplanation(c), tc.reason) {
				t.Fatalf("expected changed %s; got %q", tc.name, w.staleExplanation(c))
			}
		})
	}
}

func TestConversationBasisOptionsAndSelectedQuote(t *testing.T) {
	w := seed(true)
	c := pricedConversation(t, &w, "牛皮纸袋500个，小号礼盒100个和200个分别算一下", "")
	if c.Result.Comparison == nil {
		t.Fatal("expected comparison")
	}
	w.Products[0].Reserved++
	if w.conversationBasis(c) == c.Basis {
		t.Fatal("missed shared row reservation")
	}
	w.Products[0].Reserved--
	w.Products[2].Tiers[1].Price++
	if w.conversationBasis(c) == c.Basis {
		t.Fatal("missed second option tier")
	}

	w = seed(true)
	w.Quotes[0].Date, w.Quotes[0].Delivery = "2026-12-15", ""
	c = pricedConversation(t, &w, "牛皮纸袋改成600个", w.Quotes[0].ID)
	w.Quotes[0].Revision++
	if !strings.Contains(w.staleExplanation(c), "关联报价") {
		t.Fatal("unchanged selected revision")
	}
	w.Quotes[0].Revision--
	w.Orders = []domain.Order{{QuoteID: c.Selected}}
	if !strings.Contains(w.staleExplanation(c), "订单") {
		t.Fatal("ignored transferred order")
	}
}

func TestConversationBasisHistoricalSources(t *testing.T) {
	w := seed(true)
	q := domain.Quote{ID: "sent", Version: 2, CustomerID: "c01", Date: "2026-12-10", SentAt: "2026-12-14T15:30:00+08:00", Status: "sent", Items: []domain.Item{{ProductID: "BX-02", SKU: "BX-02", Unit: "个", Qty: 100, Price: 530}}}
	w.Quotes = []domain.Quote{q}
	c := pricedConversation(t, &w, "小号白色礼盒100个，按昨天的价", "")
	if c.Result.Draft.Total != 53000 {
		t.Fatalf("history not used: %+v", c.Result)
	}
	w.History, w.Quotes = w.Quotes, nil
	// Neither the printed date nor a draft with the requested date counts as
	// communication of a price to this customer.
	other := q
	other.ID, other.SentAt = "different-day", "2026-12-13T15:30:00+08:00"
	w.Quotes = append(w.Quotes, other)
	other.ID, other.CustomerID, other.SentAt = "different-customer", "c02", q.SentAt
	w.Quotes = append(w.Quotes, other)
	other.ID, other.CustomerID, other.Status = "different-status", "c01", "draft"
	w.Quotes = append(w.Quotes, other)
	if w.conversationBasis(c) != c.Basis {
		t.Fatal("unrelated history or archival invalidated a price")
	}
	conflict := q
	conflict.ID = "new-price"
	conflict.Items = slices.Clone(q.Items)
	conflict.Items[0].Price++
	w.Quotes = append(w.Quotes, conflict)
	if !strings.Contains(w.staleExplanation(c), "历史") {
		t.Fatal("new conflicting price not detected")
	}
	w.Quotes = nil
	w.History[0].Items[0].Price++
	if w.conversationBasis(c) == c.Basis {
		t.Fatal("archive price update not detected")
	}
	w.History[0].Items[0].Price--
	w.History[0].SentAt = "2026-12-15T11:10:00+08:00"
	if w.conversationBasis(c) == c.Basis {
		t.Fatal("historical source fell out of the pricing day")
	}
}

func TestConversationBasisFallback(t *testing.T) {
	w := seed(true)
	c := pricedConversation(t, &w, "小号礼盒100个", "")
	c.Result.Draft.Questions = []string{"待确认规格"}
	if w.conversationBasis(c) != w.basis(c.CustomerID, true) {
		t.Fatal("unknown scope should use full basis")
	}
	c.Result = nil
	if w.conversationBasis(c) != w.basis(c.CustomerID, true) {
		t.Fatal("manual draft needs a conservative basis")
	}
}

func TestDeskUnrelatedChangesKeepQuotePreview(t *testing.T) {
	f := deskTest(t)
	m := f.ask("小号白色礼盒100个多少钱")
	v := f.work()
	if v.Result == nil {
		t.Fatal("no suggestion")
	}
	draft := decoded[conversationView](t, f.call("workbench", assistCommand{Action: "draft", MessageID: m.ID, Check: v.Check, Text: v.Result.Reply}, 200))
	if err := f.update(func(w *Workspace) error {
		for i, p := range w.Products {
			if p.SKU != "BX-02" {
				w.Products[i].Stock--
				w.Products[i].Tiers[0].Price++
			}
		}
		slices.Reverse(w.Products)
		w.Products = append(w.Products, domain.Product{ID: "new", SKU: "new", Name: "新品", Stock: 100, Unit: "件", Tiers: []domain.Tier{{Min: 1, Price: 50}}})
		w.Customers[1].Contact = "另一位联系人"
		w.Quotes[0].Revision++
		q := v.Result.Draft
		q.ID = "other-draft"
		w.Quotes = append(w.Quotes, q)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	live := f.board()
	if live.Status != "ready" || live.Result == nil || live.Check != draft.Check || live.Draft.Basis != live.Basis {
		t.Fatalf("unrelated changes invalidated a valid confirmation: %+v", live)
	}
	f.send(m, draft.Check, v.Result.Reply, 200)
}
