// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"zenvosoft.com/packaging-material-reconciliation-app/internal/domain"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/auth"
	"zenvosoft.com/packaging-material-reconciliation-app/internal/platform/web"
)

const maxNumber = 1_000_000_000

type server struct {
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)

	app.Page("GET /orders", auth.Viewer, s.orderList)
	app.Page("GET /orders/new", auth.Supervisor, s.orderNew)
	app.Page("POST /orders/new", auth.Supervisor, s.orderCreate)
	app.Page("GET /orders/{id}", auth.Viewer, s.orderView)
	app.Page("GET /orders/{id}/edit", auth.Supervisor, s.orderEdit)
	app.Page("POST /orders/{id}/edit", auth.Supervisor, s.orderUpdate)
	app.Page("POST /orders/{id}/clear", auth.Operator, s.orderClear)
	app.Page("POST /orders/{id}/verify", auth.Operator, s.orderVerify)
	app.Page("POST /orders/{id}/start", auth.Operator, s.orderStart)
	app.Page("POST /orders/{id}/packs", auth.Operator, s.orderPacks)
	app.Page("POST /orders/{id}/issue", auth.Operator, s.orderIssue)
	app.Page("POST /orders/{id}/waste", auth.Operator, s.orderWaste)
	app.Page("POST /orders/{id}/return", auth.Operator, s.orderReturn)
	app.Page("POST /orders/{id}/entries/{entry}/void", auth.Supervisor, s.orderVoid)
	app.Page("POST /orders/{id}/explain", auth.Operator, s.orderExplain)
	app.Page("POST /orders/{id}/investigations/{inv}/review", auth.Supervisor, s.orderReview)
	app.Page("POST /orders/{id}/close", auth.Supervisor, s.orderClose)
	app.Page("POST /orders/{id}/reopen", auth.Supervisor, s.orderReopen)
	app.Page("POST /orders/{id}/cancel", auth.Supervisor, s.orderCancel)

	app.Page("GET /lots", auth.Viewer, s.lotList)
	app.Page("GET /lots/export.csv", auth.Viewer, s.lotExport)
	app.Page("GET /lots/new", auth.Operator, s.lotNew)
	app.Page("POST /lots/new", auth.Operator, s.lotCreate)
	app.Page("GET /lots/{id}", auth.Viewer, s.lotView)
	app.Page("POST /lots/{id}/status", auth.Supervisor, s.lotStatus)
	app.Page("POST /lots/{id}/count", auth.Supervisor, s.lotCount)

	app.Page("GET /materials", auth.Viewer, s.materialList)
	app.Page("GET /materials/new", auth.Supervisor, s.materialNew)
	app.Page("POST /materials/new", auth.Supervisor, s.materialCreate)
	app.Page("GET /materials/{id}", auth.Viewer, s.materialView)
	app.Page("GET /materials/{id}/edit", auth.Supervisor, s.materialEdit)
	app.Page("POST /materials/{id}/edit", auth.Supervisor, s.materialUpdate)

	app.Page("GET /products", auth.Viewer, s.productList)
	app.Page("GET /products/new", auth.Supervisor, s.productNew)
	app.Page("POST /products/new", auth.Supervisor, s.productCreate)
	app.Page("GET /products/{id}", auth.Viewer, s.productView)
	app.Page("GET /products/{id}/edit", auth.Supervisor, s.productEdit)
	app.Page("POST /products/{id}/edit", auth.Supervisor, s.productUpdate)
	app.Page("POST /products/{id}/materials", auth.Supervisor, s.productSetMaterial)
	app.Page("POST /products/{id}/materials/{part}/remove", auth.Supervisor, s.productRemoveMaterial)

	app.Page("GET /lists", auth.Viewer, s.lists)
	app.Page("POST /lists", auth.Supervisor, s.listCreate)
	app.Page("GET /lists/{id}/edit", auth.Supervisor, s.listEdit)
	app.Page("POST /lists/{id}/edit", auth.Supervisor, s.listUpdate)

	app.Page("GET /reports/losses", auth.Viewer, s.lossReport)
	app.Page("GET /reports/losses/export.csv", auth.Viewer, s.lossExport)
	app.Page("GET /reports/results", auth.Viewer, s.resultReport)
	app.Page("GET /reports/results/export.csv", auth.Viewer, s.resultExport)

	app.API("GET /api/v1/orders", auth.Viewer, s.apiOrders)
	app.API("GET /api/v1/orders/{number}", auth.Viewer, s.apiOrder)
	app.API("POST /api/v1/orders/{number}/entries", auth.Operator, s.apiEntry)
	app.API("GET /api/v1/lots", auth.Viewer, s.apiLots)
	app.API("POST /api/v1/lots", auth.Operator, s.apiLotReceive)
}

type dashboardPage struct {
	domain.DashboardData
	Chart []web.Point
}

func (s *server) dashboard(c *web.Ctx) error {
	d, err := s.svc.Dashboard()
	if err != nil {
		return err
	}
	p := dashboardPage{DashboardData: d}
	for _, r := range d.Reasons {
		p.Chart = append(p.Chart, web.Point{Label: r.Label, Value: r.Value, Text: r.Text})
	}
	return c.Render("dashboard", "Dashboard", p)
}
