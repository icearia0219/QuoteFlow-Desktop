package eval

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

type compareTransport func(*http.Request) (*http.Response, error)

func (fn compareTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func fakeComparison(t *testing.T, fn compareTransport) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = fn
	t.Cleanup(func() { http.DefaultTransport = old })
	t.Setenv("QUOTEFLOW_BASE_URL", "https://fake.invalid/private-test")
	t.Setenv("QUOTEFLOW_MODEL", "private-test-model")
	t.Setenv("QUOTEFLOW_API_KEY", "private-test-secret")
}

func TestCompareScripted(t *testing.T) {
	fakeComparison(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("scripted mode tried to access configured model")
		return nil, nil
	})
	r, err := Compare(context.Background(), false, 8)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range r.Cases {
		if !c.Local.BusinessOK || !c.Assisted.BusinessOK || c.ScriptMatched == nil || !*c.ScriptMatched {
			t.Errorf("%s expected %+v, local=%+v (reply=%v) assisted=%+v (reply=%v, code=%s)", c.Name, c.Expected, c.Local.Facts, c.Local.ReplyOK, c.Assisted.Facts, c.Assisted.ReplyOK, c.Assisted.Trace.Code)
		}
		if c.Local.Trace.ID == c.Assisted.Trace.ID || c.Local.Trace.ModelCalls != 0 || len(c.Assisted.Trace.Spans) == 0 {
			t.Error("comparison traces not isolated")
		}
	}
	t.Logf("cases=%d local=%d scripted=%d accepted=%d fallback=%d requests=%d tools=%d rejected=%d", r.Attempted, r.Local.BusinessPassed, r.Assisted.BusinessPassed, r.Assisted.Accepted, r.Assisted.Fallbacks, r.Assisted.ModelCalls, r.Assisted.ToolCalls, r.Assisted.ToolErrors)
	if r.Assisted.ModelCalls != 15 || r.Assisted.ToolCalls != 14 || r.Assisted.ToolErrors != 2 || r.Local.UsageCoverage != nil {
		t.Fatal("unexpected script totals")
	}
	if r.Mode != "scripted" || r.LiveAccepted != nil || len(r.Cases) != 8 || !r.OK || r.Assisted.Fallbacks != 3 || r.Assisted.Accepted != 5 || r.Assisted.UsageCoverage == nil || *r.Assisted.UsageCoverage != 0 {
		t.Fatal("wrong scripts, outcome or synthetic usage")
	}
}

func TestCompareSeparateAdoptionFromBusiness(t *testing.T) {
	c := comparisonCases()[0]
	c.script[1] = response("propose", `{"changes":[{"sku":"B-21","action":"set","qty":100,"evidence":"要一百个小号礼品盒白色的多少钱"}],"questions":["private-test-provider-output"]}`)
	a := c.attempt(context.Background(), nil)
	var summary comparisonSummary
	summary.add(a)
	if a.BusinessOK || !a.Accepted || summary.Accepted != 1 || summary.AcceptedAndCorrect != 0 || len(a.Issues) == 0 {
		t.Fatal("accepted proposal with extra question passed business checks")
	}
	data, _ := json.Marshal(a)
	if strings.Contains(string(data), "private-test-provider-output") {
		t.Fatal("raw model-supplied question leaked into report")
	}
}

func TestCompareLiveUsesMockTransport(t *testing.T) {
	calls := 0
	fakeComparison(t, func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls++
		if req.URL.Host != "fake.invalid" {
			t.Fatal("unexpected URL")
		}
		if calls > 2 {
			t.Fatal("unexpected model retry")
		}
		body := comparisonCases()[0].script[calls-1].Body
		if calls == 1 {
			body = `{"usage":{"prompt_tokens":30,"completion_tokens":2,"total_tokens":32},"private":"private-test-provider",` + body[1:]
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	r, err := Compare(context.Background(), true, 1)
	if err != nil || !r.OK || r.Mode != "live" || calls != 2 || r.LiveAccepted == nil || *r.LiveAccepted != 1 || r.Assisted.AcceptedAndCorrect != 1 || r.Assisted.UsageCoverage == nil || *r.Assisted.UsageCoverage != 0.5 || r.Assisted.TotalTokens != 32 || r.Cases[0].ScriptMatched != nil {
		t.Fatalf("wrong live summary %v %+v", err, r.Assisted)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private-test") || strings.Contains(string(data), "fake.invalid") {
		t.Fatal("private fields in report")
	}
}

func TestCompareLiveRefusalAndFailure(t *testing.T) {
	calls := 0
	fakeComparison(t, func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls++
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("private-test-secret"))}, nil
	})
	r, err := Compare(context.Background(), true, 2)
	if err != nil || r.OK || calls != 1 || r.StopReason != "provider" || r.Assisted.BusinessPassed != 1 || r.Assisted.Accepted != 0 || r.Assisted.Fallbacks != 1 {
		t.Fatalf("fallback masked provider failure: %v %+v", err, r.Assisted)
	}
	for _, n := range []int{-1, 0, 9} {
		if _, err = Compare(context.Background(), true, n); err == nil {
			t.Fatal("invalid sample count")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
	defer cancel()
	if r, err = Compare(ctx, true, 2); err != nil || r.OK || r.StopReason != "timeout" || len(r.Cases) != 0 {
		t.Fatalf("timeout ignored: %v", err)
	}
	t.Setenv("QUOTEFLOW_API_KEY", " ")
	if _, err = Compare(context.Background(), true, 1); err == nil || calls != 1 {
		t.Fatal("missing model setting was accepted")
	}
}

func TestCompareWithExplicitAnalyzer(t *testing.T) {
	for _, key := range []string{"QUOTEFLOW_BASE_URL", "QUOTEFLOW_MODEL", "QUOTEFLOW_API_KEY"} {
		t.Setenv(key, "")
	}
	cases := comparisonCases()
	calls := 0
	analyze := func(ctx context.Context, req domain.Request) (domain.Result, error) {
		c := cases[calls]
		calls++
		if req.Message != c.input || req.Customer.ID != "eval" {
			t.Fatal("expected synthetic inquiry")
		}
		return agent.Simulate(ctx, req, c.script)
	}
	if _, err := CompareWith(context.Background(), 1, nil); err == nil {
		t.Fatal("nil analyzer accepted")
	}
	if _, err := CompareWith(context.Background(), 0, analyze); err == nil || calls != 0 {
		t.Fatal("invalid limit dispatched")
	}
	r, err := CompareWith(context.Background(), 2, analyze)
	if err != nil || !r.OK || calls != 2 || r.Mode != "live" || r.LiveAccepted == nil || *r.LiveAccepted != 2 || r.Assisted.ModelCalls != 4 || r.Local.ModelCalls != 0 {
		t.Fatalf("explicit analyzer not used correctly: %v %+v", err, r.Assisted)
	}
}

func TestCompareWithStopsOnAnalyzerError(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		failure    error
	}{
		{"closed", "analysis", errors.New("private-test-session-closed")},
		{"interrupted", "cancelled", context.Canceled},
		{"timeout", "timeout", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			r, err := CompareWith(context.Background(), 4, func(ctx context.Context, req domain.Request) (domain.Result, error) {
				calls++
				if calls == 1 {
					return agent.Simulate(ctx, req, comparisonCases()[0].script)
				}
				if calls > 2 {
					t.Fatal("dispatched another sample after failure")
				}
				return domain.Result{}, tc.failure
			})
			if err != nil || r.OK || calls != 2 || r.Attempted != 2 || r.StopReason != tc.code || r.Assisted.Accepted != 1 || r.Cases[1].Assisted.Trace.Code != tc.code {
				t.Fatalf("partial report lost: %v %s calls=%d attempted=%d", err, r.StopReason, calls, r.Attempted)
			}
			b, _ := json.Marshal(r)
			if strings.Contains(string(b), "private-test") {
				t.Fatal("analyzer error leaked")
			}
		})
	}
}

func TestCompareWithCancelInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	r, err := CompareWith(ctx, 3, func(inner context.Context, req domain.Request) (domain.Result, error) {
		calls++
		out, err := agent.Simulate(inner, req, comparisonCases()[0].script)
		cancel()
		return out, err
	})
	if err != nil || r.OK || calls != 1 || r.StopReason != "cancelled" || r.Cases[0].Assisted.Trace.Status != "cancelled" || r.Assisted.Accepted != 0 {
		t.Fatal("cancelled result accepted or resumed")
	}
}
