package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

func tracedAnalysis(t *testing.T, req domain.Request) (domain.Result, observe.Trace) {
	t.Helper()
	ctx, run := observe.Start(context.Background(), "analyze")
	r, err := Analyze(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	trace := run.Finish("success", "")
	data, _ := json.Marshal(trace)
	if strings.Contains(string(data), "test-only-secret") || strings.Contains(string(data), "private-test") || strings.Contains(string(data), "纸袋") {
		t.Fatal("unsafe telemetry field")
	}
	return r, trace
}

func TestAgentTrace(t *testing.T) {
	for _, tc := range []struct {
		usage          string
		reports, total int
	}{
		{`{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70}`, 2, 140},
		{`{"prompt_tokens":-5,"completion_tokens":9,"total_tokens":4}`, 0, 0},
		{`{"prompt_tokens":25,"completion_tokens":"invalid","total_tokens":33}`, 0, 0},
		{`null`, 0, 0},
	} {
		req := fixture(t)
		req.Message = "牛皮纸袋500个，private-test"
		var n atomic.Int32
		configureMock(t, func(w http.ResponseWriter, r *http.Request) {
			count := n.Add(1)
			name, args := "search_products", `{"query":"牛皮纸袋"}`
			if count == 2 {
				name, args = "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"牛皮纸袋500个"}],"questions":[]}`
			}
			fmt.Fprintf(w, `{"usage":%s,"choices":[{"message":{"role":"assistant","tool_calls":[{"type":"function","id":"private-test","function":{"name":%q,"arguments":%q}}]}}]}`, tc.usage, name, args)
		})
		result, tr := tracedAnalysis(t, req)
		if result.Engine != "model" || result.Draft.Total != 100000 || tr.Status != "success" || tr.ModelCalls != 2 || tr.ToolCalls != 2 || tr.ToolErrors != 0 || tr.PromptVersion == "" || tr.UsageReports != tc.reports || tr.TotalTokens != tc.total {
			t.Fatalf("wrong trace: %+v", tr)
		}
		indices := map[string]int{}
		for _, s := range tr.Spans {
			indices[s.Name]++
			if s.Status != "success" {
				t.Errorf("unsealed or failed step: %+v", s)
			}
			if s.Kind == "model" && (s.HTTPStatus != 200 || s.Round != indices[s.Name]) {
				t.Fatalf("wrong provider metadata %+v", s)
			}
		}
		for _, name := range []string{"parse_local", "interpret", "build_context", "search_products", "validate_proposal", "propose", "build_quote", "check_items", "compose_reply"} {
			if indices[name] != 1 {
				t.Errorf("step %s absent or repeated", name)
			}
		}
	}
}

func TestTraceInvalidToolsAndLoopGuard(t *testing.T) {
	for _, tc := range []struct {
		name, tool, arg, code string
		calls                 int32
	}{
		{"repeated", "search_products", `{"query":" 纸袋 "}`, "repeat_tool", 2},
		{"history", "previous_quotes", "{}", "repeat_tool", 2},
		{"invalid-history", "previous_quotes", `{"customerId":"private-test"}`, "schema", 1},
		{"invalid-null", "previous_quotes", `null`, "schema", 1},
		{"extra", "search_products", `{"query":"纸袋","extra":"private-test"}`, "query", 1},
		{"duplicate", "search_products", `{"query":"纸袋","query":"盒子"}`, "query", 1},
		{"trailing", "search_products", `{"query":"纸袋"} null`, "query", 1},
		{"long", "search_products", `{"query":"` + strings.Repeat("袋", 301) + `"}`, "query", 1},
		{"unknown", "private-test", "{}", "unexpected_tool", 1},
		{"rejected", "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":501,"evidence":"纸袋500个"}],"questions":[]}`, "quantity", 2},
		{"optional-price", "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"纸袋500个","unit_price_fen":0}],"questions":[]}`, "schema", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := fixture(t)
			req.Message = "纸袋500个"
			var n atomic.Int32
			configureMock(t, func(w http.ResponseWriter, r *http.Request) {
				count := n.Add(1)
				if count == 1 && tc.calls == 2 && tc.tool != "previous_quotes" {
					respondTool(w, 1, "search_products", `{"query":"纸袋"}`)
					return
				}
				respondTool(w, int(count), tc.tool, tc.arg)
			})
			result, tr := tracedAnalysis(t, req)
			if result.Engine != "local" || result.Draft.Total != 100000 || tr.Status != "fallback" || tr.Code != tc.code || tr.ModelCalls != int(tc.calls) || tr.ToolErrors != 1 || tr.ToolCalls != int(tc.calls) || n.Load() != tc.calls {
				t.Errorf("expected %s/%d, got status=%s code=%s model=%d tools=%d errors=%d", tc.code, tc.calls, tr.Status, tr.Code, tr.ModelCalls, tr.ToolCalls, tr.ToolErrors)
			}
		})
	}
}

func TestCancellationTrace(t *testing.T) {
	req := fixture(t)
	req.Message = "牛皮纸袋500个"
	ctx, run := observe.Start(context.Background(), "analyze")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	configureMock(t, func(http.ResponseWriter, *http.Request) { cancel() })
	if _, err := Analyze(ctx, req); err != context.Canceled {
		t.Fatal(err)
	}
	tr := run.Finish("cancelled", "cancelled")
	if tr.ModelCalls != 1 || tr.ToolCalls != 0 {
		t.Fatal(tr)
	}
	for _, s := range tr.Spans {
		if s.Kind == "model" && s.Status != "cancelled" {
			t.Fatalf("interrupted model not recorded: %+v", s)
		}
	}
}

func TestProbeCorrectionTrace(t *testing.T) {
	req := fixture(t)
	req.Message = "500个纸袋"
	var n atomic.Int32
	configureMock(t, func(w http.ResponseWriter, r *http.Request) {
		count := int(n.Add(1))
		switch count {
		case 1:
			respondTool(w, count, "search_products", `{"query":"纸袋"}`)
		case 2:
			respondTool(w, count, "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":900,"evidence":"500个纸袋"}],"questions":[]}`)
		case 3:
			respondTool(w, count, "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"500个纸袋"}],"questions":[]}`)
		default:
			t.Error("unexpected second retry")
		}
	})
	ctx, run := observe.Start(context.Background(), "deepseek")
	probe := &Probe{}
	result, err := Analyze(context.WithValue(ctx, probeKey{}, probe), req)
	if err != nil || result.Engine != "model" || result.Draft.Total != 100000 || probe.Retry == "" {
		t.Fatalf("failed correction %v, %v", err, probe)
	}
	tr := run.Finish("success", "")
	retries := 0
	for _, s := range tr.Spans {
		if s.Kind == "retry" && s.Round == 2 && s.Code == "quantity" {
			retries++
		}
	}
	if tr.Status != "success" || retries != 1 || tr.ModelCalls != 3 || tr.ToolCalls != 3 || tr.ToolErrors != 1 {
		t.Fatalf("missing correction in trace: %+v", tr)
	}
}

func TestProviderFailureTrace(t *testing.T) {
	for _, tc := range []struct {
		name, response, code string
		status, tokens       int
	}{
		{"network_error", "test-only-secret", "provider", 429, 0},
		{"truncated", `{"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30},"choices":[{"finish_reason":"length"}]}`, "truncated", 200, 30},
		{"no_tool", `{"choices":[{"message":{"role":"assistant","content":"private-test"}}]}`, "no_tool", 200, 0},
		{"malformed", "invalid JSON private-test", "response", 200, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := fixture(t)
			req.Message = "500个纸袋"
			configureMock(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.response)
			})
			r, tr := tracedAnalysis(t, req)
			if tr.Status != "fallback" || tr.Code != tc.code || tr.ModelCalls != 1 || tr.TotalTokens != tc.tokens || tr.ToolCalls != 0 || r.Draft.Total != 100000 {
				t.Fatal(tr)
			}
			for _, s := range tr.Spans {
				if s.Kind == "model" && (s.HTTPStatus != tc.status || s.Status != "error" || s.Code != tc.code) {
					t.Fatal(s)
				}
			}
		})
	}
}

func TestDatedPriceAndInputTrace(t *testing.T) {
	req := fixture(t)
	req.Message = "纸袋500个，价格还是按昨天的算吧"
	out, tr := tracedAnalysis(t, req)
	var lookup, parent observe.Span
	for _, s := range tr.Spans {
		switch s.Name {
		case "build_quote":
			parent = s
		case "dated_price":
			lookup = s
		}
	}
	if tr.ModelCalls != 0 || tr.PromptVersion != "" || out.Engine != "local" || lookup.Code != "missing" || parent.ID == "" || lookup.ParentID != parent.ID || len(out.Draft.Questions) == 0 {
		t.Fatalf("missing date lookup: %+v", tr)
	}
	req.Current = &domain.Quote{CustomerID: "private-test"}
	ctx, run := observe.Start(context.Background(), "analyze")
	if _, err := AnalyzeLocal(ctx, req); err == nil {
		t.Fatal("mismatched customer accepted")
	}
	tr = run.Finish("error", "validation")
	if len(tr.Spans) != 2 || tr.Spans[1].Name != "validate_input" || tr.Spans[1].Code != "customer_mismatch" || tr.Spans[1].Status != "error" {
		t.Fatalf("missing input rejection: %+v", tr)
	}
}

func TestTraceRoundLimit(t *testing.T) {
	req := fixture(t)
	req.Message = "500个纸袋"
	var n atomic.Int32
	configureMock(t, func(w http.ResponseWriter, r *http.Request) {
		count := int(n.Add(1))
		respondTool(w, count, "search_products", fmt.Sprintf(`{"query":"no-hit-%d"}`, count))
	})
	_, tr := tracedAnalysis(t, req)
	if tr.ModelCalls != 5 || tr.ToolCalls != 5 || tr.Code != "limit" || tr.Status != "fallback" || n.Load() != 5 {
		t.Fatal(tr)
	}
}
