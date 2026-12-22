package main

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/observe"
)

// A lab conversation is a projection of ordinary inbox records for one customer.
// Only a simulated receipt makes a draft visible as an outgoing message. There
// is no channelSource, network address, channel binding or external delivery.
const wechatLabChannel = "wechat_lab"

type wechatLabCommand struct {
	NewThread  bool   `json:"newThread"`
	Check      string `json:"check"`
	Action     string `json:"action"`
	CustomerID string `json:"customerId"`
	Sender     string `json:"sender"`
	Text       string `json:"text"`
	ExternalID string `json:"externalId"`
	ID         string `json:"id"`
	Revision   int    `json:"revision"`
	Reply      string `json:"reply"`
	Confirmed  bool   `json:"confirmed"`
}

func mountWechatLab(api *gin.RouterGroup, registry *workspaces) {
	api.POST("/wechat-lab", func(c *gin.Context) {
		sc := scope(c)
		if sc.actor.Role != "demo" || sc.actor.TeamID != "demo" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "微信模拟仅在演示工作区可用"})
			return
		}
		var in wechatLabCommand
		if !commandJSON(c, &in) {
			return
		}
		if in.Action != "wechat_receive" && in.Action != "wechat_reply" {
			fail(c, errors.New("未知微信模拟操作"))
			return
		}
		r := record(c)
		r.Action = in.Action
		var out *inboxMessage
		err := writeWorkspace(c, sc.store, func(w *Workspace) error {
			if !w.Demo {
				return errors.New("请切换到演示工作区")
			}
			span := observe.Begin(c.Request.Context(), "simulation", in.Action)
			var err error
			if in.Action == "wechat_receive" {
				out, err = w.receiveWechatLab(in, sc.actor, r)
			} else {
				out, err = w.replyWechatLab(in, sc.actor, r)
			}
			if err != nil {
				span.End("error", "validation")
				return err
			}
			span.End("success", "")
			return nil
		})
		if err != nil {
			fail(c, err)
			return
		}
		sc.store.wakeChat()
		registry.wakeAssist(sc.store, sc.actor.TeamID)
		c.JSON(http.StatusOK, out)
	})
}

func (w *Workspace) receiveWechatLab(in wechatLabCommand, who Member, r *RunRecord) (*inboxMessage, error) {
	customer, ok := w.customer(in.CustomerID)
	if !ok {
		return nil, errors.New("请选择演示客户")
	}
	if in.ID != "" || in.Revision != 0 || in.Reply != "" || in.Confirmed {
		return nil, errors.New("模拟来信不能包含回复信息")
	}
	text := strings.TrimSpace(strings.ReplaceAll(in.Text, "\r\n", "\n"))
	sender := strings.TrimSpace(in.Sender)
	if sender == "" {
		sender = customer.Name
	}
	if text == "" || !validMailString(text, 3000, true) {
		return nil, errors.New("模拟来信需为 1 至 3000 字的纯文本")
	}
	if !validMailString(sender, 300, false) || !validMailString(in.ExternalID, 128, false) {
		return nil, errors.New("请核对模拟客户名称和消息编号")
	}
	// A client nonce is only for deduplication. It is never a provider ID.
	key := in.ExternalID
	if key == "" {
		key = id("local")
	}
	key = "sim:" + tokenHash(key)
	r.CustomerID = customer.ID
	for i := range w.Messages {
		prev := &w.Messages[i]
		if prev.Channel != wechatLabChannel {
			continue
		}
		if prev.ExternalID == key {
			r.MessageID, r.ParentTraceID = prev.ID, prev.TraceID
			return nil, fmt.Errorf("模拟来信已录入。%w", stale)
		}
		if prev.CustomerID == customer.ID && r.ParentTraceID == "" {
			r.ParentTraceID = prev.TraceID
		}
	}
	at := now().Format(time.RFC3339Nano)
	message := inboxMessage{
		ID: id("MSG-"), Channel: wechatLabChannel, CustomerID: customer.ID, Sender: sender, ExternalID: key,
		Text: text, Status: "open", CreatedAt: at, SentAt: at, CreatedBy: who.Name,
	}
	message.touch(r, who)
	if in.NewThread {
		message.ThreadID = id("lab-")
	} else {
		for _, prev := range w.Messages {
			if prev.Channel == wechatLabChannel && prev.CustomerID == customer.ID {
				message.ThreadID = prev.ThreadID
				break
			}
		}
	}
	r.MessageID = message.ID
	w.Messages = append([]inboxMessage{message}, w.Messages...)
	w.enqueue(&w.Messages[0], now())
	w.chats.Revision++
	return &w.Messages[0], nil
}

func (w *Workspace) replyWechatLab(in wechatLabCommand, who Member, r *RunRecord) (*inboxMessage, error) {
	if in.CustomerID != "" || in.Sender != "" || in.Text != "" || in.ExternalID != "" {
		return nil, errors.New("请从原模拟会话回复，不能更改收件人")
	}
	m := w.inboxByID(in.ID)
	if m == nil || m.Channel != wechatLabChannel || m.Connected || m.RoomID != "" {
		return nil, stale
	}
	bindDelivery(m, r)
	r.Version = m.Version
	if m.Status != "open" || m.Delivery != "" || m.Revision != in.Revision {
		return nil, stale
	}
	if !in.Confirmed {
		return nil, errors.New("请核对并确认模拟回复")
	}
	if m.Reply == "" || m.Reply != in.Reply || !validMailString(in.Reply, 3000, true) {
		return nil, errors.New("请先保存并核对模拟回复草稿，限 1 至 3000 字纯文本")
	}
	if m.QuoteID != "" {
		_, q := w.quote(m.QuoteID)
		if q.ID == "" || q.CustomerID != m.CustomerID || q.Version != m.Version {
			return nil, fmt.Errorf("关联报价已变更。%w", stale)
		}
	}
	if err := w.finishConversation(m, in.Check, who, in.Reply, r); err != nil {
		return nil, err
	}
	m.Status, m.Delivery = "replied", "simulated"
	w.chats.Revision++
	m.RepliedAt, m.RepliedBy = now().Format(time.RFC3339Nano), who.Name
	m.touch(r, who)
	return m, nil
}
