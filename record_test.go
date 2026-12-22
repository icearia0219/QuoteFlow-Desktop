package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func readRecord(t *testing.T, a testAPI, id string) RunRecord {
	t.Helper()
	if !traceKeyRE.MatchString(id) {
		t.Fatal("missing trace id")
	}
	return decoded[RunRecord](t, a.call("traces/"+id, nil, 200))
}

func TestRecordedWorkflow(t *testing.T) {
	a := localAPI(t)
	resp := decoded[domain.Result](t, a.call("analyze", map[string]string{"customerId": "c01", "message": "要一百个小号礼品盒白色的多少钱"}, 200))
	trace := readRecord(t, a, resp.TraceID)
	if trace.TotalFen != 52000 || trace.Status != "success" || trace.ActorID != a.userID || trace.CustomerID != "c01" || trace.Engine != "local" || len(trace.Spans) < 6 || trace.Spans[0].Kind != "http" || trace.Spans[1].ParentID != trace.Spans[0].ID {
		t.Fatal(trace)
	}
	if a.state().Logs[0].TraceID != trace.ID {
		t.Fatal("analysis log is unlinked")
	}
	q := resp.Draft
	for _, action := range []string{"save", "submit", "approve"} {
		q = decoded[domain.Quote](t, a.call("quotes", Change{Action: action, Quote: q, Acknowledge: true, SourceTraceID: resp.TraceID}, 200))
		next := readRecord(t, a, a.state().Logs[0].TraceID)
		if next.Action != action || next.QuoteID != q.ID || next.ParentTraceID != trace.ID || next.TotalFen != 52000 || next.ActorID != a.userID {
			t.Fatalf("broken link %s: %+v", action, next)
		}
		trace = next
	}
	a.call("quotes/"+q.ID+"/export", nil, 200)
	exports := decoded[journalPage](t, a.call("traces?operation=export", nil, 200))
	if exports.Total != 1 || exports.Items[0].ParentTraceID != trace.ID {
		t.Fatal(exports)
	}
	q.Revision--
	a.call("quotes", Change{Action: "sent", Quote: q}, 409)
	failures := decoded[journalPage](t, a.call("traces?status=error&operation=quote", nil, 200))
	if failures.Total != 1 || failures.Items[0].Code != "stale" {
		t.Fatal(failures)
	}
	other := demoAPI(t, a.handler)
	other.call("quotes", Change{Action: "save", Quote: resp.Draft, SourceTraceID: resp.TraceID}, 200)
	if readRecord(t, other, other.state().Logs[0].TraceID).ParentTraceID != "" {
		t.Fatal("spoofed another member's proposal")
	}
}

func TestRecordedFallbackProbeAndPrivacy(t *testing.T) {
	a := localAPI(t)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"private-answer"}}],"usage":{"prompt_tokens":41,"completion_tokens":1,"total_tokens":42}}`))}, nil
	})
	a.call("deepseek", map[string]string{"key": "private-placeholder"}, 200)
	t.Setenv("QUOTEFLOW_MODEL", "private-model")
	t.Setenv("QUOTEFLOW_BASE_URL", "https://offline.invalid")
	t.Setenv("QUOTEFLOW_API_KEY", "private-placeholder")
	a.call("analyze", map[string]string{"customerId": "c01", "message": "牛皮纸袋500个 private-note"}, 200)
	all := decoded[journalPage](t, a.call("traces", nil, 200))
	if all.Total != 3 {
		t.Fatal(all)
	}
	for _, summary := range all.Items {
		raw := string(a.call("traces/"+summary.ID, nil, 200))
		if strings.Contains(raw, "private-") || strings.Contains(raw, "牛皮纸袋") || strings.Contains(raw, a.cookie.Value) {
			t.Fatal("technical record contains raw content")
		}
		if summary.Operation == "demo" {
			continue
		}
		if summary.HTTPStatus != 200 || summary.ModelCalls != 1 || summary.TotalTokens != 42 || summary.Code != "no_tool" {
			t.Fatal(summary)
		}
		if (summary.Operation == "deepseek" && summary.Status != "error") || (summary.Operation == "analyze" && summary.Status != "fallback") {
			t.Fatal(summary)
		}
	}
}

func TestRecordedCancellationAndStorageFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	s, err := openStore(path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, routes(s))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:8787/api/analyze", strings.NewReader(`{"customerId":"c01","message":"牛皮纸袋500个"}`))
	req.AddCookie(a.cookie)
	req.Header.Set("X-QuoteFlow-User", a.userID)
	out := httptest.NewRecorder()
	a.handler.ServeHTTP(out, req)
	rec := readRecord(t, a, out.Result().Header.Get("X-Trace-ID"))
	if rec.Status != "cancelled" {
		t.Fatal(rec)
	}
	broken := filepath.Join(t.TempDir(), "blocked.json")
	store, err := openStore(broken, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken+".traces", []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("POST", "http://localhost/api/auth/demo", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	out = httptest.NewRecorder()
	routes(store).ServeHTTP(out, req)
	if out.Code != 200 || out.Result().Header.Get("X-Trace-Storage") != "failed" {
		t.Fatal("missing journal outage warning")
	}
}

func TestEvaluationTraceIsSeparateFromSyntheticUsage(t *testing.T) {
	a := localAPI(t)
	a.call("eval", map[string]string{}, 200)
	p := decoded[journalPage](t, a.call("traces?operation=eval", nil, 200))
	if p.Total != 1 {
		t.Fatal(p)
	}
	r := readRecord(t, a, p.Items[0].ID)
	if r.ModelCalls != 0 || r.ToolCalls != 0 || r.Status != "success" || len(r.Spans) != 2 || r.Spans[1].Items < 157 || p.Items[0].Evaluation != nil || r.Evaluation == nil || r.Evaluation.Trajectory.Passed != 20 || r.Evaluation.Total != 137 {
		t.Fatal(r)
	}
}
