package main

import (
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"net/http"
	"os"
	"quoteflow/internal/mailbox"
	"quoteflow/internal/observe"
	"strings"
	"time"
)

// Only the trusted server constructs endpoints. No credentials or cursor in /state.
type channelSet struct {
	Team    string
	Sources []channelSource
}
type channelSource struct {
	Kind, Name, Account, Key, Reason string
	Fetch                            func(context.Context, string) ([]channelItem, string, int, error)
	Send                             func(context.Context, string, string, string, string) error
	Reply                            func(context.Context, string, string, string, string, string) error
	Unknown                          error
}
type channelItem struct {
	ID                      string `json:"id"`
	Kind                    string `json:"kind"`
	Sender                  string `json:"sender"`
	Text                    string `json:"text"`
	Subject                 string `json:"subject"`
	SentAt                  string `json:"sentAt"`
	Source, External, Trace string
	MessageID               string
	References              []string
}
type channelCursor struct {
	Cursor, LastSync string
	Skipped          int
}
type channelBook struct {
	Cursors  map[string]channelCursor
	Seen     map[string]bool
	Pending  []channelItem
	Bindings map[string]string
	Mail     map[string]mailEvidence `json:",omitempty"`
}
type channelCommand struct {
	Action       string `json:"action"`
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	CustomerID   string `json:"customerId"`
	Text         string `json:"text"`
	Revision     int    `json:"revision"`
	Confirmed    bool   `json:"confirmed"`
	Received     bool   `json:"received"`
	KeepOriginal bool   `json:"keepOriginal"`
}

func channelEnv(name string) string { return os.Getenv("QUOTEFLOW_" + name) }
func configuredChannels() channelSet {
	return channelSet{Team: channelEnv("CHANNEL_TEAM"), Sources: []channelSource{mailSource(), wechatSource()}}
}
func mailSource() channelSource {
	cfg := mailbox.Config{Address: channelEnv("MAIL_ADDRESS"), Username: channelEnv("MAIL_USERNAME"), Password: channelEnv("MAIL_PASSWORD"), IMAP: channelEnv("MAIL_IMAP"), SMTP: channelEnv("MAIL_SMTP")}
	return mailDriver(cfg, cfg.Fetch)
}

// Keep MIME decoding and sender attribution identical when a test restricts
// which UIDs the adapter may read. The production source always uses Config.Fetch.
func mailDriver(cfg mailbox.Config, fetch func(context.Context, string, int) ([]mailbox.Item, string, error)) channelSource {
	driver := channelSource{Kind: "email", Name: "邮箱", Account: cfg.Address, Key: tokenHash("email|" + cfg.Address + "|" + cfg.Username + "|" + cfg.IMAP + "|" + cfg.SMTP), Send: cfg.Send, Unknown: mailbox.ErrSubmissionUnknown}
	driver.Reply = cfg.Reply
	if err := cfg.Validate(); err != nil {
		driver.Reason = err.Error()
	}
	driver.Fetch = func(ctx context.Context, cursor string) ([]channelItem, string, int, error) {
		items, next, err := fetch(ctx, cursor, 10)
		if err != nil {
			return nil, cursor, 0, err
		}
		var list []channelItem
		for _, it := range items {
			p, e := parseMail(it.Raw)
			if e != nil {
				continue
			}
			list = append(list, channelItem{Sender: p.Sender, Text: p.Text, SentAt: p.SentAt, Subject: p.Subject, External: p.ExternalID, MessageID: p.messageID, References: p.References})
		}
		return list, next, len(items) - len(list), nil
	}
	return driver
}
func (set channelSet) source(who Member, kind string) (channelSource, error) {
	if who.Role != "admin" || who.TeamID == "" || who.TeamID == "demo" || who.TeamID != set.Team {
		if who.Personal {
			return channelSource{}, errors.New("当前邮箱尚未绑定本工作区，请使用本机向导连接后重试")
		}
		return channelSource{}, errors.New("请由绑定团队的管理员操作")
	}
	for _, d := range set.Sources {
		if d.Kind == kind && d.Reason == "" {
			return d, nil
		}
	}
	return channelSource{}, errors.New("请检查当前渠道配置并重启本地服务")
}
func (set channelSet) overview(c *gin.Context) {
	sc := scope(c)
	u := sc.actor
	w, err := sc.store.read()
	if err != nil {
		fail(c, errors.New("读取渠道失败"))
		return
	}
	access := u.Role == "admin" && u.TeamID != "" && u.TeamID == set.Team
	items := []gin.H{}
	channels := []gin.H{}
	for _, d := range set.Sources {
		meta := gin.H{"kind": d.Kind, "name": d.Name, "configured": false, "waiting": 0, "skipped": 0, "reason": "尚未绑定当前团队"}
		if u.Personal {
			meta["reason"] = "尚未绑定当前工作区"
		}
		if access {
			cur := w.channels.Cursors[d.Key]
			waiting := 0
			for _, p := range w.channels.Pending {
				if p.Source == d.Key {
					items = append(items, gin.H{"id": p.ID, "sender": p.Sender, "text": p.Text, "sentAt": p.SentAt, "kind": p.Kind, "subject": p.Subject})
					waiting++
				}
			}
			meta["configured"], meta["reason"], meta["lastSync"], meta["skipped"], meta["waiting"] = d.Reason == "", d.Reason, cur.LastSync, cur.Skipped, waiting
			if d.Reason == "" {
				meta["account"] = d.Account
			}
		}
		channels = append(channels, meta)
	}
	c.JSON(200, gin.H{"admin": u.Role == "admin", "demo": u.Role == "demo", "teamId": u.TeamID, "channels": channels, "pending": items})
}
func (set channelSet) sync(c *gin.Context, kind string) (gin.H, error) {
	sc := scope(c)
	d, err := set.source(sc.actor, kind)
	if err != nil {
		return nil, err
	}
	w, err := sc.store.read()
	if err != nil {
		return nil, errors.New("无法读取收件进度")
	}
	previous := w.channels.Cursors[d.Key]
	ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
	defer cancel()
	span := observe.Begin(ctx, "channel", "pull_"+kind)
	list, next, skipped, err := d.Fetch(ctx, previous.Cursor)
	if err != nil {
		span.End("error", "provider")
		return nil, err
	}
	span.End("success", "")
	added := 0
	err = writeWorkspace(c, sc.store, func(w *Workspace) error {
		b := &w.channels
		if b.Cursors[d.Key] != previous {
			return stale
		}
		if b.Cursors == nil {
			b.Cursors = map[string]channelCursor{}
		}
		if b.Seen == nil {
			b.Seen = map[string]bool{}
		}
		for _, p := range list {
			if p.External == "" || p.Sender == "" || strings.TrimSpace(p.Text) == "" || len(p.Text) > 30000 {
				skipped++
				continue
			}
			fingerprint := tokenHash(d.Key + "|" + p.External)
			if b.Seen[fingerprint] {
				continue
			}
			b.Seen[fingerprint] = true
			duplicate := false
			for _, m := range w.Messages {
				if m.Channel == kind && m.ExternalID == p.External {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
			if len(b.Pending) >= 300 {
				return errors.New("请先处理已同步的消息再继续同步，本批未保存")
			}
			p.Source, p.Kind, p.ID, p.Trace = d.Key, kind, id("src"), record(c).ID
			b.Pending = append(b.Pending, p)
			added++
		}
		b.Cursors[d.Key] = channelCursor{next, now().Format(time.RFC3339), skipped}
		return nil
	})
	return gin.H{"added": added, "skipped": skipped}, err
}
func (set channelSet) assign(c *gin.Context, in channelCommand) (gin.H, error) {
	sc := scope(c)
	r := record(c)
	if !in.Confirmed {
		return nil, errors.New("请确认消息来源和归属")
	}
	err := writeWorkspace(c, sc.store, func(w *Workspace) error {
		b := &w.channels
		for i, p := range b.Pending {
			if p.ID != in.ID {
				continue
			}
			d, err := set.source(sc.actor, p.Kind)
			if err != nil || d.Key != p.Source {
				return stale
			}
			r.ParentTraceID = p.Trace
			if in.Action == "assign" {
				text := strings.TrimSpace(in.Text)
				if _, ok := w.customer(in.CustomerID); !ok || text == "" || len(text) > 30000 || !validMailString(text, 30000, true) {
					return errors.New("请核对客户与消息内容")
				}
				for _, other := range w.Messages {
					if other.Channel == p.Kind && other.ExternalID == p.External {
						return errors.New("消息已录入，请在消息中心核对")
					}
				}
				m := inboxMessage{ID: id("MSG-"), CustomerID: in.CustomerID, Text: text, Sender: p.Sender, SentAt: p.SentAt, Subject: p.Subject, Channel: p.Kind, ExternalID: p.External, Status: "open", Connected: true, CreatedBy: sc.actor.Name, CreatedAt: now().Format(time.RFC3339)}
				m.touch(r, sc.actor)
				if b.Bindings == nil {
					b.Bindings = map[string]string{}
				}
				b.Bindings[m.ID] = d.Key
				if p.Kind == "email" {
					w.saveMailSource(&m, p.Text, p.References, p.MessageID, in.KeepOriginal)
				}
				w.Messages = append([]inboxMessage{m}, w.Messages...)
				r.CustomerID, r.MessageID = m.CustomerID, m.ID
			}
			b.Pending = append(b.Pending[:i], b.Pending[i+1:]...)
			return nil
		}
		return stale
	})
	return gin.H{"messageId": r.MessageID}, err
}
func bindDelivery(m *inboxMessage, r *RunRecord) {
	r.MessageID, r.CustomerID, r.QuoteID, r.ParentTraceID = m.ID, m.CustomerID, m.QuoteID, m.TraceID
}
func receipt(m *inboxMessage, state string, who Member, r *RunRecord) {
	m.Delivery = state
	if state == "accepted" || state == "verified" {
		m.Status, m.RepliedAt, m.RepliedBy = "replied", now().Format(time.RFC3339), who.Name
	}
	m.touch(r, who)
}

// Persist the intent before touching the network. A crash leaves a reviewable
// sending state. Never automatically retry an uncertain submission.
func (set channelSet) deliver(c *gin.Context, in channelCommand) (gin.H, error) {
	sc := scope(c)
	r := record(c)
	var driver channelSource
	var reserved inboxMessage
	var parent string
	if !in.Confirmed {
		return nil, errors.New("请核对并确认发送")
	}
	err := sc.store.update(func(w *Workspace) error {
		m := w.inboxByID(in.ID)
		if m == nil || !m.Connected || m.Revision != in.Revision || m.Status != "open" || m.Delivery == "sending" || m.Delivery == "unknown" {
			return stale
		}
		if m.Reply == "" || in.Text != m.Reply {
			return errors.New("请先保存并核对回复草稿")
		}
		d, e := set.source(sc.actor, m.Channel)
		if e != nil || d.Key != w.channels.Bindings[m.ID] {
			return errors.New("原渠道未配置或账号已更换")
		}
		if m.QuoteID != "" {
			_, q := w.quote(m.QuoteID)
			if q.ID == "" || q.Version != m.Version {
				return errors.New("关联报价已更新，请先核对新版本")
			}
		}
		bindDelivery(m, r)
		m.Delivery, m.SendID = "sending", id("send")
		m.Revision++
		m.UpdatedAt = now().Format(time.RFC3339)
		m.UpdatedBy = sc.actor.Name
		driver, reserved = d, *m
		if m.Channel == "email" {
			meta := w.channels.Mail[m.ID]
			parent = meta.MessageID
			if w.channels.Mail != nil && validMailbox(d.Account) {
				meta.Outgoing = mailExternalID(m.Sender, mailbox.MessageID(d.Account, m.SendID))
				w.channels.Mail[m.ID] = meta
			}
		}
		return c.Request.Context().Err()
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
	defer cancel()
	span := observe.Begin(ctx, "channel", "send_"+driver.Kind)
	var sendErr error
	if parent != "" && driver.Kind == "email" && driver.Reply != nil {
		sendErr = driver.Reply(ctx, reserved.Sender, reserved.Subject, reserved.Reply, reserved.SendID, parent)
	} else {
		sendErr = driver.Send(ctx, reserved.Sender, reserved.Subject, reserved.Reply, reserved.SendID)
	}
	outcome := "accepted"
	if sendErr != nil {
		outcome = "rejected"
		if errors.Is(sendErr, driver.Unknown) || ctx.Err() != nil {
			outcome = "unknown"
		}
		span.End("error", outcome)
	} else {
		span.End("success", "")
	}
	// A disconnected browser must not discard a provider's final receipt.
	c.Request = c.Request.WithContext(context.WithoutCancel(c.Request.Context()))
	err = writeWorkspace(c, sc.store, func(w *Workspace) error {
		m := w.inboxByID(in.ID)
		if m == nil || m.Delivery != "sending" || m.SendID != reserved.SendID {
			return stale
		}
		receipt(m, outcome, sc.actor, r)
		return nil
	})
	if err != nil {
		return nil, errors.New("无法保存最终回执，先核对平台记录，切勿重复发送")
	}
	if sendErr != nil {
		r.Code = outcome
		return nil, sendErr
	}
	return gin.H{"status": outcome}, nil
}
func (set channelSet) resolve(c *gin.Context, in channelCommand) (gin.H, error) {
	sc := scope(c)
	r := record(c)
	if !in.Confirmed {
		return nil, errors.New("请先核对外部渠道发送记录")
	}
	err := writeWorkspace(c, sc.store, func(w *Workspace) error {
		m := w.inboxByID(in.ID)
		if m == nil || m.Revision != in.Revision || !m.Connected || m.Status != "open" || (m.Delivery != "unknown" && m.Delivery != "sending") {
			return stale
		}
		if m.Delivery == "sending" {
			if t, e := time.Parse(time.RFC3339, m.UpdatedAt); e != nil || time.Since(t) < 2*time.Minute {
				return errors.New("请等待发送完成。意外中断满 2 分钟后可人工核对")
			}
		}
		bindDelivery(m, r)
		outcome := "rejected"
		if in.Received {
			outcome = "verified"
		}
		receipt(m, outcome, sc.actor, r)
		return nil
	})
	return gin.H{"ok": true}, err
}
func mountChannels(api *gin.RouterGroup, set channelSet) {
	api.GET("/channels", set.overview)
	api.POST("/channels", func(c *gin.Context) {
		if scope(c).actor.Role != "admin" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "仅限正式团队管理员操作"})
			return
		}
		var in channelCommand
		if !commandJSON(c, &in) {
			return
		}
		var out gin.H
		var err error
		switch in.Action {
		case "sync", "assign", "ignore", "deliver", "resolve":
			record(c).Action = in.Action
		default:
			fail(c, errors.New("未知渠道操作"))
			return
		}
		switch in.Action {
		case "sync":
			out, err = set.sync(c, in.Kind)
		case "assign", "ignore":
			out, err = set.assign(c, in)
		case "deliver":
			out, err = set.deliver(c, in)
		case "resolve":
			out, err = set.resolve(c, in)
		}
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, out)
	})
}
