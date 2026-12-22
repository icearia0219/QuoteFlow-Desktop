package main

import (
	"fmt"
	"quoteflow/internal/domain"
)

func seed(demo bool) Workspace {
	w := Workspace{Customers: []domain.Customer{}, Products: []domain.Product{}, Quotes: []domain.Quote{}, History: []domain.Quote{}, Logs: []Entry{}, Demo: demo}
	if !demo {
		return w
	}
	add := func(sku, name, unit string, price int64, stock, days int, aliases []string, tiers ...domain.Tier) {
		w.Products = append(w.Products, domain.Product{ID: sku, SKU: sku, Name: name, Unit: unit, Aliases: aliases, Tiers: append([]domain.Tier{{Min: 1, Price: price}}, tiers...), Stock: stock, LeadDays: days})
	}
	add("BG-01", "牛皮纸袋", "个", 300, 6200, 3, []string{"纸袋", "牛皮袋", "手提纸袋"}, domain.Tier{Min: 300, Price: 240}, domain.Tier{Min: 500, Price: 200})
	add("BX-01", "白色礼品盒（大号）", "个", 850, 800, 5, []string{"礼品盒", "盒子", "白色礼品盒", "大号礼盒", "大号白色礼品盒"}, domain.Tier{Min: 200, Price: 720})
	add("BX-02", "白色礼品盒（小号）", "个", 520, 1250, 3, []string{"礼品盒", "盒子", "白色礼品盒", "小号礼盒", "小号白色礼品盒"}, domain.Tier{Min: 200, Price: 450})
	add("BG-02", "帆布袋", "个", 1680, 2800, 6, []string{"帆布包", "帆布手提袋"}, domain.Tier{Min: 500, Price: 1380})
	add("ST-01", "封口贴", "张", 35, 18000, 2, []string{"贴纸", "标签贴"}, domain.Tier{Min: 1000, Price: 20})
	add("BG-03", "透明手提袋", "个", 450, 5000, 2, []string{"透明袋", "透明包装袋"})
	add("BX-03", "瓦楞纸箱", "个", 920, 850, 3, []string{"纸箱", "瓦楞箱"})
	add("CD-01", "感谢卡", "张", 150, 6000, 2, []string{"贺卡", "卡片"})
	add("BX-04", "抽屉礼盒", "个", 2450, 1200, 7, []string{"抽屉盒"})
	add("BG-04", "棉麻束口袋", "个", 650, 2000, 4, []string{"束口袋"})
	for i, c := range [][3]string{
		{"木禾生活", "林晓", "常用牛皮纸袋，报价请注明交期"},
		{"山野咖啡", "周泽", "新品包装采购"}, {"浮光设计", "陈静", "对接设计部"}, {"青屿茶社", "刘珂", "节日茶礼系列"},
		{"向日葵花艺", "杨青", "周一休息"}, {"森屿文创", "李明", "先确认样品"}, {"悦己烘焙", "张瑾", "常规补货"},
		{"小满集物", "季然", "门店自提"}, {"北岸书店", "蒋安", "活动物料"}, {"一叶品牌", "韩芊", "联系采购组"},
	} {
		w.Customers = append(w.Customers, domain.Customer{ID: fmt.Sprintf("c%02d", i+1), Name: c[0], Contact: c[1], Note: c[2]})
	}
	type line struct{ product, qty int }
	for i, r := range []struct {
		customer      int
		title, status string
		age, follow   int
		lines         []line
	}{
		{0, "冬日市集手提包装", "sent", 0, 0, []line{{0, 500}, {1, 200}}},
		{1, "咖啡节帆布袋", "pending", 0, 1, []line{{3, 600}}},
		{2, "品牌礼赠套装", "draft", 0, 2, []line{{2, 500}, {7, 500}}},
		{3, "新年茶礼包装", "approved", 1, 0, []line{{8, 360}, {9, 360}}},
		{4, "花束手提袋", "sent", 1, -1, []line{{5, 800}}},
		{5, "文创周边礼盒", "won", 2, 0, []line{{8, 600}}},
		{6, "烘焙包装补货", "pending", 3, 0, []line{{0, 1800}, {4, 3000}}},
		{7, "新店开业物料", "sent", 4, 0, []line{{3, 240}, {7, 500}}},
		{8, "读书会环保袋", "won", 5, 0, []line{{3, 220}}},
		{9, "样品运输纸箱", "lost", 6, 0, []line{{6, 150}}},
		{0, "门店纸袋补货", "won", 8, 0, []line{{0, 1200}}},
		{2, "礼品包装样单", "sent", 10, 2, []line{{1, 50}}},
		{3, "茶样束口袋", "won", 13, 0, []line{{9, 500}}},
	} {
		q := domain.Quote{ID: fmt.Sprintf("QT-%04d", 1026-i), CustomerID: w.Customers[r.customer].ID, Title: r.title, Status: r.status, Date: day(-r.age), Version: 1, Revision: 1, Delivery: day(12 - r.age), Questions: []string{}, Warnings: []string{}}
		if q.Status != "won" && q.Status != "lost" {
			q.FollowUp = day(r.follow)
		}
		for _, l := range r.lines {
			p := w.Products[l.product]
			price := p.PriceFor(l.qty)
			q.Items = append(q.Items, domain.Item{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Qty: l.qty, Price: price, Standard: price, Unit: p.Unit, Evidence: fmt.Sprintf("%s %d%s", p.Name, l.qty, p.Unit)})
			q.Total += int64(l.qty) * price
		}
		q.Issuer = "青禾包装"
		q.ClientName, q.ClientContact = w.Customers[r.customer].Name, w.Customers[r.customer].Contact
		w.Quotes = append(w.Quotes, q)
	}
	w.log(w.Quotes[0], "示例询价", "500 个牛皮纸袋，200 个大号白色礼品盒。", []domain.Step{{Tool: "查询商品", Detail: "BG-01、BX-01"}, {Tool: "计算阶梯价", Detail: "纸袋 2.00 元，礼品盒 7.20 元"}}, "local")
	return w
}
