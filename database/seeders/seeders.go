package seeders

import (
	"context"

	laravel "go.laravel.com"

	"app/database/factories"
	"app/models"
)

var All = []laravel.Seeder{
	{Name: "database", Run: database},
}

// database creates test@example.com with the password "password", an
// administrator, for local development.
func database(ctx context.Context) error {
	_, err := factories.User.State(factories.Admin).Create(ctx, func(user *models.User) {
		user.Name = "Test User"
		user.Email = "test@example.com"
	})

	return err
}
