package domain

import (
	"fmt"
	"math"
	"sort"
	"time"

	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/audit"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/fault"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/store"
)

// OrderRow is an order with the names a list shows.
type OrderRow struct {
	Order
	Product Product
	Line    ListEntry
	Outside int // materials outside the limits without an approved explanation
	Waiting int // explanations waiting for approval
}

func (s *Service) orderRow(tx *store.Tx, o Order) (OrderRow, []Balance, error) {
	r := OrderRow{Order: o}
	var err error
	if r.Product, err = s.products.Get(tx, o.ProductID); err != nil {
		return r, nil, err
	}
	if r.Line, err = s.lists.Get(tx, o.LineID); err != nil {
		return r, nil, err
	}
	b, err := s.balances(tx, o)
	for _, x := range b {
		if x.Result == ResultOutside {
			r.Outside++
		}
		if o.Open() && x.Investigation.Status == InvOpen {
			r.Waiting++
		}
	}
	return r, b, err
}

// Orders searches the orders, newest first.
func (s *Service) Orders(q, status string) ([]OrderRow, error) {
	var out []OrderRow
	err := s.db.View(func(tx *store.Tx) error {
		list := s.orders.List(tx, func(o Order) bool { return status == "" || o.Status == status })
		for i := len(list) - 1; i >= 0; i-- {
			r, _, err := s.orderRow(tx, list[i])
			if err != nil {
				return err
			}
			if has(r.Number+" "+r.Batch+" "+r.Product.Label()+" "+r.Line.Name, q) {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}

// EntryRow is an entry with its names.
type EntryRow struct {
	Entry
	Material Material
	Lot      Lot
	Reason   ListEntry
}

// QtyText is the quantity with its unit.
func (e EntryRow) QtyText() string { return Amount(e.Qty, e.Material.Unit) }

// InvRow is an investigation with its material.
type InvRow struct {
	Investigation
	Material Material
}

// DifferenceText is the explained difference with its unit.
func (r InvRow) DifferenceText() string { return Amount(r.Difference, r.Material.Unit) }

// OrderView is everything on an order's page.
type OrderView struct {
	OrderRow
	Balances       []Balance
	Entries        []EntryRow // newest first
	Start, End     Clearance  // the latest of each stage, ID 0 if there is none
	Investigations []InvRow
	Lots           []LotRow // lots that can be issued to this order
	Used           []LotRow // lots already issued
	History        []audit.Entry
}

// OverCost is the cost of consumption above standard for the whole order.
func (v OrderView) OverCost() float64 {
	t := 0.0
	for _, b := range v.Balances {
		t += b.OverCost()
	}
	return round2(t)
}

// ToExplain lists the materials that need an explanation.
func (v OrderView) ToExplain() []Balance {
	var out []Balance
	for _, b := range v.Balances {
		if b.Result == ResultOutside {
			out = append(out, b)
		}
	}
	return out
}

// Ready reports whether nothing stands in the way of closing.
func (v OrderView) Ready() bool {
	return v.Status == OrderEnded && v.Outside == 0 && v.End.Verified()
}

func (s *Service) latestClearance(tx *store.Tx, orderID int64, stage string) Clearance {
	list := s.clearances.List(tx, func(c Clearance) bool { return c.OrderID == orderID && c.Stage == stage })
	if len(list) == 0 {
		return Clearance{}
	}
	return list[len(list)-1]
}

// OrderByNumber finds the ID of an order.
func (s *Service) OrderByNumber(number string) (int64, error) {
	var id int64
	err := s.db.View(func(tx *store.Tx) error {
		o, ok := s.orders.First(tx, func(o Order) bool { return o.Number == code(number) })
		if !ok {
			return store.ErrNotFound
		}
		id = o.ID
		return nil
	})
	return id, err
}

// OrderByID returns an order with its reconciliation.
func (s *Service) OrderByID(id int64) (OrderView, error) {
	var v OrderView
	err := s.db.View(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if v.OrderRow, v.Balances, err = s.orderRow(tx, o); err != nil {
			return err
		}
		needs, material := map[int64]bool{}, map[int64]Material{}
		for _, b := range v.Balances {
			needs[b.MaterialID] = true
			material[b.OrderLine.ID] = b.Material
		}
		used := map[int64]bool{}
		list := s.entries.List(tx, func(e Entry) bool { return e.OrderID == id })
		for i := len(list) - 1; i >= 0; i-- {
			e := EntryRow{Entry: list[i], Material: material[list[i].OrderLineID]}
			if e.Lot, err = s.lots.Get(tx, e.LotID); err != nil {
				return err
			}
			if e.ReasonID != 0 {
				if e.Reason, err = s.lists.Get(tx, e.ReasonID); err != nil {
					return err
				}
			}
			if e.Kind == EntryIssue && e.Valid() && !used[e.LotID] {
				used[e.LotID] = true
				v.Used = append(v.Used, LotRow{Lot: e.Lot, Material: e.Material})
			}
			v.Entries = append(v.Entries, e)
		}
		for _, l := range s.lots.List(tx, func(l Lot) bool {
			return needs[l.MaterialID] && l.Status == LotReleased && !l.Expired() && l.OnHand > 0
		}) {
			m, err := s.materials.Get(tx, l.MaterialID)
			if err != nil {
				return err
			}
			v.Lots = append(v.Lots, LotRow{Lot: l, Material: m})
		}
		sortLots(v.Lots)
		sortLots(v.Used)
		v.Start, v.End = s.latestClearance(tx, id, StageStart), s.latestClearance(tx, id, StageEnd)
		for _, x := range s.investigations.List(tx, func(x Investigation) bool { return x.OrderID == id }) {
			v.Investigations = append(v.Investigations, InvRow{Investigation: x, Material: material[x.OrderLineID]})
		}
		v.History = s.audit.For(tx, "order", id)
		return nil
	})
	return v, err
}

// copyStructure gives an order its own copy of the pack structure.
func (s *Service) copyStructure(tx *store.Tx, o Order) error {
	for _, l := range s.orderLines.List(tx, func(l OrderLine) bool { return l.OrderID == o.ID }) {
		if err := s.orderLines.Delete(tx, l.ID); err != nil {
			return err
		}
	}
	parts := s.components.List(tx, func(c Component) bool { return c.ProductID == o.ProductID })
	if len(parts) == 0 {
		return fault.Invalid("product_id", "This product has no materials yet. Add its pack structure first.")
	}
	for _, c := range parts {
		m, err := s.materials.Get(tx, c.MaterialID)
		if err != nil {
			return err
		}
		if err := s.orderLines.Insert(tx, &OrderLine{
			OrderID: o.ID, MaterialID: m.ID, Qty: c.Qty, Per: c.Per, Low: m.Low, High: m.High, StdWaste: m.StdWaste, Cost: m.Cost,
		}); err != nil {
			return err
		}
	}
	return nil
}

// SaveOrder plans an order (id 0) or changes a planned one. The pack structure
// is copied again as long as nothing has been issued.
func (s *Service) SaveOrder(actor string, id int64, in Order) (int64, error) {
	in.Number, in.Batch = code(in.Number), code(in.Batch)
	if in.Planned < 1 {
		return 0, fault.Invalid("planned", "Plan at least one pack.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.orders.First(tx, func(o Order) bool { return o.Number == in.Number && o.ID != id }); dup {
			return fault.Invalid("number", "Order %s exists already.", in.Number)
		}
		p, err := s.products.Get(tx, in.ProductID)
		if err != nil || !p.Active {
			return fault.Invalid("product_id", "Choose a product that is in use.")
		}
		line, err := s.lists.Get(tx, in.LineID)
		if err != nil || line.Kind != ListLine || !line.Active {
			return fault.Invalid("line_id", "Choose a packaging line that is in use.")
		}
		detail := fmt.Sprintf("%s, batch %s, %d packs on %s", p.Code, in.Batch, in.Planned, line.Code)
		if id == 0 {
			in.Status = OrderPlanned
			if err := s.orders.Insert(tx, &in); err != nil {
				return err
			}
			if err := s.copyStructure(tx, in); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "planned", "order", in.ID, detail)
		}
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if o.Status != OrderPlanned {
			return fault.Invalid("", "Only a planned order can be changed.")
		}
		if _, issued := s.entries.First(tx, func(e Entry) bool { return e.OrderID == id }); issued {
			if o.ProductID != in.ProductID {
				return fault.Invalid("product_id", "Material was already issued for this product. Cancel the order and plan a new one.")
			}
		} else {
			o.ProductID = in.ProductID
			if err := s.copyStructure(tx, o); err != nil {
				return err
			}
		}
		o.Number, o.Batch, o.LineID, o.Planned, o.Due, o.Note = in.Number, in.Batch, in.LineID, in.Planned, in.Due, in.Note
		in.ID = id
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "order", id, detail)
	})
	return in.ID, err
}

// Clear records the first signature of a line clearance.
func (s *Service) Clear(actor string, id int64, stage, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if (stage == StageStart && o.Status != OrderPlanned) || (stage == StageEnd && o.Status != OrderEnded) {
			return fault.Invalid("", "The line is cleared before packing starts and again after it ended.")
		}
		if c := s.latestClearance(tx, id, stage); c.ID != 0 && c.DoneBy != "" {
			return fault.Invalid("", "This clearance was signed by %s already.", c.DoneBy)
		}
		c := Clearance{OrderID: id, Stage: stage, Note: note, DoneBy: actor}
		if err := s.clearances.Insert(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "cleared the line at the "+stage+" of", "order", id, note)
	})
}

// Verify adds the second signature, or sends the clearance back.
func (s *Service) Verify(actor string, id int64, stage string, ok bool, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		c := s.latestClearance(tx, id, stage)
		if c.ID == 0 || c.DoneBy == "" || c.Verified() || !o.Open() {
			return fault.Invalid("", "There is no line clearance to check.")
		}
		if c.DoneBy == actor {
			return fault.Invalid("", "The person who cleared the line cannot check it as well.")
		}
		if !ok {
			if note == "" {
				return fault.Invalid("note", "Say what is still on the line.")
			}
			if err := s.clearances.Insert(tx, &Clearance{OrderID: id, Stage: stage, Note: "Sent back by " + actor + ": " + note}); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "refused the clearance of", "order", id, note)
		}
		c.VerifiedBy, c.VerifiedAt = actor, time.Now().UTC()
		if err := s.clearances.Update(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "checked the clearance of", "order", id, stage)
	})
}

// Start begins packing.
func (s *Service) Start(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if o.Status != OrderPlanned {
			return fault.Invalid("", "Only a planned order can be started.")
		}
		if !s.latestClearance(tx, id, StageStart).Verified() {
			return fault.Invalid("", "The line clearance has not been signed by two people yet.")
		}
		if busy, ok := s.orders.First(tx, func(x Order) bool { return x.LineID == o.LineID && x.Status == OrderRunning }); ok {
			return fault.Invalid("", "Order %s is still running on this line.", busy.Number)
		}
		b, err := s.balances(tx, o)
		if err != nil {
			return err
		}
		for _, x := range b {
			if x.Issued == 0 {
				return fault.Invalid("", "Nothing of %s has been issued yet.", x.Material.Label())
			}
		}
		o.Status, o.StartedAt = OrderRunning, time.Now().UTC()
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "started", "order", id, "")
	})
}

// End records the pack counts and opens the reconciliation. It is also used to
// correct the counts before the order is closed.
func (s *Service) End(actor string, id, good, samples, rejected int64, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		verb := "ended"
		switch o.Status {
		case OrderRunning:
			o.EndedAt = time.Now().UTC()
		case OrderEnded:
			verb = "corrected the pack counts of"
			if note == "" {
				return fault.Invalid("note", "Give the reason for the correction.")
			}
		default:
			return fault.Invalid("", "Pack counts are entered while the order runs or is being reconciled.")
		}
		before := fmt.Sprintf("%d good, %d samples, %d destroyed", o.Good, o.Samples, o.Rejected)
		o.Good, o.Samples, o.Rejected, o.Status = good, samples, rejected, OrderEnded
		if o.Packs() == 0 && note == "" {
			return fault.Invalid("note", "No packs at all? Give the reason.")
		}
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		detail := fmt.Sprintf("%d good, %d samples, %d destroyed", good, samples, rejected)
		if verb != "ended" {
			detail = before + " to " + detail
		}
		return s.audit.Add(tx, actor, verb, "order", id, joinNote(detail, note))
	})
}

func joinNote(detail, note string) string {
	if note == "" {
		return detail
	}
	return detail + ": " + note
}

// EntryInput is an issue, return or waste to book. Either Qty is given, or
// Gross and Tare in kilograms.
type EntryInput struct {
	Kind        string
	LotID       int64
	Qty         float64
	Gross, Tare float64
	Coded       bool
	ReasonID    int64
	Note, Ref   string
}

// byWeight turns a net weight into units: (gross - tare) x 1000 / grams per unit.
func byWeight(gross, tare float64, m Material) (float64, error) {
	net := gross - tare
	if net <= 0 {
		return 0, fault.Invalid("gross", "The gross weight must be above the tare weight.")
	}
	if m.Unit == UnitKilos {
		return round3(net), nil
	}
	if m.Grams <= 0 {
		return 0, fault.Invalid("gross", "%s has no weight per unit. Count it, or enter the weight at the material.", m.Code)
	}
	q := net * 1000 / m.Grams
	if m.Unit == UnitPieces {
		return math.Round(q), nil
	}
	return round3(q), nil
}

// lotBalance is what an order has of a lot: issued and not wasted or returned.
func (s *Service) lotBalance(tx *store.Tx, orderID, lotID int64) float64 {
	t := 0.0
	for _, e := range s.entries.List(tx, func(e Entry) bool { return e.OrderID == orderID && e.LotID == lotID && e.Valid() }) {
		if e.Kind == EntryIssue {
			t += e.Qty
		} else {
			t -= e.Qty
		}
	}
	return round3(t)
}

// Book adds an entry to an order. The second result is true when the reference
// was booked before, in which case nothing changes.
func (s *Service) Book(actor string, orderID int64, in EntryInput) (int64, bool, error) {
	var id int64
	repeated := false
	err := s.db.Update(func(tx *store.Tx) error {
		if in.Ref != "" {
			if old, ok := s.entries.First(tx, func(e Entry) bool { return e.Ref == in.Ref }); ok {
				if old.OrderID != orderID || old.Kind != in.Kind || old.LotID != in.LotID {
					return fault.Invalid("ref", "The reference %s belongs to another entry.", in.Ref)
				}
				id, repeated = old.ID, true
				return nil
			}
		}
		o, err := s.orders.Get(tx, orderID)
		if err != nil {
			return err
		}
		if !o.Open() {
			return fault.Invalid("", "Order %s is %s. Nothing more can be booked.", o.Number, lower(o.StatusText()))
		}
		lot, err := s.lots.Get(tx, in.LotID)
		if err != nil {
			return fault.Invalid("lot_id", "Choose a lot.")
		}
		line, ok := s.orderLines.First(tx, func(l OrderLine) bool { return l.OrderID == orderID && l.MaterialID == lot.MaterialID })
		if !ok {
			return fault.Invalid("lot_id", "The material of lot %s does not belong to this order. Do not take it to the line.", lot.Number)
		}
		m, err := s.materials.Get(tx, lot.MaterialID)
		if err != nil {
			return err
		}
		if in.Gross != 0 || in.Tare != 0 {
			if in.Qty != 0 {
				return fault.Invalid("qty", "Enter the quantity or the weights, not both.")
			}
			if in.Qty, err = byWeight(in.Gross, in.Tare, m); err != nil {
				return err
			}
			in.Note = joinNote(fmt.Sprintf("weighed %g - %g kg", in.Gross, in.Tare), in.Note)
		}
		in.Qty = round3(in.Qty)
		if err := checkQty("qty", in.Qty, m.Unit); err != nil {
			return err
		}
		e := Entry{OrderID: orderID, OrderLineID: line.ID, LotID: lot.ID, Kind: in.Kind, Qty: in.Qty, Note: in.Note, Ref: in.Ref, By: actor}
		change := 0.0
		switch in.Kind {
		case EntryIssue:
			if lot.Status != LotReleased || lot.Expired() {
				return fault.Invalid("lot_id", "Lot %s cannot be issued. Its state is: %s.", lot.Number, lower(lot.StatusText()))
			}
			change = -in.Qty
		case EntryWaste, EntryReturn:
			if o.Status == OrderPlanned && in.Kind == EntryWaste {
				return fault.Invalid("", "The order has not started yet. Return material that is damaged before the start, and count the stock.")
			}
			if left := s.lotBalance(tx, orderID, lot.ID); in.Qty > left {
				return fault.Invalid("qty", "Only %s of lot %s is open on this order.", Amount(left, m.Unit), lot.Number)
			}
			if in.Kind == EntryWaste {
				reason, err := s.lists.Get(tx, in.ReasonID)
				if err != nil || reason.Kind != ListReason || !reason.Active {
					return fault.Invalid("reason_id", "Choose a waste reason.")
				}
				e.ReasonID, e.Coded = reason.ID, in.Coded
				break
			}
			if in.Coded {
				return fault.Invalid("coded", "Material that carries batch data must not go back into stock. Destroy it and book it as waste.")
			}
			change = in.Qty
		default:
			return fault.Invalid("kind", "Choose issue, return or waste.")
		}
		if err := s.entries.Insert(tx, &e); err != nil {
			return err
		}
		id = e.ID
		if change != 0 {
			if err := s.move(tx, &lot, Movement{Kind: in.Kind, Qty: change, OrderID: orderID, Note: in.Note, By: actor}); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, lower(e.KindText()), "order", orderID, fmt.Sprintf("%s lot %s, %s", m.Code, lot.Number, Amount(in.Qty, m.Unit)))
	})
	return id, repeated, err
}

func lower(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]|0x20) + s[1:]
}

// Void takes an entry back. It stays visible with the reason.
func (s *Service) Void(actor string, orderID, entryID int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, orderID)
		if err != nil {
			return err
		}
		e, err := s.entries.Get(tx, entryID)
		if err != nil {
			return err
		}
		if e.OrderID != orderID {
			return store.ErrNotFound
		}
		if !o.Open() {
			return fault.Invalid("", "The order is finished. Entries can no longer be taken back.")
		}
		if !e.Valid() {
			return fault.Invalid("", "This entry was taken back already.")
		}
		lot, err := s.lots.Get(tx, e.LotID)
		if err != nil {
			return err
		}
		change := 0.0
		switch e.Kind {
		case EntryIssue:
			if s.lotBalance(tx, orderID, e.LotID) < e.Qty {
				return fault.Invalid("", "Part of this issue was wasted or returned already. Take those entries back first.")
			}
			change = e.Qty
		case EntryReturn:
			change = -e.Qty
		}
		if change != 0 {
			if err := s.move(tx, &lot, Movement{Kind: "correction", Qty: change, OrderID: orderID, Note: reason, By: actor}); err != nil {
				return err
			}
		}
		e.VoidedAt, e.VoidedBy, e.VoidReason = time.Now().UTC(), actor, reason
		if err := s.entries.Update(tx, &e); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "took back an entry of", "order", orderID, fmt.Sprintf("%s %g of lot %s: %s", lower(e.KindText()), e.Qty, lot.Number, reason))
	})
}

// Explain records an investigation of a material outside its limits.
func (s *Service) Explain(actor string, orderID int64, in Investigation) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, orderID)
		if err != nil {
			return err
		}
		if o.Status != OrderEnded {
			return fault.Invalid("", "Differences are explained after packing has ended and before the order is closed.")
		}
		b, err := s.balances(tx, o)
		if err != nil {
			return err
		}
		for _, x := range b {
			if x.OrderLine.ID != in.OrderLineID {
				continue
			}
			if x.Result != ResultOutside {
				return fault.Invalid("order_line_id", "%s does not need an explanation.", x.Material.Code)
			}
			if x.Investigation.Status == InvOpen && x.Investigation.Difference == x.Difference() {
				return fault.Invalid("order_line_id", "An explanation for %s is waiting for approval already.", x.Material.Code)
			}
			in.OrderID, in.Difference, in.Percent, in.Status, in.By = orderID, x.Difference(), x.Percent(), InvOpen, actor
			if err := s.investigations.Insert(tx, &in); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "explained a difference of", "order", orderID, x.Material.Code+" "+x.Text(in.Difference)+": "+in.Text)
		}
		return fault.Invalid("order_line_id", "Choose a material.")
	})
}

// Review approves an explanation or sends it back.
func (s *Service) Review(actor string, orderID, invID int64, approve bool, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.investigations.Get(tx, invID)
		if err != nil {
			return err
		}
		if v.OrderID != orderID {
			return store.ErrNotFound
		}
		o, err := s.orders.Get(tx, orderID)
		if err != nil {
			return err
		}
		if v.Status != InvOpen || o.Status != OrderEnded {
			return fault.Invalid("", "This explanation was reviewed already.")
		}
		if v.By == actor {
			return fault.Invalid("", "You wrote this explanation. Another person has to approve it.")
		}
		verb := "sent back an explanation of"
		v.Status = InvRejected
		if approve {
			b, err := s.balances(tx, o)
			if err != nil {
				return err
			}
			for _, x := range b {
				if x.OrderLine.ID == v.OrderLineID && (x.Difference() != v.Difference || x.Investigation.ID != v.ID) {
					return fault.Invalid("", "The figures of %s changed after this was written. A new explanation is needed.", x.Material.Code)
				}
			}
			v.Status, verb = InvApproved, "approved an explanation of"
		} else if note == "" {
			return fault.Invalid("note", "Say what is missing in the explanation.")
		}
		v.ReviewedBy, v.ReviewedAt, v.ReviewNote = actor, time.Now().UTC(), note
		if err := s.investigations.Update(tx, &v); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, verb, "order", orderID, note)
	})
}

// Close finishes the reconciliation.
func (s *Service) Close(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if o.Status != OrderEnded {
			return fault.Invalid("", "Only an order that is being reconciled can be closed.")
		}
		if !s.latestClearance(tx, id, StageEnd).Verified() {
			return fault.Invalid("", "The final line clearance has not been signed by two people yet.")
		}
		b, err := s.balances(tx, o)
		if err != nil {
			return err
		}
		for _, x := range b {
			if x.Result == ResultOutside {
				return fault.Invalid("", "%s is outside its limits (%s) and has no approved explanation.", x.Material.Label(), x.PercentText())
			}
		}
		o.Status, o.ClosedAt, o.ClosedBy = OrderClosed, time.Now().UTC(), actor
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "closed", "order", id, "")
	})
}

// Reopen brings a closed order back to reconciliation, for example when a
// reel turns up later. The final clearance stays valid.
func (s *Service) Reopen(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if o.Status != OrderClosed {
			return fault.Invalid("", "Only a closed order can be reopened.")
		}
		o.Status, o.ClosedAt, o.ClosedBy = OrderEnded, time.Time{}, ""
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "reopened", "order", id, reason)
	})
}

// Cancel ends an order that never started. All material must be back.
func (s *Service) Cancel(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.orders.Get(tx, id)
		if err != nil {
			return err
		}
		if o.Status != OrderPlanned {
			return fault.Invalid("", "Only an order that has not started can be cancelled.")
		}
		b, err := s.balances(tx, o)
		if err != nil {
			return err
		}
		for _, x := range b {
			if x.OnLine() != 0 {
				return fault.Invalid("", "%s of %s is still at the line. Return it first.", x.Text(x.OnLine()), x.Material.Code)
			}
		}
		o.Status, o.CancelledBy = OrderCancelled, actor
		if err := s.orders.Update(tx, &o); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "cancelled", "order", id, reason)
	})
}

// Point is one figure of a chart.
type Point struct {
	Label string
	Value float64
	Text  string
}

// DashboardData are the figures of the start page.
type DashboardData struct {
	Running, ToReconcile, Planned []OrderRow
	Approvals                     int
	Quarantine                    int
	Expired                       []LotRow // expired lots that still have stock
	Unbalanced                    []Lot
	Closed                        int // orders ended in the last 30 days
	FirstTime                     int // of these, all materials within limits
	OverCost                      float64
	Reasons                       []Point
}

// FirstTimeRate is orders within limits without an explanation / ended orders x 100.
func (d DashboardData) FirstTimeRate() float64 {
	if d.Closed == 0 {
		return 0
	}
	return float64(d.FirstTime) / float64(d.Closed) * 100
}

// Dashboard collects what needs attention now and the last 30 days.
func (s *Service) Dashboard() (DashboardData, error) {
	var d DashboardData
	err := s.db.View(func(tx *store.Tx) error {
		since := Today().AddDate(0, 0, -29)
		for _, o := range s.orders.List(tx, nil) {
			r, b, err := s.orderRow(tx, o)
			if err != nil {
				return err
			}
			d.Approvals += r.Waiting
			switch o.Status {
			case OrderRunning:
				d.Running = append(d.Running, r)
			case OrderEnded:
				d.ToReconcile = append(d.ToReconcile, r)
			case OrderPlanned:
				d.Planned = append(d.Planned, r)
			}
			if (o.Status == OrderEnded || o.Status == OrderClosed) && !o.EndedAt.Before(since) {
				d.Closed++
				inside := true
				for _, x := range b {
					inside = inside && x.Result == ResultInside
					d.OverCost += x.OverCost()
				}
				if inside {
					d.FirstTime++
				}
			}
		}
		sum := map[int64]float64{}
		for _, m := range s.movements.List(tx, nil) {
			sum[m.LotID] += m.Qty
		}
		for _, l := range s.lots.List(tx, nil) {
			if l.Status == LotQuarantine {
				d.Quarantine++
			}
			if round3(sum[l.ID]) != l.OnHand {
				d.Unbalanced = append(d.Unbalanced, l)
			}
			if l.Expired() && l.OnHand > 0 {
				m, err := s.materials.Get(tx, l.MaterialID)
				if err != nil {
					return err
				}
				d.Expired = append(d.Expired, LotRow{Lot: l, Material: m})
			}
		}
		rows, err := s.losses(tx, ByReason, since, endOf(Today()))
		if err != nil {
			return err
		}
		for i, r := range rows {
			if i < 6 {
				d.Reasons = append(d.Reasons, Point{Label: r.Name, Value: r.WasteCost, Text: fmt.Sprintf("%.2f", r.WasteCost)})
			}
		}
		return nil
	})
	sort.SliceStable(d.ToReconcile, func(a, b int) bool { return d.ToReconcile[a].EndedAt.Before(d.ToReconcile[b].EndedAt) })
	return d, err
}
