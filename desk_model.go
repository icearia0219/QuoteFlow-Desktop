package main

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
	"quoteflow/internal/observe"
)

type deskModelCommand struct {
	Override  *agent.ModelSelection `json:"override,omitempty"`
	MessageID string                `json:"messageId"`
	Check     string                `json:"check"`
	Selection agent.ModelSelection  `json:"selection"`
	Confirm   bool                  `json:"confirm"`
}

type deskModelReply struct {
	Thread  conversationView `json:"thread"`
	Outcome string           `json:"outcome"`
	Message string           `json:"message"`
	TraceID string           `json:"traceId"`
}

type deskModelPreview struct {
	Text string `json:"text"`
}

var deskPII = regexp.MustCompile(`(?i)[a-z0-9_.%+~-]+@[a-z0-9.-]+|(?:[+＋]?86[- ]?)?1[3-9](?:[- ]?[0-9]){9}|[(（]?0[0-9]{2,3}[)） -]?[0-9]{7,8}|(?:微信号?|wx|qq)[号 :：]*[a-z0-9_-]{5,}|[0-9０-９]{7,}[xX]?`)
var deskPrivateOrComplex = regexp.MustCompile(`(?i)密码|密钥|验证码|身份证|银行卡|收货|地址|https?://|sk-|授权码|售后|换货|返修|发票|转账|定金|订金|尾款|付款|支付|已付|昨天|昨日|前天|上周|上月|上一次|历史|原先|分档|两档|多档|分别报|对比|方案|交期|跟进|催我|回访|明天|下周|折扣|优惠`)

func deskModelText(text string, customer domain.Customer) string {
	text = deskPII.ReplaceAllString(text, "【已隐藏】")
	hide := func(values ...string) {
		for _, s := range values {
			if s = strings.TrimSpace(s); s != "" {
				text = strings.ReplaceAll(text, s, "【已隐藏】")
			}
		}
	}
	hide(customer.Name, customer.Contact, customer.Phone, customer.Email)
	for _, contact := range customer.Contacts {
		hide(contact.Name, contact.Phone, contact.Email)
	}
	return text
}

func simpleDeskResult(r *domain.Result) bool {
	if r == nil || r.Mode != "new" || r.Comparison != nil || dependsOnHistory(*r) || r.Reply == "" {
		return false
	}
	q := r.Draft
	return q.ID == "" && q.Delivery == "" && q.FollowUp == "" && !q.AwaitCustomer && len(q.Warnings) == 0 &&
		!slices.ContainsFunc(q.Items, func(row domain.Item) bool { return row.Standard <= 0 || row.Price != row.Standard })
}

// Preview and execution share the same preflight. No browser-supplied text,
// identifiers for historical quotes, or edited drafts enter the model context.
func (w *Workspace) previewDeskModel(key string, c *conversation, actor Member, v conversationView) (*deskModelPreview, error) {
	if w.Demo || actor.ID == "" || (actor.Role != "sales" && actor.Role != "admin") || !w.automatic() || c == nil || c.Pause != "" || c.NoContact || c.Selected != "" || c.Reference != nil ||
		len(c.Sources) != 1 || c.Sources[0] != c.Latest || w.requiresHuman(c) || (v.Status != "ready" && v.Status != "clarify") ||
		!simpleDeskResult(v.Result) || v.Result.Engine != "local" || v.Result.MessageID != c.Latest || v.Result.Draft.CustomerID != c.CustomerID ||
		c.Basis == "" {
		return nil, stale
	}
	m := w.inboxByID(c.Latest)
	room := w.chats.find(key)
	if m == nil || m.Channel != "web" || m.RoomID != key || m.CustomerID != c.CustomerID || m.Status != "open" || m.QuoteID != "" || m.BaseID != "" || m.AnalysisID != "" ||
		room == nil || room.Closed || room.CustomerID != c.CustomerID || room.Owner != actor.ID || room.Lease <= now().Unix() || room.Expires <= now().Unix() || len(room.Lines) == 0 {
		return nil, stale
	}
	last := room.Lines[len(room.Lines)-1]
	customer, ok := w.customer(c.CustomerID)
	at, err := time.Parse(time.RFC3339Nano, m.CreatedAt)
	if !ok || last.Reply || last.MessageID != m.ID || last.Text != m.Text || err != nil || at.In(zone).Format(ymd) != day(0) || v.Result.Draft.Date != at.In(zone).Format(ymd) ||
		quoteMarker.MatchString(m.Text) || implicitHistory.MatchString(m.Text) || reviseRequest.MatchString(m.Text) || deskPrivateOrComplex.MatchString(m.Text) {
		return nil, stale
	}
	return &deskModelPreview{Text: deskModelText(m.Text, customer)}, nil
}

func sameDeskPricing(local, model *domain.Result) bool {
	if !simpleDeskResult(local) || !simpleDeskResult(model) || model.Engine != "model" {
		return false
	}
	a, b := local.Draft, model.Draft
	if a.CustomerID != b.CustomerID || a.Date != b.Date || a.Total != b.Total || a.Note != b.Note || !slices.Equal(a.Questions, b.Questions) {
		return false
	}
	return slices.EqualFunc(a.Items, b.Items, func(x, y domain.Item) bool {
		x.Evidence, y.Evidence = "", ""
		return x == y
	})
}

func deskModel(ctx *gin.Context) {
	var in deskModelCommand
	if !commandJSON(ctx, &in) {
		return
	}
	sc := scope(ctx)
	rec := record(ctx)
	rec.Action = "model"
	if sc.actor.Role != "sales" && sc.actor.Role != "admin" {
		ctx.AbortWithStatusJSON(403, gin.H{"error": "请使用正式工作区的销售或管理员账号。"})
		return
	}
	if !in.Confirm {
		fail(ctx, errors.New("请确认本次发送给模型的询价内容。"))
		return
	}
	w, err := readWorkspace(ctx, sc.store)
	if err != nil {
		fail(ctx, errors.New("暂时无法读取会话。"))
		return
	}
	m := w.inboxByID(in.MessageID)
	if m == nil || m.Channel != "web" || w.Demo {
		fail(ctx, stale)
		return
	}
	key := m.RoomID
	current := func(ws *Workspace) (conversationView, error) {
		c := ws.conversations[key]
		if c == nil || c.Latest != m.ID {
			return conversationView{}, stale
		}
		v := ws.conversationView(key, c, sc.actor)
		if v.Check != in.Check || v.ModelPreview == nil {
			return conversationView{}, stale
		}
		return v, nil
	}
	view, err := current(&w)
	if err != nil {
		fail(ctx, err)
		return
	}
	rec.ParentTraceID, rec.MessageID, rec.CustomerID = view.Result.TraceID, m.ID, m.CustomerID
	roomTrace := w.chats.find(key).Trace
	basis := w.basis(m.CustomerID, false)
	at, _ := time.Parse(time.RFC3339Nano, m.CreatedAt)
	req := domain.Request{Customer: domain.Customer{ID: m.CustomerID}, Message: view.ModelPreview.Text, Now: at.In(zone)}
	for _, p := range w.Products {
		if mentionsProduct(req.Message, p) || slices.ContainsFunc(view.Result.Draft.Items, func(i domain.Item) bool { return i.ProductID == p.ID }) {
			req.Products = append(req.Products, p)
		}
	}
	d := sc.model
	d.mu.Lock()
	client := d.client
	if client == nil || d.closed || d.checking || d.comparison != nil || len(d.active) != 0 || client.Selection() != in.Selection {
		d.mu.Unlock()
		fail(ctx, errors.New("请检查个人模型是否已启用或正在使用，刷新后重新确认。"))
		return
	}
	base := client
	if in.Override != nil {
		client, err = base.WithSelection(*in.Override)
		if err != nil {
			d.mu.Unlock()
			fail(ctx, err)
			return
		}
	}
	call, done := d.track(ctx.Request.Context())
	d.mu.Unlock()
	defer done()
	rec.recordModel(client)
	bounded, cancel := context.WithTimeout(call, 50*time.Second)
	defer cancel()
	result, modelErr := client.Analyze(bounded, req)
	// Do not hold the session lock during external I/O. Serialize publication
	// with disconnect, logout and successful provider switches.
	d.mu.Lock()
	defer d.mu.Unlock()
	if call.Err() != nil || d.closed || d.client != base {
		fail(ctx, stale)
		return
	}
	guard := observe.Begin(call, "guard", "verify_model_suggestion")
	reply := deskModelReply{TraceID: rec.ID}
	recheck := func(ws *Workspace) error {
		fresh, err := current(ws)
		if err != nil || ws.chats.find(key).Trace != roomTrace || ws.basis(m.CustomerID, false) != basis || fresh.ModelPreview.Text != req.Message || call.Err() != nil {
			return stale
		}
		reply.Thread = fresh
		return nil
	}
	if modelErr != nil || !sameDeskPricing(view.Result, &result) {
		code := "provider"
		if modelErr == nil && result.Engine == "model" {
			code = "amount"
		}
		guard.End("fallback", code)
		rec.Engine = "local"
		fresh, err := readWorkspace(ctx, sc.store)
		if err != nil || recheck(&fresh) != nil {
			fail(ctx, stale)
			return
		}
		reply.Outcome = "fallback"
		reply.Message = "模型未通过校验或暂时不可用，已保留原建议和个人草稿。"
	} else {
		guard.End("success", "")
		err = writeWorkspace(ctx, sc.store, func(ws *Workspace) error {
			if err := recheck(ws); err != nil {
				return err
			}
			c := ws.conversations[key]
			result.MessageID = m.ID
			applyPreferences(ws, m.CustomerID, &result, m.Text)
			rec.result(&result)
			c.Result = &result
			c.Epoch++
			c.Basis = ws.conversationBasis(c)
			ws.chats.Revision++
			reply.Thread = ws.conversationView(key, c, sc.actor)
			return nil
		})
		if err != nil {
			fail(ctx, err)
			return
		}
		sc.store.wakeChat()
		reply.Outcome = "model"
		reply.Message = "模型已核对询价，本地核价一致。个人草稿已保留，未发送。"
	}
	ctx.JSON(200, reply)
}
