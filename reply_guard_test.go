package main

import (
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func guardBoxQuote(n int, price int64) domain.Quote {
	item := domain.Item{SKU: "BX-02", Name: "白色礼品盒（小号）", Unit: "个", Qty: n, Price: price, Standard: price}
	return domain.Quote{Items: []domain.Item{item}, Total: int64(n) * price}
}

func guardBoxResult() *domain.Result {
	return &domain.Result{Draft: guardBoxQuote(100, 520), Reply: "您好，100 个小号白色礼品盒，单价 5.20 元，合计 520 元。"}
}

func TestCheckReplyClaimsSingle(t *testing.T) {
	r := guardBoxResult()
	for _, text := range []string{r.Reply, strings.Replace(r.Reply, "您好", "林经理您好", 1), r.Reply + " 我可以给您发实物图。",
		"按100个算，5.20元一个，一共520元。", "100个小号礼盒共520元", "今天发给您正式报价单。", "暂时不保证明天发货。",
		"收到，谢谢您。", "我先核实一下发货时间。", "我再确认一下交期。", "请问您对交期有要求吗？", "单价 5.20 元。", "合计 520 元。", "一共 ￥５２０．００。",
		"张总，100个小号白色礼品盒，每个5.2元，总共520元。", "100个，合计520元，单价5.20元。", "BX-02，100个，每个￥5.2。", "每个 5.20 元，共 520 元，您看可以吗？"} {
		if err := checkReplyClaims(r, text); err != nil {
			t.Errorf("rejected %q: %v", text, err)
		}
	}
	for _, text := range []string{
		"100个包子每个5.2元，总价520元", "100个苹果，总价520元", "二百个小号礼盒共520元", "改成200", "我核实过，明天送货。", "单价5.20元，合计520元含税。", "520元一个", "报价￥520，保证三天内到货",
		strings.Replace(r.Reply, "100", "200", 1), strings.Replace(r.Reply, "小号", "大号", 1), strings.Replace(r.Reply, "白色", "蓝色", 1),
		strings.Replace(r.Reply, "5.20", "4.50", 1), strings.Replace(r.Reply, "520", "900", 1), "改成了200个。", "200个，单价4.5元，合计900元",
		"单价 520 元，合计 5.20 元。", "一共￥５１０", "100件，单价5.20元，合计520元。", "单价 5.201 元。", "单价5.20元，打八折",
		"100个牛皮纸袋，单价5.20元，合计520元。", "BX-01，100个，合计520元。", "总价 520.01 元", "￥999", "一共九百元。",
		"总价520元/个", "单价520元", "特惠 500 块", "100 x 5.20 = 500", "每张5.20元，合计520元", "共100个，单价5.2元，合计-520元",
		"100个，合计520元，明天发货。", "预计下周三送到。", "三天内到货。", r.Reply + "明天发。", "本周五保证交付。",
	} {
		if err := checkReplyClaims(r, text); err == nil {
			t.Errorf("accepted changed facts: %q", text)
		}
	}
	next := &domain.Result{Draft: guardBoxQuote(200, 450), Reply: "好的，小号白色礼品盒改为 200 个，单价 4.50 元，合计 900 元。"}
	if checkReplyClaims(next, r.Reply) == nil || checkReplyClaims(next, "单价 4.50 元，合计 900 元。") != nil {
		t.Fatal("reply guard did not switch to the new quantity tier")
	}
	if checkReplyClaims(nil, "单价 6 元。") != nil {
		t.Fatal("manual channel unexpectedly guarded")
	}
	r.Draft.Total = 51999
	if checkReplyClaims(r, "合计519.99元") == nil {
		t.Fatal("accepted inconsistent server arithmetic")
	}
}

func TestCheckReplyClaimsKeepAlternativesAndProductsBound(t *testing.T) {
	q := guardBoxQuote(100, 520)
	q.Items = append(q.Items, domain.Item{Name: "牛皮纸袋", SKU: "BG-01", Unit: "个", Qty: 500, Price: 200})
	q.Total += 100000
	multi := &domain.Result{Draft: q, Reply: "您好，100 个小号白色礼品盒，每个 5.20 元，共 520 元。500 个牛皮纸袋，每个 2.00 元，共 1000 元。合计 1520 元。"}
	comp := &domain.Result{Comparison: &domain.OptionComparison{Options: []domain.Quote{guardBoxQuote(100, 520), guardBoxQuote(200, 450)}},
		Reply: "100 个小号白色礼品盒共 520 元，每个 5.20 元。200 个小号白色礼品盒共 900 元，每个 4.50 元。"}
	for _, r := range []*domain.Result{multi, comp} {
		for _, safe := range []string{r.Reply, "林总，" + strings.TrimPrefix(r.Reply, "您好，") + "您看可以吗？", "我先确认一下。"} {
			if err := checkReplyClaims(r, safe); err != nil {
				t.Errorf("rejected %q: %v", safe, err)
			}
		}
	}
	for r, edits := range map[*domain.Result][]string{
		multi: {strings.NewReplacer("小号白色礼品盒", "牛皮纸袋", "牛皮纸袋", "小号白色礼品盒").Replace(multi.Reply),
			strings.NewReplacer("2.00", "5.20", "5.20", "2.00").Replace(multi.Reply), strings.Replace(multi.Reply, "1520", "1500", 1)},
		comp: {strings.NewReplacer("520", "900", "900", "520").Replace(comp.Reply), strings.NewReplacer("100", "200", "200", "100").Replace(comp.Reply), "100个共900元。", "两档合计1420元。"},
	} {
		for _, s := range edits {
			if checkReplyClaims(r, s) == nil {
				t.Errorf("accepted mismatched quote: %q", s)
			}
		}
	}
}

func TestCheckReplyClaimsNoUnverifiedPricing(t *testing.T) {
	r := guardBoxResult()
	r.Reply = "好的，昨天的单价我再核对一下。"
	for _, status := range []string{"conflict", "missing"} {
		r.PriceLookups = []domain.PriceLookup{{SKU: "BX-02", Status: status}}
		for _, s := range []string{"按昨天的单价 5.20 元算。", "一共520元", "给您算五百二十元。", "昨天的是￥520", "总价520", "按520算"} {
			if err := checkReplyClaims(r, s); err == nil || !strings.Contains(err.Error(), "历史报价") {
				t.Errorf("unresolved %s: %q => %v", status, s, err)
			}
		}
		for _, s := range []string{"收到，我再查一下昨天的价格。", "林女士，昨天的单价我再核对一下。"} {
			if err := checkReplyClaims(r, s); err != nil {
				t.Errorf("acknowledgement: %v", err)
			}
		}
	}
	r = guardBoxResult()
	r.Draft.Warnings = []string{"需审批"}
	r.Reply = "您好，小号白色礼品盒每个 5.20 元的价格我再核实一下。"
	if checkReplyClaims(r, "林总，"+r.Reply) != nil || checkReplyClaims(r, "单价 5.20 元。") == nil {
		t.Fatal("removed approval condition")
	}
	r = guardBoxResult()
	r.Mode, r.Reply = "manual", ""
	if checkReplyClaims(r, "一共520元") == nil || checkReplyClaims(r, "已经收到，我再核对一下。") != nil {
		t.Fatal("manual edits invalidate old pricing but allow acknowledgements")
	}
}

func TestDeskReplyClaimEdits(t *testing.T) {
	f := deskTest(t)
	m := f.ask("小号白色礼盒 100 个多少钱？")
	v := f.work()
	if v.Result == nil || v.Result.Draft.Total != 52000 {
		t.Fatalf("missing result: %+v", v)
	}
	good := strings.Replace(v.Result.Reply, "您好", "林经理您好", 1)
	bad := strings.Replace(good, "520 元", "500 元", 1)
	if good == bad {
		t.Fatal("expected editable 520 yuan total")
	}
	f.send(m, "", bad, 400) // old channel entry, no check or saved draft
	save := func(text string) {
		v = decoded[conversationView](t, f.call("workbench", assistCommand{
			Action: "draft", MessageID: m.ID, Text: text, Revision: v.Draft.Revision, Check: v.Check,
		}, 200))
	}
	save(bad)
	if v.Draft.Text != bad || v.DraftIssue == "" || f.board().DraftIssue == "" {
		t.Fatalf("edited draft should be retained and marked for review: %+v", v.Draft)
	}
	f.send(m, v.Check, bad, 400)
	if f.state().Messages[0].Status != "open" {
		t.Fatal("an invalid edit must not consume the inquiry")
	}
	previous := v.Check
	save(good)
	if v.DraftIssue != "" {
		t.Fatal(v.DraftIssue)
	}
	f.send(m, previous, good, 409)
	f.send(m, v.Check, good, 200)
}
