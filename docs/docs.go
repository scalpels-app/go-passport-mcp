// Package docs holds the Laravel Go guides for the framework version in
// go.mod. Refresh them after upgrading with `go generate ./docs`.
package docs

//go:generate go run generate.go

import (
	"embed"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
)

//go:embed guides
var files embed.FS

// Version is the go.laravel.com version the guides came from.
var Version = strings.TrimSpace(read("VERSION"))

// Guide is one guide, such as routing.
type Guide struct {
	Slug  string
	Title string
	Text  string
}

// Guides lists every guide in slug order.
var Guides = load()

func load() []Guide {
	entries, err := files.ReadDir("guides")
	if err != nil {
		panic(err)
	}

	var guides []Guide
	for _, entry := range entries {
		slug, ok := strings.CutSuffix(entry.Name(), ".md")
		if !ok {
			continue
		}
		text := read(entry.Name())
		title := slug
		for line := range strings.Lines(text) {
			if heading, ok := strings.CutPrefix(line, "# "); ok {
				title = strings.TrimSpace(heading)
				break
			}
		}
		guides = append(guides, Guide{Slug: slug, Title: title, Text: text})
	}

	return guides
}

func read(name string) string {
	text, err := files.ReadFile(path.Join("guides", name))
	if err != nil {
		panic(err)
	}

	return string(text)
}

// Find returns the guide with slug, or nil.
func Find(slug string) *Guide {
	i := slices.IndexFunc(Guides, func(g Guide) bool { return g.Slug == slug })
	if i < 0 {
		return nil
	}

	return &Guides[i]
}

// Section is a ## or ### section of a guide.
type Section struct {
	Guide   *Guide
	Anchor  string
	Heading string
	Body    string
}

func (s Section) URL() string {
	return fmt.Sprintf("https://laravel.com/go/docs/%s#%s", s.Guide.Slug, s.Anchor)
}

// Sections splits the guide at its <a name="..."></a> anchors.
func (g *Guide) Sections() []Section {
	const marker = `<a name="`
	var sections []Section

	chunks := strings.Split(g.Text, marker)
	for _, chunk := range chunks[1:] {
		anchor, _, ok := strings.Cut(chunk, `"`)
		if !ok {
			continue
		}
		heading := ""
		for line := range strings.Lines(chunk) {
			if strings.HasPrefix(line, "#") {
				heading = strings.TrimSpace(strings.TrimLeft(line, "#"))
				break
			}
		}
		if heading == "" {
			continue
		}
		sections = append(sections, Section{Guide: g, Anchor: anchor, Heading: heading, Body: marker + chunk})
	}

	return sections
}

// Score is how well a section matches: first how many distinct terms it
// contains, then how often, with heading hits counting most.
type Score struct {
	Matched int
	Hits    int
}

func (a Score) Better(b Score) bool {
	return a.Matched > b.Matched || a.Matched == b.Matched && a.Hits > b.Hits
}

func (s Section) Score(terms []string) Score {
	heading := strings.ToLower(s.Heading)
	body := strings.ToLower(s.Body)

	var score Score
	for _, term := range terms {
		count := strings.Count(heading, term)*10 + strings.Count(body, term)
		if count > 0 {
			score.Matched++
			score.Hits += count
		}
	}
	// A heading that holds the whole query, such as "Route model binding", is
	// what the reader is after...
	if len(terms) > 1 && strings.Contains(heading, strings.Join(terms, " ")) {
		score.Hits += 100
	}

	return score
}

// Snippet is the prose line around the first term, without code, for a
// search result.
func (s Section) Snippet(terms []string) string {
	var prose []string
	for i, part := range strings.Split(s.Body, "```") {
		if i%2 == 1 {
			continue
		}
		for line := range strings.Lines(part) {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "<a ") {
				prose = append(prose, line)
			}
		}
	}
	if len(prose) == 0 {
		return ""
	}

	line := prose[0]
	for _, candidate := range prose {
		lower := strings.ToLower(candidate)
		if slices.ContainsFunc(terms, func(term string) bool { return strings.Contains(lower, term) }) {
			line = candidate
			break
		}
	}
	if runes := []rune(line); len(runes) > 280 {
		line = string(runes[:280]) + "…"
	}

	return line
}

var stopWords = []string{"a", "an", "and", "the", "to", "of", "in", "on", "for", "how", "do", "i", "is", "with", "my", "what"}

// Terms splits a query into lowercase search terms, dropping words too common
// to search for.
func Terms(query string) []string {
	var terms []string
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != ':' && r != '.'
	}) {
		word = strings.Trim(word, ".")
		if word != "" && !slices.Contains(stopWords, word) {
			terms = append(terms, word)
		}
	}

	return terms
}
