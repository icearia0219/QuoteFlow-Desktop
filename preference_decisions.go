package main

import (
	"slices"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

// Retain no durable rule when one message gives both orders. Explicit
// corrections in different messages continue to be reviewed as conflicts.
func durableSuggestions(text string) []string {
	labels := suggestedLabels(text, true)
	for _, label := range labels {
		if preferenceKind(label) != "order" {
			continue
		}
		var total, unit bool
		for _, match := range prefOrder.FindAllStringSubmatch(strings.Join(strings.Fields(text), ""), -1) {
			if match[1] == "单价" {
				unit = true
			} else {
				total = true
			}
		}
		if unit && total {
			labels = slices.DeleteFunc(labels, func(label string) bool { return preferenceKind(label) == "order" })
		}
		break
	}
	return labels
}

func (p preference) activeOn(today string) bool {
	return p.ExpiresOn == "" || p.ExpiresOn >= today
}

func (w *Workspace) describeDecision(customer domain.Customer, v *preferenceView) {
	if v.Status == "confirmed" && v.ReplacedID != "" {
		if _, prior, ok := w.previousDecision(customer, *v); ok {
			v.Prior = &prior
		}
	}
	// Resolve both messages under the same customer and current workspace
	// before sending any text to the UI.
	for _, item := range []*preferenceView{v, v.Prior} {
		if item == nil {
			continue
		}
		w.describeOrigin(item)
		if roomID, ok := strings.CutPrefix(item.Scope, "web:"); ok {
			item.Scope = "仅原网页会话"
			if room := w.chats.find(roomID); room == nil || room.Closed || (room.Expires != 0 && room.Expires <= now().Unix()) {
				item.Scope = "已结束的网页会话"
			}
		}
	}
}

// Undo is deliberately one level deep. Neither forgetting a preference
// nor an additional replacement can resurrect older private decisions.
func (w *Workspace) discardPrevious(p preference) {
	if p.ReplacedID == "" {
		return
	}
	for i, old := range w.preferences {
		if old.ID == p.ReplacedID && old.Status == "superseded" && old.CustomerID == p.CustomerID {
			w.preferences[i] = preference{ID: old.ID, CustomerID: old.CustomerID, MessageID: old.MessageID, Revision: old.Revision + 1, Status: "forgotten"}
			return
		}
	}
}

func (w *Workspace) supersedePreference(p preference) error {
	for i, old := range w.preferences {
		if old.ID != p.ID || old.CustomerID != p.CustomerID {
			continue
		}
		if old.Status != "confirmed" || old.MessageID == "" || old.Revision != p.Revision {
			return stale
		}
		w.discardPrevious(old)
		old.Status, old.ReplacedID = "superseded", ""
		old.Revision++
		w.preferences[i] = old
		return nil
	}
	return stale
}

func (w *Workspace) previousDecision(customer domain.Customer, v preferenceView) (int, preferenceView, bool) {
	if v.Status == "confirmed" && v.ReplacedID != "" && v.Scope != accountScope && w.preferenceMessage(customer.ID, v.MessageID) != nil {
		for i, p := range w.preferences {
			if p.ID != v.ReplacedID || p.Status != "superseded" || p.CustomerID != customer.ID || !p.activeOn(day(0)) ||
				preferenceKind(p.Label) != preferenceKind(v.Label) || p.Label == v.Label || w.preferenceMessage(customer.ID, p.MessageID) == nil {
				continue
			}
			if prior, ok := w.preferenceDetail(customer, p); ok && prior.Scope == v.Scope {
				return i, prior, true
			}
		}
	}
	return -1, preferenceView{}, false
}

func (w *Workspace) undoPreference(customer domain.Customer, target preferenceView, in preferenceCommand, who Member, r *RunRecord) error {
	index, prior, ok := w.previousDecision(customer, target)
	if !ok || !in.Confirm || in.SourceID != prior.MessageID || in.SourceRevision != prior.Revision {
		return stale
	}
	w.forgetPreference(target.ID)
	prior.Status = "confirmed"
	prior.Revision++
	prior.ActorID, prior.UpdatedBy, prior.UpdatedAt = who.ID, who.Name, now().Format(time.RFC3339)
	w.preferences[index] = prior.preference
	r.Action = "undo_replace"
	return nil
}
