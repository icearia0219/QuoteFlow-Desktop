// Package agent turns incoming inquiries into reviewable proposals. It never
// writes to the customer database or sends messages.
package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

// Same upper bound as the server's product and quotation validators, in fen.
const maxUnitPrice int64 = 100_000_000

// Analyze operates on a snapshot. Every proposed price is checked against the
// catalog, even if a language model has interpreted the customer's request.
func Analyze(ctx context.Context, req domain.Request) (domain.Result, error) {
	cfg, enabled := loadConfig()
	if enabled {
		return analyzeRequest(ctx, req, &cfg)
	}
	return AnalyzeLocal(ctx, req)
}

// AnalyzeLocal always runs offline. It does not read or change model settings.
func AnalyzeLocal(ctx context.Context, req domain.Request) (domain.Result, error) {
	return analyzeRequest(ctx, req, nil)
}

func endInterrupted(span *observe.Span, err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		span.End("error", "timeout")
		return
	}
	span.End("cancelled", "cancelled")
}

func analyzeRequest(ctx context.Context, req domain.Request, cfg *config) (domain.Result, error) {
	analysis := observe.Begin(ctx, "agent", "analyze")
	ctx = analysis.Context(ctx)
	validation := observe.Begin(ctx, "guard", "validate_input")
	if err := ctx.Err(); err != nil {
		endInterrupted(validation, err)
		endInterrupted(analysis, err)
		return domain.Result{}, err
	}
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	if req.Current != nil && req.Current.CustomerID != req.Customer.ID {
		validation.End("error", "customer_mismatch")
		analysis.End("error", "customer_mismatch")
		return domain.Result{}, errors.New("客户与报价不匹配")
	}
	if strings.TrimSpace(req.Message) == "" {
		validation.End("error", "missing_message")
		analysis.End("error", "missing_message")
		return domain.Result{}, errors.New("请填写客户的询价内容")
	}
	validation.End("success", "")
	result := domain.Result{Engine: "local"}
	parse := observe.Begin(ctx, "stage", "parse_local")
	proposal := parseLocal(req)
	parse.SetItems(len(proposal.Changes))
	parse.End("success", "")
	if err := ctx.Err(); err != nil {
		endInterrupted(analysis, err)
		return domain.Result{}, err
	}
	if cfg != nil {
		loop := observe.Begin(ctx, "agent", "interpret")
		modelPlan, steps, err := cfg.interpret(loop.Context(ctx), req, proposal)
		if ctx.Err() != nil {
			endInterrupted(loop, ctx.Err())
			endInterrupted(analysis, ctx.Err())
			return domain.Result{}, ctx.Err()
		}
		result.Trace = append(result.Trace, steps...)
		if err == nil {
			loop.End("success", "")
			proposal = modelPlan
			result.Engine = "model"
		} else {
			loop.End("fallback", problemCode(err))
			if probe, ok := ctx.Value(probeKey{}).(*Probe); ok {
				probe.Code = problemCode(err)
			}
			result.Trace = append(result.Trace, domain.Step{Tool: "模型回退", Detail: diagnosis(err) + " 已改用本地规则。"})
		}
	}
	build(ctx, req, &result, proposal)
	if err := ctx.Err(); err != nil {
		endInterrupted(analysis, err)
		return domain.Result{}, err
	}
	analysis.SetItems(len(result.Draft.Items))
	analysis.End("success", "")
	return result, nil
}

func money(cents int64) string { return fmt.Sprintf("¥%d.%02d", cents/100, cents%100) }

func resolveLine(ctx context.Context, req domain.Request, d *domain.Quote, c change, result *domain.Result) {
	p, ok := bySKU(req.Products, c.SKU)
	if !ok {
		d.Questions = addUnique(d.Questions, "请在商品库中确认商品 "+c.SKU+"。")
		return
	}
	index := itemAt(d.Items, p.ID)
	n := c.Qty
	switch c.Action {
	case "remove":
		if index >= 0 {
			d.Items = slices.Delete(d.Items, index, index+1)
		}
		return
	case "add":
		if index >= 0 {
			n += d.Items[index].Qty
		}
	case "subtract":
		if index >= 0 {
			n = d.Items[index].Qty - n
		} else {
			n = -1
		}
	case "set":
	default:
		d.Questions = addUnique(d.Questions, "请确认「"+p.Name+"」的调整方式。")
		return
	}
	if n < 1 || n > 1_000_000 {
		d.Questions = addUnique(d.Questions, askQty(p.Name))
		return
	}
	standard := p.PriceFor(n)
	if standard <= 0 || standard > maxUnitPrice {
		d.Questions = addUnique(d.Questions, "请核对「"+p.Name+"」的起订量与阶梯价。")
		return
	}
	price := standard
	if !c.catalogPrice && index >= 0 && d.Items[index].Qty == n && d.Items[index].Price > 0 && d.Items[index].Price <= maxUnitPrice {
		price = d.Items[index].Price
	}
	if c.PriceDate != "" {
		lookup := observe.Begin(ctx, "lookup", "dated_price")
		ref := lookupDatedPrice(req, p, c.PriceDate)
		lookup.SetItems(len(ref.Sources))
		lookup.End("success", ref.Status)
		result.PriceLookups = append(result.PriceLookups, ref)
		detail := p.Name + " · " + ref.Date + " · "
		if ref.Status == "matched" {
			price = ref.Price
			if c.Price != 0 && c.Price != ref.Price {
				d.Questions = addUnique(d.Questions, fmt.Sprintf("待核价「%s」%s %s，请核实单价后再提交。", p.Name, ref.Date, disputedPrice))
			}
			first := ref.Sources[0]
			detail += fmt.Sprintf("%s V%d，单价 %s/%s。", first.ID, first.Version, money(price), p.Unit)
		} else {
			price = standard
			issue := "没有查到已发送或已成交的报价"
			if ref.Status == "conflict" {
				issue = "查到多个不同单价"
			}
			detail += issue + "，仅按当前阶梯价暂估。"
			d.Questions = addUnique(d.Questions, fmt.Sprintf("待核价「%s」%s %s，暂按 %s/%s 估算，请核实单价后再提交。", p.Name, ref.Date, issue, money(standard), p.Unit))
		}
		result.Trace = append(result.Trace, domain.Step{Tool: "按日期查价", Detail: detail})
	} else if c.Previous && c.Price == 0 {
		if prev, ok := previousLine(req, p.ID); ok && prev.Price > 0 && prev.Price <= maxUnitPrice {
			price = prev.Price
		} else {
			d.Questions = addUnique(d.Questions, "没有「"+p.Name+"」的历史单价，请确认本次报价。")
		}
	}
	if c.PriceDate == "" && c.Price > 0 && c.Price <= maxUnitPrice {
		price = c.Price
	} else if c.PriceDate == "" && c.Price != 0 {
		d.Questions = addUnique(d.Questions, "请确认「"+p.Name+"」的单价。")
	}
	line := domain.Item{ProductID: p.ID, SKU: p.SKU, Name: p.Name, Unit: p.Unit, Qty: n, Price: price, Standard: standard, Evidence: c.Source}
	if c.replaces != "" {
		old, ok := bySKU(req.Products, c.replaces)
		slot := itemAt(d.Items, old.ID)
		if !ok || slot < 0 || index >= 0 {
			d.Questions = addUnique(d.Questions, sizeMergeQuestion)
			return
		}
		index = slot
	}
	if index < 0 {
		d.Items = append(d.Items, line)
	} else {
		d.Items[index] = line
	}
}

func checkItems(req domain.Request, d *domain.Quote) {
	d.Warnings = []string{}
	d.Total = 0
	for i, row := range d.Items {
		p, ok := bySKU(req.Products, row.SKU)
		if !ok || row.Qty < 1 || row.Qty > 1_000_000 || row.Price <= 0 || row.Price > maxUnitPrice {
			d.Questions = addUnique(d.Questions, "请复核「"+row.Name+"」的数量、单价及商品状态。")
			continue
		}
		standard := p.PriceFor(row.Qty)
		d.Items[i].Standard = standard
		if row.Price < standard {
			d.Warnings = append(d.Warnings, fmt.Sprintf("%s 申请单价 %s，低于阶梯价 %s，合计让利 %s，需审批。", p.Name, money(row.Price), money(standard), money((standard-row.Price)*int64(row.Qty))))
		}
		if row.Qty > p.Available() {
			d.Warnings = append(d.Warnings, fmt.Sprintf("%s 可用库存 %d %s，缺 %d %s，请核实补货时间。", p.Name, p.Available(), p.Unit, row.Qty-p.Available(), p.Unit))
		}
		if d.Delivery != "" && req.Now.AddDate(0, 0, p.LeadDays).Format(time.DateOnly) > d.Delivery {
			d.Warnings = append(d.Warnings, fmt.Sprintf("%s 常规交期 %d 天，请确认能否在 %s 交货。", p.Name, p.LeadDays, d.Delivery))
		}
		d.Total += int64(row.Qty) * row.Price
	}
}

func build(ctx context.Context, req domain.Request, result *domain.Result, proposal plan) {
	pricing := observe.Begin(ctx, "stage", "build_quote")
	priceCtx := pricing.Context(ctx)
	log := func(tool, detail string) {
		result.Trace = append(result.Trace, domain.Step{Tool: tool, Detail: detail})
	}
	d := domain.Quote{CustomerID: req.Customer.ID, Date: req.Now.Format(time.DateOnly), Status: "draft", Items: []domain.Item{}, Version: 1}
	result.Mode = "new"
	if req.Current != nil {
		d = *req.Current
		d.Items = append([]domain.Item{}, req.Current.Items...)
		result.Mode = "update"
	}
	d.Questions = append([]string{}, proposal.Questions...)
	if proposal.Simulate {
		result.Mode = "simulate"
	} else if req.Current != nil && len(proposal.Changes) == 0 && proposal.Delivery == "" && len(proposal.Notes) == 0 && (proposal.ClearFollow || proposal.FollowUp != "") {
		result.Mode = "followup"
	}
	log("识别意图", map[string]string{"new": "新建询价", "update": "修改现有报价", "simulate": "试算价格，不修改原报价", "followup": "仅更新跟进安排"}[result.Mode])
	if has(req.Message, "上次", "之前", "上回", "老样子", "原价", "上单", "上批") && !slices.ContainsFunc(proposal.Changes, func(c change) bool { return c.PriceDate != "" }) {
		count := len(historyFor(req))
		log("客户历史", fmt.Sprintf("检索当前客户的 %d 份历史报价，优先参考已成交记录。", count))
	}
	if req.Current != nil {
		log("读取报价", fmt.Sprintf("%s · 第 %d 版，原有 %d 项商品。", d.ID, d.Version, len(d.Items)))
	}
	if result.Mode != "followup" {
		d.Status = "draft"
		for _, c := range proposal.Changes {
			resolveLine(priceCtx, req, &d, c, result)
		}
		if proposal.Delivery != "" {
			d.Delivery = proposal.Delivery
		}
		for _, note := range proposal.Notes {
			if !has(d.Note, note) {
				d.Note = strings.TrimSpace(strings.Join([]string{d.Note, note}, "\n"))
			}
		}
		if len(d.Items) == 0 && len(d.Questions) == 0 {
			d.Questions = append(d.Questions, "请补充商品名称、规格和所需数量。")
		}
		if len(proposal.Changes) == 0 && len(proposal.Keep) == 0 && len(d.Questions) == 0 && proposal.Delivery == "" && !proposal.ClearFollow && proposal.FollowUp == "" && len(proposal.Notes) == 0 && !proposal.Simulate {
			d.Questions = append(d.Questions, "请确认需要变更的商品、数量或跟进日期。")
		}
		if d.Title == "" {
			d.Title = "商品询价"
			if len(d.Items) > 0 {
				d.Title = d.Items[0].Name + "报价"
				if len(d.Items) > 1 {
					d.Title = fmt.Sprintf("%s等 %d 项报价", d.Items[0].Name, len(d.Items))
				}
			}
		}
		log("匹配商品", fmt.Sprintf("从 %d 个商品中匹配，草稿包含 %d 项。", len(req.Products), len(d.Items)))
		check := observe.Begin(priceCtx, "stage", "check_items")
		checkItems(req, &d)
		check.SetItems(len(d.Warnings))
		check.End("success", "")
		log("核对阶梯价", fmt.Sprintf("按商品数量匹配阶梯价，已识别部分合计 %s。", money(d.Total)))
		log("库存与交期", fmt.Sprintf("核对库存与所需天数，共 %d 项风险、%d 项待确认。", len(d.Warnings), len(d.Questions)))
	}
	if proposal.ClearFollow {
		d.FollowUp = ""
		d.AwaitCustomer = true
		log("跟进安排", "取消原跟进提醒。")
	}
	if proposal.FollowUp != "" {
		d.FollowUp = proposal.FollowUp
		d.AwaitCustomer = proposal.CustomerLed
		if d.AwaitCustomer {
			log("跟进安排", d.FollowUp+" 等客户主动联系，当天仅作内部提醒。")
		} else {
			log("跟进安排", "建议于 "+d.FollowUp+" 跟进。")
		}
	}
	result.Draft = d
	pricing.SetItems(len(d.Items))
	pricing.End("success", result.Mode)
	reply := observe.Begin(ctx, "stage", "compose_reply")
	result.Reply = customerReply(req, *result, proposal)
	reply.SetItems(len(d.Questions))
	reply.End("success", "")
}
