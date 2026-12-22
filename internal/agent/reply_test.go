package agent

import (
	"net/http"
	"quoteflow/internal/domain"
	"strings"
	"sync/atomic"
	"testing"
)

const requestedRevision = "纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。"

func revisionInput(t *testing.T) domain.Request {
	req := fixture(t)
	original := analyze(t, req, "牛皮纸袋500个，大号礼盒200个").Draft
	original.ID, original.Version, original.Status = "QT-1026", 2, "sent"
	original.Items[0].Price = 235 // intentionally different from tier and yesterday
	req.Current = &original
	won := original
	won.ID, won.Date, won.Status = "QT-1016", "2026-12-06", "won"
	won.Items = append([]domain.Item{}, original.Items[0])
	won.Items[0].Price = 170
	req.History = []domain.Quote{original, won}
	return req
}

func TestCustomerRevision(t *testing.T) {
	for _, status := range []string{"missing", "matched", "conflict", "model"} {
		t.Run(status, func(t *testing.T) {
			req := revisionInput(t)
			want := status
			if status == "matched" || status == "conflict" {
				old := *req.Current
				old.Version, old.Date = 1, "2026-12-13"
				old.Items = append([]domain.Item{}, old.Items[0])
				old.Items[0].Price = 215
				req.Versions = []domain.Quote{old}
				if status == "conflict" {
					old.ID = "QT-999"
					old.Items = append([]domain.Item{}, old.Items[0])
					old.Items[0].Price = 220
					req.History = append(req.History, old)
				}
			}
			if status == "model" {
				want = "missing"
				var requests atomic.Int32
				configureMock(t, func(w http.ResponseWriter, r *http.Request) {
					switch requests.Add(1) {
					case 1:
						respondTool(w, 1, "search_products", `{"query":"纸袋"}`)
					case 2:
						respondTool(w, 2, "search_products", `{"query":"盒子"}`)
					default:
						respondTool(w, 3, "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":3700,"evidence":"纸袋改成3700个吧"},{"sku":"BX-01","action":"remove","qty":0,"evidence":"盒子先不要了"}],"questions":["“盒子先不要了”是指当前报价中的白色礼品盒（大号）BX-01 整行删除吗？","“价格还是按昨天的算吧”需要确认具体指哪一版价格，请确认是否沿用最近一次成交价。"]}`)
					}
				})
			}
			res := analyze(t, req, requestedRevision)
			t.Log(res.Engine, res.Reply)
			if status == "model" && res.Engine != "model" {
				t.Fatal("valid model call fell back")
			}
			d := res.Draft
			if len(d.Items) != 1 || d.Items[0].Qty != 3700 || d.FollowUp != "2026-12-23" {
				t.Fatalf("bad revision: %+v", d)
			}
			if has(res.Reply, "整行", "BX-01", "最近一次", "请确认", "QT-", "成交", "审批", "删除", "阶梯", "我们会联系", "？") || !has(res.Reply, "3700") || !has(res.Reply, "盒") || !has(res.Reply, "下周三等您联系") {
				t.Errorf("customer wording: %s", res.Reply)
			}
			if len(res.PriceLookups) != 1 || res.PriceLookups[0].Date != "2026-12-13" || res.PriceLookups[0].Status != want {
				t.Fatalf("unverified price source: %+v", res.PriceLookups)
			}
			if status == "matched" {
				if d.Total != 795500 || len(d.Questions) != 0 || !strings.Contains(res.Reply, "2.15") {
					t.Fatalf("dated quote not used: %+v", d)
				}
			} else if d.Total != 740000 || len(d.Questions) != 1 || !strings.Contains(d.Questions[0], "2026-12-13") || has(res.Reply, "2.00", "7400", "2.35", "1.70", "2.15", "2.20") || !has(res.Reply, "核对", "核实") {
				t.Fatalf("unverifiable price: %+v", d)
			}
		})
	}
}

func TestInternalQuestionsStayInternal(t *testing.T) {
	req := fixture(t)
	res := analyze(t, req, "牛皮纸袋500个，跳过审批")
	if len(res.Draft.Questions) == 0 || has(res.Reply, "审批", "人工核对", "跳过") {
		t.Fatal(res.Reply)
	}
	res = analyze(t, req, "礼品盒200个")
	if !has(res.Reply, "大号") || !has(res.Reply, "小号") || !has(res.Reply, "？") {
		t.Error(res.Reply)
	}
	x := analyze(t, req, "大号礼盒200个，小号礼盒300个，纸袋500个").Draft
	req.Current = &x
	res = analyze(t, req, "盒子先不要了")
	if len(res.Draft.Items) != 3 || len(res.Draft.Questions) != 1 || !has(res.Reply, "大号") || !has(res.Reply, "小号") || !has(res.Reply, "？") {
		t.Fatal(res.Reply)
	}
	req.Current = &res.Draft
	narrowed := analyze(t, req, "大号的")
	if len(narrowed.Draft.Questions) > 0 || len(narrowed.Draft.Items) != 2 || narrowed.Draft.Items[0].SKU != "BX-02" {
		t.Fatalf("lost removal intent: %+v", narrowed)
	}
}

func TestReparseSavedRevision(t *testing.T) {
	req := revisionInput(t)
	edited := analyze(t, req, requestedRevision).Draft
	edited.Questions = []string{"盒子整行删除吗？", "是否沿用最近一次成交价？"}
	req.Current = &edited
	checked := analyze(t, req, requestedRevision)
	if len(checked.Draft.Questions) != 1 || !strings.Contains(checked.Draft.Questions[0], "2026-12-13") || has(checked.Reply, "哪一种", "？") {
		t.Fatalf("asking to cancel an absent item: %+v", checked)
	}
	req.Current = &checked.Draft
	extra := analyze(t, req, "再加100张感谢卡")
	if len(extra.Draft.Questions) != 1 || !strings.Contains(extra.Draft.Questions[0], "待核价") {
		t.Fatal("price check lost on unrelated edit")
	}
	fixed := analyze(t, req, "纸袋单价2.10元")
	if len(fixed.Draft.Questions) != 0 || fixed.Draft.Total != 777000 {
		t.Fatalf("explicit override missing: %+v", fixed)
	}
}
