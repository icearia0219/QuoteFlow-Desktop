package main

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"quoteflow/internal/domain"
)

// Store the head seen on arrival, so a revision during the debounce window
// cannot silently move a customer's edit to the next version of the quote.
type quoteBinding struct {
	ID       string
	Version  int
	Revision int
}

var (
	quoteMarker       = regexp.MustCompile(`(?i)\bQT\s*[-－–—]`)
	quoteNumber       = regexp.MustCompile(`(?i)\bQT\s*[-－–—]\s*([0-9]+)\b(?:[\s·（(]*(?:V|版本|第)\s*([0-9]+)\b版?[）)]?)?`)
	onlyReference     = regexp.MustCompile(`^(?:是|指的是|就是|这份|报价单?|单号|编号|的|这一单|这单|这份单|[\s，。！,:：#（）()])*$`)
	malformedSuffix   = regexp.MustCompile(`(?i)^(?:[-_/][0-9a-z]|\.[0-9]|[\s·（(]*(?:V|版本|第[^，。！？]{1,8}版))`)
	priceQuestion     = regexp.MustCompile("多少钱|多少一|怎么卖|什么价|价格多少|报价多少|呢[？?。!！]?$")
	specifiedQuantity = regexp.MustCompile(`[0-9０-９零〇一二两三四五六七八九十百千万]+\s*(?:个|件|只|套|张|箱|包|台|份|盒|册)`)
)

// A raw reference is only a hint. Resolve it against the live workspace,
// never the archive or an unscoped history search. Give the same result for
// a missing, ambiguous, closed, converted or different customer's quote.
func (w *Workspace) bindReference(m *inboxMessage, at time.Time) *quoteBinding {
	matches := quoteNumber.FindAllStringSubmatchIndex(m.Text, -1)
	if len(matches) == 0 || len(matches) != len(quoteMarker.FindAllStringIndex(m.Text, -1)) {
		return nil
	}
	var binding *quoteBinding
	for _, match := range matches {
		key := "QT-" + m.Text[match[2]:match[3]]
		if malformedSuffix.MatchString(m.Text[match[1]:]) || binding != nil && binding.ID != key {
			return nil
		}
		if binding == nil {
			_, q := w.quote(key)
			// The customer may know V1 while the team is preparing V2. Never
			// reuse an unsent revision, even if its quote number is correct.
			sentDay, _ := q.ReferenceDay(at)
			if q.ID == "" || q.CustomerID != m.CustomerID || q.Status != "sent" || sentDay == "" || q.Date > at.In(zone).Format(ymd) || w.orderForQuote(q.ID) != nil {
				return nil
			}
			binding = &quoteBinding{ID: q.ID, Version: q.Version, Revision: q.Revision}
		}
		if match[4] >= 0 && m.Text[match[4]:match[5]] != strconv.Itoa(binding.Version) {
			return nil
		}
	}
	return binding
}

func withoutReference(s string) string {
	return strings.TrimSpace(quoteNumber.ReplaceAllString(s, " "))
}

func isReferenceOnly(s string) bool {
	return quoteMarker.MatchString(s) && onlyReference.MatchString(withoutReference(s))
}

// A separate price question mentioning another product must not inherit the
// previous item's loose quantity while the first suggestion is still pending.
func (w *Workspace) separatePriceQuestion(c *conversation, text string) bool {
	if !priceQuestion.MatchString(text) || compareReply.MatchString(text) || specifiedQuantity.MatchString(text) {
		return false
	}
	var previous strings.Builder
	for _, id := range c.Sources {
		if m := w.inboxByID(id); m != nil {
			previous.WriteString(m.Text + "\n")
		}
	}
	before := previous.String()
	oldProduct, newProduct := false, false
	for _, p := range w.Products {
		left, right := mentionsProduct(before, p), mentionsProduct(text, p)
		if left && right {
			return false
		}
		oldProduct = oldProduct || left
		newProduct = newProduct || right
	}
	return oldProduct && newProduct
}

func mentionsProduct(text string, p domain.Product) bool {
	if strings.Contains(text, "礼盒") && strings.Contains(p.Name, "礼品盒") {
		return true
	}
	for _, term := range append([]string{p.Name, p.SKU}, p.Aliases...) {
		if term != "" && strings.Contains(text, term) {
			return true
		}
	}
	return false
}
