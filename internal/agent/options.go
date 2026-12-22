package agent

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

// Only compare a pair of alternative quantities for one identifiable product.
// The other products are shared, not duplicated line items in a single quote.
// Preserve the pair while ordinary Chinese product clauses are separated.
var (
	// The classifier may be omitted in “小号礼盒 100 和 200 个”.
	comparisonQty   = numberUnit.String() + "?"
	alternativeQty  = regexp.MustCompile(comparisonQty + `\s*(和|与|还是|或者?|、|/|／|对比|跟)\s*` + comparisonQty)
	commaQty        = regexp.MustCompile(comparisonQty + `\s*(,)\s*` + comparisonQty)
	compareIntent   = regexp.MustCompile("分别|两[种个]?(?:方案|档|数量|价格)|对比|比较|各报|各算|各多少|二选一|分开算|分开报|两套报价")
	comparePreamble = regexp.MustCompile(`^(?:您好|你好|麻烦|请|帮我|再|单独|另开|另|报一单|分别|算一下|报下|报价|报个价|问一下|我想问|按|看看|一下|多少钱|两档|二选一|对|好的|谢谢|吧|呢|\s)+$`)
	nonQuantity     = regexp.MustCompile(`^(?:[.％%/／]|年|月|日|点|号|周|折|天|小时|分钟|厘|毫米|公斤|cm|mm|kg|元|角|块|毛|度)`)
)

func optionHold(reason, reply string) *domain.OptionComparison {
	return &domain.OptionComparison{Question: reason, Reply: reply, Options: []domain.Quote{}}
}

func optionScopeHold() *domain.OptionComparison {
	return optionHold("请核对各方案包含的商品、规格和数量。", "方便说明一下两种方案分别要哪些商品、各多少吗？")
}

// CompareOptions returns nil for ordinary additive requests. An ambiguous
// comparison returns a clarification so the original parser cannot accidentally
// interpret one alternative as another purchase or a revision of the first.
func CompareOptions(req domain.Request) *domain.OptionComparison {
	s := normalize(req.Message)
	intent := compareIntent.MatchString(s)
	pair := alternativeQty.FindStringSubmatchIndex(s)
	if pair == nil && intent {
		pair = commaQty.FindStringSubmatchIndex(s)
	}
	if pair == nil {
		return nil
	}
	left, right := s[:pair[0]], s[pair[1]:]
	// Calendar dates and SKU fragments are not price options.
	if !intent && (strings.HasSuffix(left, "-") || nonQuantity.MatchString(strings.TrimSpace(right))) {
		return nil
	}
	group := func(i int) string {
		if pair[i*2] == -1 {
			return ""
		}
		return s[pair[2*i]:pair[2*i+1]]
	}
	first, second := positiveInt(group(1)), positiveInt(group(4))
	unitA, unitB := group(2), group(5)
	if unitA == "" && unitB == "" && !intent && !has(s, "多少钱", "报价", "什么价") {
		return nil
	}
	const mark = "\x00"
	if strings.Contains(s, mark) {
		return optionScopeHold()
	}
	parts := productClauses(strings.NewReplacer("+", "，", "＋", "，").Replace(left+mark+right), req.Products)
	if len(parts) > 20 {
		return optionScopeHold()
	}
	var variant domain.Product
	var common []domain.Item
	for _, part := range parts {
		before, after, paired := strings.Cut(part, mark)
		if paired {
			// A pair between distinct products (纸袋500个和200个礼盒)
			// belongs to the usual multi-line flow.
			a, b := matchProducts(before, req.Products), matchProducts(after, req.Products)
			if a.term != "" && b.term != "" {
				if len(a.products) == 1 && len(b.products) == 1 && a.products[0].ID == b.products[0].ID {
					return optionScopeHold()
				}
				return nil
			}
		}
		if !paired && comparePreamble.MatchString(part) {
			continue
		}
		m := matchProducts(part, req.Products)
		if len(m.products) > 1 {
			message := askSpec(m, 0)
			return optionHold(message, customerClarification(req, domain.Quote{Questions: []string{message}}))
		}
		if len(m.products) != 1 {
			return optionScopeHold()
		}
		p := m.products[0]
		if requested, _ := unavailableVariant(part, m, req.Products); requested != "" {
			return optionScopeHold()
		}
		quantityText := strings.ReplaceAll(part, m.term, " ")
		n, supplied := qtyIn(quantityText, []domain.Product{p})
		if paired {
			if supplied || len(sizeInText.FindAllString(part, -1)) > 1 {
				return optionScopeHold()
			}
			variant = p
			continue
		}
		if !supplied || n < 1 || needsConversion(quantityText, p) || itemAt(common, p.ID) >= 0 {
			return optionScopeHold()
		}
		common = append(common, optionItem(p, n, part))
	}

	// A fresh editor may send the empty shell of an earlier comparison as
	// its continuation token. Never replace an existing quote with an option.
	if q := req.Current; q != nil && (q.ID != "" || len(q.Items) > 0 || q.CustomerID != req.Customer.ID ||
		q.Note != "" || q.FollowUp != "" || q.AwaitCustomer || q.Delivery != "" ||
		(q.Title != "" && q.Title != "商品询价")) {
		return optionHold("当前有报价内容，请另开询价比较两个数量，原报价保留。", "我先核对一下两档的商品明细和价格。")
	}
	if variant.ID == "" || itemAt(common, variant.ID) >= 0 ||
		first < 1 || second < 1 || first == second || first > 1_000_000 || second > 1_000_000 ||
		strings.HasSuffix(left, "-") || strings.HasSuffix(left, ".") || nonQuantity.MatchString(strings.TrimSpace(right)) ||
		(unitA != "" && unitA != variant.Unit || unitB != "" && unitB != variant.Unit) {
		return optionScopeHold()
	}
	if !intent && !has(group(3), "或", "还是", "/", "／") && !has(s, "多少钱", "什么价", "报价", "价格", "怎么卖") {
		return optionHold("两个数量的用途不明确。", "您想比较两档价格，还是两批都需要呢？")
	}
	if has(s, "都要", "两批", "合并", "一起买", "各要", "各订", "加起来", "改成", "改为", "取消", "去掉", "不要", "加上", "追加", "再加") {
		return optionScopeHold()
	}
	if previousPrice(s) || priceRE.MatchString(s) || noteRE.MatchString(s) || extraCosts(s) != "" ||
		has(s, "昨天", "前天", "上次", "老价", "成交价", "原价", "照旧", "不变价", "折", "优惠", "预算", "元", "块钱", "运费", "审批", "交期", "发货", "到货", "联系", "转人工", "真人") {
		return optionHold("另有单价、交付或其他条件，需先核对后再比价。", "两种方案的具体条件我先核实一下，再给您准确的价格。")
	}
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	out := &domain.OptionComparison{}
	for i, n := range []int{first, second} {
		q := domain.Quote{
			CustomerID: req.Customer.ID, Version: 1, Date: req.Now.Format(time.DateOnly), Status: "draft",
			Title:     fmt.Sprintf("%s %d%s · 方案 %c", variant.Name, n, variant.Unit, 'A'+i),
			Items:     append(slices.Clone(common), optionItem(variant, n, req.Message)),
			Questions: []string{},
		}
		checkItems(req, &q)
		if len(q.Questions) > 0 {
			return optionHold("有商品的数量或阶梯价格需要核对。", "这两档的适用价格我先核实一下。")
		}
		out.Options = append(out.Options, q)
	}
	out.Reply = optionReply(out.Options)
	return out
}

func optionItem(p domain.Product, n int, evidence string) domain.Item {
	price := p.PriceFor(n)
	return domain.Item{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Unit: p.Unit, Qty: n, Price: price, Standard: price, Evidence: evidence}
}

func optionReply(options []domain.Quote) string {
	return orderedOptionReply(options, false)
}

// ChosenOptionReply uses only the selected, validated option. The comparison
// text contains both totals and must never become the new quote's reply.
func ChosenOptionReply(req domain.Request, q domain.Quote) string {
	return quoteAnswer(req, q, "new", "")
}

func orderedOptionReply(options []domain.Quote, unitFirst bool) string {
	common := options[0].Items[:len(options[0].Items)-1]
	var reply strings.Builder
	if len(common) > 0 && slices.ContainsFunc(options, func(q domain.Quote) bool { return len(q.Warnings) == 0 }) {
		var lines []string
		for _, row := range common {
			lines = append(lines, fmt.Sprintf("%d %s%s，每%s %s", row.Qty, row.Unit, customerName(row.Name), row.Unit, unitYuan(row.Price)))
		}
		reply.WriteString("两种方案都含 " + strings.Join(lines, "，") + "。")
	}
	for _, q := range options {
		row := q.Items[len(q.Items)-1]
		label := fmt.Sprintf("%d %s%s", row.Qty, row.Unit, customerName(row.Name))
		if len(q.Warnings) != 0 {
			reply.WriteString(label + "的库存和交期我再核实一下。")
			continue
		}
		if len(common) > 0 {
			label = "配 " + label
		}
		total, unit := "共 "+totalYuan(q.Total), "每"+row.Unit+" "+unitYuan(row.Price)
		if unitFirst {
			reply.WriteString(label + "，" + unit + "，" + total + "。")
		} else {
			reply.WriteString(label + total + "，" + unit + "。")
		}
	}
	return reply.String()
}
