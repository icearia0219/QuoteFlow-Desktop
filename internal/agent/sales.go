package agent

import (
	"fmt"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

// Customer-facing amounts always come from verified lines and integer totals.
func unitYuan(price int64) string { return fmt.Sprintf("%d.%02d 元", price/100, price%100) }

func totalYuan(total int64) string {
	if total%100 == 0 {
		return fmt.Sprintf("%d 元", total/100)
	}
	return unitYuan(total)
}

func customerName(name string) string {
	if size := sizeSuffix.FindString(name); size != "" && strings.HasSuffix(name, size) {
		return sizeInText.FindString(size) + strings.TrimSpace(strings.TrimSuffix(name, size))
	}
	return name
}

func clarifyProduct(q string, x []string, m match) string {
	p := m.products[0]
	if x[3] == "数量" {
		return "请问" + customerName(p.Name) + "需要多少" + p.Unit + "？"
	}
	var options []string
	for _, opt := range m.products[:min(len(m.products), 4)] {
		options = addUnique(options, customerName(opt.Name))
	}
	if strings.HasSuffix(q, cancelSpec) {
		return "这次先不做的是" + strings.Join(options, "、") + "中的哪一种，还是都先不做？"
	}
	if _, suffix, ok := strings.Cut(q, "未匹配规格「"); ok {
		// Only known size/color labels are safe to repeat from this field.
		label := sizeInText.FindString(suffix)
		if label == "" {
			label = colorInText.FindString(suffix)
		}
		if label != "" {
			if len(options) == 1 {
				return label + "款我还需要核实。换成" + options[0] + "可以吗？"
			}
			return label + "款我还需要核实。您也可以考虑" + strings.Join(options, "或") + "，有合适的吗？"
		}
	}
	if len(options) < 2 {
		return ""
	}
	stem := sizeSuffix.ReplaceAllString(p.Name, "")
	var sizes []string
	for _, item := range m.products {
		if sizeSuffix.ReplaceAllString(item.Name, "") != stem {
			break
		}
		sizes = addUnique(sizes, sizeInText.FindString(sizeSuffix.FindString(item.Name)))
	}
	if len(sizes) == len(m.products) {
		return "请问您要" + stem + "的" + strings.Join(sizes, "还是") + "？"
	}
	return "请问您需要" + strings.Join(options, "还是") + "？"
}

// Quote known merchandise separately from extras that have no catalog price.
// A price calculation is not evidence of available stock or guaranteed delivery.
func extraCosts(s string) string {
	var fees []string
	if has(s, "logo", "印刷", "印字", "加印", "印上", "彩印", "印图", "印标", "单面印", "双面印") && !noPrinting.MatchString(s) && !has(s, "不用印", "不印", "无需印", "不要印", "不需要印", "取消印") {
		fees = append(fees, "印刷费")
	}
	if has(s, "烫金", "覆膜", "定制") {
		fees = append(fees, "定制费用")
	}
	if has(s, "含税", "带税", "开票", "税费", "税点", "发票") {
		fees = append(fees, "税费")
	}
	reply := ""
	if len(fees) > 0 {
		reply = strings.Join(fees, "和") + "我再核实一下。"
	}
	if !has(s, "不用包邮", "不需要包邮", "不用算运费", "不需要运费") && has(s, "运费", "包邮", "邮费", "含运", "包运", "送货费", "快递费") {
		if has(s, "寄到", "寄往", "发往", "发到", "送到", "送往", "配送至", "收货地址", "收货地") {
			reply += "运费我按您说的目的地核算一下。"
		} else {
			reply += "方便告诉我收货地区吗？我帮您核算运费。"
		}
	}
	return reply
}

func fulfillment(req domain.Request, d domain.Quote) string {
	if pauseShipping.MatchString(req.Message) && !has(req.Message, "再发", "改到", "再送") {
		return "您说的暂缓发货，我先核实一下发货安排。"
	}
	short, urgent := false, false
	for _, row := range d.Items {
		p, ok := bySKU(req.Products, row.SKU)
		if !ok {
			continue
		}
		short = short || row.Qty > p.Available()
		urgent = urgent || (d.Delivery != "" && req.Now.AddDate(0, 0, p.LeadDays).Format(time.DateOnly) > d.Delivery)
	}
	target := ""
	if d.Delivery != "" {
		if day, err := time.Parse(time.DateOnly, d.Delivery); err == nil {
			target = fmt.Sprintf("%d 月 %d 日", day.Month(), day.Day())
			for n, word := range []string{"今天", "明天", "后天", "大后天"} {
				if req.Now.AddDate(0, 0, n).Format(time.DateOnly) == d.Delivery {
					target = word
					break
				}
			}
		}
	}
	action := "交货"
	if has(messageDispatch.ReplaceAllString(req.Message, ""), "发货", "发出", "能发", "今天发", "明天发", "后天发", "出库", "再发") {
		action = "发货"
	}
	if short {
		if target != "" {
			return "这批需要补货，能否" + target + action + "我再核实一下。"
		}
		return "这批需要补货，我再核实一下交货时间。"
	}
	stock := ""
	if len(d.Items) > 0 && len(d.Questions) == 0 && has(req.Message, "现货", "库存", "有货吗") {
		stock = "目前可用库存能满足这批数量。"
	}
	if urgent || (target != "" && (action == "发货" || has(req.Message, "到货", "交货", "送达", "收到", "能到", "发货", "交付", "送到", "之前要到", "来得及"))) {
		return stock + "能否" + target + action + "我再核实一下。"
	}
	if action == "发货" || has(req.Message, "交期", "多久", "几天", "什么时候到", "什么时候发") {
		return stock + action + "时间我再核实一下。"
	}
	return stock
}

func quoteAnswer(req domain.Request, d domain.Quote, mode, lead string) string {
	if len(d.Items) == 0 {
		return "好的，我再核对一下您的需求。"
	}
	prefix := "您好，"
	if mode == "simulate" {
		prefix = "如果按这个数量，"
	} else if lead != "" {
		prefix = "好的，" + lead
	}
	if mode == "simulate" && len(d.Items) == 1 {
		prefix = "如果要 "
	}
	// Never quote a requested discount as an agreed price before review.
	var discounts []string
	for _, row := range d.Items {
		if row.Price < row.Standard {
			discounts = append(discounts, fmt.Sprintf("%s每%s %s", customerName(row.Name), row.Unit, unitYuan(row.Price)))
		}
	}
	if len(discounts) > 0 {
		if mode == "simulate" {
			prefix = "您好，"
		}
		return prefix + strings.Join(discounts, "、") + "的价格我再核实一下。" + fulfillment(req, d)
	}
	extra := extraCosts(normalize(req.Message + " " + d.Note))
	total := "合计 "
	if extra != "" {
		total = "商品小计 "
	}
	if len(d.Items) == 1 && strings.Contains(lead, customerName(d.Items[0].Name)) {
		prefix = strings.TrimSuffix(prefix, "。") + "，"
	}
	if has(req.Message, "便宜", "优惠", "打折", "折扣", "少点钱", "最低价") {
		extra += "能否再优惠，我帮您核实一下。"
	}
	return prefix + quoteAmounts(d, lead, total, false) + extra + fulfillment(req, d)
}

func quoteAmounts(d domain.Quote, lead, total string, totalFirst bool) string {
	amount := total + totalYuan(d.Total)
	var lines []string
	for _, row := range d.Items {
		item := fmt.Sprintf("%d %s%s", row.Qty, row.Unit, customerName(row.Name))
		if len(d.Items) == 1 {
			// A quantity revision already identifies the sole remaining item.
			if lead != "" && strings.Contains(lead, customerName(row.Name)) {
				item = ""
			} else {
				item += "，"
			}
			unit := "单价 " + unitYuan(row.Price)
			if totalFirst {
				return item + amount + "，" + unit + "。"
			}
			return item + unit + "，" + amount + "。"
		}
		if lead != "" && strings.Contains(lead, customerName(row.Name)) {
			item = customerName(row.Name)
		}
		lines = append(lines, fmt.Sprintf("%s，每%s %s，共 %s。", item, row.Unit, unitYuan(row.Price), totalYuan(row.Price*int64(row.Qty))))
	}
	if totalFirst {
		return amount + "。" + strings.Join(lines, "")
	}
	return strings.Join(lines, "") + amount + "。"
}
