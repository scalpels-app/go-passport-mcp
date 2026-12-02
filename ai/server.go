// Package ai defines the application's MCP servers and their tools.
package ai

import (
	"fmt"

	"github.com/scalpels-app/go-passport-mcp/packages/mcp"

	"app/docs"
)

// Docs is the Laravel Go docs server that /mcp serves.
func Docs() *mcp.Server {
	return mcp.NewServer("Laravel Go Docs", "0.1.0").
		Instructions(fmt.Sprintf(
			"Answers questions about Laravel Go %s from its official documentation. "+
				"Use search-docs to find sections, then read-doc to read one before answering.",
			docs.Version,
		)).
		Tool(SearchDocs, ReadDoc, WhoAmI, TeamStats)
}
