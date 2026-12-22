package eval

import (
	"context"
	"strings"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

// Keep the customer-visible text in the evaluation table. These assertions
// check necessary facts independently of the internal price calculation.
func (r *Report) checkReplies() {
	tests := []struct {
		msg, goal   string
		total       int64
		must, avoid []string
	}{
		{"要一百个小号礼品盒白色的多少钱", "说清规格、100 个、单价和总价", 52000, []string{"100", "小号", "白色", "5.20", "520 元"}, nil},
		{"200个白色礼品盒多少钱", "只问大小", 0, []string{"大号", "小号", "？"}, []string{"多少个", "元"}},
		{"200个白色礼品盒多少钱 → 小号的", "继承 200 个，按 4.50 元计", 90000, []string{"小号", "200", "4.50", "900 元"}, nil},
		{"小号礼品盒100个，红色的，多少钱？", "红色未匹配，不报白色价格", 0, []string{"红色"}, []string{"5.20", "520 元"}},
		{"小号礼品盒100个，红色的 → 白色也可以", "换色保留数量和尺寸", 52000, []string{"小号", "白色", "100", "520 元"}, nil},
		{"100个小号白色礼盒寄到上海，含运费多少钱？", "商品小计与运费分开", 52000, []string{"运费", "520 元"}, []string{"收货地区", "包邮"}},
		{"100个小号白色礼品盒，印logo，含运费吗", "只报商品小计，说明两项费用", 52000, []string{"运费", "印刷费", "520 元"}, []string{"合计"}},
		{"纸袋500个，单价按1块8可以吗", "理解口语价格，不承诺折扣", 90000, []string{"1.80", "核实"}, []string{"合计"}},
		{"纸袋500个，小号礼盒200个，单价按1块8可以吗", "先问优惠适用于哪款", 190000, []string{"哪款", "1.80"}, []string{"合计"}},
		{"白色小号礼盒100个，再加50个，一共多少钱", "追加后共 150 个", 78000, []string{"150 个", "780 元"}, nil},
		{"白色小号礼盒100个先不要印刷，多少钱？", "保留礼盒，不计印刷", 52000, []string{"520 元"}, []string{"印刷费", "取消"}},
		{"纸袋500个 → 纸袋加100个", "在原有 500 个基础上追加 100 个", 120000, []string{"600 个", "1200 元"}, nil},
		{"纸袋500个 → 纸袋减50个", "减少至 450 个并重算阶梯价", 108000, []string{"450 个", "1080 元"}, nil},
		{"纸袋500个 → 纸袋减到50个", "减到 50 个，区别于减去 50 个", 15000, []string{"50 个", "150 元"}, nil},
		{"纸袋500个 → 纸袋先不要发货", "保留报价，只确认暂缓发货意向", 100000, []string{"暂缓发货"}, []string{"先不做", "已暂停", "合计"}},
		{"纸袋500个 → 不是要取消纸袋", "否定取消时保留原单", 100000, []string{"保留"}, []string{"先不做", "取消了"}},
		{"纸袋500个 → 纸袋不要再加100个", "否定追加，保留原来的 500 个", 100000, []string{"保留"}, nil},
		{"白色礼盒100个，不是大号，是小号", "选择更正后的小号，不取大号", 52000, []string{"小号", "520 元"}, []string{"大号"}},
		{"小号礼盒100个，纸袋500个 → 小号礼盒换成大号200个", "将礼盒更换为大号，纸袋不变", 244000, []string{"大号", "2440 元"}, []string{"小号白色礼品盒，每个"}},
		{"纸袋两到三百个，什么价", "区间不能当作确定数量", 0, []string{"需要多少个"}, []string{"元"}},
		{"小号礼盒一个多少钱", "单价询问未提供采购数量", 0, []string{"需要多少个"}, []string{"元"}},
		{"纸袋500个，小号礼盒100个 → 再加100个", "两款商品时明确追加对象", 152000, []string{"哪款"}, []string{"元"}},
		{"纸袋500个 → 纸袋不是500个，是600个", "按更正后的数量重新核价", 120000, []string{"600 个", "1200 元"}, nil},
		{"纸袋要1300个，明天交货", "超库存，不承诺交期", 260000, []string{"明天", "补货", "核实"}, nil},
	}
	for _, tc := range tests {
		req := fixture()
		var res domain.Result
		var err error
		for _, msg := range strings.Split(tc.msg, " → ") {
			req.Message = msg
			res, err = agent.AnalyzeLocal(context.Background(), req)
			if err != nil {
				break
			}
			q := res.Draft
			req.Current = &q
		}
		ok := err == nil && res.Draft.Total == tc.total && res.Engine == "local"
		for _, s := range tc.must {
			ok = ok && strings.Contains(res.Reply, s)
		}
		for _, s := range append(tc.avoid, "已整理", "阶梯价", "审批", "审核", "SKU", "整行", "B-20", "B-21", "P-10") {
			ok = ok && !strings.Contains(res.Reply, s)
		}
		actual := res.Reply
		if err != nil {
			actual = err.Error()
		} else if res.Draft.Total != tc.total {
			actual += "（草稿 " + money(res.Draft.Total) + "）"
		}
		r.Cases = append(r.Cases, Case{Group: "对客回复", Input: tc.msg, Expected: tc.goal, Actual: actual, OK: ok})
		r.Total++
		if ok {
			r.Passed++
		}
	}
}
