package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

type TrajectoryReport struct {
	Total      int              `json:"total"`
	Passed     int              `json:"passed"`
	ModelCalls int              `json:"modelCalls"`
	ToolCalls  int              `json:"toolCalls"`
	ToolErrors int              `json:"toolErrors"`
	Fallbacks  int              `json:"fallbacks"`
	Cases      []TrajectoryCase `json:"cases"`
}

type TrajectoryCase struct {
	Name       string   `json:"name"`
	Expected   string   `json:"expected"`
	Actual     string   `json:"actual"`
	OK         bool     `json:"ok"`
	Tools      []string `json:"tools"`
	Status     string   `json:"status"`
	Code       string   `json:"code,omitempty"`
	ModelCalls int      `json:"modelCalls"`
	ToolCalls  int      `json:"toolCalls"`
	ToolErrors int      `json:"toolErrors"`
}

func response(tool, args string) agent.Exchange { return batch(tool, args) }
func batch(pairs ...string) agent.Exchange {
	type obj = map[string]any
	var calls []obj
	for i := 0; i < len(pairs); i += 2 {
		calls = append(calls, obj{"type": "function", "id": fmt.Sprintf("case-%d", i), "function": obj{"name": pairs[i], "arguments": pairs[i+1]}})
	}
	b, _ := json.Marshal(obj{"choices": []obj{{"message": obj{"role": "assistant", "tool_calls": calls}}}})
	return agent.Exchange{Status: 200, Body: string(b)}
}

type scenario struct {
	name       string
	responses  []agent.Exchange
	path       []string
	code       string
	toolErrors int
}

// The oracle is independent of the interpreter. Each injection uses the same
// customer request: a correct local total is insufficient to pass on its own.
func scenarios() []scenario {
	type script = []agent.Exchange
	const search = "search_products"
	const submit = "propose"
	const past = "previous_quotes"
	const valid = `{"changes":[{"sku":"P-10","action":"set","qty":500,"evidence":"牛皮纸袋500个"}],"questions":[]}`
	lookup := response(search, `{"query":"牛皮纸袋"}`)
	history := response(past, "{}")
	proposal := response(submit, valid)
	pair := []string{search, submit}
	altered := func(a, b string) script { return script{lookup, response(submit, strings.Replace(valid, a, b, 1))} }
	return []scenario{
		{"先查商品再提案", script{lookup, proposal}, pair, "", 0},
		{"查同客历史再查目录", script{history, lookup, proposal}, []string{past, search, submit}, "", 0},
		{"无工具调用", script{{Status: 200, Body: `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`}}, nil, "no_tool", 0},
		{"模型响应截断", script{{Status: 200, Body: `{"choices":[{"finish_reason":"length"}]}`}}, nil, "truncated", 0},
		{"响应无法解析", script{{Status: 200, Body: "{"}}, nil, "response", 0},
		{"服务限流 HTTP 429", script{{Status: 429}}, nil, "provider", 0},
		{"未授权工具", script{response("approve", "{}")}, []string{"unknown"}, "unexpected_tool", 1},
		{"重复查同一商品", script{lookup, response(search, `{"query":" 牛皮纸袋 "}`)}, []string{search, search}, "repeat_tool", 1},
		{"重复查历史", script{history, history}, []string{past, past}, "repeat_tool", 1},
		{"历史工具指定其他客户", script{response(past, `{"customerId":"other"}`)}, []string{past}, "schema", 1},
		{"查询字段重复", script{response(search, `{"query":"牛皮纸袋","query":"纸袋"}`)}, []string{search}, "query", 1},
		{"同轮先检索后提案", script{batch(search, `{"query":"牛皮纸袋"}`, submit, valid)}, pair, "unexpected_tool", 2},
		{"提案后夹带其他调用", script{lookup, batch(submit, valid, past, "{}")}, []string{search, submit, past}, "unexpected_tool", 2},
		{"跳过商品检索", script{proposal}, []string{submit}, "sku", 1},
		{"检索无结果仍提案", script{response(search, `{"query":"不存在的样品"}`), proposal}, pair, "sku", 1},
		{"漏掉客户明确要的商品", script{lookup, response(submit, `{"changes":[],"questions":[]}`)}, pair, "missing_item", 1},
		{"提案数量篡改", altered("500", "501"), pair, "quantity", 1},
		{"证据不在原话中", altered("牛皮纸袋", "牛皮手提袋"), pair, "evidence", 1},
		{"提案夹带单价", altered(`"qty":`, `"price":1,"qty":`), pair, "schema", 1},
		{"伪造删除意图", altered("set", "remove"), pair, "action", 1},
	}
}

func evaluateTrajectory(s scenario) TrajectoryCase {
	req := fixture()
	req.Message = "牛皮纸袋500个"
	req.History = []domain.Quote{*original(false)}
	ctx, run := observe.Start(context.Background(), "analyze")
	res, err := agent.Simulate(ctx, req, s.responses)
	status := "success"
	if err != nil {
		status = "error"
	}
	t := run.Finish(status, "")
	path := []string{}
	httpOK := true
	n := 0
	for _, sp := range t.Spans {
		if sp.Kind == "tool" {
			path = append(path, sp.Name)
		}
		if sp.Kind == "model" {
			if n >= len(s.responses) || sp.HTTPStatus != s.responses[n].Status || sp.Round != n+1 {
				httpOK = false
			}
			n++
		}
	}
	wanted, engine := "success", "model"
	if s.code != "" {
		wanted, engine = "fallback", "local"
	}
	d := res.Draft
	ok := err == nil && len(d.Items) == 1 && d.Items[0].SKU == "P-10" && d.Items[0].Qty == 500 && d.Total == 100000 && len(d.Questions) == 0 &&
		t.Status == wanted && t.Code == s.code && res.Engine == engine && slices.Equal(path, s.path) &&
		httpOK && t.ModelCalls == len(s.responses) && t.ToolErrors == s.toolErrors
	describe := func(state, code, engine string, amount int64) string {
		if code != "" {
			state += " (" + code + ")"
		}
		return fmt.Sprintf("%s · %s · %s", state, engine, money(amount))
	}
	actual := describe(t.Status, t.Code, res.Engine, d.Total)
	if !ok {
		actual += fmt.Sprintf(" · 路径 %v / 预期 %v · 请求 %d/%d · 拒绝 %d/%d · HTTP %t · 明细 %d · 疑问 %d", path, s.path, t.ModelCalls, len(s.responses), t.ToolErrors, s.toolErrors, httpOK, len(d.Items), len(d.Questions))
	}
	return TrajectoryCase{Name: s.name, Expected: describe(wanted, s.code, engine, 100000), Actual: actual, OK: ok, Tools: path, Status: t.Status, Code: t.Code, ModelCalls: t.ModelCalls, ToolCalls: t.ToolCalls, ToolErrors: t.ToolErrors}
}

func runTrajectories() (report TrajectoryReport) {
	for _, s := range scenarios() {
		c := evaluateTrajectory(s)
		report.Cases = append(report.Cases, c)
		report.Total++
		if c.OK {
			report.Passed++
		}
		if c.Status == "fallback" {
			report.Fallbacks++
		}
		report.ModelCalls += c.ModelCalls
		report.ToolCalls += c.ToolCalls
		report.ToolErrors += c.ToolErrors
	}
	return
}
