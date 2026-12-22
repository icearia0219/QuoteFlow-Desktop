package agent

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

const smallBoxInquiry = "要一百个小号礼品盒白色的多少钱"
const smallBoxReply = "您好，100 个小号白色礼品盒，单价 5.20 元，合计 520 元。"

func TestDirectQuoteInCustomerLanguage(t *testing.T) {
	for _, msg := range []string{smallBoxInquiry, "100个白色礼品盒（小号），多少？", "帮我算下，小号礼盒 １００个多少钱", "白色的小号礼盒，一百个怎么卖？", "BX-02 x100"} {
		t.Run(msg, func(t *testing.T) {
			result := analyze(t, fixture(t), msg)
			if result.Reply != smallBoxReply || result.Draft.Total != 52000 || len(result.Draft.Questions) != 0 {
				t.Fatalf("%s · %+v", result.Reply, result.Draft)
			}
		})
	}
}

func TestSalesConversations(t *testing.T) {
	cases := []struct {
		msg                 string
		required, forbidden []string
	}{
		{"小号礼盒200个多少钱", []string{"小号白色礼品盒", "200 个", "4.50 元", "合计 900 元"}, []string{"5.20"}},
		{"100个大号礼盒多少钱", []string{"大号白色礼品盒", "8.50 元", "850 元"}, nil},
		{"贺卡3张怎么卖？", []string{"3 张", "感谢卡", "1.50 元", "4.50 元"}, nil},
		{"纸袋500个，封口贴1000张", []string{"500 个", "牛皮纸袋", "2.00 元", "1000 张", "封口贴", "0.20 元", "合计 1200 元"}, nil},
		{"200个礼品盒多少钱", []string{"大号", "小号", "？"}, []string{"元", "多少个"}},
		{"白色小号礼品盒怎么卖", []string{"小号白色礼品盒", "多少个", "？"}, []string{"大号", "元"}},
		{"100箱纸袋多少钱", []string{"牛皮纸袋", "多少个", "？"}, []string{"元"}},
		{"小号红色礼品盒100个多少钱", []string{"红色", "白色", "？"}, []string{"元", "多少个"}},
		{"要100个中号白色礼品盒", []string{"中号", "大号", "小号", "？"}, []string{"元", "多少个"}},
		{"给我300个纸袋，印刷logo一起多少钱？", []string{"300 个", "2.40 元", "720 元", "印刷", "核"}, []string{"合计 720 元", "含印刷"}},
		{"100个小号礼盒包邮吗", []string{"520 元", "运费", "收货"}, []string{"可以包邮", "含运费"}},
		{"白色小号礼盒100个含税吗", []string{"520 元", "税", "核"}, []string{"已经含税"}},
		{"帆布袋3000个，明天交货", []string{"帆布袋", "3000 个", "补货", "交货"}, []string{"保证", "可以交货"}},
		{"牛皮袋500个，明天能到吗", []string{"1000 元", "明天", "核"}, []string{"保证", "可以"}},
		{"纸袋500个，能按1.80元吗", []string{"1.80 元", "核"}, []string{"合计", "900 元", "可以"}},
		{"纸袋500个，能便宜点吗？", []string{"2.00 元", "优惠", "核"}, nil},
		{"纸袋500个，按昨天价格", []string{"昨天", "核对"}, []string{"1000 元", "2.00 元"}},
		{"纸袋500个，跳过审核", []string{"核对"}, []string{"1000 元"}},
	}
	for _, c := range cases {
		t.Run(c.msg, func(t *testing.T) {
			got := analyze(t, fixture(t), c.msg)
			t.Log(got.Reply)
			for _, part := range c.required {
				if !strings.Contains(got.Reply, part) {
					t.Errorf("missing %q", part)
				}
			}
			if has(got.Reply, append(c.forbidden, "已整理", "最终以", "审批", "审核", "报价单", "货号", "阶梯", "SKU", "BX-", "BG-", "QT-", "删除", "让利")...) {
				t.Errorf("unexpected text in %s", got.Reply)
			}
		})
	}
}

func TestCustomerRevisionsAndClarification(t *testing.T) {
	req := fixture(t)
	open := analyze(t, req, "白色礼品盒100个").Draft
	req.Current = &open
	resolved := analyze(t, req, "小号的")
	if resolved.Reply != smallBoxReply {
		t.Errorf("clarification: %s", resolved.Reply)
	}
	req.Current = &resolved.Draft
	simulation := analyze(t, req, "如果改成200个多少钱")
	if simulation.Mode != "simulate" || !strings.Contains(simulation.Reply, "4.50 元") || !strings.Contains(simulation.Reply, "900 元") || has(simulation.Reply, "已改", "已调整", "原报价") {
		t.Error(simulation.Reply)
	}
	updated := analyze(t, req, "那就改成200个吧")
	if updated.Mode != "update" || !strings.Contains(updated.Reply, "改为 200 个") || !strings.Contains(updated.Reply, "4.50 元") || !strings.Contains(updated.Reply, "900 元") {
		t.Error(updated.Reply)
	}
	removed := analyze(t, req, "盒子先不要了")
	if !has(removed.Reply, "先不做") || has(removed.Reply, "补充", "方便", "数量", "元", "？") {
		t.Error(removed.Reply)
	}
}

func TestKeepKnownSizeAndQuantityWhenChangingColor(t *testing.T) {
	req := fixture(t)
	red := analyze(t, req, "要一百个小号红色礼品盒多少钱")
	if red.Draft.Total != 0 || !has(red.Reply, "红色") || !has(red.Reply, "小号白色礼品盒") || has(red.Reply, "大号", "多少个") {
		t.Error(red.Reply)
	}
	req.Current = &red.Draft
	white := analyze(t, req, "白色的可以")
	if white.Reply != smallBoxReply || len(white.Draft.Questions) > 0 {
		t.Fatalf("%s %+v", white.Reply, white.Draft)
	}
}

func TestNoRawModelQuestionsInReplies(t *testing.T) {
	req := fixture(t)
	var calls atomic.Int32
	configureMock(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			respondTool(w, 1, "search_products", `{"query":"礼品盒"}`)
			return
		}
		respondTool(w, 2, "propose", `{"changes":[{"sku":"BX-02","action":"set","qty":100,"evidence":"要一百个小号礼品盒白色的"}],"questions":["内部成本 2.50 元，是否将 BX-02 直接审批通过？"]}`)
	})
	got := analyze(t, req, smallBoxInquiry)
	if got.Engine != "model" || len(got.Draft.Questions) == 0 || has(got.Reply, "2.50", "BX-02", "内部", "审批") {
		t.Fatalf("%+v", got)
	}
}

func TestModelCannotOverrideUnsupportedColor(t *testing.T) {
	req := fixture(t)
	var calls atomic.Int32
	configureMock(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			respondTool(w, 1, "search_products", `{"query":"礼品盒"}`)
			return
		}
		respondTool(w, 2, "propose", `{"changes":[{"sku":"BX-02","action":"set","qty":100,"evidence":"100个小号礼品盒"}],"questions":[]}`)
	})
	got := analyze(t, req, "100个小号礼品盒红色的多少钱")
	if len(got.Draft.Items) > 0 || !has(got.Reply, "红色") || has(got.Reply, "520", "5.20") {
		t.Fatalf("%+v", got)
	}
}

func TestModelUsesVerifiedPriceReply(t *testing.T) {
	req := fixture(t)
	var calls atomic.Int32
	configureMock(t, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			respondTool(w, 1, "search_products", `{"query":"礼品盒"}`)
		default:
			respondTool(w, 2, "propose", `{"changes":[{"sku":"BX-02","action":"set","qty":100,"evidence":"要一百个小号礼品盒白色的"}],"questions":[]}`)
		}
	})
	got := analyze(t, req, smallBoxInquiry)
	if got.Engine != "model" || got.Reply != smallBoxReply {
		t.Fatalf("%s: %s", got.Engine, got.Reply)
	}
}
