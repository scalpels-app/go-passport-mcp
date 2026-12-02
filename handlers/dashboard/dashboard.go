package dashboard

import (
	"go.laravel.com/config"
	"go.laravel.com/web"

	"app/docs"
	"app/models"
)

type page struct {
	Name    string
	MCPURL  string
	Version string
}

func Show(r *web.Request) *web.Response {
	return web.View("dashboard", page{
		Name:    models.CurrentUser(r).Name,
		MCPURL:  config.From(r).App.URL + "/mcp",
		Version: docs.Version,
	})
}
