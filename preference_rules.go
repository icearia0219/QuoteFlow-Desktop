package main

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

const (
	prefTotal    = "先报总价，再列单价"
	prefUnit     = "先报单价，再列总价"
	prefDelivery = "报价注明交期"
	prefWeekday  = "工作日 14 点后再打电话"
	prefPM       = "下午再打电话"
)

var preferenceChoices = []string{prefTotal, prefUnit, prefDelivery, prefWeekday, prefPM}

func preferenceKind(label string) string {
	switch label {
	case prefTotal, prefUnit:
		return "order"
	case prefDelivery:
		return "delivery"
	case prefWeekday, prefPM:
		return "phone"
	}
	return ""
}

var (
	prefLong     = regexp.MustCompile("以后|每次|每回|往后|今后|一直|通常|习惯|平时|都请|每份报价")
	prefOneOff   = regexp.MustCompile("这次|本次|这单|这笔|这批|这周|本周|下周|今天|明天|后天")
	prefOrder    = regexp.MustCompile("先(?:给我|跟我|让我)?(?:报|说|列|写|告诉我|看|给|显示|标|发我|发)?(?:一下)?(总价|合计|总共|一共|总额|单价)")
	prefLeadTime = regexp.MustCompile("(?:标注|注明|写明|写上|标明|备注|说明|附上|带上|告知|列出|给出)(?:一下)?(?:预计)?(?:交期|交货时间|发货时间)")
	prefAfterTwo = regexp.MustCompile("工作日(?:下午)?(?:14:00|14点|十四点|两点|2点|二点)(?:以|之)?后")
	prefCall     = regexp.MustCompile("电话|回电|电联")
	prefNegative = regexp.MustCompile("不要|不用|不必|无需|别再|别先|不想|拒绝|不希望|禁止|不能|不需要|取消|忽略")
	skipLeadTime = regexp.MustCompile("(?:不要|不用|不必|无需|别|不需要)(?:标注|注明|写|提|列|备注|说)?(?:交期|交货时间|发货时间)")
)

// Plain customer text can only nominate a closed set of presentation rules.
// A single request applies locally. Only explicit durable language creates a
// reviewable candidate, never a price, discount or tool instruction.
func suggestedLabels(text string, lasting bool) []string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		if r == '：' {
			return ':'
		}
		return r
	}, text)
	var labels []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("。！？!?；;", r) }) {
		if prefNegative.MatchString(part) || (lasting && prefOneOff.MatchString(part)) {
			continue
		}
		if !lasting || prefLong.MatchString(part) {
			if m := prefOrder.FindStringSubmatch(part); m != nil {
				if m[1] == "单价" {
					labels = append(labels, prefUnit)
				} else {
					labels = append(labels, prefTotal)
				}
			}
			if prefLeadTime.MatchString(part) {
				labels = append(labels, prefDelivery)
			}
		}
		if prefCall.MatchString(part) {
			if prefAfterTwo.MatchString(part) {
				labels = append(labels, prefWeekday)
			} else if strings.Contains(part, "下午") && prefLong.MatchString(part) {
				labels = append(labels, prefPM)
			}
		}
	}
	return labels
}

// Only use preferences in a verified scope. A one-off decision is tied to the
// source message, not every later inquiry from the same customer or channel.
func applyPreferences(w *Workspace, customerID string, result *domain.Result, message ...string) {
	customer, ok := w.customer(customerID)
	if !ok || result.Reply == "" {
		return
	}
	m := w.inboxByID(result.MessageID)
	if result.MessageID != "" && (m == nil || m.CustomerID != customerID) {
		return
	}
	source := w.preferenceScope(customer, m)
	picked := make(map[string]string)
	rank := make(map[string]int)
	if len(w.preferences) > 0 {
		for _, v := range w.listPreferences(customer) {
			k := preferenceKind(v.Label)
			if v.Status == "pending" {
				// A conflicting long-term request suspends the old rule until
				// the salesperson chooses whether to replace or keep it.
				if v.Conflict != "" && v.Scope == source {
					rank[k] = 2
				}
				continue
			}
			priority := 1
			if v.MessageID != "" {
				if v.Scope != source {
					continue
				}
				priority = 2
			}
			if v.Status == "temporary" {
				if v.MessageID != result.MessageID {
					if m == nil {
						continue
					}
					thread := w.conversations[m.conversationID()]
					if thread == nil || thread.Latest != m.ID || !slices.Contains(thread.Sources, v.MessageID) {
						continue
					}
				}
				priority = 3
			}
			if k != "" && priority > rank[k] {
				rank[k], picked[k] = priority, v.Label
			}
		}
	}
	text := strings.Join(message, "。")
	if text == "" && m != nil {
		text = m.Text
	}
	for _, label := range suggestedLabels(text, false) {
		picked[preferenceKind(label)] = label
	}
	if skipLeadTime.MatchString(text) {
		delete(picked, "delivery")
	}
	if picked["order"] == "" && picked["delivery"] == "" {
		return
	}
	totalFirst := picked["order"] == prefTotal || (result.Comparison != nil && picked["order"] == "")
	reply := agent.PreferredReply(result, totalFirst, picked["delivery"] == prefDelivery)
	if reply == result.Reply {
		return
	}
	result.Reply = reply
	if result.Comparison != nil {
		result.Comparison.Reply = reply
	}
	result.Trace = append(result.Trace, domain.Step{Tool: "客户偏好", Detail: "按当前要求和已确认的偏好调整报价表达，金额和审批状态未改变。"})
}
