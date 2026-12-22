package agent

import (
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func TestClarifiedCancellationDoesNotInvertKeep(t *testing.T) {
	req := fixture(t)
	start := analyze(t, req, "大号礼盒200个，小号礼盒300个，纸袋500个").Draft
	req.Current = &start
	pending := analyze(t, req, "盒子这次先不要了").Draft
	for _, tc := range []struct {
		msg                  string
		keepLarge, keepSmall bool
	}{
		{"两种都要保留", true, true},
		{"都别取消了", true, true},
		{"保留大号，小号不要了", true, false},
		{"小号不要了，大号留着", true, false},
		{"只留小号的", false, true},
		{"大号的", false, true},
		{"小号的", true, false},
		{"两种都不要了", false, false},
	} {
		t.Run(tc.msg, func(t *testing.T) {
			req.Current = &pending
			out := analyze(t, req, tc.msg)
			d := out.Draft
			if len(d.Questions) != 0 || (itemAt(d.Items, "id-BX-01") >= 0) != tc.keepLarge || (itemAt(d.Items, "id-BX-02") >= 0) != tc.keepSmall || itemAt(d.Items, "id-BG-01") < 0 {
				t.Fatalf("result %d, questions=%v reply=%s", d.Total, d.Questions, out.Reply)
			}
			if tc.keepLarge && tc.keepSmall && has(out.Reply, "先不做", "取消", "删除") {
				t.Fatal(out.Reply)
			}
		})
	}
	req.Current = &start
	for _, msg := range []string{"大号礼盒别取消", "小号礼盒不要去掉", "先不取消纸袋"} {
		out := analyze(t, req, msg)
		if out.Draft.Total != start.Total || len(out.Draft.Items) != 3 || has(out.Reply, "先不做", "删除") {
			t.Errorf("%s -> %s", msg, out.Reply)
		}
	}
}

func TestFollowUpUnderNegation(t *testing.T) {
	req := fixture(t)
	original := analyze(t, req, "牛皮纸袋500个").Draft
	original.Status, original.FollowUp = "sent", "2026-12-16"
	req.Current = &original
	for _, tc := range []struct{ msg, when, reply string }{
		{"这周不用再催我了", "", "不打扰"},
		{"暂时不用跟进，等我消息", "", "不打扰"},
		{"请别再提醒我", "", "不打扰"},
		{"这周先别催我 下周三我来联系你", "2026-12-23", "下周三等您联系"},
		{"这周不用催我，我下周三再联系你", "2026-12-23", "下周三等您联系"},
		{"本周不用再跟进了，下周三我找你", "2026-12-23", "下周三等您联系"},
		{"这周不用再提醒了，下周三我再回复你", "2026-12-23", "下周三等您联系"},
		{"这周不用催我，下周三再联系我", "2026-12-23", "下周三再和您联系"},
	} {
		t.Run(tc.msg, func(t *testing.T) {
			out := analyze(t, req, tc.msg)
			if out.Mode != "followup" || out.Draft.Status != "sent" || out.Draft.FollowUp != tc.when || out.Draft.Total != 100000 || len(out.Draft.Questions) != 0 || !strings.Contains(out.Reply, tc.reply) || !strings.Contains(out.Reply, "不打扰") || has(out.Reply, "元", "？") {
				t.Fatalf("mode=%s date=%s questions=%v reply=%s", out.Mode, out.Draft.FollowUp, out.Draft.Questions, out.Reply)
			}
		})
	}
}

func TestUnresolvedDatedPriceSurvivesQuantityEdit(t *testing.T) {
	for _, status := range []string{"missing", "conflict"} {
		req := revisionInput(t)
		if status == "conflict" {
			for i, price := range []int64{210, 215} {
				old := *req.Current
				old.Version, old.Date = i+3, "2026-12-13"
				old.Items = append([]domain.Item{}, old.Items[0])
				old.Items[0].Price = price
				req.Versions = append(req.Versions, old)
			}
		}
		pending := analyze(t, req, requestedRevision).Draft
		req.Current = &pending
		req.Now = req.Now.AddDate(0, 0, 1)
		for _, msg := range []string{"3800个吧", "改成3800个，单价不变", "再加100个"} {
			t.Run(status+"/"+msg, func(t *testing.T) {
				out := analyze(t, req, msg)
				if len(out.Draft.Questions) != 1 || out.Draft.Total != 760000 || len(out.PriceLookups) != 1 || out.PriceLookups[0].Status != status || out.PriceLookups[0].Date != "2026-12-13" || !has(out.Reply, "核对", "核实") || has(out.Reply, "2.00", "7600", "昨天", "成交价") {
					t.Fatalf("total=%d q=%v lookup=%v reply=%s", out.Draft.Total, out.Draft.Questions, out.PriceLookups, out.Reply)
				}
			})
		}
	}
}

func TestConversationalUnitPrices(t *testing.T) {
	for _, tc := range []struct {
		msg    string
		fen    int64
		amount string
	}{
		{"500个纸袋，能按一块八吗", 180, "1.80"},
		{"纸袋500个，每个一元八角五分", 185, "1.85"},
		{"牛皮袋500个，单价1块8毛5分", 185, "1.85"},
		{"纸袋500个，单价按1元零5分", 105, "1.05"},
	} {
		t.Run(tc.msg, func(t *testing.T) {
			out := analyze(t, fixture(t), tc.msg)
			d := out.Draft
			if len(d.Items) != 1 || d.Items[0].Qty != 500 || d.Total != 500*tc.fen || !has(out.Reply, tc.amount) || !has(out.Reply, "核实") || has(out.Reply, "合计", "可以") {
				t.Fatalf("total=%d pending=%v reply=%s", d.Total, d.Questions, out.Reply)
			}
		})
	}
}

// Follow-up ownership must survive a later unrelated change but must switch
// when the customer expressly asks the salesperson to call again.
func TestFollowUpOwnerChanges(t *testing.T) {
	req := fixture(t)
	base := analyze(t, req, "牛皮纸袋500个").Draft
	base.FollowUp = "2026-12-16"
	req.Current = &base
	wait := analyze(t, req, "这周不用催我，下周三我联系你")
	if !wait.Draft.AwaitCustomer || wait.Draft.FollowUp != "2026-12-23" {
		t.Fatalf("customer-led day not recorded %+v", wait.Draft)
	}
	req.Current = &wait.Draft
	edited := analyze(t, req, "纸袋改成600个")
	if !edited.Draft.AwaitCustomer || edited.Draft.FollowUp != "2026-12-23" {
		t.Fatal("quantity edit changed follow-up ownership")
	}
	req.Current = &edited.Draft
	for _, msg := range []string{"周五请联系我", "这周先不用催，下周五再找我"} {
		call := analyze(t, req, msg)
		if call.Draft.AwaitCustomer || call.Draft.FollowUp == "" || !has(call.Reply, "再和您联系") {
			t.Errorf("%s -> %+v", msg, call)
		}
	}
	req.Current = &base
	for _, msg := range []string{"这周请别再催我了", "我再联系你", "等我消息", "不用再跟进"} {
		pause := analyze(t, req, msg)
		if !pause.Draft.AwaitCustomer || pause.Draft.FollowUp != "" || pause.Mode != "followup" {
			t.Errorf("%s -> %+v", msg, pause)
		}
	}
}

func TestEllipticalQuantityRespectsScopeAndExplicitPrices(t *testing.T) {
	req := fixture(t)
	base := analyze(t, req, "牛皮纸袋500个，每个2.15元").Draft
	req.Current = &base
	for _, tc := range []struct {
		msg  string
		qty  int
		unit int64
	}{
		{"那就来三百个吧", 300, 240},
		{"改三百吧", 300, 240},
		{"三百个就好", 300, 240},
		{"只改数量到600个，其他不变", 600, 215},
		{"纸袋数量改到600个，单价照旧", 600, 215},
		{"纸袋改成600个，其他照旧", 600, 215},
	} {
		out := analyze(t, req, tc.msg)
		if len(out.Draft.Items) != 1 || len(out.Draft.Questions) > 0 || out.Draft.Items[0].Qty != tc.qty || out.Draft.Items[0].Price != tc.unit {
			t.Errorf("%s -> total=%d questions=%v reply=%s", tc.msg, out.Draft.Total, out.Draft.Questions, out.Reply)
		}
	}
	req.Current = nil
	multi := analyze(t, req, "牛皮纸袋500个，小号礼盒200个").Draft
	req.Current = &multi
	for _, msg := range []string{"那就来三百个吧", "三百个就好"} {
		out := analyze(t, req, msg)
		if len(out.Draft.Questions) == 0 || out.Draft.Total != multi.Total || !has(out.Reply, "哪款") {
			t.Errorf("%s -> %s", msg, out.Reply)
		}
	}
}

func TestContactNegationDoesNotCancelItem(t *testing.T) {
	req := fixture(t)
	for _, msg := range []string{"纸袋500个先不要催我", "500个纸袋取消跟进提醒", "纸袋500个这周先不要联系我"} {
		out := analyze(t, req, msg)
		if !out.Draft.AwaitCustomer || out.Draft.Total != 100000 || len(out.Draft.Questions) != 0 || has(out.Reply, "先不做", "删除") {
			t.Errorf("%s -> %s", msg, out.Reply)
		}
	}
}

func TestInvalidUnitPriceNotRoundedDown(t *testing.T) {
	req := fixture(t)
	for _, msg := range []string{"500个纸袋，单价1.855元", "500个纸袋，单价一块八毛五六分", "500个纸袋，单价1.80元5分"} {
		out := analyze(t, req, msg)
		if out.Draft.Total != 100000 || len(out.Draft.Questions) == 0 || has(out.Reply, "合计", "元") {
			t.Errorf("%s -> %s", msg, out.Reply)
		}
	}
}

func TestCustomerSubjectAcrossDateExpressions(t *testing.T) {
	req := fixture(t)
	quote := analyze(t, req, "牛皮纸袋500个").Draft
	req.Current = &quote
	for _, msg := range []string{"我明天再联系你", "我下周三给你答复", "我会在下周三主动联系你", "三天后我给您回电"} {
		out := analyze(t, req, msg)
		if !out.Draft.AwaitCustomer || out.Draft.FollowUp == "" || !has(out.Reply, "等您联系") || has(out.Reply, "再和您联系") {
			t.Errorf("%s -> %s", msg, out.Reply)
		}
	}
}

func TestKeepCannotBeRemovedByShortenedEvidence(t *testing.T) {
	req := fixture(t)
	quote := analyze(t, req, "纸袋500个，大号礼盒200个").Draft
	req.Current = &quote
	req.Message = "别取消大号礼盒"
	proposal, err := validateProposal(req, parseLocal(req), `{"changes":[{"sku":"BX-01","action":"remove","qty":0,"evidence":"取消大号礼盒"}],"questions":[]}`, map[string]bool{"BX-01": true})
	if problemCode(err) != "action" || len(proposal.Changes) != 0 {
		t.Fatal("negation outside of model evidence was lost")
	}
}

func TestRecheckDatedPriceCanRecover(t *testing.T) {
	req := revisionInput(t)
	pending := analyze(t, req, requestedRevision).Draft
	old := *req.Current
	old.Date, old.Version = "2026-12-13", 1
	old.Items = append([]domain.Item{}, old.Items[0])
	old.Items[0].Price = 218
	req.Versions = []domain.Quote{old}
	req.Current = &pending
	out := analyze(t, req, "3800个吧")
	if len(out.Draft.Questions) > 0 || out.Draft.Total != 828400 || len(out.PriceLookups) != 1 || out.PriceLookups[0].Status != "matched" || !has(out.Reply, "2.18") {
		t.Fatal(out.Reply)
	}
}

func TestColorBoxShorthandAndAmbiguousFollowUp(t *testing.T) {
	req := fixture(t)
	first := analyze(t, req, "牛皮纸袋500个，小号白盒300个")
	if len(first.Draft.Items) != 2 || first.Draft.Total != 235000 || first.Draft.Items[1].SKU != "BX-02" || len(first.Draft.Questions) != 0 {
		t.Fatalf("shorthand not resolved %+v", first.Draft)
	}
	req.Current = &first.Draft
	follow := analyze(t, req, "那就来三百个吧")
	if len(follow.Draft.Items) != 2 || follow.Draft.Items[0].Qty != 500 || follow.Draft.Items[1].Qty != 300 || follow.Draft.Total != 235000 || len(follow.Draft.Questions) != 1 || !has(follow.Reply, "哪款") {
		t.Fatalf("ambiguous edit changed quote: %+v", follow)
	}
	req.Current = nil
	ambiguous := analyze(t, req, "白盒300个")
	if len(ambiguous.Draft.Items) != 0 || !has(ambiguous.Reply, "大号") || !has(ambiguous.Reply, "小号") {
		t.Fatal(ambiguous.Reply)
	}
	for _, msg := range []string{"小号红盒300个", "中号白盒300个", "小号黑白盒300个"} {
		res := analyze(t, req, msg)
		if len(res.Draft.Items) > 0 || len(res.Draft.Questions) == 0 {
			t.Errorf("%s -> %s", msg, res.Reply)
		}
	}
	req.Products = []domain.Product{
		{ID: "red", SKU: "R", Name: "红色礼品盒（小号）", Unit: "个", Tiers: []domain.Tier{{Min: 1, Price: 200}}},
		{ID: "drawer", SKU: "D", Name: "白色抽屉盒（小号）", Unit: "个", Tiers: []domain.Tier{{Min: 1, Price: 900}}},
	}
	if got := analyze(t, req, "小号白盒300个"); len(got.Draft.Items) > 0 {
		t.Errorf("unrelated catalog item matched: %s", got.Reply)
	}
}
