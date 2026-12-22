package handlers

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"time"

	"zenvosoft.com/packaging-material-reconciliation-app/internal/domain"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/fault"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/web"
)

// field describes one input of a form. The template "fields" draws it.
type field struct {
	Name, Label string
	Kind        string // text, number, date, search, choose, area or check
	Required    bool
	Max         int // longest text
	Min         string
	Step        string
	Hint        string
	Options     []web.Option
	Wide        bool
}

// form is a group of fields with their values.
type form struct {
	ID     string // makes the element IDs of several forms on a page unique
	F      *web.Form
	Fields []field
}

// formPage is the data of a page that holds a single form.
type formPage struct {
	form
	Title, Intro, Action, Back, Submit string
}

func text(name, label string, max int, required bool) field {
	return field{Name: name, Label: label, Kind: "text", Max: max, Required: required}
}

func number(name, label, min string, required bool) field {
	return field{Name: name, Label: label, Kind: "number", Min: min, Step: "any", Required: required}
}

func date(name, label string, required bool) field {
	return field{Name: name, Label: label, Kind: "date", Required: required}
}

func choose(name, label string, options []web.Option, required bool) field {
	return field{Name: name, Label: label, Kind: "choose", Options: options, Required: required}
}

func area(name, label string, max int, required bool) field {
	return field{Name: name, Label: label, Kind: "area", Max: max, Required: required, Wide: true}
}

func check(name, label string) field {
	return field{Name: name, Label: label, Kind: "check", Wide: true}
}

func (f field) hint(s string) field { f.Hint = s; return f }

func (f field) wide() field { f.Wide = true; return f }

// values prefills a form.
func values(kv map[string]string) *web.Form { return web.NewForm(kv) }

// showForm renders a form page.
func showForm(c *web.Ctx, p formPage, prefill map[string]string) error {
	p.ID, p.F = "f", values(prefill)
	return c.Render("form", p.Title, p)
}

// saveForm reads the form, saves it and moves on. save returns the next page;
// it must do nothing when the form has errors.
func saveForm(c *web.Ctx, p formPage, message string, save func(f *web.Form) (string, error)) error {
	p.ID, p.F = "f", c.Form()
	next, err := save(p.F)
	if err != nil && !p.F.Absorb(err) {
		return err
	}
	if p.F.OK() {
		return c.Redirect(next, "ok", message)
	}
	return c.RenderInvalid("form", p.Title, p)
}

// act runs a small form or button of another page. Problems are shown there.
func act(c *web.Ctx, next, message string, do func(f *web.Form) error) error {
	f := c.Form()
	if err := do(f); err != nil {
		return err
	}
	if err := formFault(f); err != nil {
		return err
	}
	return c.Redirect(next, "ok", message)
}

// formFault turns the errors of a small form into one message.
func formFault(f *web.Form) error {
	if f.OK() {
		return nil
	}
	messages := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		messages = append(messages, m)
	}
	sort.Strings(messages)
	return fault.Invalid("", "%s", messages[0])
}

func queryDate(c *web.Ctx, name string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// period reads the calendar dates from and to, by default the last 30 days.
// end is the first moment after the period.
func period(c *web.Ctx) (from, to, end time.Time) {
	if to = queryDate(c, "to"); to.IsZero() {
		to = domain.Today()
	}
	if from = queryDate(c, "from"); from.IsZero() || from.After(to) {
		from = to.AddDate(0, 0, -29)
	}
	return from, to, to.AddDate(0, 0, 1)
}

// filters keeps the search fields of a list.
func filters(c *web.Ctx, names ...string) map[string]string {
	v := map[string]string{}
	for _, n := range names {
		v[n] = c.Query(n)
	}
	return v
}

func export(c *web.Ctx, path string) string {
	q := c.R.URL.Query()
	q.Del("page")
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// pathInt reads a numeric path parameter other than {id}.
func pathInt(c *web.Ctx, name string) int64 {
	n, _ := strconv.ParseInt(c.R.PathValue(name), 10, 64)
	return n
}

func num(v float64) string { return web.FormatFloat(v) }

func whole(n int64) string { return strconv.FormatInt(n, 10) }

func money(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func path(format string, a ...any) string { return fmt.Sprintf(format, a...) }

func query(v string) string { return url.QueryEscape(v) }

func label(options []web.Option, value string) string {
	for _, o := range options {
		if o.Value == value {
			return o.Label
		}
	}
	return value
}

// stamp formats a time for exports and the API; zero gives "".
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
