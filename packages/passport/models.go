package passport

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
	"uuid"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Client is an application that may ask users for access, such as an MCP
// client that registered itself.
type Client struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Secret is a SHA-256 hash. Public clients, which prove themselves with
	// PKCE alone, have none.
	Secret       *string           `json:"-"`
	RedirectURIs db.JSON[[]string] `json:"redirect_uris" db:"redirect_uris"`
	Revoked      bool              `json:"revoked" db:",default"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

func (Client) TableName() string { return "oauth_clients" }

func (c *Client) AllowsRedirect(uri string) bool {
	return slices.Contains(c.RedirectURIs.V, uri)
}

// AuthCode is a single-use authorization code, keyed by the SHA-256 hash of
// the code the client received.
type AuthCode struct {
	ID            string            `json:"id"`
	ClientID      uuid.UUID         `json:"client_id"`
	UserID        int64             `json:"user_id"`
	Scopes        db.JSON[[]string] `json:"scopes"`
	RedirectURI   string            `json:"redirect_uri" db:"redirect_uri"`
	CodeChallenge string            `json:"-"`
	Revoked       bool              `json:"revoked" db:",default"`
	ExpiresAt     time.Time         `json:"expires_at"`
}

func (AuthCode) TableName() string { return "oauth_auth_codes" }

// AccessToken is keyed by the SHA-256 hash of the bearer token, so a database
// leak exposes no live tokens.
type AccessToken struct {
	ID        string            `json:"-"`
	ClientID  uuid.UUID         `json:"client_id"`
	UserID    int64             `json:"user_id"`
	Scopes    db.JSON[[]string] `json:"scopes"`
	Revoked   bool              `json:"revoked" db:",default"`
	ExpiresAt time.Time         `json:"expires_at"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

func (AccessToken) TableName() string { return "oauth_access_tokens" }

// Can reports whether the token grants scope.
func (t *AccessToken) Can(scope string) bool {
	return slices.Contains(t.Scopes.V, scope) || slices.Contains(t.Scopes.V, "*")
}

type RefreshToken struct {
	ID            string    `json:"-"`
	AccessTokenID string    `json:"-"`
	Revoked       bool      `json:"revoked" db:",default"`
	ExpiresAt     time.Time `json:"expires_at"`
}

func (RefreshToken) TableName() string { return "oauth_refresh_tokens" }

// find returns the model with key, or nil when there is none.
func find[T any](ctx context.Context, key any) (*T, error) {
	m, err := model.Find[T](ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &m, nil
}

// revoke marks one unrevoked row revoked, and reports whether this call did
// it, so a code or refresh token can't be redeemed twice by racing requests.
func revoke[T any](ctx context.Context, id string) (bool, error) {
	changed, err := model.Query[T]().WhereEq("id", id).WhereEq("revoked", false).Update(ctx, db.Values{"revoked": true})

	return changed == 1, err
}

func expired(ctx context.Context, at time.Time) bool {
	return !at.After(date.Now(ctx))
}

func findClient(ctx context.Context, id string) (*Client, error) {
	key, err := uuid.Parse(id)
	if err != nil {
		return nil, nil
	}

	client, err := find[Client](ctx, key)
	if client == nil || client.Revoked {
		return nil, err
	}

	return client, nil
}
