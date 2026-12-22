package domain

// PriceFor returns the applicable unit price in fen, or zero for a quantity
// outside the catalog. Matching by highest threshold also tolerates unsorted imports.
func (p Product) PriceFor(qty int) int64 {
	min := 0
	var price int64
	for _, tier := range p.Tiers {
		if tier.Min > min && tier.Min <= qty {
			min, price = tier.Min, tier.Price
		}
	}
	return price
}
