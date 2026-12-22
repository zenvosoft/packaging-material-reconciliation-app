package domain

import (
	"sort"
	"time"

	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/store"
)

// Groupings of the loss report.
const (
	ByMaterial = "material"
	ByLine     = "line"
	ByProduct  = "product"
	ByReason   = "reason"
)

// LossRow is one group of the loss report. All figures are money, so that
// metres, kilograms and pieces can be added up.
type LossRow struct {
	Name      string
	Orders    int
	NetCost   float64 // consumption: issued - returned
	StdCost   float64 // use in good packs with planned waste
	WasteCost float64 // counted waste
	Destroyed float64 // material in samples and destroyed packs
	Missing   float64 // difference that was not accounted for, either way
	Entries   int     // waste entries, only by reason
}

// Over is consumption above standard.
func (r LossRow) Over() float64 { return round2(r.NetCost - r.StdCost) }

// OverPercent is consumption above standard / standard x 100.
func (r LossRow) OverPercent() float64 {
	if r.StdCost <= 0 {
		return 0
	}
	return round2((r.NetCost - r.StdCost) / r.StdCost * 100)
}

// WastePercent is counted waste / consumption x 100.
func (r LossRow) WastePercent() float64 {
	if r.NetCost <= 0 {
		return 0
	}
	return round2(r.WasteCost / r.NetCost * 100)
}

// losses groups the orders that ended in [from, to).
func (s *Service) losses(tx *store.Tx, by string, from, to time.Time) ([]LossRow, error) {
	groups := map[string]*LossRow{}
	get := func(name string) *LossRow {
		if groups[name] == nil {
			groups[name] = &LossRow{Name: name}
		}
		return groups[name]
	}
	for _, o := range s.orders.List(tx, func(o Order) bool {
		return (o.Status == OrderEnded || o.Status == OrderClosed) && !o.EndedAt.Before(from) && o.EndedAt.Before(to)
	}) {
		row, balances, err := s.orderRow(tx, o)
		if err != nil {
			return nil, err
		}
		if by == ByReason {
			cost := map[int64]float64{}
			for _, b := range balances {
				cost[b.OrderLine.ID] = b.Cost
			}
			seen := map[string]bool{}
			for _, e := range s.entries.List(tx, func(e Entry) bool { return e.OrderID == o.ID && e.Kind == EntryWaste && e.Valid() }) {
				reason, err := s.lists.Get(tx, e.ReasonID)
				if err != nil {
					return nil, err
				}
				g := get(reason.Name)
				g.Entries++
				g.WasteCost += e.Qty * cost[e.OrderLineID]
				if !seen[reason.Name] {
					seen[reason.Name] = true
					g.Orders++
				}
			}
			continue
		}
		seen := map[string]bool{}
		for _, b := range balances {
			name := b.Material.Label()
			switch by {
			case ByLine:
				name = row.Line.Name
			case ByProduct:
				name = row.Product.Label()
			}
			g := get(name)
			if !seen[name] {
				seen[name] = true
				g.Orders++
			}
			g.NetCost += b.Net() * b.Cost
			g.StdCost += b.Standard() * b.Cost
			g.WasteCost += b.Wasted * b.Cost
			g.Destroyed += (b.InPacks - b.InGood) * b.Cost
			if d := b.Difference(); d < 0 {
				g.Missing -= d * b.Cost
			} else {
				g.Missing += d * b.Cost
			}
		}
	}
	out := make([]LossRow, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if by == ByReason && x.WasteCost != y.WasteCost {
			return x.WasteCost > y.WasteCost
		}
		if x.Over() != y.Over() {
			return x.Over() > y.Over()
		}
		return x.Name < y.Name
	})
	return out, nil
}

// Losses is the loss report for orders that ended in [from, to).
func (s *Service) Losses(by string, from, to time.Time) ([]LossRow, error) {
	var out []LossRow
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		out, err = s.losses(tx, by, from, to)
		return err
	})
	return out, err
}

// ResultRow is the reconciliation of one material of one finished order.
type ResultRow struct {
	Order OrderRow
	Balance
}

// Results lists the reconciliations of orders that ended in [from, to). only
// keeps those outside the limits, also when they were explained.
func (s *Service) Results(q string, only bool, from, to time.Time) ([]ResultRow, error) {
	var out []ResultRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, o := range s.orders.List(tx, func(o Order) bool {
			return (o.Status == OrderEnded || o.Status == OrderClosed) && !o.EndedAt.Before(from) && o.EndedAt.Before(to)
		}) {
			row, balances, err := s.orderRow(tx, o)
			if err != nil {
				return err
			}
			for _, b := range balances {
				if (!only || b.Result != ResultInside) && has(b.Material.Label()+" "+o.Number+" "+o.Batch+" "+row.Product.Label(), q) {
					out = append(out, ResultRow{Order: row, Balance: b})
				}
			}
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Order.EndedAt.After(out[b].Order.EndedAt) })
	return out, err
}
