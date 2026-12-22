package main

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
	"quoteflow/internal/eval"
	"quoteflow/internal/observe"
)

// Only the browser's verified, opt-in session key can be used here. Never
// fall back to an environment key or change provider half way through a run.
func (d *connection) compareLive(c *gin.Context, limit int, route *modelRoute) (eval.Comparison, error) {
	d.mu.Lock()
	if d.closed || d.client == nil {
		d.mu.Unlock()
		record(c).Code = "connection_required"
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "请先在工作区设置中测试并启用本次登录会话的模型连接。"})
		return eval.Comparison{}, nil
	}
	if d.checking || d.comparison != nil {
		d.mu.Unlock()
		record(c).Code = "comparison_busy"
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "当前会话已有连接测试或评测正在进行。"})
		return eval.Comparison{}, nil
	}
	client, err := resolveRoute(d.client, route)
	if err != nil || client == nil || route != nil && route.Mode != "direct" {
		d.mu.Unlock()
		fail(c, modelChanged)
		return eval.Comparison{}, nil
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	record(c).recordModel(client)
	d.comparison = cancel
	d.mu.Unlock()
	defer func() {
		cancel()
		d.mu.Lock()
		d.comparison = nil
		d.mu.Unlock()
	}()
	return eval.CompareWith(ctx, limit, func(ctx context.Context, req domain.Request) (domain.Result, error) {
		return client.Analyze(ctx, req)
	})
}

func compare(c *gin.Context) {
	var in struct {
		Route     *modelRoute `json:"route"`
		Live      bool        `json:"live"`
		Limit     int         `json:"limit"`
		Confirmed bool        `json:"confirmed"`
	}
	if !bind(c, &in) {
		return
	}
	r := record(c)
	if in.Live && !in.Confirmed {
		r.Code = "confirmation_required"
		c.AbortWithStatusJSON(400, gin.H{"error": "真实模型请求可能计费，请先确认本次评测。"})
		return
	}
	if in.Limit != 1 && in.Limit != 4 && in.Limit != 8 {
		c.AbortWithStatusJSON(400, gin.H{"error": "请选择 1、4 或 8 条样例。"})
		return
	}
	var report eval.Comparison
	var err error
	label := "compare_scripted"
	if in.Live {
		label = "compare_live"
	}
	stage := observe.Begin(c.Request.Context(), "eval", label)
	if in.Live {
		report, err = scope(c).model.compareLive(c, in.Limit, in.Route)
		if c.IsAborted() {
			return
		}
	} else {
		report, err = eval.Compare(c.Request.Context(), false, in.Limit)
	}
	if err != nil {
		stage.End("error", "validation")
		fail(c, err)
		return
	}
	r.Comparison = &report
	stage.SetItems(report.Attempted)
	switch {
	case report.StopReason == "cancelled":
		r.Code = "cancelled"
		stage.End("cancelled", r.Code)
	case report.StopReason != "":
		r.Code = report.StopReason
		stage.End("error", r.Code)
	case !report.OK:
		r.Code = "regression"
		stage.End("error", r.Code)
	case in.Live && report.Assisted.Fallbacks > 0:
		stage.End("fallback", "partial")
	default:
		stage.End("success", "")
	}
	c.JSON(200, report)
}

// Store the two child traces once, in each case. Only real provider traffic
// contributes to the request counters seen on the team runs page.
func (r *RunRecord) comparisonUsage() {
	if r.Comparison == nil || r.Comparison.Mode != "live" {
		return
	}
	use := r.Comparison.Assisted
	r.ModelCalls, r.ToolCalls, r.ToolErrors = use.ModelCalls, use.ToolCalls, use.ToolErrors
	r.PromptTokens, r.CompletionTokens, r.TotalTokens = use.PromptTokens, use.CompletionTokens, use.TotalTokens
	r.UsageReports = use.UsageReports
	for _, pair := range r.Comparison.Cases {
		if v := pair.Assisted.Trace.PromptVersion; v != "" {
			r.PromptVersion = v
			break
		}
	}
}
