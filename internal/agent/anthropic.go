package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"quoteflow/internal/observe"
)

// Only the request-local interpreter sees these messages. Preserve assistant
// content blocks (including signed thinking) in order for the next API call.
// A batch of parallel tools has exactly one user reply containing all results.
func anthropicMessages(messages []object) (string, []object, error) {
	if len(messages) < 2 || messages[0]["role"] != "system" {
		return "", nil, errModel
	}
	system, ok := messages[0]["content"].(string)
	if !ok {
		return "", nil, errModel
	}
	out := make([]object, 0, len(messages)-1)
	for i := 1; i < len(messages); {
		m := messages[i]
		switch m["role"] {
		case "user", "assistant":
			out = append(out, object{"role": m["role"], "content": m["content"]})
			i++
		case "tool":
			var blocks []object
			for i < len(messages) && messages[i]["role"] == "tool" {
				result := messages[i]
				blocks = append(blocks, object{"type": "tool_result", "tool_use_id": result["tool_call_id"], "content": result["content"]})
				i++
			}
			out = append(out, object{"role": "user", "content": blocks})
		default:
			return "", nil, errModel
		}
	}
	return system, out, nil
}

func (cfg config) requestAnthropic(ctx context.Context, messages []object, span *observe.Span) (object, []call, error) {
	system, turns, err := anthropicMessages(messages)
	if err != nil {
		return nil, nil, err
	}
	defs := make([]object, 0, len(tools))
	for _, tool := range tools {
		fn := tool["function"].(object)
		defs = append(defs, object{"name": fn["name"], "description": fn["description"], "input_schema": fn["parameters"]})
	}
	params := object{"model": cfg.model, "messages": turns, "tools": defs, "max_tokens": 8192}
	customEffort := cfg.effort != "" && cfg.effort != "default"
	if customEffort || isPresetModel(cfg.provider, cfg.model) {
		params["thinking"] = object{"type": "adaptive", "display": "omitted"}
	}
	if customEffort {
		params["output_config"] = object{"effort": cfg.effort}
	}
	probe, _ := ctx.Value(probeKey{}).(*Probe)
	if probe != nil {
		probe.Requests++
		probe.Status = 0
		// Forcing a named tool is incompatible with adaptive thinking.
		// The interpreter still verifies the actual tool sequence and total.
		params["tool_choice"] = object{"type": "auto", "disable_parallel_tool_use": true}
		params["max_tokens"] = 4096
		system += " 本轮为单项诊断，只调用一次 " + probe.expectedTool() + "。"
	}
	params["system"] = system
	body, err := json.Marshal(params)
	if err != nil {
		return nil, nil, errModel
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.base+"/messages", bytes.NewReader(body))
	if err != nil {
		return nil, nil, errModel
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", cfg.key)
	req.Header.Set("anthropic-version", "2026-10-21")
	client := &http.Client{Transport: cfg.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, errModel
	}
	defer resp.Body.Close()
	span.SetHTTPStatus(resp.StatusCode)
	if probe != nil {
		probe.Status = resp.StatusCode
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, errModel
	}

	var response struct {
		Role    string            `json:"role"`
		Stop    string            `json:"stop_reason"`
		Content []json.RawMessage `json:"content"`
		Usage   json.RawMessage   `json:"usage"`
	}
	const maxBytes = 512 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &response) != nil {
		return nil, nil, problem("response")
	}
	recordAnthropicUsage(span, response.Usage)
	switch response.Stop {
	case "max_tokens", "model_context_window_exceeded":
		return nil, nil, problem("truncated")
	case "tool_use":
	default:
		return nil, nil, problem("no_tool")
	}
	if response.Role != "assistant" {
		return nil, nil, problem("response")
	}
	seen := map[string]bool{}
	var calls []call
	for _, raw := range response.Content {
		var block struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(raw, &block) != nil {
			return nil, nil, problem("response")
		}
		if block.Type != "tool_use" {
			continue
		}
		if seen[block.ID] || strings.TrimSpace(block.ID) == "" || block.Name == "" || len(block.Input) == 0 || block.Input[0] != '{' {
			return nil, nil, problem("invalid_call")
		}
		seen[block.ID] = true
		c := call{Type: "function", ID: block.ID}
		// Preserve the original argument JSON for strict schema validation.
		c.Function.Name, c.Function.Args = block.Name, string(block.Input)
		calls = append(calls, c)
	}
	if len(calls) == 0 {
		return nil, nil, problem("no_tool")
	}
	return object{"role": "assistant", "content": response.Content}, calls, nil
}

func recordAnthropicUsage(span *observe.Span, raw json.RawMessage) {
	var u struct {
		Input   *int `json:"input_tokens"`
		Output  *int `json:"output_tokens"`
		Read    int  `json:"cache_read_input_tokens"`
		Created int  `json:"cache_creation_input_tokens"`
	}
	if json.Unmarshal(raw, &u) != nil || u.Input == nil || u.Output == nil {
		return
	}
	for _, n := range []int{*u.Input, *u.Output, u.Read, u.Created} {
		if n < 0 || n > 10_000_000 {
			return
		}
	}
	input := *u.Input + u.Read + u.Created
	span.SetUsage(input, *u.Output, input+*u.Output)
}
