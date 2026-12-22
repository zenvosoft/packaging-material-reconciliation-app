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

// checkQty refuses quantities that cannot exist in the unit.
func checkQty(field string, qty float64, unit string) error {
	if qty <= 0 {
		return fault.Invalid(field, "The quantity must be above zero.")
	}
	if unit == UnitPieces && qty != math.Trunc(qty) {
		return fault.Invalid(field, "Pieces are whole numbers.")
	}
	return nil
}

// Materials searches the materials. state is "active", "inactive" or "".
func (s *Service) Materials(q, state string) ([]Material, error) {
	var out []Material
	err := s.db.View(func(tx *store.Tx) error {
		out = s.materials.List(tx, func(m Material) bool {
			return has(m.Label(), q) && (state == "" || m.Active == (state == "active"))
		})
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// MaterialView is everything on a material's page.
type MaterialView struct {
	Material
	Lots     []LotRow
	Usable   float64 // released and not expired
	Products []Product
	History  []audit.Entry
}

// MaterialByID returns a material with its lots.
func (s *Service) MaterialByID(id int64) (MaterialView, error) {
	var v MaterialView
	err := s.db.View(func(tx *store.Tx) error {
		m, err := s.materials.Get(tx, id)
		if err != nil {
			return err
		}
		v.Material = m
		for _, l := range s.lots.List(tx, func(l Lot) bool { return l.MaterialID == id }) {
			v.Lots = append(v.Lots, LotRow{Lot: l, Material: m})
			if l.Status == LotReleased && !l.Expired() {
				v.Usable = round3(v.Usable + l.OnHand)
			}
		}
		sortLots(v.Lots)
		for _, c := range s.components.List(tx, func(c Component) bool { return c.MaterialID == id }) {
			if p, err := s.products.Get(tx, c.ProductID); err == nil {
				v.Products = append(v.Products, p)
			}
		}
		v.History = s.audit.For(tx, "material", id)
		return nil
	})
	return v, err
}

// SaveMaterial adds a material (id 0) or changes one.
func (s *Service) SaveMaterial(actor string, id int64, in Material) (int64, error) {
	in.Code = code(in.Code)
	if in.High < in.Low {
		return 0, fault.Invalid("high", "The upper limit is below the lower limit.")
	}
	if in.Low > 100 || in.High < 100 {
		return 0, fault.Invalid("low", "The limits must include 100 %%, which is a perfect reconciliation.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.materials.First(tx, func(m Material) bool { return m.Code == in.Code && m.ID != id }); dup {
			return fault.Invalid("code", "%s is already used.", in.Code)
		}
		detail := fmt.Sprintf("%s, limits %g to %g %%, planned waste %g %%, cost %g", in.Label(), in.Low, in.High, in.StdWaste, in.Cost)
		if id == 0 {
			in.Active = true
			if err := s.materials.Insert(tx, &in); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "created", "material", in.ID, detail)
		}
		m, err := s.materials.Get(tx, id)
		if err != nil {
			return err
		}
		if m.Unit != in.Unit {
			if _, used := s.lots.First(tx, func(l Lot) bool { return l.MaterialID == id }); used {
				return fault.Invalid("unit", "This material has lots in %s. Create a new material for another unit.", m.Unit)
			}
		}
		if m.Active && !in.Active {
			if _, stock := s.lots.First(tx, func(l Lot) bool { return l.MaterialID == id && l.OnHand > 0 }); stock {
				return fault.Invalid("active", "This material still has stock. Issue or write off the lots first.")
			}
			if _, used := s.components.First(tx, func(c Component) bool { return c.MaterialID == id }); used {
				return fault.Invalid("active", "This material is still in a pack structure. Remove it there first.")
			}
		}
		in.Meta = m.Meta
		if err := s.materials.Update(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "material", id, detail)
	})
	return in.ID, err
}

// LotRow is a lot with its material.
type LotRow struct {
	Lot
	Material Material
}

// OnHandText is the stock with its unit.
func (r LotRow) OnHandText() string { return Amount(r.OnHand, r.Material.Unit) }

// sortLots puts the lot that expires first on top; lots without a date last.
func sortLots(rows []LotRow) {
	sort.SliceStable(rows, func(a, b int) bool {
		x, y := rows[a], rows[b]
		if x.Material.Code != y.Material.Code {
			return x.Material.Code < y.Material.Code
		}
		if x.Expiry.IsZero() != y.Expiry.IsZero() {
			return y.Expiry.IsZero()
		}
		if !x.Expiry.Equal(y.Expiry) {
			return x.Expiry.Before(y.Expiry)
		}
		return x.ID < y.ID
	})
}

// Lots searches the lots. state is "", a lot status, "expired" or "stock".
func (s *Service) Lots(q, state string) ([]LotRow, error) {
	var out []LotRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, l := range s.lots.List(tx, nil) {
			switch state {
			case "":
			case "expired":
				if !l.Expired() {
					continue
				}
			case "stock":
				if l.OnHand <= 0 {
					continue
				}
			default:
				if l.Status != state {
					continue
				}
			}
			m, err := s.materials.Get(tx, l.MaterialID)
			if err != nil {
				return err
			}
			if has(m.Label()+" "+l.Number+" "+l.Supplier+" "+l.Artwork, q) {
				out = append(out, LotRow{Lot: l, Material: m})
			}
		}
		return nil
	})
	sortLots(out)
	return out, err
}

// LotUse is what one order did with a lot.
type LotUse struct {
	Order                    Order
	Product                  Product
	Issued, Returned, Wasted float64
}

// Net is issued - returned: what went into packs or was lost.
func (u LotUse) Net() float64 { return round3(u.Issued - u.Returned) }

// LotView is everything on a lot's page.
type LotView struct {
	LotRow
	Movements []Movement // newest first
	Sum       float64
	Uses      []LotUse
	History   []audit.Entry
}

// Balanced reports whether the ledger explains the stock.
func (v LotView) Balanced() bool { return round3(v.Sum) == round3(v.OnHand) }

// LotByID returns a lot with its ledger and the batches it went into.
func (s *Service) LotByID(id int64) (LotView, error) {
	var v LotView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Lot, err = s.lots.Get(tx, id); err != nil {
			return err
		}
		if v.Material, err = s.materials.Get(tx, v.MaterialID); err != nil {
			return err
		}
		moves := s.movements.List(tx, func(m Movement) bool { return m.LotID == id })
		for i := len(moves) - 1; i >= 0; i-- {
			v.Sum += moves[i].Qty
			v.Movements = append(v.Movements, moves[i])
		}
		at := map[int64]int{}
		for _, e := range s.entries.List(tx, func(e Entry) bool { return e.LotID == id && e.Valid() }) {
			i, ok := at[e.OrderID]
			if !ok {
				o, err := s.orders.Get(tx, e.OrderID)
				if err != nil {
					return err
				}
				p, err := s.products.Get(tx, o.ProductID)
				if err != nil {
					return err
				}
				i = len(v.Uses)
				at[e.OrderID] = i
				v.Uses = append(v.Uses, LotUse{Order: o, Product: p})
			}
			u := &v.Uses[i]
			switch e.Kind {
			case EntryIssue:
				u.Issued += e.Qty
			case EntryReturn:
				u.Returned += e.Qty
			case EntryWaste:
				u.Wasted += e.Qty
			}
		}
		v.History = s.audit.For(tx, "lot", id)
		return nil
	})
	return v, err
}

// move is the only place where lot stock changes.
func (s *Service) move(tx *store.Tx, lot *Lot, m Movement) error {
	balance := round3(lot.OnHand + m.Qty)
	if balance < 0 {
		return fault.Invalid("qty", "Lot %s has only %g on hand.", lot.Number, lot.OnHand)
	}
	lot.OnHand = balance
	if err := s.lots.Update(tx, lot); err != nil {
		return err
	}
	m.LotID, m.Balance = lot.ID, balance
	return s.movements.Insert(tx, &m)
}

// ReceiveLot books a delivery. New lots start in quarantine. A second delivery
// of the same lot adds to it.
func (s *Service) ReceiveLot(actor string, materialCode string, in Lot, note string) (int64, error) {
	in.Number = code(in.Number)
	var id int64
	err := s.db.Update(func(tx *store.Tx) error {
		m, ok := s.materials.First(tx, func(m Material) bool { return m.Code == code(materialCode) })
		if !ok || !m.Active {
			return fault.Invalid("material", "%s is not a material in use.", code(materialCode))
		}
		if err := checkQty("qty", in.Received, m.Unit); err != nil {
			return err
		}
		if in.Expired() {
			return fault.Invalid("expiry", "This lot has expired already.")
		}
		qty := in.Received
		if old, dup := s.lots.First(tx, func(l Lot) bool { return l.MaterialID == m.ID && l.Number == in.Number }); dup {
			if old.Artwork != in.Artwork || !old.Expiry.Equal(in.Expiry) {
				return fault.Invalid("number", "Lot %s of %s exists with artwork %q and another date or version. One lot has one version.", in.Number, m.Code, old.Artwork)
			}
			if old.Status == LotBlocked {
				return fault.Invalid("number", "Lot %s is blocked.", in.Number)
			}
			old.Received = round3(old.Received + qty)
			in = old
		} else {
			in.MaterialID, in.OnHand, in.Received = m.ID, 0, round3(qty)
			in.Status = LotQuarantine
			if err := s.lots.Insert(tx, &in); err != nil {
				return err
			}
		}
		id = in.ID
		if err := s.move(tx, &in, Movement{Kind: "receipt", Qty: qty, Note: note, By: actor}); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "received", "lot", id, fmt.Sprintf("%s lot %s, %s", m.Code, in.Number, Amount(qty, m.Unit)))
	})
	return id, err
}

// SetLotStatus releases, blocks or puts a lot back into quarantine.
func (s *Service) SetLotStatus(actor string, id int64, status, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		l, err := s.lots.Get(tx, id)
		if err != nil {
			return err
		}
		if status != LotReleased && status != LotBlocked && status != LotQuarantine {
			return fault.Invalid("status", "Choose a state from the list.")
		}
		if l.Status == status {
			return fault.Invalid("status", "The lot is in this state already.")
		}
		if status == LotReleased && l.Expired() {
			return fault.Invalid("status", "An expired lot cannot be released.")
		}
		from := l.StatusText()
		l.Status, l.StatusNote = status, note
		if err := s.lots.Update(tx, &l); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed the state of", "lot", id, fmt.Sprintf("%s to %s: %s", from, l.StatusText(), note))
	})
}

// CountLot books a physical count. expected is what the person saw; if stock
// moved in between, the count has to be repeated.
func (s *Service) CountLot(actor string, id int64, expected, counted float64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		l, err := s.lots.Get(tx, id)
		if err != nil {
			return err
		}
		m, err := s.materials.Get(tx, l.MaterialID)
		if err != nil {
			return err
		}
		if round3(expected) != l.OnHand {
			return fault.Invalid("counted", "Stock moved from %g to %g while you were counting. Count again.", expected, l.OnHand)
		}
		if counted > 0 {
			if err := checkQty("counted", counted, m.Unit); err != nil {
				return err
			}
		}
		diff := round3(counted - l.OnHand)
		if diff == 0 {
			return s.audit.Add(tx, actor, "counted", "lot", id, "no difference")
		}
		if err := s.move(tx, &l, Movement{Kind: "count", Qty: diff, Note: reason, By: actor}); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "counted", "lot", id, fmt.Sprintf("difference %+g %s: %s", diff, m.Unit, reason))
	})
}

// ProductRow is a product with its number of materials.
type ProductRow struct {
	Product
	Materials int
}

// Products searches the products.
func (s *Service) Products(q, state string) ([]ProductRow, error) {
	var out []ProductRow
	err := s.db.View(func(tx *store.Tx) error {
		count := map[int64]int{}
		for _, c := range s.components.List(tx, nil) {
			count[c.ProductID]++
		}
		for _, p := range s.products.List(tx, func(p Product) bool {
			return has(p.Label(), q) && (state == "" || p.Active == (state == "active"))
		}) {
			out = append(out, ProductRow{Product: p, Materials: count[p.ID]})
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// ComponentRow is a component with its material.
type ComponentRow struct {
	Component
	Material Material
}

// PerThousand is the use for 1,000 packs, without waste.
func (c ComponentRow) PerThousand() string {
	return Amount(use(1000, c.Qty, c.Per, c.Material.Unit), c.Material.Unit)
}

// CostPerPack is the material cost of a pack, without waste.
func (c ComponentRow) CostPerPack() float64 { return c.Qty / float64(c.Per) * c.Material.Cost }

// ProductView is everything on a product's page.
type ProductView struct {
	Product
	Components []ComponentRow
	Cost       float64 // material cost of a pack, without waste
	History    []audit.Entry
}

// ProductByID returns a product with its pack structure.
func (s *Service) ProductByID(id int64) (ProductView, error) {
	var v ProductView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Product, err = s.products.Get(tx, id); err != nil {
			return err
		}
		for _, c := range s.components.List(tx, func(c Component) bool { return c.ProductID == id }) {
			m, err := s.materials.Get(tx, c.MaterialID)
			if err != nil {
				return err
			}
			row := ComponentRow{Component: c, Material: m}
			v.Components = append(v.Components, row)
			v.Cost += row.CostPerPack()
		}
		v.History = s.audit.For(tx, "product", id)
		return nil
	})
	return v, err
}

// SaveProduct adds a product (id 0) or changes one.
func (s *Service) SaveProduct(actor string, id int64, in Product) (int64, error) {
	in.Code = code(in.Code)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.products.First(tx, func(p Product) bool { return p.Code == in.Code && p.ID != id }); dup {
			return fault.Invalid("code", "%s is already used.", in.Code)
		}
		if id == 0 {
			in.Active = true
			if err := s.products.Insert(tx, &in); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "created", "product", in.ID, in.Label())
		}
		p, err := s.products.Get(tx, id)
		if err != nil {
			return err
		}
		in.Meta = p.Meta
		if err := s.products.Update(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "updated", "product", id, in.Label())
	})
	return in.ID, err
}

// SetComponent adds a material to the pack structure or changes its quantity.
func (s *Service) SetComponent(actor string, productID, materialID int64, qty float64, per int64) error {
	if qty <= 0 || per < 1 {
		return fault.Invalid("qty", "Enter a quantity above zero for at least one pack.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.products.Get(tx, productID); err != nil {
			return err
		}
		m, err := s.materials.Get(tx, materialID)
		if err != nil || !m.Active {
			return fault.Invalid("material_id", "Choose a material that is in use.")
		}
		if m.Unit == UnitPieces && qty != math.Trunc(qty) {
			return fault.Invalid("qty", "Pieces are whole numbers. For one shipper in 24 packs enter 1 for every 24 packs.")
		}
		c, ok := s.components.First(tx, func(c Component) bool { return c.ProductID == productID && c.MaterialID == materialID })
		c.ProductID, c.MaterialID, c.Qty, c.Per = productID, materialID, qty, per
		if ok {
			err = s.components.Update(tx, &c)
		} else {
			err = s.components.Insert(tx, &c)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "set a material of", "product", productID, fmt.Sprintf("%s: %s for every %d packs", m.Code, Amount(qty, m.Unit), per))
	})
}

// RemoveComponent takes a material out of the pack structure. Orders keep the
// structure they were planned with.
func (s *Service) RemoveComponent(actor string, productID, componentID int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.components.Get(tx, componentID)
		if err != nil {
			return err
		}
		if c.ProductID != productID {
			return store.ErrNotFound
		}
		m, err := s.materials.Get(tx, c.MaterialID)
		if err != nil {
			return err
		}
		if err := s.components.Delete(tx, componentID); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "removed a material of", "product", productID, m.Code)
	})
}

// List returns packaging lines or waste reasons.
func (s *Service) List(kind string, activeOnly bool) ([]ListEntry, error) {
	var out []ListEntry
	err := s.db.View(func(tx *store.Tx) error {
		out = s.lists.List(tx, func(e ListEntry) bool { return e.Kind == kind && (e.Active || !activeOnly) })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// ListByID returns one packaging line or waste reason.
func (s *Service) ListByID(id int64) (ListEntry, error) {
	var out ListEntry
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		out, err = s.lists.Get(tx, id)
		return err
	})
	return out, err
}

// SaveList adds (id 0) or changes a packaging line or waste reason.
func (s *Service) SaveList(actor string, id int64, in ListEntry) error {
	in.Code = code(in.Code)
	return s.db.Update(func(tx *store.Tx) error {
		verb := "created"
		if id == 0 {
			if in.Kind != ListLine && in.Kind != ListReason {
				return fault.Invalid("kind", "Choose a list.")
			}
			in.Active = true
		} else {
			old, err := s.lists.Get(tx, id)
			if err != nil {
				return err
			}
			in.Meta, in.Kind, verb = old.Meta, old.Kind, "updated"
		}
		if _, dup := s.lists.First(tx, func(e ListEntry) bool { return e.Kind == in.Kind && e.Code == in.Code && e.ID != id }); dup {
			return fault.Invalid("code", "%s is already used.", in.Code)
		}
		var err error
		if id == 0 {
			err = s.lists.Insert(tx, &in)
		} else {
			err = s.lists.Update(tx, &in)
		}
		if err != nil {
			return err
		}
		use := "in use"
		if !in.Active {
			use = "not in use"
		}
		return s.audit.Add(tx, actor, verb, in.Kind, in.ID, in.Code+" "+in.Name+", "+use)
	})
}

// endOf is the first moment after a local calendar day.
func endOf(d time.Time) time.Time { return d.AddDate(0, 0, 1) }

// FindLot finds a lot by its number and material code.
func (s *Service) FindLot(material, number string) (int64, error) {
	var id int64
	err := s.db.View(func(tx *store.Tx) error {
		for _, l := range s.lots.List(tx, func(l Lot) bool { return l.Number == code(number) }) {
			if m, err := s.materials.Get(tx, l.MaterialID); err == nil && m.Code == code(material) {
				id = l.ID
				return nil
			}
		}
		return fault.Invalid("lot", "There is no lot %s of %s.", code(number), code(material))
	})
	return id, err
}

// FindReason finds a waste reason by its code.
func (s *Service) FindReason(reason string) (int64, error) {
	var id int64
	err := s.db.View(func(tx *store.Tx) error {
		e, ok := s.lists.First(tx, func(e ListEntry) bool { return e.Kind == ListReason && e.Code == code(reason) })
		if !ok {
			return fault.Invalid("reason", "There is no waste reason %s.", code(reason))
		}
		id = e.ID
		return nil
	})
	return id, err
}
