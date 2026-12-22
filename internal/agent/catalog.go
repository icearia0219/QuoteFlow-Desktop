package agent

import (
	"regexp"
	"slices"
	"strings"

	"quoteflow/internal/domain"
)

type match struct {
	term     string
	products []domain.Product
}

var (
	sizeSuffix = regexp.MustCompile("[（(](?:加大|特大|超大|大|中|小|迷你)号[）)]")
	sizeInText = regexp.MustCompile("(?:加大|特大|超大|大|中|小|迷你)号")
)

func names(p domain.Product) []string {
	stem := strings.TrimSpace(sizeSuffix.ReplaceAllString(p.Name, ""))
	terms := []string{p.Name, p.SKU, stem}
	for _, suffix := range []string{"纸袋", "纸箱", "礼品盒", "帆布袋", "手提袋", "封口贴", "感谢卡"} {
		if strings.HasSuffix(stem, suffix) {
			terms = append(terms, suffix)
		}
	}
	if strings.HasSuffix(stem, "礼品盒") {
		terms = append(terms, "盒子", "礼盒")
	}
	return append(terms, p.Aliases...)
}

func wordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c == '-' || c == '_'
}

// Exact SKU matching avoids accidentally resolving BAG-0010 to BAG-001.
func termIndex(sentence, term string) int {
	if term == "" {
		return -1
	}
	for start := 0; start < len(sentence); {
		at := strings.Index(sentence[start:], term)
		if at < 0 {
			return -1
		}
		at += start
		end := at + len(term)
		if (at == 0 || !wordByte(term[0]) || !wordByte(sentence[at-1])) &&
			(end == len(sentence) || !wordByte(term[len(term)-1]) || !wordByte(sentence[end])) {
			return at
		}
		start = at + len(term)
	}
	return -1
}

func matchProducts(sentence string, products []domain.Product) match {
	type candidate struct {
		term string
		i, j int
		p    domain.Product
	}
	var hits []candidate
	for _, p := range products {
		hit := candidate{p: p}
		for _, name := range names(p) {
			term := normalize(name)
			if len(term) <= len(hit.term) {
				continue
			}
			if at := termIndex(sentence, term); at >= 0 {
				hit.term = term
				hit.i, hit.j = at, at+len(term)
			}
		}
		// Only derive “白盒” from an exact color + 礼品盒 catalog stem.
		// Keep explicit aliases first and don't read 黑白盒 as a white box.
		if hit.term == "" && strings.Contains(sentence, "盒") {
			stem := sizeSuffix.ReplaceAllString(p.Name, "")
			if color := colorInText.FindString(stem); color != "" && stem == color+"礼品盒" {
				short := strings.TrimSuffix(color, "色") + "盒"
				if at := termIndex(sentence, short); at >= 0 && !mixedColorPrefix.MatchString(sentence[:at]) {
					hit.term, hit.i, hit.j = short, at, at+len(short)
				}
			}
		}
		if hit.term != "" {
			hits = append(hits, hit)
		}
	}
	slices.SortStableFunc(hits, func(a, b candidate) int { return len(b.term) - len(a.term) })
	var result match
	if len(hits) == 0 {
		return result
	}
	result.term = hits[0].term
	spec := sizeInText.FindString(sentence)
	for _, h := range hits {
		if len(h.term) < len(result.term) && h.i >= hits[0].i && h.j <= hits[0].j {
			continue
		}
		if spec != "" && sizeInText.MatchString(h.p.Name) && sizeInText.FindString(h.p.Name) != spec {
			continue
		}
		result.products = append(result.products, h.p)
	}
	return result
}

func bySKU(catalog []domain.Product, sku string) (domain.Product, bool) {
	for _, p := range catalog {
		if sku != "" && strings.EqualFold(p.SKU, sku) {
			return p, true
		}
	}
	return domain.Product{}, false
}

func itemAt(items []domain.Item, id string) int {
	for i, line := range items {
		if line.ProductID == id {
			return i
		}
	}
	return -1
}

// Recent completed customer orders are stronger evidence than a later unfinished inquiry.
func historyFor(req domain.Request) []domain.Quote {
	var recent []domain.Quote
	for _, q := range req.History {
		if q.CustomerID == req.Customer.ID && q.Status != "lost" && len(q.Items) > 0 && (req.Current == nil || q.ID != req.Current.ID) {
			recent = append(recent, q)
		}
	}
	slices.SortStableFunc(recent, func(a, b domain.Quote) int {
		if (a.Status == "won") != (b.Status == "won") {
			if a.Status == "won" {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Date, a.Date)
	})
	return recent
}

func previousLine(req domain.Request, productID string) (domain.Item, bool) {
	if req.Current != nil {
		if i := itemAt(req.Current.Items, productID); i >= 0 {
			return req.Current.Items[i], true
		}
	}
	for _, q := range historyFor(req) {
		if i := itemAt(q.Items, productID); i >= 0 {
			return q.Items[i], true
		}
	}
	return domain.Item{}, false
}

func sameAsQuote(options []domain.Product, q *domain.Quote) []domain.Product {
	if q == nil {
		return options
	}
	var found []domain.Product
	for _, p := range options {
		if itemAt(q.Items, p.ID) >= 0 {
			found = append(found, p)
		}
	}
	if len(found) == 1 {
		return found
	}
	return options
}
