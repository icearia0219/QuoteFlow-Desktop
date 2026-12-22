package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

// Logs are newest first. Only the most recent save can describe this draft.
// Prefer the actual inquiry time so "yesterday" survives a later save.
func revisionMessage(logs []Entry, q domain.Quote) (string, time.Time, error) {
	var message, stamp, seller, source string
	for _, e := range logs {
		if e.QuoteID != q.ID || e.CustomerID != q.CustomerID {
			continue
		}
		if e.Action == "修订报价" {
			if stamp != "" {
				break
			}
			message = strings.TrimSpace(e.Message)
			if message == "" || strings.ContainsAny(message, "\r\n") || len(message) > 30000 {
				break
			}
			stamp, seller, source = e.At, e.ActorID, e.SourceTraceID
		} else if stamp != "" && e.Action == "解析询价" && strings.TrimSpace(e.Message) == message {
			// Different sellers can paste the same text. A linked revision
			// must use the exact analysis, even if its author ran it twice.
			if seller != e.ActorID || source != "" && source != e.TraceID {
				continue
			}
			stamp = e.At
			break
		}
	}
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return "", time.Time{}, errors.New("此版本缺少单条原消息或有效时间，请使用智能改单。")
	}
	return message, at.In(zone), nil
}

// A review never writes business logs or quotes and never contacts an external model.
// Reapply the request to the preceding version, not the already adjusted lines.
func review(c *gin.Context, s *Store) {
	w, err := readWorkspace(c, s)
	if err != nil {
		fail(c, errors.New("工作区读取失败"))
		return
	}
	idx, q := w.quote(c.Param("id"))
	if idx < 0 || c.Query("revision") != strconv.Itoa(q.Revision) {
		fail(c, stale)
		return
	}
	record(c).previous(&w, q)
	cust, ok := w.customer(q.CustomerID)
	prev := slices.IndexFunc(w.History, func(v domain.Quote) bool {
		return v.ID == q.ID && v.CustomerID == q.CustomerID && v.Version == q.Version-1
	})
	if !ok || q.Status != "draft" || prev < 0 {
		fail(c, errors.New("仅可核对保留了上一版本的草稿。"))
		return
	}
	message, at, err := revisionMessage(w.Logs, q)
	if err != nil {
		fail(c, err)
		return
	}
	req := analysisRequest(w, cust, &w.History[prev], message, at)
	res, err := agent.AnalyzeLocal(c.Request.Context(), req)
	if err != nil {
		fail(c, err)
		return
	}
	d := res.Draft
	if res.Mode != "update" || q.Delivery != d.Delivery || q.FollowUp != d.FollowUp || q.AwaitCustomer != d.AwaitCustomer || len(q.Items) != len(d.Items) {
		fail(c, errors.New("核对结果与草稿中的商品、交期或跟进安排不一致，请使用智能改单。"))
		return
	}
	for _, old := range q.Items {
		if !slices.ContainsFunc(d.Items, func(it domain.Item) bool {
			return it.ProductID == old.ProductID && it.SKU == old.SKU && it.Unit == old.Unit && it.Qty == old.Qty
		}) {
			fail(c, errors.New("商品或数量已调整，请使用智能改单核对当前草稿。"))
			return
		}
	}
	// Keep the current optimistic lock, version and all manually edited metadata.
	res.Draft = q
	res.Draft.Items, res.Draft.Total = d.Items, d.Total
	res.Draft.Questions, res.Draft.Warnings = d.Questions, d.Warnings
	record(c).result(&res)
	c.JSON(200, gin.H{"res": res, "source": q, "message": message})
}
