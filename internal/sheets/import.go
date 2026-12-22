package sheets

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"quoteflow/internal/domain"
)

var catalogFields = []field{
	{"sku", true, []string{"SKU", "商品编码", "货号", "商品编号"}},
	{"name", true, []string{"商品名称", "商品名", "品名", "名称"}},
	{"unit", true, []string{"单位", "计量单位"}},
	{"base", true, []string{"单价（元）", "基价", "单价", "基础单价", "基础单价（元）", "价格", "价格（元）"}},
	{"tiers", false, []string{"阶梯价（起订量:单价）", "阶梯价", "阶梯价格"}},
	{"stock", true, []string{"库存", "库存量", "库存数量"}},
	{"lead", true, []string{"交期（天）", "交期", "生产周期", "生产周期（天）", "交付天数"}},
	{"alias", false, []string{"别名", "商品别名"}},
}

var inquiryFields = []field{
	{"name", false, []string{"商品名称或SKU", "商品名称", "商品名", "商品", "品名", "产品名称", "名称", "商品名称/SKU"}},
	{"sku", false, []string{"SKU", "货号", "商品编号", "商品编码"}},
	{"qty", true, []string{"数量", "询价数量", "需求量", "采购数量"}},
	{"unit", false, []string{"单位", "计量单位"}},
	{"spec", false, []string{"规格", "型号", "型号规格", "规格型号"}},
	{"note", false, []string{"备注", "要求", "定制要求"}},
}

var decimal = regexp.MustCompile(`^[0-9]{1,7}(\.[0-9]{1,2})?$`)

// Read decimal CNY as an exact integer number of fen.
func price(s string) (int64, bool) {
	if !decimal.MatchString(s) {
		return 0, false
	}
	whole, fraction, _ := strings.Cut(s, ".")
	a, _ := strconv.ParseInt(whole, 10, 64)
	b, _ := strconv.ParseInt((fraction + "00")[:2], 10, 64)
	v := 100*a + b
	return v, v > 0 && v <= 100000000
}

func split(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("；;,，、", r) })
}

func tiers(base int64, s string) ([]domain.Tier, error) {
	values := []domain.Tier{{Min: 1, Price: base}}
	for _, pair := range split(s) {
		min, val, _ := strings.Cut(strings.ReplaceAll(pair, "：", ":"), ":")
		threshold, ok := integer(strings.TrimSpace(min), 2, 1000000)
		unitPrice, valid := price(strings.TrimSpace(val))
		if !ok || !valid {
			return nil, errors.New("阶梯价格式无效，请按 300:2.40;500:2.00 填写，起订量应大于 1")
		}
		values = append(values, domain.Tier{Min: threshold, Price: unitPrice})
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Min < values[j].Min })
	for i := 1; i < len(values); i++ {
		if values[i].Min == values[i-1].Min {
			return nil, errors.New("阶梯价起订量重复")
		}
	}
	return values, nil
}

// Import validates the entire sheet before returning any data. The caller
// matches by SKU and assigns IDs in a single storage transaction.
func Import(data []byte) ([]domain.Product, error) {
	rows, err := readRows(data, catalogFields, maxProducts)
	if err != nil {
		return nil, err
	}
	products := make([]domain.Product, 0, len(rows))
	seen := map[string]int{}
	for _, r := range rows {
		v := r.values
		p := domain.Product{SKU: v["sku"], Name: v["name"], Unit: v["unit"], Aliases: []string{}}
		if p.SKU == "" || p.Name == "" || p.Unit == "" {
			return nil, r.problem("SKU、商品名称、单位均为必填项")
		}
		if utf8.RuneCountInString(p.SKU) > 64 || utf8.RuneCountInString(p.Name) > 120 || utf8.RuneCountInString(p.Unit) > 12 {
			return nil, r.problem("SKU、商品名称或单位过长")
		}
		key := strings.ToUpper(p.SKU)
		if n, dup := seen[key]; dup {
			return nil, r.problem(fmt.Sprintf("SKU 与第 %d 行重复", n))
		}
		seen[key] = r.number
		base, ok := price(v["base"])
		if !ok {
			return nil, r.problem("单价须为 0.01 至 1000000 元，最多两位小数")
		}
		p.Tiers, err = tiers(base, v["tiers"])
		if err != nil {
			return nil, r.problem(err.Error())
		}
		p.Stock, ok = integer(v["stock"], 0, 1000000)
		if !ok {
			return nil, r.problem("库存须为 0 至 1000000 的整数")
		}
		p.LeadDays, ok = integer(v["lead"], 0, 3650)
		if !ok {
			return nil, r.problem("交期须为 0 至 3650 的整数天")
		}
		for _, alias := range split(v["alias"]) {
			if a := strings.TrimSpace(alias); a != "" {
				p.Aliases = append(p.Aliases, a)
			}
		}
		products = append(products, p)
	}
	return products, nil
}

// Inquiry deliberately ignores unrelated columns such as contacts, account
// numbers and internal costing before presenting text to the quote agent.
func Inquiry(data []byte) (string, error) {
	rows, err := readRows(data, inquiryFields, maxInquiry)
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		v := r.values
		name := v["sku"]
		if name == "" {
			name = v["name"]
		}
		if name == "" {
			return "", r.problem("请填写商品名称或 SKU")
		}
		qty, ok := integer(v["qty"], 1, 1000000)
		if !ok {
			return "", r.problem("询价数量须为 1 至 1000000 的整数")
		}
		if utf8.RuneCountInString(name) > 120 || utf8.RuneCountInString(v["unit"]) > 12 || utf8.RuneCountInString(v["spec"]) > 120 || utf8.RuneCountInString(v["note"]) > 200 {
			return "", r.problem("商品名称、规格、单位或备注过长")
		}
		line := fmt.Sprintf("%s %d%s", name, qty, v["unit"])
		for _, detail := range []string{v["spec"], v["note"]} {
			if detail != "" {
				line += "（" + detail + "）"
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}
