package ai

import (
	"fmt"
	"slices"
	"strings"

	"github.com/scalpels-app/go-passport-mcp/packages/mcp"

	"app/docs"
)

type searchInput struct {
	Query string `json:"query" jsonschema:"What to look for, such as \"durable workflow sleep\" or \"route model binding\"."`
	Limit int    `json:"limit,omitempty" jsonschema:"How many sections to return, from 1 to 20. Defaults to 5."`
}

type searchResult struct {
	Guide        string `json:"guide"`
	Anchor       string `json:"anchor"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	Snippet      string `json:"snippet"`
	MatchedTerms int    `json:"matched_terms"`
	Hits         int    `json:"hits"`
}

var SearchDocs = mcp.NewTool("search-docs",
	"Searches the Laravel Go documentation for the exact framework version this server runs, "+
		"streaming progress as it reads each guide. Returns the best-matching sections with links; "+
		"pass a result's guide and anchor to read-doc for the full text.",
	func(r *mcp.Request, input searchInput) (*mcp.Response, error) {
		terms := docs.Terms(input.Query)
		if len(terms) == 0 {
			return mcp.Error("Give the search at least one meaningful word."), nil
		}
		limit := input.Limit
		if limit == 0 {
			limit = 5
		}
		limit = min(max(limit, 1), 20)

		type match struct {
			score   docs.Score
			section docs.Section
		}
		var matches []match
		for i := range docs.Guides {
			guide := &docs.Guides[i]
			found := 0
			for _, section := range guide.Sections() {
				if score := section.Score(terms); score.Matched > 0 {
					matches = append(matches, match{score, section})
					found++
				}
			}

			message := "Read " + guide.Title
			if found > 0 {
				message += fmt.Sprintf(": %d matching sections", found)
			}
			r.Progress(i+1, len(docs.Guides), message)
		}

		slices.SortStableFunc(matches, func(a, b match) int {
			switch {
			case a.score.Better(b.score):
				return -1
			case b.score.Better(a.score):
				return 1
			}
			return 0
		})

		results := []searchResult{}
		for _, m := range matches[:min(limit, len(matches))] {
			results = append(results, searchResult{
				Guide:        m.section.Guide.Slug,
				Anchor:       m.section.Anchor,
				Title:        m.section.Guide.Title + " › " + m.section.Heading,
				URL:          m.section.URL(),
				Snippet:      m.section.Snippet(terms),
				MatchedTerms: m.score.Matched,
				Hits:         m.score.Hits,
			})
		}

		return mcp.JSON(map[string]any{
			"laravel_go_version": docs.Version,
			"query":              input.Query,
			"total_matches":      len(matches),
			"results":            results,
		})
	},
).ReadOnly()

type readInput struct {
	Guide  string `json:"guide" jsonschema:"The guide's slug, such as \"workflows\" or \"routing\"."`
	Anchor string `json:"anchor,omitempty" jsonschema:"A section anchor from search-docs, such as \"route-model-binding\". Omit it for the guide's table of contents."`
}

var ReadDoc = mcp.NewTool("read-doc",
	"Reads a section of the Laravel Go documentation as Markdown, or a guide's table of contents.",
	func(r *mcp.Request, input readInput) (*mcp.Response, error) {
		guide := docs.Find(input.Guide)
		if guide == nil {
			slugs := make([]string, len(docs.Guides))
			for i, g := range docs.Guides {
				slugs[i] = g.Slug
			}
			return mcp.Error(fmt.Sprintf("There's no `%s` guide. Guides: %s", input.Guide, strings.Join(slugs, ", "))), nil
		}

		sections := guide.Sections()
		if input.Anchor == "" {
			var contents strings.Builder
			fmt.Fprintf(&contents, "# %s\n\n", guide.Title)
			for _, section := range sections {
				fmt.Fprintf(&contents, "- %s (`%s`)\n", section.Heading, section.Anchor)
			}
			return mcp.Text(contents.String()), nil
		}

		for _, section := range sections {
			if section.Anchor == input.Anchor {
				return mcp.Text(strings.TrimSpace(section.Body) + "\n\nSource: " + section.URL()), nil
			}
		}

		return mcp.Error(fmt.Sprintf("The %s guide has no `%s` section. Omit the anchor to list them.", guide.Slug, input.Anchor)), nil
	},
).ReadOnly()
