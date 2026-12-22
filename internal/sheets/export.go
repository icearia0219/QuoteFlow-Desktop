package sheets

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"quoteflow/internal/domain"
)

// Catalog also serves as the import template when there are no products.
func Catalog(products []domain.Product) ([]byte, error) {
	b := newBook("商品目录", 20, 32, 10, 16, 40, 14, 14, 42)
	labels := make([]string, len(catalogFields))
	for i, c := range catalogFields {
		labels[i] = c.labels[0]
	}
	styles := b.cells("TLCPLQQL")
	b.check(b.file.SetColStyle(b.sheet, "A", styles[0][0]))
	b.header(1, labels...)
	for i, p := range products {
		sorted := append([]domain.Tier(nil), p.Tiers...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Min < sorted[j].Min })
		if len(sorted) == 0 || sorted[0].Min != 1 {
			b.file.Close()
			return nil, fmt.Errorf("商品 %s 缺少基础单价", p.SKU)
		}
		extra := make([]string, 0, len(sorted)-1)
		for _, t := range sorted[1:] {
			extra = append(extra, fmt.Sprintf("%d:%s", t.Min, fen(t.Price)))
		}
		b.row(i+2, 25, styles[i%2], p.SKU, p.Name, p.Unit, fen(sorted[0].Price), strings.Join(extra, ";"), p.Stock, p.LeadDays, strings.Join(p.Aliases, ", "))
	}
	return b.finish()
}

func InquiryTemplate() ([]byte, error) {
	b := newBook("客户询价", 34, 14, 12, 48)
	styles := b.cells("TQCL")
	b.check(b.file.SetColStyle(b.sheet, "A", styles[0][0]))
	b.header(1, "商品名称或SKU", "数量", "单位", "备注")
	b.row(2, 25, styles[0], "牛皮纸袋", 500, "个", "印黑色 Logo")
	b.row(3, 25, styles[1], "白色礼品盒", 200, "个", "大号")
	return b.finish()
}

// Export produces a snapshot of the offered prices. Standard prices, source
// messages, internal follow-ups, notes and customer metadata stay out.
func Export(q domain.Quote, customer domain.Customer) ([]byte, error) {
	if len(q.Items) == 0 {
		return nil, errors.New("报价单没有商品明细")
	}
	var total int64
	for _, item := range q.Items {
		if item.Qty < 1 || item.Qty > 1000000 || item.Price < 1 || item.Price > 100000000 {
			return nil, errors.New("商品数量或单价超出范围，无法导出")
		}
		total += int64(item.Qty) * item.Price
	}
	if q.Total != 0 && total != q.Total {
		return nil, errors.New("报价合计与商品明细不一致，请重新核对")
	}
	b := newBook("报价单", 8, 17, 34, 12, 10, 17, 22)
	brand := b.style(ink, white, 16, true, "left", "")
	version := b.style(accent, white, 12, true, "center", "")
	label := b.style(tint, muted, 10, false, "center", "")
	value := b.style(white, body, 11, false, "left", "")
	heading := b.style(white, ink, 16, true, "left", "")
	summary := b.style(pale, accent, 12, true, "right", "")
	amount := b.style(pale, accent, 14, true, "right", currency)
	terms := b.style(white, muted, 10, false, "left", "")
	for i, h := range []float64{42, 38, 29, 29, 29, 12} {
		b.check(b.file.SetRowHeight(b.sheet, i+1, h))
	}
	issuer := q.Issuer
	if issuer == "" {
		issuer = "QuoteFlow"
	}
	if q.ClientName != "" {
		customer.Name = q.ClientName
		customer.Contact = q.ClientContact
	}
	b.put("A1", "E1", issuer+"    /    销售报价单", brand)
	stamp := fmt.Sprintf("报价版本   V%d", q.Version)
	if q.Status == "draft" || q.Status == "pending" {
		stamp = fmt.Sprintf("草稿   V%d   ·   待审核", q.Version)
	}
	b.put("F1", "G1", stamp, version)
	b.put("A2", "G2", q.Title, heading)
	b.put("A3", "B3", "客户名称", label)
	b.put("C3", "D3", customer.Name, value)
	b.put("E3", "F3", "报价单号", label)
	b.put("G3", "", q.ID, value)
	b.put("A4", "B4", "客户联系人", label)
	b.put("C4", "D4", customer.Contact, value)
	b.put("E4", "F4", "报价日期", label)
	b.put("G4", "", q.Date, value)
	b.put("A5", "B5", "计价币种", label)
	b.put("C5", "D5", "人民币（CNY）", value)
	b.put("E5", "F5", "预计交付", label)
	delivery := q.Delivery
	if delivery == "" {
		delivery = "待确认"
	}
	b.put("G5", "", delivery, value)
	b.header(7, "序号", "商品编码", "商品名称与规格", "数量", "单位", "报价单价（元）", "小计（元）")
	styles := b.cells("CTLQCPP")
	for i, item := range q.Items {
		b.row(i+8, 29, styles[i%2], i+1, item.SKU, item.Name, item.Qty, item.Unit, fen(item.Price), fen(int64(item.Qty)*item.Price))
	}
	n := len(q.Items) + 8
	b.check(b.file.SetRowHeight(b.sheet, n, 38))
	b.put(fmt.Sprintf("A%d", n), fmt.Sprintf("F%d", n), "报价合计（CNY）", summary)
	b.put(fmt.Sprintf("G%d", n), "", fen(total), amount)
	b.check(b.file.SetRowHeight(b.sheet, n+2, 28))
	public := q.Terms
	if public == "" {
		public = "请核对商品、数量与交期，确认时请注明报价单号及版本。"
	}
	b.check(b.file.SetRowHeight(b.sheet, n+2, 52))
	b.put(fmt.Sprintf("A%d", n+2), fmt.Sprintf("G%d", n+2), "报价说明    "+public, terms)
	return b.finish()
}
