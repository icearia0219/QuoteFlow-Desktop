package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

func validateProduct(p *domain.Product) error {
	p.Name = strings.TrimSpace(p.Name)
	p.SKU = strings.ToUpper(strings.TrimSpace(p.SKU))
	p.Unit = strings.TrimSpace(p.Unit)
	if p.Name == "" || p.SKU == "" || p.Unit == "" || len(p.Name) > 300 || len(p.SKU) > 80 || len(p.Unit) > 30 || p.Stock < 0 || p.Stock > 1e6 || p.LeadDays < 0 || p.LeadDays > 3650 || len(p.Tiers) == 0 || p.Tiers[0].Min != 1 {
		return errors.New("请核对商品名称、编码、单位、库存、交期和起订量")
	}
	if p.Aliases == nil {
		p.Aliases = []string{}
	}
	last := 0
	for _, t := range p.Tiers {
		if t.Min <= last || t.Min > 1e6 || t.Price <= 0 || t.Price > 1e8 {
			return errors.New("起订量应递增，单价应在 0.01 到 100 万元之间")
		}
		last = t.Min
	}
	return nil
}
func (w *Workspace) putProduct(p domain.Product, importing bool) error {
	if err := validateProduct(&p); err != nil {
		return err
	}
	for i, old := range w.Products {
		if strings.EqualFold(old.SKU, p.SKU) {
			if !importing && p.ID != old.ID {
				return errors.New("商品编码已存在")
			}
			// Reservations belong to orders. Neither an editor nor a catalog
			// import can overwrite them or change their unit of measure.
			p.Reserved = old.Reserved
			if p.Stock < p.Reserved || (p.Reserved > 0 && p.Unit != old.Unit) {
				return fmt.Errorf("%s 已预占 %d%s，库存不能低于预占量，预占期间不能更换单位", old.SKU, old.Reserved, old.Unit)
			}
			p.ID = old.ID
			w.Products[i] = p
			return nil
		}
	}
	if !importing && p.ID != "" {
		return errors.New("请勿更改已有商品编码")
	}
	p.ID = id("p")
	p.Reserved = 0
	w.Products = append([]domain.Product{p}, w.Products...)
	return nil
}

func validDate(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse(ymd, s)
	return err == nil
}
func checkQuote(w *Workspace, q *domain.Quote) error {
	if _, ok := w.customer(q.CustomerID); !ok {
		return errors.New("请选择客户")
	}
	if !validDate(q.FollowUp) || !validDate(q.Delivery) {
		return errors.New("日期无效")
	}
	q.Title = strings.TrimSpace(q.Title)
	q.Issuer = strings.TrimSpace(q.Issuer)
	q.Terms = strings.TrimSpace(q.Terms)
	if len([]rune(q.Issuer)) > 32 || len([]rune(q.Terms)) > 100 {
		return errors.New("报价方或报价说明过长")
	}
	if q.Title == "" || len(q.Title) > 300 {
		return errors.New("请填写简短的报价名称")
	}
	if len(q.Items) > 100 {
		return errors.New("单份报价最多 100 项")
	}
	if q.Items == nil {
		q.Items = []domain.Item{}
	}
	if q.Questions == nil {
		q.Questions = []string{}
	}
	q.Total = 0
	q.Warnings = []string{}
	for _, word := range []string{"logo", "印字", "烫金", "覆膜", "加印", "印刷", "定制"} {
		if strings.Contains(strings.ToLower(q.Note), word) {
			q.Warnings = append(q.Warnings, "有定制要求，请核实加工费是否已经计入单价。")
			break
		}
	}
	ids := map[string]bool{}
	for i, it := range q.Items {
		p, ok := w.product(it.ProductID)
		if !ok || it.Qty < 1 || it.Qty > 1e6 || it.Price < 1 || it.Price > 1e8 || ids[it.ProductID] {
			return errors.New("请检查商品、数量及单价，同款商品请合并数量")
		}
		ids[it.ProductID] = true
		standard := p.PriceFor(it.Qty)
		if it.Standard != standard || it.SKU != p.SKU || it.Name != p.Name || it.Unit != p.Unit {
			return fmt.Errorf("%s 的商品信息或阶梯价已变化，请重新选品核价", p.SKU)
		}
		if it.Price < standard {
			q.Warnings = append(q.Warnings, fmt.Sprintf("%s 低于阶梯价，差额 ¥%.2f", p.Name, float64((standard-it.Price)*int64(it.Qty))/100))
		}
		if it.Qty > p.Available() {
			// Pending approvals compare warning text, including pre-order workspaces.
			stock := "库存"
			if p.Reserved > 0 {
				stock = "可用库存"
			}
			q.Warnings = append(q.Warnings, fmt.Sprintf("%s %s仅 %d%s，请核实补货", p.Name, stock, p.Available(), p.Unit))
		}
		if q.Delivery != "" && q.Delivery < day(p.LeadDays) {
			q.Warnings = append(q.Warnings, p.Name+" 交期可能不足")
		}
		q.Items[i].Standard = standard
		q.Total += it.Price * int64(it.Qty)
		if q.Total > 9_000_000_000_000_000 {
			return errors.New("总额过高，请拆分报价单")
		}
	}
	return nil
}

type Change struct {
	SourceTraceID string       `json:"sourceTraceId,omitempty"`
	Action        string       `json:"action"`
	Quote         domain.Quote `json:"quote"`
	Acknowledge   bool         `json:"acknowledge"`
	Message       string       `json:"message"`
}

// Both the agenda and the command handler evaluate the same persisted
// authorship. A one-member team never implicitly becomes a personal account.
func (w *Workspace) mayReview(q domain.Quote, actor Member) bool {
	if actor.ID == "" {
		return false
	}
	if w.Demo {
		return actor.Role == "demo"
	}
	if actor.Personal {
		return actor.Role == "admin" && actor.ID == q.AuthorID && actor.ID == q.SubmittedBy
	}
	return (actor.Role == "admin" || actor.Role == "reviewer") && actor.ID != q.AuthorID && actor.ID != q.SubmittedBy
}

func (w *Workspace) changeAs(in Change, actor Member) (domain.Quote, error) {
	key := in.Quote.ID
	idx, prior := w.quote(key)
	// Quote numbers are local to a team. Bind even a status-only operation
	// to the customer and version the user actually reviewed.
	if key != "" && (idx < 0 || prior.CustomerID != in.Quote.CustomerID || prior.Version != in.Quote.Version || prior.Revision != in.Quote.Revision) {
		return prior, stale
	}
	if key == "" && in.Action != "save" {
		return prior, errors.New("请先保存报价")
	}
	if key != "" && w.orderForQuote(key) != nil {
		return prior, errors.New("该报价已转订单，不能再修改或结单")
	}
	if prior.Status == "won" || prior.Status == "lost" {
		return prior, errors.New("该商机已结单")
	}
	if actor.ID == "" || w.Demo != (actor.Role == "demo") {
		return prior, denied
	}
	if actor.Personal && (in.Action == "submit" || in.Action == "approve") {
		return prior, denied
	}
	if in.Action == "confirm" && (w.Demo || !actor.Personal || actor.Role != "admin" || prior.AuthorID != actor.ID ||
		prior.Status == "pending" && prior.SubmittedBy != actor.ID) {
		return prior, denied
	}
	if !w.Demo && (in.Action == "approve" || in.Action == "reject") {
		if !w.mayReview(prior, actor) {
			return prior, denied
		}
		if in.Action == "approve" && (prior.AuthorID == "" || prior.SubmittedBy == "") {
			return prior, errors.New("该版本缺少制单或提交记录，请退回后重新保存并提交")
		}
	}
	q := prior
	bad := errors.New("当前阶段不允许此操作")
	label := ""
	switch in.Action {
	case "save":
		q = in.Quote
		q.AuthorID, q.AuthorName = actor.ID, actor.Name
		q.SubmittedBy, q.SubmitterName = "", ""
		q.ReviewedBy, q.ReviewerName = "", ""
		if err := checkQuote(w, &q); err != nil {
			return prior, err
		}
		if idx < 0 {
			max := 1000
			for _, old := range w.Quotes {
				v, _ := strconv.Atoi(strings.TrimPrefix(old.ID, "QT-"))
				if v > max {
					max = v
				}
			}
			q.ID = fmt.Sprintf("QT-%04d", max+1)
			label = "创建报价"
		} else {
			w.History = append([]domain.Quote{prior}, w.History...)
			label = "修订报价"
		}
		cust, _ := w.customer(q.CustomerID)
		q.ClientName, q.ClientContact = cust.Name, cust.Contact
		q.Date = day(0)
		q.SentAt = ""
		q.Status = "draft"
		q.Version = prior.Version + 1
	case "submit", "approve", "confirm":
		if (in.Action == "submit" && q.Status != "draft") || (in.Action == "approve" && q.Status != "pending") ||
			(in.Action == "confirm" && q.Status != "draft" && q.Status != "pending") {
			return q, bad
		}
		if len(q.Items) == 0 || len(q.Questions) > 0 {
			return q, errors.New("请先补齐商品明细并处理待确认事项")
		}
		if err := checkQuote(w, &q); err != nil {
			return prior, err
		}
		customer, _ := w.customer(q.CustomerID)
		if in.Action == "confirm" && prior.Total != q.Total {
			return prior, errors.New("报价合计与商品明细不一致，请重新核价并保存")
		}
		if q.ClientName != "" && (customer.Name != q.ClientName || customer.Contact != q.ClientContact) {
			return prior, errors.New("客户资料已变化，请编辑并重新保存此单")
		}
		q.ClientName, q.ClientContact = customer.Name, customer.Contact
		if in.Action == "approve" || in.Action == "confirm" {
			if !slices.Equal(prior.Warnings, q.Warnings) {
				if in.Action == "confirm" {
					return prior, errors.New("风险提示已变化，请编辑并重新保存报价后再确认")
				}
				return prior, errors.New("风险提示已变化，请退回草稿后重新提交")
			}
			if len(q.Warnings) > 0 && !in.Acknowledge {
				return prior, errors.New("请逐项核对并确认风险")
			}
			q.Status = "approved"
			if in.Action == "confirm" {
				q.SubmittedBy, q.SubmitterName = "", ""
				q.ReviewedBy, q.ReviewerName = "", ""
				label = "本人确认报价"
			} else {
				q.ReviewedBy, q.ReviewerName = actor.ID, actor.Name
				label = "审核通过"
			}
		} else {
			q.SubmittedBy, q.SubmitterName = actor.ID, actor.Name
			q.ReviewedBy, q.ReviewerName = "", ""
			q.Status = "pending"
			label = "提交审核"
		}
	case "reject":
		if q.Status != "pending" {
			return q, bad
		}
		q.Status = "draft"
		q.ReviewedBy, q.ReviewerName = actor.ID, actor.Name
		label = "退回草稿"
		if actor.Personal {
			q.SubmittedBy, q.SubmitterName = "", ""
			q.ReviewedBy, q.ReviewerName = "", ""
			label = "本人退回草稿"
		}
	case "sent":
		if q.Status != "approved" {
			return q, bad
		}
		q.Status = "sent"
		q.SentAt = now().Format(time.RFC3339)
		label = "标记已发送"
		if q.FollowUp == "" && !q.AwaitCustomer {
			q.FollowUp = day(3)
		}
	case "won", "lost":
		if in.Action == "won" && q.Status != "sent" {
			return q, bad
		}
		q.Status = in.Action
		q.FollowUp = ""
		label = "标记未成交"
		if q.Status == "won" {
			label = "标记已成交"
		}
	case "followup":
		if !validDate(in.Quote.FollowUp) {
			return q, errors.New("日期无效")
		}
		q.FollowUp = in.Quote.FollowUp
		q.AwaitCustomer = in.Quote.AwaitCustomer
		label = "调整跟进"
		if q.AwaitCustomer {
			label = "等待客户联系"
			if q.FollowUp == "" {
				label = "暂停主动联系"
			}
		} else if q.FollowUp == "" {
			label = "完成跟进"
		}
	default:
		return q, bad
	}
	q.Revision = prior.Revision + 1
	if idx >= 0 {
		w.Quotes = append(w.Quotes[:idx], w.Quotes[idx+1:]...)
	}
	w.Quotes = append([]domain.Quote{q}, w.Quotes...)
	w.log(q, label, strings.TrimSpace(in.Message), nil, "")
	w.attribute(actor)
	return q, nil
}
