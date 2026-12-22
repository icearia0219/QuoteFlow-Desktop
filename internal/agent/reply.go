package agent

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

// The server can resolve a confirmed removal or look up a date without asking
// the customer. Keep unrelated concerns available to the salesperson.
func resolvedQuestion(req domain.Request, changes []change, q string) bool {
	for _, c := range changes {
		if c.PriceDate != "" && has(q, "价", "沿用") && has(q, "昨天", "昨日", "前天", "历史", "成交", "哪一版", "哪版", "沿用", "上次", "最近") {
			return true
		}
		if c.Action != "remove" || req.Current == nil || !has(q, "删除", "不要", "取消", "去掉", "移除", "不需要", "不做") {
			continue
		}
		p, ok := bySKU(req.Products, c.SKU)
		if !ok || itemAt(req.Current.Items, p.ID) < 0 {
			continue
		}
		m := matchProducts(normalize(c.Source), req.Products)
		if len(sameAsQuote(m.products, req.Current)) == 1 && has(normalize(q), normalize(p.SKU), normalize(p.Name), m.term, "整行") {
			return true
		}
	}
	return false
}

var (
	contactTime     = regexp.MustCompile(weekdayDate.String() + "|" + absoluteDate.String() + "|" + relativeDate.String() + `|大后天|今天|明天|后天|\s+`)
	customerContact = regexp.MustCompile(`我们?(?:自己|主动|再|到时|会|来|在)*(?:(?:联系|找|回复|答复|通知)[你您]|给[你您](?:回复|答复|回电|发消息|消息|打电话|电话)|回[你您](?:消息|电话|微信)|(?:跟|和)[你您]确认)`)
)

func awaitsCustomer(s string) bool {
	// The subject may precede the date, e.g. 我下周三再联系你.
	s = contactTime.ReplaceAllString(s, "")
	return customerContact.MatchString(s) || has(s, "等我消息", "等我联系", "等我回复", "等我答复", "等我电话", "等我确认", "我来联系", "我会联系", "我主动联系")
}

func contactReply(req domain.Request, proposal plan) string {
	if !proposal.ClearFollow && proposal.FollowUp == "" {
		return ""
	}
	pause := ""
	if proposal.ClearFollow {
		pause = "先不打扰您"
		if has(req.Message, "这周", "本周") {
			pause = "这周先不打扰您"
		}
	}
	if proposal.FollowUp == "" {
		return pause + "。"
	}
	if pause != "" {
		pause += "，"
	}
	when := proposal.FollowUp
	if d, err := time.Parse(time.DateOnly, when); err == nil {
		when = fmt.Sprintf("%d 月 %d 日", d.Month(), d.Day())
		for _, s := range weekdayDate.FindAllString(req.Message, -1) {
			if dateIn(s, req.Now) == proposal.FollowUp {
				when = s
				break
			}
		}
	}
	if proposal.CustomerLed {
		return pause + when + "等您联系。"
	}
	return pause + when + "再和您联系。"
}

// Only render customer questions from known catalog fields. Free-form model
// output and internal validation notes never go into the clipboard reply.
func customerClarification(req domain.Request, d domain.Quote) string {
	var questions []string
	for _, q := range d.Questions {
		if x := questionRE.FindStringSubmatch(q); x != nil {
			m := matchProducts(normalize(x[2]), req.Products)
			if len(m.products) == 0 {
				continue
			}
			questions = addUnique(questions, clarifyProduct(q, x, m))
		} else if split := priceScopeRE.FindStringSubmatch(q); split != nil {
			questions = addUnique(questions, "您说的单价 "+split[1]+" 元是指哪款商品呢？")
		} else if q == "请确认具体交付日期。" {
			questions = addUnique(questions, "请问您希望哪天收到货？")
		} else if q == "请确认下次联系的具体日期。" {
			questions = addUnique(questions, "哪天方便再沟通呢？")
		} else if q == sizeMergeQuestion {
			questions = addUnique(questions, "请问换完规格后，各款分别要多少？")
		} else if q == "请确认要调整哪一项商品。" {
			questions = addUnique(questions, "请问您想调整的是哪款商品？")
		} else if strings.Contains(q, "换算后的数量") {
			for _, p := range req.Products {
				if strings.HasPrefix(q, "「"+p.Name+"」按") {
					questions = addUnique(questions, "请问这批"+customerName(p.Name)+"一共是多少"+p.Unit+"？")
					break
				}
			}
		} else if strings.HasPrefix(q, "请核对商品名称、规格或货号") {
			questions = addUnique(questions, "方便发一下具体款式或产品图片吗？")
		} else if q == "请补充商品名称、规格和所需数量。" {
			questions = addUnique(questions, "方便发一下您要的款式和数量吗？")
		}
	}
	return strings.Join(questions, "")
}

func revisionReply(req domain.Request, d domain.Quote, changes []change) string {
	if req.Current == nil || len(req.Current.Items) == 0 || len(changes) > 4 {
		return ""
	}
	var parts []string
	for _, c := range changes {
		p, ok := bySKU(req.Products, c.SKU)
		if !ok {
			continue
		}
		before, after := itemAt(req.Current.Items, p.ID), itemAt(d.Items, p.ID)
		if c.replaces != "" && after >= 0 {
			if original, exists := bySKU(req.Products, c.replaces); exists {
				parts = addUnique(parts, fmt.Sprintf("%s换成 %d %s%s", customerName(original.Name), d.Items[after].Qty, p.Unit, customerName(p.Name)))
			}
		} else if c.Action == "remove" {
			if before >= 0 && after < 0 {
				label := customerName(p.Name)
				if has(c.Source, "盒子") && len(sameAsQuote(matchProducts("盒子", req.Products).products, req.Current)) == 1 {
					label = "盒子"
				}
				parts = addUnique(parts, label+"这次先不做")
			}
		} else if after >= 0 && (before < 0 || req.Current.Items[before].Qty != d.Items[after].Qty) {
			verb := "改为"
			if before < 0 {
				parts = addUnique(parts, fmt.Sprintf("加上 %d %s%s", d.Items[after].Qty, p.Unit, customerName(p.Name)))
			} else {
				parts = addUnique(parts, fmt.Sprintf("%s%s %d %s", customerName(p.Name), verb, d.Items[after].Qty, p.Unit))
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "，") + "。"
}

func customerReply(req domain.Request, result domain.Result, proposal plan) string {
	d := result.Draft
	contact := contactReply(req, proposal)
	// A dispatch hold is a request to check logistics, not a new price request.
	if req.Current != nil && !proposal.Simulate && len(d.Items) > 0 && len(d.Questions) == 0 && len(result.PriceLookups) == 0 &&
		slices.EqualFunc(d.Items, req.Current.Items, func(a, b domain.Item) bool { return a.ProductID == b.ProductID && a.Qty == b.Qty && a.Price == b.Price }) &&
		pauseShipping.MatchString(req.Message) && !has(req.Message, "再发", "改到", "再送", "价格", "单价", "多少钱", "运费", "总价", "库存") {
		return "好的，您希望暂缓发货，我先和仓库核实一下。" + contact
	}
	if len(proposal.Keep) > 0 && len(proposal.Changes) == 0 && len(d.Questions) == 0 && !proposal.Simulate {
		var preserved []string
		for _, sku := range proposal.Keep {
			if p, ok := bySKU(req.Products, sku); ok {
				preserved = append(preserved, customerName(p.Name))
			}
		}
		return "好的，" + strings.Join(preserved, "、") + "按原来的数量保留。" + contact
	}
	if result.Mode == "followup" && contact != "" {
		return "好的，" + contact
	}
	lead := ""
	if result.Mode != "simulate" {
		lead = revisionReply(req, d, proposal.Changes)
	} else {
		contact = ""
	}
	var pricing string
	extras := extraCosts(normalize(req.Message + " " + d.Note))
	for _, ref := range result.PriceLookups {
		day := ref.Date
		switch ref.Date {
		case req.Now.AddDate(0, 0, -1).Format(time.DateOnly):
			day = "昨天"
		case req.Now.AddDate(0, 0, -2).Format(time.DateOnly):
			day = "前天"
		default:
			if at, err := time.Parse(time.DateOnly, ref.Date); err == nil {
				day = at.Format("2006 年 1 月 2 日")
			}
		}
		what := ""
		if len(d.Items) > 1 {
			what = ref.Name
		}
		if ref.Status != "matched" || slices.ContainsFunc(d.Questions, func(q string) bool {
			return strings.HasPrefix(q, "待核价「"+ref.Name+"」") && strings.Contains(q, disputedPrice)
		}) {
			pricing += day + "的" + what + "单价我再核对一下。"
			continue
		}
		pricing += fmt.Sprintf("%s%s的报价是每%s %d.%02d 元，", day, what, ref.Unit, ref.Price/100, ref.Price%100)
		if len(d.Warnings) > 0 || len(d.Questions) > 0 {
			pricing += "这次能否沿用，我再核实一下。"
		} else if len(d.Items) == 1 && extras != "" {
			pricing += fmt.Sprintf("按这个单价算，%d %s商品小计 %s。", d.Items[0].Qty, d.Items[0].Unit, totalYuan(d.Total))
		} else if len(d.Items) == 1 {
			pricing += fmt.Sprintf("按这个单价算，%d %s共 %d.%02d 元。", d.Items[0].Qty, d.Items[0].Unit, d.Total/100, d.Total%100)
		} else {
			pricing += "这次先按这个单价估算。"
		}
	}
	if len(d.Items) == 0 && lead != "" && len(d.Questions) == 1 && d.Questions[0] == "请补充商品名称、规格和所需数量。" {
		return "好的，" + lead + contact
	}
	ask := customerClarification(req, d)
	if pricing != "" || ask != "" {
		if lead == "" && pricing == "" {
			return "您好，" + ask + contact
		}
		if pricing != "" {
			pricing += extras + fulfillment(req, d)
		}
		return "好的，" + lead + pricing + ask + contact
	}
	if len(d.Questions) > 0 {
		return "好的，" + lead + "我再核对一下细节。" + contact
	}
	return quoteAnswer(req, d, result.Mode, lead) + contact
}
