package sheets

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"quoteflow/internal/domain"
)

func open(t *testing.T, data []byte) *excelize.File {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func workbook(t *testing.T, rows [][]any, formula bool) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	for i, row := range rows {
		for j, x := range row {
			pos, err := excelize.CoordinatesToCellName(j+1, i+1)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.SetCellValue("Sheet1", pos, x); err != nil {
				t.Fatal(err)
			}
		}
	}
	if formula {
		if err := f.SetCellFormula("Sheet1", "B2", "=1+2"); err != nil {
			t.Fatal(err)
		}
	}
	data, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestCatalogRoundTrip(t *testing.T) {
	products := []domain.Product{
		{SKU: "0001", Name: "牛皮纸袋", Unit: "个", Aliases: []string{"手提纸袋", "牛皮袋"}, Stock: 300, LeadDays: 2, Tiers: []domain.Tier{{Min: 1, Price: 335}, {Min: 300, Price: 240}, {Min: 500, Price: 200}}},
		{SKU: "=4+12", Name: "白色礼品盒（大号）", Unit: "个", Aliases: []string{}, Stock: 0, LeadDays: 0, Tiers: []domain.Tier{{Min: 1, Price: 1}}},
	}
	x, err := Catalog(products)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Import(x)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, products) {
		t.Fatalf("round-trip changed product data: %+v", got)
	}
}

func TestRejectInvalidCatalog(t *testing.T) {
	for _, tc := range []struct {
		name  string
		i     int
		value any
		clue  string
	}{
		{"empty SKU", 0, "", "必填"}, {"zero price", 3, 0, "单价"}, {"excess decimals", 3, "1.101", "单价"},
		{"repeated tier", 4, "300:2.00;300:1.60", "重复"}, {"malformed tier", 4, "300: .1", "阶梯价"},
		{"invalid stock", 5, -1, "库存"}, {"invalid lead", 6, "3651", "交期"},
		{"duplicate SKU", 0, "aaa", "重复"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := []any{"bbb", "纸袋", "件", 2.40, "", 50, 4}
			line[tc.i] = tc.value
			data := workbook(t, [][]any{
				{"货号", "名称", "单位", "单价", "阶梯价", "库存", "交期"},
				{"AAA", "纸箱", "个", 1.99, "10:1.80", 4, 5},
				line,
			}, false)
			if got, err := Import(data); err == nil || got != nil || !strings.Contains(err.Error(), "第 3 行") || !strings.Contains(err.Error(), tc.clue) {
				t.Fatalf("expected complete rejection, got %+v %v", got, err)
			}
		})
	}
}

func TestInquiryTemplate(t *testing.T) {
	x, err := InquiryTemplate()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Inquiry(x)
	if err != nil || s != "牛皮纸袋 500个（印黑色 Logo）\n白色礼品盒 200个（大号）" {
		t.Fatalf("got %q %v", s, err)
	}
}

func TestInquiryAcceptsSeparateSpecAndNote(t *testing.T) {
	data := workbook(t, [][]any{
		{"备注", "名称", "数量", "规格", "单位"},
		{"印 Logo", "礼品盒", 200, "大号", "个"},
	}, false)
	if got, err := Inquiry(data); err != nil || got != "礼品盒 200个（大号）（印 Logo）" {
		t.Fatalf("got %q %v", got, err)
	}
}

func TestRowLimit(t *testing.T) {
	rows := [][]any{{"名称", "数量"}}
	for i := 0; i < maxInquiry; i++ {
		rows = append(rows, []any{"纸袋", 1})
	}
	if _, err := Inquiry(workbook(t, rows, false)); err != nil {
		t.Fatal(err)
	}
	if _, err := Inquiry(workbook(t, append(rows, []any{"纸袋", 1}), false)); err == nil {
		t.Fatal("accepted too many rows")
	}
}

func TestInquiryLimitsAndColumns(t *testing.T) {
	rows := [][]any{{"货号", "数量", "单位", "备注", "公司内部成本"}, {"BAG-001", 500, "个", "印黑色 Logo", 100}}
	data := workbook(t, rows, false)
	s, err := Inquiry(data)
	if err != nil || s != "BAG-001 500个（印黑色 Logo）" {
		t.Fatalf("got %q %v", s, err)
	}
	for _, bad := range [][]byte{
		workbook(t, rows, true), workbook(t, [][]any{{"名称", "数量"}, {"纸袋", 1.2}}, false),
		workbook(t, [][]any{{"名称", "数量"}, {"纸袋", 1000001}}, false),
		workbook(t, [][]any{{"名称", "数量", "数量"}, {"纸袋", 2, 3}}, false),
		workbook(t, [][]any{{"名称", "数量"}, {"纸\n袋", 2}}, false),
		[]byte("not an xlsx file"), make([]byte, maxFile+1),
	} {
		if text, err := Inquiry(bad); err == nil || text != "" {
			t.Fatalf("bad inquiry accepted: %s", text)
		}
	}
}
func TestExport(t *testing.T) {
	q := domain.Quote{
		ID: "Q-0201", Title: "=SUM(A1:B3)", Status: "approved", Version: 3, Date: "2026-12-14",
		Delivery: "2026-12-20", Note: "内部备注", FollowUp: "2026-12-18",
		Items: []domain.Item{
			{SKU: "A-01", Name: "牛皮纸袋", Qty: 300, Unit: "个", Price: 200, Standard: 240, Evidence: "旧报价"},
			{SKU: "A-02", Name: "礼品盒", Qty: 100, Unit: "个", Price: 399},
		}, Total: 99900,
	}
	customer := domain.Customer{Name: "测试公司", Phone: "13800000000", Note: "内部客户记录"}
	data, err := Export(q, customer)
	if err != nil {
		t.Fatal(err)
	}
	f := open(t, data)
	for cell, want := range map[string]string{
		"F1": "报价版本   V3", "A2": q.Title, "C3": customer.Name, "G3": q.ID, "G4": q.Date, "G5": q.Delivery,
		"F8": "2.00", "G8": "600.00", "G9": "399.00", "G10": "999.00",
	} {
		if got, err := f.GetCellValue("报价单", cell, excelize.Options{RawCellValue: true}); err != nil || got != want {
			t.Fatalf("cell %s = %q, want %q, %v", cell, got, want, err)
		}
	}
	if formula, err := f.GetCellFormula("报价单", "A2"); formula != "" || err != nil {
		t.Fatalf("title treated as formula: %s %v", formula, err)
	}
	content, err := f.GetRows("报价单")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range content {
		for _, value := range line {
			for _, forbidden := range []string{q.Note, q.FollowUp, customer.Note, customer.Phone, q.Items[0].Evidence} {
				if strings.Contains(value, forbidden) {
					t.Fatalf("internal field exposed: %q", forbidden)
				}
			}
		}
	}
	q.Total++
	if _, err := Export(q, customer); err == nil {
		t.Fatal("inconsistent quote total accepted")
	}
}
