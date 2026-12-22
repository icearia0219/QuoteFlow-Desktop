package agent

import (
	"strings"

	"quoteflow/internal/domain"
)

// PreferredReply changes only the exact pricing block produced by the local
// formatter. It cannot fill missing prices or replace an existing warning,
// delivery qualification, follow-up, or historical price explanation.
func PreferredReply(result *domain.Result, totalFirst, mentionDelivery bool) string {
	reply := result.Reply
	if reply == "" || result.Mode == "followup" || len(result.PriceLookups) > 0 {
		return reply
	}
	if cmp := result.Comparison; cmp != nil {
		if cmp.Question != "" || len(cmp.Options) != 2 || len(cmp.Options[0].Items) == 0 || len(cmp.Options[1].Items) == 0 ||
			cmp.Reply != reply || optionReply(cmp.Options) != reply {
			return reply
		}
		reply = orderedOptionReply(cmp.Options, !totalFirst)
	} else {
		q := result.Draft
		if len(q.Items) == 0 || len(q.Questions) > 0 || len(q.Warnings) > 0 || q.Total <= 0 {
			return reply
		}
		// Some edits already name the product in the sentence before the
		// amounts. Use that same introduction to avoid repeating it.
		lead := ""
		if strings.HasPrefix(reply, "好的，") {
			lead, _, _ = strings.Cut(reply, "。")
		}
		found := false
		for _, total := range []string{"合计 ", "商品小计 "} {
			before, after, ok := strings.Cut(reply, quoteAmounts(q, lead, total, false))
			if !ok {
				continue
			}
			reply = before + quoteAmounts(q, lead, total, totalFirst) + after
			found = true
			break
		}
		if !found {
			return reply
		}
	}
	if mentionDelivery && !has(reply, "交期", "交货", "发货", "到货", "送达") {
		reply += "交期我再帮您核实一下。"
	}
	return reply
}
