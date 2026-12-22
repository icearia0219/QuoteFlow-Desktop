package main

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"quoteflow/internal/domain"
)

var (
	replyPriceError    = errors.New("回复中的单价或合计与核价结果不符，请核对报价依据，或重新核价后再回复")
	replyItemError     = errors.New("回复中的商品、规格或数量与本轮询价不一致，请核对商品明细后重新核价")
	replyReviewError   = errors.New("这段报价无法与当前明细逐项核对，请保留建议中的报价明细，或进入完整询价重新核价")
	replyDeliveryError = errors.New("回复新增了交期承诺，请先核实库存和交期，或改为告知客户还需确认")
)

const (
	replyNumeral   = `[0-9零〇一二三四五六七八九十百千万两壹贰叁肆伍陆柒捌玖拾佰仟萬]+`
	replyMeasure   = `个|张|件|套|只|份|箱|包|卷|本|支|瓶|袋|台|米|公斤|千克|斤|PCS`
	replyAmount    = `[0-9]+(?:\.[0-9]+)?`
	replyUnitPrice = `单价|每(?:` + replyMeasure + `)`
	replyTotal     = `合计|总计|共计|总共|一共|总价|总额|小计|共`
)

var (
	replyGreeting  = regexp.MustCompile(`^(?:[\p{Han}A-Z·]{1,8}(?:先生|女士|经理|老师|老板|总|姐|哥))?(?:您好|你好|好的|好嘞)?[!,、。:]+`)
	replyGroups    = regexp.MustCompile(`[0-9]{1,3}(?:,[0-9]{3})+`)
	replyQuantity  = regexp.MustCompile(`(` + replyAmount + `)(` + replyMeasure + `)`)
	replyPrice     = regexp.MustCompile(`(` + replyUnitPrice + `|` + replyTotal + `)?(?:是|为|:)?(¥|人民币|RMB|CNY)?(` + replyAmount + `)(元|圆|块钱|块)?(?:(?:/|一)(` + replyMeasure + `))?`)
	replyFinancial = regexp.MustCompile(`[¥$€]|(?:人民币|RMB|CNY|报价|价格|优惠|折扣|折后|打折|便宜|算您|给您算|` + replyUnitPrice + `|` + replyTotal + `)(?:是|为|:|只要)?` + replyNumeral +
		`|` + replyNumeral + `(?:元|圆|块|折|毛|角|分/|美元|美金|CNY|RMB|万|%|/|×|\*)|[0-9]+\.[0-9]+|按[0-9]+算|^[0-9]+[。!]*$`)
	replyCount       = regexp.MustCompile(`(?:[0-9]+|[零〇二三四五六七八九十百千万两][零〇一二三四五六七八九十百千万两]*)(?:` + replyMeasure + `)|(?:数量|改成|改为)(?:是|为|:)?` + replyNumeral)
	replyShipping    = regexp.MustCompile(`发货|出货|交货|交付|送达|送货|到货|送到|发出|寄出|到手|交期|当天达|(?:今天|明天|后天|当天|当日|次日|本周|下周|周[一二三四五六日天]|[0-9一二三四五六七八九十两]+[天日号小时]+)(?:内|前|就|可以|能|可|准时|必|保证|安排)*(?:发|到|送|寄|收到货)`)
	replyMaterials   = regexp.MustCompile(`(?:发送|发出|发|寄)(?:给)?[你您]?(?:正式)?(?:图片|报价单?|照片|实物图|邮件|信息|消息|明细|资料)`)
	replyConditional = regexp.MustCompile(`再核[实对]|先核[实对]|待核[实对]|待确认|再确认|确认一下|请问|能否|待定|暂缓|还需|您希望|核实一下|核对一下|有要求吗|哪天|什么时候|多久`)
	replyGuarantee   = regexp.MustCompile(`保证|承诺|确保|一定|肯定|准时|没问题|当天达`)
	replyConcession  = regexp.MustCompile(`包邮|免运费|包运费|含运费|含税|现货充足|赠送|打折`)
	replySize        = regexp.MustCompile(`^(.+)\(([^()]+)\)$`)
	// Residue inside a quantity clause must not smuggle a different product
	// into an otherwise correct calculation. Unknown wording goes to review.
	replyConnectors = regexp.MustCompile(`报价|询价|总价|总共|一共|合计|数量|这次|本次|这批|贵司|给您|您好|你好|收到|需要|按照|计算|如果|的话|改为|改成|现在|之前|还是|调整|目前|价格|确认|您|我|的|共|为|算|按|是|要|个|先|了|呢|吗|[:#@()，。!、?]`)
)

// Only server-side results are evidence. This guard checks recognizable sales
// claims, not arbitrary prose. Complex quotes retain the original bindings
// between products, amounts, qualifications and alternatives.
func checkReplyClaims(result *domain.Result, text string) error {
	if result == nil || strings.TrimSpace(text) == strings.TrimSpace(result.Reply) {
		return nil
	}
	original := normalizeReply(result.Reply)
	next := normalizeReply(text)
	body := replyGreeting.ReplaceAllString(original, "")
	if body != "" {
		if before, after, ok := strings.Cut(next, body); ok {
			extra := strings.ReplaceAll(before+","+after, "报价", "")
			// A greeting, sign-off or other ordinary aside leaves the whole
			// trusted answer intact. New facts still need their own check.
			if !replyFinancial.MatchString(extra) && !replyCount.MatchString(extra) &&
				!replyShipping.MatchString(replyMaterials.ReplaceAllString(extra, "")) && !replyGuarantee.MatchString(extra) &&
				!replyConcession.MatchString(extra) && !strings.ContainsAny(extra, "0123456789+-*/×折价款号色袋盒箱") {
				return nil
			}
		}
	}
	for _, part := range strings.FieldsFunc(replyMaterials.ReplaceAllString(next, ""), func(r rune) bool { return strings.ContainsRune("。,!?;", r) }) {
		if strings.Contains(part, "不保证") || strings.Contains(part, "无法保证") {
			continue
		}
		if replyShipping.MatchString(part) && (!replyConditional.MatchString(part) || replyGuarantee.MatchString(part)) {
			return replyDeliveryError
		}
	}
	priced := replyFinancial.MatchString(replyQuantity.ReplaceAllString(next, ","))
	if !priced && !replyCount.MatchString(next) {
		return nil // e.g. acknowledgement, question or request for time to check
	}
	if priced {
		if result.Mode == "manual" && original == "" {
			return errors.New("报价明细已经手动调整，请重新核价，或去掉回复中的金额后发送")
		}
		for _, lookup := range result.PriceLookups {
			if lookup.Status != "matched" {
				return errors.New("指定日期的单价尚未核实，请先核对历史报价，或暂时去掉回复中的金额")
			}
		}
	}
	q := result.Draft
	if result.Comparison != nil || len(q.Items) != 1 {
		return replyReviewError
	}
	item := q.Items[0]
	if priced && (len(q.Questions) != 0 || len(q.Warnings) != 0 || item.Price < item.Standard || replyConcession.MatchString(next) ||
		strings.Contains(original, "商品小计") || !replyFinancial.MatchString(original)) {
		return replyReviewError
	}
	if item.Qty <= 0 || item.Price <= 0 || item.Price > math.MaxInt64/int64(item.Qty) || int64(item.Qty)*item.Price != q.Total {
		return replyPriceError
	}
	return checkSingleReply(item, q.Total, next)
}

func normalizeReply(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return -1
		case r == '￥':
			return '¥'
		case r >= '！' && r <= '～':
			return unicode.ToUpper(r - '！' + '!')
		}
		return unicode.ToUpper(r)
	}, s)
	return replyGroups.ReplaceAllStringFunc(s, func(n string) string { return strings.ReplaceAll(n, ",", "") })
}

// A single line can be restated in a different order or shortened to its
// total. Parse amounts as decimal yuan, with no floating-point conversion.
func checkSingleReply(item domain.Item, total int64, text string) error {
	text = replyGreeting.ReplaceAllString(text, "")
	unit := normalizeReply(item.Unit)
	name := normalizeReply(item.Name)
	display := replySize.ReplaceAllString(name, "$2$1")
	for _, token := range []string{normalizeReply(item.SKU), name, display,
		strings.ReplaceAll(display, "礼品盒", "礼盒"), strings.ReplaceAll(display, "白色礼品盒", "礼盒")} {
		if token != "" {
			text = strings.ReplaceAll(text, token, "")
		}
	}
	badQuantity := false
	text = replyQuantity.ReplaceAllStringFunc(text, func(phrase string) string {
		m := replyQuantity.FindStringSubmatch(phrase)
		badQuantity = badQuantity || m[1] != strconv.Itoa(item.Qty) || m[2] != unit
		return "#"
	})
	if badQuantity {
		return replyItemError
	}
	badPrice := false
	text = replyPrice.ReplaceAllStringFunc(text, func(phrase string) string {
		m := replyPrice.FindStringSubmatch(phrase)
		if m[1]+m[2]+m[4]+m[5] == "" {
			return phrase // unlabeled numbers require a full check
		}
		each := m[1] == "单价" || strings.HasPrefix(m[1], "每")
		want := total
		if each || m[5] != "" {
			want = item.Price
			if (m[5] != "" && (m[5] != unit || m[1] != "" && !each)) || strings.HasPrefix(m[1], "每") && m[1] != "每"+unit {
				badPrice = true
			}
		}
		whole, fraction, _ := strings.Cut(m[3], ".")
		fen, err := strconv.ParseInt(whole+(fraction + "00")[:2], 10, 64)
		badPrice = badPrice || err != nil || len(fraction) > 2 || fen != want
		return "@"
	})
	if badPrice {
		return replyPriceError
	}
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("。,!?;", r) }) {
		if strings.Contains(part, "#") && replyConnectors.ReplaceAllString(part, "") != "" {
			return replyItemError
		}
	}
	if replyFinancial.MatchString(text) || replyCount.MatchString(text) ||
		strings.ContainsAny(text, "0123456789+-*/×折元块毛角税费款号色袋盒箱张件") {
		return replyReviewError
	}
	return nil
}
