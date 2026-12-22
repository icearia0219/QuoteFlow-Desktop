package agent

import (
	"context"
	"io"
	"net/http"
	"strings"

	"quoteflow/internal/domain"
)

// Exchange is one synthetic Chat Completions reply. The transport is scoped
// to this one run. It never uses the environment, a socket or a session key.
type Exchange struct {
	Status int
	Body   string
}

type playback []Exchange

func (p *playback) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	if len(*p) == 0 || r.Context().Err() != nil {
		return nil, errModel
	}
	step := (*p)[0]
	*p = (*p)[1:]
	return &http.Response{StatusCode: step.Status, Body: io.NopCloser(strings.NewReader(step.Body)), Request: r}, nil
}

// Simulate runs the real interpreter, tool dispatch and validation with
// predetermined provider responses. Only the offline evaluation uses it.
func Simulate(ctx context.Context, req domain.Request, responses []Exchange) (domain.Result, error) {
	p := playback(responses)
	return analyzeRequest(ctx, req, &config{base: "https://offline.invalid", model: "fixture", key: "fixture", transport: &p})
}
