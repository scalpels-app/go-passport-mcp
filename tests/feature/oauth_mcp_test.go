package feature_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/database/factories"
	"app/docs"
	"app/models"
	"app/tests"
)

const (
	redirectURI = "http://127.0.0.1:33418/callback"
	verifier    = "dBjftJeZ4CVP-mJ92K9mJ6tYfTnq9pS3zPkNWcR0nE8xbQ"
)

const appURL = "http://example.com"

func challenge() string {
	sum := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type registered struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

type tokens struct {
	TokenType    string `json:"token_type"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

func register(t *testing.T, client *laraveltest.Client) string {
	t.Helper()

	return client.PostJSON("/oauth/register", map[string]any{
		"client_name":   "Claude Code (test)",
		"redirect_uris": []string{redirectURI},
	}).AssertCreated().JSON[registered]().ClientID
}

func authorizeQuery(clientID string) url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {challenge()},
		"code_challenge_method": {"S256"},
		"scope":                 {"mcp:use"},
		"state":                 {"xyz"},
	}
}

// approve signs user in, approves the client, and returns the code it got.
func approve(t *testing.T, client *laraveltest.Client, user *models.User, clientID string) string {
	t.Helper()

	query := authorizeQuery(clientID)
	client.ActingAs(user).Get("/oauth/authorize?" + query.Encode()).AssertOK().AssertSee("Claude Code (test)")

	query.Set("decision", "approve")
	res := client.ActingAs(user).WithoutRedirects().Post("/oauth/authorize", query).AssertFound()

	location, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := location.Scheme + "://" + location.Host + location.Path; got != redirectURI {
		t.Fatalf("redirected to %s, want %s", got, redirectURI)
	}
	if location.Query().Get("state") != "xyz" || location.Query().Get("iss") == "" {
		t.Fatalf("callback lacks state or iss: %s", location)
	}

	return location.Query().Get("code")
}

func exchange(client *laraveltest.Client, clientID, code string) *webtest.Response {
	return client.Post("/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	})
}

// signIn runs the whole OAuth flow for user and returns its tokens.
func signIn(t *testing.T, client *laraveltest.Client, user *models.User) tokens {
	t.Helper()

	clientID := register(t, client)
	code := approve(t, client, user, clientID)

	return exchange(client, clientID, code).AssertOK().JSON[tokens]()
}

func call(client *laraveltest.Client, token, method string, params any) *webtest.Response {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})

	return client.WithToken(token).
		WithHeader("Accept", "application/json, text/event-stream").
		PostBody("/mcp", "application/json", body)
}

type rpc struct {
	Result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Text string `json:"text"`
		} `json:"content"`
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	} `json:"result"`
}

func toolNames(t *testing.T, res *webtest.Response) []string {
	t.Helper()

	var names []string
	for _, tool := range res.AssertOK().JSON[rpc]().Result.Tools {
		names = append(names, tool.Name)
	}

	slices.Sort(names)

	return names
}

func TestMCPClientsDiscoverTheAuthorizationServer(t *testing.T) {
	client := tests.New(t)

	res := client.PostBody("/mcp", "application/json", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)).AssertUnauthorized()
	metadata := appURL + "/.well-known/oauth-protected-resource/mcp"
	res.AssertHeader("WWW-Authenticate", `Bearer resource_metadata="`+metadata+`"`)

	client.GetJSON("/.well-known/oauth-protected-resource/mcp").AssertOK().
		AssertJSONPath("scopes_supported", []any{"mcp:use"})
	client.GetJSON("/.well-known/oauth-authorization-server").AssertOK().
		AssertJSONPath("code_challenge_methods_supported", []any{"S256"})
}

func TestTheOAuthFlowGivesAnMCPClientTheUsersTools(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	issued := signIn(t, client, &user)
	if issued.TokenType != "Bearer" || issued.Scope != "mcp:use" || issued.ExpiresIn != 3600 || issued.RefreshToken == "" {
		t.Fatalf("unexpected tokens: %+v", issued)
	}

	init := call(client, issued.AccessToken, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"},
	}).AssertOK().JSON[rpc]()
	if init.Result.ServerInfo.Name != "Laravel Go Docs" || !strings.Contains(init.Result.Instructions, docs.Version) {
		t.Fatalf("unexpected initialize result: %+v", init.Result)
	}

	if names := toolNames(t, call(client, issued.AccessToken, "tools/list", map[string]any{})); strings.Join(names, ",") != "read-doc,search-docs,who-am-i" {
		t.Fatalf("a member sees %v", names)
	}

	// The tool reads the user from the request's context, which auth.Via filled
	// from the access token...
	whoami := call(client, issued.AccessToken, "tools/call", map[string]any{"name": "who-am-i", "arguments": map[string]any{}}).AssertOK().JSON[rpc]()
	if whoami.Result.StructuredContent["email"] != user.Email || fmt.Sprint(whoami.Result.StructuredContent["scopes"]) != "[mcp:use]" {
		t.Fatalf("who-am-i answered %+v", whoami.Result.StructuredContent)
	}

	hidden := call(client, issued.AccessToken, "tools/call", map[string]any{"name": "team-stats", "arguments": map[string]any{}})
	if body := hidden.Body; !strings.Contains(body, "error") || strings.Contains(body, `"users"`) {
		t.Fatalf("a member could call team-stats: %s", body)
	}
}

func TestAdminsSeeAndCallTeamStats(t *testing.T) {
	client := tests.New(t)
	admin := client.Create(factories.User.State(factories.Admin))
	client.CreateMany(2, factories.User)

	issued := signIn(t, client, &admin)

	if names := toolNames(t, call(client, issued.AccessToken, "tools/list", map[string]any{})); strings.Join(names, ",") != "read-doc,search-docs,team-stats,who-am-i" {
		t.Fatalf("an admin sees %v", names)
	}

	stats := call(client, issued.AccessToken, "tools/call", map[string]any{"name": "team-stats", "arguments": map[string]any{}}).AssertOK().JSON[rpc]()
	if stats.Result.StructuredContent["users"] != float64(3) {
		t.Fatalf("team-stats answered %+v", stats.Result.StructuredContent)
	}
}

func TestSearchDocsStreamsProgressWhenAsked(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	issued := signIn(t, client, &user)

	plain := call(client, issued.AccessToken, "tools/call", map[string]any{
		"name": "search-docs", "arguments": map[string]any{"query": "remembering users", "limit": 3},
	}).AssertOK()
	if !strings.HasPrefix(plain.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("a call without a progress token answered %s", plain.Header.Get("Content-Type"))
	}
	results := plain.JSON[rpc]().Result.StructuredContent["results"].([]any)
	if len(results) != 3 || results[0].(map[string]any)["anchor"] != "remembering-users" {
		t.Fatalf("unexpected results: %v", results)
	}

	streamed := call(client, issued.AccessToken, "tools/call", map[string]any{
		"name": "search-docs", "arguments": map[string]any{"query": "durable workflow sleep"}, "_meta": map[string]any{"progressToken": "p1"},
	}).AssertOK()
	if !strings.HasPrefix(streamed.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("a call with a progress token answered %s", streamed.Header.Get("Content-Type"))
	}
	if got := strings.Count(streamed.Body, "notifications/progress"); got != len(docs.Guides) {
		t.Fatalf("got %d progress events, want one per guide (%d)", got, len(docs.Guides))
	}
	if last := strings.LastIndex(streamed.Body, "notifications/progress"); last > strings.Index(streamed.Body, `"result"`) {
		t.Fatal("the result arrived before the progress")
	}
}

func TestMCPRejectsOtherHosts(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	issued := signIn(t, client, &user)

	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	send := func(host string) *webtest.Response {
		request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
		request.Host = host
		// As behind a proxy on the same machine, the connection is on loopback...
		local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8000}
		request = request.WithContext(context.WithValue(request.Context(), http.LocalAddrContextKey, local))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")

		return client.WithToken(issued.AccessToken).Do(request)
	}

	send("evil.example.net").AssertForbidden()
	send("example.com").AssertOK()
}

func TestReadDocReadsASection(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	issued := signIn(t, client, &user)

	section := call(client, issued.AccessToken, "tools/call", map[string]any{
		"name": "read-doc", "arguments": map[string]any{"guide": "deployment", "anchor": "deploying-to-laravel-cloud"},
	}).AssertOK().JSON[rpc]()
	if text := section.Result.Content[0].Text; !strings.Contains(text, "./app migrate --force") || !strings.Contains(text, "https://laravel.com/go/docs/deployment#deploying-to-laravel-cloud") {
		t.Fatalf("read-doc answered %q", text)
	}

	missing := call(client, issued.AccessToken, "tools/call", map[string]any{
		"name": "read-doc", "arguments": map[string]any{"guide": "nope"},
	}).AssertOK().JSON[rpc]()
	if !missing.Result.IsError {
		t.Fatal("an unknown guide wasn't an error")
	}
}

func TestCodesAreSingleUseAndNeedTheVerifier(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	clientID := register(t, client)

	code := approve(t, client, &user, clientID)
	client.Post("/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code},
		"redirect_uri": {redirectURI}, "code_verifier": {"wrong-verifier"},
	}).AssertBadRequest().AssertJSONPath("error", "invalid_grant")

	exchange(client, clientID, code).AssertOK()
	exchange(client, clientID, code).AssertBadRequest().AssertJSONPath("error", "invalid_grant")

	expiring := approve(t, client, &user, clientID)
	client.Travel(11 * time.Minute)
	exchange(client, clientID, expiring).AssertBadRequest()
}

func TestRefreshTokensRotate(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	clientID := register(t, client)
	issued := exchange(client, clientID, approve(t, client, &user, clientID)).AssertOK().JSON[tokens]()

	refresh := func(token string) *webtest.Response {
		return client.Post("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {token}})
	}

	rotated := refresh(issued.RefreshToken).AssertOK().JSON[tokens]()
	refresh(issued.RefreshToken).AssertBadRequest()

	call(client, issued.AccessToken, "tools/list", map[string]any{}).AssertUnauthorized()
	call(client, rotated.AccessToken, "tools/list", map[string]any{}).AssertOK()

	client.Travel(61 * time.Minute)
	call(client, rotated.AccessToken, "tools/list", map[string]any{}).AssertUnauthorized()
}

func TestAuthorizationRejectsUnknownRedirects(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	clientID := register(t, client)

	query := authorizeQuery(clientID)
	query.Set("redirect_uri", "https://evil.example.com/callback")
	client.ActingAs(&user).Get("/oauth/authorize?" + query.Encode()).AssertBadRequest().AssertSee("redirect URI")

	client.PostJSON("/oauth/register", map[string]any{"redirect_uris": []string{"http://evil.example.com/cb"}}).
		AssertBadRequest().AssertJSONPath("error", "invalid_redirect_uri")

	noPKCE := authorizeQuery(clientID)
	noPKCE.Del("code_challenge")
	location := client.ActingAs(&user).WithoutRedirects().Get("/oauth/authorize?" + noPKCE.Encode()).AssertFound().Header.Get("Location")
	if !strings.Contains(location, "error=invalid_request") {
		t.Fatalf("missing PKCE redirected to %s", location)
	}

	query.Set("decision", "approve")
	client.ActingAs(&user).Post("/oauth/authorize", query).AssertBadRequest()
	client.AssertDatabaseCount("oauth_auth_codes", 0)

	denied := authorizeQuery(clientID)
	denied.Set("decision", "deny")
	location = client.ActingAs(&user).WithoutRedirects().Post("/oauth/authorize", denied).AssertFound().Header.Get("Location")
	if !strings.Contains(location, "error=access_denied") {
		t.Fatalf("denying redirected to %s", location)
	}
}

func TestSecretsAndTokensAreStoredHashed(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	confidential := client.PostJSON("/oauth/register", map[string]any{
		"client_name": "Claude Code (test)", "redirect_uris": []string{redirectURI}, "token_endpoint_auth_method": "client_secret_post",
	}).AssertCreated().JSON[registered]()
	client.AssertDatabaseMissing("oauth_clients", map[string]any{"secret": confidential.ClientSecret})

	code := approve(t, client, &user, confidential.ClientID)
	exchange(client, confidential.ClientID, code).AssertUnauthorized().AssertJSONPath("error", "invalid_client")

	issued := client.Post("/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "client_id": {confidential.ClientID}, "client_secret": {confidential.ClientSecret},
		"code": {code}, "redirect_uri": {redirectURI}, "code_verifier": {verifier},
	}).AssertOK().JSON[tokens]()
	client.AssertDatabaseMissing("oauth_access_tokens", map[string]any{"id": issued.AccessToken})
	client.AssertDatabaseCount("oauth_access_tokens", 1)
}

func TestAccountsCanSignUpAndSeeHowToConnect(t *testing.T) {
	client := tests.New(t)

	client.Get("/login").AssertOK().AssertSee("claude mcp add --transport http laravel-go-docs " + appURL + "/mcp")

	client.WithoutRedirects().Post("/register", url.Values{
		"name": {"Ada"}, "email": {"Ada@Example.com"}, "password": {"secret-password"}, "password_confirmation": {"secret-password"},
	}).AssertRedirectToRoute("dashboard").AssertAuthenticated()
	client.Get("/").AssertOK().AssertSee("Hello, Ada")
	client.AssertDatabaseHas("users", map[string]any{"email": "ada@example.com", "is_admin": false})
}

func TestRateLimits(t *testing.T) {
	client := tests.New(t)
	client.Create(factories.User, func(u *models.User) { u.Email = "known@example.com" })

	for range 5 {
		client.WithoutRedirects().Post("/login", url.Values{"email": {"known@example.com"}, "password": {"wrong"}}).AssertStatus(http.StatusFound)
	}
	client.WithoutRedirects().Post("/login", url.Values{"email": {"known@example.com"}, "password": {"wrong"}}).AssertTooManyRequests()
	client.WithIP("203.0.113.9").WithoutRedirects().Post("/login", url.Values{"email": {"known@example.com"}, "password": {"wrong"}}).AssertStatus(http.StatusFound)

	for range 10 {
		register(t, client)
	}
	client.PostJSON("/oauth/register", map[string]any{"redirect_uris": []string{redirectURI}}).AssertTooManyRequests()

	for range 300 {
		client.WithToken("bad").PostBody("/mcp", "application/json", []byte(`{}`)).AssertUnauthorized()
	}
	client.WithToken("bad").PostBody("/mcp", "application/json", []byte(`{}`)).AssertTooManyRequests()
}

func TestMakeAdminLeavesOneAdministrator(t *testing.T) {
	client := tests.New(t)
	previous := client.Create(factories.User.State(factories.Admin))
	ed := client.Create(factories.User, func(u *models.User) { u.Email = "ed@artisan.build" })

	client.Command("users:make-admin ED@artisan.build").AssertSuccessful().
		AssertErrorOutputContains("ed@artisan.build is now the only administrator (1 demoted).")

	client.AssertDatabaseHas("users", map[string]any{"id": ed.ID, "is_admin": true})
	client.AssertDatabaseHas("users", map[string]any{"id": previous.ID, "is_admin": false})

	client.Command("users:make-admin nobody@example.com").AssertFailed()
}

func TestTheGuidesMatchTheFrameworkVersion(t *testing.T) {
	if docs.Version != frameworkVersion(t) {
		t.Fatalf("the embedded guides are for %s, but go.mod requires %s; run go generate ./docs", docs.Version, frameworkVersion(t))
	}
	if docs.Find("routing") == nil || len(docs.Guides) < 60 {
		t.Fatalf("only %d guides are embedded", len(docs.Guides))
	}
}

func frameworkVersion(t *testing.T) string {
	t.Helper()

	return "v" + laravel.Version
}
