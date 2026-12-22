package agent

import (
	"testing"

	"quoteflow/internal/domain"
)

func TestLookupDatedPrice(t *testing.T) {
	req := fixture(t)
	product := req.Products[0]
	const yesterday = "2026-12-13"
	quote := func(id, date, status string, version int, price int64) domain.Quote {
		return domain.Quote{
			ID: id, CustomerID: req.Customer.ID, Date: date, Status: status, Version: version,
			Items: []domain.Item{{ProductID: product.ID, SKU: product.SKU, Unit: product.Unit, Qty: 500, Price: price}},
		}
	}
	lookup := func(current []domain.Quote, versions ...domain.Quote) domain.PriceLookup {
		snapshot := req
		snapshot.History, snapshot.Versions = current, versions
		return lookupDatedPrice(snapshot, product, yesterday)
	}
	t.Run("mark time in Shanghai beats document date, invalid or future sends are excluded", func(t *testing.T) {
		old := quote("D", "2026-12-10", "won", 1, 183)
		old.SentAt = "2026-12-12T16:05:00Z"
		later := quote("E", yesterday, "sent", 1, 210)
		later.SentAt = "2026-12-14T10:00:00+08:00"
		got := lookup([]domain.Quote{later}, old)
		if got.Status != "matched" || got.Price != 183 || got.Sources[0].Basis != "sent" {
			t.Fatal(got)
		}
		for _, stamp := range []string{"broken", "2026-12-14T12:00:00+08:00"} {
			later.SentAt = stamp
			got := lookup([]domain.Quote{later})
			if got.Status != "missing" || len(got.Sources) != 0 {
				t.Fatal("untrusted marker", got)
			}
		}
		later.SentAt = ""
		got = lookup([]domain.Quote{later})
		if got.Status != "matched" || got.Sources[0].Basis != "quote" {
			t.Fatal("legacy fallback", got)
		}
	})
	// Editing the same quote must not make its unsaved price authoritative.
	edited := quote("A", yesterday, "sent", 2, 999)
	req.Current = &edited
	sent := quote("A", yesterday, "sent", 1, 179)
	won := quote("B", yesterday, "won", 1, 179)
	today := quote("A", "2026-12-14", "sent", 2, 200)
	older := quote("C", "2026-12-06", "won", 1, 190)

	t.Run("archived price beats current quote and unrelated sale", func(t *testing.T) {
		got := lookup([]domain.Quote{older, today}, sent)
		if got.Status != "matched" || got.Price != 179 || got.Date != yesterday || got.SKU != product.SKU || got.Unit != product.Unit || got.Name != product.Name || len(got.Sources) != 1 {
			t.Fatalf("wrong historical match: %+v", got)
		}
		source := got.Sources[0]
		if source.ID != "A" || source.Version != 1 || source.Price != 179 || source.Date != yesterday || source.Status != "sent" {
			t.Fatalf("missing archived evidence: %+v", source)
		}
	})
	t.Run("same amount across sources is unambiguous", func(t *testing.T) {
		got := lookup([]domain.Quote{won, sent}, sent)
		if got.Status != "matched" || got.Price != 179 || len(got.Sources) != 2 {
			t.Fatalf("unexpected match or duplicate: %+v", got)
		}
	})
	t.Run("same day revisions with different prices require review", func(t *testing.T) {
		got := lookup([]domain.Quote{quote("A", yesterday, "sent", 2, 200), won}, sent)
		if got.Status != "conflict" || got.Price != 0 || len(got.Sources) != 3 {
			t.Fatalf("must keep both versions and the sale: %+v", got)
		}
	})
	t.Run("references are not the requested price", func(t *testing.T) {
		got := lookup([]domain.Quote{older, today, quote("D", "2026-12-15", "won", 1, 280)},
			quote("E", "2026-12-12", "sent", 1, 201), quote("F", "2026-12-11", "won", 1, 170))
		if got.Status != "missing" || got.Price != 0 || len(got.Sources) != 3 ||
			got.Sources[0].ID != "A" || got.Sources[1].ID != "E" || got.Sources[2].ID != "F" {
			t.Fatalf("expected only the three nearest usable references: %+v", got)
		}
	})
	t.Run("scope and validity", func(t *testing.T) {
		differentCustomer := quote("C", yesterday, "won", 1, 199)
		differentCustomer.CustomerID = "another customer"
		differentItem := quote("D", yesterday, "sent", 1, 199)
		differentItem.Items[0].ProductID = "another product"
		differentSKU := quote("E", yesterday, "won", 1, 199)
		differentSKU.Items[0].SKU = "OTHER"
		differentUnit := quote("F", yesterday, "won", 1, 199)
		differentUnit.Items[0].Unit = "箱"
		excluded := []domain.Quote{differentCustomer, differentItem, differentSKU, differentUnit,
			quote("G", yesterday, "sent", 1, 0), quote("H", yesterday, "won", 1, maxUnitPrice+1),
			quote("I", "2026-11-31", "won", 1, 199)}
		for _, status := range []string{"draft", "pending", "approved", "lost"} {
			excluded = append(excluded, quote(status, yesterday, status, 1, 199))
		}
		got := lookup(excluded, excluded...)
		if got.Status != "missing" || got.Price != 0 || len(got.Sources) != 0 {
			t.Fatalf("ineligible price leaked: %+v", got)
		}
	})
}
