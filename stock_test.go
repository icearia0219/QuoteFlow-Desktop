package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/sheets"
)

func stockInput(row stockRow, action string, qty int) stockCommand {
	in := stockCommand{Action: action, ProductID: row.ID, Revision: row.Revision, Quantity: &qty, Reason: "内测原因不可出现在轨迹"}
	if action == "restock" {
		in.Reference = "PO-Testing-01"
	}
	return in
}
func stockHistory(a testAPI, id string) stockPage {
	a.t.Helper()
	return decoded[stockPage](a.t, a.call("stock/"+id, nil, 200))
}

func TestStockLifecycleAndPrivateHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stock.json")
	legacy := seed(true)
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	reopen := func() testAPI {
		t.Helper()
		s, err := openStore(path, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return demoAPI(t, routes(s))
	}
	a := reopen()
	p := legacy.Products[0]
	first := stockHistory(a, p.ID)
	if first.Total != 0 || first.Items == nil || first.Row.Stock != p.Stock || first.Row.Revision != 1 || first.Row.Safety != 0 {
		t.Fatal("bad legacy baseline")
	}
	target := stockInput(first.Row, "threshold", p.Stock+10)
	a.call("stock", target, 200)
	a.call("stock", target, 409)
	low := stockHistory(a, p.ID)
	if low.Row.Shortfall != 10 || low.Row.Available != p.Stock || low.Total != 1 || low.Items[0].Before.Safety != 0 || low.Items[0].After.Safety != p.Stock+10 {
		t.Fatal("threshold changed stock")
	}
	receive := stockInput(low.Row, "restock", 10)
	m := decoded[stockMovement](t, a.call("stock", receive, 200))
	if m.TraceID == "" || m.ActorID != a.userID || m.ActorName == "" || m.At == "" || m.Before != low.Row.stockBalance || m.After.Stock != p.Stock+10 {
		t.Fatalf("bad movement %+v", m)
	}
	run := readRecord(t, a, m.TraceID)
	if run.Operation != "stock" || run.Action != "restock" || run.ItemCount != 1 || !run.Committed {
		t.Fatalf("trace not linked %+v", run)
	}
	for _, body := range [][]byte{a.call("traces/"+m.TraceID, nil, 200), a.call("state", nil, 200)} {
		if bytes.Contains(body, []byte(m.Reference)) || bytes.Contains(body, []byte(m.Reason)) || bytes.Contains(body, []byte("stockLedger")) {
			t.Fatal("inventory details leaked")
		}
	}
	a = reopen()
	posted := stockHistory(a, p.ID)
	if posted.Row.Shortfall != 0 || posted.Row.Safety != p.Stock+10 || posted.Total != 2 || posted.Items[0] != m || posted.Items[0].Before != posted.Items[1].After {
		t.Fatal("history lost across restart")
	}
	a.call("stock", receive, 409)
	receive.Revision = posted.Row.Revision
	receive.Reference = "  po-TESTING-01 "
	a.call("stock", receive, 400)
	if !reflect.DeepEqual(stockHistory(a, p.ID), posted) {
		t.Fatal("duplicate receipt changed history")
	}
	// The same inbound delivery may cover more than one SKU.
	a.call("stock", stockInput(stockHistory(a, legacy.Products[1].ID).Row, "restock", 5), 200)
	a.call("stock", stockInput(posted.Row, "count", 0), 200)
	zero := stockHistory(a, p.ID)
	if zero.Row.Shortfall != p.Stock+10 || zero.Row.Stock != 0 || zero.Row.Available != 0 {
		t.Fatal("count is absolute, not additive")
	}
	a.call("stock", stockInput(zero.Row, "threshold", 0), 200)
	if got := stockHistory(a, p.ID); got.Row.Shortfall != 0 || got.Row.Safety != 0 || got.Total != 4 {
		t.Fatal("disable safety level failed")
	}
}

func TestStockOrderEventsAndRollback(t *testing.T) {
	a := localAPI(t)
	w := a.state()
	p := w.Products[0]
	a.call("stock", stockInput(stockHistory(a, p.ID).Row, "threshold", p.Stock), 200)
	created := decoded[domain.Order](t, a.call("orders", newOrder(w.Quotes[0], 0), 200))
	reserved := stockHistory(a, p.ID)
	if len(reserved.Holds) != 1 || reserved.Holds[0].OrderID != created.ID || reserved.Holds[0].Qty != 500 || reserved.Total != 2 || reserved.Row.Shortfall != 500 || reserved.Row.Stock != p.Stock || reserved.Items[0].Action != "reserve" || reserved.Items[0].OrderID != created.ID || reserved.Items[0].TraceID != created.TraceID {
		t.Fatalf("bad reservation %+v", reserved)
	}
	a.call("stock", stockInput(reserved.Row, "count", 499), 400)
	a.call("orders", orderChange{OrderID: created.ID, Action: "ship", Revision: 1, Tracking: "test"}, 400)
	// A multi-row import that violates the second SKU's reservation must
	// roll back the first SKU as well, without writing an inventory event.
	first, second := p, w.Products[1]
	first.Stock++
	second.Stock = 199
	file, err := sheets.Catalog([]domain.Product{first, second})
	if err != nil {
		t.Fatal(err)
	}
	a.call("catalog.xlsx", file, 400)
	a.call("orders", orderChange{Action: "receive", OrderID: created.ID, Revision: 1, Amount: created.Total, Reference: "test"}, 200)
	if !reflect.DeepEqual(stockHistory(a, p.ID), reserved) {
		t.Fatal("rollback, payment or rejected shipment moved stock")
	}
	a.call("orders", orderChange{OrderID: created.ID, Action: "ship", Revision: 2, Tracking: "test"}, 200)
	delivered := stockHistory(a, p.ID)
	if len(delivered.Holds) != 0 || delivered.Total != 3 || delivered.Items[0].Action != "ship" || delivered.Row.Stock != p.Stock-500 || delivered.Row.Reserved != 0 || delivered.Row.Shortfall != 500 {
		t.Fatal("incorrect dispatch movement")
	}
	secondOrder := decoded[domain.Order](t, a.call("orders", newOrder(w.Quotes[10], 0), 200))
	a.call("orders", orderChange{OrderID: secondOrder.ID, Action: "cancel", Revision: 1}, 200)
	cancelled := stockHistory(a, p.ID)
	if cancelled.Total != 5 || cancelled.Items[0].Action != "release" || cancelled.Items[0].Before.Reserved != 1200 || cancelled.Row.stockBalance != delivered.Row.stockBalance {
		t.Fatal("bad release")
	}
	for i, move := range cancelled.Items[:len(cancelled.Items)-1] {
		if move.Before != cancelled.Items[i+1].After {
			t.Fatal("gap in balances")
		}
	}
	// Old views are stale even if reserve then release restored every number.
	a.call("stock", stockInput(delivered.Row, "count", 200), 409)
}

func TestStockCatalogImportUnitAndPaging(t *testing.T) {
	a := localAPI(t)
	p := a.state().Products[0]
	p.Stock++
	x, err := sheets.Catalog([]domain.Product{p})
	if err != nil {
		t.Fatal(err)
	}
	a.call("catalog.xlsx?preview=1", x, 200)
	if stockHistory(a, p.ID).Total != 0 {
		t.Fatal("preview wrote history")
	}
	a.call("catalog.xlsx", x, 200)
	a.call("catalog.xlsx", x, 200)
	p.Tiers[0].Price++
	a.call("products", p, 200)
	imported := stockHistory(a, p.ID)
	if imported.Total != 1 || imported.Items[0].Action != "import" || imported.Items[0].After.Stock != p.Stock {
		t.Fatal("import was missing or duplicated")
	}
	a.call("stock", stockInput(imported.Row, "threshold", 10), 200)
	p.Unit = "箱"
	a.call("products", p, 200)
	changed := stockHistory(a, p.ID)
	if changed.Row.Safety != 0 || changed.Items[0].Before.Safety != 10 || changed.Items[0].After.Unit != "箱" || changed.Items[0].Action != "catalog" {
		t.Fatal("carried a safety quantity between units")
	}
	for i := 0; i < 11; i++ {
		row := changed.Row
		row.Revision += i
		a.call("stock", stockInput(row, "count", i), 200)
	}
	page := stockHistory(a, p.ID)
	last := stockHistory(a, p.ID+"?page=9000")
	if page.Total != 14 || page.Pages != 2 || len(page.Items) != 12 || len(last.Items) != 2 || last.Page != 2 || page.Items[11].Before != last.Items[0].After {
		t.Fatal("paging gap")
	}
	a.call("stock/"+p.ID+"?page=0", nil, 400)
	a.call("stock/"+p.ID+"?page=bad", nil, 400)
}

func TestStockInputAndTeamIsolation(t *testing.T) {
	a := localAPI(t)
	before := stockHistory(a, "BG-01")
	row := before.Row
	for _, bad := range []stockCommand{
		stockInput(row, "ship", 1),
		stockInput(row, "restock", 0),
		stockInput(row, "restock", 1_000_001-row.Stock),
		stockInput(row, "threshold", 0),
		stockInput(row, "threshold", 1_000_001),
		stockInput(row, "count", -1),
		{Action: "restock", ProductID: row.ID, Revision: 1, Quantity: new(int), Reason: "无单号"},
		{Action: "count", ProductID: row.ID, Revision: 1, Quantity: new(int), Reason: strings.Repeat("测", 121)},
		{Action: "count", ProductID: row.ID, Revision: 1, Quantity: new(int), Reason: " "},
		{Action: "count", ProductID: row.ID, Revision: 1, Reason: "缺数值"},
	} {
		a.call("stock", bad, 400)
	}
	for _, qty := range []any{1.25, "123", nil, false} {
		a.call("stock", map[string]any{"action": "count", "productId": row.ID, "revision": 1, "quantity": qty, "reason": "test"}, 400)
	}
	a.call("stock", map[string]any{"action": "count", "productId": row.ID, "revision": 1, "quantity": 1, "actorId": "fake", "reason": "test"}, 400)
	if !reflect.DeepEqual(stockHistory(a, row.ID), before) {
		t.Fatal("invalid input mutated inventory")
	}
	in := stockInput(row, "restock", 1)
	unauthorized := testAPI{t: t, handler: a.handler}
	unauthorized.call("stock", nil, 401)
	unauthorized.call("stock", in, 401)
	f := authFixture{T: t, handler: a.handler}
	view, cookie := f.authCall(nil, "/register", testRegistration("stock-outsider"), 200)
	other := testAPI{t, a.handler, cookie, view.User.ID}
	other.call("stock", in, 409)
	other.call("stock/"+row.ID, nil, 400)
	if len(decoded[[]stockRow](t, other.call("stock", nil, 200))) != 0 {
		t.Fatal("cross-team inventory leak")
	}
	p := a.state().Products[0]
	p.ID = ""
	other.call("products", p, 200)
	fresh := decoded[[]stockRow](t, other.call("stock", nil, 200))[0]
	if fresh.SKU != row.SKU || fresh.Revision != 2 || fresh.ID == row.ID {
		t.Fatal("missing opening event")
	}
	other.call("stock", stockInput(fresh, "restock", 1), 200)
	if !reflect.DeepEqual(stockHistory(a, row.ID), before) {
		t.Fatal("cross-team inventory changed")
	}
}

func TestStockConcurrentReceipt(t *testing.T) {
	a := localAPI(t)
	row := stockHistory(a, "BX-01").Row
	payload, err := json.Marshal(stockInput(row, "restock", 100))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	codes := [2]int{}
	for i := range codes {
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787/api/stock", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-QuoteFlow-User", a.userID)
			req.AddCookie(a.cookie)
			out := httptest.NewRecorder()
			a.handler.ServeHTTP(out, req)
			codes[i] = out.Code
		})
	}
	wg.Wait()
	if (codes != [2]int{200, 409} && codes != [2]int{409, 200}) || stockHistory(a, row.ID).Row.Stock != row.Stock+100 {
		t.Fatalf("double registration %+v", codes)
	}
}
