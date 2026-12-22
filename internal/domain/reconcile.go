package domain

import (
	"math"

	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/store"
)

// use is the material that a number of packs contains. Pieces are rounded up:
// a shipper that is only half full is still one shipper.
func use(packs int64, qty float64, per int64, unit string) float64 {
	if per < 1 {
		return 0
	}
	v := float64(packs) * qty / float64(per)
	if unit == UnitPieces {
		return math.Ceil(round3(v))
	}
	return round3(v)
}

// Reconciliation results of a line.
const (
	ResultWaiting = "waiting" // packing is not over, or nothing was issued or used
	ResultInside  = "inside"
	ResultOutside = "outside"
	ResultCleared = "cleared" // outside, with an approved explanation
)

// Balance is the reconciliation of one material of one order:
//
//	accounted      = in packs + wasted + returned
//	difference     = issued - accounted        (positive: material is missing)
//	reconciliation = accounted / issued x 100
type Balance struct {
	OrderLine
	Material      Material
	Issued        float64
	Returned      float64
	Wasted        float64
	InGood        float64 // use in good packs
	InPacks       float64 // use in good, sample and destroyed packs
	Result        string
	Investigation Investigation // the latest one, ID 0 if there is none
}

// Accounted is all material that can be explained.
func (b Balance) Accounted() float64 { return round3(b.InPacks + b.Wasted + b.Returned) }

// Difference is issued minus accounted. A negative figure means that more was
// accounted for than ever issued.
func (b Balance) Difference() float64 { return round3(b.Issued - b.Accounted()) }

// Percent is the reconciliation, rounded to two decimals before it is compared
// with the limits, so that the page and the decision always agree.
func (b Balance) Percent() float64 {
	if b.Issued <= 0 {
		return 0
	}
	return round2(b.Accounted() / b.Issued * 100)
}

// Net is what the order consumed: issued - returned.
func (b Balance) Net() float64 { return round3(b.Issued - b.Returned) }

// Standard is the planned consumption of the good packs with planned waste.
func (b Balance) Standard() float64 { return round3(b.InGood * (1 + b.StdWaste/100)) }

// Over is the consumption above standard.
func (b Balance) Over() float64 { return round3(b.Net() - b.Standard()) }

// OverCost is the consumption above standard in money.
func (b Balance) OverCost() float64 { return round2(b.Over() * b.Cost) }

// WastePercent is counted waste / consumption x 100.
func (b Balance) WastePercent() float64 {
	if b.Net() <= 0 {
		return 0
	}
	return round2(b.Wasted / b.Net() * 100)
}

// OnLine is issued material that has not been accounted for yet.
func (b Balance) OnLine() float64 { return round3(b.Issued - b.Wasted - b.Returned) }

// Text prints a quantity in the unit of the material.
func (b Balance) Text(v float64) string { return Amount(v, b.Material.Unit) }

// PercentText is the reconciliation, or a dash if nothing was issued.
func (b Balance) PercentText() string {
	if b.Issued <= 0 {
		return "–"
	}
	return trim(b.Percent()) + "%"
}

// ResultText is the result in words.
func (b Balance) ResultText() string {
	switch b.Result {
	case ResultInside:
		return "Within limits"
	case ResultOutside:
		return "Outside limits"
	case ResultCleared:
		return "Explained and approved"
	}
	return "Not known yet"
}

// ResultKind is the badge colour.
func (b Balance) ResultKind() string {
	switch b.Result {
	case ResultInside:
		return "good"
	case ResultOutside:
		return "bad"
	case ResultCleared:
		return "info"
	}
	return "muted"
}

func trim(v float64) string {
	s := Amount(v, "")
	return s[:len(s)-1]
}

// balances reconciles every material of an order.
func (s *Service) balances(tx *store.Tx, o Order) ([]Balance, error) {
	lines := s.orderLines.List(tx, func(l OrderLine) bool { return l.OrderID == o.ID })
	out := make([]Balance, 0, len(lines))
	at := make(map[int64]int, len(lines))
	for _, l := range lines {
		m, err := s.materials.Get(tx, l.MaterialID)
		if err != nil {
			return nil, err
		}
		at[l.ID] = len(out)
		out = append(out, Balance{
			OrderLine: l, Material: m, Result: ResultWaiting,
			InGood: use(o.Good, l.Qty, l.Per, m.Unit), InPacks: use(o.Packs(), l.Qty, l.Per, m.Unit),
		})
	}
	for _, e := range s.entries.List(tx, func(e Entry) bool { return e.OrderID == o.ID && e.Valid() }) {
		i, ok := at[e.OrderLineID]
		if !ok {
			continue
		}
		switch e.Kind {
		case EntryIssue:
			out[i].Issued = round3(out[i].Issued + e.Qty)
		case EntryReturn:
			out[i].Returned = round3(out[i].Returned + e.Qty)
		case EntryWaste:
			out[i].Wasted = round3(out[i].Wasted + e.Qty)
		}
	}
	for _, v := range s.investigations.List(tx, func(v Investigation) bool { return v.OrderID == o.ID }) {
		if i, ok := at[v.OrderLineID]; ok {
			out[i].Investigation = v
		}
	}
	if o.Status != OrderEnded && o.Status != OrderClosed {
		return out, nil
	}
	for i := range out {
		b := &out[i]
		switch {
		case b.Issued == 0 && b.InPacks == 0:
			// Packed nothing, issued nothing: there is nothing to reconcile.
			b.Result = ResultInside
		case b.Issued > 0 && b.Percent() >= b.Low && b.Percent() <= b.High:
			b.Result = ResultInside
		case b.Investigation.Status == InvApproved && b.Investigation.Difference == b.Difference():
			// An approval only covers the difference it was given for.
			b.Result = ResultCleared
		default:
			b.Result = ResultOutside
		}
	}
	return out, nil
}
