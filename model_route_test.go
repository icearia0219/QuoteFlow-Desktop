package main

import (
	"encoding/json"
	"io"
	"net/http"
	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
	"strings"
	"testing"
)

func TestPersonalRouteScoped(t *testing.T) {
	base := agent.ModelSelection{Provider: "openai", Model: "gpt-5.4", Effort: "default"}
	client, e := agent.NewModelClient(base, "session-fixture")
	if e != nil {
		t.Fatal(e)
	}
	c := new(connection)
	c.client = client
	tr := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = tr })
	calls := 0
	target := agent.ModelSelection{Provider: "openai", Model: "gpt-5.4-mini", Effort: "low"}
	http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var m map[string]any
		if json.NewDecoder(r.Body).Decode(&m) != nil || m["model"] != target.Model || m["reasoning_effort"] != target.Effort || r.URL.Host != "api.openai.com" || r.Header.Get("Authorization") != "Bearer session-fixture" {
			t.Fatal("wrong request")
		}
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("temporary"))}, nil
	})
	req := domain.Request{Customer: domain.Customer{ID: "one"}, Message: "500个牛皮纸袋", Products: []domain.Product{{ID: "bag", SKU: "BG-01", Name: "牛皮纸袋", Unit: "个", Stock: 2000, Tiers: []domain.Tier{{Min: 1, Price: 200}}}}}
	route := modelRoute{Mode: "auto", Base: base, Target: target}
	r := new(RunRecord)
	result, err := c.analyze(t.Context(), req, false, r, &route)
	if err != nil || calls != 0 || r.Routing != "auto_local" || result.Draft.Total != 100000 {
		t.Fatalf("simple inquiry: %v, calls=%d, %+v", err, calls, result.Draft)
	}
	route.Mode = "direct"
	for _, bad := range []agent.ModelSelection{{Provider: "openai", Model: base.Model, Effort: "max"}, {Provider: "openai", Model: base.Model, Effort: "high", BaseURL: "https://example.org"}, {Provider: "anthropic", Model: "claude-sonnet-5-5", Effort: "high"}} {
		edited := route
		edited.Target = bad
		if _, err = c.analyze(t.Context(), req, false, r, &edited); err == nil {
			t.Fatal("invalid override accepted")
		}
	}
	changed := route
	changed.Base = target
	if _, err = c.analyze(t.Context(), req, false, r, &changed); err == nil {
		t.Fatal("stale session accepted")
	}
	if _, err = c.analyze(t.Context(), req, true, r, &route); err != nil || calls != 0 {
		t.Fatal("forced offline made requests")
	}
	out, err := c.analyze(t.Context(), req, false, r, &route)
	if err != nil || calls != 1 || out.Engine != "local" || r.Effort != "low" || r.Model != target.Model || c.client.Selection() != base {
		t.Fatal("explicit override, fallback or scope mismatch")
	}
	req.Message = "来点什么合适呢？"
	route.Mode = "auto"
	if _, err = c.analyze(t.Context(), req, false, r, &route); err != nil || calls != 2 {
		t.Fatal("complex route skipped")
	}
	route.Mode = "local"
	if _, err = c.analyze(t.Context(), req, false, r, &route); err != nil || calls != 2 {
		t.Fatal("local override leaked")
	}
}
