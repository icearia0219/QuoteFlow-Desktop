package eval

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

const CompareMaxTime = 3 * time.Minute

// ComparisonFacts contains only trusted catalog fields, computed numbers and
// decisions. These fixtures expect zero or one item and at most one lookup.
type ComparisonFacts struct {
	Mode          string `json:"mode"`
	Status        string `json:"status"`
	Items         int    `json:"items"`
	SKU           string `json:"sku,omitempty"`
	Qty           int    `json:"qty,omitempty"`
	UnitFen       int64  `json:"unitFen,omitempty"`
	TotalFen      int64  `json:"totalFen"`
	Pending       bool   `json:"pending"`
	Warning       bool   `json:"warning"`
	FollowUp      string `json:"followUp,omitempty"`
	AwaitCustomer bool   `json:"awaitCustomer,omitempty"`
	Lookup        string `json:"lookup,omitempty"`
	PriceDate     string `json:"priceDate,omitempty"`
}

type comparisonAttempt struct {
	Facts         ComparisonFacts `json:"facts"`
	ReplyOK       bool            `json:"replyOK"`
	BusinessOK    bool            `json:"businessOK"`
	Issues        []string        `json:"issues,omitempty"`
	Accepted      bool            `json:"proposalAccepted"`
	UsageCoverage *float64        `json:"usageCoverage"`
	Trace         observe.Trace   `json:"trace"`
}

type comparisonPair struct {
	Name          string            `json:"name"`
	Input         string            `json:"syntheticInput"`
	Expected      ComparisonFacts   `json:"expected"`
	Local         comparisonAttempt `json:"local"`
	Assisted      comparisonAttempt `json:"assisted"`
	ScriptMatched *bool             `json:"scriptMatched,omitempty"`
}

type comparisonSummary struct {
	BusinessPassed     int      `json:"businessPassed"`
	Accepted           int      `json:"proposalsAccepted"`
	AcceptedAndCorrect int      `json:"acceptedAndCorrect"`
	Fallbacks          int      `json:"fallbacks"`
	DurationMS         float64  `json:"durationMs"`
	ModelCalls         int      `json:"modelCalls"`
	ToolCalls          int      `json:"toolCalls"`
	ToolErrors         int      `json:"toolErrors"`
	PromptTokens       int      `json:"promptTokens"`
	CompletionTokens   int      `json:"completionTokens"`
	TotalTokens        int      `json:"totalTokens"`
	UsageReports       int      `json:"usageReports"`
	UsageCoverage      *float64 `json:"usageCoverage"`
}

type Comparison struct {
	Suite        string            `json:"suite"`
	Mode         string            `json:"mode"`
	Requested    int               `json:"requested"`
	Attempted    int               `json:"attempted"`
	OK           bool              `json:"ok"`
	StopReason   string            `json:"stopReason,omitempty"`
	Local        comparisonSummary `json:"local"`
	Assisted     comparisonSummary `json:"assisted"`
	LiveAccepted *int              `json:"liveAccepted,omitempty"`
	Cases        []comparisonPair  `json:"cases"`
}

func coverage(reports, calls int) *float64 {
	if calls == 0 {
		return nil
	}
	ratio := float64(reports) / float64(calls)
	return &ratio
}

func (s *comparisonSummary) add(a comparisonAttempt) {
	if a.BusinessOK {
		s.BusinessPassed++
	}
	if a.Accepted {
		s.Accepted++
		if a.BusinessOK {
			s.AcceptedAndCorrect++
		}
	}
	t := a.Trace
	if t.Status == "fallback" {
		s.Fallbacks++
	}
	s.DurationMS += t.DurationMS
	s.ModelCalls += t.ModelCalls
	s.ToolCalls += t.ToolCalls
	s.ToolErrors += t.ToolErrors
	s.UsageReports += t.UsageReports
	s.PromptTokens += t.PromptTokens
	s.CompletionTokens += t.CompletionTokens
	s.TotalTokens += t.TotalTokens
	s.UsageCoverage = coverage(s.UsageReports, s.ModelCalls)
}

func (c comparisonScenario) replyOK(reply string) bool {
	for _, word := range c.must {
		if !strings.Contains(reply, word) {
			return false
		}
	}
	for _, word := range append(c.avoid, "审批", "审核", "整行", "阶梯价", "P-10", "B-20", "B-21") {
		if strings.Contains(reply, word) {
			return false
		}
	}
	return true
}

// Report only controlled discrepancy labels, never an untrusted provider reply.
func (c comparisonScenario) issues(f ComparisonFacts, lookups int, replyOK bool) []string {
	var issues []string
	want := c.want
	if f.Mode != want.Mode || f.Status != want.Status {
		issues = append(issues, "操作或报价状态不符")
	}
	if f.Items != want.Items || f.SKU != want.SKU || f.Qty != want.Qty {
		issues = append(issues, "商品或数量不符")
	}
	if f.UnitFen != want.UnitFen || f.TotalFen != want.TotalFen {
		issues = append(issues, "单价或合计不符")
	}
	if f.Pending != want.Pending || f.Warning != want.Warning {
		issues = append(issues, "待确认事项或风险提示不符")
	}
	if f.Lookup != want.Lookup || f.PriceDate != want.PriceDate || lookups > 1 {
		issues = append(issues, "历史查价结果不符")
	}
	if f.AwaitCustomer != want.AwaitCustomer {
		issues = append(issues, "主动联系方不符")
	}
	if f.FollowUp != want.FollowUp {
		issues = append(issues, "跟进日期不符")
	}
	if !replyOK {
		issues = append(issues, "对客回复未通过关键词检查")
	}
	return issues
}

type compareAnalyzer = func(context.Context, domain.Request) (domain.Result, error)

func (c comparisonScenario) attempt(ctx context.Context, analyze compareAnalyzer) comparisonAttempt {
	req := fixture()
	req.Message, req.Current, req.History = c.input, c.current, c.history
	ctx, run := observe.Start(ctx, "analyze")
	var out domain.Result
	err := ctx.Err()
	if err == nil {
		if analyze == nil {
			out, err = agent.Simulate(ctx, req, c.script)
		} else {
			out, err = analyze(ctx, req)
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		status, code := "error", "analysis"
		if errors.Is(err, context.Canceled) {
			status, code = "cancelled", "cancelled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			code = "timeout"
		}
		t := run.Finish(status, code)
		return comparisonAttempt{Trace: t, UsageCoverage: coverage(t.UsageReports, t.ModelCalls)}
	}
	t := run.Finish("success", "")
	d := out.Draft
	f := ComparisonFacts{Mode: out.Mode, Status: d.Status, Items: len(d.Items), TotalFen: d.Total, Pending: len(d.Questions) > 0, Warning: len(d.Warnings) > 0, FollowUp: d.FollowUp, AwaitCustomer: d.AwaitCustomer}
	if len(d.Items) == 1 {
		row := d.Items[0]
		f.SKU, f.Qty, f.UnitFen = row.SKU, row.Qty, row.Price
	}
	if len(out.PriceLookups) == 1 {
		f.Lookup, f.PriceDate = out.PriceLookups[0].Status, out.PriceLookups[0].Date
	}
	replyOK := c.replyOK(out.Reply)
	issues := c.issues(f, len(out.PriceLookups), replyOK)
	return comparisonAttempt{
		Facts: f, ReplyOK: replyOK,
		BusinessOK: len(issues) == 0, Issues: issues,
		Accepted:      out.Engine == "model" && t.Status == "success",
		UsageCoverage: coverage(t.UsageReports, t.ModelCalls), Trace: t,
	}
}

func CompareCaseCount() int { return len(comparisonCases()) }

// Compare runs a bounded, serial, paired evaluation. Only live mode reads model
// settings. Actual provider failures stop the batch to avoid repeated charges.
func Compare(ctx context.Context, live bool, limit int) (Comparison, error) {
	if live {
		for _, key := range []string{"QUOTEFLOW_BASE_URL", "QUOTEFLOW_MODEL", "QUOTEFLOW_API_KEY"} {
			if strings.TrimSpace(os.Getenv(key)) == "" {
				return Comparison{}, errors.New("真实评测需设置 QUOTEFLOW_BASE_URL、QUOTEFLOW_MODEL 和 QUOTEFLOW_API_KEY")
			}
		}
		return CompareWith(ctx, limit, agent.Analyze)
	}
	return compare(ctx, limit, nil)
}

// CompareWith evaluates a caller-supplied live analyzer without looking up
// environment credentials. An analyzer error stops all subsequent dispatch and
// leaves the failed case and any earlier traces in the partial report.
func CompareWith(ctx context.Context, limit int, analyze func(context.Context, domain.Request) (domain.Result, error)) (Comparison, error) {
	if analyze == nil {
		return Comparison{}, errors.New("真实评测需要可用的模型连接")
	}
	return compare(ctx, limit, analyze)
}

func compare(ctx context.Context, limit int, analyze compareAnalyzer) (Comparison, error) {
	cases := comparisonCases()
	if limit < 1 || limit > len(cases) {
		return Comparison{}, errors.New("样本数超出范围")
	}
	r := Comparison{Mode: "scripted", Suite: "quote-compare-v1", Requested: limit, OK: true, Cases: []comparisonPair{}}
	live := analyze != nil
	if live {
		r.Mode = "live"
	}
	ctx, cancel := context.WithTimeout(ctx, CompareMaxTime)
	defer cancel()
	for _, c := range cases[:limit] {
		if ctx.Err() != nil {
			break
		}
		p := comparisonPair{
			Name: c.name, Input: c.input, Expected: c.want,
			Local: c.attempt(ctx, agent.AnalyzeLocal), Assisted: c.attempt(ctx, analyze),
		}
		t := p.Assisted.Trace
		if !live {
			ok := t.ModelCalls == len(c.script) && t.Code == c.fallback &&
				((c.fallback == "" && p.Assisted.Accepted) || (c.fallback != "" && t.Status == "fallback"))
			p.ScriptMatched = &ok
			r.OK = r.OK && ok
		}
		r.Local.add(p.Local)
		r.Assisted.add(p.Assisted)
		r.Cases = append(r.Cases, p)
		r.OK = r.OK && p.Local.BusinessOK && p.Assisted.BusinessOK
		if live && (t.Status == "error" || t.Status == "cancelled" || t.Code == "provider" || t.Code == "timeout") {
			r.StopReason = t.Code
			break
		}
	}
	r.Attempted = len(r.Cases)
	if live {
		n := r.Assisted.Accepted
		r.LiveAccepted = &n
		r.OK = r.OK && n > 0
	}
	if ctx.Err() == context.Canceled {
		r.StopReason = "cancelled"
	}
	if ctx.Err() == context.DeadlineExceeded {
		r.StopReason = "timeout"
	}
	r.OK = r.OK && r.StopReason == "" && r.Attempted == limit
	return r, nil
}
