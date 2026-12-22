package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"quoteflow/internal/observe"
)

// No network access. The same client used by the interpreter receives a
// controlled RoundTripper that will fail on an unexpected endpoint or retry.
type claudeFixture func(*http.Request) (*http.Response, error)

func (f claudeFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func claudeResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://example.invalid/other"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}
func claudeConfig(rt claudeFixture) config {
	return config{provider: "anthropic", base: "https://api.anthropic.com/v1", model: "claude-sonnet-5-5", key: "secret-fixture", effort: "medium", transport: rt}
}

const (
	claudeSearch  = `{"type":"tool_use","name":"search_products","id":"toolu_1","input":{"query":"纸袋"}}`
	claudePropose = `{"type":"tool_use","name":"propose","id":"toolu_3","input":{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"500个纸袋"}],"questions":[]}}`
)

func claudeReply(blocks string) (*http.Response, error) {
	return claudeResponse(200, `{"role":"assistant","stop_reason":"tool_use","content":[`+blocks+`],"usage":{"input_tokens":20,"cache_read_input_tokens":50,"cache_creation_input_tokens":8,"output_tokens":15}}`)
}

func TestAnthropicLoopPreservesBlocksAndGroupsResults(t *testing.T) {
	req := fixture(t)
	req.Customer.Phone = "phone-fixture-only"
	req.Message = "来500个纸袋"
	calls := 0
	cfg := claudeConfig(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://api.anthropic.com/v1/messages" || r.Header.Get("x-api-key") != "secret-fixture" || r.Header.Get("anthropic-version") != "2026-10-21" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected endpoint or headers")
		}
		raw, _ := io.ReadAll(r.Body)
		if has(string(raw), "secret-fixture", "木禾生活", "confidential", "phone-fixture-only", "tool_calls", "temperature", "top_p", "top_k") {
			t.Fatal("unexpected data in request")
		}
		var body struct {
			System   string
			Model    string
			Messages []object
			Thinking object
			Output   object `json:"output_config"`
			Tools    []object
		}
		if json.Unmarshal(raw, &body) != nil || body.System != instruction || body.Model != "claude-sonnet-5-5" || body.Thinking["type"] != "adaptive" || body.Output["effort"] != "medium" || len(body.Tools) != 3 {
			t.Fatal("missing instruction, model settings or tools")
		}
		for i, d := range body.Tools {
			if d["name"] != tools[i]["function"].(object)["name"] || d["input_schema"].(object)["type"] != "object" || d["function"] != nil {
				t.Fatal("wrong schema")
			}
		}
		turns := body.Messages
		if calls == 1 {
			if len(turns) != 1 || turns[0]["role"] != "user" {
				t.Fatal("system must be top-level")
			}
			return claudeReply(`{"type":"thinking","thinking":"","signature":"private-signature-value"},{"type":"redacted_thinking","data":"opaque-123"},{"type":"text","text":"temporary-server-message"},` + claudeSearch + `,{"type":"tool_use","name":"previous_quotes","id":"toolu_2","input":{}}`)
		}
		if calls != 2 || len(turns) != 3 || turns[1]["role"] != "assistant" || turns[2]["role"] != "user" {
			t.Fatal("wrong second turn")
		}
		blocks := turns[1]["content"].([]any)
		if len(blocks) != 5 || blocks[0].(object)["signature"] != "private-signature-value" || blocks[1].(object)["data"] != "opaque-123" || blocks[2].(object)["text"] != "temporary-server-message" || blocks[3].(object)["id"] != "toolu_1" || blocks[4].(object)["id"] != "toolu_2" {
			t.Fatal("assistant blocks lost or reordered")
		}
		results := turns[2]["content"].([]any)
		if len(results) != 2 || results[0].(object)["type"] != "tool_result" || results[0].(object)["tool_use_id"] != "toolu_1" || !strings.Contains(results[0].(object)["content"].(string), "BG-01") || results[1].(object)["tool_use_id"] != "toolu_2" || results[1].(object)["content"] != "[]" {
			t.Fatal("missing tool result")
		}
		return claudeReply(claudePropose)
	})
	ctx, run := observe.Start(t.Context(), "analysis")
	result, err := analyzeRequest(ctx, req, &cfg)
	if err != nil || calls != 2 || result.Engine != "model" || result.Draft.Total != 100000 {
		t.Fatalf("unexpected result %v %+v", err, result)
	}
	trace := run.Finish("success", "")
	if trace.ModelCalls != 2 || trace.ToolCalls != 3 || trace.UsageReports != 2 || trace.PromptTokens != 156 || trace.CompletionTokens != 30 || trace.TotalTokens != 186 {
		t.Fatalf("wrong usage %+v", trace)
	}
	data, _ := json.Marshal([]any{trace, result})
	if has(string(data), "secret-fixture", "private-signature-value", "opaque-123", "temporary-server-message", "toolu_1") {
		t.Fatal("provider messages escaped the interpreter")
	}
}

func TestAnthropicProbeAndCustomModel(t *testing.T) {
	req := fixture(t)
	req.Message = "来500个纸袋"
	for _, effort := range []string{"", "default"} {
		p := &Probe{}
		ctx := context.WithValue(t.Context(), probeKey{}, p)
		cfg := claudeConfig(func(r *http.Request) (*http.Response, error) {
			var body object
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["thinking"] != nil || body["output_config"] != nil || body["tool_choice"].(object)["type"] != "auto" || !strings.Contains(body["system"].(string), p.expectedTool()) {
				t.Fatal("custom-model defaults changed or tool forced")
			}
			if p.Requests == 1 {
				return claudeReply(claudeSearch)
			}
			if p.Requests == 2 {
				return claudeReply(strings.Replace(claudePropose, `"qty":500`, `"qty":5`, 1))
			}
			if p.Requests != 3 || p.Retry == "" {
				t.Fatal("wrong retry")
			}
			return claudeReply(strings.Replace(claudePropose, "toolu_3", "toolu_4", 1))
		})
		cfg.model = "custom-test"
		cfg.effort = effort
		got, err := analyzeRequest(ctx, req, &cfg)
		if err != nil || got.Engine != "model" || got.Draft.Total != 100000 || p.Status != 200 || p.Requests != 3 || strings.Join(p.Tools, ",") != "search_products,propose,propose" {
			t.Fatalf("invalid probe %+v %v", p, err)
		}
	}
}

func TestAnthropicFailureAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body, code string
	}{
		{"redirect", 307, "private-response", "provider"},
		{"rate", 429, "private-response", "provider"},
		{"truncated", 200, `{"role":"assistant","stop_reason":"max_tokens","content":[` + claudeSearch + `]}`, "truncated"},
		{"refusal", 200, `{"role":"assistant","stop_reason":"refusal","content":[{"type":"text","text":"private-response"}]}`, "no_tool"},
		{"garbage", 200, "private-response", "response"},
		{"too large", 200, strings.Repeat("x", 513<<10), "response"},
		{"bad args", 200, `{"role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use","id":"x","name":"search_products","input":null}]}`, "invalid_call"},
		{"duplicate", 200, `{"role":"assistant","stop_reason":"tool_use","content":[` + claudeSearch + "," + claudeSearch + `]}`, "invalid_call"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Probe{}
			ctx, run := observe.Start(context.WithValue(t.Context(), probeKey{}, p), "test")
			calls := 0
			cfg := claudeConfig(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("redirect followed or call retried")
				}
				return claudeResponse(tc.status, tc.body)
			})
			span := observe.Begin(ctx, "model", "chat")
			_, _, err := cfg.request(ctx, []object{{"role": "system", "content": instruction}, {"role": "user", "content": "ask"}}, span)
			span.End("error", problemCode(err))
			if err == nil || problemCode(err) != tc.code || p.Status != tc.status || p.Requests != 1 || calls != 1 || span.HTTPStatus != tc.status {
				t.Fatalf("unexpected diagnostic %v %+v", err, p)
			}
			b, _ := json.Marshal([]any{run.Finish("error", problemCode(err)), err, p})
			if has(string(b), "secret-fixture", "private-response") {
				t.Fatal("error leaked")
			}
		})
	}
}

func TestAnthropicPresetDiagnostic(t *testing.T) {
	client, err := NewModelClient(ModelSelection{Provider: "anthropic", Model: "claude-sonnet-4-6", Effort: "default"}, "secret-fixture")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	client.cfg.transport = claudeFixture(func(r *http.Request) (*http.Response, error) {
		count++
		var body object
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["thinking"].(object)["type"] != "adaptive" || body["output_config"] != nil {
			t.Fatal("expected default effort for a known thinking model")
		}
		if count == 1 {
			return claudeReply(claudeSearch)
		}
		return claudeReply(strings.Replace(claudePropose, "500个纸袋", "500个牛皮纸袋", 1))
	})
	p := client.Probe(t.Context())
	if !p.Passed || p.Status != 200 || p.Requests != 2 || count != 2 || !strings.Contains(p.Message, "1,000.00") {
		t.Fatalf("diagnostic did not validate the quoted total: %+v", p)
	}
}

func TestAnthropicCancel(t *testing.T) {
	req := fixture(t)
	req.Message = "500个纸袋"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cfg := claudeConfig(func(r *http.Request) (*http.Response, error) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("missing timeout")
		}
		cancel()
		return nil, r.Context().Err()
	})
	if _, err := analyzeRequest(ctx, req, &cfg); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost")
	}
}
