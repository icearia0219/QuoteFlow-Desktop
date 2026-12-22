package domain

import "testing"

func TestThresholdBoundaries(t *testing.T) {
	p := Product{Tiers: []Tier{{Min: 500, Price: 200}, {Min: 1, Price: 300}, {Min: 300, Price: 240}}}
	for qty, want := range map[int]int64{-1: 0, 0: 0, 1: 300, 299: 300, 300: 240, 499: 240, 500: 200, 501: 200} {
		if got := p.PriceFor(qty); got != want {
			t.Fatalf("quantity %d cost %d, want %d", qty, got, want)
		}
	}
}
