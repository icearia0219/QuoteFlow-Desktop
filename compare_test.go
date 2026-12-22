package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"quoteflow/internal/eval"
	"strings"
	"testing"
)

func TestComparisonSessionAndCounters(t *testing.T) {
	a := localAPI(t)
	// A server default is NOT consent to use it in a browser comparison.
	t.Setenv("QUOTEFLOW_BASE_URL", "https://offline.invalid")
	t.Setenv("QUOTEFLOW_MODEL", "fixture")
	t.Setenv("QUOTEFLOW_API_KEY", "other-secret")
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	const fake = "only-session-secret"
	calls := 0
	http.DefaultTransport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "api.deepseek.com" || req.Header.Get("Authorization") != "Bearer "+fake {
			t.Fatal("model used outside authorized session")
		}
		payload, _ := io.ReadAll(req.Body)
		if bytes.Contains(payload, []byte("木禾生活")) || bytes.Contains(payload, []byte(fake)) {
			t.Fatal("unsafe request body")
		}
		tool, args := "search_products", `{"query":"牛皮纸袋"}`
		switch calls {
		case 2:
			tool, args = "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"500个牛皮纸袋"}],"questions":[]}`
		case 3:
			args = `{"query":"小号白色礼品盒"}`
		case 4:
			tool, args = "propose", `{"changes":[{"sku":"B-21","action":"set","qty":100,"evidence":"要一百个小号礼品盒白色的多少钱"}],"questions":[]}`
		case 5:
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("secret-failure"))}, nil
		default:
			if calls != 1 {
				t.Fatal("unexpected retry")
			}
		}
		out := fmt.Sprintf(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15},"choices":[{"message":{"role":"assistant","tool_calls":[{"type":"function","id":"x%d","function":{"name":"%s","arguments":%q}}]}}]}`, calls, tool, args)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(out))}, nil
	})
	input := map[string]any{"live": true, "limit": 1, "confirmed": true}
	a.call("compare", input, 409)
	a.call("compare", map[string]any{"live": true, "limit": 1}, 400)
	a.call("compare", map[string]any{"limit": 99}, 400)
	snapshot := a.state()
	offline := decoded[eval.Comparison](t, a.call("compare", map[string]int{"limit": 8}, 200))
	if calls != 0 || !offline.OK || offline.Mode != "scripted" || offline.Assisted.AcceptedAndCorrect != 5 {
		t.Fatal("offline execution or consent guard failed")
	}
	a.call("deepseek", map[string]any{"key": fake, "enable": true}, 200)
	b := demoAPI(t, a.handler)
	b.call("compare", input, 409)
	a.call("compare", map[string]any{"live": true, "limit": 1}, 400)
	live := decoded[eval.Comparison](t, a.call("compare", input, 200))
	if !live.OK || live.Mode != "live" || live.Assisted.AcceptedAndCorrect != 1 || calls != 4 {
		t.Fatal("live fixture failed", calls)
	}
	input["limit"] = 8
	stopped := decoded[eval.Comparison](t, a.call("compare", input, 200))
	if stopped.OK || stopped.StopReason != "provider" || stopped.Attempted != 1 || calls != 5 {
		t.Fatal("ignored provider failure")
	}
	if snapshot.Revision != a.state().Revision {
		t.Fatal("evaluation changed business data")
	}
	p := decoded[journalPage](t, a.call("traces?operation=compare&status=success", nil, 200))
	if p.Total != 2 {
		t.Fatal("wrong success count", p.Total)
	}
	for _, r := range p.Items {
		if r.Comparison != nil {
			t.Fatal("summary contains full payload")
		}
		raw := a.call("traces/"+r.ID, nil, 200)
		if bytes.Contains(raw, []byte(fake)) || bytes.Contains(raw, []byte("other-secret")) {
			t.Fatal("secret in run")
		}
		full := decoded[RunRecord](t, raw)
		if full.Comparison == nil {
			t.Fatal("comparison absent")
		}
		if full.Comparison.Mode == "live" {
			if r.TotalTokens != 30 || r.ModelCalls != 2 || r.ToolCalls != 2 || r.UsageReports != 2 || r.PromptVersion == "" {
				t.Fatal("live comparison missing counters")
			}
		} else if r.ModelCalls+r.ToolCalls+r.TotalTokens != 0 {
			t.Fatal("mock usage counted")
		}
	}
}
