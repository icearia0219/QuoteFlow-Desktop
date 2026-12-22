package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

func TestRecoveryWhenTraceStoreUnavailable(t *testing.T) {
	t.Setenv("QUOTEFLOW_API_KEY", "")
	path := filepath.Join(t.TempDir(), "demo.json")
	open := func() *Store {
		s, e := openStore(path, "", true)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	blocked := path + ".traces"
	if err := os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	s := open()
	a := demoAPI(t, routes(s))
	req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/analyze", strings.NewReader(`{"customerId":"c01","message":"纸袋500个"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(a.cookie)
	req.Header.Set("X-QuoteFlow-User", a.userID)
	resp := httptest.NewRecorder()
	a.handler.ServeHTTP(resp, req)
	if resp.Code != 200 || resp.Result().Header.Get("X-Trace-Storage") != "failed" {
		t.Fatal("expected an explicit warning after successful business commit")
	}
	answer := decoded[domain.Result](t, resp.Body.Bytes())
	a.call("quotes", Change{Action: "save", SourceTraceID: answer.TraceID, Quote: answer.Draft}, 200)
	disk, err := s.read()
	if err != nil || len(disk.pending) != 2 || len(disk.open) != 0 || disk.pending[1].ParentTraceID != answer.TraceID {
		t.Fatal("failed to stage both operations")
	}
	previous := a.state()
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		a = demoAPI(t, routes(open()))
		p := decoded[journalPage](t, a.call("traces?operation=analyze", nil, 200))
		if p.Total != 1 || p.PendingTraces != 0 {
			t.Fatal("lost or duplicate recovery", p)
		}
		for _, staged := range disk.pending {
			r := readRecord(t, a, staged.ID)
			if !r.Committed || !r.Recovered || r.ActorID != staged.ActorID || r.Status != "success" || r.HTTPStatus != 0 || len(r.Spans) < 2 || r.Spans[len(r.Spans)-1].Name != "update_workspace" {
				t.Fatal("wrong staged trace", r)
			}
		}
		state := a.state()
		if state.Revision != previous.Revision || len(state.Quotes) != len(previous.Quotes) || len(state.Logs) != len(previous.Logs) {
			t.Fatal("recovery replayed a side effect")
		}
	}
	a.call("customers", domain.Customer{Name: "after recovery"}, 200)
	latest, err := open().read()
	if err != nil || len(latest.pending) != 1 || latest.pending[0].Operation != "customer" {
		t.Fatal("previous acknowledgements not retired")
	}
	if readRecord(t, a, latest.pending[0].ID).Recovered {
		t.Fatal("ordinary completion replaced by a recovery")
	}
}

func TestPendingTraceDoesNotRaceLiveWrite(t *testing.T) {
	s, err := openStore(filepath.Join(t.TempDir(), "active.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	j := newJournal(s)
	ctx, run := observe.Start(context.Background(), "quote")
	root := observe.Begin(ctx, "http", "quote")
	staged := RunRecord{Trace: run.Snapshot(), Committed: true}
	s.sending = map[string]bool{run.ID: true}
	if err = s.update(func(w *Workspace) error { w.pending = []RunRecord{staged}; return nil }); err != nil {
		t.Fatal(err)
	}
	n, err := s.reconcileTraces(j, "demo")
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err = j.get("demo", run.ID); err == nil {
		t.Fatal("a still-active request was recovered early")
	}
	root.SetHTTPStatus(200)
	root.End("success", "")
	final := RunRecord{Trace: run.Finish("success", ""), Committed: true, HTTPStatus: 200}
	if err = j.append("demo", final); err != nil {
		t.Fatal(err)
	}
	s.acknowledge(run.ID, true)
	before, _ := os.ReadFile(s.path)
	n, err = s.reconcileTraces(j, "demo")
	after, _ := os.ReadFile(s.path)
	if err != nil || n != 0 || !bytes.Equal(before, after) {
		t.Fatal("sweep altered workspace")
	}
	got, err := j.get("demo", run.ID)
	if err != nil || got.Recovered || got.Spans[0].HTTPStatus != 200 || staged.Spans[0].HTTPStatus != 0 {
		t.Fatal(got, err)
	}
}
