package mcp

import (
	"net/http"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// OAuthRoutes publishes the protected resource metadata (RFC 9728) that points
// MCP clients at the authorization server, like Mcp::oauthRoutes(). The
// authorization server is the application itself, and scopes are the scopes
// clients should ask for.
func OAuthRoutes(route *routing.Router, scopes ...string) {
	metadata := func(r *web.Request) *web.Response {
		app := strings.TrimSuffix(config.From(r).App.URL, "/")
		resource := strings.TrimPrefix(r.URL.Path, "/.well-known/oauth-protected-resource")

		return web.JSON(map[string]any{
			"resource":                 app + resource,
			"authorization_servers":    []string{app},
			"bearer_methods_supported": []string{"header"},
			"scopes_supported":         scopes,
		})
	}

	route.Get("/.well-known/oauth-protected-resource", metadata)
	route.Get("/.well-known/oauth-protected-resource/{resource...}", metadata)
}

// Challenge answers unauthenticated MCP requests with a 401 and the
// WWW-Authenticate header that tells the client where to start OAuth. Put it
// before the authentication middleware.
type Challenge struct{}

func (Challenge) Handle(r *web.Request, next web.Next) *web.Response {
	// An MCP endpoint is never a browser page, so authentication must answer
	// 401 rather than redirect to the login page...
	if !r.WantsJSON() {
		r.Header.Set("Accept", "application/json, text/event-stream")
	}

	res := next(r)
	if res.Status == http.StatusUnauthorized {
		metadata := strings.TrimSuffix(config.From(r).App.URL, "/") + "/.well-known/oauth-protected-resource" + r.URL.Path
		res.Header.Set("WWW-Authenticate", `Bearer resource_metadata="`+metadata+`"`)
	}

	return res
}
