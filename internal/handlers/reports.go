package handlers

import (
	"math"
	"time"

	"zenvosoft.com/packaging-material-reconciliation-app/internal/domain"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/fault"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/web"
)

var groupOptions = []web.Option{
	{Value: domain.ByMaterial, Label: "Material"}, {Value: domain.ByLine, Label: "Packaging line"},
	{Value: domain.ByProduct, Label: "Product"}, {Value: domain.ByReason, Label: "Waste reason"},
}

type lossPage struct {
	Search form
	By     string
	Rows   []domain.LossRow
	Total  domain.LossRow
	Chart  []web.Point
	Export string
}

func (s *server) losses(c *web.Ctx) (lossPage, error) {
	d := lossPage{By: domain.ByMaterial, Export: export(c, "/reports/losses/export.csv")}
	for _, o := range groupOptions {
		if o.Value == c.Query("by") {
			d.By = o.Value
		}
	}
	from, to, end := period(c)
	d.Search = form{ID: "s", F: values(map[string]string{"by": d.By, "from": web.FormatDate(from), "to": web.FormatDate(to)}), Fields: []field{
		choose("by", "Group by", groupOptions, true), date("from", "Ended from", false), date("to", "Ended to", false),
	}}
	var err error
	if d.Rows, err = s.svc.Losses(d.By, from, end); err != nil {
		return d, err
	}
	for i, r := range d.Rows {
		d.Total.NetCost += r.NetCost
		d.Total.StdCost += r.StdCost
		d.Total.WasteCost += r.WasteCost
		d.Total.Destroyed += r.Destroyed
		d.Total.Missing += r.Missing
		v := r.Over()
		if d.By == domain.ByReason {
			v = r.WasteCost
		}
		if i < 10 && v > 0 {
			d.Chart = append(d.Chart, web.Point{Label: r.Name, Value: v, Text: money(v)})
		}
	}
	return d, nil
}

func (s *server) lossReport(c *web.Ctx) error {
	d, err := s.losses(c)
	if err != nil {
		return err
	}
	return c.Render("losses", "Loss report", d)
}

func (s *server) lossExport(c *web.Ctx) error {
	d, err := s.losses(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(d.Rows))
	for _, r := range d.Rows {
		out = append(out, []string{r.Name, whole(int64(r.Orders)), money(r.NetCost), money(r.StdCost), money(r.Over()), num(r.OverPercent()),
			money(r.WasteCost), num(r.WastePercent()), money(r.Destroyed), money(r.Missing), whole(int64(r.Entries))})
	}
	return c.CSV("losses-by-"+d.By+".csv", []string{d.By, "orders", "consumption", "standard", "above_standard", "above_standard_percent",
		"counted_waste", "waste_percent", "samples_and_destroyed", "unexplained", "waste_entries"}, out)
}

type resultPage struct {
	Search form
	Rows   []domain.ResultRow
	Pager  web.Pager
	Export string
}

func (s *server) results(c *web.Ctx) (resultPage, error) {
	from, to, end := period(c)
	show := []web.Option{{Value: "outside", Label: "Outside the limits only"}}
	d := resultPage{Export: export(c, "/reports/results/export.csv"), Search: form{ID: "s", F: values(map[string]string{
		"q": c.Query("q"), "show": c.Query("show"), "from": web.FormatDate(from), "to": web.FormatDate(to),
	}), Fields: []field{
		{Name: "q", Label: "Material, order, batch or product", Kind: "search"}, choose("show", "Show", show, false),
		date("from", "Ended from", false), date("to", "Ended to", false),
	}}}
	var err error
	d.Rows, err = s.svc.Results(c.Query("q"), c.Query("show") == "outside", from, end)
	return d, err
}

func (s *server) resultReport(c *web.Ctx) error {
	d, err := s.results(c)
	if err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, d.Rows, 50)
	return c.Render("results", "Reconciliation results", d)
}

func (s *server) resultExport(c *web.Ctx) error {
	d, err := s.results(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(d.Rows))
	for _, r := range d.Rows {
		out = append(out, []string{r.Order.Number, r.Order.Batch, r.Order.Product.Code, r.Order.Line.Code, stamp(r.Order.EndedAt), r.Order.StatusText(),
			r.Material.Code, r.Material.Unit, num(r.Issued), num(r.InPacks), num(r.Wasted), num(r.Returned), num(r.Difference()),
			r.PercentText(), num(r.Low), num(r.High), r.ResultText()})
	}
	return c.CSV("reconciliation.csv", []string{"order", "batch", "product", "line", "ended_utc", "state", "material", "unit", "issued", "in_packs",
		"wasted", "returned", "difference", "reconciliation", "low_percent", "high_percent", "result"}, out)
}

type apiBalance struct {
	Material       string  `json:"material"`
	Unit           string  `json:"unit"`
	Issued         float64 `json:"issued"`
	InPacks        float64 `json:"in_packs"`
	Wasted         float64 `json:"wasted"`
	Returned       float64 `json:"returned"`
	Difference     float64 `json:"difference"`
	Reconciliation float64 `json:"reconciliation_percent"`
	Low            float64 `json:"low_percent"`
	High           float64 `json:"high_percent"`
	Result         string  `json:"result"`
}

type apiOrderHead struct {
	Number   string       `json:"number"`
	Batch    string       `json:"batch"`
	Product  string       `json:"product"`
	Line     string       `json:"line"`
	Status   string       `json:"status"`
	Planned  int64        `json:"planned"`
	Good     int64        `json:"good"`
	Samples  int64        `json:"samples"`
	Rejected int64        `json:"rejected"`
	EndedAt  string       `json:"ended_at,omitempty"`
	ClosedAt string       `json:"closed_at,omitempty"`
	Material []apiBalance `json:"materials,omitempty"`
}

func orderHead(o domain.OrderRow) apiOrderHead {
	return apiOrderHead{Number: o.Number, Batch: o.Batch, Product: o.Product.Code, Line: o.Line.Code, Status: o.Status, Planned: o.Planned,
		Good: o.Good, Samples: o.Samples, Rejected: o.Rejected, EndedAt: stamp(o.EndedAt), ClosedAt: stamp(o.ClosedAt)}
}

func (s *server) apiOrders(c *web.Ctx) error {
	rows, err := s.svc.Orders(c.Query("q"), c.Query("status"))
	if err != nil {
		return err
	}
	out := make([]apiOrderHead, 0, len(rows))
	for _, r := range rows {
		out = append(out, orderHead(r))
	}
	return c.JSON(200, map[string]any{"orders": out})
}

func (s *server) apiOrder(c *web.Ctx) error {
	id, err := s.svc.OrderByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	v, err := s.svc.OrderByID(id)
	if err != nil {
		return err
	}
	out := orderHead(v.OrderRow)
	for _, b := range v.Balances {
		out.Material = append(out.Material, apiBalance{Material: b.Material.Code, Unit: b.Material.Unit, Issued: b.Issued, InPacks: b.InPacks,
			Wasted: b.Wasted, Returned: b.Returned, Difference: b.Difference(), Reconciliation: b.Percent(), Low: b.Low, High: b.High, Result: b.Result})
	}
	return c.JSON(200, out)
}

func tooLong(values ...string) bool {
	for _, v := range values {
		if len(v) > 200 {
			return true
		}
	}
	return false
}

// badNumber guards figures that the web forms limit as well.
func badNumber(values ...float64) bool {
	for _, v := range values {
		if v < 0 || v > maxNumber || math.IsNaN(v) {
			return true
		}
	}
	return false
}

// apiEntry books an issue, return or waste, for example from a reject counter
// or a scale. It answers 201, or 200 when the ref was booked before.
func (s *server) apiEntry(c *web.Ctx) error {
	var in struct {
		Kind     string  `json:"kind"`
		Material string  `json:"material"`
		Lot      string  `json:"lot"`
		Qty      float64 `json:"qty"`
		Gross    float64 `json:"gross_kg"`
		Tare     float64 `json:"tare_kg"`
		Reason   string  `json:"reason"`
		Coded    bool    `json:"coded"`
		Note     string  `json:"note"`
		Ref      string  `json:"ref"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if tooLong(in.Note, in.Ref) {
		return fault.Invalid("", "Texts can have at most 200 characters.")
	}
	if badNumber(in.Qty, in.Gross, in.Tare) {
		return fault.Invalid("qty", "Quantities must be between 0 and %d.", maxNumber)
	}
	id, err := s.svc.OrderByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	lot, err := s.svc.FindLot(in.Material, in.Lot)
	if err != nil {
		return err
	}
	book := domain.EntryInput{Kind: in.Kind, LotID: lot, Qty: in.Qty, Gross: in.Gross, Tare: in.Tare, Coded: in.Coded, Note: in.Note, Ref: in.Ref}
	if in.Kind == domain.EntryWaste {
		if book.ReasonID, err = s.svc.FindReason(in.Reason); err != nil {
			return err
		}
	}
	entry, repeated, err := s.svc.Book(c.Actor(), id, book)
	if err != nil {
		return err
	}
	status := 201
	if repeated {
		status = 200
	}
	return c.JSON(status, map[string]any{"id": entry, "repeated": repeated})
}

type apiLot struct {
	Material string  `json:"material"`
	Lot      string  `json:"lot"`
	Unit     string  `json:"unit"`
	OnHand   float64 `json:"on_hand"`
	Status   string  `json:"status"`
	Artwork  string  `json:"artwork"`
	Expiry   string  `json:"expiry,omitempty"`
}

func (s *server) apiLots(c *web.Ctx) error {
	rows, err := s.svc.Lots(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	out := make([]apiLot, 0, len(rows))
	for _, r := range rows {
		out = append(out, apiLot{Material: r.Material.Code, Lot: r.Number, Unit: r.Material.Unit, OnHand: r.OnHand,
			Status: r.StatusText(), Artwork: r.Artwork, Expiry: web.FormatDate(r.Expiry)})
	}
	return c.JSON(200, map[string]any{"lots": out})
}

// apiLotReceive books a delivery from an ERP or goods receipt system. The lot
// starts in quarantine like every other lot.
func (s *server) apiLotReceive(c *web.Ctx) error {
	var in struct {
		Material string  `json:"material"`
		Lot      string  `json:"lot"`
		Qty      float64 `json:"qty"`
		Supplier string  `json:"supplier"`
		Artwork  string  `json:"artwork"`
		Expiry   string  `json:"expiry"`
		Note     string  `json:"delivery_note"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Material == "" || in.Lot == "" {
		return fault.Invalid("", "Send material and lot.")
	}
	if tooLong(in.Lot, in.Supplier, in.Artwork, in.Note) || badNumber(in.Qty) {
		return fault.Invalid("", "A text is longer than 200 characters or the quantity is out of range.")
	}
	var expiry time.Time
	if in.Expiry != "" {
		var err error
		if expiry, err = time.ParseInLocation("2006-01-02", in.Expiry, time.Local); err != nil {
			return fault.Invalid("expiry", "Send expiry as YYYY-MM-DD.")
		}
	}
	id, err := s.svc.ReceiveLot(c.Actor(), in.Material, domain.Lot{Number: in.Lot, Received: in.Qty, Supplier: in.Supplier, Artwork: in.Artwork, Expiry: expiry}, in.Note)
	if err != nil {
		return err
	}
	v, err := s.svc.LotByID(id)
	if err != nil {
		return err
	}
	return c.JSON(201, apiLot{Material: v.Material.Code, Lot: v.Number, Unit: v.Material.Unit, OnHand: v.OnHand, Status: v.StatusText(), Artwork: v.Artwork, Expiry: web.FormatDate(v.Expiry)})
}
