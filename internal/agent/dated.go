package agent

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

// A dated price needs a saved quote the customer could have seen. The editor's
// current snapshot can include unsaved changes, even to an existing quote.
func lookupDatedPrice(req domain.Request, p domain.Product, date string) domain.PriceLookup {
	out := domain.PriceLookup{SKU: p.SKU, Name: p.Name, Unit: p.Unit, Date: date, Status: "missing", Sources: []domain.PriceSource{}}
	target, err := time.Parse(time.DateOnly, date)
	today := req.Now.Format(time.DateOnly)
	if err != nil || date > today || req.Customer.ID == "" || p.ID == "" || p.SKU == "" {
		return out
	}
	type version struct {
		id     string
		number int
	}
	seen := map[version]bool{}
	type reference struct {
		source   domain.PriceSource
		distance time.Duration
	}
	var nearby []reference
	for _, quotes := range [][]domain.Quote{req.History, req.Versions} {
		for _, q := range quotes {
			dateKey, basis := q.ReferenceDay(req.Now)
			if dateKey == "" || dateKey > today || q.CustomerID != req.Customer.ID || (q.Status != "sent" && q.Status != "won") || q.Date > today ||
				(dateKey != date && out.Status != "missing") {
				continue
			}
			i := itemAt(q.Items, p.ID)
			if i < 0 {
				continue
			}
			row := q.Items[i]
			if row.SKU != p.SKU || row.Unit != p.Unit || row.Price <= 0 || row.Price > maxUnitPrice {
				continue
			}
			day, err := time.Parse(time.DateOnly, dateKey)
			key := version{q.ID, q.Version}
			if err != nil || seen[key] {
				continue
			}
			seen[key] = true
			source := domain.PriceSource{ID: q.ID, Version: q.Version, Date: dateKey, Basis: basis, Status: q.Status, Price: row.Price}
			if dateKey != date {
				nearby = append(nearby, reference{source, target.Sub(day).Abs()})
				continue
			}
			out.Sources = append(out.Sources, source)
			if out.Status == "missing" {
				out.Status, out.Price = "matched", row.Price
			} else if out.Price != row.Price {
				out.Status, out.Price = "conflict", 0
			}
		}
	}
	// Nearby offers are context for the seller only. Never apply them as the
	// customer's requested price or prefer a sale over a conflicting quote.
	if out.Status == "missing" {
		slices.SortFunc(nearby, func(a, b reference) int {
			return cmp.Or(cmp.Compare(a.distance, b.distance), byQuoteDate(a.source, b.source))
		})
		for _, r := range nearby[:min(3, len(nearby))] {
			out.Sources = append(out.Sources, r.source)
		}
	}
	slices.SortFunc(out.Sources, byQuoteDate)
	return out
}

const disputedPrice = "客户所述单价与当日报价不符"

// The carried price on a pending line is an estimate. Even “单价不变” cannot
// turn it into a verified offer. Recheck the original absolute date on an edit.
func recheckPendingPrice(req domain.Request, changes []change, question string) bool {
	for i := range changes {
		c := &changes[i]
		if old, ok := bySKU(req.Products, c.replaces); ok && strings.HasPrefix(question, "待核价「"+old.Name+"」") {
			return true
		}
		p, ok := bySKU(req.Products, c.SKU)
		if !ok {
			continue
		}
		tail, matched := strings.CutPrefix(question, "待核价「"+p.Name+"」")
		if !matched {
			continue
		}
		if c.Action == "remove" || c.Price > 0 || c.PriceDate != "" || c.catalogPrice {
			return true
		}
		date, _, ok := strings.Cut(tail, " ")
		if _, err := time.Parse(time.DateOnly, date); !ok || err != nil || date > req.Now.Format(time.DateOnly) || c.Price != 0 {
			return false
		}
		c.PriceDate = date
		// Changing quantity alone cannot resolve a price disagreement.
		return !strings.Contains(question, disputedPrice)
	}
	return false
}

func byQuoteDate(a, b domain.PriceSource) int {
	return cmp.Or(cmp.Compare(b.Date, a.Date), cmp.Compare(a.ID, b.ID), cmp.Compare(b.Version, a.Version))
}
