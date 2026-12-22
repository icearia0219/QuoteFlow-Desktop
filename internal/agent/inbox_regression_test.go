package agent

import (
	"slices"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

// Use the real parser, draft builder and customer reply on a synthetic account.
// Price and inventory expectations below are independent of the pricing code.
func inboxReply(t *testing.T, req domain.Request, msg string, must, omit []string) domain.Result {
	t.Helper()
	got := analyze(t, req, msg)
	for _, word := range must {
		if !strings.Contains(got.Reply, word) {
			t.Errorf("missing %q in %q", word, got.Reply)
		}
	}
	if has(got.Reply, append(omit, "审批", "审核", "整行", "删除", "阶梯价", "BG-", "BX-", "QT-", "已发货", "保证发", "保证到", "一定能发")...) {
		t.Errorf("unexpected customer wording %q", got.Reply)
	}
	return got
}

func TestInboxQuantityCorrections(t *testing.T) {
	req := fixture(t)
	q := analyze(t, req, "纸袋500个").Draft
	req.Current = &q
	for _, c := range []struct {
		msg   string
		n     int
		total int64
	}{
		{"纸袋加100个", 600, 120000},
		{"再来一百个", 600, 120000},
		{"纸袋再多100个吧", 600, 120000},
		{"纸袋减50个", 450, 108000},
		{"少五十个", 450, 108000},
		{"纸袋增加到600个", 600, 120000},
		{"纸袋减到50个", 50, 15000},
		{"纸袋不是500个，是600个", 600, 120000},
		{"不是五百个，要三百个", 300, 72000},
	} {
		t.Run(c.msg, func(t *testing.T) {
			got := inboxReply(t, req, c.msg, []string{"改为", totalYuan(c.total)}, nil)
			if len(got.Draft.Questions) > 0 || len(got.Draft.Items) != 1 || got.Draft.Items[0].Qty != c.n || got.Draft.Total != c.total {
				t.Fatalf("unexpected draft %+v", got.Draft)
			}
		})
	}
	req.Current = nil
	multi := analyze(t, req, "纸袋500个，小号礼盒100个").Draft
	req.Current = &multi
	changed := inboxReply(t, req, "纸袋不是五百个，是六百个", []string{"600 个", "1720 元"}, nil)
	if len(changed.Draft.Questions) != 0 || changed.Draft.Total != 172000 || changed.Draft.Items[1].Qty != 100 {
		t.Fatal(changed.Draft)
	}
	ambiguous := inboxReply(t, req, "再加100个", []string{"哪款"}, []string{"元"})
	if len(ambiguous.Draft.Questions) == 0 || ambiguous.Draft.Total != multi.Total {
		t.Fatal(ambiguous.Draft)
	}
}

func TestInboxQuantityIsNotAnAssumption(t *testing.T) {
	for _, msg := range []string{"纸袋两到三百个，什么价", "牛皮纸袋三百到五百个", "纸袋，多少钱一个", "小号礼盒一个多少钱", "纸袋不是100个"} {
		t.Run(msg, func(t *testing.T) {
			got := inboxReply(t, fixture(t), msg, []string{"需要多少个"}, []string{"元"})
			if len(got.Draft.Questions) != 1 || len(got.Draft.Items) != 0 || got.Draft.Total != 0 {
				t.Fatal(got.Draft)
			}
		})
	}
	one := inboxReply(t, fixture(t), "我只要一个小号礼盒", []string{"1 个", "5.20 元"}, nil)
	if one.Draft.Total != 520 {
		t.Fatal(one.Draft)
	}
}

func TestInboxModelCannotChooseRangeEndpoint(t *testing.T) {
	req := fixture(t)
	req.Message = "300到500个纸袋"
	got, err := validateProposal(req, parseLocal(req), `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"500个纸袋"}],"questions":[]}`, map[string]bool{"BG-01": true})
	if problemCode(err) != "quantity" || len(got.Changes) != 0 || len(got.Questions) != 1 {
		t.Fatal("range endpoint accepted as a fixed quantity", got, err)
	}
}

func TestInboxSizeReplacement(t *testing.T) {
	req := fixture(t)
	q := analyze(t, req, "小号礼盒100个，纸袋500个").Draft
	req.Current = &q
	for _, c := range []struct {
		msg   string
		n     int
		total int64
	}{
		{"礼盒换成大号，数量不变", 100, 185000},
		{"小号礼盒换成大号200个", 200, 244000},
		{"小号礼盒换成大号，数量200个", 200, 244000},
		{"小号换大号，数量不变", 100, 185000},
		{"盒子改成大号的吧", 100, 185000},
		{"小号不要了，换成大号200个", 200, 244000},
	} {
		t.Run(c.msg, func(t *testing.T) {
			got := inboxReply(t, req, c.msg, []string{"大号白色礼品盒", totalYuan(c.total)}, []string{"小号白色礼品盒，每个", "还需要多少", "请问"})
			d := got.Draft
			i, j := itemAt(d.Items, "id-BX-01"), itemAt(d.Items, "id-BG-01")
			if i < 0 || j < 0 || len(d.Items) != 2 || len(d.Questions) != 0 || d.Items[i].Qty != c.n || d.Items[j].Qty != 500 || d.Total != c.total {
				t.Fatal(d)
			}
		})
	}
	unavailable := inboxReply(t, req, "礼盒换成中号，数量不变", []string{"中号", "核实"}, []string{"元"})
	if unavailable.Draft.Total != q.Total || len(unavailable.Draft.Questions) == 0 {
		t.Fatal(unavailable.Draft)
	}
	req.Current = nil
	both := analyze(t, req, "小号礼盒100个，大号礼盒200个").Draft
	req.Current = &both
	ambiguous := inboxReply(t, req, "小号礼盒换成大号", []string{"？"}, []string{"元"})
	if ambiguous.Draft.Total != both.Total || len(ambiguous.Draft.Questions) == 0 {
		t.Fatal(ambiguous.Draft)
	}
}

func TestInboxNegatedSpecification(t *testing.T) {
	req := fixture(t)
	resolved := inboxReply(t, req, "白色礼盒100个，不是大号，是小号", []string{"小号", "520 元"}, []string{"大号", "850 元"})
	if resolved.Draft.Total != 52000 || len(resolved.Draft.Questions) > 0 {
		t.Fatal(resolved.Draft)
	}
	corrected := inboxReply(t, req, "不是大号礼盒，是小号100个", []string{"小号", "520 元"}, []string{"大号", "850 元"})
	if corrected.Draft.Total != 52000 || len(corrected.Draft.Questions) > 0 {
		t.Fatal(corrected.Draft)
	}
	red := inboxReply(t, req, "小号礼盒，100个，红色的", []string{"红色", "核实"}, []string{"元", "大号"})
	if red.Draft.Total != 0 || len(red.Draft.Questions) == 0 {
		t.Fatal(red.Draft)
	}
	noPrint := inboxReply(t, req, "小号礼盒100个，先不要加印logo，明天能发货吗", []string{"520 元", "明天", "核实"}, []string{"印刷费", "含印刷"})
	if noPrint.Draft.Total != 52000 {
		t.Fatal(noPrint.Draft)
	}
}

func TestInboxPauseAndOwnership(t *testing.T) {
	req := fixture(t)
	q := analyze(t, req, "纸袋500个").Draft
	q.Status, q.FollowUp = "sent", "2026-12-16"
	req.Current = &q
	for _, c := range []struct {
		msg, date string
		customer  bool
		reply     string
	}{
		{"本周不要再打电话给我了", "", true, "不打扰"},
		{"明天发微信给我", "2026-12-15", false, "再和您联系"},
		{"先别发微信，下周三我再给你消息", "2026-12-23", true, "下周三等您联系"},
		{"这几天先不用再打电话给我了，下周五我会回你消息", "2026-12-25", true, "下周五等您联系"},
		{"下周三等我电话", "2026-12-23", true, "下周三等您联系"},
		{"本周别催，下周三您再打给我", "2026-12-23", false, "下周三再和您联系"},
		{"下周三我再跟你确认", "2026-12-23", true, "下周三等您联系"},
	} {
		t.Run(c.msg, func(t *testing.T) {
			r := inboxReply(t, req, c.msg, []string{c.reply}, []string{"元", "？"})
			if r.Draft.Delivery != "" || r.Mode != "followup" || r.Draft.AwaitCustomer != c.customer || r.Draft.FollowUp != c.date || r.Draft.Status != "sent" || r.Draft.Total != q.Total || len(r.Draft.Questions) > 0 {
				t.Fatal(r.Draft)
			}
		})
	}
}

func TestInboxNoCancellationByNegation(t *testing.T) {
	req := fixture(t)
	q := analyze(t, req, "纸袋500个").Draft
	req.Current = &q
	for _, c := range []struct{ msg, want string }{
		{"纸袋先不要发货", "暂缓发货"},
		{"不是要取消纸袋", "保留"},
		{"不是不要纸袋", "保留"},
		{"纸袋不要再加100个", "保留"},
	} {
		t.Run(c.msg, func(t *testing.T) {
			r := inboxReply(t, req, c.msg, []string{c.want}, []string{"先不做", "改为", "已暂停"})
			if len(r.Draft.Items) != 1 || r.Draft.Items[0].Qty != 500 || r.Draft.Total != q.Total {
				t.Fatal(r.Draft)
			}
		})
	}
	req.Message = "不是要取消纸袋"
	_, err := validateProposal(req, parseLocal(req), `{"changes":[{"sku":"BG-01","action":"remove","qty":0,"evidence":"取消纸袋"}],"questions":[]}`, map[string]bool{"BG-01": true})
	if err == nil {
		t.Fatal("shortened evidence lost the negation")
	}
}

func TestInboxDatedPriceAndAvailability(t *testing.T) {
	req := fixture(t)
	old := analyze(t, req, "纸袋500个").Draft
	old.ID, old.Status, old.Date, old.Items[0].Price = "QT-B", "sent", "2026-12-13", 215
	req.History = []domain.Quote{old}
	req.Products[0].Reserved = 6000
	priced := inboxReply(t, req, "纸袋500个，按昨天的价格明天能发货吗？", []string{"2.15 元", "补货", "明天发货", "核实"}, []string{"有现货", "可以发"})
	if len(priced.PriceLookups) != 1 || priced.PriceLookups[0].Status != "matched" || priced.Draft.Total != 107500 || len(priced.Draft.Warnings) != 2 {
		t.Fatal(priced)
	}
	stocked := inboxReply(t, req, "纸袋200个，还有现货吗？", []string{"库存"}, []string{"补货", "保证", "预留"})
	if len(stocked.Draft.Warnings) != 0 {
		t.Fatal(stocked)
	}
	req.Products[0].Reserved = 0
	extras := inboxReply(t, req, "500个纸袋，按昨天的单价算，含运费吗？", []string{"2.15 元", "商品小计", "运费", "收货地区"}, []string{"合计", "包邮"})
	if extras.Draft.Total != 107500 {
		t.Fatal(extras)
	}
	paused := inboxReply(t, req, "500个纸袋，明天不要发货，周五再发", []string{"12 月 18 日", "发货", "核实"}, []string{"明天发货"})
	if paused.Draft.Delivery != "2026-12-18" {
		t.Fatal(paused)
	}
}

func TestInboxPricePerPiece(t *testing.T) {
	for _, msg := range []string{"500个纸袋，1块8一个行吗", "纸袋500个，每个能不能算一块八", "500个纸袋，价格1.8元一个可以吗"} {
		r := inboxReply(t, fixture(t), msg, []string{"1.80 元", "核实"}, []string{"合计", "图片"})
		if r.Draft.Total != 90000 || len(r.Draft.Warnings) != 1 || len(r.Draft.Questions) > 0 {
			t.Fatal(msg, r.Draft)
		}
	}
}

func TestInboxDatedPriceDisagreement(t *testing.T) {
	req := fixture(t)
	old := analyze(t, req, "纸袋500个").Draft
	old.ID, old.Status, old.Date, old.Items[0].Price = "QT-Y", "sent", "2026-12-13", 215
	req.History = []domain.Quote{old}
	for _, msg := range []string{"纸袋500个，按昨天的单价2.35元算", "纸袋500个，昨天不是说每个1.8元吗"} {
		t.Run(msg, func(t *testing.T) {
			req.Current = nil
			a := inboxReply(t, req, msg, []string{"昨天", "核对"}, []string{"元", "合计", "成交"})
			if len(a.PriceLookups) != 1 || a.PriceLookups[0].Price != 215 || len(a.Draft.Questions) != 1 || a.Draft.Total != 107500 {
				t.Fatal(a)
			}
			req.Current = &a.Draft
			b := inboxReply(t, req, "那就改成600个", []string{"核对"}, []string{"元", "合计"})
			if len(b.Draft.Questions) == 0 {
				t.Fatal("dispute lost after quantity edit")
			}
			c := inboxReply(t, req, "纸袋单价2.20元", []string{"2.20 元"}, nil)
			if len(c.Draft.Questions) != 0 || c.Draft.Total != 110000 {
				t.Fatal(c.Draft)
			}
		})
	}
	req.Current = nil
	correct := inboxReply(t, req, "纸袋500个，按昨天的单价2.15元算", []string{"昨天", "2.15 元"}, nil)
	if len(correct.PriceLookups) != 1 || len(correct.Draft.Questions) != 0 || correct.Draft.Total != 107500 {
		t.Fatal(correct)
	}
	original := correct.Draft
	original.Items = slices.Clone(original.Items)
	req.Current = &original
	fresh := inboxReply(t, req, "纸袋500个，别按昨天的价格，按现在的报", []string{"2.00 元", "1000 元"}, []string{"2.15 元", "昨天"})
	if len(fresh.PriceLookups) != 0 || fresh.Draft.Total != 100000 {
		t.Fatal(fresh)
	}
}
