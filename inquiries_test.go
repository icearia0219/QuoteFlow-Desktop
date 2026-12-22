package main

import (
	"bytes"
	"net/http"
	"path/filepath"
	"quoteflow/internal/domain"
	"strings"
	"testing"
)

func turn(t *testing.T, a testAPI, cust, text string, prev *domain.Result) domain.Result {
	t.Helper()
	body := map[string]any{"customerId": cust, "message": text}
	if prev != nil {
		body["current"] = prev.Draft
		body["sourceTraceId"] = prev.TraceID
	}
	return decoded[domain.Result](t, a.call("analyze", body, 200))
}
func recent(t *testing.T, a testAPI) []inquirySummary {
	t.Helper()
	return decoded[struct{ Items []inquirySummary }](t, a.call("inquiries", nil, 200)).Items
}

func TestInquiryAfterRestart(t *testing.T) {
	for _, key := range []string{"QUOTEFLOW_MODEL", "QUOTEFLOW_BASE_URL", "QUOTEFLOW_API_KEY"} {
		t.Setenv(key, "")
	}
	path := filepath.Join(t.TempDir(), "base.json")
	fresh := func() http.Handler {
		s, err := openStore(path, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return routes(s)
	}
	f := authFixture{T: t, handler: fresh()}
	login := func(op, name, invite string) testAPI {
		input := testRegistration(name)
		input["invite"] = invite
		view, cookie := f.authCall(nil, op, input, 200)
		return testAPI{t, f.handler, cookie, view.User.ID}
	}
	a := login("/register", "owner", "")
	code := decoded[accountView](t, a.call("auth/invite", map[string]string{"role": "sales"}, 200)).Invite
	b := login("/register", "second", code)
	stranger := login("/register", "third", "")
	a.call("customers", domain.Customer{Name: "模拟客户"}, 200)
	p := seed(true).Products[2]
	p.ID = ""
	a.call("products", p, 200)
	cust := a.state().Customers[0].ID
	one := turn(t, a, cust, "小号白色礼品盒多少钱", nil)
	two := turn(t, a, cust, "100个", &one)
	if two.Draft.Total != 52000 || len(recent(t, a)) != 1 {
		t.Fatal(two)
	}
	a.call("inquiries/"+one.TraceID, nil, 404)
	a.call("quotes", Change{Action: "save", SourceTraceID: one.TraceID, Quote: one.Draft}, 409)
	for _, other := range []testAPI{b, stranger} {
		if len(recent(t, other)) != 0 {
			t.Fatal("inquiry list escaped owner")
		}
		other.call("inquiries/"+two.TraceID, nil, 404)
		other.call("inquiries/"+two.TraceID+"/discard", map[string]any{}, 404)
		data := other.call("state", nil, 200)
		if bytes.Contains(data, []byte("openInquiries")) || bytes.Contains(data, []byte("pendingTraces")) || bytes.Contains(data, []byte("单价 5.20 元")) {
			t.Fatal("private checkpoint leaked into team state")
		}
	}
	f.handler = fresh()
	a.handler = f.handler
	a.call("inquiries", nil, 401)
	a = login("/login", "owner", "")
	before := a.call("state", nil, 200)
	var result = decoded[struct {
		Thread  []string
		Res     domain.Result
		Message string
	}](t, a.call("inquiries/"+two.TraceID, nil, 200))
	if strings.Join(result.Thread, "→") != "小号白色礼品盒多少钱→100个" || result.Message != "100个" || result.Res.TraceID != two.TraceID || result.Res.Reply != two.Reply {
		t.Fatal(result)
	}
	if !bytes.Equal(before, a.call("state", nil, 200)) {
		t.Fatal("restoration changed business state")
	}
	broken := two.Draft
	broken.Title = ""
	a.call("quotes", Change{Action: "save", Quote: broken, SourceTraceID: two.TraceID}, 400)
	if len(recent(t, a)) != 1 {
		t.Fatal("failed submission consumed snapshot")
	}
	save := Change{Action: "save", Quote: two.Draft, SourceTraceID: two.TraceID}
	a.call("quotes", save, 200)
	a.call("quotes", save, 409)
	if len(a.state().Quotes) != 1 || len(recent(t, a)) != 0 {
		t.Fatal("duplicate save or stale snapshot")
	}
	a.call("inquiries/"+two.TraceID, nil, 404)
}

func TestInquiryDiscardExpiryAndCap(t *testing.T) {
	a := localAPI(t)
	one := turn(t, a, "c01", "牛皮纸袋500个", nil)
	for range perMemberLimit {
		turn(t, a, "c01", "牛皮纸袋600个", nil)
	}
	list := recent(t, a)
	if len(list) != perMemberLimit {
		t.Fatal(len(list))
	}
	a.call("inquiries/"+one.TraceID, nil, 404)
	a.call("inquiries/"+list[0].TraceID+"/discard", map[string]string{}, 200)
	if len(recent(t, a)) != perMemberLimit-1 || len(a.state().Logs) == 0 {
		t.Fatal("discard")
	}
	t0 := now()
	s := inquirySnapshot{ActorID: a.userID, At: t0, Result: one, Thread: []string{"xx"}}
	if !s.available(a.userID, t0) || s.available(a.userID, t0.Add(inquiryLifetime)) {
		t.Fatal("expiry boundary")
	}
	w := a.state()
	s.Result.Draft.FollowUp = day(3)
	s.Basis = w.basis("c01", false)
	if s.staleReason(&w, t0) != "" || s.staleReason(&w, t0.AddDate(0, 0, 1)) == "" {
		t.Fatal("cross-day reminder reused")
	}
}

func TestInquiryStaleData(t *testing.T) {
	a := localAPI(t)
	one := turn(t, a, "c01", "牛皮纸袋500个", nil)
	p := a.state().Products[0]
	p.Stock++
	a.call("products", p, 200)
	items := recent(t, a)
	if len(items) != 1 || !items[0].Stale || items[0].Reason == "" {
		t.Fatal("stale catalog accepted")
	}
	a.call("inquiries/"+one.TraceID, nil, 409)
	a.call("quotes", Change{Action: "save", SourceTraceID: one.TraceID, Quote: one.Draft}, 409)
	_, q := a.state().quote("QT-1026")
	updated := decoded[domain.Result](t, a.call("analyze", map[string]any{"customerId": q.CustomerID, "current": q, "message": "纸袋改成300个"}, 200))
	a.call("inquiries/"+updated.TraceID, nil, 200)
	q.FollowUp = day(10)
	a.call("quotes", Change{Action: "followup", Quote: q}, 200)
	a.call("inquiries/"+updated.TraceID, nil, 409)
}
