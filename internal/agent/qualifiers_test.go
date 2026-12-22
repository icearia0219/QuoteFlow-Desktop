package agent

import (
	"strings"
	"testing"
)

func TestColorVsPrint(t *testing.T) {
	for _, msg := range []string{
		"小号礼品盒100个，红色的，多少钱？",
		"我要100个红色小号礼品盒，印黑色logo多少钱？",
		"我要100个红色小号礼品盒印黑色logo多少钱？",
	} {
		req := fixture(t)
		got := analyze(t, req, msg)
		if len(got.Draft.Items) != 0 || len(got.Draft.Questions) != 1 || !has(got.Reply, "红色") || has(got.Reply, "5.20", "大号") {
			t.Errorf("%s: %+v", msg, got)
		}
		req.Current = &got.Draft
		accepted := analyze(t, req, "白色也可以")
		if accepted.Draft.Total != 52000 || len(accepted.Draft.Questions) > 0 {
			t.Errorf("after confirmation %+v", accepted)
		}
	}
}

func TestCustomerPriceScope(t *testing.T) {
	req := fixture(t)
	scoped := analyze(t, req, "小号礼盒100个、大号礼盒200个，每个大号的按7块算可以吗？")
	if scoped.Draft.Total != 192000 || scoped.Draft.Items[0].Price != 520 || scoped.Draft.Items[1].Price != 700 || has(scoped.Reply, "合计") {
		t.Errorf("wrong scoped price %+v", scoped)
	}
	for _, msg := range []string{"纸袋500个，单价按1块8可以吗", "纸袋500个，每个1块80可以吗", "纸袋500个，按1元8角算行吗"} {
		revised := analyze(t, req, msg)
		if revised.Draft.Total != 90000 || !has(revised.Reply, "1.80 元") || has(revised.Reply, "合计") {
			t.Errorf("invalid offer %s: %+v", msg, revised)
		}
	}
	uncertain := analyze(t, req, "纸袋500个，小号礼盒200个，单价按1块8可以吗")
	if uncertain.Draft.Total != 190000 || len(uncertain.Draft.Questions) != 1 || !has(uncertain.Reply, "哪款") || !has(uncertain.Reply, "1.80 元") {
		t.Errorf("ambiguous %+v", uncertain)
	}
	req.Current = &uncertain.Draft
	resolved := analyze(t, req, "牛皮纸袋")
	if resolved.Draft.Total != 180000 || len(resolved.Draft.Questions) != 0 || !has(resolved.Reply, "1.80 元") {
		t.Errorf("resolved %+v", resolved)
	}
}

func TestPracticalPhrasing(t *testing.T) {
	for _, c := range []struct {
		msg        string
		total      int64
		need, omit []string
	}{
		{"白色小号礼盒100个先不要印刷，多少钱？", 52000, []string{"合计 520 元"}, []string{"印刷费"}},
		{"100个小号礼盒，不需要印刷", 52000, []string{"合计 520 元"}, []string{"印刷费"}},
		{"100个小号白色礼盒寄到上海，含运费多少钱？", 52000, []string{"运费", "核"}, []string{"收货地区"}},
		{"白色小号礼盒100个，再加50个，一共多少钱", 78000, []string{"150 个", "780 元"}, []string{"？"}},
		{"给我报300个牛皮纸袋，20×30cm双面印，每个多少钱，明天发可以吗？", 72000, []string{"印刷费", "明天", "发货"}, []string{"合计"}},
		{"小号白色礼品盒，一百只，差不多两天能发出来吗", 52000, []string{"发货", "核"}, nil},
	} {
		got := analyze(t, fixture(t), c.msg)
		t.Log(c.msg, got.Reply)
		if got.Draft.Total != c.total || has(got.Reply, c.omit...) {
			t.Errorf("%+v", got)
		}
		for _, part := range c.need {
			if !has(got.Reply, part) {
				t.Errorf("missing %s", part)
			}
		}
	}
}

func TestRevisionMentionsChangedQuantityOnce(t *testing.T) {
	req := fixture(t)
	q := analyze(t, req, "纸袋500个，白色大号礼盒200个").Draft
	req.Current = &q
	updated := analyze(t, req, "纸袋改成300个吧")
	if updated.Draft.Total != 216000 || strings.Count(updated.Reply, "300 个") != 1 || !has(updated.Reply, "2.40 元") {
		t.Fatal(updated.Reply)
	}
}
