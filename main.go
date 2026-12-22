package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
	"quoteflow/internal/eval"
	"quoteflow/internal/observe"
	"quoteflow/internal/sheets"
	"strconv"
	"strings"
	"time"
)

const appVersion = "0.34.1"

func modelName() string {
	for _, k := range []string{"QUOTEFLOW_MODEL", "QUOTEFLOW_BASE_URL", "QUOTEFLOW_API_KEY"} {
		if strings.TrimSpace(os.Getenv(k)) == "" {
			return ""
		}
	}
	return os.Getenv("QUOTEFLOW_MODEL")
}
func fail(c *gin.Context, err error) {
	code := 400
	if errors.Is(err, denied) {
		code = 403
	}
	if errors.Is(err, errNoInquiry) {
		code = 404
		record(c).Code = "expired"
	}
	if errors.Is(err, errOldTurn) {
		code = 409
		record(c).Code = "expired"
	}
	if errors.Is(err, errSourceUsed) {
		code = 409
		record(c).Code = "already_used"
	}
	if errors.Is(err, context.Canceled) {
		code = 499
		err = errors.New("操作已取消。")
	}
	if errors.Is(err, stale) {
		code = 409
	}
	c.AbortWithStatusJSON(code, gin.H{"error": err.Error()})
}
func bind(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		fail(c, errors.New("提交格式错误，请检查字段或文件大小"))
		return false
	}
	return true
}
func excel(c *gin.Context, name string, fn func() ([]byte, error)) {
	b, e := fn()
	if e != nil {
		fail(c, e)
		return
	}
	c.Header("Content-Disposition", "attachment; filename="+name+".xlsx")
	c.Data(200, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", b)
}
func upload(c *gin.Context) []byte {
	b, err := io.ReadAll(c.Request.Body)
	if err != nil || len(b) == 0 {
		fail(c, errors.New("请上传不超过 5 MB 的 xlsx 文件"))
		return nil
	}
	return b
}

func routes(s *Store) *gin.Engine { return appRoutes(s, configuredChannels(), nil) }
func appRoutes(s *Store, channels channelSet, lifetime context.Context) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	history := newJournal(s)
	r.Use(recordRequests(history), gin.CustomRecoveryWithWriter(io.Discard, recoverRequest), func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Cache-Control", "no-store")
		host, _, err := net.SplitHostPort(c.Request.Host)
		if err != nil {
			host = c.Request.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			c.AbortWithStatus(403)
			return
		}
		if c.Request.Method == "POST" {
			origin := c.GetHeader("Origin")
			if u, e := url.Parse(origin); c.GetHeader("Sec-Fetch-Site") == "cross-site" || (origin != "" && (e != nil || u.Host != c.Request.Host)) {
				c.AbortWithStatus(403)
				return
			}
			limit := int64(5 << 20)
			if c.Request.URL.Path == "/api/personal/backup" {
				limit = 46 << 20
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	})
	r.GET("/", func(c *gin.Context) { c.File("web/dist/index.html") })
	r.GET("/logo.svg", func(c *gin.Context) { c.File("web/dist/logo.svg") })
	r.Static("/assets", "web/dist/assets")
	api := r.Group("/api")
	api.GET("/health", func(c *gin.Context) { c.JSON(200, gin.H{"name": "QuoteFlow", "version": appVersion, "ready": true}) })
	auth := newAuth(s)
	auth.mount(api)
	registry := &workspaces{base: s, teams: map[string]*Store{}}
	if lifetime != nil {
		registry.jobs = make(chan assistTarget, 128)
		go runAssist(lifetime, registry, auth, history)
		go runReminders(lifetime, registry, auth, history)
	}
	r.GET("/chat", func(c *gin.Context) { c.File("web/dist/index.html") })
	mountVisitor(api, registry, auth)
	api.Use(registry.authorize(auth))
	mountPersonalBackup(api, auth)
	mountChats(api)
	mountPreferences(api)
	mountWorkbench(api, registry)
	mountChannels(api, channels)
	mountReminders(api)
	mountWechatLab(api, registry)
	api.GET("/traces", history.reconcile, history.list)
	api.GET("/traces/:id", history.reconcile, history.detail)
	api.GET("/inquiries", listInquiries)
	api.GET("/inquiries/:id", resumeInquiry)
	api.POST("/inquiries/:id/discard", discardInquiry)
	api.GET("/deepseek", func(c *gin.Context) { scope(c).model.status(c) })
	api.POST("/deepseek", func(c *gin.Context) { scope(c).model.connect(c) })
	api.GET("/state", func(c *gin.Context) {
		s := scope(c).store
		w, e := s.read()
		if e != nil {
			fail(c, errors.New("工作区无法读取"))
			return
		}
		storage := "本地文件"
		if s.db != nil {
			storage = "PostgreSQL"
		}
		today := day(0)
		model, selection := scope(c).model.configured()
		var options *agent.ProviderOption
		if selection != nil {
			for _, p := range agent.Providers() {
				if p.ID == selection.Provider {
					options = &p
					break
				}
			}
		}
		c.JSON(200, struct {
			Workspace
			Agenda       []agendaItem          `json:"agenda"`
			Today        string                `json:"today"`
			Model        string                `json:"model"`
			Selection    *agent.ModelSelection `json:"selection,omitempty"`
			ModelOptions *agent.ProviderOption `json:"modelOptions,omitempty"`
			Storage      string                `json:"storage"`
			User         Member                `json:"user"`
		}{w, w.agenda(scope(c).actor, today), today, model, selection, options, storage, scope(c).actor})
	})
	api.POST("/compare", compare)
	api.POST("/eval", func(c *gin.Context) {
		span := observe.Begin(c.Request.Context(), "eval", "offline_suite")
		report := eval.Run()
		record(c).Evaluation = evaluationRecord(report)
		span.SetItems(report.Total + report.Trajectory.Total)
		if report.Passed != report.Total || report.Trajectory.Passed != report.Trajectory.Total {
			span.End("error", "regression")
			record(c).Code = "regression"
		} else {
			span.End("success", "")
		}
		c.JSON(200, report)
	})
	mountOrders(api)
	mountMessages(api)
	mountMail(api)
	mountStock(api)
	mountReceivables(api)
	api.POST("/quotes", func(c *gin.Context) {
		var in Change
		if !bind(c, &in) {
			return
		}
		q, e := changeQuote(c, history, in)
		if e != nil {
			fail(c, e)
			return
		}
		c.JSON(200, q)
	})
	api.POST("/analyze", func(c *gin.Context) { analyze(c, scope(c).store, scope(c).model) })
	api.GET("/quotes/:id/review", func(c *gin.Context) { review(c, scope(c).store) })
	api.GET("/quotes/:id/export", func(c *gin.Context) {
		w, e := readWorkspace(c, scope(c).store)
		if e != nil {
			fail(c, errors.New("读取失败"))
			return
		}
		_, q := w.quote(c.Param("id"))
		record(c).previous(&w, q)
		if q.Status != "approved" && q.Status != "sent" && q.Status != "won" {
			if scope(c).actor.Personal {
				fail(c, errors.New("请先确认有效报价再导出"))
			} else {
				fail(c, errors.New("只有已审核的有效报价可以导出"))
			}
			return
		}
		if v := c.Query("revision"); v != "" && v != strconv.Itoa(q.Revision) {
			fail(c, stale)
			return
		}
		customer, _ := w.customer(q.CustomerID)
		excel(c, fmt.Sprintf("%s-v%d", q.ID, q.Version), func() ([]byte, error) { return sheets.Export(q, customer) })
	})
	update := func(c *gin.Context, fn func(*Workspace) error) {
		e := writeWorkspace(c, scope(c).store, func(w *Workspace) error {
			if ver := c.GetHeader("X-Workspace-Revision"); ver != "" && ver != strconv.Itoa(w.Revision) {
				return stale
			}
			return fn(w)
		})
		if e != nil {
			fail(c, e)
			return
		}
		c.JSON(200, gin.H{"ok": true})
	}
	api.POST("/products", func(c *gin.Context) {
		var p domain.Product
		if bind(c, &p) {
			update(c, func(w *Workspace) error { return w.putProduct(p, false) })
		}
	})
	api.GET("/catalog.xlsx", func(c *gin.Context) {
		w, err := readWorkspace(c, scope(c).store)
		if err != nil {
			fail(c, errors.New("读取失败"))
			return
		}
		excel(c, "QuoteFlow-catalog", func() ([]byte, error) { return sheets.Catalog(w.Products) })
	})
	api.POST("/catalog.xlsx", func(c *gin.Context) {
		b := upload(c)
		if b == nil {
			return
		}
		list, err := sheets.Import(b)
		if err != nil {
			fail(c, err)
			return
		}
		for i := range list {
			if err := validateProduct(&list[i]); err != nil {
				fail(c, err)
				return
			}
		}
		record(c).ItemCount = len(list)
		if c.Query("preview") == "1" {
			record(c).Action = "preview"
			c.JSON(200, gin.H{"products": list})
			return
		}
		update(c, func(w *Workspace) error {
			for _, p := range list {
				if err := w.putProduct(p, true); err != nil {
					return err
				}
			}
			return nil
		})
	})
	api.GET("/inquiry.xlsx", func(c *gin.Context) { excel(c, "QuoteFlow-inquiry", sheets.InquiryTemplate) })
	api.POST("/inquiry.xlsx", func(c *gin.Context) {
		b := upload(c)
		if b == nil {
			return
		}
		message, err := sheets.Inquiry(b)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, gin.H{"message": message})
	})
	return r
}

// Keep older versions separate from the current quotes used by the model.
// Dated prices are resolved server-side against saved snapshots only.
func analysisRequest(w Workspace, customer domain.Customer, current *domain.Quote, message string, at time.Time) domain.Request {
	sameCustomer := func(quotes []domain.Quote) []domain.Quote {
		var selected []domain.Quote
		for _, q := range quotes {
			if q.CustomerID == customer.ID && q.Date <= at.Format(ymd) {
				if q.SentAt != "" {
					if date, _ := q.ReferenceDay(at); date == "" {
						continue
					}
				}
				selected = append(selected, q)
			}
		}
		return selected
	}
	return domain.Request{Customer: customer, Products: w.Products, Current: current, Message: message, History: sameCustomer(w.Quotes), Versions: sameCustomer(w.History), Now: at}
}

func analyze(c *gin.Context, s *Store, session *connection) {
	var in struct {
		Route           *modelRoute   `json:"route"`
		MessageID       string        `json:"messageId"`
		MessageRevision int           `json:"messageRevision"`
		SourceTraceID   string        `json:"sourceTraceId"`
		CustomerID      string        `json:"customerId"`
		Message         string        `json:"message"`
		Current         *domain.Quote `json:"current"`
	}
	if !bind(c, &in) {
		return
	}
	if strings.TrimSpace(in.Message) == "" {
		record(c).Code = "missing_message"
		fail(c, errors.New("请填写客户的询价内容"))
		return
	}
	if len(in.Message) > 30000 {
		fail(c, errors.New("消息过长，请分批询价"))
		return
	}
	w, e := readWorkspace(c, s)
	if e != nil {
		fail(c, errors.New("读取失败"))
		return
	}
	customer, ok := w.customer(in.CustomerID)
	if !ok {
		record(c).Code = "customer_mismatch"
		fail(c, errors.New("请选择客户"))
		return
	}
	record(c).CustomerID = customer.ID
	actorID := scope(c).actor.ID
	if err := w.verifyContinuation(actorID, in.SourceTraceID, in.Current, now()); err != nil {
		fail(c, err)
		return
	}
	if in.Current != nil {
		if in.Current.CustomerID != customer.ID {
			record(c).Code = "customer_mismatch"
			fail(c, errors.New("客户与询价不匹配"))
			return
		}
		if in.Current.ID != "" {
			_, old := w.quote(in.Current.ID)
			if old.CustomerID == customer.ID {
				record(c).previous(&w, old)
			}
			if old.CustomerID != customer.ID || old.Revision != in.Current.Revision {
				fail(c, stale)
				return
			}
		}
		if in.SourceTraceID != "" {
			record(c).ParentTraceID = in.SourceTraceID
		}
		if err := checkQuote(&w, in.Current); err != nil {
			fail(c, err)
			return
		}
	}
	message, err := w.analysisMessage(actorID, in.MessageID, in.MessageRevision, in.SourceTraceID, customer.ID, in.Message, in.Current)
	if err != nil {
		fail(c, err)
		return
	}
	if message != nil {
		record(c).MessageID = message.ID
		if in.SourceTraceID == "" {
			record(c).ParentTraceID = message.TraceID
		}
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 55*time.Second)
	defer cancel()
	asked := now()
	req := analysisRequest(w, customer, in.Current, in.Message, asked)
	var res domain.Result
	if options := agent.CompareOptions(req); options != nil {
		res = comparisonResult(ctx, req, options)
	} else {
		res, err = session.analyze(ctx, req, message != nil && message.Channel == wechatLabChannel, record(c), in.Route)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		record(c).Code = "timeout"
		c.AbortWithStatusJSON(http.StatusGatewayTimeout, gin.H{"error": "解析超时，请检查运行记录后重试。"})
		return
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		record(c).Code = "cancelled"
		c.AbortWithStatusJSON(499, gin.H{"error": "解析已取消。"})
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	res.MessageID = record(c).MessageID
	applyPreferences(&w, customer.ID, &res, req.Message)
	record(c).result(&res)
	p := inquirySnapshot{ActorID: scope(c).actor.ID, At: asked, Basis: w.basis(customer.ID, dependsOnHistory(res)), Result: res, Thread: []string{in.Message}}
	err = writeWorkspace(c, s, func(w *Workspace) error {
		if err := w.verifyContinuation(actorID, in.SourceTraceID, in.Current, now()); err != nil {
			return err
		}
		if p.Basis != w.basis(customer.ID, dependsOnHistory(res)) {
			return stale
		}
		if in.Current != nil && in.Current.ID != "" {
			_, old := w.quote(in.Current.ID)
			if old.Revision != in.Current.Revision {
				return stale
			}
		}
		if message != nil {
			m := w.inboxByID(message.ID)
			if m == nil || m.Revision != message.Revision {
				return stale
			}
			m.AnalysisID = res.TraceID
			m.BaseID = res.Draft.ID
			m.touch(record(c), scope(c).actor)
		}
		w.rememberTurn(scope(c).actor, p, in.SourceTraceID)
		w.log(res.Draft, "解析询价", in.Message, res.Trace, res.Engine)
		w.attribute(scope(c).actor)
		w.Logs[0].TraceID = res.TraceID
		return nil
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, res)
}

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func main() {
	if os.Getenv("QUOTEFLOW_DESKTOP") == "1" {
		if err := runDesktop(os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	port := os.Getenv("QUOTEFLOW_PORT")
	if port == "" {
		port = "8787"
	}
	host := "127.0.0.1"
	if os.Getenv("QUOTEFLOW_CONTAINER") == "1" {
		host = "0.0.0.0"
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		log.Fatal(err)
	}
	path := os.Getenv("QUOTEFLOW_DATA")
	if path == "" {
		path = filepath.Join("data", "workspace.json")
	}
	s, err := openStore(path, os.Getenv("QUOTEFLOW_DATABASE_URL"), os.Getenv("QUOTEFLOW_EMPTY") != "1")
	if err != nil {
		log.Fatal("无法打开工作区，请检查数据文件或数据库连接。", err)
	}
	server := newHTTPServer(appRoutes(s, configuredChannels(), context.Background()))
	log.Printf("QuoteFlow http://127.0.0.1:%s", port)
	log.Fatal(server.Serve(listener))
}
