package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
	"quoteflow/internal/sheets"
)

// Plans store only the agreement. Receipts and balances always come from the
// order. A date on a deposit must not age the whole order, including its tail.
type CollectionPlan struct {
	Revision      int    `json:"revision"`
	OrderRevision int    `json:"orderRevision"`
	DepositDue    string `json:"depositDue"`
	FinalDue      string `json:"finalDue"`
	Note          string `json:"note"`
	OnHold        bool   `json:"onHold"`
	OwnerID       string `json:"ownerId"`
	OwnerName     string `json:"ownerName"`
	UpdatedAt     string `json:"updatedAt"`
	TraceID       string `json:"traceId"`
}

type collectionChange struct {
	OrderID       string `json:"orderId"`
	OrderRevision int    `json:"orderRevision"`
	Revision      int    `json:"revision"`
	DepositDue    string `json:"depositDue"`
	FinalDue      string `json:"finalDue"`
	Note          string `json:"note"`
	OnHold        bool   `json:"onHold"`
	TakeOver      bool   `json:"takeOver"`
}

type receivable struct {
	OrderID       string         `json:"orderId"`
	OrderRevision int            `json:"orderRevision"`
	CustomerID    string         `json:"customerId"`
	Customer      string         `json:"customer"`
	Title         string         `json:"title"`
	Kind          string         `json:"kind"`
	Amount        int64          `json:"amount"`
	Paid          int64          `json:"paid"`
	Due           string         `json:"due"`
	Status        string         `json:"status"`
	OverdueDays   int            `json:"overdueDays"`
	Deposit       int64          `json:"deposit"`
	DepositLeft   int64          `json:"depositLeft"`
	Balance       int64          `json:"balance"`
	Blocked       string         `json:"blocked"`
	Plan          CollectionPlan `json:"plan"`
}
type receivablePage struct {
	Day      string       `json:"day"`
	Revision int          `json:"revision"`
	Rows     []receivable `json:"rows"`
}

func validCollectionDate(s string) bool {
	if s == "" {
		return true
	}
	d, err := time.Parse(ymd, s)
	return err == nil && d.Year() >= 1
}

func (w *Workspace) changeCollection(in collectionChange, actor Member, run *RunRecord) (CollectionPlan, error) {
	var empty CollectionPlan
	if actor.ID == "" || actor.TeamID == "" || w.Demo != (actor.Role == "demo") {
		return empty, denied
	}
	idx := slices.IndexFunc(w.Orders, func(o domain.Order) bool { return o.ID == in.OrderID })
	if idx < 0 {
		return empty, stale
	}
	o := w.Orders[idx]
	_, q := w.quote(o.QuoteID)
	p := w.CollectionPlans[o.ID]
	run.quote(q)
	run.OrderID, run.ParentTraceID = o.ID, o.TraceID
	if p.OrderRevision == o.Revision && p.TraceID != "" {
		run.ParentTraceID = p.TraceID
	}
	if in.OrderRevision != o.Revision || in.Revision != p.Revision {
		return empty, stale
	}
	if (o.Status != "reserved" && o.Status != "shipped") || o.Paid >= o.Total {
		return empty, errors.New("这笔订单已取消或款项已收齐，请刷新应收列表")
	}
	if !validCollectionDate(in.DepositDue) || !validCollectionDate(in.FinalDue) {
		return empty, errors.New("请核对约定日期，未约定可留空")
	}
	if o.Paid >= o.Deposit && in.DepositDue != p.DepositDue {
		return empty, errors.New("全款订单或已收齐定金的订单不能修改定金日")
	}
	if in.DepositDue != "" && in.FinalDue != "" && in.DepositDue > in.FinalDue {
		return empty, errors.New("尾款日不能早于定金日")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > 240 || strings.IndexFunc(note, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) >= 0 {
		return empty, errors.New("内部备注仅支持 240 字以内的普通文本")
	}
	if p.OwnerID == "" || in.TakeOver {
		p.OwnerID, p.OwnerName = actor.ID, actor.Name
	}
	p.Note, p.DepositDue, p.FinalDue, p.OnHold = note, in.DepositDue, in.FinalDue, in.OnHold
	p.Revision++
	p.OrderRevision, p.UpdatedAt, p.TraceID = o.Revision, now().Format(time.RFC3339), run.ID
	if w.CollectionPlans == nil {
		w.CollectionPlans = make(map[string]CollectionPlan)
	}
	w.CollectionPlans[o.ID] = p
	w.log(q, "更新收款约定", "", nil, "")
	w.attribute(actor)
	w.Logs[0].OrderID, w.Logs[0].TraceID, w.Logs[0].SourceTraceID = o.ID, run.ID, run.ParentTraceID
	return p, nil
}

func waitingForContact(wait bool, after, today string) bool {
	// Unknown or malformed dates never authorize contact. The customer's
	// promised day itself stays protected until the end of that day.
	return wait && (after == "" || !validCollectionDate(after) || after >= today)
}

func (w *Workspace) receivables(today string) receivablePage {
	result := receivablePage{Day: today, Revision: w.Revision, Rows: []receivable{}}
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
	}
	for _, o := range w.Orders {
		if (o.Status != "reserved" && o.Status != "shipped") || o.Paid >= o.Total {
			continue
		}
		p := w.CollectionPlans[o.ID]
		row := receivable{
			OrderID: o.ID, OrderRevision: o.Revision, CustomerID: o.CustomerID, Customer: o.ClientName,
			Title: o.Title, Deposit: o.Deposit, DepositLeft: max(o.Deposit-o.Paid, 0), Balance: o.Total - o.Paid, Plan: p,
		}
		if held[o.CustomerID] {
			row.Blocked = "等待客户主动联系"
		} else if p.OnHold {
			row.Blocked = "已暂停联系"
		}
		add := func(r receivable, kind string, amount, paid int64, due string) {
			if amount <= paid {
				return
			}
			r.Kind, r.Amount, r.Paid, r.Due = kind, amount, paid, due
			switch {
			case due == "":
				r.Status = "未约定"
			case due > today:
				r.Status = "未到期"
			case due == today:
				r.Status = "今日应收"
			default:
				r.Status = "已逾期"
				d, _ := time.Parse(ymd, due)
				t, _ := time.Parse(ymd, today)
				r.OverdueDays = int((t.Unix() - d.Unix()) / 86400)
			}
			result.Rows = append(result.Rows, r)
		}
		if o.Deposit == 0 {
			add(row, "全款", o.Total, o.Paid, p.FinalDue)
		} else {
			add(row, "定金", o.Deposit, min(o.Paid, o.Deposit), p.DepositDue)
			if row.DepositLeft > 0 && row.Blocked == "" {
				row.Blocked = "先核对定金"
			}
			add(row, "尾款", o.Total-o.Deposit, max(o.Paid-o.Deposit, 0), p.FinalDue)
		}
	}
	slices.SortStableFunc(result.Rows, func(a, b receivable) int {
		if a.Due == "" && b.Due != "" {
			return 1
		}
		if b.Due == "" && a.Due != "" {
			return -1
		}
		return strings.Compare(a.Due, b.Due)
	})
	return result
}

func (p receivablePage) current(c *gin.Context) bool {
	return c.Query("revision") == strconv.Itoa(p.Revision) && c.Query("day") == p.Day
}

func (p receivablePage) export(c *gin.Context) {
	if !p.current(c) {
		fail(c, stale)
		return
	}
	// An absent or repeated filter must not broaden a customer's export.
	for _, key := range []string{"customer", "status", "order", "day", "revision"} {
		if len(c.QueryArray(key)) != 1 {
			fail(c, errors.New("请重新选择对账范围"))
			return
		}
	}
	customer, status, order := c.Query("customer"), c.Query("status"), c.Query("order")
	rows := []sheets.ReceivableLine{}
	for _, r := range p.Rows {
		if (customer != "" && r.CustomerID != customer) || (status != "" && status != r.Status) || (order != "" && r.OrderID != order) {
			continue
		}
		rows = append(rows, sheets.ReceivableLine{
			OrderID: r.OrderID, Customer: r.Customer, Kind: r.Kind, Amount: r.Amount, Paid: r.Paid,
			Due: r.Due, Status: r.Status, OverdueDays: r.OverdueDays,
		})
	}
	if len(rows) == 0 {
		fail(c, errors.New("当前范围暂无待收款项"))
		return
	}
	excel(c, "Receivables-"+p.Day, func() ([]byte, error) { return sheets.Receivables(p.Day, rows) })
}

func (p receivablePage) draft(c *gin.Context) {
	if !p.current(c) {
		fail(c, stale)
		return
	}
	for _, r := range p.Rows {
		if r.OrderID != c.Query("order") || r.Kind != c.Query("kind") {
			continue
		}
		rec := record(c)
		rec.CustomerID, rec.OrderID, rec.ParentTraceID = r.CustomerID, r.OrderID, r.Plan.TraceID
		if r.Blocked != "" {
			fail(c, errors.New(r.Blocked+"，暂不生成对客话术"))
			return
		}
		fen := r.Amount - r.Paid
		c.JSON(200, gin.H{"text": fmt.Sprintf("您好，想和您核对一下这笔订单的收款记录。我们这边还有 %d.%02d 元%s未登记到账。如果您已安排付款，我再核对一下，谢谢您。", fen/100, fen%100, r.Kind)})
		return
	}
	fail(c, stale)
}

func mountReceivables(api *gin.RouterGroup) {
	api.POST("/receivables", func(c *gin.Context) {
		var in collectionChange
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		dec.DisallowUnknownFields()
		if c.ContentType() != "application/json" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			fail(c, errors.New("请核对收款约定中的字段"))
			return
		}
		session := scope(c)
		var plan CollectionPlan
		err := writeWorkspace(c, session.store, func(w *Workspace) error {
			var e error
			plan, e = w.changeCollection(in, session.actor, record(c))
			return e
		})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, plan)
	})
	list := func(c *gin.Context) {
		w, err := readWorkspace(c, scope(c).store)
		if err != nil {
			fail(c, errors.New("暂时无法读取应收数据，请稍后重试"))
			return
		}
		p := w.receivables(day(0))
		if c.FullPath() == "/api/receivables.xlsx" {
			p.export(c)
			return
		}
		if c.Query("draft") == "1" {
			record(c).Action = "draft"
			p.draft(c)
			return
		}
		c.JSON(200, p)
	}
	api.GET("/receivables", list)
	api.GET("/receivables.xlsx", list)
}
