package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/observe"
)

func journalFixture(n int) RunRecord {
	return RunRecord{
		Trace:   observe.Trace{ID: fmt.Sprintf("%032x", n), StartedAt: time.Date(2026, 12, 13, 23, 58+n, 0, 0, zone), Status: "success", Operation: "analyze", Spans: []observe.Span{{ID: "one", Name: "search_products", Kind: "tool", Status: "success"}}},
		ActorID: "sales1", ActorRole: "sales", CustomerID: "c01", QuoteID: "QT-1011", Mode: "new", HTTPStatus: 200, ItemCount: 1, TotalFen: 52000,
	}
}

// Test both storage modes through the same scoped endpoints.
func assertJournal(t *testing.T, s *Store) {
	t.Helper()
	j := newJournal(s)
	a, b, c := journalFixture(1), journalFixture(2), journalFixture(3)
	b.Status, b.Code, b.HTTPStatus, b.Operation = "error", "invalid_request", 400, "quote"
	c.ParentTraceID = a.ID
	for _, r := range []RunRecord{c, a, b} {
		if err := j.append("team1", r); err != nil {
			t.Fatal(err)
		}
	}
	if err := j.append("team2", a); err != nil {
		t.Fatal(err)
	}
	again := newJournal(s)
	q := func(team, path string, code int) []byte {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("requestScope", requestScope{actor: Member{ID: "u1", TeamID: team}})
		ctx.Set("pendingTraces", 2)
		ctx.Request = httptest.NewRequest("GET", "/api/traces"+path, nil)
		if strings.HasPrefix(path, "/") {
			ctx.Params = gin.Params{{Key: "id", Value: path[1:]}}
			again.detail(ctx)
		} else {
			again.list(ctx)
		}
		if rec.Code != code {
			t.Fatalf("path %s: got %d expected %d", path, rec.Code, code)
		}
		return rec.Body.Bytes()
	}
	for _, tc := range []struct {
		team, filter, id string
		total, count     int
	}{
		{"team1", "?limit=2", c.ID, 3, 2},
		{"team1", "?limit=2&page=2", a.ID, 3, 1},
		{"team1", "?query=" + a.ID, c.ID, 2, 2},
		{"team1", "?query=qt-10&operation=quote&status=error", b.ID, 1, 1},
		{"team1", "?query=invalid_", b.ID, 1, 1},
		{"team1", "?query=SALES1", c.ID, 3, 3},
		{"team1", "?query=c01", c.ID, 3, 3},
		{"team1", "?query=%25", "", 0, 0},
		{"team2", "?teamId=team1", a.ID, 1, 1},
		{"team3", "", "", 0, 0},
	} {
		raw := q(tc.team, tc.filter, 200)
		var page journalPage
		if json.Unmarshal(raw, &page) != nil || page.Total != tc.total || len(page.Items) != tc.count || page.Skipped != 0 || page.PendingTraces != 2 || page.Items == nil || (tc.count > 0 && page.Items[0].ID != tc.id) || bytes.Contains(raw, []byte(`"spans"`)) {
			t.Errorf("filter %s: %s", tc.filter, raw)
		}
	}
	q("team2", "/"+c.ID, 404)
	q("team1", "?limit=-1", 400)
	q("team1", "?page=bad", 400)
	raw := q("team1", "/"+a.ID, 200)
	var full RunRecord
	if json.Unmarshal(raw, &full) != nil || full.ID != a.ID || len(full.Spans) != 1 || full.Spans[0].Name != "search_products" || full.TotalFen != 52000 {
		t.Fatal("request lost details after reload")
	}
	t.Run("recovery", func(t *testing.T) {
		// A delayed retry must not replace a more complete record or add a
		// duplicate, even if its timestamp falls in another day file.
		retry := a
		retry.StartedAt = a.StartedAt.Add(time.Hour)
		retry.Spans = nil
		retry.TotalFen++
		if err := again.recover("team1", retry); err != nil {
			t.Fatal(err)
		}
		var original RunRecord
		if json.Unmarshal(q("team1", "/"+a.ID, 200), &original) != nil || original.Recovered || !original.StartedAt.Equal(a.StartedAt) || len(original.Spans) != 1 || original.TotalFen != a.TotalFen {
			t.Fatal("recovery changed a stored record")
		}
		var page journalPage
		if json.Unmarshal(q("team1", "", 200), &page) != nil || page.Total != 3 {
			t.Fatal("recovery duplicated a stored record")
		}

		// The same ID is independent in another team. Concurrent deliveries and
		// a further replay after restarting must result in exactly one row.
		a.Committed = true
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if err := again.recover("team3", a); err != nil {
					t.Error(err)
				}
			}()
		}
		close(start)
		wg.Wait()
		if err := newJournal(s).recover("team3", retry); err != nil {
			t.Fatal(err)
		}
		var restored RunRecord
		if json.Unmarshal(q("team3", "/"+a.ID, 200), &restored) != nil || !restored.Recovered || !restored.Committed || len(restored.Spans) != 1 || restored.TotalFen != a.TotalFen || a.Recovered {
			t.Fatal("recovered trace missing or overwritten")
		}
		if json.Unmarshal(q("team3", "", 200), &page) != nil || page.Total != 1 || len(page.Items) != 1 || !page.Items[0].Recovered {
			t.Fatal("concurrent replays were not idempotent")
		}
	})
}

func TestJournalQueries(t *testing.T) {
	s := &Store{path: filepath.Join(t.TempDir(), "workspace.json")}
	assertJournal(t, s)
	files, err := os.ReadDir(s.path + ".traces/team1")
	if err != nil || len(files) != 2 {
		t.Fatal("expected two local days")
	}
}

func TestJournalCrashRecovery(t *testing.T) {
	s := &Store{path: filepath.Join(t.TempDir(), "workspace.json")}
	j := newJournal(s)
	if e := j.append("team", journalFixture(2)); e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(s.path+".traces/team/2026-12-14.jsonl", os.O_APPEND|os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	// A partially written copy of the requested ID is not proof of delivery.
	missing := journalFixture(3)
	if _, e = f.WriteString("{}\n" + strings.Repeat("x", 2*maxJournalLine) + "\n" + `{"id":"` + missing.ID + `","partial":"private-test-text"`); e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	if e = j.recover("team", missing); e != nil {
		t.Fatal(e)
	}
	if e = j.recover("team", missing); e != nil {
		t.Fatal(e)
	}
	if e = j.append("team", journalFixture(4)); e != nil {
		t.Fatal(e)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("GET", "/api/traces", nil)
	c.Set("requestScope", requestScope{actor: Member{TeamID: "team"}})
	j.list(c)
	var page journalPage
	if json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.Total != 3 || page.Skipped != 3 || len(page.Items) != 3 || bytes.Contains(rec.Body.Bytes(), []byte("private-test-text")) {
		t.Fatal("failed to quarantine corrupt or incomplete lines")
	}
	if page.Items[0].Recovered || !page.Items[1].Recovered || page.Items[1].ID != missing.ID {
		t.Fatal("failed to restore the partial record exactly once")
	}
}

func TestJournalRecoveryFailure(t *testing.T) {
	s := &Store{path: filepath.Join(t.TempDir(), "workspace.json")}
	j := newJournal(s)
	r := journalFixture(2)
	if j.recover("../other", r) == nil || j.recover("team", RunRecord{}) == nil {
		t.Fatal("invalid recovery input accepted")
	}
	// A directory in place of the daily journal must prevent acknowledging
	// the recovery. Once storage is writable, retry against the same team.
	blocked := filepath.Join(j.path, "team", "2026-12-14.jsonl")
	if err := os.MkdirAll(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if j.recover("team", r) == nil {
		t.Fatal("storage failure swallowed")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := j.recover("team", r); err != nil {
		t.Fatal(err)
	}
}

func TestJournalConcurrentAppend(t *testing.T) {
	s := &Store{path: filepath.Join(t.TempDir(), "workspace.json")}
	j := newJournal(s)
	if err := j.append("../demo", journalFixture(1)); err == nil {
		t.Fatal("accepted invalid team")
	}
	var wg sync.WaitGroup
	for i := 2; i < 34; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := j.append("demo", journalFixture(n)); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("GET", "/api/traces", nil)
	c.Set("requestScope", requestScope{actor: Member{TeamID: "demo"}})
	j.list(c)
	var page journalPage
	if json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.Total != 32 || len(page.Items) != 25 || page.Skipped != 0 {
		t.Fatal("lost concurrent writes")
	}
	if err := os.WriteFile(s.path+".traces/fail", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.append("fail", journalFixture(2)); err == nil {
		t.Fatal("failed write reported as successful")
	}
}
