package agent

import (
	"context"
	"errors"
	"quoteflow/internal/domain"
	"regexp"
	"slices"
	"strings"
)

type ModelSelection struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	BaseURL  string `json:"baseUrl,omitempty"`
}
type ModelOption struct {
	ID      string   `json:"id"`
	Efforts []string `json:"efforts"`
}
type ProviderOption struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Models        []ModelOption `json:"models"`
	Custom        bool          `json:"custom"`
	BaseURL       string        `json:"baseUrl,omitempty"`
	CustomEfforts []string      `json:"customEfforts"`
}

// The same list drives the UI and validates requests. No schema, key, URL or
// effort supplied by a provider response becomes executable configuration.
func Providers() []ProviderOption {
	defaults := []string{"default"}
	deep := []string{"disabled", "default", "low", "high", "max"}
	gpt := []string{"default", "none", "low", "medium", "high", "xhigh"}
	claude := []string{"default", "low", "medium", "high", "xhigh", "max"}
	older := []string{"default", "low", "medium", "high", "max"}
	return []ProviderOption{
		{"deepseek", "DeepSeek", []ModelOption{{DeepSeekModel, deep}, {"deepseek-v4-pro", deep}}, true, deepSeekBase, defaults},
		{"openai", "OpenAI", []ModelOption{{"gpt-5.4-mini", gpt}, {"gpt-5.4", gpt}, {"gpt-5.5", gpt}, {"gpt-5.4-nano", gpt}, {"gpt-4.1-mini", defaults}}, true, "https://api.openai.com/v1", defaults},
		{"anthropic", "Claude (Anthropic)", []ModelOption{{"claude-sonnet-5-5", claude}, {"claude-haiku-5-5", claude}, {"claude-opus-5-5", claude}, {"claude-opus-4-8", claude}, {"claude-sonnet-4-6", older}, {"claude-opus-4-6", older}}, true, "https://api.anthropic.com/v1", defaults},
		{"compatible", "OpenAI 兼容接口", []ModelOption{}, true, "", []string{"default", "minimal", "low", "medium", "high", "xhigh"}},
	}
}

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)

func isPresetModel(provider, model string) bool {
	for _, p := range Providers() {
		if p.ID == provider {
			return slices.ContainsFunc(p.Models, func(o ModelOption) bool { return o.ID == model })
		}
	}
	return false
}

// Immutable for one test and subsequent analyses. Only ModelSelection may be
// returned to a browser, never credentials or the private transport.
type ModelClient struct {
	selection ModelSelection
	cfg       config
}

func (m *ModelClient) Selection() ModelSelection { return m.selection }

func (m *ModelClient) WithSelection(target ModelSelection) (*ModelClient, error) {
	s := m.selection
	if s == target {
		return m, nil
	}
	if target.Provider != s.Provider || target.BaseURL != s.BaseURL || (s.Model != target.Model && s.Provider != "compatible" && !isPresetModel(s.Provider, target.Model)) || target.Effort == "" {
		return nil, errors.New("请选择当前连接下的可用模型和推理强度")
	}
	return NewModelClient(target, m.cfg.key)
}

// Only server-owned labels are safe to persist, never an operator-supplied
// endpoint, deployment ID, or credential.
func (m *ModelClient) TraceLabels() (string, string, string) {
	s := m.selection
	if !isPresetModel(s.Provider, s.Model) {
		s.Model = "custom"
	}
	return s.Provider, s.Model, s.Effort
}
func (m *ModelClient) Probe(ctx context.Context) Probe { return probeModel(ctx, m.cfg) }
func (m *ModelClient) Analyze(ctx context.Context, in domain.Request) (domain.Result, error) {
	return analyzeRequest(ctx, in, &m.cfg)
}

func NewModelClient(s ModelSelection, key string) (*ModelClient, error) {
	// Backward compatible with the old DeepSeek-only desktop form.
	if s == (ModelSelection{}) {
		s = ModelSelection{Provider: "deepseek", Model: DeepSeekModel, Effort: "disabled"}
	}
	s.Model = strings.TrimSpace(s.Model)
	if !modelID.MatchString(s.Model) || strings.Contains(s.Model, "://") || strings.HasPrefix(strings.ToLower(s.Model), "sk-") || len(key) < 10 || len(key) > 512 || strings.Contains(s.Model, key) || strings.Contains(s.BaseURL, key) {
		return nil, errors.New("请检查模型 ID 和 API Key，密钥只能填入密钥栏")
	}
	for _, b := range key {
		if b < 33 || b > 126 {
			return nil, errors.New("请检查密钥格式")
		}
	}
	for _, p := range Providers() {
		if s.Provider != p.ID {
			continue
		}
		allowed := p.CustomEfforts
		for _, o := range p.Models {
			if s.Model == o.ID {
				allowed = o.Efforts
				break
			}
		}
		if s.Effort == "" {
			s.Effort = allowed[0]
		}
		if !slices.Contains(allowed, s.Effort) {
			return nil, errors.New("当前模型不支持所选推理强度，请重新选择")
		}
		cfg := config{provider: p.ID, model: s.Model, key: key, effort: s.Effort, base: p.BaseURL}
		if p.ID == "compatible" {
			var err error
			cfg.base, cfg.transport, err = compatibleEndpoint(s.BaseURL)
			if err != nil {
				return nil, errors.New("请填写可信的公网 HTTPS 接口根地址，勿包含密钥、查询参数或 /chat/completions")
			}
			s.BaseURL = cfg.base
		} else if s.BaseURL != "" {
			return nil, errors.New("官方服务使用固定接口地址")
		}
		return &ModelClient{selection: s, cfg: cfg}, nil
	}
	return nil, errors.New("请选择支持的模型服务商")
}

func (cfg config) configureChat(params object, probe *Probe) {
	if cfg.provider == "" {
		return
	} // Existing environment and offline fixtures.
	delete(params, "temperature")
	limit := 4096
	if cfg.effort != "disabled" && cfg.effort != "none" {
		limit = 8192
	}
	if probe != nil {
		limit = 4096
	}
	switch cfg.provider {
	case "openai":
		delete(params, "max_tokens")
		params["max_completion_tokens"] = limit
		params["parallel_tool_calls"] = false
		params["store"] = false
	case "deepseek":
		if cfg.effort == "disabled" {
			params["thinking"] = object{"type": "disabled"}
			return
		}
		if cfg.effort == "default" {
			delete(params, "thinking")
		} else {
			params["thinking"] = object{"type": "enabled"}
		}
		params["max_tokens"] = limit
		// Thinking models may reject forced tool selection. Keep the original
		// tool definitions for the entire exchange, including previous calls.
		params["tool_choice"] = "auto"
		if probe != nil {
			if history, ok := params["messages"].([]object); ok && len(history) > 0 {
				turns := slices.Clone(history)
				turns[0] = object{"role": "system", "content": instruction + " 本轮为单项诊断，只调用一次 " + probe.expectedTool() + "。"}
				params["messages"] = turns
			}
		}
	case "compatible":
		params["max_tokens"] = limit
	}
	if cfg.effort != "" && cfg.effort != "default" {
		params["reasoning_effort"] = cfg.effort
	}
}
