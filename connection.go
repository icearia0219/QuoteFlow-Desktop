package main

import (
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"net/http"
	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
	"strings"
	"sync"
)

type connection struct {
	mu            sync.Mutex
	client        *agent.ModelClient
	lastSelection *agent.ModelSelection
	last          *agent.Probe
	comparison    context.CancelFunc
	active        map[context.Context]context.CancelFunc
	checking      bool
	closed        bool
}

// Called with d.mu held. Session revocation also interrupts in-flight
// analyses and probes from other tabs, even with the server default provider.
func (d *connection) track(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	if d.active == nil {
		d.active = make(map[context.Context]context.CancelFunc)
	}
	d.active[ctx] = cancel
	return ctx, func() {
		d.mu.Lock()
		delete(d.active, ctx)
		d.mu.Unlock()
		cancel()
	}
}
func (d *connection) stopRequests() {
	for _, cancel := range d.active {
		cancel()
	}
	if d.comparison != nil {
		d.comparison()
	}
}
func (d *connection) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.stopRequests()
	d.client = nil
	d.lastSelection = nil
	d.last = nil
}
func (d *connection) configured() (string, *agent.ModelSelection) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.client != nil {
		s := d.client.Selection()
		return s.Model, &s
	}
	return modelName(), nil
}
func (r *RunRecord) recordModel(client *agent.ModelClient) {
	r.Provider, r.Model, r.Effort = client.TraceLabels()
}
func (d *connection) analyze(ctx context.Context, in domain.Request, localOnly bool, rec *RunRecord, route *modelRoute) (domain.Result, error) {
	d.mu.Lock()
	localOnly = localOnly || route != nil && route.Mode == "local"
	var client *agent.ModelClient
	if !localOnly {
		var err error
		client, err = resolveRoute(d.client, route)
		if err != nil {
			d.mu.Unlock()
			return domain.Result{}, err
		}
	}
	if d.closed {
		d.mu.Unlock()
		return domain.Result{}, context.Canceled
	}
	ctx, done := d.track(ctx)
	d.mu.Unlock()
	defer done()
	var out domain.Result
	var err error
	if route != nil {
		rec.Routing = route.Mode
	}
	if localOnly {
		rec.Routing = "local"
		out, err = agent.AnalyzeLocal(ctx, in)
	} else if client != nil {
		if route != nil && route.Mode == "auto" && in.Current == nil {
			local, e := agent.AnalyzeLocal(ctx, in)
			if e != nil {
				return domain.Result{}, e
			}
			if simpleLocalResult(local) {
				rec.Routing = "auto_local"
				local.Trace = append(local.Trace, domain.Step{Tool: "自动选择", Detail: "商品、数量及单价明确，本次在本地完成。"})
				return local, ctx.Err()
			}
		}
		rec.recordModel(client)
		out, err = client.Analyze(ctx, in)
	} else {
		out, err = agent.Analyze(ctx, in)
	}
	if ctx.Err() != nil {
		return domain.Result{}, ctx.Err()
	}
	return out, err
}
func (d *connection) status(c *gin.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	status := gin.H{"active": d.client != nil, "checking": d.checking, "last": d.last, "providers": agent.Providers()}
	if d.client != nil {
		status["selection"] = d.client.Selection()
	}
	if d.lastSelection != nil {
		status["lastSelection"] = *d.lastSelection
	}
	c.JSON(http.StatusOK, status)
}
func (d *connection) connect(c *gin.Context) {
	if c.ContentType() != "application/json" {
		fail(c, errors.New("请在本地设置页面操作"))
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	var input struct {
		agent.ModelSelection
		Key        string `json:"key"`
		Enable     bool   `json:"enable"`
		Disconnect bool   `json:"disconnect"`
	}
	if !bind(c, &input) {
		return
	}
	input.Key = strings.TrimSpace(input.Key)
	r := record(c)
	r.Action = "probe"
	if input.Enable {
		r.Action = "enable"
	}
	if input.Disconnect {
		r.Action = "disconnect"
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		c.AbortWithStatusJSON(401, gin.H{"error": "请重新登录"})
		return
	}
	if (d.checking || d.comparison != nil) && !input.Disconnect {
		d.mu.Unlock()
		fail(c, errors.New("已有测试在执行"))
		return
	}
	if input.Disconnect {
		d.stopRequests()
		d.client = nil
		d.lastSelection = nil
		d.last = nil
		d.mu.Unlock()
		d.status(c)
		return
	}
	if len(input.Key) < 10 || len(input.Key) > 512 || strings.ContainsAny(input.Key, " \t\r\n") {
		d.mu.Unlock()
		fail(c, errors.New("请检查密钥格式"))
		return
	}
	client, err := agent.NewModelClient(input.ModelSelection, input.Key)
	if err != nil {
		d.mu.Unlock()
		fail(c, err)
		return
	}
	d.checking = true
	ctx, done := d.track(c.Request.Context())
	d.mu.Unlock()
	defer done()
	r.recordModel(client)
	report := client.Probe(ctx)
	if !report.Passed {
		r.Code = report.Code
		if r.Code == "" {
			r.Code = "probe_failed"
		}
	}
	d.mu.Lock()
	d.checking = false
	if d.closed {
		d.mu.Unlock()
		c.AbortWithStatusJSON(401, gin.H{"error": "请重新登录"})
		return
	}
	if ctx.Err() != nil {
		d.mu.Unlock()
		r.Code = "cancelled"
		fail(c, context.Canceled)
		return
	}
	d.last = &report
	selection := client.Selection()
	d.lastSelection = &selection
	if report.Passed && input.Enable {
		// Outstanding work belongs to the previous provider and consent.
		for active, cancel := range d.active {
			if active != ctx {
				cancel()
			}
		}
		d.client = client
	}
	d.mu.Unlock()
	d.status(c)
}
