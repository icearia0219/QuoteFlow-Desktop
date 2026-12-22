package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"quoteflow/internal/domain"
	"reflect"
	"strings"
	"testing"
)

// Exercise the same middleware and cookie boundary as the React client.
func TestTeamIsolationAndReview(t *testing.T) {
	t.Setenv("QUOTEFLOW_API_KEY", "")
	s, err := openStore(filepath.Join(t.TempDir(), "base.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	h := routes(s)
	f := &authFixture{T: t, handler: h}
	register := func(name, invite string) testAPI {
		in := testRegistration(name)
		in["invite"] = invite
		view, cookie := f.authCall(nil, "/register", in, 200)
		return testAPI{t, h, cookie, view.User.ID}
	}
	client := testAPI{t: t, handler: h}
	for _, endpoint := range []string{"state", "catalog.xlsx", "inquiry.xlsx", "deepseek", "quotes/QT-1026/review", "quotes/QT-1026/export"} {
		client.call(endpoint, nil, 401)
	}
	client.call("quotes", map[string]string{"action": "submit"}, 401)
	a := register("owner", "")
	stranger := register("other", "")
	invite := func(role string) string {
		return decoded[accountView](t, a.call("auth/invite", map[string]string{"role": role}, 200)).Invite
	}
	sales := register("seller", invite("sales"))
	reviewer := register("reviewer", invite("reviewer"))
	outsider := stranger.state()
	if len(outsider.Customers) > 0 || len(a.state().Quotes) > 0 || a.state().Demo {
		t.Fatal("private workspace must be empty")
	}
	demo := demoAPI(t, h)
	before := demo.state()
	staleTab := testAPI{t, h, stranger.cookie, a.userID}
	staleTab.call("customers", domain.Customer{Name: "stale"}, 401)
	a.call("customers", domain.Customer{Name: "测试客户"}, 200)
	p := before.Products[2]
	p.ID = ""
	a.call("products", p, 200)
	shared := sales.state()
	if len(shared.Customers) != 1 || len(shared.Products) != 1 || shared.Customers[0].Name != "测试客户" {
		t.Fatal("invited members cannot access shared catalog")
	}
	result := decoded[domain.Result](t, sales.call("analyze", map[string]string{"customerId": shared.Customers[0].ID, "message": "要一百个小号礼品盒白色的多少钱"}, 200))
	if result.Draft.Total != 52000 || !strings.Contains(result.Reply, "5.20") {
		t.Fatal(result.Reply)
	}
	change := func(user testAPI, q domain.Quote, action string, want int) domain.Quote {
		body := user.call("quotes", Change{Action: action, Quote: q, Acknowledge: true}, want)
		if want != 200 {
			return domain.Quote{}
		}
		return decoded[domain.Quote](t, body)
	}
	result.Draft.AuthorID = "forged"
	result.Draft.ReviewedBy = "forged"
	q := change(a, result.Draft, "save", 200)
	if q.AuthorID != a.userID || q.ReviewedBy != "" {
		t.Fatal("client chose its own audit history")
	}
	q = change(sales, q, "submit", 200)
	if q.SubmittedBy != sales.userID {
		t.Fatal("submitter not recorded")
	}
	forged := q
	forged.SubmittedBy, forged.AuthorID = "fake", "fake"
	change(a, forged, "approve", 403)
	change(a, forged, "reject", 403)
	change(sales, q, "approve", 403)
	change(stranger, q, "approve", 409)
	stranger.call("quotes/"+q.ID+"/export", nil, 400)
	if !reflect.DeepEqual(stranger.state(), outsider) || !reflect.DeepEqual(demo.state(), before) {
		t.Fatal("team writes escaped team")
	}
	q = change(reviewer, q, "reject", 200)
	q = change(sales, q, "save", 200)
	q = change(a, q, "submit", 200)
	change(a, q, "approve", 403)
	q = change(reviewer, q, "approve", 200)
	if q.Status != "approved" || q.ReviewedBy != reviewer.userID || q.ReviewerName == "" {
		t.Fatal("missing reviewer")
	}
	logs := sales.state().Logs
	if logs[0].ActorID != reviewer.userID || logs[0].ActorRole != "reviewer" || logs[1].ActorID != a.userID {
		t.Fatal("unattributed decisions")
	}
	sales.call("quotes/"+q.ID+"/export", nil, 200)
	q = change(reviewer, q, "save", 200)
	if q.ReviewedBy != "" || q.SubmittedBy != "" || q.AuthorID != reviewer.userID {
		t.Fatal("revision reused approval")
	}
	q = change(reviewer, q, "submit", 200)
	change(reviewer, q, "approve", 403)
	change(sales, q, "approve", 403)
	q = change(a, q, "approve", 200)
	if q.ReviewedBy != a.userID {
		t.Fatal("independent admin could not approve")
	}
	a.call("auth/logout", map[string]string{}, 200)
	a.call("state", nil, 401)
	// A fresh server keeps teams and records, but requires a fresh login.
	next := routes(s)
	f.handler = next
	again, cookie := f.authCall(nil, "/login", testRegistration("seller"), 200)
	after := testAPI{t, next, cookie, again.User.ID}
	if got := after.state().Quotes[0]; !reflect.DeepEqual(got, q) {
		t.Fatal("team was not restored on restart")
	}
	if len(testAPI{t, next, nil, ""}.call("state", nil, http.StatusUnauthorized)) == 0 {
		t.Fatal("expected login error")
	}
}

func teamTestServer(t *testing.T) *authFixture {
	t.Helper()
	t.Setenv("QUOTEFLOW_API_KEY", "")
	s, err := openStore(filepath.Join(t.TempDir(), "team.json"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	return &authFixture{T: t, store: s, handler: routes(s)}
}

func (f *authFixture) createTeamUser(name string, owner *testAPI, role string) testAPI {
	f.Helper()
	in := testRegistration(name)
	if owner != nil {
		in["invite"] = decoded[accountView](f.T, owner.call("auth/invite", map[string]string{"role": role}, 200)).Invite
	}
	view, cookie := f.authCall(nil, "/register", in, 200)
	return testAPI{f.T, f.handler, cookie, view.User.ID}
}

func (a testAPI) teamQuote(customer string) domain.Quote {
	a.t.Helper()
	a.call("customers", domain.Customer{Name: customer}, 200)
	p := seed(true).Products[2]
	p.ID = ""
	a.call("products", p, 200)
	ask := map[string]string{"customerId": a.state().Customers[0].ID, "message": "要一百个小号礼品盒白色的多少钱"}
	analysis := decoded[domain.Result](a.t, a.call("analyze", ask, 200))
	saved := decoded[domain.Quote](a.t, a.call("quotes", Change{Action: "save", Quote: analysis.Draft, SourceTraceID: analysis.TraceID}, 200))
	return decoded[domain.Quote](a.t, a.call("quotes", Change{Action: "submit", Quote: saved}, 200))
}

func TestTeamConcurrentIndependentReview(t *testing.T) {
	f := teamTestServer(t)
	admin := f.createTeamUser("owner", nil, "")
	sales := f.createTeamUser("seller", &admin, "sales")
	reviewer := f.createTeamUser("check", &admin, "reviewer")
	q := sales.teamQuote("客户甲")
	before := sales.state()
	body, err := json.Marshal(Change{Action: "approve", Quote: q, Acknowledge: true})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		actor  string
		status int
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, user := range []testAPI{admin, reviewer} {
		go func() {
			req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/quotes", bytes.NewReader(body))
			req.AddCookie(user.cookie)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-QuoteFlow-User", user.userID)
			r := httptest.NewRecorder()
			<-start
			f.handler.ServeHTTP(r, req)
			results <- result{user.userID, r.Code}
		}()
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.status != 200 {
		winner, loser = loser, winner
	}
	if winner.status != 200 || loser.status != 409 {
		t.Fatalf("approval results %+v %+v", winner, loser)
	}
	after := sales.state()
	got := after.Quotes[0]
	if len(after.Logs) != len(before.Logs)+1 || after.Logs[0].ActorID != winner.actor || got.ReviewedBy != winner.actor || got.AuthorID != sales.userID || got.Revision != q.Revision+1 || got.Version != q.Version {
		t.Fatal("approval identity or revision lost")
	}
	// Both teams legitimately use the same sequence number and revision.
	other := f.createTeamUser("unrelated", nil, "")
	foreign := other.teamQuote("客户乙")
	if foreign.ID != q.ID || foreign.Revision != q.Revision {
		t.Fatal("fixture must exercise a number collision")
	}
	if strings.Contains(string(other.call("state", nil, 200)), q.CustomerID) {
		t.Fatal("state leaked the other team's customer")
	}
	other.call("traces/"+after.Logs[0].TraceID, nil, 404)
	other.call("quotes/"+q.ID+"/export", nil, 400)
	// A valid session cannot apply a different team's quote to an identically
	// numbered local one by sending a foreign customer's draft.
	reader := f.createTeamUser("other-reviewer", &other, "reviewer")
	reader.call("quotes", Change{Action: "approve", Quote: q, Acknowledge: true}, 409)
	if !reflect.DeepEqual(other.state().Quotes[0], foreign) || !reflect.DeepEqual(sales.state().Quotes[0], got) {
		t.Fatal("cross-team approval changed a quote")
	}
}

func TestLegacyWorkspaceBelongsOnlyToFirstOwner(t *testing.T) {
	s, err := openStore(filepath.Join(t.TempDir(), "legacy.json"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.update(func(w *Workspace) error {
		w.Customers = []domain.Customer{{ID: "c1", Name: "历史客户"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h := routes(s)
	f := &authFixture{T: t, handler: h}
	f.authCall(nil, "/demo", map[string]string{}, 403)
	for i, name := range []string{"owner", "independent"} {
		v, cookie := f.authCall(nil, "/register", testRegistration(name), 200)
		got := testAPI{t, h, cookie, v.User.ID}.state()
		if len(got.Customers) != 1-i || got.Demo {
			t.Fatal("incorrect legacy workspace migration")
		}
	}
}
