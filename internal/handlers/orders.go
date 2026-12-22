package handlers

import (
	"zenvosoft.com/packaging-material-reconciliation-app/internal/domain"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/fault"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/web"
)

var statusOptions = []web.Option{
	{Value: domain.OrderPlanned, Label: "Planned"},
	{Value: domain.OrderRunning, Label: "Packing"},
	{Value: domain.OrderEnded, Label: "To reconcile"},
	{Value: domain.OrderClosed, Label: "Closed"},
	{Value: domain.OrderCancelled, Label: "Cancelled"},
}

var causeOptions = []web.Option{
	{Value: "count", Label: "Counting or weighing error"},
	{Value: "supplier", Label: "Supplier's count was wrong"},
	{Value: "waste", Label: "Waste was not recorded"},
	{Value: "packs", Label: "Pack count was wrong"},
	{Value: "splice", Label: "Splices, cores and leaders"},
	{Value: "mixed", Label: "Used on another order"},
	{Value: "lost", Label: "Material is lost"},
	{Value: "unknown", Label: "Not found"},
}

type orderListPage struct {
	Search form
	Rows   []domain.OrderRow
	Pager  web.Pager
}

func (s *server) orderList(c *web.Ctx) error {
	rows, err := s.svc.Orders(c.Query("q"), c.Query("status"))
	if err != nil {
		return err
	}
	d := orderListPage{Search: form{ID: "s", F: values(filters(c, "q", "status")), Fields: []field{
		{Name: "q", Label: "Order, batch, product or line", Kind: "search"},
		choose("status", "State", statusOptions, false),
	}}}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("orders", "Packaging orders", d)
}

func (s *server) productOptions() ([]web.Option, error) {
	list, err := s.svc.Products("", "active")
	out := make([]web.Option, 0, len(list))
	for _, p := range list {
		out = append(out, web.Option{Value: web.IDString(p.ID), Label: p.Label()})
	}
	return out, err
}

func (s *server) listOptions(kind string) ([]web.Option, error) {
	list, err := s.svc.List(kind, true)
	out := make([]web.Option, 0, len(list))
	for _, e := range list {
		out = append(out, web.Option{Value: web.IDString(e.ID), Label: e.Code + " " + e.Name})
	}
	return out, err
}

func (s *server) orderForm(id int64) (formPage, error) {
	p := formPage{Title: "Plan packaging order", Action: "/orders/new", Back: "/orders", Submit: "Save",
		Intro: "The pack structure and the limits of the materials are copied to the order now."}
	if id != 0 {
		p.Title, p.Action, p.Back = "Change packaging order", path("/orders/%d/edit", id), path("/orders/%d", id)
	}
	products, err := s.productOptions()
	if err != nil {
		return p, err
	}
	lines, err := s.listOptions(domain.ListLine)
	p.Fields = []field{
		text("number", "Order number", 40, true),
		choose("product_id", "Product", products, true),
		text("batch", "Batch", 40, true),
		choose("line_id", "Packaging line", lines, true),
		number("planned", "Planned packs", "1", true),
		date("due", "Due date", false),
		area("note", "Note", 500, false),
	}
	return p, err
}

func (s *server) orderNew(c *web.Ctx) error {
	p, err := s.orderForm(0)
	if err != nil {
		return err
	}
	return showForm(c, p, map[string]string{"product_id": c.Query("product")})
}

func (s *server) saveOrder(c *web.Ctx, id int64, message string) error {
	p, err := s.orderForm(id)
	if err != nil {
		return err
	}
	return saveForm(c, p, message, func(f *web.Form) (string, error) {
		in := domain.Order{
			Number:    f.Text("number", "Order number", 40, true),
			ProductID: f.ID("product_id", "Product", true),
			Batch:     f.Text("batch", "Batch", 40, true),
			LineID:    f.ID("line_id", "Packaging line", true),
			Planned:   f.Int("planned", "Planned packs", 1, maxNumber, true),
			Due:       f.Date("due", "Due date", false),
			Note:      f.Text("note", "Note", 500, false),
		}
		if !f.OK() {
			return "", nil
		}
		to, err := s.svc.SaveOrder(c.Actor(), id, in)
		return path("/orders/%d", to), err
	})
}

func (s *server) orderCreate(c *web.Ctx) error { return s.saveOrder(c, 0, "Order planned.") }

func (s *server) orderEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.OrderByID(id)
	if err != nil {
		return err
	}
	p, err := s.orderForm(id)
	if err != nil {
		return err
	}
	return showForm(c, p, map[string]string{
		"number": v.Number, "product_id": web.IDString(v.ProductID), "batch": v.Batch, "line_id": web.IDString(v.LineID),
		"planned": whole(v.Planned), "due": web.FormatDate(v.Due), "note": v.Note,
	})
}

func (s *server) orderUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.saveOrder(c, id, "Order changed.")
}

type orderPage struct {
	domain.OrderView
	Issue, Waste, Return form
	Packs, Explain       form
	Causes               map[string]string
}

func lotOptions(rows []domain.LotRow, stock bool) []web.Option {
	out := make([]web.Option, 0, len(rows))
	for _, l := range rows {
		text := l.Material.Label() + ", lot " + l.Number
		if stock {
			text += ", " + l.OnHandText() + " in store"
			if !l.Expiry.IsZero() {
				text += ", use by " + web.FormatDate(l.Expiry)
			}
		}
		out = append(out, web.Option{Value: web.IDString(l.ID), Label: text})
	}
	return out
}

func (s *server) orderView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.OrderByID(id)
	if err != nil {
		return err
	}
	reasons, err := s.listOptions(domain.ListReason)
	if err != nil {
		return err
	}
	amount := []field{
		number("qty", "Quantity", "0", false),
		number("gross", "or gross weight, kg", "0", false),
		number("tare", "Tare, kg", "0", false),
	}
	none := values(nil)
	d := orderPage{OrderView: v, Causes: map[string]string{}}
	for _, o := range causeOptions {
		d.Causes[o.Value] = o.Label
	}
	d.Issue = form{ID: "issue", F: none, Fields: append(append([]field{
		choose("lot_id", "Lot, first to expire on top", lotOptions(v.Lots, true), true)}, amount...), text("note", "Note", 200, false))}
	d.Waste = form{ID: "waste", F: none, Fields: append(append([]field{
		choose("lot_id", "Lot", lotOptions(v.Used, false), true),
		choose("reason_id", "Reason", reasons, true)}, amount...), text("note", "Note", 200, false), check("coded", "Batch data is printed on it"))}
	d.Return = form{ID: "return", F: none, Fields: append(append([]field{
		choose("lot_id", "Lot", lotOptions(v.Used, false), true)}, amount...), text("note", "Note", 200, false), check("coded", "Batch data is printed on it"))}
	counts := map[string]string{}
	if v.Status == domain.OrderEnded {
		counts = map[string]string{"good": whole(v.Good), "samples": whole(v.Samples), "rejected": whole(v.Rejected)}
	}
	d.Packs = form{ID: "packs", F: values(counts), Fields: []field{
		number("good", "Good packs", "0", true), number("samples", "Sample packs", "0", false),
		number("rejected", "Complete packs destroyed", "0", false),
		text("note", "Note", 200, v.Status == domain.OrderEnded),
	}}
	var lines []web.Option
	for _, b := range v.ToExplain() {
		lines = append(lines, web.Option{Value: web.IDString(b.OrderLine.ID), Label: b.Material.Label() + ", " + b.Text(b.Difference())})
	}
	d.Explain = form{ID: "explain", F: none, Fields: []field{
		choose("order_line_id", "Material", lines, true), choose("cause", "Cause", causeOptions, true),
		area("text", "What was checked and found", 1500, true), text("action", "What is done about it", 500, false).wide(),
	}}
	return c.Render("order", "Order "+v.Number, d)
}

// onOrder wraps the small forms of the order page.
func onOrder(c *web.Ctx, message string, do func(id int64, f *web.Form) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, path("/orders/%d", id), message, func(f *web.Form) error { return do(id, f) })
}

var stages = []web.Option{{Value: domain.StageStart, Label: "Start"}, {Value: domain.StageEnd, Label: "End"}}

func (s *server) orderClear(c *web.Ctx) error {
	return onOrder(c, "Line clearance signed. Another person has to check it.", func(id int64, f *web.Form) error {
		stage := f.Choice("stage", "Stage", stages, true)
		note := f.Text("note", "Note", 300, false)
		for _, k := range []string{"check1", "check2", "check3", "check4"} {
			if !f.Bool(k) {
				return fault.Invalid(k, "Every point has to be checked before you sign.")
			}
		}
		if !f.OK() {
			return nil
		}
		return s.svc.Clear(c.Actor(), id, stage, note)
	})
}

func (s *server) orderVerify(c *web.Ctx) error {
	return onOrder(c, "Your check is recorded.", func(id int64, f *web.Form) error {
		stage := f.Choice("stage", "Stage", stages, true)
		note := f.Text("note", "Note", 300, false)
		result := f.Choice("result", "Result", []web.Option{{Value: "ok"}, {Value: "back"}}, true)
		if !f.OK() {
			return nil
		}
		return s.svc.Verify(c.Actor(), id, stage, result == "ok", note)
	})
}

func (s *server) orderStart(c *web.Ctx) error {
	return onOrder(c, "Packing has started.", func(id int64, _ *web.Form) error { return s.svc.Start(c.Actor(), id) })
}

func (s *server) orderPacks(c *web.Ctx) error {
	return onOrder(c, "Pack counts saved.", func(id int64, f *web.Form) error {
		good := f.Int("good", "Good packs", 0, maxNumber, true)
		samples := f.Int("samples", "Sample packs", 0, maxNumber, false)
		rejected := f.Int("rejected", "Complete packs destroyed", 0, maxNumber, false)
		note := f.Text("note", "Note", 200, false)
		if !f.OK() {
			return nil
		}
		return s.svc.End(c.Actor(), id, good, samples, rejected, note)
	})
}

func (s *server) book(c *web.Ctx, kind, message string) error {
	return onOrder(c, message, func(id int64, f *web.Form) error {
		in := domain.EntryInput{
			Kind:  kind,
			LotID: f.ID("lot_id", "Lot", true),
			Qty:   f.Float("qty", "Quantity", 0, maxNumber, false),
			Gross: f.Float("gross", "Gross weight", 0, 100_000, false),
			Tare:  f.Float("tare", "Tare", 0, 100_000, false),
			Note:  f.Text("note", "Note", 200, false),
		}
		if kind != domain.EntryIssue {
			in.Coded = f.Bool("coded")
		}
		if kind == domain.EntryWaste {
			in.ReasonID = f.ID("reason_id", "Reason", true)
		}
		if !f.OK() {
			return nil
		}
		_, _, err := s.svc.Book(c.Actor(), id, in)
		return err
	})
}

func (s *server) orderIssue(c *web.Ctx) error {
	return s.book(c, domain.EntryIssue, "Issued to the line.")
}

func (s *server) orderWaste(c *web.Ctx) error { return s.book(c, domain.EntryWaste, "Waste booked.") }

func (s *server) orderReturn(c *web.Ctx) error {
	return s.book(c, domain.EntryReturn, "Returned to the store.")
}

func (s *server) orderVoid(c *web.Ctx) error {
	return onOrder(c, "Entry taken back.", func(id int64, f *web.Form) error {
		reason := f.Text("reason", "Reason", 200, true)
		if !f.OK() {
			return nil
		}
		return s.svc.Void(c.Actor(), id, pathInt(c, "entry"), reason)
	})
}

func (s *server) orderExplain(c *web.Ctx) error {
	return onOrder(c, "Explanation saved. Another person has to approve it.", func(id int64, f *web.Form) error {
		in := domain.Investigation{
			OrderLineID: f.ID("order_line_id", "Material", true),
			Cause:       f.Choice("cause", "Cause", causeOptions, true),
			Text:        f.Text("text", "What was checked and found", 1500, true),
			Action:      f.Text("action", "What is done about it", 500, false),
		}
		if !f.OK() {
			return nil
		}
		return s.svc.Explain(c.Actor(), id, in)
	})
}

func (s *server) orderReview(c *web.Ctx) error {
	return onOrder(c, "Review recorded.", func(id int64, f *web.Form) error {
		note := f.Text("note", "Note", 300, false)
		result := f.Choice("result", "Result", []web.Option{{Value: "approve"}, {Value: "back"}}, true)
		if !f.OK() {
			return nil
		}
		return s.svc.Review(c.Actor(), id, pathInt(c, "inv"), result == "approve", note)
	})
}

func (s *server) orderClose(c *web.Ctx) error {
	return onOrder(c, "Order closed.", func(id int64, _ *web.Form) error { return s.svc.Close(c.Actor(), id) })
}

func (s *server) orderReopen(c *web.Ctx) error {
	return onOrder(c, "Order reopened.", func(id int64, f *web.Form) error {
		reason := f.Text("reason", "Reason", 300, true)
		if !f.OK() {
			return nil
		}
		return s.svc.Reopen(c.Actor(), id, reason)
	})
}

func (s *server) orderCancel(c *web.Ctx) error {
	return onOrder(c, "Order cancelled.", func(id int64, f *web.Form) error {
		reason := f.Text("reason", "Reason", 300, true)
		if !f.OK() {
			return nil
		}
		return s.svc.Cancel(c.Actor(), id, reason)
	})
}
