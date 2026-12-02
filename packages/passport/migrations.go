package passport

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

var migrations = []db.Migration{
	{Name: "2026_12_02_000000_create_oauth_tables", Run: createOAuthTables},
}

func createOAuthTables(ctx context.Context) error {
	tables := []struct {
		name   string
		define func(table *schema.Blueprint)
	}{
		{"oauth_clients", func(table *schema.Blueprint) {
			table.UUID("id").Primary()
			table.String("name")
			table.String("secret").Nullable()
			table.JSON("redirect_uris")
			table.Boolean("revoked").Default(false)
			table.Timestamps()
		}},
		{"oauth_auth_codes", func(table *schema.Blueprint) {
			table.String("id").Length(64).Primary()
			table.UUID("client_id").Index()
			table.BigInteger("user_id").Index()
			table.JSON("scopes")
			table.Text("redirect_uri")
			table.String("code_challenge")
			table.Boolean("revoked").Default(false)
			table.Timestamp("expires_at")
		}},
		{"oauth_access_tokens", func(table *schema.Blueprint) {
			table.String("id").Length(64).Primary()
			table.UUID("client_id").Index()
			table.BigInteger("user_id").Index()
			table.JSON("scopes")
			table.Boolean("revoked").Default(false)
			table.Timestamp("expires_at")
			table.Timestamps()
		}},
		{"oauth_refresh_tokens", func(table *schema.Blueprint) {
			table.String("id").Length(64).Primary()
			table.String("access_token_id").Length(64).Index()
			table.Boolean("revoked").Default(false)
			table.Timestamp("expires_at")
		}},
	}

	for _, t := range tables {
		if err := schema.Create(ctx, t.name, t.define); err != nil {
			return err
		}
	}

	return nil
}
