// Command packaging-material-reconciliation-app compares the packaging
// material issued to an order with what was packed, wasted and returned.
package main

import (
	"log"

	"zenvosoft.com/packaging-material-reconciliation-app/internal/domain"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/handlers"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/auth"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/web"
	"zenvosoft.com/packaging-material-reconciliation-app/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Packaging Reconciliation",
		Tagline:   "Compare issued, used, wasted and returned packaging material before a batch leaves the line.",
		Accent:    "#0e7490",
		Port:      8114,
		RoleNames: map[string]string{auth.Operator: "Line operator", auth.Supervisor: "Packaging supervisor"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Packaging orders", Path: "/orders", Role: auth.Viewer},
			{Label: "Lots", Path: "/lots", Role: auth.Viewer},
			{Label: "Materials", Path: "/materials", Role: auth.Viewer},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Reconciliation results", Path: "/reports/results", Role: auth.Viewer},
			{Label: "Loss report", Path: "/reports/losses", Role: auth.Viewer},
			{Label: "Lines and reasons", Path: "/lists", Role: auth.Viewer},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
