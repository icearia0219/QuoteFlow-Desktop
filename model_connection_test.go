package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

// No live providers: both the compatibility route and real inquiry handler
// run in process, with the entire outgoing HTTP exchange supplied here.
func TestModelConnectionOpenAISwitch(t *testing.T) {
	a := localAPI(t)
	const key = "fake-openai-session-secret"
	const rejected = "fake-rejected-session-secret"
	const model = "gpt-5.4-mini"
	const question = "小号白色礼盒100个多少钱"
	private := func(raw []byte) {
		t.Helper()
		for _, value := range []string{key, rejected, a.cookie.Value, "provider-only-error"} {
			if bytes.Contains(raw, []byte(value)) {
				t.Fatal("request body, API response or journal leaked a credential or provider error")
			}
		}
	}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	calls, failed := 0, 0
	http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("unexpected provider request")
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		private(raw)
		if bytes.Contains(raw, []byte("木禾生活")) || bytes.Contains(raw, []byte("林晓")) {
			t.Fatal("unnecessary customer identity in outbound body")
		}
		if r.URL.String() == "https://api.deepseek.com/chat/completions" {
			failed++
			if r.Header.Get("Authorization") != "Bearer "+rejected || calls != 4 || failed != 1 {
				t.Fatal("failed switch used wrong credentials or retried")
			}
			return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("provider-only-error " + rejected))}, nil
		}
		if r.URL.String() != "https://api.openai.com/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Fatal("wrong destination or authentication")
		}
		payload := decoded[map[string]any](t, raw)
		for _, field := range []string{"temperature", "max_tokens", "thinking"} {
			if _, exists := payload[field]; exists {
				t.Fatalf("unexpected GPT option %s", field)
			}
		}
		calls++
		probe := calls <= 2
		budget := float64(8192)
		if probe {
			budget = 4096
		}
		if payload["model"] != model || payload["reasoning_effort"] != "high" || payload["max_completion_tokens"] != budget || payload["store"] != false || payload["parallel_tool_calls"] != false {
			t.Fatal("missing OpenAI reasoning, output budget or privacy settings")
		}
		if bytes.Contains(raw, []byte(question)) == probe {
			t.Fatal("synthetic probe and customer inquiry were mixed")
		}
		sku, query, evidence, qty := "BX-02", "小号白色礼盒", "小号白色礼盒100个", 100
		if probe {
			sku, query, evidence, qty = "BG-01", "牛皮纸袋", "500个牛皮纸袋", 500
		}
		tool, args := "search_products", fmt.Sprintf(`{"query":%q}`, query)
		if calls%2 == 0 {
			if !bytes.Contains(raw, []byte(sku)) {
				t.Fatal("second round is missing catalog evidence")
			}
			tool = "propose"
			args = fmt.Sprintf(`{"changes":[{"sku":%q,"action":"set","qty":%d,"evidence":%q}],"questions":[]}`, sku, qty, evidence)
		}
		result := fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"type":"function","id":"call%d","function":{"name":%q,"arguments":%q}}]}}],"usage":{"prompt_tokens":30,"completion_tokens":10,"total_tokens":40}}`, calls, tool, args)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})
	type status struct {
		Active                   bool
		Selection, LastSelection *agent.ModelSelection
		Last                     *agent.Probe
	}
	connect := func(body any) status {
		t.Helper()
		raw := a.call("deepseek", body, 200)
		private(raw)
		return decoded[status](t, raw)
	}
	selection := agent.ModelSelection{Provider: "openai", Model: model, Effort: "high"}
	s := connect(map[string]any{"provider": "openai", "model": model, "effort": "high", "key": key, "enable": true})
	if !s.Active || s.Selection == nil || *s.Selection != selection || s.Last == nil || !s.Last.Passed || s.Last.Requests != 2 || calls != 2 || strings.Join(s.Last.Tools, ",") != "search_products,propose" {
		t.Fatal("two-round synthetic probe did not enable the selected model")
	}
	analyze := func(engine string, wantCalls int) {
		t.Helper()
		raw := a.call("analyze", map[string]string{"customerId": "c01", "message": question}, 200)
		private(raw)
		result := decoded[domain.Result](t, raw)
		if calls != wantCalls || result.Engine != engine || result.Draft.Total != 52000 || len(result.Draft.Items) != 1 || result.Draft.Items[0].SKU != "BX-02" {
			t.Fatalf("wrong inquiry engine, call count or price: %s, %d, %d", result.Engine, calls, result.Draft.Total)
		}
		trace := readRecord(t, a, result.TraceID)
		if engine == "model" && (trace.Provider != "openai" || trace.Model != model || trace.Effort != "high") {
			t.Fatal("trace must record the selected preset and effort")
		}
		if engine == "model" && (trace.ModelCalls != 2 || trace.ToolCalls != 2 || trace.TotalTokens != 80) {
			t.Fatal("lost the two-round inquiry trace")
		}
	}
	analyze("model", 4)
	s = connect(map[string]any{"provider": "deepseek", "model": agent.DeepSeekModel, "effort": "disabled", "key": rejected, "enable": true})
	if !s.Active || s.Selection == nil || *s.Selection != selection || s.LastSelection == nil || s.LastSelection.Provider != "deepseek" || s.Last == nil || s.Last.Passed || s.Last.Status != 401 || failed != 1 {
		t.Fatal("failed test replaced the active connection or lost the attempted selection")
	}
	analyze("model", 6)
	private(a.call("deepseek", nil, 200))
	private(a.call("state", nil, 200))
	s = connect(map[string]bool{"disconnect": true})
	if s.Active || s.Selection != nil || s.LastSelection != nil || s.Last != nil {
		t.Fatal("disconnect retained provider state")
	}
	analyze("local", 6)
	logs := a.call("traces", nil, 200)
	private(logs)
	for _, row := range decoded[journalPage](t, logs).Items {
		raw := a.call("traces/"+row.ID, nil, 200)
		private(raw)
		if bytes.Contains(raw, []byte(question)) {
			t.Fatal("raw inquiry in technical trace")
		}
	}
}
