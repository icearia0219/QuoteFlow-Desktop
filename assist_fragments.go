package main

import (
	"context"
	"regexp"
	"strings"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

// Only attach loose quantities. The local agent still resolves product identity,
// units, quantity limits, tiers, stock and historical prices from the catalog.
const fragmentQty = `(?:[0-9０-９]+(?:,[0-9]{3})*|[零〇一二两三四五六七八九十百千万]+)\s*(?:个|件|只|套|张|箱|包|台|份|盒)?`

var (
	leadingQuantity  = regexp.MustCompile(`^(?:我要|给我|要|来|做|订)?\s*` + fragmentQty + `$`)
	unnamedEdit      = regexp.MustCompile(`^(?:那|请|麻烦|还是|数量|就|再)*(?:改成|改为|改到|加到|减到|再加|增加|追加|减掉)\s*` + fragmentQty + `(?:吧|就好|即可|[。，,！？!\s])*$`)
	separatePair     = regexp.MustCompile(`^` + fragmentQty + `\s*(?:和|与|还是|或者?|、|/|／|对比|跟)\s*` + fragmentQty)
	presentationOnly = regexp.MustCompile(`^(?:请|麻烦|以后|这次|本次|报价时|都|给我|\s)*(?:` + prefOrder.String() + `|` + prefLeadTime.String() + `)(?:[，,]?再(?:列|报|说|写)(?:总价|单价))?(?:吧|就好|[。！!\s])*$`)
)

func quoteFragments(raw []string) string {
	var parts []string
	for _, fragment := range raw {
		part := strings.TrimSpace(fragment)
		// suggestion() applies preferences using the original messages. Only
		// standalone presentation instructions are excluded from product parsing.
		if part == "" || presentationOnly.MatchString(part) {
			continue
		}
		if last := len(parts) - 1; last >= 0 && (last == 0 && leadingQuantity.MatchString(parts[0]) || separatePair.MatchString(part)) {
			parts[last] += " " + part
		} else {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return strings.Join(raw, "，")
	}
	return strings.Join(parts, "，")
}

// Keep revisions and price conditions in one parse. Applying each message
// independently can restore the old quantity when a price clause arrives.
func analyzeFragments(ctx context.Context, req domain.Request, fragments []string) (domain.Result, error) {
	if err := ctx.Err(); err != nil {
		return domain.Result{}, err
	}
	if len(fragments) > 1 {
		req.Message = quoteFragments(fragments)
	} else if len(fragments) == 1 {
		req.Message = fragments[0]
	}
	if o := agent.CompareOptions(req); o != nil {
		return comparisonResult(ctx, req, o), nil
	}
	res, err := agent.AnalyzeLocal(ctx, req)
	if err != nil || len(fragments) < 2 || len(res.Draft.Questions) > 0 {
		return res, err
	}
	// A new message doesn't necessarily refer to the last product in a list.
	// Keep the unchanged lines for review instead of amending an arbitrary SKU.
	if len(res.Draft.Items) > 1 {
		for i, part := range fragments {
			if i == 0 || !unnamedEdit.MatchString(strings.TrimSpace(part)) {
				continue
			}
			before := req
			before.Message = quoteFragments(fragments[:i])
			base, err := agent.AnalyzeLocal(ctx, before)
			if err != nil {
				return domain.Result{}, err
			}
			if len(base.Draft.Items) > 1 {
				base.Draft.Questions = append(base.Draft.Questions, "请确认要调整哪一项商品。")
				base.Reply = "请问您想调整哪一款商品的数量？"
				return base, nil
			}
		}
	}
	// A quantity edit after a dated price can change the tier. The customer
	// must not see an old unit price alongside a total from another price.
	for _, ref := range res.PriceLookups {
		for _, row := range res.Draft.Items {
			if ref.Status == "matched" && row.SKU == ref.SKU && row.Price != ref.Price {
				res.Draft.Questions = append(res.Draft.Questions, "数量调整后，请核对历史单价是否仍适用。")
				res.Reply = "数量有变化，之前的单价能否沿用，我先核实一下。"
				return res, nil
			}
		}
	}
	return res, nil
}
