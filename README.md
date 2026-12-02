# go-passport-mcp

An MCP server for the Laravel Go docs, built with Laravel Go v0.1.0, with a Passport-style OAuth server so any MCP client can sign in as a user. It's the Laravel Go twin of [rust-passport-mcp](https://github.com/scalpels-app/rust-passport-mcp): two inline packages under `packages/`, each its own Go module so they could later be split into their own repositories.

| Package | Module | What it does |
|---|---|---|
| `packages/passport` | `…/packages/passport` | OAuth 2.1 authorization server as a Laravel Go package: dynamic client registration (RFC 7591), authorization code + PKCE (S256 only), rotating refresh tokens, server metadata (RFC 8414), a consent page, and `passport.Guard[User]` for `auth.Via`. Tokens, codes and client secrets are stored as SHA-256 hashes. |
| `packages/mcp` | `…/packages/mcp` | Laravel-MCP-style servers on the official Go SDK (`modelcontextprotocol/go-sdk`): `mcp.NewServer(..).Tool(..)`, `mcp.NewTool` (input schema from the input struct), per-request tool visibility (`When`, like `shouldRegister`), streamed progress (`r.Progress(..)` turns the response into `text/event-stream` when the client sends a `progressToken`), protected resource metadata (RFC 9728) and the `401` + `WWW-Authenticate` challenge MCP clients use to find the authorization server. |

Laravel Go has no MCP support of its own, so the package mounts the SDK's `http.Handler` with `route.Handle` behind Laravel middleware (`routes/ai.go`). Tools get the HTTP request's context, so `auth.User`, models, and queries work in them as in a handler.

Tools (`ai/`):

- `search-docs` searches the Laravel Go guides, streaming a progress notification per guide when the client sends a `progressToken`.
- `read-doc` reads one section, or a guide's table of contents.
- `who-am-i` shows the signed-in user and token scopes.
- `team-stats` is only listed for (and callable by) admins and queries the database.

`docs/guides` holds the guides shipped inside the `go.laravel.com` version in `go.mod`, embedded in the binary. Refresh them with `go generate ./docs` after an upgrade; a test fails when they don't match.

## Connect

```shell
claude mcp add --transport http laravel-go-docs https://<your-domain>/mcp
```

The client registers itself, opens the consent page in a browser (sign up at `/register` first), then calls tools as you.

## Run

```shell
cp .env.example .env              # point DATABASE_URL at Postgres
go build -o app .
./app key:generate
./app migrate
./app db:seed                     # test@example.com / password (an admin), or sign up at /register
./app
```

## Test

```shell
go test ./...
```

`tests/feature/oauth_mcp_test.go` covers discovery, registration, consent, PKCE, single-use and expiring codes, refresh rotation, redirect URI checks, hashed storage, per-user tool lists, streaming, rate limits, and `users:make-admin`.

## Rate limits

| Route | Limit | Keyed by |
|---|---|---|
| `POST /login` | 5 per minute | IP |
| `POST /register` | 5 per hour | IP |
| `POST /oauth/register` | 10 per hour (`PASSPORT_REGISTRATIONS_PER_HOUR`) | IP |
| `POST /oauth/token` | 30 per minute (`PASSPORT_TOKEN_REQUESTS_PER_MINUTE`) | IP |
| `/oauth/authorize` | 30 per minute (`PASSPORT_AUTHORIZATIONS_PER_MINUTE`) | user |
| `/mcp` | 300 per minute before authentication, then 120 per minute | IP, then user |

Counters live in the cache, so production needs a shared store: `CACHE_STORE=database` (the cache tables are migrated).

## Admin

`./app users:make-admin someone@example.com` makes that user the only administrator.

## Laravel Cloud

- Build command: `go build -o app .`
- Deploy command: `./app migrate --force`
- Attach a Postgres database (Cloud injects `DATABASE_URL`) and set `SESSION_DRIVER=database`, `CACHE_STORE=database`, and `APP_URL` to the environment's domain. `APP_URL` matters: it's the OAuth issuer and the URL in the `claude mcp add` command.

## Known limits

- The packages have no tests of their own yet; the app's tests cover both.
- No token revocation endpoint, client management UI, or personal access tokens.
- MCP is stateless: each POST is answered with JSON, or an SSE stream when the client asks for progress. There is no standing `GET` stream.
