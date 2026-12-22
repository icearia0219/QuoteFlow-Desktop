package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Use the normal authenticated handler. The fake provider blocks so the
// business event always occurs between the two freshness checks.
func blockAnalysis(t *testing.T, a testAPI, body any, waitForCancel bool, event func()) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("QUOTEFLOW_MODEL", "test")
	t.Setenv("QUOTEFLOW_API_KEY", "fixture-only")
	t.Setenv("QUOTEFLOW_BASE_URL", "https://offline.invalid")
	entered, release := make(chan struct{}, 1), make(chan struct{})
	original := http.DefaultTransport
	http.DefaultTransport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-release:
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("fixture"))}, nil
		case <-time.After(time.Second * 4):
			return nil, io.EOF
		}
	})
	defer func() { http.DefaultTransport = original }()
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787/api/analyze", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(a.cookie)
	req.Header.Set("X-QuoteFlow-User", a.userID)
	out := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); a.handler.ServeHTTP(out, req) }()
	select {
	case <-entered:
		event()
	case <-done:
		t.Fatal("never reached provider", out.Code)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out entering provider")
	}
	if waitForCancel {
		select {
		case <-done:
		case <-time.After(1 * time.Second):
			t.Error("provider not interrupted by logout")
		}
	}
	close(release)
	<-done
	return out
}
func TestTurnCannotBeResurrected(t *testing.T) {
	a := localAPI(t)
	initial := turn(t, a, "c01", "牛皮纸袋500个", nil)
	b := map[string]any{"current": initial.Draft, "customerId": "c01", "message": "改成800个", "sourceTraceId": initial.TraceID}
	out := blockAnalysis(t, a, b, false, func() { a.call("inquiries/"+initial.TraceID+"/discard", map[string]any{}, 200) })
	if out.Code != 409 || len(recent(t, a)) != 0 {
		t.Fatal("resurrected discarded conversation", out.Code)
	}
	a.call("analyze", b, 409)
	trace := decoded[journalPage](t, a.call("traces?operation=analyze", nil, 200))
	if trace.Items[0].ModelCalls != 0 || trace.Items[0].Code != "expired" {
		t.Fatal("spent model call on expired conversation")
	}
}
func TestLogoutInterruptsModel(t *testing.T) {
	a := localAPI(t)
	before := a.state().Revision
	out := blockAnalysis(t, a, map[string]any{"customerId": "c01", "message": "牛皮纸袋500个"}, true, func() { a.call("auth/logout", map[string]any{}, 200) })
	b := demoAPI(t, a.handler)
	r := readRecord(t, b, out.Header().Get("X-Trace-ID"))
	if out.Code != 499 || b.state().Revision != before || r.Status != "cancelled" || r.ModelCalls != 1 {
		t.Fatal("late result after logout", out.Code, r.Status)
	}
}
