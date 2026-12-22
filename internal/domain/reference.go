package domain

import "time"

// ReferenceDay uses the server's send marker. The printed quote date can
// precede it. Legacy records have only the printed date. Never let a future
// marker, or one that could not be parsed, substitute a price on review.
func (q Quote) ReferenceDay(asOf time.Time) (day, basis string) {
	if q.SentAt == "" {
		return q.Date, "quote"
	}
	sent, err := time.Parse(time.RFC3339, q.SentAt)
	if err != nil || sent.After(asOf) {
		return "", ""
	}
	return sent.In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly), "sent"
}
