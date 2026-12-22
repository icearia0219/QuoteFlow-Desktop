package agent

import (
	"regexp"
	"strings"

	"quoteflow/internal/domain"
)

var priceScopeRE = regexp.MustCompile("^请确认单价 ([0-9]+[.][0-9]{2}) 元适用于哪款商品。$")
var noPrinting = regexp.MustCompile("(?:先不要|不要|不用|不需要|取消|无需|先不做|先不加)(?:再)?(?:印刷|印字|印上|印|烫金|加印|定制|logo)")

// An unnamed price may refer to a unique quoted product or an explicit group.
// Do not turn a single negotiating request into a bundle-wide discount.
func applyPriceTerm(r *plan, catalog []domain.Product, s, source string, old bool, date string, price int64) {
	size := sizeInText.FindString(s)
	targets := map[string]int{}
	for i, c := range r.Changes {
		if c.Action == "remove" {
			delete(targets, c.SKU)
			continue
		}
		if size != "" {
			p, ok := bySKU(catalog, c.SKU)
			if !ok || sizeInText.FindString(p.Name) != size {
				continue
			}
		}
		targets[c.SKU] = i
	}
	if len(targets) == 0 || len(targets) > 1 && !old && !has(s, "都按", "全按", "全部", "统一", "每款", "每种", "一样") {
		question := "请确认要调整哪一项商品。"
		if price > 0 {
			question = "请确认单价 " + unitYuan(price) + "适用于哪款商品。"
		}
		r.Questions = addUnique(r.Questions, question)
		return
	}
	for _, i := range targets {
		row := &r.Changes[i]
		row.Previous, row.PriceDate, row.Price = old, date, price
		row.catalogPrice = useCatalog.MatchString(s)
		row.Source += "，" + source
	}
}

// Bind a short clarification only to a unique line already on the quote.
func clarifiedPrice(s string, m *match, current *domain.Quote, pending []string, catalog []domain.Product) int64 {
	for i, q := range pending {
		if !priceScopeRE.MatchString(q) {
			continue
		}
		size := sizeInText.FindString(s)
		if m.term == "" && size != "" {
			for _, item := range current.Items {
				if p, ok := bySKU(catalog, item.SKU); ok && sizeInText.FindString(p.Name) == size {
					m.products = append(m.products, p)
				}
			}
		}
		if len(m.products) != 1 || itemAt(current.Items, m.products[0].ID) < 0 || strings.ContainsAny(s, "?？") {
			return 0
		}
		m.term = m.products[0].Name
		pending[i] = ""
		return offeredPrice(q)
	}
	return 0
}
