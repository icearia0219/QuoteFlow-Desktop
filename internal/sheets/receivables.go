package sheets

import (
	"fmt"
	"math/big"
)

// A narrow export model prevents the statement from including internal notes,
// payment references, names of operators or any historical activity.
type ReceivableLine struct {
	OrderID, Customer, Kind, Due, Status string
	Amount, Paid                         int64
	OverdueDays                          int
}

func Receivables(day string, rows []ReceivableLine) ([]byte, error) {
	b := newBook("应收对账", 28, 28, 12, 19, 19, 19, 18, 14, 14)
	b.check(b.file.SetRowHeight(b.sheet, 1, 34))
	b.put("A1", "I1", "QuoteFlow　/　未结款项对账　　截至 "+day, b.style(ink, white, 14, true, "left", ""))
	b.header(2, "客户", "订单号", "款项", "约定金额（元）", "已收（元）", "未收（元）", "约定收款日", "状态", "逾期天数")
	styles := b.cells("TTCPPPCCQ")
	total := new(big.Int)
	for i, r := range rows {
		due := r.Amount - r.Paid
		b.row(i+3, 25, styles[i%2], r.Customer, r.OrderID, r.Kind, fen(r.Amount), fen(r.Paid), fen(due), r.Due, r.Status, r.OverdueDays)
		total.Add(total, big.NewInt(due))
	}
	row := len(rows) + 3
	b.check(b.file.SetRowHeight(b.sheet, row, 32))
	summary := b.style(tint, ink, 11, true, "right", currency)
	b.put(fmt.Sprintf("A%d", row), fmt.Sprintf("E%d", row), "筛选范围未收合计（元）", summary)
	var amount any
	if total.IsInt64() {
		amount = fen(total.Int64())
	} else {
		raw := total.String()
		amount = "¥ " + raw[:len(raw)-2] + "." + raw[len(raw)-2:]
	}
	b.put(fmt.Sprintf("F%d", row), "", amount, summary)
	return b.finish()
}
