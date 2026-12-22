package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestChatProbeThinkingContinuityAndCompatibleRouting(t *testing.T) {
	for _, s := range []ModelSelection{
		{Provider: "deepseek", Model: "deepseek-v4-pro", Effort: "high"},
		{Provider: "compatible", Model: "team/model", Effort: "medium", BaseURL: "https://provider.example.org/api/v1/"},
	} {
		t.Run(s.Provider, func(t *testing.T) {
			const key = "probe-only-credential"
			client, err := NewModelClient(s, key)
			if err != nil {
				t.Fatal(err)
			}
			deep := s.Provider == "deepseek"
			endpoint := strings.TrimSuffix(s.BaseURL, "/") + "/chat/completions"
			if deep {
				endpoint = deepSeekBase + "/chat/completions"
			}
			round := 0
			rt := probeTransport(func(req *http.Request) (*http.Response, error) {
				round++
				if req.URL.String() != endpoint || req.Method != "POST" || req.Header.Get("Authorization") != "Bearer "+key {
					t.Fatal("invalid model request")
				}
				var body map[string]any
				defer req.Body.Close()
				if e := json.NewDecoder(req.Body).Decode(&body); e != nil {
					t.Fatal(e)
				}
				if body["model"] != s.Model || body["reasoning_effort"] != s.Effort || body["temperature"] != nil {
					t.Fatal("invalid model configuration")
				}
				tool, args := "search_products", `{"query":"牛皮纸袋"}`
				if round == 2 {
					tool, args = "propose", `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"500个牛皮纸袋"}],"questions":[]}`
				}
				history := body["messages"].([]any)
				if deep {
					if body["thinking"].(map[string]any)["type"] != "enabled" || body["tool_choice"] != "auto" || !strings.Contains(history[0].(map[string]any)["content"].(string), tool) {
						t.Fatal("incorrect diagnostic step")
					}
					if round == 2 && history[2].(map[string]any)["reasoning_content"] != "round-one-marker" {
						t.Fatal("thinking context dropped between tools")
					}
				} else if body["thinking"] != nil || body["tool_choice"].(map[string]any)["function"].(map[string]any)["name"] != tool {
					t.Fatal("incompatible tool choice")
				}
				reply := object{"role": "assistant", "tool_calls": []object{{"type": "function", "function": object{"name": tool, "arguments": args}, "id": tool}}}
				if deep {
					reply["reasoning_content"] = "round-one-marker"
				}
				raw, _ := json.Marshal(object{"choices": []object{{"message": reply}}})
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
			})
			if deep {
				client.cfg.transport = rt
			} else {
				route := client.cfg.transport.(compatibleRoute)
				route.pool = rt
				client.cfg.transport = route
			}
			out := client.Probe(t.Context())
			b, _ := json.Marshal(out)
			if !out.Passed || round != 2 || strings.Contains(string(b), key) || strings.Contains(string(b), "round-one-marker") {
				t.Fatal("unexpected probe result or recorded private content")
			}
		})
	}
}

func TestProviderSelections(t *testing.T) {
	const key = "fake-provider-test-123"
	for _, p := range Providers() {
		for _, model := range p.Models {
			for _, effort := range model.Efforts {
				client, err := NewModelClient(ModelSelection{Provider: p.ID, Model: model.ID, Effort: effort}, key)
				if err != nil {
					t.Fatal(err)
				}
				kind, id, level := client.TraceLabels()
				if kind != p.ID || id != model.ID || level != effort || client.cfg.base != p.BaseURL {
					t.Fatalf("invalid preset %v", model)
				}
			}
		}
	}
	for _, s := range []ModelSelection{
		{Provider: "openai", Model: "gpt-4.1-mini", Effort: "high"},
		{Provider: "openai", Model: "gpt-5.4", Effort: "max"},
		{Provider: "anthropic", Model: "claude-sonnet-4-6", Effort: "xhigh"},
		{Provider: "anthropic", Model: "new-model", Effort: "low"},
		{Provider: "deepseek", Model: DeepSeekModel, Effort: "disabled", BaseURL: "https://example.com"},
		{Provider: "compatible", Model: "x", BaseURL: "http://127.0.0.1/v1"},
		{Provider: "other", Model: "x"},
		{Provider: "openai", Model: key},
		{Provider: "openai", Model: "sk-example"},
	} {
		if _, err := NewModelClient(s, key); err == nil {
			t.Fatalf("accepted invalid selection %+v", s)
		}
	}
	for _, s := range []ModelSelection{
		{Provider: "compatible", Model: "tenant/deployment", BaseURL: "https://api.example.org/v1", Effort: "medium"},
		{Provider: "anthropic", Model: "tenant-deployment"},
	} {
		client, err := NewModelClient(s, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, label, _ := client.TraceLabels(); label != "custom" {
			t.Fatal("private deployment ID in trace")
		}
	}
}

func TestChatEffortParameters(t *testing.T) {
	for _, level := range []string{"disabled", "default", "low", "high", "max"} {
		c, err := NewModelClient(ModelSelection{Provider: "deepseek", Model: DeepSeekModel, Effort: level}, "synthetic-123")
		if err != nil {
			t.Fatal(err)
		}
		history := []object{{"role": "system", "content": "original"}}
		p := object{"temperature": 0, "messages": history, "tool_choice": "required", "thinking": object{"type": "disabled"}}
		c.cfg.configureChat(p, &Probe{})
		if p["temperature"] != nil || history[0]["content"] != "original" {
			t.Fatal("shared history changed or temperature sent")
		}
		if level == "disabled" {
			if p["thinking"].(object)["type"] != "disabled" || p["reasoning_effort"] != nil {
				t.Fatal("disabled thinking changed")
			}
			continue
		}
		if p["tool_choice"] != "auto" || !strings.Contains(p["messages"].([]object)[0]["content"].(string), "search_products") {
			t.Fatal("unexpected diagnostic instruction")
		}
		if level == "default" {
			if p["thinking"] != nil || p["reasoning_effort"] != nil {
				t.Fatal("default should not override provider")
			}
		} else if p["thinking"].(object)["type"] != "enabled" || p["reasoning_effort"] != level {
			t.Fatal("unexpected effort")
		}
	}
	p := object{}
	config{provider: "compatible", effort: "default"}.configureChat(p, nil)
	if p["reasoning_effort"] != nil || p["thinking"] != nil || p["store"] != nil {
		t.Fatal("unwanted vendor fields")
	}
}
