package commands

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// MakeAdmin makes one user the application's only administrator.
type MakeAdmin struct{}

func (*MakeAdmin) Name() string        { return "users:make-admin" }
func (*MakeAdmin) Description() string { return "Make a user the application's only administrator" }

func (*MakeAdmin) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "email", Description: "The email address of the user who becomes the administrator", Required: true},
	}
}

func (*MakeAdmin) Run(ctx context.Context, c *console.Console) error {
	email := strings.ToLower(c.Args[0])

	return db.Transaction(ctx, func(ctx context.Context) error {
		user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no user has the email address %s", email)
		}
		if err != nil {
			return err
		}

		demoted, err := model.Query[models.User]().
			WhereEq("is_admin", true).
			WhereNe("id", user.ID).
			Update(ctx, db.Values{"is_admin": false})
		if err != nil {
			return err
		}

		if err := model.Update(ctx, &user, db.Values{"is_admin": true}); err != nil {
			return err
		}

		c.Successf("%s is now the only administrator (%d demoted).", user.Email, demoted)

		return nil
	})
}
