// Package observe records a request-scoped execution tree. All labels are
// internal constants. A span has no field for untrusted text, keys, raw provider
// responses, prompts, tool argument bodies or customer messages.
package observe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Trace is a detached summary. UsageReports counts responses with valid usage,
// so consumers can distinguish an unknown or partial total from a zero total.
type Trace struct {
	ID               string    `json:"id"`
	Operation        string    `json:"operation"`
	StartedAt        time.Time `json:"startedAt"`
	DurationMS       float64   `json:"durationMs"`
	Status           string    `json:"status"`
	Code             string    `json:"code,omitempty"`
	PromptVersion    string    `json:"promptVersion,omitempty"`
	PromptTokens     int       `json:"promptTokens,omitempty"`
	CompletionTokens int       `json:"completionTokens,omitempty"`
	TotalTokens      int       `json:"totalTokens,omitempty"`
	UsageReports     int       `json:"usageReports"`
	ModelCalls       int       `json:"modelCalls"`
	ToolCalls        int       `json:"toolCalls"`
	ToolErrors       int       `json:"toolErrors"`
	Spans            []Span    `json:"spans,omitempty"`
}

type Span struct {
	ID               string  `json:"id"`
	ParentID         string  `json:"parentId,omitempty"`
	Kind             string  `json:"kind"`
	Name             string  `json:"name"`
	Status           string  `json:"status"`
	Code             string  `json:"code,omitempty"`
	OffsetMS         float64 `json:"offsetMs"`
	DurationMS       float64 `json:"durationMs"`
	Round            int     `json:"round,omitempty"`
	HTTPStatus       int     `json:"httpStatus,omitempty"`
	Items            int     `json:"items,omitempty"`
	PromptTokens     int     `json:"promptTokens,omitempty"`
	CompletionTokens int     `json:"completionTokens,omitempty"`
	TotalTokens      int     `json:"totalTokens,omitempty"`
	UsageReported    bool    `json:"usageReported,omitempty"`
	run              *Run
	start            time.Time
}

type Run struct {
	ID     string
	mu     sync.Mutex
	start  time.Time
	spans  []*Span
	result Trace
}

type contextKey struct{}
type scope struct {
	run      *Run
	parentID string
}

func Start(ctx context.Context, operation string) (context.Context, *Run) {
	var buf [16]byte
	rand.Read(buf[:])
	r := &Run{ID: hex.EncodeToString(buf[:]), start: time.Now()}
	r.result = Trace{ID: r.ID, Operation: operation, StartedAt: r.start.UTC()}
	return context.WithValue(ctx, contextKey{}, scope{run: r}), r
}

func SetPromptVersion(ctx context.Context, version string) {
	sc, _ := ctx.Value(contextKey{}).(scope)
	if r := sc.run; r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.result.Status == "" {
			r.result.PromptVersion = version
		}
	}
}

func ms(duration time.Duration) float64 { return float64(duration) / float64(time.Millisecond) }

// Begin is optional. All methods on a nil span are no-ops for untraced callers.
func Begin(ctx context.Context, kind, name string) *Span {
	sc, _ := ctx.Value(contextKey{}).(scope)
	r := sc.run
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.result.Status != "" {
		return nil
	}
	start := time.Now()
	s := &Span{ID: fmt.Sprintf("%016x", len(r.spans)+1), ParentID: sc.parentID, Kind: kind, Name: name, OffsetMS: ms(start.Sub(r.start)), run: r, start: start}
	r.spans = append(r.spans, s)
	return s
}

// Context associates child spans without relying on a process-global stack.
func (s *Span) Context(ctx context.Context) context.Context {
	if s == nil || s.run == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, scope{run: s.run, parentID: s.ID})
}

func (s *Span) update(write func()) {
	if s == nil || s.run == nil {
		return
	}
	s.run.mu.Lock()
	defer s.run.mu.Unlock()
	if s.Status == "" && s.run.result.Status == "" {
		write()
	}
}
func (s *Span) SetItems(n int) {
	if n >= 0 {
		s.update(func() { s.Items = n })
	}
}
func (s *Span) SetRound(n int) {
	if n > 0 {
		s.update(func() { s.Round = n })
	}
}
func (s *Span) SetHTTPStatus(n int) {
	if n >= 100 && n <= 599 {
		s.update(func() { s.HTTPStatus = n })
	}
}
func (s *Span) SetUsage(prompt, completion, total int) {
	if prompt < 0 || completion < 0 || prompt > 10000000 || completion > 10000000 || total != prompt+completion || total > 10000000 {
		return
	}
	s.update(func() {
		s.PromptTokens, s.CompletionTokens, s.TotalTokens, s.UsageReported = prompt, completion, total, true
	})
}
func (s *Span) End(status, code string) {
	s.update(func() { s.end(time.Now(), status, code) })
}
func (s *Span) end(now time.Time, status, code string) {
	s.DurationMS = ms(now.Sub(s.start))
	s.Status, s.Code = status, code
}

// Snapshot copies the trace without sealing it. A workspace commit uses it
// for crash recovery. Later failures must still be able to end live spans.
func (r *Run) Snapshot() Trace {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshot("success", "")
}

func (r *Run) snapshot(status, code string) Trace {
	result := r.result
	if result.Status != "" {
		result.Spans = slices.Clone(result.Spans)
		return result
	}
	now := time.Now()
	result.Status, result.Code, result.DurationMS = status, code, ms(now.Sub(r.start))
	result.Spans = make([]Span, 0, len(r.spans))
	for _, live := range r.spans {
		s := *live
		if s.Status == "" {
			s.end(now, status, code)
		}
		if s.Status == "fallback" && result.Status == "success" {
			result.Status, result.Code = "fallback", s.Code
		}
		switch s.Kind {
		case "model":
			result.ModelCalls++
			if s.UsageReported {
				result.UsageReports++
				result.PromptTokens += s.PromptTokens
				result.CompletionTokens += s.CompletionTokens
				result.TotalTokens += s.TotalTokens
			}
		case "tool":
			result.ToolCalls++
			if s.Status != "success" {
				result.ToolErrors++
			}
		}
		s.run, s.start = nil, time.Time{}
		result.Spans = append(result.Spans, s)
	}
	return result
}

// Finish seals the trace and closes interrupted spans. A successful request
// that used a local fallback remains distinguishable from first-pass success.
func (r *Run) Finish(status, code string) Trace {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.result.Status == "" {
		r.result = r.snapshot(status, code)
		r.spans = nil
	}
	out := r.result
	out.Spans = slices.Clone(out.Spans)
	return out
}
