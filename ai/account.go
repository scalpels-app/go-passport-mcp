package ai

import (
	"github.com/scalpels-app/go-passport-mcp/packages/mcp"
	"github.com/scalpels-app/go-passport-mcp/packages/passport"
	"go.laravel.com/model"

	"app/models"
)

type noInput struct{}

var WhoAmI = mcp.NewTool("who-am-i",
	"Shows which user this MCP client acts as, and the scopes its token grants.",
	func(r *mcp.Request, _ noInput) (*mcp.Response, error) {
		user := models.CurrentUser(r)

		scopes := []string{}
		token, err := passport.TokenFor(r, passport.BearerFrom(r.HTTP.Header.Get("Authorization")))
		if err != nil {
			return nil, err
		}
		if token != nil {
			scopes = token.Scopes.V
		}

		return mcp.JSON(map[string]any{"name": user.Name, "email": user.Email, "scopes": scopes})
	},
).ReadOnly()

// TeamStats is only listed for, and callable by, administrators.
var TeamStats = mcp.NewTool("team-stats",
	"Counts the application's users. Administrators only.",
	func(r *mcp.Request, _ noInput) (*mcp.Response, error) {
		users, err := model.Query[models.User]().Count(r)
		if err != nil {
			return nil, err
		}

		return mcp.JSON(map[string]any{"users": users})
	},
).ReadOnly().When(func(r *mcp.Request) bool {
	user := models.CurrentUser(r)

	return user != nil && user.IsAdmin
})
