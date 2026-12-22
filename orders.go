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
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

// Commands never carry the quote lines, prices, paid balance or operator ID.
// Creation compares the displayed quote version and revision. Later operations
// compare the specific order revision, even if only the payment history changed.
type orderChange struct {
	Action        string `json:"action"`
	QuoteID       string `json:"quoteId,omitempty"`
	CustomerID    string `json:"customerId,omitempty"`
	QuoteVersion  int    `json:"quoteVersion,omitempty"`
	QuoteRevision int    `json:"quoteRevision,omitempty"`
	Deposit       int64  `json:"deposit,omitempty"`
	OrderID       string `json:"orderId,omitempty"`
	Revision      int    `json:"revision,omitempty"`
	Amount        int64  `json:"amount,omitempty"`
	Reference     string `json:"reference,omitempty"`
	Tracking      string `json:"tracking,omitempty"`
}

func mountOrders(api *gin.RouterGroup) {
	api.POST("/orders", func(c *gin.Context) {
		var in orderChange
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		dec := json.NewDecoder(c.Request.Body)
		dec.DisallowUnknownFields()
		if c.ContentType() != "application/json" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			fail(c, errors.New("请核对订单字段，金额应为整数分"))
			return
		}
		switch in.Action {
		case "create", "receive", "ship", "cancel":
			record(c).Action = in.Action
		default:
			fail(c, errors.New("无效的订单操作"))
			return
		}
		var out domain.Order
		session := scope(c)
		err := writeWorkspace(c, session.store, func(w *Workspace) error {
			var err error
			out, err = w.changeOrder(in, session.actor, record(c))
			return err
		})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, out)
	})
}

func (w *Workspace) orderForQuote(quoteID string) *domain.Order {
	for i := range w.Orders {
		if w.Orders[i].QuoteID == quoteID {
			return &w.Orders[i]
		}
	}
	return nil
}

// Validate every line before moving any stock. Prices come from the accepted
// snapshot, not a possibly newer catalog tier. The quote total is recomputed.
func (w *Workspace) moveOrderStock(action string, items []domain.Item, total int64) error {
	if len(items) == 0 || len(items) > 100 || total <= 0 || total > 9_000_000_000_000_000 {
		return errors.New("商品或报价金额无效")
	}
	products := make(map[string]*domain.Product, len(w.Products))
	for i := range w.Products {
		products[w.Products[i].ID] = &w.Products[i]
	}
	lines := make(map[*domain.Product]int, len(items))
	var sum int64
	for _, it := range items {
		p := products[it.ProductID]
		if p == nil || p.SKU != it.SKU || p.Unit != it.Unit || lines[p] != 0 || it.Qty <= 0 || it.Qty > 1_000_000 || it.Price <= 0 || it.Price > 100_000_000 {
			return errors.New("请核对报价中的商品、单位、数量和价格")
		}
		if p.Reserved < 0 || p.Stock < p.Reserved || (action != "create" && p.Reserved < it.Qty) {
			return errors.New("库存与预占记录不一致，请先核对库存")
		}
		if action == "create" && p.Available() < it.Qty {
			return fmt.Errorf("%s 可用库存仅 %d%s，需 %d%s，缺 %d%s", p.Name, p.Available(), p.Unit, it.Qty, p.Unit, it.Qty-p.Available(), p.Unit)
		}
		lines[p] = it.Qty
		sum += it.Price * int64(it.Qty)
	}
	if sum != total {
		return errors.New("报价合计与商品明细不符")
	}
	for p, n := range lines {
		switch action {
		case "create":
			p.Reserved += n
		case "ship":
			p.Reserved -= n
			p.Stock -= n
		case "cancel":
			p.Reserved -= n
		}
	}
	return nil
}

func (w *Workspace) createOrder(in orderChange, actor Member, r *RunRecord, at string) (domain.Order, error) {
	idx, q := w.quote(in.QuoteID)
	if idx < 0 || q.CustomerID != in.CustomerID {
		return domain.Order{}, stale
	}
	r.previous(w, q)
	// Link a retry to the existing order even if the first submission
	// advanced the quote revision and its response never reached the client.
	if prior := w.orderForQuote(q.ID); prior != nil {
		r.OrderID, r.ParentTraceID = prior.ID, prior.TraceID
		return domain.Order{}, fmt.Errorf("报价已转单，%w", stale)
	}
	if q.Version != in.QuoteVersion || q.Revision != in.QuoteRevision {
		return domain.Order{}, stale
	}
	if (q.Status != "sent" && q.Status != "won") || len(q.Questions) != 0 {
		return domain.Order{}, errors.New("仅已发送或已成交且无待确认事项的报价可以转单")
	}
	if in.Deposit < 0 || in.Deposit >= q.Total {
		return domain.Order{}, errors.New("定金应小于订单总额，全款模式请将定金设为零")
	}
	cust, ok := w.customer(q.CustomerID)
	if !ok {
		return domain.Order{}, errors.New("报价客户已不存在")
	}
	if err := w.moveOrderStock("create", q.Items, q.Total); err != nil {
		return domain.Order{}, err
	}
	o := domain.Order{
		WaitForCustomer: q.AwaitCustomer, ContactAfter: q.FollowUp,
		ID: id("SO-"), QuoteID: q.ID, QuoteVersion: q.Version, CustomerID: q.CustomerID, ClientName: q.ClientName, Title: q.Title,
		Items: slices.Clone(q.Items), Delivery: q.Delivery, Total: q.Total, Deposit: in.Deposit, Status: "reserved",
		CreatedAt: at, CreatedBy: actor.ID, CreatorName: actor.Name, CreateTraceID: r.ID, Receipts: []domain.Receipt{},
	}
	if o.ClientName == "" {
		o.ClientName = cust.Name
	}
	// An order closes the opportunity, including the old reminder. Cancelling
	// an unpaid order later releases inventory but does not reopen the quote.
	q.Status, q.FollowUp, q.AwaitCustomer = "won", "", false
	q.Revision++
	w.Quotes[idx] = q
	return o, nil
}

func validOrderText(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= 80 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (w *Workspace) applyOrder(in orderChange, o *domain.Order, actor Member, traceID, at string) error {
	if o.Status != "reserved" && o.Status != "shipped" {
		return errors.New("订单已完成或取消，不能再次操作")
	}
	switch in.Action {
	case "receive":
		if in.Amount <= 0 || in.Amount > o.Total-o.Paid {
			return errors.New("本次到账金额必须大于零且不能超过未收余额")
		}
		ref := strings.TrimSpace(in.Reference)
		if !validOrderText(ref) {
			return errors.New("请填写不超过 80 字的收款凭证编号")
		}
		// Even a refreshed browser must not book a bank reference twice.
		for _, prior := range w.Orders {
			for _, receipt := range prior.Receipts {
				if strings.EqualFold(ref, receipt.Reference) {
					return errors.New("该凭证已登记，请核对收款记录")
				}
			}
		}
		o.Receipts = append(o.Receipts, domain.Receipt{Amount: in.Amount, Reference: ref, At: at, ActorID: actor.ID, ActorName: actor.Name, TraceID: traceID})
		o.Paid += in.Amount
	case "ship":
		if o.Status != "reserved" {
			return errors.New("此订单已经发货")
		}
		required := o.Deposit
		if required == 0 {
			required = o.Total
		}
		if o.Paid < required {
			return errors.New("请先确认约定的定金或全款到账")
		}
		tracking := strings.TrimSpace(in.Tracking)
		if !validOrderText(tracking) {
			return errors.New("请填写不超过 80 字的物流单号或自提说明")
		}
		if err := w.moveOrderStock("ship", o.Items, o.Total); err != nil {
			return err
		}
		o.Status, o.Tracking = "shipped", tracking
		o.ShippedAt, o.ShippedBy, o.ShipperName, o.ShipTraceID = at, actor.ID, actor.Name, traceID
	case "cancel":
		if o.Status != "reserved" || o.Paid != 0 || len(o.Receipts) > 0 {
			return errors.New("仅未发货且未收款的订单可以取消")
		}
		if err := w.moveOrderStock("cancel", o.Items, o.Total); err != nil {
			return err
		}
		o.Status = "cancelled"
		o.CancelledAt, o.CancelledBy, o.CancellerName, o.CancelTraceID = at, actor.ID, actor.Name, traceID
	default:
		return errors.New("无效的订单操作")
	}
	if o.Status == "shipped" && o.Paid == o.Total {
		o.Status = "completed"
	}
	return nil
}

func (w *Workspace) changeOrder(in orderChange, actor Member, r *RunRecord) (domain.Order, error) {
	var o domain.Order
	if actor.ID == "" || actor.TeamID == "" || w.Demo != (actor.Role == "demo") {
		return o, denied
	}
	at := now().Format(time.RFC3339)
	if in.Action == "create" {
		var err error
		o, err = w.createOrder(in, actor, r, at)
		if err != nil {
			return o, err
		}
	} else {
		idx := slices.IndexFunc(w.Orders, func(x domain.Order) bool { return x.ID == in.OrderID })
		if idx < 0 {
			return o, stale
		}
		o = w.Orders[idx]
		r.OrderID, r.ParentTraceID = o.ID, o.TraceID
		_, q := w.quote(o.QuoteID)
		r.quote(q)
		if in.Revision != o.Revision {
			return o, stale
		}
		if err := w.applyOrder(in, &o, actor, r.ID, at); err != nil {
			return o, err
		}
		w.Orders = slices.Delete(w.Orders, idx, idx+1)
	}
	o.Revision++
	o.TraceID = r.ID
	w.Orders = append([]domain.Order{o}, w.Orders...)
	r.OrderID = o.ID
	label := map[string]string{"create": "报价转订单", "receive": "确认到账", "ship": "确认发货", "cancel": "取消订单"}[in.Action]
	_, q := w.quote(o.QuoteID)
	w.log(q, label, "", nil, "")
	w.attribute(actor)
	w.Logs[0].OrderID, w.Logs[0].TraceID, w.Logs[0].SourceTraceID = o.ID, r.ID, r.ParentTraceID
	return o, nil
}
