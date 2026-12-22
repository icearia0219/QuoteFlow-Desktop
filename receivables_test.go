package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/xuri/excelize/v2"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/sheets"
)

func collectionPage(t *testing.T, a testAPI) receivablePage {
	t.Helper()
	return decoded[receivablePage](t, a.call("receivables", nil, 200))
}

func statementLink(p receivablePage, customer, status, order string) string {
	return fmt.Sprintf("receivables.xlsx?revision=%d&day=%s&customer=%s&status=%s&order=%s", p.Revision, p.Day, url.QueryEscape(customer), url.QueryEscape(status), url.QueryEscape(order))
}
func draftLink(p receivablePage, order, kind string) string {
	return fmt.Sprintf("receivables?draft=1&revision=%d&day=%s&order=%s&kind=%s", p.Revision, p.Day, url.QueryEscape(order), url.QueryEscape(kind))
}

func TestReceivablesStageDatesAndReceipts(t *testing.T) {
	a := localAPI(t)
	q := a.state().Quotes[0]
	if n := len(collectionPage(t, a).Rows); n != 0 {
		t.Fatal("quotes are not unpaid orders")
	}
	o := decoded[domain.Order](t, a.call("orders", newOrder(q, 40000), 200))
	before := collectionPage(t, a)
	if len(before.Rows) != 2 || before.Rows[0].Status != "未约定" || before.Rows[1].Amount != 204000 || before.Rows[0].Paid != 0 {
		t.Fatalf("old data %+v", before.Rows)
	}
	in := collectionChange{OrderID: o.ID, OrderRevision: o.Revision, DepositDue: day(-3), FinalDue: day(1), Note: "private-note"}
	plan := decoded[CollectionPlan](t, a.call("receivables", in, 200))
	trace := readRecord(t, a, plan.TraceID)
	if !trace.Committed || trace.Operation != "receivable" || trace.OrderID != o.ID || trace.QuoteID != q.ID || trace.ParentTraceID != o.TraceID || plan.OwnerID != a.userID || plan.Revision != 1 {
		t.Fatalf("bad plan or trace %+v %+v", plan, trace)
	}
	if bytes.Contains(a.call("traces/"+plan.TraceID, nil, 200), []byte(in.Note)) {
		t.Fatal("private note in technical trace")
	}
	if after := a.state(); !reflect.DeepEqual(o, after.Orders[0]) || after.Logs[0].OrderID != o.ID || after.Logs[0].ActorID != a.userID || after.Logs[0].TraceID != plan.TraceID {
		t.Fatal("plan mutated order or not logged")
	}
	a.call("receivables", in, 409)
	a.call(statementLink(before, "", "", ""), nil, 409)
	a.call(draftLink(before, o.ID, "定金"), nil, 409)
	aged := collectionPage(t, a)
	if aged.Rows[0].Status != "已逾期" || aged.Rows[0].OverdueDays != 3 || aged.Rows[1].Status != "未到期" || aged.Rows[1].Blocked != "先核对定金" {
		t.Fatalf("separate age buckets %+v", aged.Rows)
	}
	a.call(draftLink(aged, o.ID, "尾款"), nil, 400)
	take := func(amount int64, ref string) {
		t.Helper()
		o = decoded[domain.Order](t, a.call("orders", orderChange{Action: "receive", OrderID: o.ID, Revision: o.Revision, Amount: amount, Reference: ref}, 200))
	}
	take(25001, "private-payment")
	in.Revision = plan.Revision
	a.call("receivables", in, 409)
	part := collectionPage(t, a)
	if len(part.Rows) != 2 || part.Rows[0].Paid != 25001 || part.Rows[0].Balance != 218999 || part.Rows[1].Paid != 0 {
		t.Fatalf("partial settlement %+v", part.Rows)
	}
	draft := string(a.call(draftLink(part, o.ID, "定金"), nil, 200))
	if !strings.Contains(draft, "149.99") {
		t.Fatal(draft)
	}
	for _, secret := range []string{"private-", q.ID, o.ID, q.ClientName, q.ClientContact, o.TraceID, "逾期", "催"} {
		if secret != "" && strings.Contains(draft, secret) {
			t.Fatal("private fields or pressure in draft", draft)
		}
	}
	take(15000, "deposit-plus-one-cent")
	tail := collectionPage(t, a)
	if len(tail.Rows) != 1 || tail.Rows[0].Kind != "尾款" || tail.Rows[0].Paid != 1 || tail.Rows[0].Blocked != "" || tail.Rows[0].Balance != 203999 {
		t.Fatal(tail.Rows)
	}
	in.OrderRevision = o.Revision
	in.DepositDue = day(-1)
	a.call("receivables", in, 400)
	in.DepositDue, in.FinalDue = plan.DepositDue, day(0)
	plan = decoded[CollectionPlan](t, a.call("receivables", in, 200))
	if r := readRecord(t, a, plan.TraceID); r.ParentTraceID != o.TraceID {
		t.Fatalf("should link latest payment %s", r.ParentTraceID)
	}
	o = decoded[domain.Order](t, a.call("orders", orderChange{Action: "ship", OrderID: o.ID, Revision: o.Revision, Tracking: "private-shipping"}, 200))
	if r := collectionPage(t, a).Rows[0]; r.Status != "今日应收" || r.OverdueDays != 0 || r.Amount-r.Paid != 203999 {
		t.Fatal(r)
	}
	take(203999, "last-cent")
	if len(collectionPage(t, a).Rows) > 0 {
		t.Fatal("completed order still shown")
	}
	in.Revision, in.OrderRevision = plan.Revision, o.Revision
	a.call("receivables", in, 400)
}

func TestReceivablesFullAndCancelled(t *testing.T) {
	a := localAPI(t)
	before := a.state()
	makeOrder := func(i int) domain.Order {
		return decoded[domain.Order](t, a.call("orders", newOrder(before.Quotes[i], 0), 200))
	}
	first := makeOrder(0)
	second := makeOrder(5)
	a.call("receivables", collectionChange{OrderID: first.ID, OrderRevision: 1, DepositDue: day(0)}, 400)
	a.call("receivables", collectionChange{OrderID: first.ID, OrderRevision: 1, FinalDue: day(0)}, 200)
	a.call("orders", orderChange{Action: "cancel", OrderID: first.ID, Revision: 1}, 200)
	a.call("receivables", collectionChange{OrderID: first.ID, OrderRevision: 2, Revision: 1, FinalDue: day(1)}, 400)
	p := collectionPage(t, a)
	if len(p.Rows) != 1 || p.Rows[0].Kind != "全款" || p.Rows[0].OrderID != second.ID || p.Rows[0].Status != "未约定" {
		t.Fatal(p)
	}
	a.call("orders", orderChange{Action: "receive", OrderID: second.ID, Revision: 1, Amount: second.Total, Reference: "test-paid"}, 200)
	if len(collectionPage(t, a).Rows) > 0 {
		t.Fatal("fully paid reserved order still shown")
	}
}

func TestReceivablesContactPolicy(t *testing.T) {
	s, err := openStore(filepath.Join(t.TempDir(), "hold.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.update(func(w *Workspace) error {
		q := &w.Quotes[0]
		q.AwaitCustomer, q.FollowUp = true, day(0)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, routes(s))
	q := a.state().Quotes[0]
	o := decoded[domain.Order](t, a.call("orders", newOrder(q, 0), 200))
	p := collectionPage(t, a)
	if !o.WaitForCustomer || o.ContactAfter != day(0) || p.Rows[0].Blocked != "等待客户主动联系" {
		t.Fatal("hold lost on conversion")
	}
	a.call(draftLink(p, o.ID, "全款"), nil, 400)
	w := a.state()
	if w.receivables(day(1)).Rows[0].Blocked != "" {
		t.Fatal("hold outlived date")
	}
	w.Quotes[0].AwaitCustomer, w.Quotes[0].FollowUp = true, ""
	if w.receivables(day(4)).Rows[0].Blocked == "" {
		t.Fatal("indefinite quote hold ignored")
	}
	w.Quotes[0].AwaitCustomer = false
	w.Orders[0].ContactAfter = ""
	if w.receivables(day(4)).Rows[0].Blocked == "" {
		t.Fatal("indefinite order hold ignored")
	}
	w.Orders[0].WaitForCustomer = false
	w.Quotes[4].CustomerID, w.Quotes[4].AwaitCustomer, w.Quotes[4].FollowUp = o.CustomerID, true, day(4)
	if w.receivables(day(4)).Rows[0].Blocked == "" {
		t.Fatal("other active customer request ignored")
	}
	w.Orders[0].ContactAfter, w.Orders[0].WaitForCustomer = "2025-02-30", true
	if w.receivables(day(5)).Rows[0].Blocked == "" {
		t.Fatal("bad date allowed contact")
	}
}

func TestReceivablesIsolationAndValidation(t *testing.T) {
	a := localAPI(t)
	o := decoded[domain.Order](t, a.call("orders", newOrder(a.state().Quotes[0], 12500), 200))
	initial := a.state()
	valid := collectionChange{OrderID: o.ID, OrderRevision: o.Revision, DepositDue: day(0), FinalDue: day(2), OnHold: true}
	for _, field := range []string{"2025-02-29", "0000-01-01", "明天", "2026-1-1", "2023-04-31", "2026-06-01T13:00:00Z", day(4)} {
		bad := valid
		bad.DepositDue = field
		a.call("receivables", bad, 400)
	}
	for _, note := range []string{"A\x00B", strings.Repeat("长", 241)} {
		bad := valid
		bad.Note = note
		a.call("receivables", bad, 400)
	}
	a.call("receivables", map[string]any{"orderId": o.ID, "orderRevision": o.Revision, "ownerId": "other"}, 400)
	a.call("receivables", map[string]any{"orderId": o.ID, "orderRevision": o.Revision, "paid": 1}, 400)
	if !reflect.DeepEqual(initial, a.state()) {
		t.Fatal("invalid command committed")
	}
	unauthorized := testAPI{t: t, handler: a.handler}
	unauthorized.call("receivables", nil, 401)
	unauthorized.call("receivables", valid, 401)
	unauthorized.call("receivables.xlsx", nil, 401)
	prior := collectionPage(t, a)
	plan := decoded[CollectionPlan](t, a.call("receivables", valid, 200))
	p := collectionPage(t, a)
	a.call(draftLink(prior, o.ID, "定金"), nil, 409)
	a.call(draftLink(p, o.ID, "定金"), nil, 400)
	if p.Rows[0].Blocked != "已暂停联系" {
		t.Fatal("local pause ignored")
	}
	f := authFixture{T: t, handler: a.handler}
	view, cookie := f.authCall(nil, "/register", testRegistration("collection-outsider"), 200)
	other := testAPI{t, a.handler, cookie, view.User.ID}
	other.call("receivables", valid, 409)
	other.call("traces/"+plan.TraceID, nil, 404)
	empty := collectionPage(t, other)
	if len(empty.Rows) != 0 || len(other.state().CollectionPlans) != 0 {
		t.Fatal("plans visible across teams")
	}
	other.call(statementLink(empty, "", "", o.ID), nil, 400)
	other.call(draftLink(empty, o.ID, "定金"), nil, 409)
}

func TestReceivablesStatementAndPrecision(t *testing.T) {
	s, err := openStore(filepath.Join(t.TempDir(), "report.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.update(func(w *Workspace) error {
		w.Quotes[0].ClientName = "=SUM(1,2)"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, routes(s))
	w := a.state()
	o := decoded[domain.Order](t, a.call("orders", newOrder(w.Quotes[0], 40000), 200))
	other := decoded[domain.Order](t, a.call("orders", newOrder(w.Quotes[5], 0), 200))
	plan := decoded[CollectionPlan](t, a.call("receivables", collectionChange{OrderID: o.ID, OrderRevision: o.Revision, DepositDue: day(-2), FinalDue: day(3), Note: "internal-credit-note"}, 200))
	a.call("orders", orderChange{Action: "receive", Revision: 1, OrderID: o.ID, Amount: 25551, Reference: "bank-reference"}, 200)
	page := collectionPage(t, a)
	check := func(data []byte, customer, due, summary string) {
		t.Helper()
		book, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()
		const tab = "应收对账"
		read := func(cell string) string {
			t.Helper()
			v, err := book.GetCellValue(tab, cell, excelize.Options{RawCellValue: true})
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		total, _ := book.GetRows(tab)
		formula, _ := book.GetCellFormula(tab, "A3")
		if len(total) != 4 || formula != "" || read("A3") != customer || read("F3") != due || read("F4") != summary {
			t.Fatalf("wrong statement %+v", total)
		}
		raw, _ := json.Marshal(total)
		for _, secret := range []string{"bank-reference", "internal-credit-note", plan.TraceID, plan.OwnerName, other.ID} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("unexpected data in export %s", secret)
			}
		}
	}
	check(a.call(statementLink(page, o.CustomerID, "已逾期", ""), nil, 200), "=SUM(1,2)", "144.49", "144.49")
	a.call(statementLink(page, "", "", other.ID+"-missing"), nil, 400)
	a.call(fmt.Sprintf("receivables.xlsx?revision=%d&day=%s", page.Revision, page.Day), nil, 400)
	a.call(statementLink(page, "", "今日应收", ""), nil, 400)
	a.call(statementLink(page, "", "", "")+"&customer="+o.CustomerID, nil, 400)
	large, err := sheets.Receivables(day(0), []sheets.ReceivableLine{{Customer: "+1", Amount: 8_999_999_999_999_999}})
	if err != nil {
		t.Fatal(err)
	}
	check(large, "+1", "¥ 89999999999999.99", "¥ 89999999999999.99")
}

func TestReceivablesConcurrentEditsAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.json")
	s, err := openStore(path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, routes(s))
	o := decoded[domain.Order](t, a.call("orders", newOrder(a.state().Quotes[0], 0), 200))
	in := collectionChange{OrderID: o.ID, OrderRevision: 1, FinalDue: day(3)}
	data, _ := json.Marshal(in)
	codes := [2]int{}
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/receivables", bytes.NewReader(data))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-QuoteFlow-User", a.userID)
			req.AddCookie(a.cookie)
			out := httptest.NewRecorder()
			a.handler.ServeHTTP(out, req)
			codes[i] = out.Code
		}()
	}
	wg.Wait()
	if codes != [2]int{200, 409} && codes != [2]int{409, 200} {
		t.Fatal(codes)
	}
	s, err = openStore(path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	b := demoAPI(t, routes(s))
	p := collectionPage(t, b).Rows[0].Plan
	if p.Revision != 1 || p.OwnerID != a.userID || p.FinalDue != in.FinalDue {
		t.Fatal("plan lost after reopen")
	}
	in.Revision = 1
	p2 := decoded[CollectionPlan](t, b.call("receivables", in, 200))
	if p2.OwnerID != a.userID || readRecord(t, b, p2.TraceID).ParentTraceID != p.TraceID {
		t.Fatal("silent takeover or missing parent")
	}
	in.Revision, in.TakeOver = 2, true
	p3 := decoded[CollectionPlan](t, b.call("receivables", in, 200))
	if p3.OwnerID != b.userID || p3.OwnerName != "演示用户" {
		t.Fatal("owner was not derived from the new session")
	}
}
