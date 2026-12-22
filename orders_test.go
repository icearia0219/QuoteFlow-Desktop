package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/sheets"
)

func newOrder(q domain.Quote, deposit int64) orderChange {
	return orderChange{Action: "create", QuoteID: q.ID, QuoteVersion: q.Version, QuoteRevision: q.Revision, CustomerID: q.CustomerID, Deposit: deposit}
}

func TestOrdersFulfillmentAndTraces(t *testing.T) {
	a := localAPI(t)
	before := a.state()
	if before.Orders == nil || len(before.Orders) != 0 {
		t.Fatal("legacy workspace should start with an empty order list")
	}
	q := before.Quotes[0]
	created := decoded[domain.Order](t, a.call("orders", newOrder(q, 40000), 200))
	if created.ID == "" || created.Revision != 1 || created.Total != 244000 || created.Paid != 0 || created.Status != "reserved" || created.CreatedBy != a.userID || created.CreateTraceID != created.TraceID || created.Receipts == nil || !reflect.DeepEqual(created.Items, q.Items) {
		t.Fatalf("wrong order snapshot: %+v", created)
	}
	current := a.state()
	_, locked := current.quote(q.ID)
	if locked.Status != "won" || locked.FollowUp != "" || locked.Revision != q.Revision+1 || current.Products[0].Reserved != 500 || current.Products[1].Reserved != 200 || current.Products[0].Stock != before.Products[0].Stock {
		t.Fatal("reservation or quote lock missing")
	}
	a.call("orders", newOrder(q, 0), 409)
	a.call("orders", newOrder(locked, 0), 409)
	retries := decoded[journalPage](t, a.call("traces?status=error&query="+created.ID, nil, 200))
	if retries.Total != 2 {
		t.Fatalf("duplicate submissions not searchable by order ID: %d", retries.Total)
	}
	a.call("quotes", Change{Action: "save", Quote: locked}, 400)
	a.call("quotes", Change{Action: "lost", Quote: locked}, 400)

	const ref = "sensitive-bank-ref"
	const tracking = "sensitive-tracking"
	move := func(o domain.Order, action string, amount int64, reference string, want int) domain.Order {
		in := orderChange{OrderID: o.ID, Revision: o.Revision, Action: action, Amount: amount}
		if action == "ship" {
			in.Tracking = reference
		} else {
			in.Reference = reference
		}
		raw := a.call("orders", in, want)
		if want != 200 {
			return o
		}
		next := decoded[domain.Order](t, raw)
		if next.Revision != o.Revision+1 || next.TraceID == o.TraceID {
			t.Fatalf("wrong version transition: %+v", next)
		}
		trace := readRecord(t, a, next.TraceID)
		if trace.Operation != "order" || trace.Action != action || trace.OrderID != o.ID || trace.QuoteID != q.ID || trace.ParentTraceID != o.TraceID || !trace.Committed {
			t.Fatalf("broken order trace %+v", trace)
		}
		return next
	}
	move(created, "ship", 0, tracking, 400)
	move(created, "receive", 0, ref, 400)
	move(created, "receive", -10, ref, 400)
	move(created, "receive", 1, " ", 400)
	part := move(created, "receive", 25000, ref, 200)
	if part.Paid != 25000 || len(part.Receipts) != 1 || part.Receipts[0].TraceID != part.TraceID || part.Receipts[0].ActorID != a.userID {
		t.Fatal("receipt metadata missing")
	}
	move(created, "receive", 25000, "duplicate", 409)
	move(part, "receive", 1, " SENSITIVE-bank-REF ", 400)
	move(part, "cancel", 0, "", 400)
	move(part, "ship", 0, tracking, 400)
	ready := move(part, "receive", 15000, "ref2", 200)
	move(ready, "ship", 0, "", 400)
	shipped := move(ready, "ship", 0, tracking, 200)
	if shipped.Status != "shipped" || shipped.ShippedBy != a.userID || shipped.Tracking != tracking || shipped.ShipTraceID != shipped.TraceID {
		t.Fatal("wrong shipping transition")
	}
	move(shipped, "ship", 0, tracking, 400)
	move(shipped, "cancel", 0, "", 400)
	move(shipped, "receive", shipped.Total-shipped.Paid+1, "too much", 400)
	done := move(shipped, "receive", shipped.Total-shipped.Paid, "ref3", 200)
	if done.Status != "completed" || done.Paid != q.Total || len(done.Receipts) != 3 {
		t.Fatal("not completed")
	}
	move(done, "receive", 1, "over", 400)
	move(done, "ship", 0, tracking, 400)
	final := a.state()
	for _, i := range []int{0, 1} {
		if final.Products[i].Stock != before.Products[i].Stock-q.Items[i].Qty || final.Products[i].Reserved != 0 {
			t.Fatal("stock deducted incorrectly")
		}
	}
	if len(final.Orders) != 1 || final.Logs[0].OrderID != created.ID || final.Logs[0].TraceID != done.TraceID || final.Logs[0].ActorID != a.userID {
		t.Fatal("order log not linked")
	}
	page := decoded[journalPage](t, a.call("traces?status=success&query="+strings.ToLower(created.ID), nil, 200))
	if page.Total != 5 {
		t.Fatalf("missing order traces %d", page.Total)
	}
	for _, summary := range page.Items {
		raw := a.call("traces/"+summary.ID, nil, 200)
		if bytes.Contains(raw, []byte(ref)) || bytes.Contains(raw, []byte(tracking)) {
			t.Fatal("receipt or tracking leaked into technical trace")
		}
	}
}

func TestOrdersCancelAndFullPayment(t *testing.T) {
	a := localAPI(t)
	before := a.state()
	o := decoded[domain.Order](t, a.call("orders", newOrder(before.Quotes[0], 0), 200))
	cancelled := decoded[domain.Order](t, a.call("orders", orderChange{Action: "cancel", OrderID: o.ID, Revision: o.Revision}, 200))
	after := a.state()
	if cancelled.Status != "cancelled" || cancelled.CancelledBy != a.userID || cancelled.CancelTraceID != cancelled.TraceID || !reflect.DeepEqual(after.Products, before.Products) {
		t.Fatal("reservation not fully released")
	}
	_, q := after.quote(o.QuoteID)
	a.call("orders", newOrder(q, 0), 409)
	a.call("orders", orderChange{Action: "receive", OrderID: o.ID, Revision: cancelled.Revision, Reference: "late", Amount: 1}, 400)

	won := before.Quotes[5]
	full := decoded[domain.Order](t, a.call("orders", newOrder(won, 0), 200))
	a.call("orders", orderChange{Action: "ship", OrderID: full.ID, Revision: 1, Tracking: "pick-up"}, 400)
	paid := decoded[domain.Order](t, a.call("orders", orderChange{Action: "receive", OrderID: full.ID, Revision: 1, Amount: full.Total, Reference: "full"}, 200))
	if paid.Status != "reserved" || paid.Paid != full.Total {
		t.Fatal("payment alone should not move stock")
	}
	done := decoded[domain.Order](t, a.call("orders", orderChange{Action: "ship", OrderID: paid.ID, Revision: paid.Revision, Tracking: "pick-up"}, 200))
	if done.Status != "completed" {
		t.Fatal("fully paid delivery not closed")
	}
}

func TestOrdersIndependentReservationsAndReceipts(t *testing.T) {
	a := localAPI(t)
	w := a.state()
	q1, q2 := w.Quotes[0], w.Quotes[10]
	p := w.Products[0]
	p.Tiers[len(p.Tiers)-1].Price--
	a.call("products", p, 200)
	o1 := decoded[domain.Order](t, a.call("orders", newOrder(q1, 0), 200))
	o2 := decoded[domain.Order](t, a.call("orders", newOrder(q2, 0), 200))
	if o1.Items[0].Price != q1.Items[0].Price || o1.Total != q1.Total || o2.Total != q2.Total {
		t.Fatal("a catalog price change must not reprice an accepted quote")
	}
	if a.state().Products[0].Reserved != 1700 {
		t.Fatal("reservations for both orders should accumulate")
	}
	a.call("orders", orderChange{Action: "receive", OrderID: o1.ID, Revision: 1, Amount: 100, Reference: "bank-1"}, 200)
	a.call("orders", orderChange{Action: "receive", OrderID: o2.ID, Revision: 1, Amount: 100, Reference: " BANK-1 "}, 400)
	a.call("orders", orderChange{Action: "cancel", OrderID: o2.ID, Revision: 1}, 200)
	after := a.state()
	if after.Products[0].Stock != p.Stock || after.Products[0].Reserved != 500 || after.Orders[0].Paid != 0 || after.Orders[1].Paid != 100 {
		t.Fatal("cancelling one order affected another order or on-hand stock")
	}
}

func TestOrdersInsufficientStockAndCatalogChanges(t *testing.T) {
	a := localAPI(t)
	w := a.state()
	q := w.Quotes[0]
	short := w.Products[1]
	short.Stock = 199
	a.call("products", short, 200)
	w = a.state()
	msg := a.call("orders", newOrder(q, 0), 400)
	if !strings.Contains(string(msg), "库存") || !reflect.DeepEqual(a.state(), w) {
		t.Fatal("failed reservation mutated workspace or lacked stock explanation")
	}
	short.Stock = 200
	a.call("products", short, 200)
	o := decoded[domain.Order](t, a.call("orders", newOrder(q, 0), 200))
	w = a.state()
	if w.Products[1].Available() != 0 {
		t.Fatal("reserved units are not available")
	}
	forged := w.Products[1]
	forged.Reserved = 0
	forged.Stock = 199
	a.call("products", forged, 400)
	differentUnit := short
	differentUnit.Unit = "箱"
	a.call("products", differentUnit, 400)
	first := w.Products[0]
	first.Stock++
	upload, err := sheets.Catalog([]domain.Product{first, forged})
	if err != nil {
		t.Fatal(err)
	}
	a.call("catalog.xlsx", upload, 400)
	if !reflect.DeepEqual(a.state(), w) {
		t.Fatal("bad import not rolled back")
	}
	forged.Stock = 220
	a.call("products", forged, 200)
	w = a.state()
	if w.Products[1].Reserved != 200 || w.Products[1].Available() != 20 {
		t.Fatal("product overwrite changed reserved inventory")
	}
	r := decoded[domain.Result](t, a.call("analyze", map[string]string{"customerId": q.CustomerID, "message": "白色大号礼品盒100个"}, 200))
	if len(r.Draft.Warnings) == 0 || !strings.Contains(r.Reply, "补货") {
		t.Fatal("agent leaked reserved stock into availability")
	}
	a.call("orders", orderChange{OrderID: o.ID, Revision: 1, Action: "cancel"}, 200)
}

func TestOrdersRejectInvalidInputAndCrossTeam(t *testing.T) {
	a := localAPI(t)
	before := a.state()
	q := before.Quotes[0]
	for _, i := range []int{1, 2, 3, 9} {
		a.call("orders", newOrder(before.Quotes[i], 0), 400)
	}
	for _, deposit := range []int64{-1, q.Total, q.Total + 1} {
		a.call("orders", newOrder(q, deposit), 400)
	}
	bad := newOrder(q, 0)
	bad.CustomerID = "other"
	a.call("orders", bad, 409)
	bad = newOrder(q, 0)
	bad.QuoteVersion++
	a.call("orders", bad, 409)
	a.call("orders", map[string]any{"action": "create", "quoteId": q.ID, "quoteVersion": q.Version, "quoteRevision": q.Revision, "customerId": q.CustomerID, "total": 1}, 400)
	unauthorized := testAPI{t: t, handler: a.handler}
	unauthorized.call("orders", newOrder(q, 0), 401)
	if !reflect.DeepEqual(a.state(), before) {
		t.Fatal("invalid command mutated state")
	}
	created := decoded[domain.Order](t, a.call("orders", newOrder(q, 0), 200))
	f := authFixture{T: t, handler: a.handler}
	view, cookie := f.authCall(nil, "/register", testRegistration("order-outsider"), 200)
	other := testAPI{t, a.handler, cookie, view.User.ID}
	other.call("orders", newOrder(q, 0), 409)
	other.call("orders", orderChange{Action: "cancel", OrderID: created.ID, Revision: 1}, 409)
	if len(other.state().Orders) > 0 || a.state().Orders[0].Status != "reserved" {
		t.Fatal("cross-team orders visible or mutable")
	}
}

func TestOrdersConcurrentReservationAndReceipt(t *testing.T) {
	s, err := openStore(filepath.Join(t.TempDir(), "orders.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.update(func(w *Workspace) error {
		w.Products[0].Stock = 500
		w.Products[1].Stock = 200
		q := w.Quotes[0]
		q.ID = "QT-other"
		w.Quotes = append(w.Quotes, q)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, routes(s))
	w := a.state()
	compete := func(left, right orderChange) {
		t.Helper()
		var wg sync.WaitGroup
		codes := [2]int{}
		for i, in := range []orderChange{left, right} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				body, _ := json.Marshal(in)
				req := httptest.NewRequest(http.MethodPost, "http://localhost/api/orders", bytes.NewReader(body))
				req.Host = "127.0.0.1:8787"
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-QuoteFlow-User", a.userID)
				req.AddCookie(a.cookie)
				out := httptest.NewRecorder()
				a.handler.ServeHTTP(out, req)
				codes[i] = out.Code
			}()
		}
		wg.Wait()
		if (codes[0] == 200) == (codes[1] == 200) || (codes[0] != 200 && codes[0] != 409 && codes[0] != 400) || (codes[1] != 200 && codes[1] != 409 && codes[1] != 400) {
			t.Fatalf("expected one commit, got %v", codes)
		}
	}
	compete(newOrder(w.Quotes[0], 0), newOrder(w.Quotes[len(w.Quotes)-1], 0))
	o := a.state().Orders[0]
	in := orderChange{Action: "receive", OrderID: o.ID, Revision: o.Revision, Amount: o.Total, Reference: "paid"}
	compete(in, in)
	o = a.state().Orders[0]
	compete(orderChange{Action: "ship", OrderID: o.ID, Revision: o.Revision, Tracking: "warehouse"}, orderChange{Action: "ship", OrderID: o.ID, Revision: o.Revision, Tracking: "warehouse"})
	reopen, err := openStore(s.path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopen.read()
	if err != nil || len(after.Orders) != 1 || len(after.Orders[0].Receipts) != 1 || after.Orders[0].Status != "completed" || after.Products[0].Stock != 0 || after.Products[1].Stock != 0 {
		t.Fatal("concurrent update or reload lost order")
	}
}
