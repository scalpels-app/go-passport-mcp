package passport

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// generate returns a random 256-bit token.
func generate() string {
	return rand.Text() + rand.Text()
}

func hash(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}

// verifiesChallenge checks a PKCE verifier against an S256 challenge.
func verifiesChallenge(verifier, challenge string) bool {
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])

	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

// Token returns the valid access token the request carries, or nil.
func Token(r *web.Request) (*AccessToken, error) {
	return TokenFor(r, r.BearerToken())
}

// TokenFor returns the valid access token for a bearer token, or nil.
func TokenFor(ctx context.Context, bearer string) (*AccessToken, error) {
	if bearer == "" {
		return nil, nil
	}

	token, err := find[AccessToken](ctx, hash(bearer))
	if token == nil || token.Revoked || expired(ctx, token.ExpiresAt) {
		return nil, err
	}

	return token, nil
}

// Guard authenticates a request by the OAuth access token in its
// Authorization: Bearer header. Use it with auth.Via:
//
//	route.Middleware(auth.Via(passport.Guard[models.User]))
func Guard[U any](r *web.Request) (*U, error) {
	token, err := Token(r)
	if token == nil {
		return nil, err
	}

	return find[U](r, token.UserID)
}

// BearerFrom reads the token out of an Authorization header value.
func BearerFrom(header string) string {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return ""
	}

	return strings.TrimSpace(token)
}

func issue(ctx context.Context, cfg Config, grant AccessToken) (map[string]any, error) {
	access, refresh := generate(), generate()
	now := date.Now(ctx)

	token := AccessToken{
		ID:        hash(access),
		ClientID:  grant.ClientID,
		UserID:    grant.UserID,
		Scopes:    grant.Scopes,
		ExpiresAt: now.Add(cfg.AccessTokenLifetime),
	}
	if err := model.Create(ctx, &token); err != nil {
		return nil, err
	}

	if err := model.Create(ctx, &RefreshToken{
		ID:            hash(refresh),
		AccessTokenID: token.ID,
		ExpiresAt:     now.Add(cfg.RefreshTokenLifetime),
	}); err != nil {
		return nil, err
	}

	return map[string]any{
		"token_type":    "Bearer",
		"access_token":  access,
		"expires_in":    int(cfg.AccessTokenLifetime.Seconds()),
		"refresh_token": refresh,
		"scope":         strings.Join(token.Scopes.V, " "),
	}, nil
}
