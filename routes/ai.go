package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"

	"app/ai"
	"app/models"

	"github.com/scalpels-app/go-passport-mcp/packages/mcp"
	"github.com/scalpels-app/go-passport-mcp/packages/passport"
)

// AI serves MCP servers, like routes/ai.php. These routes run neither the web
// nor the API middleware, so they have no session or CSRF check.
func AI(route *routing.Router, cfg *config.Config) {
	mcp.OAuthRoutes(route, "mcp:use")

	route.Middleware(
		mcp.Challenge{},
		// Before authentication, so floods of bad tokens are capped per IP...
		middleware.ThrottlePerMinute(300).WithBucket("mcp-ip"),
		auth.Via(passport.Guard[models.User]),
		// ...and after it, so each user gets one allowance across clients.
		middleware.ThrottlePerMinute(120).WithBucket("mcp"),
	).Handle("/mcp", ai.Docs().Handler())
}
