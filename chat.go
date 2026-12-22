package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type chatBook struct {
	Rooms    []chatRoom        `json:"rooms,omitempty"`
	Secrets  map[string]string `json:"secrets,omitempty"`
	Revision int               `json:"revision"`
}
type chatRoom struct {
	ID         string     `json:"id"`
	CustomerID string     `json:"customerId"`
	Owner      string     `json:"owner,omitempty"`
	Name       string     `json:"name,omitempty"`
	Lease      int64      `json:"lease"`
	Expires    int64      `json:"expires"`
	Closed     bool       `json:"closed"`
	Lines      []chatLine `json:"lines"`
	Trace      string     `json:"trace"`
}
type visitorLine struct {
	Text  string `json:"text"`
	Reply bool   `json:"reply"`
	At    string `json:"at"`
}
type chatLine struct {
	visitorLine
	Nonce     string `json:"nonce"`
	MessageID string `json:"messageId"`
}
type chatCommand struct {
	Check      string `json:"check"`
	Action     string `json:"action"`
	ID         string `json:"id"`
	CustomerID string `json:"customerId"`
	Nonce      string `json:"nonce"`
	Text       string `json:"text"`
	MessageID  string `json:"messageId"`
	Revision   int    `json:"revision"`
	Confirm    bool   `json:"confirm"`
}

var chatNonce = regexp.MustCompile("^[a-zA-Z0-9_-]{12,70}$")
var chatTeam = regexp.MustCompile("^team[a-f0-9]{16}$")
var chatForbidden = errors.New("会话链接已失效，请联系销售重新邀请")
var chatDuplicate = errors.New("duplicate")

func commandJSON(c *gin.Context, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10))
	dec.DisallowUnknownFields()
	if c.ContentType() != "application/json" || dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		fail(c, errors.New("请求格式或大小不正确"))
		return false
	}
	return true
}
func (b *chatBook) find(key string) *chatRoom {
	for i := range b.Rooms {
		if b.Rooms[i].ID == key {
			return &b.Rooms[i]
		}
	}
	return nil
}
func (r *chatRoom) valid(b *chatBook, secret string) bool {
	return r != nil && !r.Closed && r.Expires > now().Unix() && subtle.ConstantTimeCompare([]byte(b.Secrets[r.ID]), []byte(tokenHash(secret))) == 1
}
func (r *chatRoom) appendLine(w *Workspace, who Member, in chatCommand, trace *RunRecord, reply bool) error {
	text := strings.TrimSpace(strings.ReplaceAll(in.Text, "\r\n", "\n"))
	if text == "" || !validMailString(text, 3000, true) || !chatNonce.MatchString(in.Nonce) {
		return errors.New("消息需为 1 至 3000 字的纯文本")
	}
	for _, l := range r.Lines {
		if l.Reply == reply && l.Nonce == in.Nonce {
			if l.Text != text || reply && l.MessageID != in.MessageID {
				return stale
			}
			trace.MessageID = l.MessageID
			return chatDuplicate
		}
	}
	if len(r.Lines) >= 200 {
		return errors.New("本次会话已满，请联系销售重新创建会话")
	}
	if !reply && len(r.Lines) >= 199 {
		return errors.New("请等待销售回复并另开会话")
	}
	t := now().Format(time.RFC3339)
	var m *inboxMessage
	if reply {
		if !in.Confirm || r.Owner != who.ID || r.Lease <= now().Unix() {
			return errors.New("请先接管会话并确认发送")
		}
		m = w.inboxByID(in.MessageID)
		if m == nil || m.RoomID != r.ID || m.Status != "open" || m.Revision != in.Revision {
			return stale
		}
		if err := w.finishConversation(m, in.Check, who, text, trace); err != nil {
			return err
		}
		m.Reply, m.RepliedAt, m.RepliedBy, m.Status = text, t, who.Name, "replied"
		trace.QuoteID, trace.Version = m.QuoteID, m.Version
		r.Lease = now().Add(15 * time.Minute).Unix()
	} else {
		w.Messages = append([]inboxMessage{{RoomID: r.ID, ID: id("MSG-"), CustomerID: r.CustomerID, Channel: "web", Text: text, Status: "open", CreatedAt: t, CreatedBy: "网页客户"}}, w.Messages...)
		m = &w.Messages[0]
	}
	m.touch(trace, who)
	if !reply {
		w.enqueue(m, now())
	}
	trace.MessageID = m.ID
	r.Lines = append(r.Lines, chatLine{visitorLine{text, reply, t}, in.Nonce, m.ID})
	return nil
}
func (s *Store) wakeChat() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chatUpdates != nil {
		close(s.chatUpdates)
		s.chatUpdates = nil
	}
}

// Subscribe before reading to avoid losing a write between the read and wait.
func (s *Store) chatRead(c *gin.Context, key, secret string) (chatBook, error) {
	for attempt := 0; attempt < 2; attempt++ {
		s.mu.Lock()
		if s.chatUpdates == nil {
			s.chatUpdates = make(chan struct{})
		}
		updates := s.chatUpdates
		s.mu.Unlock()
		w, err := s.read()
		if err != nil {
			return chatBook{}, errors.New("暂时无法读取会话")
		}
		version := w.chats.Revision
		if key != "" {
			r := w.chats.find(key)
			if !r.valid(&w.chats, secret) {
				return chatBook{}, chatForbidden
			}
			version = len(r.Lines)
		}
		var since int
		if attempt > 0 || json.Unmarshal([]byte(c.Query("since")), &since) != nil || since != version {
			return w.chats, nil
		}
		select {
		case <-c.Request.Context().Done():
			return chatBook{}, c.Request.Context().Err()
		case <-updates:
		case <-time.After(15 * time.Second):
		}
	}
	return chatBook{}, stale
}
func mountChats(api *gin.RouterGroup) {
	api.GET("/chats", func(c *gin.Context) {
		sc := scope(c)
		book, err := sc.store.chatRead(c, "", "")
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, gin.H{"rooms": book.Rooms, "revision": book.Revision, "now": now().Unix()})
	})
	api.POST("/chats", func(c *gin.Context) {
		var in chatCommand
		if !commandJSON(c, &in) {
			return
		}
		sc := scope(c)
		who := sc.actor
		trace := record(c)
		var token string
		err := writeWorkspace(c, sc.store, func(w *Workspace) error {
			b := &w.chats
			if in.Action == "chat_new" {
				if _, ok := w.customer(in.CustomerID); !ok {
					return errors.New("请选择已有客户")
				}
				for _, d := range b.Rooms {
					if d.CustomerID == in.CustomerID && !d.Closed {
						return errors.New("该客户已有会话，可在原会话中重新邀请")
					}
				}
				in.ID = id("chat")
				b.Rooms = append([]chatRoom{{ID: in.ID, CustomerID: in.CustomerID, Lines: []chatLine{}}}, b.Rooms...)
			}
			r := b.find(in.ID)
			if r == nil || r.Closed {
				return stale
			}
			trace.CustomerID, trace.ParentTraceID = r.CustomerID, r.Trace
			other := r.Owner != "" && r.Owner != who.ID && r.Lease > now().Unix()
			if other && who.Role != "admin" && !(who.Role == "demo" && in.Action == "chat_take") {
				return errors.New("已有同事接管，请等待释放")
			}
			switch in.Action {
			case "chat_new", "chat_renew":
				if b.Secrets == nil {
					b.Secrets = map[string]string{}
				}
				secret := authToken(32)
				b.Secrets[r.ID] = tokenHash(secret)
				r.Expires = now().Add(24 * time.Hour).Unix()
				token = who.TeamID + "." + r.ID + "." + secret
			case "chat_take":
				if conv := w.conversations[in.ID]; conv != nil {
					conv.Epoch++
				}
				r.Owner, r.Name, r.Lease = who.ID, who.Name, now().Add(15*time.Minute).Unix()
			case "chat_release":
				r.Owner, r.Name, r.Lease = "", "", 0
			case "chat_close":
				if !in.Confirm {
					return errors.New("请确认结束会话")
				}
				r.Closed = true
				if conv := w.conversations[in.ID]; conv != nil {
					conv.Status = "closed"
					conv.Result = nil
					conv.Epoch++
				}
				delete(b.Secrets, r.ID)
			case "chat_reply":
				if r.Expires <= now().Unix() {
					return chatForbidden
				}
				if err := r.appendLine(w, who, in, trace, true); err != nil {
					return err
				}
			default:
				return errors.New("无效的会话操作")
			}
			trace.Action = in.Action
			r.Trace = trace.ID
			b.Revision++
			return nil
		})
		if err != nil && !errors.Is(err, chatDuplicate) {
			fail(c, err)
			return
		}
		sc.store.wakeChat()
		c.JSON(200, gin.H{"id": in.ID, "token": token})
	})
}

// Resolve only existing accounts. A visitor cannot create a tenant by choosing a team ID.
func (a *authService) guestStore(registry *workspaces, team string) *Store {
	if team == "demo" && a.demo {
		return registry.base
	}
	if team != "legacy" && !chatTeam.MatchString(team) {
		return nil
	}
	a.mu.Lock()
	book, e := a.loadBook()
	a.mu.Unlock()
	if e != nil {
		return nil
	}
	for _, m := range book.Accounts {
		if m.User.TeamID == team {
			s, _ := registry.forMember(m.User)
			return s
		}
	}
	return nil
}
func mountVisitor(api *gin.RouterGroup, registry *workspaces, auth *authService) {
	serve := func(c *gin.Context) {
		parts := strings.Split(c.GetHeader("X-Chat-Invite"), ".")
		reject := func() { c.AbortWithStatusJSON(403, gin.H{"error": chatForbidden.Error()}) }
		if len(parts) != 3 || len(parts[1]) != 20 || len(parts[2]) != 43 {
			reject()
			return
		}
		team, key, secret := parts[0], parts[1], parts[2]
		s := auth.guestStore(registry, team)
		if s == nil {
			reject()
			return
		}
		if c.Request.Method == http.MethodGet {
			b, err := s.chatRead(c, key, secret)
			if err != nil {
				reject()
				return
			}
			r := b.find(key)
			lines := make([]visitorLine, len(r.Lines))
			for i, l := range r.Lines {
				lines[i] = l.visitorLine
			}
			c.JSON(200, gin.H{"lines": lines, "staff": r.Lease > now().Unix()})
			return
		}
		var in struct {
			Text  string `json:"text"`
			Nonce string `json:"nonce"`
		}
		if !commandJSON(c, &in) {
			return
		}
		trace := record(c)
		who := Member{ID: "visitor", Role: "visitor", Name: "网页客户", TeamID: team}
		err := writeWorkspace(c, s, func(w *Workspace) error {
			b := &w.chats
			r := b.find(key)
			if !r.valid(b, secret) {
				return chatForbidden
			}
			c.Set("requestScope", requestScope{actor: who, store: s})
			trace.Action, trace.CustomerID, trace.ParentTraceID = "chat_message", r.CustomerID, r.Trace
			if err := r.appendLine(w, who, chatCommand{Text: in.Text, Nonce: in.Nonce}, trace, false); err != nil {
				return err
			}
			r.Trace = trace.ID
			b.Revision++
			return nil
		})
		if errors.Is(err, chatForbidden) {
			reject()
			return
		}
		if err != nil && !errors.Is(err, chatDuplicate) {
			fail(c, err)
			return
		}
		s.wakeChat()
		registry.wakeAssist(s, team)
		c.JSON(200, gin.H{"ok": true})
	}
	api.GET("/visitor", serve)
	api.POST("/visitor", serve)
}
