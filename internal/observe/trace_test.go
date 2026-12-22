package observe

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestLifecycle(t *testing.T) {
	ctx, run := Start(context.Background(), "analyze")
	if len(run.ID) != 32 {
		t.Fatal("incorrect trace id")
	}
	SetPromptVersion(ctx, "quote-v1")
	loop := Begin(ctx, "agent", "interpret")
	child := loop.Context(ctx)
	model := Begin(child, "model", "chat")
	model.SetRound(2)
	model.SetHTTPStatus(200)
	model.SetUsage(13, 4, 17)
	model.End("success", "")
	model.End("error", "late")
	missing := Begin(child, "model", "chat")
	missing.SetUsage(-10, 3, 1)
	missing.End("success", "")
	tool := Begin(child, "tool", "propose")
	tool.SetItems(2)
	tool.End("error", "quantity")
	loop.End("fallback", "quantity")
	got := run.Finish("success", "")
	if got.Status != "fallback" || got.Code != "quantity" || got.ModelCalls != 2 || got.ToolCalls != 1 || got.ToolErrors != 1 || got.TotalTokens != 17 || got.UsageReports != 1 || got.PromptVersion != "quote-v1" || len(got.Spans) != 4 {
		t.Fatalf("%+v", got)
	}
	span := got.Spans[1]
	if span.ParentID != got.Spans[0].ID || span.Status != "success" || span.Round != 2 || span.HTTPStatus != 200 || !span.UsageReported || got.Spans[2].UsageReported || got.Spans[3].Items != 2 || span.OffsetMS+span.DurationMS > got.DurationMS+.01 {
		t.Fatalf("%+v", got.Spans)
	}
	got.Spans[0].Name = "overwritten"
	if run.Finish("error", "late").Spans[0].Name != "interpret" {
		t.Fatal("snapshot mutated")
	}
}

func TestCancelAndConcurrency(t *testing.T) {
	ctx, run := Start(context.Background(), "analyze")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s := Begin(ctx, "tool", "search_products"); s.End("success", "") }()
	}
	wg.Wait()
	open := Begin(ctx, "model", "chat")
	open.SetUsage(1, 1000000000, 1000000001)
	got := run.Finish("cancelled", "cancelled")
	open.End("success", "")
	if len(got.Spans) != 33 || got.UsageReports != 0 || got.Spans[32].Status != "cancelled" || got.ToolCalls != 32 {
		t.Fatal(got)
	}
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), "totalTokens") {
		t.Fatal("invalid usage recorded")
	}
	Begin(context.Background(), "test", "noop").End("success", "")
}
