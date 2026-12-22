package main

import (
	"fmt"
	"regexp"
	"strconv"
	"time"

	"quoteflow/internal/domain"
)

// Only classify already-due, scheduled follow-ups. An empty date means the
// owner finished or cancelled the follow-up and must never cause a new alert.
const quietThresholdDays = 3

var quietWait = regexp.MustCompile("(不必|不用|不要|不需要|别|暂停|停止|拒绝)(再|继续)?(催|跟进|打扰|联系|致电|打电话|发消息|回访)|等我(联系|确认|回复|通知|电话|消息)|我.{0,8}(主动联系|联系你|联系您|给你回复|给您回复)")

type quietContext struct {
	customer   domain.Customer
	latest     *domain.Quote
	sent       time.Time
	ambiguous  bool
	blocked    bool
	progressed bool
	source     *inboxMessage
	lastActive *inboxMessage
	phone      string
}

func activityAt(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, value)
	return t
}

func (w *Workspace) quietContexts(today string) map[string]*quietContext {
	byCustomer := make(map[string]*quietContext)
	for _, customer := range w.Customers {
		byCustomer[customer.ID] = &quietContext{customer: customer}
	}
	for i := range w.Quotes {
		q := &w.Quotes[i]
		c := byCustomer[q.CustomerID]
		if c == nil || q.Status != "sent" {
			continue
		}
		sent := activityAt(q.SentAt)
		if sent.IsZero() {
			c.ambiguous = true
			continue
		}
		if c.latest == nil || sent.After(c.sent) {
			c.latest, c.sent = q, sent
		} else if sent.Equal(c.sent) {
			c.ambiguous = true
		}
	}
	for _, q := range w.Quotes {
		c := byCustomer[q.CustomerID]
		if c == nil || c.latest == nil || q.ID == c.latest.ID {
			continue
		}
		if q.Date > c.sent.In(zone).Format(ymd) || !activityAt(q.SentAt).Before(c.sent) {
			c.progressed = true
		}
	}
	for _, o := range w.Orders {
		c := byCustomer[o.CustomerID]
		if c == nil || c.latest == nil {
			continue
		}
		created := activityAt(o.CreatedAt)
		if o.QuoteID == c.latest.ID || created.IsZero() || !created.Before(c.sent) || o.Status == "reserved" || o.Status == "shipped" {
			c.progressed = true
		}
		if p, ok := w.CollectionPlans[o.ID]; ok && p.OnHold {
			c.blocked = true
		}
	}
	for _, v := range w.conversations {
		if v == nil {
			continue
		}
		if c := byCustomer[v.CustomerID]; c != nil && (v.NoContact || v.Pause != "" || v.Status == "paused" || v.Status == "human") {
			c.blocked = true
		}
	}
	for i := range w.Messages {
		m := &w.Messages[i]
		c := byCustomer[m.CustomerID]
		if c == nil || c.latest == nil {
			continue
		}
		at := activityAt(m.CreatedAt)
		if at.IsZero() || !at.Before(c.sent) || !activityAt(m.SentAt).Before(c.sent) || activityAt(m.RepliedAt).After(c.sent) || m.Delivery == "unknown" || m.Delivery == "sending" {
			c.progressed = true
		}
		if m.Status != "archived" && (c.lastActive == nil || at.After(activityAt(c.lastActive.CreatedAt))) {
			c.lastActive = m
		}
		if refuseContact.MatchString(m.Text) || ((m.Status == "open" || m.QuoteID == c.latest.ID) && quietWait.MatchString(m.Text)) {
			c.blocked = true
		}
		if m.QuoteID == c.latest.ID && m.Version == c.latest.Version && m.Status != "archived" && m.Text != "" && (c.source == nil || at.After(activityAt(c.source.CreatedAt))) {
			c.source = m
		}
	}
	for _, e := range w.Logs {
		c := byCustomer[e.CustomerID]
		if c == nil || c.latest == nil {
			continue
		}
		switch e.Action {
		case "标记已成交", "标记未成交", "报价转订单", "创建报价", "修订报价", "完成跟进", "调整跟进", "等待客户联系", "暂停主动联系":
			if activityAt(e.At).After(c.sent) {
				c.progressed = true
			}
		}
	}
	for _, p := range w.preferences {
		c := byCustomer[p.CustomerID]
		if c == nil || c.latest == nil || p.Status != "confirmed" || !p.activeOn(today) || preferenceKind(p.Label) != "phone" {
			continue
		}
		if p.MessageID == "" {
			if c.phone == "" {
				c.phone = p.Label
			}
		} else if c.source != nil && c.source.ID == p.MessageID && w.preferenceScope(c.customer, c.source) != "" {
			c.phone = p.Label
		}
	}
	return byCustomer
}

// Project at most one quiet quote per customer, replacing the ordinary
// reminder. Preserve explicit dates as internal reviews when contact is unsafe.
func (w *Workspace) classifyQuiet(row *agendaItem, q domain.Quote, c *quietContext, today string) {
	if row.Internal {
		return
	}
	if c == nil {
		row.Detail, row.Internal = "先核对客户资料", true
		return
	}
	if c.blocked || c.lastActive != nil && quietWait.MatchString(c.lastActive.Text) {
		row.Detail, row.Internal = "已暂停主动联系，仅回看进展", true
		return
	}
	if q.Status != "sent" {
		return
	}
	if c.ambiguous || c.latest == nil || c.latest.ID != q.ID || c.progressed || q.ClientName != "" && (q.ClientName != c.customer.Name || q.ClientContact != c.customer.Contact) {
		row.Detail, row.Internal = "先核对客户近况和最新报价", true
		return
	}
	current, err := time.ParseInLocation(ymd, today, zone)
	if err != nil {
		return
	}
	sent := c.sent.In(zone)
	first := time.Date(sent.Year(), sent.Month(), sent.Day(), 0, 0, 0, 0, zone)
	elapsed := int(current.Sub(first) / (24 * time.Hour))
	if elapsed < quietThresholdDays {
		return
	}
	row.Kind = "quiet"
	row.Detail = fmt.Sprintf("报价发出 %d 天，未见后续来信", elapsed)
	if c.phone != "" {
		row.Detail += " · " + c.phone
	}
	row.followIdentity = strconv.Itoa(q.Version) + "/" + strconv.Itoa(q.Revision) + "/" + q.SentAt
	if m := c.source; m != nil && w.preferenceMessage(q.CustomerID, m.ID) != nil {
		row.MessageID, row.RoomID = m.ID, m.conversationID()
	}
}

func (w *Workspace) finishQuiet(target reminderTarget, who Member, run *RunRecord) error {
	if !who.Personal || who.Role != "admin" || target.Kind != "quiet" || target.Internal {
		return stale
	}
	_, q := w.quote(target.Key)
	if q.Status != "sent" || q.AwaitCustomer || q.FollowUp != target.Due {
		return stale
	}
	q.FollowUp = ""
	next, err := w.changeAs(Change{Quote: q, Action: "followup"}, who)
	if err != nil {
		return err
	}
	w.Logs[0].TraceID = run.ID
	run.quote(next)
	delete(w.reminders, target.event)
	return nil
}
