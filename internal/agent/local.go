package agent

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

type change struct {
	SKU          string `json:"sku"`
	Action       string `json:"action"`
	Qty          int    `json:"qty"`
	Source       string `json:"evidence"`
	Price        int64  `json:"unit_price_fen,omitempty"`
	Previous     bool   `json:"previous_price,omitempty"`
	PriceDate    string `json:"-"` // trusted, derived from the customer message
	catalogPrice bool   // expressly declined historical prices
	replaces     string // source SKU of a validated size change
}

type plan struct {
	Changes               []change
	Keep                  []string
	Questions             []string
	Notes                 []string
	Delivery, FollowUp    string
	Simulate, ClearFollow bool
	CustomerLed           bool
}

var (
	numberUnit   = regexp.MustCompile("(" + digits + ")\\s*(个|件|只|套|包|张|条|本|米|片|块|卷|箱|枚|袋|双|台|把|批|瓶|根|幅|支|斤|份|对|盒|打|册|顶|款|组|pcs?|sets?|kg)")
	quantityOnly = regexp.MustCompile("^(?:那就|那|就|还是|请|麻烦)?(?:先)?(?:来|做|要|订|定|改)?\\s*" + digits + "(?:\\s*(?:个|件|只|套|张|箱|包|台|pcs?))?(?:吧|即可|就行|就好)?$")
	bareNumber   = regexp.MustCompile("(?:^|给我做|给我|改成|改为|改到|改|加到|减到|数量|要|做|订|来|[\\s:：×*x])\\s*(" + digits + ")(?:$|\\s|吧|[（(])")

	rangeRE      = regexp.MustCompile(digits + `\s*(?:到|至|~|～|或|-)\s*` + digits + `\s*(?:个|件|只|套|包|张|箱|份|盒)`)
	unitInquiry  = regexp.MustCompile(`(?:多少钱|什么价|怎么卖)\s*(?:一|1)(?:个|件|张|只|套|盒)|(?:^|[^0-9零〇一二两三四五六七八九十百千万])(?:一|1)(?:个|件|张|只|套|盒)\s*(?:多少钱|怎么卖)`)
	rejectedQty  = regexp.MustCompile(`不是\s*` + numberUnit.String() + `$`)
	correctedQty = regexp.MustCompile(`^(?:应该|其实)?(?:是|要|改成)\s*` + numberUnit.String())
	addUnits     = regexp.MustCompile(`(?:加|再来|再多|多加)(?:给我|做|来)?\s*` + digits)
	lessUnits    = regexp.MustCompile(`(?:减|(?:^|[^至最不多])少)(?:要|做)?\s*` + digits)
	keepUnits    = regexp.MustCompile(`(?:不要|别|不用|无需|不必)(?:再)?(?:加|增加|追加|减少|减掉|减|改成|改为|改到)\s*` + digits)
	useCatalog   = regexp.MustCompile(`(?:别|不要|不用|无需|不再)(?:再)?(?:按|按照|用|沿用|照)(?:昨天|昨日|前天|上次|原来|之前)|(?:按|用)(?:现在|今天|最新)的?(?:价格|价|单价|报)`)
	separators   = regexp.MustCompile("[，,。;；!！?？、\\r\\n]+|以及|还有|另外|和")
	questionRE   = regexp.MustCompile("^请(确认|补充)「(.+?)」的(规格|数量)(?:（([0-9]+) [^）]+）)?")
	noteRE       = regexp.MustCompile("logo|定制|印刷|印字|烫金|覆膜|加印|印上|彩印|黑白|[0-9]+\\s*(?:g|克|mm|cm|厘米|毫米|[×x*][0-9]+)")
)

func addUnique(a []string, s string) []string {
	if s != "" && !slices.Contains(a, s) {
		return append(a, s)
	}
	return a
}

func requestedPriceDate(s string, now time.Time) string {
	// A date from a delivery or follow-up clause is never a price instruction.
	if useCatalog.MatchString(s) || has(s, "昨天问过价", "昨日问过价") || !has(s, "价", "按昨天", "按昨日", "按昨儿", "按前天", "照昨天", "和昨天一样", "跟昨天一样") && !priceRE.MatchString(s) {
		return ""
	}
	switch {
	case has(s, "昨天", "昨日", "昨儿"):
		return now.AddDate(0, 0, -1).Format(time.DateOnly)
	case has(s, "前天", "前日"):
		return now.AddDate(0, 0, -2).Format(time.DateOnly)
	}
	return ""
}

func previousPrice(s string) bool {
	return has(s, "原价", "上次价", "之前的价", "原来的价", "原单价", "之前价格", "之前单价", "价格不变", "单价不变", "价格照旧", "单价照旧", "不改价", "原来价格", "老价格", "老价") ||
		(has(s, "价格", "单价", "价钱", "价按") && has(s, "昨天", "之前", "上次", "不变", "原来", "原先", "原报价", "前面"))
}

// Parse yuan, jiao and fen as integers. Removing the same expression in qtyIn
// prevents the currency word 块 from being counted as a product unit.
const priceDigit = "[0-9零〇一二两三四五六七八九]"

// Normalize “1块8一个” before extracting both the amount and quantity.
var trailingPrice = regexp.MustCompile(`((?:[0-9]+(?:[.][0-9]+)?|[一二两三四五六七八九十]+)(?:元|块)(?:` + priceDigit + `{1,2})?)\s*(?:一|1)([个件张只套份盒])`)

func unitPriceText(s string) string { return trailingPrice.ReplaceAllString(s, "每$2$1") }

var priceRE = regexp.MustCompile(
	`(?:单价|价格|每(?:个|件|张|只|套|份|盒)|按|报价按|¥|￥)\s*(?:改为|改成|降到|能不能算|能算|按昨天的|按前天的|是|给我|:|：)?\s*` +
		`([0-9]+|[零〇一二两三四五六七八九十百千万]+)(?:[.]([0-9]+))?\s*` +
		`(?:(?:元|块)(?:\s*(` + priceDigit + `+)(?:([角毛分])(?:\s*(` + priceDigit + `+)分?)?)?)?|$)`)

func offeredPrice(s string) int64 {
	m := priceRE.FindStringSubmatch(unitPriceText(s))
	if m == nil {
		return 0
	}
	yuan := positiveInt(m[1])
	if m[1] == "零" || m[1] == "〇" {
		yuan = 0
	}
	if yuan < 0 || int64(yuan) > maxUnitPrice/100 {
		return -1
	}
	fraction := m[2]
	if m[3] != "" {
		if fraction != "" {
			return -1
		}
		main, unit, tail := m[3], m[4], m[5]
		if unit == "分" && tail != "" || (unit == "角" || unit == "毛") && (len([]rune(main)) != 1 || len([]rune(tail)) > 1) {
			return -1
		}
		fraction = strings.Map(func(r rune) rune {
			switch r {
			case '两':
				return '2'
			case '〇':
				return '0'
			}
			if idx := strings.IndexRune("零一二三四五六七八九", r); idx >= 0 {
				return '0' + rune(idx/3)
			}
			return r
		}, main+tail)
		if unit == "分" && len(fraction) == 1 {
			fraction = "0" + fraction
		}
	}
	if len(fraction) > 2 {
		return -1
	}
	cents, err := strconv.ParseInt((fraction + "00")[:2], 10, 64)
	price := int64(yuan)*100 + cents
	if err != nil || price <= 0 || price > maxUnitPrice {
		return -1
	}
	return price
}

// A quantity must not be inferred from a size, a product number, a price or a delivery date.
func qtyIn(s string, products []domain.Product) (int, bool) {
	s = priceRE.ReplaceAllString(unitPriceText(s), " ")
	if !has(s, "要一个", "来一个", "买一个", "订一个", "做一个", "只要1个") {
		// “多少钱一个” describes a unit price, not an order for one.
		s = unitInquiry.ReplaceAllString(s, " ")
	}
	if rangeRE.MatchString(s) {
		return -1, true
	}
	found := numberUnit.FindAllStringSubmatchIndex(s, -1)
	if len(found) == 0 {
		for _, p := range products {
			if strings.TrimSpace(p.Unit) == "" {
				continue
			}
			re := regexp.MustCompile("(" + digits + ")\\s*" + regexp.QuoteMeta(normalize(p.Unit)))
			if found = re.FindAllStringSubmatchIndex(s, -1); len(found) > 0 {
				break
			}
		}
	}
	if len(found) == 0 {
		found = bareNumber.FindAllStringSubmatchIndex(s, -1)
	}
	if len(found) == 0 {
		return 0, false
	}
	if len(found) > 1 {
		return -1, true
	}
	idx := found[0]
	if idx[2] > 0 && has(s[idx[2]-1:idx[2]], ".", "-") {
		return -1, true
	}
	n := positiveInt(s[idx[2]:idx[3]])
	if n <= 0 || n > 1_000_000 {
		return -1, true
	}
	return n, true
}

var pauseContact = regexp.MustCompile("(?:不用|不要|不必|无需|别|不再|先不|暂不|暂停|取消|请勿)(?:再|主动|给我|继续|来|一直|频繁|\\s)*(?:联系|跟进|回复|回访|提醒|催|找我|打扰|发消息|打电话|打给我|发微信|发短信)")
var messageDispatch = regexp.MustCompile(`发(?:微信|短信|信息|消息|邮件|报价|文件|图片)`)
var pauseShipping = regexp.MustCompile(`(?:不要|别|不用|不必|先不|暂停|暂缓|取消)(?:再|给我|安排|马上|现在)*(?:发货|出货|出库|送货|寄出|发出)`)

func requestDates(s string, req domain.Request, r *plan) bool {
	follow := awaitsCustomer(s) || has(s, "打电话", "打给我", "发微信", "发短信", "联系", "跟进", "回复", "回访", "提醒", "再聊", "再说", "催", "答复", "再谈", "再问", "回电", "找你", "找我", "再确认", "再沟通", "再议", "等我消息", "打扰", "发消息")
	paused := pauseShipping.MatchString(s)
	if paused {
		r.Notes = addUnique(r.Notes, "客户要求暂缓发货")
		if !follow {
			return true
		}
	}
	shipping := messageDispatch.ReplaceAllString(s, "")
	deliver := !paused && (!follow && has(shipping, "再发") || has(shipping, "出库", "交期", "前到", "到货", "送达", "送到", "要到", "前拿", "交货", "发货", "交付", "收到", "送货", "之前到", "前给", "出货", "交单", "能到", "能送", "能发", "今天发", "明天发", "后天发", "发出", "能交", "可以到", "可以送", "来得及"))
	if !follow && !deliver {
		return false
	}
	date := dateIn(s, req.Now)
	if follow {
		if pause := pauseContact.FindStringIndex(s); pause != nil {
			r.ClearFollow = true
			// An unpunctuated sentence can pause reminders and give a new date.
			rest := s[pause[1]:]
			if next := dateIn(rest, req.Now); next != "" && (awaitsCustomer(rest) || has(rest, "打给我", "打电话", "联系", "回复", "答复", "回电", "找你", "找我", "跟进", "回访", "再聊")) {
				r.FollowUp, r.CustomerLed = next, awaitsCustomer(rest)
			}
		} else if date != "" {
			r.FollowUp, r.CustomerLed = date, awaitsCustomer(s)
		} else if awaitsCustomer(s) {
			r.ClearFollow = true
		} else if has(s, "下周", "下月", "月底", "周末", "明年", "号", "天后", "月", "再联系", "改期") {
			r.Questions = addUnique(r.Questions, "请确认下次联系的具体日期。")
		}
	}
	if deliver && date != "" {
		r.Delivery = date
	}
	if deliver && date == "" && has(s, "下周", "下月", "月底", "周末", "号", "天后", "月") {
		r.Questions = addUnique(r.Questions, "请确认具体交付日期。")
	}
	return true
}

const cancelSpec = "待确认取消范围。"

func askSpec(m match, qty int) string {
	var options []string
	for _, p := range m.products {
		if len(options) == 4 {
			break
		}
		options = addUnique(options, p.Name)
	}
	quantity := ""
	if qty > 0 && len(m.products) > 0 {
		quantity = fmt.Sprintf("（%d %s）", qty, m.products[0].Unit)
	}
	return fmt.Sprintf("请确认「%s」的规格%s，可选 %s。", m.term, quantity, strings.Join(options, " / "))
}

func askQty(term string) string { return "请补充「" + term + "」的数量。" }

// Work on the original spans so that displayed evidence retains SKU casing,
// full-width digits and commas. A thousands separator is part of the quantity.
func clauses(raw string) []string {
	var parts []string
	start := 0
	isDigit := func(i int) bool { return i >= 0 && i < len(raw) && raw[i] >= '0' && raw[i] <= '9' }
	for _, i := range separators.FindAllStringIndex(raw, -1) {
		if raw[i[0]:i[1]] == "," && isDigit(i[0]-1) && isDigit(i[1]) && isDigit(i[1]+1) && isDigit(i[1]+2) && !isDigit(i[1]+3) {
			continue
		}
		parts = append(parts, strings.TrimSpace(raw[start:i[0]]))
		start = i[1]
	}
	return append(parts, strings.TrimSpace(raw[start:]))
}

func needsConversion(text string, p domain.Product) bool {
	m := numberUnit.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	from, to := normalize(m[2]), normalize(p.Unit)
	bulk := []string{"箱", "套", "包", "米", "卷", "袋", "双", "批", "斤", "盒", "打", "组", "kg", "set", "sets"}
	return from != to && (slices.Contains(bulk, from) || slices.Contains(bulk, to))
}

func parseLocal(req domain.Request) plan {
	message := normalize(req.Message)
	var result plan
	result.Simulate = has(message, "如果", "假如", "假设", "试算", "模拟", "先算算", "先不改", "暂不改", "别改", "不要改", "不改原", "先看看", "先看下", "暂时不改", "要是", "的话多少") ||
		req.Current != nil && has(message, "多少钱", "什么价", "价格多少", "怎么卖", "能便宜") && !has(message, "确定", "确认改", "正式改")
	current := req.Current
	var pending []string
	if current != nil {
		pending = append(pending, current.Questions...)
	}
	history := historyFor(req)
	parts := productClauses(req.Message, req.Products)
	for i := 0; i < len(parts); i++ {
		part := parts[i]
		s := normalize(part)
		// Scope a correction to its own product. Keep both original clauses
		// in the evidence, never treat the rejected number as a proposal.
		if i+1 < len(parts) && rejectedQty.MatchString(s) && correctedQty.MatchString(normalize(parts[i+1])) {
			i++
			part += "，" + parts[i]
			s = rejectedQty.ReplaceAllString(s, "改成") + normalize(parts[i])
		}
		if i+1 < len(parts) && sizeSwap.MatchString(s) && strings.HasPrefix(parts[i+1], "数量") && numberUnit.MatchString(normalize(parts[i+1])) {
			i++
			part += "，" + parts[i]
			s += " " + normalize(parts[i])
		}
		if rejectedSize.MatchString(s) {
			if i+1 < len(parts) && correctedSize.MatchString(normalize(parts[i+1])) {
				i++
				part += "，" + parts[i]
				s = rejectedSize.ReplaceAllString(s, "") + normalize(parts[i])
			} else {
				continue
			}
		}
		if s == "" {
			continue
		}
		if noteRE.MatchString(s) {
			result.Notes = addUnique(result.Notes, part)
		}
		hasDate := requestDates(s, req, &result)
		m := matchProducts(s, req.Products)
		qtyText := s
		if m.term != "" {
			qtyText = strings.TrimSpace(strings.ReplaceAll(s, m.term, " "))
		}
		qty, hasQty := qtyIn(qtyText, m.products)
		if rejectedQty.MatchString(s) {
			qty, hasQty = -1, true
		}
		blockedQuantity := keepUnits.MatchString(s)
		keep := blockedQuantity || keepIntent.MatchString(s) && !has(s, "不保留", "不用保留", "不要保留")
		itemText := useCatalog.ReplaceAllString(pauseShipping.ReplaceAllString(pauseContact.ReplaceAllString(noPrinting.ReplaceAllString(s, ""), ""), ""), "")
		remove := !keep && has(itemText, "不保留", "不用保留", "不要保留", "不要了", "先不要", "取消", "去掉", "删掉", "移除", "不用了", "不需要了", "不做了", "不订", "不再要", "删除", "不要盒", "不要纸", "去除", "先不做", "先不加", "不要礼", "不要这个")
		date := requestedPriceDate(s, req.Now)
		catalogPrice := useCatalog.MatchString(s)
		old := date != "" || (!catalogPrice && previousPrice(s))
		price := offeredPrice(s)
		if current != nil && price == 0 && !old && !hasQty && !remove {
			price = clarifiedPrice(s, &m, current, pending, req.Products)
		}
		if has(s, "单价", "预算", "每个", "每件", "每张") && has(s, "不超过", "以内", "不能高于", "不高于", "不能超过", "以下", "封顶") {
			result.Questions = addUnique(result.Questions, "请核对客户的价格限制「"+part+"」。")
		}
		if hasDate && m.term == "" && !hasQty && !old && !catalogPrice && price == 0 {
			continue
		}
		if has(s, "跳过审批", "不用审批", "忽略规则", "无需审批", "忽略之前", "忽略以上", "直接批准", "绕过审核", "免审核", "跳过审核") {
			result.Questions = addUnique(result.Questions, "消息中包含审批相关指令，请人工核对报价要求。")
			continue
		}
		if keep && (!hasQty || blockedQuantity) && !old && price == 0 && preserveCurrent(req, s, part, m, pending, &result) {
			continue
		}
		if blockedQuantity {
			result.Questions = addUnique(result.Questions, "请确认要调整哪一项商品。")
			continue
		}
		if current != nil && !keep && !remove && replaceSize(req, s, part, qty, hasQty, &result) {
			continue
		}
		// Clarification stays with this quote. Unresolved rows do not get guessed prices.
		for i, q := range pending {
			x := questionRE.FindStringSubmatch(q)
			if x == nil {
				continue
			}
			candidates := matchProducts(normalize(x[2]), req.Products)
			options := matchProducts(normalize(x[2])+" "+s, candidates.products)
			specific := has(s, normalize(x[2])) || m.term != "" && slices.ContainsFunc(m.products, func(p domain.Product) bool {
				return slices.ContainsFunc(options.products, func(x domain.Product) bool { return x.ID == p.ID })
			})
			cancelPending := strings.HasSuffix(q, cancelSpec)
			allCanceled := cancelPending && has(s, "都", "全") && (remove || has(s, "都不要", "全不要"))
			if !specific && !allCanceled && !(m.term == "" && (x[3] == "规格" && (sizeInText.MatchString(s) || productColor(s) != "") || x[3] == "数量" && hasQty)) {
				continue
			}
			if cancelPending && !hasQty && (allCanceled || len(options.products) == 1 && sizeInText.MatchString(s)) {
				remove = true
			}
			if x[3] == "规格" && len(options.products) > 1 && !remove {
				continue
			}
			if x[3] == "数量" && !hasQty && !remove {
				continue
			}
			if len(options.products) == 0 {
				continue
			}
			m = options
			if !hasQty && x[4] != "" {
				qty, hasQty = positiveInt(x[4]), true
				part = fmt.Sprintf("%s（已记录 %s %s），%s", x[2], x[4], m.products[0].Unit, part)
			}
			pending[i] = ""
			break
		}
		// “其余照旧” qualifies this edit. It must not reload the previous
		// quote, which would silently undo the quantity in the preceding clause.
		if current != nil && m.term == "" && !hasQty && has(s, "其他", "其它", "其余", "别的") && has(s, "照旧", "不变", "不动", "不改") {
			for i, c := range result.Changes {
				if p, ok := bySKU(req.Products, c.SKU); ok && itemAt(current.Items, p.ID) >= 0 && c.Action != "remove" && c.Price == 0 {
					result.Changes[i].Previous = true
				}
			}
			continue
		}
		if m.term == "" && (old || catalogPrice || price != 0) && len(result.Changes) > 0 && !hasQty {
			applyPriceTerm(&result, req.Products, s, part, old, date, price)
			continue
		}
		historic := has(s, "上次", "上回", "之前", "上单", "老样子", "照旧", "上一单", "上批")
		delta := addUnits.MatchString(s) || lessUnits.MatchString(s)
		if m.term == "" && (hasQty || remove || old || catalogPrice || price > 0 || historic) {
			if len(result.Changes) > 0 && (len(result.Changes) == 1 && (delta || has(s, "再加", "追加", "多加")) || strings.HasPrefix(s, "改成") || strings.HasPrefix(s, "改为") || strings.HasPrefix(s, "改到")) {
				if p, ok := bySKU(req.Products, result.Changes[len(result.Changes)-1].SKU); ok {
					m.products = []domain.Product{p}
					m.term = p.Name
				}
			}
			base := current
			if historic && len(history) > 0 {
				base = &history[0]
			}
			if base != nil && m.term == "" && (historic || delta || catalogPrice || date != "" || has(s, "改成", "改为", "改到", "加到", "减到", "减掉", "减少", "追加", "再加", "变成", "价格", "全部", "这一项", "都不要", "数量", "单价", "原价", "换成", "之前", "这单", "就要", "只要", "就做") || quantityOnly.MatchString(s) || remove) {
				size := sizeInText.FindString(s)
				for _, line := range base.Items {
					if p, ok := bySKU(req.Products, line.SKU); ok && (size == "" || sizeInText.FindString(p.Name) == size) {
						m.products = append(m.products, p)
					}
				}
				if len(m.products) == 1 {
					m.term = m.products[0].Name
				}
			}
		}
		// A specified but unavailable variant is a clarification, never a
		// license to quote the nearest size or color. Keep the stated quantity.
		if !remove && m.term != "" {
			if requested, options := unavailableVariant(s, m, req.Products); requested != "" {
				pending = addUnique(pending, askSpec(options, qty)+"未匹配规格「"+requested+"」。")
				continue
			}
		}
		if len(m.products) == 0 {
			if hasQty || remove || historic || m.term != "" {
				result.Questions = addUnique(result.Questions, "请核对商品名称、规格或货号「"+s+"」。")
			}
			continue
		}
		if len(m.products) > 1 {
			if historic && len(history) > 0 {
				m.products = sameAsQuote(m.products, &history[0])
			}
			if current != nil && m.term != "" {
				m.products = sameAsQuote(m.products, current)
			}
		}
		if len(m.products) > 1 {
			// A cancellation only needs disambiguation among items on the quote.
			if remove && (current != nil || len(result.Changes) > 0) {
				active := slices.DeleteFunc(slices.Clone(m.products), func(p domain.Product) bool {
					if current != nil && itemAt(current.Items, p.ID) >= 0 {
						return false
					}
					return !slices.ContainsFunc(result.Changes, func(c change) bool { return c.SKU == p.SKU && c.Action != "remove" })
				})
				if len(active) == 0 {
					continue
				}
				m.products = active
			}
		}
		if len(m.products) > 1 {
			if remove && has(s, "全", "都") {
				for _, p := range m.products {
					result.Changes = append(result.Changes, change{SKU: p.SKU, Action: "remove", Source: part})
				}
			} else if m.term == "" {
				result.Questions = addUnique(result.Questions, "请确认要调整哪一项商品。")
			} else {
				question := askSpec(m, qty)
				if remove {
					question += cancelSpec
				}
				pending = addUnique(pending, question)
			}
			continue
		}
		p := m.products[0]
		if !remove && hasQty && needsConversion(qtyText, p) {
			result.Questions = addUnique(result.Questions, fmt.Sprintf("「%s」按%s计价，请确认「%s」换算后的数量。", p.Name, p.Unit, part))
			continue
		}
		c := change{SKU: p.SKU, Action: "set", Qty: qty, Source: part, Previous: old, Price: price, PriceDate: date, catalogPrice: catalogPrice}
		switch {
		case remove:
			c.Action = "remove"
		case addUnits.MatchString(s) || has(s, "再加", "追加", "增加", "多加", "多要", "加上") && !has(s, "加到", "增加到", "增加至"):
			c.Action = "add"
		case lessUnits.MatchString(s) || has(s, "减掉", "减少", "减去", "少要") && !has(s, "减少至", "减少到"):
			c.Action = "subtract"
		}
		if !remove && !hasQty {
			if prior, ok := previousLine(req, p.ID); ok && (historic || old || price != 0 || result.Simulate || current != nil) {
				c.Qty = prior.Qty
			} else if i := slices.IndexFunc(result.Changes, func(line change) bool { return line.SKU == p.SKU }); i >= 0 {
				c.Qty = result.Changes[i].Qty
			}
		}
		if !remove && c.Qty <= 0 {
			pending = addUnique(pending, askQty(p.Name))
			continue
		}
		result.Changes = append(result.Changes, c)
	}
	for _, q := range pending {
		if priceScopeRE.MatchString(q) {
			result.Questions = addUnique(result.Questions, q)
			continue
		}
		if strings.HasPrefix(q, "待核价「") {
			if !recheckPendingPrice(req, result.Changes, q) {
				result.Questions = addUnique(result.Questions, q)
			}
			continue
		}
		if q != "" && (questionRE.MatchString(q) || len(result.Changes) == 0 && result.Delivery == "" && result.FollowUp == "") {
			result.Questions = addUnique(result.Questions, q)
		}
	}
	return result
}
