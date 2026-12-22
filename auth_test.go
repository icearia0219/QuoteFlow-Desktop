package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/agent"
)

func testModelClient(t *testing.T, key string) *agent.ModelClient {
	t.Helper()
	m, err := agent.NewModelClient(agent.ModelSelection{}, key)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// These tests use a disposable workspace and synthetic identities only.
type accountView struct {
	User          *Member  `json:"user"`
	DemoAvailable bool     `json:"demoAvailable"`
	First         bool     `json:"first"`
	Members       []Member `json:"members"`
	Invite        string   `json:"invite"`
	ExpiresAt     string   `json:"expiresAt"`
	Error         string   `json:"error"`
}

type authFixture struct {
	*testing.T
	store   *Store
	service *authService
	handler http.Handler
	time    time.Time
}

func newAuthFixture(t *testing.T, demo bool) *authFixture {
	t.Helper()
	s, err := openStore(filepath.Join(t.TempDir(), "base.json"), "", demo)
	if err != nil {
		t.Fatal(err)
	}
	f := &authFixture{T: t, store: s, time: time.Now()}
	f.start()
	return f
}

func (f *authFixture) start() {
	gin.SetMode(gin.TestMode)
	a := newAuth(f.store)
	a.clock = func() time.Time { return f.time }
	r := gin.New()
	a.mount(r.Group("/api"))
	f.handler, f.service = r, a
	f.Cleanup(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		for key := range a.sessions {
			a.revoke(key)
		}
	})
}

const fixturePass = "fixture-is-secret-246"

func testRegistration(username string) map[string]string {
	return map[string]string{"name": "用户" + username, "username": username, "password": fixturePass, "teamName": "工作区" + username}
}

func (f *authFixture) authCall(cookie *http.Cookie, path string, body any, want int) (accountView, *http.Cookie) {
	f.Helper()
	verb := http.MethodGet
	if body != nil {
		verb = http.MethodPost
	}
	data, err := json.Marshal(body)
	if err != nil {
		f.Fatal(err)
	}
	req := httptest.NewRequest(verb, "http://127.0.0.1:8787/api/auth"+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	var v accountView
	if rec.Code != want || json.Unmarshal(rec.Body.Bytes(), &v) != nil || (want >= 400 && v.Error == "") {
		f.Fatalf("%s %s: status %d, expected %d, error=%q", verb, path, rec.Code, want, v.Error)
	}
	for _, s := range []string{fixturePass, "password", "hash", "salt"} {
		if strings.Contains(rec.Body.String(), s) {
			f.Fatal("authentication metadata in public response")
		}
	}
	cookies := rec.Result().Cookies()
	if len(cookies) > 0 {
		return v, cookies[0]
	}
	return v, nil
}

func (f *authFixture) sessionConnection(c *http.Cookie, port string) *connection {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("GET", "http://127.0.0.1:"+port+"/api/state", nil)
	ctx.Request.AddCookie(c)
	session, err := f.service.authenticated(ctx)
	if err != nil {
		f.Fatal(err)
	}
	if session == nil {
		return nil
	}
	return session.model
}

func TestAuthNewAccountLengths(t *testing.T) {
	f := newAuthFixture(t, false)
	for _, tc := range []struct {
		username, password string
	}{
		{"ab", fixturePass},
		{strings.Repeat("a", 21), fixturePass},
		{"账户名", fixturePass},
		{"alice", strings.Repeat("📦", 7)},
		{"alice", strings.Repeat("a", 65)},
		{"alice", strings.Repeat("　", 8)},
	} {
		f.authCall(nil, "/register", accountInput{Name: "测试", Personal: true, Username: tc.username, Password: tc.password}, 400)
	}
	for _, in := range []accountInput{
		{Name: "个人", Personal: true, Username: " Ab1 ", Password: "礼品盒1234📦"},
		{Name: "团队", Username: "A._@-" + strings.Repeat("x", 15), Password: strings.Repeat("📦", 64)},
	} {
		created, _ := f.authCall(nil, "/register", in, 200)
		login, _ := f.authCall(nil, "/login", in, 200)
		if login.User == nil || login.User.Username != strings.ToLower(strings.TrimSpace(in.Username)) || created.User == nil || *login.User != *created.User {
			t.Fatal("new account could not log in with its original credentials")
		}
	}
}

func TestAuthLegacyLongCredentialsSurviveRestart(t *testing.T) {
	f := newAuthFixture(t, false)
	// Create the pre-upgrade record directly, without relaxing signup limits.
	username, password := strings.Repeat("x", 40), strings.Repeat("长", 128)
	salt := bytes.Repeat([]byte{1}, 16)
	legacy := Member{ID: id("u"), TeamID: id("team"), Role: "admin", Name: "旧账号", Username: username, Personal: true}
	book := accountBook{
		Schema:   1,
		Accounts: []storedMember{{User: legacy, Salt: salt, Hash: passwordDigest(password, salt)}},
		Invites:  map[string]invitation{},
	}
	if err := f.service.saveBook(book); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.authCall(nil, "/register", personalRegistration("new-user"), 200)
	f.start()
	f.authCall(nil, "/login", accountInput{Username: username, Password: strings.Repeat("长", 64)}, 401)
	got, cookie := f.authCall(nil, "/login", accountInput{Username: strings.ToUpper(username), Password: password}, 200)
	if cookie == nil || got.User == nil || *got.User != legacy {
		t.Fatal("legacy account lost after adding a new account")
	}
}

func TestAuthLoginSessionBoundaries(t *testing.T) {
	f := newAuthFixture(t, false)
	status, _ := f.authCall(nil, "", nil, 200)
	if status.User != nil || status.DemoAvailable || !status.First {
		t.Fatal("unknown initial identity")
	}
	f.authCall(nil, "/demo", gin.H{}, 403)
	f.authCall(nil, "/members", nil, 401)
	for _, bad := range []map[string]string{{"username": "x", "password": fixturePass, "name": "x"}, {"username": "valid", "password": "short", "name": "测试"}, {"username": "illegal username", "password": fixturePass, "name": "a"}} {
		f.authCall(nil, "/register", bad, 400)
	}
	user, one := f.authCall(nil, "/register", testRegistration("Alice"), 200)
	if user.First || user.User == nil || user.User.TeamID != "legacy" || user.User.Role != "admin" || one == nil || one.MaxAge <= 0 || !one.HttpOnly || one.SameSite != http.SameSiteStrictMode {
		t.Fatal("legacy activation or session cookie incorrect")
	}
	if f.sessionConnection(one, "8788") != nil {
		t.Fatal("session cookie accepted on another port")
	}
	f.authCall(nil, "/register", testRegistration("alice"), 409)
	f.authCall(nil, "/login", gin.H{"username": "ALICE", "password": "not-the-password"}, 401)
	signedIn, two := f.authCall(nil, "/login", testRegistration("aLICE"), 200)
	if two.Value == one.Value || signedIn.User == nil || *signedIn.User != *user.User {
		t.Fatal("session is not independent")
	}
	a, b := f.sessionConnection(one, "8787"), f.sessionConnection(two, "8787")
	if a == nil || b == nil || a == b {
		t.Fatal("per-session model settings mixed")
	}
	a.client, b.client = testModelClient(t, "first-placeholder"), testModelClient(t, "second-placeholder")
	out, cleared := f.authCall(one, "/logout", gin.H{}, 200)
	if out.User != nil || cleared == nil || cleared.MaxAge >= 0 || a.client != nil || b.client == nil || f.sessionConnection(one, "8787") != nil {
		t.Fatal("session not revoked separately")
	}
	f.time = f.time.Add(13 * time.Hour)
	expired, _ := f.authCall(two, "", nil, 200)
	if expired.User != nil || b.client != nil {
		t.Fatal("expired login retained credentials")
	}
	_, prior := f.authCall(nil, "/login", testRegistration("ALICE"), 200)
	f.start()
	f.authCall(prior, "/members", nil, 401)
	restored, _ := f.authCall(nil, "/login", testRegistration("Alice"), 200)
	if restored.User == nil || *restored.User != *user.User {
		t.Fatal("identity lost on restart")
	}
	raw, err := os.ReadFile(f.store.path + ".accounts.json")
	if err != nil || bytes.Contains(raw, []byte(fixturePass)) || bytes.Contains(raw, []byte(prior.Value)) {
		t.Fatal("credentials stored in plain text or no store")
	}
}

func TestAuthTeamAccessAndInvites(t *testing.T) {
	f := newAuthFixture(t, true)
	guest, demo := f.authCall(nil, "/demo", gin.H{}, 200)
	if !guest.DemoAvailable || guest.User == nil || guest.User.Role != "demo" || guest.User.TeamID != "demo" {
		t.Fatal("wrong demo session")
	}
	f.authCall(demo, "/invite", gin.H{"role": "sales"}, 403)
	founder, owner := f.authCall(demo, "/register", testRegistration("Creator"), 200)
	if founder.User.TeamID == "legacy" || founder.User.TeamID == "demo" || f.sessionConnection(demo, "8787") != nil {
		t.Fatal("demo must be separate")
	}
	other, _ := f.authCall(nil, "/register", testRegistration("Outside"), 200)
	if other.User.TeamID == founder.User.TeamID {
		t.Fatal("new workspace leaked")
	}
	f.authCall(owner, "/invite", gin.H{"role": "admin"}, 400)
	token, _ := f.authCall(owner, "/invite", gin.H{"role": "reviewer"}, 200)
	if _, err := time.Parse(time.RFC3339, token.ExpiresAt); err != nil || len(token.Invite) < 20 {
		t.Fatal("unusable invitation")
	}
	raw, err := os.ReadFile(f.store.path + ".accounts.json")
	if err != nil || bytes.Contains(raw, []byte(token.Invite)) {
		t.Fatal("invitation stored as a usable credential")
	}
	f.start()
	join := testRegistration("Reviewer")
	join["role"], join["teamId"], join["invite"] = "admin", other.User.TeamID, token.Invite
	entrant, reviewer := f.authCall(nil, "/register", join, 200)
	if entrant.User.Role != "reviewer" || entrant.User.TeamID != founder.User.TeamID || entrant.User.TeamName != founder.User.TeamName {
		t.Fatal("spoofed identity")
	}
	join["username"] = "Reuse"
	f.authCall(nil, "/register", join, 400)
	f.authCall(reviewer, "/invite", gin.H{"role": "sales"}, 403)
	_, outsider := f.authCall(nil, "/login", testRegistration("Outside"), 200)
	peers, _ := f.authCall(outsider, "/members", nil, 200)
	if len(peers.Members) != 1 || peers.Members[0].ID != other.User.ID {
		t.Fatal("member list crossed workspace boundary")
	}
	listed, _ := f.authCall(reviewer, "/members", nil, 200)
	if len(listed.Members) != 2 {
		t.Fatal("missing team members")
	}
	another, _ := f.authCall(outsider, "/invite", gin.H{"role": "sales"}, 200)
	f.time = f.time.Add(25 * time.Hour)
	join["invite"] = another.Invite
	f.authCall(nil, "/register", join, 400)
}

func TestAuthFailClosedAndRateLimit(t *testing.T) {
	f := newAuthFixture(t, false)
	f.authCall(nil, "/register", testRegistration("Alice"), 200)
	for range 6 {
		f.authCall(nil, "/login", gin.H{"username": "Alice", "password": "invalid-test-password"}, 401)
	}
	f.authCall(nil, "/login", testRegistration("alice"), 429)
	f.time = f.time.Add(16 * time.Minute)
	f.authCall(nil, "/login", testRegistration("alice"), 200)
	path := f.store.path + ".accounts.json"
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.authCall(nil, "/register", testRegistration("Other"), 503)
	if b, err := os.ReadFile(path); err != nil || string(b) != "{}" {
		t.Fatal("unreadable account store overwritten")
	}
}

func TestAuthInvitationClaimSerialized(t *testing.T) {
	f := newAuthFixture(t, false)
	admin, owner := f.authCall(nil, "/register", testRegistration("owner"), 200)
	invite, _ := f.authCall(owner, "/invite", gin.H{"role": "sales"}, 200)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for _, name := range []string{"memberOne", "memberTwo"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data := testRegistration(name)
			data["invite"] = invite.Invite
			body, _ := json.Marshal(data)
			req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/auth/register", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			results <- rec.Code
		}()
	}
	wg.Wait()
	x, y := <-results, <-results
	if !(x == 200 && y == 400 || x == 400 && y == 200) {
		t.Fatal("must accept one claim, reject the other")
	}
	members, _ := f.authCall(owner, "/members", nil, 200)
	if len(members.Members) != 2 {
		t.Fatal("invitation reused")
	}
	for _, user := range members.Members {
		if user.ID != admin.User.ID && (user.TeamID != admin.User.TeamID || user.Role != "sales") {
			t.Fatal("wrong member role")
		}
	}
}

func TestAuthStaleTabIsRejected(t *testing.T) {
	f := newAuthFixture(t, true)
	prior, first := f.authCall(nil, "/register", testRegistration("first-user"), 200)
	active, second := f.authCall(first, "/register", testRegistration("other-user"), 200)
	if f.sessionConnection(first, "8787") != nil {
		t.Fatal("registering another account left the first session active")
	}
	for _, route := range []string{"/invite", "/members", "/logout"} {
		method := "POST"
		if route == "/members" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:8787/api/auth"+route, strings.NewReader(`{"role":"reviewer"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-QuoteFlow-User", prior.User.ID)
		req.AddCookie(second)
		res := httptest.NewRecorder()
		f.handler.ServeHTTP(res, req)
		if res.Code != 401 || len(res.Result().Cookies()) != 0 || strings.Contains(res.Body.String(), active.User.ID) {
			t.Fatalf("stale account tab reached %s", route)
		}
	}
	stillActive, _ := f.authCall(second, "", nil, 200)
	if stillActive.User == nil || *stillActive.User != *active.User {
		t.Fatal("stale tab logged out the active user")
	}
	book, err := f.service.loadBook()
	if err != nil || len(book.Invites) != 0 || len(book.Accounts) != 2 {
		t.Fatal("unsafe stale write")
	}
	if bytes.Equal(book.Accounts[0].Salt, book.Accounts[1].Salt) || bytes.Equal(book.Accounts[0].Hash, book.Accounts[1].Hash) {
		t.Fatal("identical passwords should have independent salts")
	}
}

func TestAuthMissingRegistryAfterActivation(t *testing.T) {
	f := newAuthFixture(t, false)
	f.authCall(nil, "/register", testRegistration("original"), 200)
	path := f.store.path + ".accounts.json"
	if err := os.Rename(path, path+".side"); err != nil {
		t.Fatal(err)
	}
	f.authCall(nil, "/register", testRegistration("replacement"), 503)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing live registry must not be recreated")
	}
	if err := os.Rename(path+".side", path); err != nil {
		t.Fatal(err)
	}
	f.authCall(nil, "/login", testRegistration("original"), 200)
}

// There is no membership administration endpoint. Simulate a registry
// update in an isolated workspace while several login sessions remain open.
func TestAuthMembershipChangesInvalidateSessions(t *testing.T) {
	f := teamTestServer(t)
	owner := f.createTeamUser("owner", nil, "")
	checker := f.createTeamUser("checker", &owner, "reviewer")
	departing := f.createTeamUser("leaver", &owner, "sales")
	q := owner.teamQuote("测试客户")
	before := owner.call("state", nil, 200)
	updated := newAuth(f.store)
	book, err := updated.loadBook()
	if err != nil || len(book.Accounts) != 3 {
		t.Fatal("missing team fixture", err)
	}
	book.Accounts[1].User.Role = "sales"
	book.Accounts = book.Accounts[:2]
	if err = updated.saveBook(book); err != nil {
		t.Fatal(err)
	}
	t.Run("demotion blocks approval", func(t *testing.T) {
		checker.t = t
		checker.call("quotes", Change{Action: "approve", Quote: q, Acknowledge: true}, 401)
		checker.call("auth/members", nil, 401)
		view, fresh := f.authCall(nil, "/login", testRegistration("checker"), 200)
		if view.User.Role != "sales" {
			t.Fatal("login reused old role")
		}
		testAPI{t, f.handler, fresh, view.User.ID}.call("quotes", Change{Action: "approve", Quote: q, Acknowledge: true}, 403)
	})
	t.Run("removed member loses read access", func(t *testing.T) {
		departing.t = t
		departing.call("state", nil, 401)
		departing.call("traces", nil, 401)
	})
	if !bytes.Equal(before, owner.call("state", nil, 200)) {
		t.Fatal("revoked approval changed quote")
	}
	book, err = updated.loadBook()
	if err != nil {
		t.Fatal(err)
	}
	book.Accounts[0].User.Role = "sales"
	if err = updated.saveBook(book); err != nil {
		t.Fatal(err)
	}
	owner.call("auth/invite", map[string]string{"role": "reviewer"}, 401)
}

func TestAuthMembershipChangeClearsAllStaleConnections(t *testing.T) {
	f := newAuthFixture(t, false)
	_, first := f.authCall(nil, "/register", testRegistration("owner"), 200)
	_, second := f.authCall(nil, "/login", testRegistration("owner"), 200)
	one, two := f.sessionConnection(first, "8787"), f.sessionConnection(second, "8787")
	one.client, two.client = testModelClient(t, "key-one-placeholder"), testModelClient(t, "key-two-placeholder")
	book, err := f.service.loadBook()
	if err != nil {
		t.Fatal(err)
	}
	book.Accounts[0].User.Role = "sales"
	if err = f.service.saveBook(book); err != nil {
		t.Fatal(err)
	}
	f.authCall(first, "/members", nil, 401)
	if one.client != nil || two.client != nil || !one.closed || !two.closed {
		t.Fatal("login sessions retained credentials after membership change")
	}
}
