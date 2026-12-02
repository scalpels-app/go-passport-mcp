// Package passport is a Passport-style OAuth 2.1 authorization server for
// Laravel Go.
//
// It issues opaque, hashed access tokens through the authorization code grant
// with PKCE, lets clients such as MCP clients register themselves (RFC 7591),
// and publishes its metadata (RFC 8414). Protect routes with
// auth.Via(passport.Guard[models.User]).
package passport

import (
	"embed"
	"io/fs"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
)

//go:embed views
var views embed.FS

// Config holds Passport's settings, read from the environment.
type Config struct {
	AccessTokenLifetime  time.Duration
	RefreshTokenLifetime time.Duration
	AuthCodeLifetime     time.Duration
	// Scopes are the scopes clients may ask for. A client that asks for none
	// gets the first one.
	Scopes []string
	// RegistrationsPerHour caps client registrations per IP address, since
	// registration is open to anyone.
	RegistrationsPerHour int
	// TokenRequestsPerMinute caps code exchanges and refreshes per IP address.
	TokenRequestsPerMinute int
	// AuthorizationsPerMinute caps authorization requests per signed-in user.
	AuthorizationsPerMinute int
}

// Passport is the package. Install it with laravel.Options.Packages.
type Passport struct {
	Config Config
}

// New returns the package.
func New() *Passport {
	return &Passport{}
}

// Register installs Passport's tables, consent page, and OAuth routes.
func (p *Passport) Register(app *laravel.Registrar) error {
	env := app.Env()
	scopes := env.List("PASSPORT_SCOPES")
	if len(scopes) == 0 {
		scopes = []string{"mcp:use"}
	}
	p.Config = Config{
		AccessTokenLifetime:     time.Duration(env.Int("PASSPORT_ACCESS_TOKEN_MINUTES", 60)) * time.Minute,
		RefreshTokenLifetime:    time.Duration(env.Int("PASSPORT_REFRESH_TOKEN_DAYS", 30)) * 24 * time.Hour,
		AuthCodeLifetime:        time.Duration(env.Int("PASSPORT_AUTH_CODE_MINUTES", 10)) * time.Minute,
		Scopes:                  scopes,
		RegistrationsPerHour:    env.Int("PASSPORT_REGISTRATIONS_PER_HOUR", 10),
		TokenRequestsPerMinute:  env.Int("PASSPORT_TOKEN_REQUESTS_PER_MINUTE", 30),
		AuthorizationsPerMinute: env.Int("PASSPORT_AUTHORIZATIONS_PER_MINUTE", 30),
	}

	files, err := fs.Sub(views, "views")
	if err != nil {
		return err
	}
	app.Views("passport", files)
	app.Migrations(migrations...)

	cfg := p.Config
	app.Web(func(route *routing.Router, _ *config.Config) {
		route.Middleware(
			auth.Authenticate{},
			middleware.ThrottlePerMinute(cfg.AuthorizationsPerMinute).WithBucket("passport-authorize"),
		).Group(func(route *routing.Router) {
			route.Get("/oauth/authorize", showAuthorization(cfg)).Name("passport.authorizations.show")
			route.Post("/oauth/authorize", storeAuthorization(cfg)).Name("passport.authorizations.store")
		})
	})

	app.Bare(func(route *routing.Router, _ *config.Config) {
		route.Get("/.well-known/oauth-authorization-server", showMetadata(cfg))
		route.Post("/oauth/register", storeClient).
			Middleware(middleware.ThrottlePerHour(cfg.RegistrationsPerHour).WithBucket("passport-register"))
		route.Post("/oauth/token", storeToken(cfg)).
			Middleware(middleware.ThrottlePerMinute(cfg.TokenRequestsPerMinute).WithBucket("passport-token"))
	})

	return nil
}
