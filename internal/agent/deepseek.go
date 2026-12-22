package agent

import (
	"context"
	"strings"
	"time"

	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

const DeepSeekModel = "deepseek-flash"
const deepSeekBase = "https://api.deepseek.com"

type Probe struct {
	Code       string   `json:"code,omitempty"`
	Retry      string   `json:"retry,omitempty"`
	Passed     bool     `json:"passed"`
	DurationMS int64    `json:"durationMs"`
	Requests   int      `json:"requests"`
	Status     int      `json:"status"`
	Tools      []string `json:"tools"`
	Message    string   `json:"message"`
}
type probeKey struct{}

func AnalyzeDeepSeek(ctx context.Context, key string, req domain.Request) (domain.Result, error) {
	return analyzeRequest(ctx, req, &config{base: deepSeekBase, key: key, model: DeepSeekModel})
}

// This probe has no workspace argument and cannot send any saved customer data.
func TestDeepSeek(ctx context.Context, key string) Probe {
	return probeModel(ctx, config{base: deepSeekBase, model: DeepSeekModel, key: key})
}

func probeModel(ctx context.Context, cfg config) Probe {
	start := time.Now()
	result := Probe{Tools: []string{}}
	ctx = context.WithValue(ctx, probeKey{}, &result)
	sample := domain.Request{
		Now:      time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
		Customer: domain.Customer{ID: "demo"},
		Products: []domain.Product{{ID: "demo-bag", SKU: "BG-01", Name: "牛皮纸袋", Unit: "个", Stock: 2000, Tiers: []domain.Tier{{Min: 1, Price: 300}, {Min: 500, Price: 200}}}},
		Message:  "请查一下商品目录，我要500个牛皮纸袋。",
	}
	out, err := analyzeRequest(ctx, sample, &cfg)
	result.DurationMS = time.Since(start).Milliseconds()
	verification := observe.Begin(ctx, "guard", "verify_probe")
	defer func() {
		if ctx.Err() != nil {
			endInterrupted(verification, ctx.Err())
		} else if result.Passed {
			verification.End("success", "")
		} else {
			verification.End("error", result.Code)
		}
	}()
	var seen, proposed bool
	for _, step := range out.Trace {
		switch step.Tool {
		case "search_products":
			seen = true
		case "propose":
			proposed = true
		}
	}
	result.Passed = err == nil && out.Engine == "model" && seen && proposed && len(out.Draft.Items) == 1 &&
		out.Draft.Items[0].SKU == "BG-01" && out.Draft.Items[0].Qty == 500 &&
		out.Draft.Items[0].Price == 200 && out.Draft.Total == 100000 && len(out.Draft.Questions) == 0
	if result.Passed {
		result.Message = "工具调用通过，500 个牛皮纸袋按阶梯价计算为 ¥1,000.00。"
		return result
	}
	if result.Status == 200 {
		if err != nil {
			result.Code = "timeout"
		}
		if result.Code == "" {
			switch {
			case !seen || !proposed || out.Engine != "model":
				result.Code = "no_tool"
			case len(out.Draft.Questions) > 0:
				result.Code = "questions"
			default:
				result.Code = "amount"
			}
		}
		result.Message = diagnosis(problem(result.Code))
		return result
	}
	result.Message = map[int]string{0: "无法连接服务，请检查网络或稍后再试。", 400: "模型请求格式未被接受。", 401: "密钥验证失败，请核对后重试。", 402: "账户余额不足。", 403: "请求被服务拒绝，请检查密钥权限。", 404: "未找到该模型或接口。", 429: "调用频率受限，请稍后再试。"}[result.Status]
	if strings.TrimSpace(result.Message) == "" {
		result.Message = "本次请求未成功，未启用该密钥。"
	}
	return result
}
