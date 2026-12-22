package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

// These fingerprints never leave the store. The workbench hashes them together
// with the conversation, actor and revision before issuing a confirmation.
func basisHash(v any) string {
	b, _ := json.Marshal(v) // fixed domain records with only JSON-compatible fields
	return tokenHash(string(b))
}

// Earlier-price requests without a dated lookup can use the latest order to
// identify a product or supply its quantity. There is no precise source key for
// those requests, so retain the broad guard.
var implicitHistory = regexp.MustCompile("上次|上回|上单|上批|之前|老样子|老价|原来|原价|原单价|原报价|照旧|价格不变|单价不变|不改价")

func (w *Workspace) conversationBasis(c *conversation) string {
	r := c.Result
	broad := func() string { return w.basis(c.CustomerID, true) }
	if r == nil || len(r.Draft.Questions) > 0 || r.Mode == "followup" {
		return broad()
	}

	quotes := []domain.Quote{r.Draft}
	if r.Comparison != nil {
		if r.Comparison.Question != "" || len(r.Comparison.Options) < 2 {
			return broad()
		}
		quotes = r.Comparison.Options
	}
	ids := map[string]bool{}
	var evidence strings.Builder
	for _, q := range quotes {
		if len(q.Items) == 0 || len(q.Questions) > 0 || q.CustomerID != c.CustomerID {
			return broad()
		}
		for _, row := range q.Items {
			if row.ProductID == "" || row.SKU == "" || row.Qty <= 0 || row.Price <= 0 {
				return broad()
			}
			ids[row.ProductID] = true
			evidence.WriteString(row.Evidence + "\n")
		}
	}
	for _, id := range c.Sources {
		if m := w.inboxByID(id); m != nil {
			evidence.WriteString(m.Text + "\n")
		}
	}
	if len(r.PriceLookups) == 0 && (dependsOnHistory(*r) || implicitHistory.MatchString(evidence.String())) {
		return broad()
	}

	key := c.Selected
	if key == "" {
		key = r.Draft.ID
	}
	var selected string
	if key != "" {
		_, q := w.quote(key)
		selected = basisHash([]any{key, q, w.orderForQuote(key) != nil})
	}

	history := ""
	if len(r.PriceLookups) > 0 {
		m := w.inboxByID(c.Latest)
		if m == nil {
			return broad()
		}
		asOf, err := time.Parse(time.RFC3339Nano, m.CreatedAt)
		if err != nil {
			return broad()
		}
		history = w.datedBasis(c.CustomerID, ids, r.PriceLookups, asOf.In(zone))
	}

	customer, _ := w.customer(c.CustomerID)
	return strings.Join([]string{"v1", w.catalogBasis(ids, strings.ToLower(evidence.String())), selected, history, basisHash(customer), preferenceBasis(w, c.CustomerID)}, ".")
}

// Include the complete priced products (including all tiers and reserved stock).
// Another product's price is irrelevant, but a newly matching alias may turn the
// original customer wording into an ambiguous request.
func (w *Workspace) catalogBasis(ids map[string]bool, text string) string {
	products := map[string]domain.Product{}
	var conflicts []string
	for _, p := range w.Products {
		if ids[p.ID] {
			products[p.ID] = p
			continue
		}
		for _, term := range append([]string{p.Name, p.SKU}, p.Aliases...) {
			term = strings.ToLower(strings.TrimSpace(term))
			if term != "" && strings.Contains(text, term) {
				conflicts = append(conflicts, basisHash([]string{p.ID, p.Name, term}))
			}
		}
	}
	slices.Sort(conflicts)
	return basisHash([]any{products, conflicts})
}

// Bind all eligible sources for the requested date, including newly arriving
// conflicting quotes. An unchanged version moving to the archive stays valid.
// ReferenceDay applies the same actual-send-day and future-time rules as lookup.
func (w *Workspace) datedBasis(customerID string, ids map[string]bool, lookups []domain.PriceLookup, asOf time.Time) string {
	type lookupKey struct{ date, sku, unit string }
	target := map[lookupKey]bool{}
	for _, l := range lookups {
		target[lookupKey{l.Date, l.SKU, l.Unit}] = true
	}
	var sources []string
	for _, quotes := range [][]domain.Quote{w.Quotes, w.History} {
		for _, q := range quotes {
			if q.CustomerID != customerID || (q.Status != "sent" && q.Status != "won") || q.Date > asOf.Format(ymd) {
				continue
			}
			date, source := q.ReferenceDay(asOf)
			if date == "" {
				continue
			}
			for _, item := range q.Items {
				if ids[item.ProductID] && target[lookupKey{date, item.SKU, item.Unit}] {
					sources = append(sources, basisHash([]any{q.ID, q.Version, q.Status, date, source, item.ProductID, item.SKU, item.Unit, item.Price}))
				}
			}
		}
	}
	slices.Sort(sources)
	return basisHash(sources)
}

func (w *Workspace) staleExplanation(c *conversation) string {
	if c.Basis == "" || c.Result == nil {
		return ""
	}
	current := w.conversationBasis(c)
	if c.Basis == current {
		return ""
	}
	before, after := strings.Split(c.Basis, "."), strings.Split(current, ".")
	reasons := []string{"商品规格、阶梯价或库存已变化，请重新核价。", "关联报价已更新或已转订单，请核对最新版本。", "历史价格依据已变化，请重新核对当日单价。", "客户资料已变化，请核对收件人后重新生成。", "客户偏好已变化，请重新生成回复。"}
	if len(before) == len(reasons)+1 && len(after) == len(before) && before[0] == after[0] {
		for i, reason := range reasons {
			if before[i+1] != after[i+1] {
				return reason
			}
		}
	}
	return "询价依据已变化，请重新核价。"
}
