package main

import (
	"slices"
	"time"
)

// Resolve from the current workspace on each read. Never infer a citation from
// matching words, a similar customer name, or the most recent conversation.
type preferenceOrigin struct {
	ID      string `json:"id"`
	Room    string `json:"room,omitempty"`
	Channel string `json:"channel"`
	At      string `json:"at"`
}

func (w *Workspace) preferenceMessage(customer, key string) *inboxMessage {
	if key == "" {
		return nil
	}
	m := w.inboxByID(key)
	if m == nil || m.CustomerID != customer || (m.Status != "open" && m.Status != "replied") || m.Text == "" {
		return nil
	}
	if m.Channel == wechatLabChannel && !w.Demo {
		return nil
	}
	if m.Channel == "web" {
		room := w.chats.find(m.RoomID)
		if room == nil || room.CustomerID != customer || !slices.ContainsFunc(room.Lines, func(line chatLine) bool { return !line.Reply && line.MessageID == m.ID }) {
			return nil
		}
	}
	return m
}

func (w *Workspace) describeOrigin(v *preferenceView) {
	key := v.MessageID
	if key == "" {
		key = v.LinkID
	}
	if key == "" {
		return
	}
	v.Source = ""
	m := w.preferenceMessage(v.CustomerID, key)
	if m == nil {
		return
	}
	v.Source = m.Text
	v.Origin = &preferenceOrigin{ID: m.ID, Room: m.conversationID(), Channel: m.Channel, At: m.CreatedAt}
}

func (w *Workspace) changePreferenceSource(p preference, in preferenceCommand, who Member, r *RunRecord) error {
	if !in.Confirm || p.MessageID != "" || p.Status != "confirmed" {
		return stale
	}
	idx := slices.IndexFunc(w.preferences, func(item preference) bool { return item.CustomerID == p.CustomerID && item.ID == p.ID })
	if idx < 0 {
		return stale
	}
	switch in.Action {
	case "link_source":
		m := w.preferenceMessage(p.CustomerID, in.SourceID)
		if m == nil || p.LinkID != "" || in.SourceRevision != m.Revision {
			return stale
		}
		p.LinkID = m.ID
		p.LinkedBy = who.Name
		p.LinkedAt = now().Format(time.RFC3339)
		r.MessageID, r.ParentTraceID = m.ID, m.TraceID
	case "unlink_source":
		if p.LinkID == "" || in.SourceID != p.LinkID {
			return stale
		}
		if m := w.preferenceMessage(p.CustomerID, p.LinkID); m != nil {
			r.MessageID, r.ParentTraceID = m.ID, m.TraceID
		}
		p.LinkID, p.LinkedBy, p.LinkedAt = "", "", ""
	default:
		return stale
	}
	p.LinkRevision++
	w.preferences[idx] = p
	r.Action = in.Action
	return nil
}
