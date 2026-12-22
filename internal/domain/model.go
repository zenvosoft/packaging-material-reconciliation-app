// Package domain holds the rules of packaging material reconciliation: what was
// issued to a packaging order, what went into packs, what was wasted, what came
// back, and whether the rest can be explained. It knows nothing about HTTP.
package domain

import (
	"math"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/audit"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/store"
)

// Units a material is counted in.
const (
	UnitPieces = "pcs"
	UnitMetres = "m"
	UnitKilos  = "kg"
)

// Lot states. Only a released lot can be issued.
const (
	LotQuarantine = "quarantine"
	LotReleased   = "released"
	LotBlocked    = "blocked"
)

// Packaging order states.
const (
	OrderPlanned   = "planned"
	OrderRunning   = "running"
	OrderEnded     = "ended" // packing is over, material is being counted
	OrderClosed    = "closed"
	OrderCancelled = "cancelled"
)

// Entry kinds of an order.
const (
	EntryIssue  = "issue"
	EntryReturn = "return"
	EntryWaste  = "waste"
)

// Kinds of list entries.
const (
	ListLine   = "line"
	ListReason = "reason"
)

// Line clearance stages.
const (
	StageStart = "start"
	StageEnd   = "end"
)

// Investigation states.
const (
	InvOpen     = "open"
	InvApproved = "approved"
	InvRejected = "rejected"
)

// Material is one packaging material. The limits come from the company's own
// procedure and are copied to an order when it is planned.
type Material struct {
	store.Meta
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	Unit     string  `json:"unit"`
	Printed  bool    `json:"printed"`   // printed material: coded remainders are never returned
	Grams    float64 `json:"grams"`     // weight of one unit, for counting by weight; 0 = not used
	Cost     float64 `json:"cost"`      // per unit
	Low      float64 `json:"low"`       // lowest accepted reconciliation in percent
	High     float64 `json:"high"`      // highest accepted reconciliation in percent
	StdWaste float64 `json:"std_waste"` // planned waste in percent of the use in good packs
	Active   bool    `json:"active"`
}

// Label is the code and name.
func (m Material) Label() string { return m.Code + " " + m.Name }

// Lot is one delivered lot of a material in the packaging store.
type Lot struct {
	store.Meta
	MaterialID int64     `json:"material_id"`
	Number     string    `json:"number"`
	Supplier   string    `json:"supplier"`
	Artwork    string    `json:"artwork"` // version printed on the material
	Expiry     time.Time `json:"expiry"`  // local date, usable until the end of it; zero = none
	Status     string    `json:"status"`
	StatusNote string    `json:"status_note"`
	Received   float64   `json:"received"`
	OnHand     float64   `json:"on_hand"`
}

// Expired reports whether the last usable day is over.
func (l Lot) Expired() bool { return !l.Expiry.IsZero() && l.Expiry.Before(Today()) }

// StatusText is the state in words.
func (l Lot) StatusText() string {
	switch {
	case l.Status == LotBlocked:
		return "Blocked"
	case l.Expired():
		return "Expired"
	case l.Status == LotQuarantine:
		return "Quarantine"
	}
	return "Released"
}

// StatusKind is the badge colour.
func (l Lot) StatusKind() string {
	switch l.StatusText() {
	case "Released":
		return "good"
	case "Quarantine":
		return "warn"
	}
	return "bad"
}

// Movement is one line of the lot ledger. The movements of a lot always add up
// to its quantity on hand.
type Movement struct {
	store.Meta
	LotID   int64   `json:"lot_id"`
	Kind    string  `json:"kind"`
	Qty     float64 `json:"qty"` // positive in, negative out
	Balance float64 `json:"balance"`
	OrderID int64   `json:"order_id"`
	Note    string  `json:"note"`
	By      string  `json:"by"`
}

// Product is a finished pack.
type Product struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Label is the code and name.
func (p Product) Label() string { return p.Code + " " + p.Name }

// Component says how much of a material goes into a pack: Qty units for every
// Per packs, for example 1 shipper for 24 packs.
type Component struct {
	store.Meta
	ProductID  int64   `json:"product_id"`
	MaterialID int64   `json:"material_id"`
	Qty        float64 `json:"qty"`
	Per        int64   `json:"per"`
}

// ListEntry is a packaging line or a waste reason.
type ListEntry struct {
	store.Meta
	Kind   string `json:"kind"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Order is one packaging run of one batch.
type Order struct {
	store.Meta
	Number      string    `json:"number"`
	ProductID   int64     `json:"product_id"`
	Batch       string    `json:"batch"`
	LineID      int64     `json:"line_id"`
	Planned     int64     `json:"planned"` // packs
	Due         time.Time `json:"due"`
	Status      string    `json:"status"`
	Good        int64     `json:"good"`     // packs delivered
	Samples     int64     `json:"samples"`  // complete packs taken as samples
	Rejected    int64     `json:"rejected"` // complete packs destroyed
	StartedAt   time.Time `json:"started_at"`
	EndedAt     time.Time `json:"ended_at"`
	ClosedAt    time.Time `json:"closed_at"`
	ClosedBy    string    `json:"closed_by"`
	Note        string    `json:"note"`
	CancelledBy string    `json:"cancelled_by"`
}

// Packs is the number of complete packs that used material.
func (o Order) Packs() int64 { return o.Good + o.Samples + o.Rejected }

// Yield is good packs / planned packs x 100.
func (o Order) Yield() float64 {
	if o.Planned == 0 {
		return 0
	}
	return float64(o.Good) / float64(o.Planned) * 100
}

// Open reports whether entries can still be made.
func (o Order) Open() bool {
	return o.Status == OrderPlanned || o.Status == OrderRunning || o.Status == OrderEnded
}

// StatusText is the state in words.
func (o Order) StatusText() string {
	switch o.Status {
	case OrderPlanned:
		return "Planned"
	case OrderRunning:
		return "Packing"
	case OrderEnded:
		return "To reconcile"
	case OrderClosed:
		return "Closed"
	}
	return "Cancelled"
}

// StatusKind is the badge colour.
func (o Order) StatusKind() string {
	switch o.Status {
	case OrderPlanned:
		return "info"
	case OrderRunning, OrderClosed:
		return "good"
	case OrderEnded:
		return "warn"
	}
	return "muted"
}

// OrderLine is a material of an order with the figures that applied when the
// order was planned, so that later changes of master data do not alter it.
type OrderLine struct {
	store.Meta
	OrderID    int64   `json:"order_id"`
	MaterialID int64   `json:"material_id"`
	Qty        float64 `json:"qty"`
	Per        int64   `json:"per"`
	Low        float64 `json:"low"`
	High       float64 `json:"high"`
	StdWaste   float64 `json:"std_waste"`
	Cost       float64 `json:"cost"`
}

// Entry is an issue to the line, a return to the store or counted waste.
type Entry struct {
	store.Meta
	OrderID     int64     `json:"order_id"`
	OrderLineID int64     `json:"order_line_id"`
	LotID       int64     `json:"lot_id"`
	Kind        string    `json:"kind"`
	Qty         float64   `json:"qty"`
	Coded       bool      `json:"coded"` // carries batch data already
	ReasonID    int64     `json:"reason_id"`
	Note        string    `json:"note"`
	Ref         string    `json:"ref"` // reference of the sending system, unique when set
	By          string    `json:"by"`
	VoidedAt    time.Time `json:"voided_at"`
	VoidedBy    string    `json:"voided_by"`
	VoidReason  string    `json:"void_reason"`
}

// Valid reports whether the entry counts.
func (e Entry) Valid() bool { return e.VoidedAt.IsZero() }

// KindText is the kind in words.
func (e Entry) KindText() string {
	switch e.Kind {
	case EntryIssue:
		return "Issued"
	case EntryReturn:
		return "Returned"
	}
	return "Wasted"
}

// Clearance is a line clearance: one person clears, another person checks.
type Clearance struct {
	store.Meta
	OrderID    int64     `json:"order_id"`
	Stage      string    `json:"stage"`
	Note       string    `json:"note"`
	DoneBy     string    `json:"done_by"`
	VerifiedBy string    `json:"verified_by"`
	VerifiedAt time.Time `json:"verified_at"`
}

// Verified reports whether the second person has signed.
func (c Clearance) Verified() bool { return c.VerifiedBy != "" }

// Investigation explains a reconciliation outside the limits.
type Investigation struct {
	store.Meta
	OrderID     int64     `json:"order_id"`
	OrderLineID int64     `json:"order_line_id"`
	Difference  float64   `json:"difference"` // the difference it explains
	Percent     float64   `json:"percent"`
	Cause       string    `json:"cause"`
	Text        string    `json:"text"`
	Action      string    `json:"action"`
	Status      string    `json:"status"`
	By          string    `json:"by"`
	ReviewedBy  string    `json:"reviewed_by"`
	ReviewedAt  time.Time `json:"reviewed_at"`
	ReviewNote  string    `json:"review_note"`
}

// StatusText is the state in words.
func (i Investigation) StatusText() string {
	switch i.Status {
	case InvOpen:
		return "Waiting for approval"
	case InvApproved:
		return "Approved"
	}
	return "Sent back"
}

// StatusKind is the badge colour.
func (i Investigation) StatusKind() string {
	switch i.Status {
	case InvOpen:
		return "warn"
	case InvApproved:
		return "good"
	}
	return "bad"
}

// Service holds the tables and applies the rules.
type Service struct {
	db    *store.DB
	audit *audit.Log

	materials      *store.Table[Material, *Material]
	lots           *store.Table[Lot, *Lot]
	movements      *store.Table[Movement, *Movement]
	products       *store.Table[Product, *Product]
	components     *store.Table[Component, *Component]
	lists          *store.Table[ListEntry, *ListEntry]
	orders         *store.Table[Order, *Order]
	orderLines     *store.Table[OrderLine, *OrderLine]
	entries        *store.Table[Entry, *Entry]
	clearances     *store.Table[Clearance, *Clearance]
	investigations *store.Table[Investigation, *Investigation]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, audit: log,
		materials:      store.NewTable[Material](db, "materials"),
		lots:           store.NewTable[Lot](db, "lots"),
		movements:      store.NewTable[Movement](db, "movements"),
		products:       store.NewTable[Product](db, "products"),
		components:     store.NewTable[Component](db, "components"),
		lists:          store.NewTable[ListEntry](db, "lists"),
		orders:         store.NewTable[Order](db, "orders"),
		orderLines:     store.NewTable[OrderLine](db, "order_lines"),
		entries:        store.NewTable[Entry](db, "entries"),
		clearances:     store.NewTable[Clearance](db, "clearances"),
		investigations: store.NewTable[Investigation](db, "investigations"),
	}
}

// Today is local midnight at the start of the current day.
func Today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

func has(text, q string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// round3 keeps quantities to three decimals: grams and millimetres.
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// round2 rounds money and percentages. The first step removes the tiny error of
// binary fractions, so that 2.925 always becomes 2.93.
func round2(v float64) float64 { return math.Round(math.Round(v*1e6)/1e4) / 100 }

// Amount prints a quantity with its unit.
func Amount(v float64, unit string) string {
	v = round3(v)
	if v == 0 {
		v = 0 // no "-0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64) + " " + unit
}
