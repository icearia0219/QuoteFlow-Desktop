package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"quoteflow/internal/domain"
)

func fragmentRequest() domain.Request {
	w := seed(true)
	return domain.Request{Products: w.Products, Customer: w.Customers[0], Now: time.Date(2026, 12, 15, 17, 0, 0, 0, zone)}
}

func runFragments(t *testing.T, req domain.Request, parts ...string) domain.Result {
	t.Helper()
	req.Message = strings.Join(parts, "，")
	res, err := analyzeFragments(context.Background(), req, parts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestFragmentsRevisionThenDate(t *testing.T) {
	req := fragmentRequest()
	first := runFragments(t, req, "100 个小号白色礼品盒").Draft
	if first.Total != 52000 {
		t.Fatal(first)
	}
	history := runFragments(t, req, "小号白色礼品盒100个").Draft
	history.ID, history.Date, history.Status = "yesterday", "2026-12-14", "sent"
	history.Items[0].Price = 480
	history.Total = 48000
	req.History = []domain.Quote{history}
	for _, tc := range []struct {
		name    string
		current *domain.Quote
		parts   []string
	}{
		{"new", nil, []string{"100 小号白色礼品盒", "改成200个吧", "按昨天的价"}},
		{"existing", &first, []string{"改成200个吧", "按昨天的价"}},
		{"clarification", nil, []string{"礼盒", "白色小号", "100个", "改成200个吧", "按昨天的价"}},
		{"revisionWithConditions", nil, []string{"礼盒", "白色小号", "100个", "这周不用催我", "改成200个吧", "按昨天的价", "下周三我联系你"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req.Current = tc.current
			got := runFragments(t, req, tc.parts...)
			q := got.Draft
			if len(q.Items) != 1 || q.Items[0].SKU != "BX-02" || q.Items[0].Qty != 200 || q.Items[0].Price != 480 || q.Total != 96000 || len(q.Questions) > 0 ||
				len(got.PriceLookups) != 1 || got.PriceLookups[0].Date != "2026-12-14" || got.PriceLookups[0].Status != "matched" {
				t.Fatalf("unexpected result %+v", got)
			}
			if tc.name == "revisionWithConditions" && (!q.AwaitCustomer || q.FollowUp != "2026-12-23") {
				t.Fatalf("lost schedule: %+v", q)
			}
		})
	}
	if first.Items[0].Qty != 100 || first.Items[0].Price != 520 {
		t.Fatalf("changed original: %+v", first)
	}
}

func TestFragmentsDetails(t *testing.T) {
	req := fragmentRequest()
	for _, tc := range []struct {
		parts []string
		total int64
	}{
		{[]string{"礼盒", "白色小号", "100 个"}, 52000},
		{[]string{"100个", "礼盒", "白色小号"}, 52000},
		{[]string{"礼盒", "白色", "小号", "100 个"}, 52000},
		{[]string{"礼盒", "白色小号", "100 个多少钱"}, 52000},
		{[]string{"礼盒", "白色小号", "100 个", "改成200个吧"}, 90000},
		{[]string{"封口贴", "1000 张"}, 20000},
		{[]string{"牛皮纸袋", "500 个", "小号礼盒", "100 个"}, 152000},
	} {
		t.Run(strings.Join(tc.parts, "-"), func(t *testing.T) {
			got := runFragments(t, req, tc.parts...)
			if got.Draft.Total != tc.total || len(got.Draft.Questions) > 0 || got.Comparison != nil {
				t.Fatalf("got=%+v", got)
			}
		})
	}
}

func TestFragmentsComparisonAndPreferences(t *testing.T) {
	req := fragmentRequest()
	parts := []string{"牛皮纸袋 500 个", "小号白礼盒 100 个和 200 个分别算一下", "先说单价"}
	got := runFragments(t, req, parts...)
	if got.Comparison == nil || len(got.Comparison.Options) != 2 || got.Comparison.Options[0].Total != 152000 || got.Comparison.Options[1].Total != 190000 {
		t.Fatalf("got=%+v", got)
	}
	w := seed(true)
	applyPreferences(&w, req.Customer.ID, &got, strings.Join(parts, "。"))
	if strings.Index(got.Reply, "5.20") < 0 || strings.Index(got.Reply, "5.20") > strings.Index(got.Reply, "1520") {
		t.Fatalf("lost presentation preference: %s", got.Reply)
	}
}

func TestFragmentsSplitComparison(t *testing.T) {
	req := fragmentRequest()
	got := runFragments(t, req, "小号白礼盒", "100个和200个分别算一下")
	if got.Comparison == nil || len(got.Comparison.Options) != 2 || got.Comparison.Options[0].Total != 52000 || got.Comparison.Options[1].Total != 90000 {
		t.Fatalf("got=%+v", got)
	}
	got = runFragments(t, req, "小号白礼盒", "100个和200个分别算一下", "对，按昨天的单价")
	if got.Comparison == nil || got.Comparison.Question == "" || len(got.Comparison.Options) > 0 {
		t.Fatalf("comparison discarded condition: %+v", got)
	}
}

func TestFragmentsAmbiguity(t *testing.T) {
	req := fragmentRequest()
	got := runFragments(t, req, "大号礼盒100个", "小号白礼盒100个", "改成200个吧")
	if len(got.Draft.Questions) == 0 || strings.Contains(got.Reply, "元") {
		t.Fatalf("unclear target: %+v", got)
	}
	got = runFragments(t, req, "礼盒", "白色小号", "100个按昨天的价")
	if len(got.Draft.Questions) == 0 || len(got.PriceLookups) == 0 || got.PriceLookups[0].Status != "missing" || strings.Contains(got.Reply, "520") {
		t.Fatalf("missing price: %+v", got)
	}
}

func TestFragmentsCatalogIndependent(t *testing.T) {
	req := fragmentRequest()
	req.Products = []domain.Product{{ID: "x", Name: "会务手册", SKU: "CAT-101", Stock: 500, Unit: "册", Tiers: []domain.Tier{{Min: 1, Price: 610}, {Min: 150, Price: 580}}}}
	got := runFragments(t, req, "会务手册", "100册", "改成200册吧", "先说总价")
	if len(got.Draft.Items) != 1 || got.Draft.Items[0].SKU != "CAT-101" || got.Draft.Total != 116000 || len(got.Draft.Questions) > 0 {
		t.Fatalf("unexpected quote: %+v", got)
	}
}

func TestFragmentsNoInconsistentHistoricalTotal(t *testing.T) {
	req := fragmentRequest()
	old := runFragments(t, req, "小号礼盒100个").Draft
	old.ID, old.Date, old.Status = "last", "2026-12-14", "sent"
	req.History = []domain.Quote{old}
	got := runFragments(t, req, "小号礼盒100个", "按昨天的价格", "改成200个")
	if len(got.Draft.Questions) == 0 || strings.Contains(got.Reply, "元") {
		t.Fatalf("dated price and changed tier need review: %+v", got)
	}
}

func TestFragmentsConversationPreferences(t *testing.T) {
	w := seed(true)
	at := time.Date(2026, 12, 15, 17, 0, 0, 0, zone)
	c := &conversation{CustomerID: w.Customers[0].ID}
	for i, text := range []string{"礼盒", "白色小号", "100个", "这周不用催我", "先说总价", "改成200个吧"} {
		id := string(rune('A' + i))
		w.Messages = append(w.Messages, inboxMessage{ID: id, Channel: "web", RoomID: "test", CustomerID: c.CustomerID, Text: text, CreatedAt: at.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano), Status: "open"})
		c.Sources = append(c.Sources, id)
		c.Latest = id
	}
	got, status, err := w.suggestion(context.Background(), c)
	if err != nil || got == nil || status != "ready" || got.Draft.Total != 90000 || !strings.Contains(got.Reply, "900") || strings.Index(got.Reply, "900") > strings.Index(got.Reply, "4.50") {
		t.Fatalf("missing preference on full conversation: %s %+v, %v", status, got, err)
	}
}
