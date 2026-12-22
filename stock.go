package main

import (
	"encoding/json"
	"errors"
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
)

// Team-private history, chronological per product. The catalog remains the
// source of truth for physical stock and reservations. Only the current safety
// level is read from the last movement. /state does not carry the full ledger.
type stockLedger map[string][]stockMovement

type stockBalance struct {
	Unit     string `json:"unit"`
	Stock    int    `json:"stock"`
	Reserved int    `json:"reserved"`
	Safety   int    `json:"safety"`
}

type stockMovement struct {
	Action    string       `json:"action"`
	Before    stockBalance `json:"before"`
	After     stockBalance `json:"after"`
	At        string       `json:"at"`
	ActorID   string       `json:"actorId"`
	ActorName string       `json:"actorName"`
	TraceID   string       `json:"traceId"`
	Reason    string       `json:"reason"`
	Reference string       `json:"reference,omitempty"`
	OrderID   string       `json:"orderId,omitempty"`
}

type stockRow struct {
	stockBalance
	ID        string `json:"id"`
	SKU       string `json:"sku"`
	Name      string `json:"name"`
	Revision  int    `json:"revision"`
	Available int    `json:"available"`
	Shortfall int    `json:"shortfall"`
}

type stockHold struct {
	OrderID string `json:"orderId"`
	Qty     int    `json:"qty"`
}

type stockPage struct {
	Holds []stockHold     `json:"holds"`
	Row   stockRow        `json:"row"`
	Items []stockMovement `json:"items"`
	Page  int             `json:"page"`
	Pages int             `json:"pages"`
	Total int             `json:"total"`
}

func (w *Workspace) stockRow(p domain.Product) stockRow {
	history := w.stock[p.ID]
	balance := stockBalance{Unit: p.Unit, Stock: p.Stock, Reserved: p.Reserved}
	if n := len(history); n > 0 && history[n-1].After.Unit == p.Unit {
		balance.Safety = history[n-1].After.Safety
	}
	return stockRow{stockBalance: balance, ID: p.ID, SKU: p.SKU, Name: p.Name, Revision: len(history) + 1, Available: p.Available(), Shortfall: max(0, balance.Safety-p.Available())}
}

func (w *Workspace) appendStock(productID string, movement stockMovement) {
	if w.stock == nil {
		w.stock = make(stockLedger)
	}
	w.stock[productID] = append(w.stock[productID], movement)
}

// Capture only operations that can move stock outside the stock desk. The
// callback runs on the same private snapshot after all lines have passed
// validation and before the atomic workspace commit. A failed order, preview
// or rolled-back import cannot leave a phantom movement.
func watchStock(c *gin.Context, w *Workspace) func() {
	path := c.FullPath()
	if c.Request.Method != http.MethodPost || (path != "/api/products" && path != "/api/catalog.xlsx" && path != "/api/orders") {
		return func() {}
	}
	before := make(map[string]stockBalance, len(w.Products))
	for _, p := range w.Products {
		before[p.ID] = w.stockRow(p).stockBalance
	}
	return func() {
		actor, r := scope(c).actor, record(c)
		change := stockMovement{At: now().Format(time.RFC3339), ActorID: actor.ID, ActorName: actor.Name, TraceID: r.ID, OrderID: r.OrderID}
		switch path {
		case "/api/products":
			change.Action, change.Reason = "catalog", "商品中心维护库存"
		case "/api/catalog.xlsx":
			change.Action, change.Reason = "import", "商品表导入"
		case "/api/orders":
			switch r.Action {
			case "create":
				change.Action, change.Reason = "reserve", "转为订单，预占库存"
			case "ship":
				change.Action, change.Reason = "ship", "整单发货，扣减在库并释放预占"
			case "cancel":
				change.Action, change.Reason = "release", "订单取消，释放预占"
			default:
				return
			}
		}
		for _, p := range w.Products {
			prior, existed := before[p.ID]
			next := w.stockRow(p).stockBalance
			if existed && prior == next {
				continue
			}
			movement := change
			if !existed {
				prior.Unit = p.Unit
				movement.Reason += "，新建商品"
			} else if prior.Unit != next.Unit {
				movement.Reason += "，更换单位后重置安全库存"
			}
			movement.Before, movement.After = prior, next
			w.appendStock(p.ID, movement)
		}
	}
}

type stockCommand struct {
	Action    string `json:"action"`
	ProductID string `json:"productId"`
	Revision  int    `json:"revision"`
	Quantity  *int   `json:"quantity"`
	Reference string `json:"reference,omitempty"`
	Reason    string `json:"reason"`
}

func (w *Workspace) changeStock(in stockCommand, actor Member, traceID string) (stockMovement, error) {
	var m stockMovement
	if actor.ID == "" || actor.TeamID == "" || w.Demo != (actor.Role == "demo") {
		return m, denied
	}
	idx := slices.IndexFunc(w.Products, func(p domain.Product) bool { return p.ID == in.ProductID })
	if idx < 0 {
		return m, stale
	}
	product := &w.Products[idx]
	row := w.stockRow(*product)
	if in.Revision != row.Revision {
		return m, stale
	}
	if in.Quantity == nil || *in.Quantity < 0 || *in.Quantity > 1_000_000 {
		return m, errors.New("数量须为 0 到 1,000,000 的整数")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 120 || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return m, errors.New("请填写不超过 120 字的单行原因")
	}
	ref := strings.TrimSpace(in.Reference)
	if in.Action != "restock" && ref != "" {
		return m, errors.New("只有采购入库需要填写入库单号")
	}
	qty := *in.Quantity
	after := row.stockBalance
	switch in.Action {
	case "restock":
		if qty == 0 || qty > 1_000_000-row.Stock {
			return m, errors.New("入库数量须大于零，入库后在库量不能超过 1,000,000")
		}
		if ref == "" || utf8.RuneCountInString(ref) > 80 || strings.IndexFunc(ref, unicode.IsControl) >= 0 {
			return m, errors.New("请填写不超过 80 字的入库单号")
		}
		for _, old := range w.stock[product.ID] {
			if old.Action == "restock" && strings.EqualFold(old.Reference, ref) {
				return m, errors.New("此商品已登记该入库单号，请核对流水")
			}
		}
		after.Stock += qty
	case "count":
		if qty < row.Reserved {
			return m, errors.New("实盘数量低于预占量，请先核对未发货订单")
		}
		after.Stock = qty
	case "threshold":
		if qty == row.Safety {
			return m, errors.New("安全库存没有变化")
		}
		after.Safety = qty
	default:
		return m, errors.New("无效的库存操作")
	}
	m = stockMovement{Action: in.Action, Before: row.stockBalance, After: after, At: now().Format(time.RFC3339), ActorID: actor.ID, ActorName: actor.Name, TraceID: traceID, Reason: reason, Reference: ref}
	product.Stock = after.Stock
	w.appendStock(product.ID, m)
	return m, nil
}

func mountStock(api *gin.RouterGroup) {
	api.GET("/stock", func(c *gin.Context) {
		w, err := readWorkspace(c, scope(c).store)
		if err != nil {
			fail(c, errors.New("库存暂时不可读，请刷新重试"))
			return
		}
		rows := make([]stockRow, 0, len(w.Products))
		for _, p := range w.Products {
			rows = append(rows, w.stockRow(p))
		}
		c.JSON(http.StatusOK, rows)
	})
	api.GET("/stock/:id", func(c *gin.Context) {
		w, err := readWorkspace(c, scope(c).store)
		if err != nil {
			fail(c, errors.New("库存暂时不可读，请刷新重试"))
			return
		}
		p, ok := w.product(c.Param("id"))
		if !ok {
			fail(c, errors.New("找不到该商品，请返回库存列表"))
			return
		}
		page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
		if err != nil || page < 1 {
			fail(c, errors.New("无效的流水页码"))
			return
		}
		holds := []stockHold{}
		for _, order := range w.Orders {
			if order.Status != "reserved" {
				continue
			}
			for _, item := range order.Items {
				if item.ProductID == p.ID {
					holds = append(holds, stockHold{OrderID: order.ID, Qty: item.Qty})
				}
			}
		}
		rows := w.stock[p.ID]
		const size = 12
		pages := max(1, (len(rows)+size-1)/size)
		page = min(page, pages)
		end := len(rows) - (page-1)*size
		items := append([]stockMovement{}, rows[max(0, end-size):end]...)
		slices.Reverse(items)
		c.JSON(http.StatusOK, stockPage{Holds: holds, Row: w.stockRow(p), Items: items, Total: len(rows), Pages: pages, Page: page})
	})
	api.POST("/stock", func(c *gin.Context) {
		var in stockCommand
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		dec.DisallowUnknownFields()
		if c.ContentType() != "application/json" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			fail(c, errors.New("请检查库存字段和数量，数量须为整数"))
			return
		}
		switch in.Action {
		case "restock", "count", "threshold":
			record(c).Action = in.Action
		default:
			fail(c, errors.New("无效的库存操作"))
			return
		}
		who := scope(c)
		var out stockMovement
		err := writeWorkspace(c, who.store, func(w *Workspace) error {
			var err error
			out, err = w.changeStock(in, who.actor, record(c).ID)
			if err == nil {
				record(c).ItemCount = 1
			}
			return err
		})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, out)
	})
}
