package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

func personalRegistration(name string) accountInput {
	return accountInput{Name: name, Username: name, Password: fixturePass, Personal: true}
}

func (f *authFixture) personalUser(name string) testAPI {
	f.Helper()
	res, cookie := f.authCall(nil, "/register", personalRegistration(name), 200)
	if res.User == nil || !res.User.Personal || res.User.Role != "admin" || !chatTeam.MatchString(res.User.TeamID) {
		f.Fatal("expected an independent personal workspace")
	}
	return testAPI{f.T, f.handler, cookie, res.User.ID}
}

func (a testAPI) personalDraftQuote(customer string) domain.Quote {
	a.t.Helper()
	a.call("customers", domain.Customer{Name: customer}, 200)
	p := seed(true).Products[2]
	p.ID = ""
	a.call("products", p, 200)
	ask := gin.H{"customerId": a.state().Customers[0].ID, "message": "一百个白色小号礼品盒多少钱"}
	result := decoded[domain.Result](a.t, a.call("analyze", ask, 200))
	return decoded[domain.Quote](a.t, a.call("quotes", Change{Action: "save", Quote: result.Draft, SourceTraceID: result.TraceID}, 200))
}

func TestPersonalConfirmExportFulfillment(t *testing.T) {
	f := teamTestServer(t)
	a := f.personalUser("owner")
	if w := a.state(); w.Demo || len(w.Products)+len(w.Customers)+len(w.Quotes) != 0 {
		t.Fatal("personal workspace must start empty")
	}
	automatic := func(a testAPI) bool {
		return decoded[struct{ Automatic bool }](t, a.call("workbench", nil, 200)).Automatic
	}
	if !automatic(a) {
		t.Fatal("new personal workspace should enable local suggestions")
	}
	a.call("workbench", assistCommand{Action: "disable"}, 200)
	q := a.personalDraftQuote("我的客户")
	other := f.personalUser("second")
	foreign := other.personalDraftQuote("另一客户")
	if q.ID != foreign.ID || q.CustomerID == foreign.CustomerID {
		t.Fatal("need a local number collision")
	}
	other.call("quotes", Change{Action: "confirm", Quote: q}, 409)
	other.call("quotes/"+q.ID+"/export", nil, 400)
	if !reflect.DeepEqual(other.state().Quotes[0], foreign) {
		t.Fatal("cross-account quote altered")
	}
	a.call("quotes/"+q.ID+"/export", nil, 400)
	s := decoded[struct {
		User   Member
		Agenda []agendaItem
	}](t, a.call("state", nil, 200))
	if !s.User.Personal || q.Status != "draft" {
		t.Fatal("personal draft missing")
	}
	for _, task := range s.Agenda {
		if task.Kind == "review" {
			t.Fatal("personal draft created approval task")
		}
	}
	change := func(action string, q domain.Quote, ack bool) domain.Quote {
		return decoded[domain.Quote](t, a.call("quotes", Change{Action: action, Quote: q, Acknowledge: ack}, 200))
	}
	draft := q
	draft.Items[0].Price--
	saved := change("save", draft, false)
	if saved.Version != 2 || saved.ReviewedBy != "" || saved.SubmittedBy != "" || len(saved.Warnings) == 0 {
		t.Fatal("revision reused old approval or missing discount warning")
	}
	a.call("quotes", Change{Action: "approve", Quote: saved, Acknowledge: true}, 403)
	a.call("quotes", Change{Action: "submit", Quote: saved}, 403)
	a.call("quotes", Change{Action: "confirm", Quote: saved}, 400)
	a.call("quotes", Change{Action: "confirm", Quote: q, Acknowledge: true}, 409)
	if !reflect.DeepEqual(a.state().Quotes[0], saved) {
		t.Fatal("rejected command changed draft")
	}
	beforeLogs := len(a.state().Logs)
	approved := change("confirm", saved, true)
	if approved.Status != "approved" || approved.AuthorID != a.userID || approved.SubmittedBy != "" || approved.ReviewedBy != "" || approved.ReviewerName != "" || approved.SubmitterName != "" || approved.Total != 51900 || approved.Revision != saved.Revision+1 || len(a.state().Logs) != beforeLogs+1 {
		t.Fatal("personal actor, status or amount lost")
	}
	log := a.state().Logs[0]
	tr := readRecord(t, a, log.TraceID)
	if log.Action != "本人确认报价" || log.ActorID != a.userID || tr.Action != "confirm" || tr.ActorID != a.userID || !tr.Committed || tr.Version != approved.Version {
		t.Fatal("personal review missing audit evidence")
	}
	other.call("traces/"+log.TraceID, nil, 404)
	a.call("quotes/"+approved.ID+"/export", nil, 200)
	sent := change("sent", approved, false)
	o := decoded[domain.Order](t, a.call("orders", newOrder(sent, 10000), 200))
	next := func(action string, amount int64, ref string) {
		o = decoded[domain.Order](t, a.call("orders", orderChange{OrderID: o.ID, Revision: o.Revision, Action: action, Amount: amount, Reference: ref, Tracking: ref}, 200))
	}
	next("receive", 10000, "deposit")
	next("ship", 0, "tracking")
	next("receive", o.Total-o.Paid, "balance")
	if o.Status != "completed" || o.Paid != approved.Total || len(o.Receipts) != 2 || a.state().Products[0].Reserved != 0 {
		t.Fatal("solo workflow cannot complete with one user")
	}
	f.handler = routes(f.store)
	login, cookie := f.authCall(nil, "/login", testRegistration("owner"), 200)
	again := testAPI{t, f.handler, cookie, a.userID}
	if *login.User != s.User || automatic(again) || !reflect.DeepEqual(again.state().Orders[0], o) {
		t.Fatal("personal mode, opt-out or order lost across restart")
	}
}

func TestPersonalModeNotGrantedByClientOrMembershipCount(t *testing.T) {
	f := teamTestServer(t)
	a := f.personalUser("personal")
	a.call("auth/invite", gin.H{"role": "reviewer", "personal": false}, 403)
	members := decoded[accountView](t, a.call("auth/members", nil, 200)).Members
	if len(members) != 1 || members[0].ID != a.userID {
		t.Fatal("personal membership leak")
	}
	team := f.createTeamUser("company", nil, "")
	q := team.teamQuote("公司客户")
	login, cookie := f.authCall(nil, "/login", personalRegistration("company"), 200)
	if login.User.Personal || login.User.TeamID == "legacy" {
		t.Fatal("team switched through login or inherited unclaimed data")
	}
	client := testAPI{t, f.handler, cookie, team.userID}
	client.call("quotes", gin.H{"action": "approve", "quote": q, "personal": true, "acknowledge": true}, 403)
	client.call("quotes", gin.H{"action": "confirm", "quote": q, "personal": true, "acknowledge": true}, 403)
	code := decoded[accountView](t, team.call("auth/invite", gin.H{"role": "reviewer"}, 200)).Invite
	in := personalRegistration("joiner")
	in.Invite = code
	f.authCall(nil, "/register", in, 400)
	in.Personal = false
	reviewer, joined := f.authCall(nil, "/register", in, 200)
	if reviewer.User.Personal || reviewer.User.Role != "reviewer" {
		t.Fatal("unexpected joiner privilege")
	}
	testAPI{t, f.handler, joined, reviewer.User.ID}.call("quotes", Change{Action: "approve", Quote: q, Acknowledge: true}, 200)
}

func TestPersonalIsolatesUnclaimedLegacy(t *testing.T) {
	f := teamTestServer(t)
	if err := f.store.update(func(w *Workspace) error {
		w.Customers = []domain.Customer{{ID: "legacy-c", Name: "原工作区"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := f.personalUser("solo")
	owner := f.createTeamUser("owner", nil, "")
	in := personalRegistration("other")
	in.TeamName = strings.Repeat("ignored", 20)
	res, _ := f.authCall(nil, "/register", in, 200)
	w, err := f.store.read()
	if err != nil || len(w.Customers) != 1 || w.Customers[0].Name != "原工作区" || len(owner.state().Customers) != 0 || len(a.state().Customers) != 0 || res.User.TeamName != "other的个人工作区" {
		t.Fatal("legacy data altered or exposed, or personal signup depended on team name")
	}
}

func TestPersonalLegacyPendingReturnOrConfirm(t *testing.T) {
	f := teamTestServer(t)
	a := f.personalUser("oldowner")
	u := decoded[accountView](t, a.call("auth", nil, 200)).User
	q := a.personalDraftQuote("原客户")
	s := &Store{path: filepath.Join(f.store.path+".teams", u.TeamID+".json")}
	if err := s.update(func(w *Workspace) error {
		q.Status, q.SubmittedBy, q.SubmitterName = "pending", u.ID, u.Name
		q.Revision++
		w.Quotes[0] = q
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.call("quotes", Change{Action: "approve", Quote: q}, 403)
	draft := decoded[domain.Quote](t, a.call("quotes", Change{Action: "reject", Quote: q}, 200))
	if draft.Status != "draft" || draft.ReviewedBy != "" || draft.SubmittedBy != "" || a.state().Logs[0].Action != "本人退回草稿" {
		t.Fatal("old pending remained in team review")
	}
	approved := decoded[domain.Quote](t, a.call("quotes", Change{Action: "confirm", Quote: draft, Acknowledge: true}, 200))
	if approved.Status != "approved" || approved.ReviewedBy != "" || approved.SubmittedBy != "" {
		t.Fatal("returned personal quote cannot be confirmed")
	}
}

func TestPersonalInvalidMembershipAndStaleInvite(t *testing.T) {
	f := newAuthFixture(t, true)
	owner, _ := f.authCall(nil, "/register", personalRegistration("solo"), 200)
	book, err := f.service.loadBook()
	if err != nil {
		t.Fatal(err)
	}
	book.Invites[tokenHash("orphan")] = invitation{TeamID: owner.User.TeamID, Role: "sales", ExpiresAt: f.time.Add(inviteLifetime)}
	if err := f.service.saveBook(book); err != nil {
		t.Fatal(err)
	}
	in := testRegistration("joiner")
	in["invite"] = "orphan"
	f.authCall(nil, "/register", in, 400)
	other := book.Accounts[0]
	other.User.ID = "other"
	other.User.Username = "other"
	other.User.Role = "sales"
	other.User.Personal = false
	book.Accounts = append(book.Accounts, other)
	if err := f.service.saveBook(book); err != nil {
		t.Fatal(err)
	}
	f.authCall(nil, "/login", testRegistration("solo"), 503)
}

func TestPersonalRequiresBothStoredIdentities(t *testing.T) {
	actor := Member{ID: "owner", Role: "admin", Personal: true}
	for _, q := range []domain.Quote{
		{AuthorID: "owner", SubmittedBy: "other"},
		{AuthorID: "other", SubmittedBy: "owner"},
		{AuthorID: "owner"},
		{SubmittedBy: "owner"},
		{AuthorID: "other", SubmittedBy: "other"},
	} {
		q.ID, q.Status = "QT-1001", "pending"
		w := Workspace{Quotes: []domain.Quote{q}}
		forged := q
		forged.AuthorID, forged.SubmittedBy = actor.ID, actor.ID
		if w.mayReview(q, actor) {
			t.Fatal("personal access granted for foreign authorship")
		}
		for _, action := range []string{"approve", "reject", "confirm"} {
			if _, err := w.changeAs(Change{Action: action, Quote: forged, Acknowledge: true}, actor); err != denied {
				t.Fatal("accepted client-authored identities")
			}
		}
	}
}

func TestPersonalConfirmRevalidatesSavedDraft(t *testing.T) {
	f := teamTestServer(t)
	a := f.personalUser("owner")
	q := a.personalDraftQuote("我的客户")
	u := decoded[accountView](t, a.call("auth", nil, 200)).User
	for name, change := range map[string]func(*Workspace){
		"stock":     func(w *Workspace) { w.Products[0].Stock = 0 },
		"pricing":   func(w *Workspace) { w.Products[0].Tiers[0].Price++ },
		"customer":  func(w *Workspace) { w.Customers[0].Name = "修改后的客户" },
		"total":     func(w *Workspace) { w.Quotes[0].Total++ },
		"questions": func(w *Workspace) { w.Quotes[0].Questions = []string{"待确认"} },
		"foreign":   func(w *Workspace) { w.Quotes[0].AuthorID = "another" },
		"delivery":  func(w *Workspace) { w.Quotes[0].Delivery = day(0) },
	} {
		t.Run(name, func(t *testing.T) {
			w := a.state()
			change(&w)
			if _, err := w.changeAs(Change{Action: "confirm", Quote: q, Acknowledge: true}, *u); err == nil || w.Quotes[0].Status != "draft" {
				t.Fatal("confirmed a stale or incomplete draft")
			}
		})
	}
}
