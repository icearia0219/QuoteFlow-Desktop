package domain

import "time"

// Prices and totals are integer fen. Dates are local YYYY-MM-DD.
type Tier struct {
	Min   int   `json:"min"`
	Price int64 `json:"price"`
}
type Product struct {
	ID       string   `json:"id"`
	SKU      string   `json:"sku"`
	Name     string   `json:"name"`
	Unit     string   `json:"unit"`
	Aliases  []string `json:"aliases"`
	Tiers    []Tier   `json:"tiers"`
	Stock    int      `json:"stock"`
	Reserved int      `json:"reserved,omitempty"`
	LeadDays int      `json:"leadDays"`
}

// Available excludes units promised to pending orders. Stock remains the
// physical on-hand count until shipment is confirmed.
func (p Product) Available() int { return p.Stock - p.Reserved }

// Order owns a copy of the agreed lines. Money is always integer fen.
// Deposit zero requires full payment before shipment.
type Order struct {
	WaitForCustomer bool      `json:"waitForCustomer,omitempty"`
	ContactAfter    string    `json:"contactAfter,omitempty"`
	ID              string    `json:"id"`
	QuoteID         string    `json:"quoteId"`
	QuoteVersion    int       `json:"quoteVersion"`
	CustomerID      string    `json:"customerId"`
	ClientName      string    `json:"clientName"`
	Title           string    `json:"title"`
	Items           []Item    `json:"items"`
	Delivery        string    `json:"delivery"`
	Total           int64     `json:"total"`
	Deposit         int64     `json:"deposit"`
	Paid            int64     `json:"paid"`
	Status          string    `json:"status"` // reserved, shipped, completed, cancelled
	Revision        int       `json:"revision"`
	CreatedAt       string    `json:"createdAt"`
	CreatedBy       string    `json:"createdBy"`
	CreatorName     string    `json:"creatorName"`
	CreateTraceID   string    `json:"createTraceId"`
	ShippedAt       string    `json:"shippedAt,omitempty"`
	ShippedBy       string    `json:"shippedBy,omitempty"`
	ShipperName     string    `json:"shipperName,omitempty"`
	ShipTraceID     string    `json:"shipTraceId,omitempty"`
	Tracking        string    `json:"tracking,omitempty"`
	CancelledAt     string    `json:"cancelledAt,omitempty"`
	CancelledBy     string    `json:"cancelledBy,omitempty"`
	CancellerName   string    `json:"cancellerName,omitempty"`
	CancelTraceID   string    `json:"cancelTraceId,omitempty"`
	Receipts        []Receipt `json:"receipts"`
	TraceID         string    `json:"traceId"` // most recent committed order operation
}

type Receipt struct {
	Amount    int64  `json:"amount"`
	Reference string `json:"reference"`
	At        string `json:"at"`
	ActorID   string `json:"actorId"`
	ActorName string `json:"actorName"`
	TraceID   string `json:"traceId"`
}

type Customer struct {
	Email    string            `json:"email,omitempty"`
	Contacts []CustomerContact `json:"contacts,omitempty"`
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Contact  string            `json:"contact"`
	Phone    string            `json:"phone"`
	Note     string            `json:"note"`
}
type Item struct {
	ProductID string `json:"productId"`
	SKU       string `json:"sku"`
	Name      string `json:"name"`
	Unit      string `json:"unit"`
	Qty       int    `json:"qty"`
	Price     int64  `json:"price"`    // proposed unit price, including any customer request
	Standard  int64  `json:"standard"` // tier price
	Evidence  string `json:"evidence"`
}
type Quote struct {
	AuthorID      string   `json:"authorId,omitempty"`
	AuthorName    string   `json:"authorName,omitempty"`
	SubmittedBy   string   `json:"submittedBy,omitempty"`
	SubmitterName string   `json:"submitterName,omitempty"`
	ReviewedBy    string   `json:"reviewedBy,omitempty"`
	ReviewerName  string   `json:"reviewerName,omitempty"`
	Issuer        string   `json:"issuer"`
	Terms         string   `json:"terms"`
	ClientName    string   `json:"clientName"`
	ClientContact string   `json:"clientContact"`
	ID            string   `json:"id"`
	CustomerID    string   `json:"customerId"`
	Version       int      `json:"version"`
	Title         string   `json:"title"`
	Status        string   `json:"status"` // draft pending approved sent won lost
	Date          string   `json:"date"`
	Delivery      string   `json:"delivery"`
	FollowUp      string   `json:"followUp"`
	AwaitCustomer bool     `json:"awaitCustomer,omitempty"`
	SentAt        string   `json:"sentAt,omitempty"`
	Note          string   `json:"note"`
	Items         []Item   `json:"items"`
	Total         int64    `json:"total"`
	Questions     []string `json:"questions"`
	Warnings      []string `json:"warnings"`
	Revision      int      `json:"revision"` // optimistic locking token
}
type Step struct {
	Tool   string `json:"tool"`
	Detail string `json:"detail"`
}
type Request struct {
	Now      time.Time
	Customer Customer
	Current  *Quote
	History  []Quote
	Versions []Quote // archived snapshots from the same customer
	Products []Product
	Message  string
}

// PriceLookup is internal evidence for the seller. Prices are in fen.
type PriceSource struct {
	Basis   string `json:"basis"`
	ID      string `json:"id"`
	Version int    `json:"version"`
	Date    string `json:"date"`
	Status  string `json:"status"`
	Price   int64  `json:"price"`
}
type PriceLookup struct {
	SKU     string        `json:"sku"`
	Name    string        `json:"name"`
	Unit    string        `json:"unit"`
	Date    string        `json:"date"`
	Status  string        `json:"status"`
	Price   int64         `json:"price"`
	Sources []PriceSource `json:"sources"`
}
type OptionComparison struct {
	Options  []Quote `json:"options"`
	Reply    string  `json:"reply"`
	Question string  `json:"question,omitempty"`
}
type Result struct {
	Comparison   *OptionComparison `json:"comparison,omitempty"`
	MessageID    string            `json:"messageId,omitempty"`
	TraceID      string            `json:"traceId,omitempty"`
	PriceLookups []PriceLookup     `json:"priceLookups,omitempty"`
	Mode         string            `json:"mode"`   // new update simulate followup
	Engine       string            `json:"engine"` // local or model
	Draft        Quote             `json:"draft"`
	Trace        []Step            `json:"trace"`
	Reply        string            `json:"reply"`
}
