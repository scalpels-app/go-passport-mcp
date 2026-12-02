package passport

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// AuthorizationRequest holds an authorization request's parameters, which the
// consent form posts back unchanged.
type AuthorizationRequest struct {
	ResponseType        string `json:"response_type"`
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
}

type decision struct {
	AuthorizationRequest
	Decision string `json:"decision"`
}

// checked is an authorization request that names a real client and one of
// its redirect URIs.
type checked struct {
	client      *Client
	redirectURI string
	scopes      []string
}

type consentPage struct {
	Client  string
	Scopes  []string
	Request AuthorizationRequest
}

// showAuthorization answers GET /oauth/authorize by asking the signed-in user
// whether to give the client access.
func showAuthorization(cfg Config) web.Handler {
	return func(r *web.Request) *web.Response {
		request, err := r.Query[AuthorizationRequest]()
		if err != nil {
			return web.Fail(err)
		}

		check, refused, err := checkAuthorization(r, cfg, request)
		if err != nil {
			return web.Fail(err)
		}
		if refused != nil {
			return refused
		}

		return web.View("passport::authorize", consentPage{Client: check.client.Name, Scopes: check.scopes, Request: request})
	}
}

// storeAuthorization answers POST /oauth/authorize by approving or denying the
// request, then sending the user back to the client.
func storeAuthorization(cfg Config) web.Handler {
	return func(r *web.Request) *web.Response {
		form, err := r.Bind[decision]()
		if err != nil {
			return web.Fail(err)
		}

		check, refused, err := checkAuthorization(r, cfg, form.AuthorizationRequest)
		if err != nil {
			return web.Fail(err)
		}
		if refused != nil {
			return refused
		}

		if form.Decision != "approve" {
			return backToClient(r, check.redirectURI, form.AuthorizationRequest, url.Values{"error": {"access_denied"}})
		}

		userID, err := userID(r)
		if err != nil {
			return web.Fail(err)
		}

		code := generate()
		if err := model.Create(r, &AuthCode{
			ID:            hash(code),
			ClientID:      check.client.ID,
			UserID:        userID,
			Scopes:        db.JSON[[]string]{V: check.scopes},
			RedirectURI:   check.redirectURI,
			CodeChallenge: form.CodeChallenge,
			ExpiresAt:     date.Now(r).Add(cfg.AuthCodeLifetime),
		}); err != nil {
			return web.Fail(err)
		}

		return backToClient(r, check.redirectURI, form.AuthorizationRequest, url.Values{"code": {code}})
	}
}

// checkAuthorization checks the request. Problems with the client or redirect
// URI render an error page, since redirecting would hand the user to an
// unknown site; other problems go back to the client.
func checkAuthorization(r *web.Request, cfg Config, request AuthorizationRequest) (*checked, *web.Response, error) {
	client, err := findClient(r, request.ClientID)
	if err != nil {
		return nil, nil, err
	}
	if client == nil {
		return nil, errorPage("This application isn't registered."), nil
	}
	if !client.AllowsRedirect(request.RedirectURI) {
		return nil, errorPage("The redirect URI doesn't match any the application registered."), nil
	}

	refuse := func(params url.Values) (*checked, *web.Response, error) {
		return nil, backToClient(r, request.RedirectURI, request, params), nil
	}

	if request.ResponseType != "code" {
		return refuse(url.Values{"error": {"unsupported_response_type"}})
	}
	if request.CodeChallenge == "" || request.CodeChallengeMethod != "S256" {
		return refuse(url.Values{"error": {"invalid_request"}, "error_description": {"PKCE with S256 is required."}})
	}

	scopes := strings.Fields(request.Scope)
	for _, scope := range scopes {
		if !slices.Contains(cfg.Scopes, scope) {
			return refuse(url.Values{"error": {"invalid_scope"}, "error_description": {fmt.Sprintf("The scope `%s` isn't supported.", scope)}})
		}
	}
	if len(scopes) == 0 {
		scopes = cfg.Scopes[:1]
	}

	return &checked{client: client, redirectURI: request.RedirectURI, scopes: scopes}, nil, nil
}

func backToClient(r *web.Request, redirectURI string, request AuthorizationRequest, params url.Values) *web.Response {
	target, err := url.Parse(redirectURI)
	if err != nil {
		return errorPage("The redirect URI isn't a valid URL.")
	}

	query := target.Query()
	for key, values := range params {
		query[key] = values
	}
	if request.State != "" {
		query.Set("state", request.State)
	}
	query.Set("iss", issuer(r))
	target.RawQuery = query.Encode()

	return web.Redirect(target.String())
}

func errorPage(message string) *web.Response {
	return web.View("passport::error", message).WithStatus(http.StatusBadRequest)
}

func userID(r *web.Request) (int64, error) {
	var id int64
	_, err := fmt.Sscan(auth.ID(r), &id)

	return id, err
}

type registration struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// storeClient answers POST /oauth/register: dynamic client registration
// (RFC 7591), which MCP clients use to register themselves.
func storeClient(r *web.Request) *web.Response {
	form, err := r.Bind[registration]()
	if err != nil {
		return oauthError(http.StatusBadRequest, "invalid_client_metadata", "The registration request isn't valid JSON.")
	}

	if len(form.RedirectURIs) == 0 {
		return oauthError(http.StatusBadRequest, "invalid_redirect_uri", "At least one redirect URI is required.")
	}
	for _, uri := range form.RedirectURIs {
		if !isAllowedRedirect(uri) {
			return oauthError(http.StatusBadRequest, "invalid_redirect_uri", fmt.Sprintf("`%s` must use HTTPS, or HTTP on a loopback address.", uri))
		}
	}

	client := Client{Name: cmpOr(form.ClientName, "MCP client"), RedirectURIs: db.JSON[[]string]{V: form.RedirectURIs}}
	method := "none"
	var secret string
	if form.TokenEndpointAuthMethod == "client_secret_post" {
		method, secret = "client_secret_post", generate()
		hashed := hash(secret)
		client.Secret = &hashed
	}

	if err := model.Create(r, &client); err != nil {
		return web.Fail(err)
	}

	body := map[string]any{
		"client_id":                  client.ID.String(),
		"client_name":                client.Name,
		"redirect_uris":              client.RedirectURIs.V,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": method,
	}
	if secret != "" {
		body["client_secret"] = secret
	}

	return web.JSON(body).WithStatus(http.StatusCreated)
}

// isAllowedRedirect allows HTTPS redirects and, for native apps, HTTP on a
// loopback address, as OAuth 2.1 does.
func isAllowedRedirect(uri string) bool {
	parsed, err := url.Parse(uri)
	if err != nil {
		return false
	}

	switch parsed.Scheme {
	case "https":
		return parsed.Host != ""
	case "http":
		return slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, parsed.Hostname())
	}

	return false
}

type tokenRequest struct {
	GrantType    string `json:"grant_type"`
	Code         string `json:"code"`
	RedirectURI  string `json:"redirect_uri"`
	CodeVerifier string `json:"code_verifier"`
	RefreshToken string `json:"refresh_token"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// storeToken answers POST /oauth/token, exchanging an authorization code or a
// refresh token for an access token.
func storeToken(cfg Config) web.Handler {
	return func(r *web.Request) *web.Response {
		form, err := r.Bind[tokenRequest]()
		if err != nil {
			return oauthError(http.StatusBadRequest, "invalid_request", "The token request isn't valid.")
		}

		client, err := findClient(r, form.ClientID)
		if err != nil {
			return web.Fail(err)
		}
		if client == nil || !authenticates(client, form.ClientSecret) {
			return oauthError(http.StatusUnauthorized, "invalid_client", "Client authentication failed.")
		}

		var grant *AccessToken
		var refused *web.Response
		switch form.GrantType {
		case "authorization_code":
			grant, refused, err = exchangeCode(r, client, form)
		case "refresh_token":
			grant, refused, err = refresh(r, client, form)
		default:
			return oauthError(http.StatusBadRequest, "unsupported_grant_type", "Use authorization_code or refresh_token.")
		}
		if err != nil {
			return web.Fail(err)
		}
		if refused != nil {
			return refused
		}

		body, err := issue(r, cfg, *grant)
		if err != nil {
			return web.Fail(err)
		}

		return web.JSON(body).WithHeader("Cache-Control", "no-store")
	}
}

func authenticates(client *Client, secret string) bool {
	if client.Secret == nil {
		return true
	}

	return secret != "" && hash(secret) == *client.Secret
}

func exchangeCode(r *web.Request, client *Client, form tokenRequest) (*AccessToken, *web.Response, error) {
	invalid := oauthError(http.StatusBadRequest, "invalid_grant", "The authorization code is invalid or expired.")

	if form.Code == "" {
		return nil, invalid, nil
	}
	code, err := find[AuthCode](r, hash(form.Code))
	if err != nil {
		return nil, nil, err
	}
	if code == nil || code.Revoked || expired(r, code.ExpiresAt) || code.ClientID != client.ID || form.RedirectURI != code.RedirectURI {
		return nil, invalid, nil
	}
	if form.CodeVerifier == "" || !verifiesChallenge(form.CodeVerifier, code.CodeChallenge) {
		return nil, oauthError(http.StatusBadRequest, "invalid_grant", "The PKCE code verifier doesn't match."), nil
	}

	redeemed, err := revoke[AuthCode](r, code.ID)
	if err != nil || !redeemed {
		return nil, invalid, err
	}

	return &AccessToken{ClientID: client.ID, UserID: code.UserID, Scopes: code.Scopes}, nil, nil
}

// refresh rotates a refresh token: each one works once, and takes its access
// token with it.
func refresh(r *web.Request, client *Client, form tokenRequest) (*AccessToken, *web.Response, error) {
	invalid := oauthError(http.StatusBadRequest, "invalid_grant", "The refresh token is invalid or expired.")

	if form.RefreshToken == "" {
		return nil, invalid, nil
	}
	token, err := find[RefreshToken](r, hash(form.RefreshToken))
	if err != nil {
		return nil, nil, err
	}
	if token == nil || token.Revoked || expired(r, token.ExpiresAt) {
		return nil, invalid, nil
	}

	access, err := find[AccessToken](r, token.AccessTokenID)
	if err != nil {
		return nil, nil, err
	}
	if access == nil || access.ClientID != client.ID {
		return nil, invalid, nil
	}

	rotated, err := revoke[RefreshToken](r, token.ID)
	if err != nil || !rotated {
		return nil, invalid, err
	}
	if _, err := revoke[AccessToken](r, access.ID); err != nil {
		return nil, nil, err
	}

	return &AccessToken{ClientID: client.ID, UserID: access.UserID, Scopes: access.Scopes}, nil, nil
}

// showMetadata answers GET /.well-known/oauth-authorization-server (RFC 8414).
func showMetadata(cfg Config) web.Handler {
	return func(r *web.Request) *web.Response {
		issuer := issuer(r)

		return web.JSON(map[string]any{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/oauth/authorize",
			"token_endpoint":                        issuer + "/oauth/token",
			"registration_endpoint":                 issuer + "/oauth/register",
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post"},
			"scopes_supported":                      cfg.Scopes,
		})
	}
}

// oauthError is an OAuth error response (RFC 6749 §5.2).
func oauthError(status int, code, description string) *web.Response {
	return web.JSON(map[string]string{"error": code, "error_description": description}).
		WithStatus(status).
		WithHeader("Cache-Control", "no-store")
}

// issuer is APP_URL, not the request's host, so a forged Host header can't
// change where clients are sent.
func issuer(r *web.Request) string {
	return strings.TrimSuffix(config.From(r).App.URL, "/")
}

func cmpOr(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}
