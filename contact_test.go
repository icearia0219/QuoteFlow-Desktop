package main

import (
	"testing"
	"time"
)

func TestServerSendMarkerAndCustomerPreference(t *testing.T) {
	w := seed(true)
	q := bagQuote(t, &w)
	q.SentAt = "2025-01-02T13:20:00+08:00"
	q.AwaitCustomer = true
	q = mustChange(t, &w, "save", q)
	if q.SentAt != "" {
		t.Fatal("accepted client marker")
	}
	for _, action := range []string{"submit", "approve", "sent"} {
		q = mustChange(t, &w, action, q)
	}
	when, err := time.Parse(time.RFC3339, q.SentAt)
	if err != nil || time.Since(when) > time.Minute || q.FollowUp != "" || !q.AwaitCustomer {
		t.Fatal("ignored preference or invalid marker", q)
	}
	marker := q.SentAt
	q.SentAt = "1990-01-01T00:00:00Z"
	q.FollowUp = day(4)
	q.AwaitCustomer = false
	q = mustChange(t, &w, "followup", q)
	if q.SentAt != marker || q.AwaitCustomer || q.FollowUp != day(4) {
		t.Fatal("followup lost trusted data", q)
	}
	q = mustChange(t, &w, "save", q)
	if q.SentAt != "" || w.History[0].SentAt != marker {
		t.Fatal("send marker leaked between versions")
	}
}
