package main

import (
	"cmp"
	"fmt"
	"slices"
)

// A derived view of a single authorized workspace. No copies of message
// bodies, customer contact details, plan notes or seller-entered titles.
// Key is a navigation target, not a task ID: one order can have two dues.
type agendaItem struct {
	MessageID      string `json:"messageId,omitempty"`
	RoomID         string `json:"roomId,omitempty"`
	followIdentity string
	Kind           string `json:"kind"`
	Key            string `json:"key"`
	Title          string `json:"title"`
	Detail         string `json:"detail"`
	Due            string `json:"due"`
	Internal       bool   `json:"internal"`
	Priority       int    `json:"priority"`
}

func agendaYuan(fen int64) string {
	return fmt.Sprintf("%d.%02d 元", fen/100, fen%100)
}

// The viewer determines review eligibility and personal follow-up rules.
// Shared workspaces retain their existing team queue.
func (w *Workspace) agenda(who Member, today string) []agendaItem {
	const (
		urgent   = 10
		normal   = 20
		prepare  = 30
		internal = 40
	)
	result := []agendaItem{}
	names := make(map[string]string, len(w.Customers))
	for _, c := range w.Customers {
		names[c.ID] = c.Name
	}
	customer := func(id, snapshot string) string {
		if name := names[id]; name != "" {
			return name
		}
		if snapshot != "" {
			return snapshot
		}
		return "未命名客户"
	}
	add := func(item agendaItem) {
		if item.Key == "" {
			return
		}
		if item.Internal {
			item.Priority = internal
		}
		result = append(result, item)
	}
	// Respect an active promise across the customer's other open matters.
	// An undated pause is a constraint, never a task in its own right.
	held := make(map[string]bool)
	for _, q := range w.Quotes {
		if q.Status != "lost" && waitingForContact(q.AwaitCustomer, q.FollowUp, today) {
			held[q.CustomerID] = true
		}
	}
	for _, o := range w.Orders {
		if (o.Status == "reserved" || o.Status == "shipped") && o.Paid < o.Total && waitingForContact(o.WaitForCustomer, o.ContactAfter, today) {
			held[o.CustomerID] = true
		}
		required := o.Deposit
		if required == 0 {
			required = o.Total
		}
		if o.Status != "reserved" || required <= 0 || o.Paid < required {
			continue
		}
		due := o.Delivery
		if !validCollectionDate(due) {
			due = ""
		}
		priority := prepare
		if due != "" && due <= today {
			priority = urgent
		}
		detail := "全款已收齐，待发货"
		if o.Paid < o.Total {
			detail = "定金已收齐，待发货"
		}
		add(agendaItem{Kind: "ship", Key: o.ID, Title: customer(o.CustomerID, o.ClientName), Detail: detail, Due: due, Priority: priority})
	}

	channels := map[string]string{"wecom": "微信客服", "web": "网页", "wechat": "微信", "email": "邮件", "phone": "电话", "other": "其他渠道"}
	for _, m := range w.Messages {
		if m.Status != "open" {
			continue
		}
		label := channels[m.Channel]
		if label == "" {
			label = "客户"
		}
		detail := label + "消息待处理"
		if m.Reply != "" {
			detail = label + "回复草稿待核对"
		}
		if held[m.CustomerID] {
			detail += " · 等待客户主动联系"
		}
		add(agendaItem{Kind: "message", Key: m.ID, Title: customer(m.CustomerID, ""), Detail: detail, Internal: held[m.CustomerID], Priority: normal})
	}
	var quiet map[string]*quietContext
	if who.Personal && !w.Demo {
		quiet = w.quietContexts(today)
	}
	for _, q := range w.Quotes {
		switch q.Status {
		case "draft", "pending", "approved", "sent":
		default:
			continue
		}
		name := customer(q.CustomerID, q.ClientName)
		if q.Status == "pending" && w.mayReview(q, who) {
			detail := fmt.Sprintf("第 %d 版报价 · %s", q.Version, agendaYuan(q.Total))
			if who.Personal {
				detail += " · 待本人确认"
			}
			if !w.Demo && (q.AuthorID == "" || q.SubmittedBy == "") {
				detail += " · 缺少制单或提交记录，需退回重提"
			}
			add(agendaItem{Kind: "review", Key: q.ID, Title: name, Detail: detail, Priority: normal})
		}
		if q.FollowUp == "" || q.FollowUp > today || !validCollectionDate(q.FollowUp) {
			continue
		}
		passive := q.AwaitCustomer || held[q.CustomerID]
		priority := normal
		detail := "今日跟进报价"
		if q.FollowUp < today {
			priority = urgent
			detail = "已到跟进日，核对报价进展"
		}
		if passive {
			detail = "等待客户主动联系，仅回看进展"
		}
		row := agendaItem{Kind: "follow", Key: q.ID, Title: name, Detail: detail, Due: q.FollowUp, Internal: passive, Priority: priority}
		if quiet != nil {
			w.classifyQuiet(&row, q, quiet[q.CustomerID], today)
		}
		add(row)
	}

	// Amount and Paid are per instalment. Balance repeats the order total
	// on multiple rows and cannot be used for the individual reminders.
	for _, r := range w.receivables(today).Rows {
		if r.Due == "" || r.Due > today || !validCollectionDate(r.Due) {
			continue
		}
		priority := normal
		if r.Due < today {
			priority = urgent
		}
		detail := r.Kind + "未收 " + agendaYuan(r.Amount-r.Paid)
		if r.Blocked != "" {
			detail += " · " + r.Blocked
		} else if r.OverdueDays > 0 {
			detail += fmt.Sprintf(" · 已逾期 %d 天", r.OverdueDays)
		}
		add(agendaItem{Kind: "collect", Key: r.OrderID, Title: customer(r.CustomerID, r.Customer), Detail: detail, Due: r.Due, Internal: r.Blocked != "", Priority: priority})
	}
	for _, p := range w.Products {
		row := w.stockRow(p)
		if row.Shortfall <= 0 {
			continue
		}
		detail := fmt.Sprintf("可用 %d %s · 建议补货 %d %s", row.Available, row.Unit, row.Shortfall, row.Unit)
		add(agendaItem{Kind: "restock", Key: p.ID, Title: p.Name, Detail: detail, Priority: prepare})
	}
	// Stable ties preserve deposit-before-final order on equal due dates.
	slices.SortStableFunc(result, func(a, b agendaItem) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(a.Due, b.Due), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Key, b.Key))
	})
	return result
}
