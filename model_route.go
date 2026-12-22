package main

import (
	"errors"
	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

type modelRoute struct {
	Mode   string               `json:"mode"`
	Base   agent.ModelSelection `json:"base"`
	Target agent.ModelSelection `json:"target"`
}

var modelChanged = errors.New("当前模型连接已变化，请刷新并重新选择。")

// Resolve only against the authenticated session. A request can narrow a
// credential's use to another preset but can never change its destination.
func resolveRoute(active *agent.ModelClient, route *modelRoute) (*agent.ModelClient, error) {
	if route == nil {
		return active, nil
	}
	if route.Mode == "local" {
		return nil, nil
	}
	if route.Mode != "direct" && route.Mode != "auto" || active == nil || route.Base != active.Selection() {
		return nil, modelChanged
	}
	return active.WithSelection(route.Target)
}

func simpleLocalResult(r domain.Result) bool {
	return r.Mode == "new" && len(r.Draft.Items) == 1 && r.Draft.Total > 0 && len(r.Draft.Questions) == 0 && len(r.Draft.Warnings) == 0 && r.Draft.FollowUp == "" && !r.Draft.AwaitCustomer && r.Comparison == nil
}
