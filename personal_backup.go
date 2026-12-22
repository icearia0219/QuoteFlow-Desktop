package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	personalBackupPrefix = "QF1."
	personalArchiveLimit = 45 << 20
)

var invalidArchive = errors.New("无法验证备份。请使用导出时的本机原账号，并检查文件是否完整。")

type personalBackupInput struct {
	Action   string `json:"action"`
	Archive  string `json:"archive"`
	Check    string `json:"check"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type personalSnapshot struct {
	At   string
	Data storedWorkspace
}

type personalBackupResult struct {
	At        string `json:"at"`
	Customers int    `json:"customers"`
	Products  int    `json:"products"`
	Quotes    int    `json:"quotes"`
	Orders    int    `json:"orders"`
	Messages  int    `json:"messages"`
	TraceID   string `json:"traceId"`
	Check     string `json:"check"`
	Archive   string `json:"archive,omitempty"`
	Username  string `json:"username,omitempty"`
}

// Snapshot an independent store read. Only durable business records are
// portable. Session material, background work, visitor secrets and technical
// traces must not be exported, even inside the encrypted file.
func personalData(w Workspace, owner string) storedWorkspace {
	d := storedWorkspace{Workspace: w, AssistEnabled: w.assistEnabled, AssistDisabled: w.assistDisabled,
		Preferences: w.preferences, Stock: w.stock, Chats: w.chats, Conversations: w.conversations}
	d.Channels.Mail = w.archivedMail()
	d.Chats.Secrets = nil
	for i := range d.Chats.Rooms {
		room := &d.Chats.Rooms[i]
		room.Owner, room.Name, room.Trace = "", "", ""
		room.Lease, room.Expires, room.Closed = 0, 0, true
		for n := range room.Lines {
			room.Lines[n].Nonce = ""
		}
	}
	for key, c := range d.Conversations {
		if c == nil {
			delete(d.Conversations, key)
			continue
		}
		archived := &conversation{CustomerID: c.CustomerID, Latest: c.Latest, Status: "closed", Epoch: c.Epoch + 1, NoContact: c.NoContact, Pause: c.Pause, Sources: c.Sources}
		if draft, ok := c.Drafts[owner]; ok {
			archived.Drafts = map[string]personalDraft{owner: draft}
		}
		d.Conversations[key] = archived
	}
	for i := range d.Messages {
		m := &d.Messages[i]
		m.Connected = false
		m.Delivery, m.SendID, m.TraceID, m.AnalysisID = "", "", "", ""
	}
	for i := range d.Logs {
		row := &d.Logs[i]
		row.TraceID, row.SourceTraceID, row.Trace = "", "", nil
	}
	for i := range d.Orders {
		o := &d.Orders[i]
		o.TraceID, o.CreateTraceID, o.ShipTraceID, o.CancelTraceID = "", "", "", ""
		for j := range o.Receipts {
			o.Receipts[j].TraceID = ""
		}
	}
	for id, p := range d.CollectionPlans {
		p.TraceID = ""
		d.CollectionPlans[id] = p
	}
	for _, moves := range d.Stock {
		for i := range moves {
			moves[i].TraceID = ""
		}
	}
	return d
}

// Preserve historical attribution. Only the outstanding work belongs to
// the new personal account after the copy is opened.
func (s *personalSnapshot) transfer(from, to string) {
	d := &s.Data
	d.Revision = 1
	for i := range d.Quotes {
		q := &d.Quotes[i]
		if q.Status != "draft" && q.Status != "pending" {
			continue
		}
		if q.AuthorID == from {
			q.AuthorID = to
		}
		if q.SubmittedBy == from {
			q.SubmittedBy = to
		}
	}
	for _, c := range d.Conversations {
		if draft, ok := c.Drafts[from]; ok {
			c.Drafts = map[string]personalDraft{to: draft}
		}
	}
	for id, p := range d.CollectionPlans {
		if p.OwnerID == from {
			p.OwnerID = to
			d.CollectionPlans[id] = p
		}
	}
}

func archiveCipher(owner storedMember) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, owner.Hash, owner.Salt, "QuoteFlow/personal-backup/v1/"+owner.User.ID+"/"+owner.User.TeamID, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *personalSnapshot) seal(aead cipher.AEAD) (string, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return "", invalidArchive
	}
	defer clear(data)
	if len(personalBackupPrefix)+base64.RawStdEncoding.EncodedLen(len(data)+aead.Overhead()) > personalArchiveLimit {
		return "", errors.New("工作区超过 45 MB 加密备份上限，未生成不完整的文件。")
	}
	ciphertext := aead.Seal(nil, nil, data, []byte(personalBackupPrefix))
	return personalBackupPrefix + base64.RawStdEncoding.EncodeToString(ciphertext), nil
}

func (s *personalSnapshot) open(aead cipher.AEAD, archive string) error {
	raw, ok := strings.CutPrefix(archive, personalBackupPrefix)
	if !ok || len(archive) > personalArchiveLimit || strings.ContainsAny(raw, "\r\n") {
		return invalidArchive
	}
	enc, err := base64.RawStdEncoding.Strict().DecodeString(raw)
	if err != nil || len(enc) < aead.Overhead() {
		return invalidArchive
	}
	data, err := aead.Open(nil, nil, enc, []byte(personalBackupPrefix))
	if err != nil {
		return invalidArchive
	}
	defer clear(data)
	if json.Unmarshal(data, s) != nil || s.Data.Demo || s.Data.Revision < 1 {
		return invalidArchive
	}
	if _, err = time.Parse(time.RFC3339, s.At); err != nil {
		return invalidArchive
	}
	return nil
}

// A preview grants confirmation only to this session and this exact file.
func previewCheck(token, archive string) string {
	h := hmac.New(sha256.New, []byte(token))
	io.WriteString(h, "QuoteFlow/personal-backup/preview/v1/")
	io.WriteString(h, archive)
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// Caller holds auth.mu. Check both the session and the current account
// record again before publishing any new identity.
func (a *authService) backupMember(c *gin.Context) (accountBook, storedMember, error) {
	book, err := a.loadBook()
	if err != nil {
		return book, storedMember{}, errors.New("暂时无法读取本机账号。")
	}
	s := a.checkMembership(a.session(c), book)
	if s != nil && s.user == scope(c).actor && s.user.Personal && s.user.Role == "admin" {
		for _, m := range book.Accounts {
			if m.User == s.user {
				return book, m, nil
			}
		}
	}
	return book, storedMember{}, errors.New("登录状态已变化，请重新登录原账号。")
}

func (a *authService) restorePersonal(c *gin.Context, owner storedMember, in personalBackupInput, s *personalSnapshot) (string, error) {
	username := strings.TrimSpace(in.Username)
	if err := validateNewCredentials(username, in.Password); err != nil {
		return "", err
	}
	username = strings.ToLower(username)
	a.mu.Lock()
	defer a.mu.Unlock()
	book, current, err := a.backupMember(c)
	if err != nil {
		return "", err
	}
	if !hmac.Equal(owner.Hash, current.Hash) || !hmac.Equal(owner.Salt, current.Salt) {
		return "", invalidArchive
	}
	target := owner.User
	target.ID, target.TeamID, target.Username = id("u"), id("team"), username
	for _, m := range book.Accounts {
		if m.User.Username == username {
			return "", errors.New("该账号已经存在，请更换副本账号。")
		}
		if m.User.ID == target.ID || m.User.TeamID == target.TeamID {
			return "", stale
		}
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	book.Accounts = append(book.Accounts, storedMember{User: target, Salt: salt, Hash: passwordDigest(in.Password, salt)})
	s.transfer(owner.User.ID, target.ID)
	data, err := json.Marshal(s.Data)
	if err != nil {
		return "", invalidArchive
	}
	defer clear(data)
	if c.Request.Context().Err() != nil {
		return "", c.Request.Context().Err()
	}
	if err := a.publishPersonalCopy(c.Request.Context(), target.TeamID, data, book); err != nil {
		return "", err
	}
	return username, nil
}

func (a *authService) publishPersonalCopy(ctx context.Context, team string, data []byte, book accountBook) error {
	path := filepath.Join(a.store.path+".teams", team+".json")
	// Never reuse an existing file. The copy is invisible until the account
	// registry is atomically replaced, and the original store is never written.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("无法创建副本，请检查数据目录和磁盘空间。")
	}
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = a.saveBook(book)
	}
	if err != nil {
		if os.Remove(path) != nil {
			return errors.New("副本未登记，清理失败，请检查数据目录。")
		}
		return errors.New("副本保存失败，原工作区未更改。")
	}
	return nil
}

func mountPersonalBackup(api *gin.RouterGroup, auth *authService) {
	api.POST("/personal/backup", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		sc := scope(c)
		if !sc.actor.Personal || sc.actor.Role != "admin" {
			authError(c, 403, "仅个人工作区本人可以使用备份。")
			return
		}
		if sc.store.db != nil {
			fail(c, errors.New("个人备份仅支持本机文件存储。"))
			return
		}
		var in personalBackupInput
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 46<<20))
		dec.DisallowUnknownFields()
		if c.ContentType() != "application/json" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || len(in.Archive) > personalArchiveLimit {
			fail(c, errors.New("请求格式错误或备份文件超过 45 MB。"))
			return
		}
		rec := record(c)
		switch in.Action {
		case "export", "preview", "restore":
			rec.Action = in.Action
		default:
			fail(c, errors.New("请选择备份或恢复。"))
			return
		}
		auth.mu.Lock()
		_, owner, err := auth.backupMember(c)
		auth.mu.Unlock()
		if err != nil {
			fail(c, err)
			return
		}
		aead, err := archiveCipher(owner)
		if err != nil {
			fail(c, invalidArchive)
			return
		}
		var snapshot personalSnapshot
		out := personalBackupResult{TraceID: rec.ID}
		if in.Action == "export" {
			w, err := readWorkspace(c, sc.store)
			if err != nil || w.Demo {
				fail(c, errors.New("无法读取个人工作区。"))
				return
			}
			snapshot = personalSnapshot{At: now().Format(time.RFC3339), Data: personalData(w, sc.actor.ID)}
			out.Archive, err = snapshot.seal(aead)
			if err != nil {
				fail(c, err)
				return
			}
		} else {
			if err = snapshot.open(aead, in.Archive); err != nil {
				fail(c, err)
				return
			}
			out.Check = previewCheck(auth.token(c), in.Archive)
			if in.Action == "restore" {
				if !hmac.Equal([]byte(out.Check), []byte(in.Check)) {
					fail(c, errors.New("请先重新预览这份备份，再确认恢复。"))
					return
				}
				out.Username, err = auth.restorePersonal(c, owner, in, &snapshot)
				if err != nil {
					fail(c, err)
					return
				}
			}
		}
		d := snapshot.Data
		out.At = snapshot.At
		out.Customers, out.Products, out.Quotes, out.Orders, out.Messages = len(d.Customers), len(d.Products), len(d.Quotes), len(d.Orders), len(d.Messages)
		c.JSON(200, out)
	})
}
