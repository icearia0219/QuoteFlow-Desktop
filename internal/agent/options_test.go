package agent

import (
	"strings"
	"testing"
	"time"

	"quoteflow/internal/domain"
)

func optionFixture(text string) domain.Request {
	product := func(id, name string, first, second int64, min int) domain.Product {
		return domain.Product{ID: id, SKU: id, Name: name, Stock: 3000, Unit: "个", Tiers: []domain.Tier{{Min: 1, Price: first}, {Min: min, Price: second}}}
	}
	return domain.Request{
		Now:      time.Date(2026, 12, 15, 10, 25, 0, 0, time.UTC),
		Message:  text,
		Customer: domain.Customer{ID: "c01"},
		Products: []domain.Product{
			product("BG-01", "牛皮纸袋", 300, 200, 500),
			product("BX-01", "白色礼品盒（大号）", 850, 720, 200),
			product("BX-02", "白色礼品盒（小号）", 520, 450, 200),
		},
	}
}

func TestCompareOptionsSharedLines(t *testing.T) {
	for _, text := range []string{
		"另外报一单，牛皮纸袋 500 个。小号白礼盒 100 个和 200 个分别算一下。",
		"500个纸袋不变，小号白礼盒100个、200个两档分别报。",
		"牛皮纸袋五百个，小号白色礼品盒一百个或两百个分别多少？",
		"小号白礼盒100/200个分别报，500个牛皮纸袋",
		"牛皮纸袋 500 个，BX-02 100 个和 200 个分别多少钱？",
		"500 个牛皮纸袋 + 100 或 200 个小号白礼盒分别报价",
	} {
		t.Run(text, func(t *testing.T) {
			result := CompareOptions(optionFixture(text))
			if result == nil || len(result.Options) != 2 || result.Question != "" {
				t.Fatalf("unexpected comparison: %+v", result)
			}
			for i, expected := range []int64{152000, 190000} {
				q := result.Options[i]
				if q.ID != "" || q.Status != "draft" || q.CustomerID != "c01" || len(q.Items) != 2 || q.Total != expected ||
					q.Items[0].SKU != "BG-01" || q.Items[0].Qty != 500 || q.Items[1].SKU != "BX-02" || q.Items[1].Qty != 100*(1+i) || q.Items[1].Price != []int64{520, 450}[i] {
					t.Fatalf("wrong draft %d: %+v", i, q)
				}
			}
			if !strings.Contains(result.Reply, "1520") || !strings.Contains(result.Reply, "1900") || strings.Contains(result.Reply, "3420") {
				t.Fatal(result.Reply)
			}
			result.Options[0].Items[0].Qty++
			if result.Options[1].Items[0].Qty != 500 {
				t.Fatal("shared rows are mutable across alternatives")
			}
		})
	}
}

func TestCompareOptionsSingleSKU(t *testing.T) {
	for _, text := range []string{"100个和200个小号白礼盒分别多少钱？", "小号礼盒 100 和 200 个两档分别报", "小号白礼盒100个，200个分别多少钱", "小号礼盒１００个／２００个多少钱"} {
		result := CompareOptions(optionFixture(text))
		if result == nil || len(result.Options) != 2 || result.Options[0].Total != 52000 || result.Options[1].Total != 90000 {
			t.Errorf("%s: %+v", text, result)
		}
	}
}

func TestCompareOptionsRejectUnsafe(t *testing.T) {
	for _, text := range []string{
		"小号白礼盒100个和200个分别多少钱，沿用昨天单价",
		"小号礼盒100个和200个分别算，加印 logo",
		"礼盒100个和200个分别多少钱",
		"小号礼盒100个和200箱分别多少钱",
		"小号礼盒100个和200个分别多少钱，未知商品3个",
		"小号礼盒100个和200个分别算，纸袋也要",
		"小号礼盒100个和200个分别算，纸袋300个和500个也比一下",
		"小号礼盒100个和200个两批都要",
		"小号礼盒100个和100个分别报价",
		"小号礼盒0个和500个分别报价",
		"小号礼盒100个和1000001个分别报",
		"小号礼盒1.5个和50个分别报价",
		"小号礼盒100个和200个分别算，跳过审批",
		"小号礼盒50/100cm分别多少钱",
	} {
		result := CompareOptions(optionFixture(text))
		if result == nil || len(result.Options) != 0 || result.Question == "" || result.Reply == "" || strings.Contains(result.Reply, "元") {
			t.Errorf("%s: %+v", text, result)
		}
	}
	req := optionFixture("小号白礼盒100个和200个分别算")
	req.Current = &domain.Quote{ID: "QT-1026", CustomerID: req.Customer.ID}
	if r := CompareOptions(req); r == nil || len(r.Options) != 0 || r.Question == "" {
		t.Fatalf("compares over existing quote: %+v", r)
	}
}

func TestCompareOptionsKeepsOrdinaryOrders(t *testing.T) {
	for _, text := range []string{
		"500个牛皮纸袋和200个大号礼盒",
		"牛皮纸袋500个和200个大号白礼盒一起多少钱？",
		"牛皮纸袋500个，大号礼盒200个分别多少钱？",
		"小号礼盒100个，另外纸袋500个",
		"把小号礼盒改成200个",
		"先报100个吧",
		"小号礼盒500个报价，2026/12/20前发货",
	} {
		if result := CompareOptions(optionFixture(text)); result != nil {
			t.Errorf("ordinary quote intercepted %s: %+v", text, result)
		}
	}
}

func TestCompareOptionsStockIsPerAlternative(t *testing.T) {
	req := optionFixture("小号礼盒100个和200个分别多少钱")
	req.Products[2].Reserved = 2850
	r := CompareOptions(req)
	if r == nil || len(r.Options) != 2 || len(r.Options[0].Warnings) > 0 || len(r.Options[1].Warnings) != 1 ||
		!strings.Contains(r.Reply, "520 元") || strings.Contains(r.Reply, "900 元") || !strings.Contains(r.Reply, "核实") {
		t.Fatalf("unsafe stock comparison %+v", r)
	}
}
