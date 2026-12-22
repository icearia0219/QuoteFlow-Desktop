package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/argon2"
)

// Member is the only user representation that may be returned by an API.
type Member struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Role     string `json:"role"`
	TeamID   string `json:"teamId"`
	TeamName string `json:"teamName"`
	Personal bool   `json:"personal,omitempty"`
}

type storedMember struct {
	User       Member
	Salt, Hash []byte
}
type invitation struct {
	TeamID, TeamName, Role string
	ExpiresAt              time.Time
}
type accountBook struct {
	Schema, Revision int
	Accounts         []storedMember
	Invites          map[string]invitation // key is the digest, never the join code
}

const sessionLifetime = 12 * time.Hour
const inviteLifetime = 24 * time.Hour

// Existing accounts may have longer names. Keep this pattern for both
// loading the account book and login, even after tightening registration.
var loginPattern = regexp.MustCompile(`^[A-Za-z0-9._@-]{3,40}$`)

func validateNewCredentials(username, password string) error {
	if len(username) > 20 || !loginPattern.MatchString(username) {
		return errors.New("用户名需为 3–20 位，仅支持英文字母、数字和 . _ @ -")
	}
	if n := utf8.RuneCountInString(password); n < 8 || n > 64 {
		return errors.New("密码需为 8–64 个字符。")
	}
	if strings.TrimSpace(password) == "" {
		return errors.New("密码不能全是空格。")
	}
	return nil
}

type loginSession struct {
	user  Member
	model *connection
	until time.Time
	timer *time.Timer
}
type attemptWindow struct {
	count int
	until time.Time
}
type authService struct {
	// Serialize claims and password work in this single-process local server.
	mu          sync.Mutex
	store       *Store
	demo        bool
	clock       func() time.Time
	sessions    map[string]*loginSession
	failures    map[string]attemptWindow
	dbReady     bool
	initialized bool
}

func newAuth(s *Store) *authService {
	a := &authService{store: s, clock: time.Now, sessions: make(map[string]*loginSession), failures: make(map[string]attemptWindow)}
	w, err := s.read()
	if err != nil {
		return a
	}
	a.demo = w.Demo
	if s.db != nil {
		_, err = s.db.Exec("CREATE TABLE IF NOT EXISTS quoteflow_accounts (id INTEGER PRIMARY KEY, revision INTEGER NOT NULL, payload JSONB NOT NULL)")
		if err != nil {
			return a
		}
	}
	a.dbReady = true
	return a
}

func (a *authService) loadBook() (accountBook, error) {
	var book accountBook
	if !a.dbReady {
		return book, errors.New("account store unavailable")
	}
	var data []byte
	var err error
	if a.store.db == nil {
		data, err = os.ReadFile(a.store.path + ".accounts.json")
	} else {
		err = a.store.db.QueryRow("SELECT payload FROM quoteflow_accounts WHERE id=1").Scan(&data)
	}
	if !a.initialized && (errors.Is(err, os.ErrNotExist) || errors.Is(err, sql.ErrNoRows)) {
		return accountBook{Schema: 1, Invites: map[string]invitation{}}, nil
	}
	if err != nil {
		return book, err
	}
	a.initialized = true
	if err = json.Unmarshal(data, &book); err != nil || book.Schema != 1 || book.Revision < 1 || book.Invites == nil || len(book.Accounts) == 0 {
		return book, errors.New("invalid account store")
	}
	// Only newly created, single-owner workspaces can use personal review.
	// Missing flags in existing records always retain the team policy.
	modes := make(map[string]bool)
	for _, u := range book.Accounts {
		if u.User.ID == "" || u.User.TeamID == "" || !loginPattern.MatchString(u.User.Username) || len(u.Salt) != 16 || len(u.Hash) != 32 ||
			(u.User.Role != "admin" && u.User.Role != "reviewer" && u.User.Role != "sales") {
			return book, errors.New("invalid account record")
		}
		team := u.User.TeamID
		priorPersonal, exists := modes[team]
		if priorPersonal || u.User.Personal && (exists || u.User.Role != "admin" || !chatTeam.MatchString(team)) {
			return book, errors.New("invalid personal workspace")
		}
		modes[team] = u.User.Personal
	}
	return book, nil
}

func (a *authService) saveBook(book accountBook) error {
	book.Revision++
	data, err := json.Marshal(book)
	if err != nil {
		return err
	}
	if a.store.db != nil {
		result, err := a.store.db.Exec("INSERT INTO quoteflow_accounts(id,revision,payload) VALUES (1,$1,$2) ON CONFLICT(id) DO UPDATE SET revision=EXCLUDED.revision,payload=EXCLUDED.payload WHERE quoteflow_accounts.revision=$3", book.Revision, string(data), book.Revision-1)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n != 1 {
			return stale
		}
	} else {
		target := a.store.path + ".accounts.json"
		f, err := os.CreateTemp(filepath.Dir(target), ".qf-accounts-*.tmp")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if err = os.Rename(f.Name(), target); err != nil {
			return err
		}
	}
	a.initialized = true
	return nil
}

// Schema 1 fixes the KDF parameters so a future migration can identify them.
func passwordDigest(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}
func authToken(bytes int) string {
	data := make([]byte, bytes)
	rand.Read(data)
	return base64.RawURLEncoding.EncodeToString(data)
}
func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
func (a *authService) cookieName(c *gin.Context) string {
	// localhost cookies share a host across ports. The two launchers use different stores.
	return "qf_" + tokenHash(a.store.path + "|" + c.Request.Host)[:16]
}
func (a *authService) token(c *gin.Context) string {
	value, _ := c.Cookie(a.cookieName(c))
	return tokenHash(value)
}
func (a *authService) revoke(key string) {
	if session := a.sessions[key]; session != nil {
		delete(a.sessions, key)
		session.timer.Stop()
		session.model.close()
	}
}

func (a *authService) session(c *gin.Context) *loginSession {
	key := a.token(c)
	session := a.sessions[key]
	if session != nil && !a.clock().Before(session.until) {
		a.revoke(key)
		return nil
	}
	return session
}

// A login session caches an identity, not a permanent grant of membership.
// The registry may have changed since login. Revoke stale sessions together
// with their model connection and require a fresh login for a changed role.
// Caller holds a.mu.
func (a *authService) checkMembership(s *loginSession, book accountBook) *loginSession {
	if s == nil || s.user.Role == "demo" {
		return s
	}
	for _, account := range book.Accounts {
		if account.User == s.user {
			return s
		}
	}
	// Clear every old browser session for this identity, leaving any new
	// login with the updated membership untouched.
	for key, other := range a.sessions {
		if other.user == s.user {
			a.revoke(key)
		}
	}
	return nil
}

func (a *authService) authenticated(c *gin.Context) (*loginSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.session(c)
	if s == nil || s.user.Role == "demo" {
		return s, nil
	}
	book, err := a.loadBook()
	if err != nil {
		return nil, err
	}
	return a.checkMembership(s, book), nil
}

func (a *authService) setSession(c *gin.Context, user *Member) {
	a.revoke(a.token(c))
	cookie := &http.Cookie{Name: a.cookieName(c), HttpOnly: true, Secure: c.Request.TLS != nil, SameSite: http.SameSiteStrictMode, Path: "/api", MaxAge: -1}
	if user != nil {
		cookie.Value = authToken(32)
		cookie.MaxAge = int(sessionLifetime / time.Second)
		key := tokenHash(cookie.Value)
		session := &loginSession{user: *user, model: &connection{}, until: a.clock().Add(sessionLifetime)}
		session.timer = time.AfterFunc(sessionLifetime, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.revoke(key)
		})
		a.sessions[key] = session
	}
	http.SetCookie(c.Writer, cookie)
}

func authError(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": msg})
}

type accountInput struct {
	Personal bool   `json:"personal"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Password string `json:"password"`
	TeamName string `json:"teamName"`
	Invite   string `json:"invite"`
	Role     string `json:"role"`
}

func (a *authService) mount(api *gin.RouterGroup) {
	auth := api.Group("/auth")
	auth.GET("", a.handleAuth)
	auth.GET("/members", a.handleAuth)
	for _, path := range []string{"/login", "/register", "/invite", "/demo", "/logout"} {
		auth.POST(path, a.handleAuth)
	}
}

func (a *authService) handleAuth(c *gin.Context) {
	op := strings.TrimPrefix(c.FullPath(), "/api/auth")
	var in accountInput
	if c.Request.Method == http.MethodPost {
		if c.ContentType() != "application/json" {
			authError(c, 400, "请使用本地登录页面。")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if !bind(c, &in) {
			return
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.session(c)
	book, err := a.loadBook()
	if err == nil {
		current = a.checkMembership(current, book)
	}
	var user *Member
	if current != nil {
		user = &current.user
		if op == "/invite" || op == "/logout" {
			c.Set("auditMember", *user)
		}
	}
	if op == "/members" || op == "/invite" || op == "/logout" {
		expected := c.GetHeader("X-QuoteFlow-User")
		if (user == nil && op != "/logout") || (expected != "" && (user == nil || user.ID != expected)) {
			authError(c, 401, "登录状态已变化，请刷新后重新登录。")
			return
		}
	}
	if op == "/logout" {
		a.setSession(c, nil)
		user = nil
	}
	if err != nil {
		authError(c, 503, "账户存储无法读取，请检查本机数据。")
		return
	}
	t := a.clock()
	switch op {
	case "/demo":
		if !a.demo {
			authError(c, 403, "当前工作区未启用演示。")
			return
		}
		user = &Member{ID: id("demo"), Name: "演示用户", Role: "demo", TeamID: "demo", TeamName: "青禾包装"}
		a.setSession(c, user)
	case "/members":
		members := []Member{}
		if user.Role == "demo" {
			members = append(members, *user)
		}
		for _, record := range book.Accounts {
			if record.User.TeamID == user.TeamID {
				members = append(members, record.User)
			}
		}
		c.JSON(200, gin.H{"members": members})
		return
	case "/invite":
		if user.Personal {
			authError(c, 403, "个人工作区仅供本人使用，不能邀请成员。")
			return
		}
		if user.Role != "admin" {
			authError(c, 403, "只有工作区管理员可以邀请成员。")
			return
		}
		if in.Role != "sales" && in.Role != "reviewer" {
			authError(c, 400, "请指定销售或审核员。")
			return
		}
		for hash, v := range book.Invites {
			if !t.Before(v.ExpiresAt) {
				delete(book.Invites, hash)
			}
		}
		code := authToken(18)
		expires := t.Add(inviteLifetime)
		book.Invites[tokenHash(code)] = invitation{TeamID: user.TeamID, TeamName: user.TeamName, Role: in.Role, ExpiresAt: expires}
		if a.saveBook(book) != nil {
			authError(c, 503, "邀请码未保存，请稍后重试。")
			return
		}
		c.JSON(200, gin.H{"invite": code, "expiresAt": expires.Format(time.RFC3339)})
		return
	case "/register", "/login":
		in.Username = strings.TrimSpace(in.Username)
		if op == "/register" {
			if err := validateNewCredentials(in.Username, in.Password); err != nil {
				authError(c, 400, err.Error())
				return
			}
		} else if !loginPattern.MatchString(in.Username) {
			authError(c, 400, "请检查用户名，输入注册时使用的账号。")
			return
		}
		in.Username = strings.ToLower(in.Username)
		var record storedMember
		for _, candidate := range book.Accounts {
			if candidate.User.Username == in.Username {
				record = candidate
				break
			}
		}
		if op == "/login" {
			if !a.login(c, in, record, t) {
				return
			}
			user = &record.User
		} else {
			if record.User.ID != "" {
				authError(c, 409, "该账号已注册，请登录或换一个账号。")
				return
			}
			user = a.register(c, in, &book, t)
			if user == nil {
				return
			}
		}
		a.setSession(c, user)
	}
	if user != nil {
		c.Set("auditMember", *user)
	}
	c.JSON(200, gin.H{"user": user, "demoAvailable": a.demo, "first": len(book.Accounts) == 0})
}

func (a *authService) login(c *gin.Context, in accountInput, record storedMember, t time.Time) bool {
	for name, v := range a.failures {
		if !t.Before(v.until) {
			delete(a.failures, name)
		}
	}
	window := a.failures[in.Username]
	if window.count >= 6 || len(a.failures) >= 256 {
		authError(c, 429, "登录尝试过多，请在 15 分钟后重试。")
		return false
	}
	// Use the same digest work for an unknown account as for a wrong password.
	if record.User.ID == "" {
		record.Salt = make([]byte, 16)
		record.Hash = make([]byte, 32)
	}
	if subtle.ConstantTimeCompare(passwordDigest(in.Password, record.Salt), record.Hash) != 1 || record.User.ID == "" {
		if window.count == 0 {
			window.until = t.Add(15 * time.Minute)
		}
		window.count++
		a.failures[in.Username] = window
		authError(c, 401, "账号或密码不正确。")
		return false
	}
	delete(a.failures, in.Username)
	return true
}

func (a *authService) register(c *gin.Context, in accountInput, book *accountBook, t time.Time) *Member {
	in.Name = strings.TrimSpace(in.Name)
	in.TeamName = strings.TrimSpace(in.TeamName)
	in.Invite = strings.TrimSpace(in.Invite)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 32 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 {
		authError(c, 400, "请填写姓名（1–32 字）。")
		return nil
	}
	if !in.Personal && (utf8.RuneCountInString(in.TeamName) > 60 || strings.IndexFunc(in.TeamName, unicode.IsControl) >= 0) {
		authError(c, 400, "工作区名不超过 60 字，请勿包含控制字符。")
		return nil
	}
	user := Member{ID: id("u"), Name: in.Name, Username: in.Username}
	if in.Invite != "" {
		if in.Personal {
			authError(c, 400, "创建个人工作区时不能使用团队邀请码。")
			return nil
		}
		hash := tokenHash(in.Invite)
		join, ok := book.Invites[hash]
		if !ok || !t.Before(join.ExpiresAt) || (join.Role != "sales" && join.Role != "reviewer") || join.TeamID == "" || join.TeamID == "demo" {
			authError(c, 400, "邀请码无效、已使用或已过期。")
			return nil
		}
		// Even a leftover invitation must still reference a team owner.
		canJoin := false
		for _, member := range book.Accounts {
			if member.User.TeamID == join.TeamID && member.User.Role == "admin" && !member.User.Personal {
				canJoin = true
				break
			}
		}
		if !canJoin {
			authError(c, 400, "邀请码无法用于该工作区。")
			return nil
		}
		delete(book.Invites, hash)
		user.TeamID, user.TeamName, user.Role = join.TeamID, join.TeamName, join.Role
	} else {
		user.TeamID, user.TeamName, user.Role = id("team"), in.TeamName, "admin"
		user.Personal = in.Personal
		if in.Personal {
			// Keep an unclaimed legacy file isolated. A later team signup must
			// not acquire it just because the first user chose personal mode.
			user.TeamName = user.Name + "的个人工作区"
		} else if !a.demo && len(book.Accounts) == 0 {
			user.TeamID = "legacy"
		}
		if user.TeamName == "" {
			user.TeamName = user.Name + "的工作区"
		}
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	book.Accounts = append(book.Accounts, storedMember{User: user, Salt: salt, Hash: passwordDigest(in.Password, salt)})
	if a.saveBook(*book) != nil {
		authError(c, 503, "账户未保存，请检查本机数据。")
		return nil
	}
	return &user
}
