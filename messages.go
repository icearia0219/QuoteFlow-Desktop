package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

// This is a team business record. Keep message bodies, sender names and
// customer-facing text out of the technical journal.
type inboxMessage struct {
	ThreadID   string `json:"threadId,omitempty"`
	Connected  bool   `json:"connected,omitempty"`
	Delivery   string `json:"delivery,omitempty"`
	SendID     string `json:"sendId,omitempty"`
	RoomID     string `json:"roomId,omitempty"`
	Subject    string `json:"subject,omitempty"`
	SentAt     string `json:"sentAt,omitempty"`
	ID         string `json:"id"`
	CustomerID string `json:"customerId"`
	Channel    string `json:"channel"`
	Sender     string `json:"sender,omitempty"`
	ExternalID string `json:"externalId,omitempty"`
	Text       string `json:"text"`
	Status     string `json:"status"`
	CreatedAt  string `json:"createdAt"`
	CreatedBy  string `json:"createdBy"`
	UpdatedAt  string `json:"updatedAt"`
	UpdatedBy  string `json:"updatedBy"`
	Revision   int    `json:"revision"`
	TraceID    string `json:"traceId"`
	AnalysisID string `json:"analysisId,omitempty"`
	BaseID     string `json:"baseId,omitempty"`
	QuoteID    string `json:"quoteId,omitempty"`
	Version    int    `json:"version,omitempty"`
	Reply      string `json:"reply,omitempty"`
	RepliedAt  string `json:"repliedAt,omitempty"`
	RepliedBy  string `json:"repliedBy,omitempty"`
}

type messageCommand struct {
	MailSource   *mailSourceReceipt `json:"mailSource"`
	KeepOriginal bool               `json:"keepOriginal"`
	Subject      string             `json:"subject"`
	SentAt       string             `json:"sentAt"`
	PreviewID    string             `json:"previewId"`
	Action       string             `json:"action"`
	ID           string             `json:"id"`
	Revision     int                `json:"revision"`
	CustomerID   string             `json:"customerId"`
	Channel      string             `json:"channel"`
	Text         string             `json:"text"`
	Sender       string             `json:"sender"`
	ExternalID   string             `json:"externalId"`
	Reply        string             `json:"reply"`
	Confirmed    bool               `json:"confirmed"`
}

func (w *Workspace) inboxByID(key string) *inboxMessage {
	for i := range w.Messages {
		if w.Messages[i].ID == key {
			return &w.Messages[i]
		}
	}
	return nil
}
func (m *inboxMessage) touch(r *RunRecord, who Member) {
	m.Revision++
	m.UpdatedBy = who.Name
	m.UpdatedAt = now().Format(time.RFC3339)
	m.TraceID = r.ID
}
func (m *inboxMessage) accepts(source string) bool {
	return m.Status != "archived" && m.QuoteID == "" && m.AnalysisID == source
}

// A continuation inherits its binding from the persisted head. A fresh run
// must match the imported text and customer exactly, even after a retry.
func (w *Workspace) analysisMessage(actor, key string, revision int, source, customer, text string, current *domain.Quote) (*inboxMessage, error) {
	if source != "" {
		_, p := w.inquiry(actor, source, now())
		if p == nil || (key != "" && p.Result.MessageID != key) {
			return nil, stale
		}
		key = p.Result.MessageID
	}
	if key == "" {
		return nil, nil
	}
	m := w.inboxByID(key)
	if m == nil || m.CustomerID != customer || m.QuoteID != "" || m.Status == "archived" {
		return nil, stale
	}
	if source != "" {
		if !m.accepts(source) {
			return nil, stale
		}
	} else {
		if m.Revision != revision || m.Text != text {
			return nil, stale
		}
		if current != nil {
			_, q := w.quote(current.ID)
			if q.ID == "" || q.CustomerID != customer || q.Revision != current.Revision || q.Status == "won" || q.Status == "lost" {
				return nil, stale
			}
			*current = q
		}
	}
	return m, nil
}

func (w *Workspace) changeMessage(in messageCommand, who Member, r *RunRecord) (*inboxMessage, error) {
	var m *inboxMessage
	switch in.Action {
	case "capture":
		r.Action = in.Action
		if _, ok := w.customer(in.CustomerID); !ok {
			return nil, errors.New("请选择客户")
		}
		switch in.Channel {
		case "wechat", "email", "phone", "other":
		default:
			return nil, errors.New("请选择消息来源")
		}
		text := strings.TrimSpace(strings.ReplaceAll(in.Text, "\r\n", "\n"))
		sender, key := strings.TrimSpace(in.Sender), strings.TrimSpace(in.ExternalID)
		if text == "" || len(text) > 30000 || strings.ContainsRune(text, 0) || len([]rune(sender)) > 254 || len([]rune(key)) > 128 || strings.IndexFunc(sender+key, unicode.IsControl) >= 0 {
			return nil, errors.New("请核对消息正文、联系人和来源编号，正文最多 30,000 字节")
		}
		if strings.HasPrefix(key, "eml:") || in.SentAt != "" || in.Subject != "" || in.PreviewID != "" {
			if in.Channel != "email" || !strings.HasPrefix(key, "eml:") || len(key) != 68 || strings.Trim(key[4:], "0123456789abcdef") != "" || !validMailbox(sender) || !validMailString(in.Subject, 200, false) || !validMailString(text, maxMailText, true) {
				return nil, errors.New("请核对邮件地址、来源编号、主题和正文")
			}
			if in.SentAt != "" {
				t, err := time.Parse(time.RFC3339, in.SentAt)
				if err != nil || t.Year() < 1900 || t.In(zone).Year() > 9999 {
					return nil, errors.New("请核对原邮件时间")
				}
				in.SentAt = t.In(zone).Format(time.RFC3339)
			}
		}
		r.CustomerID = in.CustomerID
		if in.MailSource != nil {
			if in.Channel != "email" || !strings.HasPrefix(key, "eml:") || !in.MailSource.valid(in, who) {
				return nil, errors.New("邮件预览已失效，请重新导入原邮件")
			}
		} else if in.KeepOriginal {
			return nil, stale
		}
		for i := range w.Messages {
			other := &w.Messages[i]
			if in.Channel != other.Channel {
				continue
			}
			// With no external ID, collapse same-day paste retries for the same customer.
			duplicate := key != "" && key == other.ExternalID
			if key == "" && other.ExternalID == "" && other.CustomerID == in.CustomerID && strings.HasPrefix(other.CreatedAt, day(0)) && strings.Join(strings.Fields(text), " ") == strings.Join(strings.Fields(other.Text), " ") {
				duplicate = true
			}
			if duplicate {
				r.MessageID, r.ParentTraceID = other.ID, other.TraceID
				return nil, fmt.Errorf("消息已存在于 %s，请搜索 %s 核对原记录。%w", other.CreatedAt[:10], other.ID, stale)
			}
		}
		w.Messages = append([]inboxMessage{{ID: id("MSG-"), CustomerID: in.CustomerID, Channel: in.Channel, Sender: sender, Subject: in.Subject, SentAt: in.SentAt, ExternalID: key, Text: text, Status: "open", CreatedAt: now().Format(time.RFC3339), CreatedBy: who.Name}}, w.Messages...)
		m = &w.Messages[0]
		if in.MailSource != nil {
			w.saveMailSource(m, in.MailSource.Original, in.MailSource.References, "", in.KeepOriginal)
		}
	case "draft_reply", "record_reply", "archive_message", "reopen_message":
		r.Action = in.Action
		m = w.inboxByID(in.ID)
		if m == nil {
			return nil, stale
		}
		r.MessageID, r.ParentTraceID, r.CustomerID = m.ID, m.TraceID, m.CustomerID
		r.QuoteID, r.Version = m.QuoteID, m.Version
		if in.Action == "record_reply" && m.RoomID != "" {
			return nil, errors.New("请在网页会话中接管并回复")
		}
		if in.Action == "record_reply" && m.Channel == wechatLabChannel {
			return nil, errors.New("请使用模拟回复，演示消息不能登记为真实外发")
		}
		if m.Delivery == "sending" || m.Delivery == "unknown" {
			return nil, errors.New("发送结果待核对，请先处理渠道回执")
		}
		if m.Revision != in.Revision {
			return nil, stale
		}
		if in.Action == "reopen_message" {
			if m.Status != "archived" {
				return nil, stale
			}
			m.Status = "open"
		} else {
			if m.Status != "open" {
				return nil, stale
			}
			if in.Action == "archive_message" {
				m.Status = "archived"
				m.AnalysisID = ""
			} else {
				reply := strings.TrimSpace(in.Reply)
				if reply == "" || len(reply) > 30000 || strings.ContainsRune(reply, 0) {
					return nil, errors.New("请填写实际回复内容，最多 30,000 字节")
				}
				if in.Action == "record_reply" {
					if !in.Confirmed {
						return nil, errors.New("请在实际回复客户后确认登记")
					}
					m.Status = "replied"
					m.RepliedAt, m.RepliedBy = now().Format(time.RFC3339), who.Name
				}
				m.Reply = reply
			}
		}
	default:
		return nil, errors.New("无效的消息操作")
	}
	if key := m.conversationID(); key != "" {
		if c := w.conversations[key]; c != nil {
			switch in.Action {
			case "archive_message":
				if c.Latest == m.ID || slices.Contains(c.Sources, m.ID) {
					w.activateRemaining(key, c, "")
				}
			case "reopen_message":
				if current := w.inboxByID(c.Latest); current == nil || current.Status != "open" || c.Latest == m.ID {
					w.activateRemaining(key, c, "")
				}
			}
		}
		w.chats.Revision++
	}
	m.touch(r, who)
	r.MessageID = m.ID
	return m, nil
}
func mountMessages(api *gin.RouterGroup) {
	api.POST("/messages", func(c *gin.Context) {
		var in messageCommand
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10))
		dec.DisallowUnknownFields()
		if c.ContentType() != "application/json" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			fail(c, errors.New("请检查消息格式和长度"))
			return
		}
		var out *inboxMessage
		sc := scope(c)
		if in.Action == "capture" && traceKeyRE.MatchString(in.PreviewID) {
			if j, ok := c.Get("journal"); ok {
				if p, err := j.(*journal).get(sc.actor.TeamID, in.PreviewID); err == nil && p.Operation == "mail_preview" && p.Status == "success" && p.ActorID == sc.actor.ID {
					record(c).ParentTraceID = p.ID
				}
			}
		}
		err := writeWorkspace(c, sc.store, func(w *Workspace) error {
			var err error
			out, err = w.changeMessage(in, sc.actor, record(c))
			return err
		})
		if err != nil {
			fail(c, err)
			return
		}
		if out.conversationID() != "" {
			sc.store.wakeChat()
		}
		c.JSON(200, out)
	})
}
