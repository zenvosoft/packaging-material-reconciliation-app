package handlers

import (
	"zenvosoft.com/packaging-material-reconciliation-app/internal/domain"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/web"
)

var kindOptions = []web.Option{
	{Value: "carton", Label: "Folding carton"},
	{Value: "label", Label: "Label"},
	{Value: "leaflet", Label: "Leaflet"},
	{Value: "foil", Label: "Foil or film on reel"},
	{Value: "bottle", Label: "Bottle, jar or tube"},
	{Value: "closure", Label: "Cap or closure"},
	{Value: "shipper", Label: "Shipper or tray"},
	{Value: "other", Label: "Other"},
}

var unitOptions = []web.Option{
	{Value: domain.UnitPieces, Label: "Pieces"},
	{Value: domain.UnitMetres, Label: "Metres"},
	{Value: domain.UnitKilos, Label: "Kilograms"},
}

var activeOptions = []web.Option{{Value: "active", Label: "In use"}, {Value: "inactive", Label: "Not in use"}}

var lotStateOptions = []web.Option{
	{Value: "stock", Label: "With stock"},
	{Value: domain.LotQuarantine, Label: "Quarantine"},
	{Value: domain.LotReleased, Label: "Released"},
	{Value: domain.LotBlocked, Label: "Blocked"},
	{Value: "expired", Label: "Expired"},
}

type materialListPage struct {
	Search form
	Rows   []domain.Material
	Pager  web.Pager
}

func (s *server) materialList(c *web.Ctx) error {
	rows, err := s.svc.Materials(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	d := materialListPage{Search: form{ID: "s", F: values(filters(c, "q", "state")), Fields: []field{
		{Name: "q", Label: "Code or name", Kind: "search"}, choose("state", "State", activeOptions, false),
	}}}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("materials", "Materials", d)
}

type materialPage struct {
	domain.MaterialView
	KindName string
}

func (s *server) materialView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.MaterialByID(id)
	if err != nil {
		return err
	}
	return c.Render("material", v.Label(), materialPage{MaterialView: v, KindName: label(kindOptions, v.Kind)})
}

func materialForm(id int64) formPage {
	p := formPage{Title: "Add material", Action: "/materials/new", Back: "/materials", Submit: "Save"}
	p.Fields = []field{
		text("code", "Material code", 40, true),
		text("name", "Name", 120, true).wide(),
		choose("kind", "Kind", kindOptions, true),
		choose("unit", "Counted in", unitOptions, true),
		number("grams", "Weight of one piece or metre, g", "0", false).hint("Lets you count returns and waste on a scale. 0 = not used."),
		number("cost", "Cost per unit", "0", false),
		number("low", "Lowest accepted reconciliation, %", "0", true).hint("Take the limits from your own procedure."),
		number("high", "Highest accepted reconciliation, %", "100", true),
		number("std_waste", "Planned waste, %", "0", false).hint("Percent of the use in good packs."),
		check("printed", "Printed material (carries text or artwork)"),
	}
	if id != 0 {
		p.Title, p.Action, p.Back = "Edit material", path("/materials/%d/edit", id), path("/materials/%d", id)
		p.Intro = "New limits and costs apply to orders that are planned from now on."
		p.Fields = append(p.Fields, check("active", "In use"))
	}
	return p
}

func (s *server) materialNew(c *web.Ctx) error {
	return showForm(c, materialForm(0), map[string]string{"unit": domain.UnitPieces, "low": "99", "high": "101"})
}

func (s *server) saveMaterial(c *web.Ctx, id int64, message string) error {
	return saveForm(c, materialForm(id), message, func(f *web.Form) (string, error) {
		in := domain.Material{
			Code: f.Text("code", "Material code", 40, true), Name: f.Text("name", "Name", 120, true),
			Kind: f.Choice("kind", "Kind", kindOptions, true), Unit: f.Choice("unit", "Counted in", unitOptions, true),
			Grams: f.Float("grams", "Weight of one unit", 0, 1_000_000, false), Cost: f.Float("cost", "Cost per unit", 0, maxNumber, false),
			Low: f.Float("low", "Lowest accepted reconciliation", 0, 100, true), High: f.Float("high", "Highest accepted reconciliation", 100, 200, true),
			StdWaste: f.Float("std_waste", "Planned waste", 0, 100, false), Printed: f.Bool("printed"), Active: f.Bool("active"),
		}
		if !f.OK() {
			return "", nil
		}
		to, err := s.svc.SaveMaterial(c.Actor(), id, in)
		return path("/materials/%d", to), err
	})
}

func (s *server) materialCreate(c *web.Ctx) error { return s.saveMaterial(c, 0, "Material added.") }

func (s *server) materialEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.MaterialByID(id)
	if err != nil {
		return err
	}
	return showForm(c, materialForm(id), map[string]string{
		"code": v.Code, "name": v.Name, "kind": v.Kind, "unit": v.Unit, "grams": num(v.Grams), "cost": num(v.Cost), "low": num(v.Low),
		"high": num(v.High), "std_waste": num(v.StdWaste), "printed": web.Checked(v.Printed), "active": web.Checked(v.Active),
	})
}

func (s *server) materialUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.saveMaterial(c, id, "Material saved.")
}

type lotListPage struct {
	Search form
	Rows   []domain.LotRow
	Pager  web.Pager
	Export string
}

func (s *server) lotList(c *web.Ctx) error {
	rows, err := s.svc.Lots(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	d := lotListPage{Export: export(c, "/lots/export.csv"), Search: form{ID: "s", F: values(filters(c, "q", "state")), Fields: []field{
		{Name: "q", Label: "Material, lot, supplier or artwork", Kind: "search"}, choose("state", "State", lotStateOptions, false),
	}}}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("lots", "Lots in the packaging store", d)
}

func (s *server) lotExport(c *web.Ctx) error {
	rows, err := s.svc.Lots(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{r.Material.Code, r.Material.Name, r.Number, r.Supplier, r.Artwork, web.FormatDate(r.Expiry),
			r.StatusText(), num(r.Received), num(r.OnHand), r.Material.Unit})
	}
	return c.CSV("lots.csv", []string{"material", "name", "lot", "supplier", "artwork", "expiry", "state", "received", "on_hand", "unit"}, out)
}

func (s *server) lotForm() (formPage, error) {
	p := formPage{Title: "Receive a lot", Action: "/lots/new", Back: "/lots", Submit: "Book into stock",
		Intro: "A new lot waits in quarantine until a supervisor releases it. A second delivery of a lot is added to it."}
	list, err := s.svc.Materials("", "active")
	options := make([]web.Option, 0, len(list))
	for _, m := range list {
		options = append(options, web.Option{Value: m.Code, Label: m.Label() + " (" + m.Unit + ")"})
	}
	p.Fields = []field{
		choose("material", "Material", options, true), text("number", "Lot number", 60, true), number("qty", "Quantity received", "0", true),
		text("supplier", "Supplier", 80, false), text("artwork", "Artwork version", 40, false),
		date("expiry", "Use by", false), text("note", "Delivery note", 80, false),
	}
	return p, err
}

func (s *server) lotNew(c *web.Ctx) error {
	p, err := s.lotForm()
	if err != nil {
		return err
	}
	return showForm(c, p, map[string]string{"material": c.Query("material")})
}

func (s *server) lotCreate(c *web.Ctx) error {
	p, err := s.lotForm()
	if err != nil {
		return err
	}
	return saveForm(c, p, "Lot booked into stock.", func(f *web.Form) (string, error) {
		material := f.Text("material", "Material", 40, true)
		note := f.Text("note", "Delivery note", 80, false)
		in := domain.Lot{
			Number: f.Text("number", "Lot number", 60, true), Received: f.Float("qty", "Quantity received", 0, maxNumber, true),
			Supplier: f.Text("supplier", "Supplier", 80, false), Artwork: f.Text("artwork", "Artwork version", 40, false),
			Expiry: f.Date("expiry", "Use by", false),
		}
		if !f.OK() {
			return "", nil
		}
		id, err := s.svc.ReceiveLot(c.Actor(), material, in, note)
		return path("/lots/%d", id), err
	})
}

type lotPage struct {
	domain.LotView
	Shown  []domain.Movement
	Pager  web.Pager
	Status form
	Count  form
}

func (s *server) lotView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.LotByID(id)
	if err != nil {
		return err
	}
	d := lotPage{LotView: v}
	d.Shown, d.Pager = web.Paginate(c, v.Movements, 25)
	d.Status = form{ID: "status", F: values(nil), Fields: []field{
		choose("status", "New state", lotStateOptions[1:4], true), text("note", "Reason or test report", 200, true),
	}}
	d.Count = form{ID: "count", F: values(nil), Fields: []field{
		number("counted", "Counted quantity", "0", true), text("reason", "Reason for a difference", 200, true),
	}}
	return c.Render("lot", v.Material.Code+" lot "+v.Number, d)
}

func (s *server) lotStatus(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, path("/lots/%d", id), "State changed.", func(f *web.Form) error {
		status, note := f.Text("status", "New state", 20, true), f.Text("note", "Reason", 200, true)
		if !f.OK() {
			return nil
		}
		return s.svc.SetLotStatus(c.Actor(), id, status, note)
	})
}

func (s *server) lotCount(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, path("/lots/%d", id), "Count booked.", func(f *web.Form) error {
		expected, counted := f.Float("expected", "Stock", 0, maxNumber, true), f.Float("counted", "Counted quantity", 0, maxNumber, true)
		reason := f.Text("reason", "Reason", 200, true)
		if !f.OK() {
			return nil
		}
		return s.svc.CountLot(c.Actor(), id, expected, counted, reason)
	})
}

type productListPage struct {
	Search form
	Rows   []domain.ProductRow
	Pager  web.Pager
}

func (s *server) productList(c *web.Ctx) error {
	rows, err := s.svc.Products(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	d := productListPage{Search: form{ID: "s", F: values(filters(c, "q", "state")), Fields: []field{
		{Name: "q", Label: "Code or name", Kind: "search"}, choose("state", "State", activeOptions, false),
	}}}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("products", "Products", d)
}

type productPage struct {
	domain.ProductView
	Add form
}

func (s *server) productView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ProductByID(id)
	if err != nil {
		return err
	}
	list, err := s.svc.Materials("", "active")
	if err != nil {
		return err
	}
	options := make([]web.Option, 0, len(list))
	for _, m := range list {
		options = append(options, web.Option{Value: web.IDString(m.ID), Label: m.Label() + " (" + m.Unit + ")"})
	}
	return c.Render("product", v.Label(), productPage{ProductView: v, Add: form{ID: "add", F: values(map[string]string{"qty": "1", "per": "1"}), Fields: []field{
		choose("material_id", "Material", options, true), number("qty", "Quantity", "0", true), number("per", "for every … packs", "1", true),
	}}})
}

func productForm(id int64) formPage {
	p := formPage{Title: "Add product", Action: "/products/new", Back: "/products", Submit: "Save", form: form{Fields: []field{
		text("code", "Product code", 40, true), text("name", "Name", 120, true).wide(),
	}}}
	if id != 0 {
		p.Title, p.Action, p.Back = "Edit product", path("/products/%d/edit", id), path("/products/%d", id)
		p.Fields = append(p.Fields, check("active", "In use"))
	}
	return p
}

func (s *server) productNew(c *web.Ctx) error { return showForm(c, productForm(0), nil) }

func (s *server) saveProduct(c *web.Ctx, id int64, message string) error {
	return saveForm(c, productForm(id), message, func(f *web.Form) (string, error) {
		in := domain.Product{Code: f.Text("code", "Product code", 40, true), Name: f.Text("name", "Name", 120, true), Active: f.Bool("active")}
		if !f.OK() {
			return "", nil
		}
		to, err := s.svc.SaveProduct(c.Actor(), id, in)
		return path("/products/%d", to), err
	})
}

func (s *server) productCreate(c *web.Ctx) error {
	return s.saveProduct(c, 0, "Product added. Now add its materials.")
}

func (s *server) productEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ProductByID(id)
	if err != nil {
		return err
	}
	return showForm(c, productForm(id), map[string]string{"code": v.Code, "name": v.Name, "active": web.Checked(v.Active)})
}

func (s *server) productUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.saveProduct(c, id, "Product saved.")
}

func (s *server) productSetMaterial(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, path("/products/%d", id), "Pack structure saved.", func(f *web.Form) error {
		material, qty := f.ID("material_id", "Material", true), f.Float("qty", "Quantity", 0, 1_000_000, true)
		per := f.Int("per", "Packs", 1, 1_000_000, true)
		if !f.OK() {
			return nil
		}
		return s.svc.SetComponent(c.Actor(), id, material, qty, per)
	})
}

func (s *server) productRemoveMaterial(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, path("/products/%d", id), "Material removed.", func(*web.Form) error {
		return s.svc.RemoveComponent(c.Actor(), id, pathInt(c, "part"))
	})
}

type listsPage struct {
	Lines, Reasons []domain.ListEntry
	Add            form
}

var listKinds = []web.Option{{Value: domain.ListLine, Label: "Packaging line"}, {Value: domain.ListReason, Label: "Waste reason"}}

func (s *server) lists(c *web.Ctx) error {
	lines, err := s.svc.List(domain.ListLine, false)
	if err != nil {
		return err
	}
	reasons, err := s.svc.List(domain.ListReason, false)
	if err != nil {
		return err
	}
	return c.Render("lists", "Lines and waste reasons", listsPage{Lines: lines, Reasons: reasons, Add: form{ID: "add", F: values(nil), Fields: []field{
		choose("kind", "List", listKinds, true), text("code", "Code", 20, true), text("name", "Name", 80, true),
	}}})
}

func (s *server) listCreate(c *web.Ctx) error {
	return act(c, "/lists", "Entry added.", func(f *web.Form) error {
		in := domain.ListEntry{Kind: f.Choice("kind", "List", listKinds, true), Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 80, true)}
		if !f.OK() {
			return nil
		}
		return s.svc.SaveList(c.Actor(), 0, in)
	})
}

func listForm(id int64) formPage {
	return formPage{Title: "Edit entry", Action: path("/lists/%d/edit", id), Back: "/lists", Submit: "Save", form: form{Fields: []field{
		text("code", "Code", 20, true), text("name", "Name", 80, true), check("active", "In use"),
	}}}
}

func (s *server) listEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	e, err := s.svc.ListByID(id)
	if err != nil {
		return err
	}
	return showForm(c, listForm(id), map[string]string{"code": e.Code, "name": e.Name, "active": web.Checked(e.Active)})
}

func (s *server) listUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return saveForm(c, listForm(id), "Entry saved.", func(f *web.Form) (string, error) {
		in := domain.ListEntry{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 80, true), Active: f.Bool("active")}
		if !f.OK() {
			return "", nil
		}
		return "/lists", s.svc.SaveList(c.Actor(), id, in)
	})
}
