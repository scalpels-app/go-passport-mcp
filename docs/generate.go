//go:build ignore

// Copies the guides bundled with the go.laravel.com version in go.mod into
// guides/, so the binary embeds the docs for the framework it runs on.
package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}|{{.Version}}", "go.laravel.com").Output()
	if err != nil {
		log.Fatalf("finding go.laravel.com: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), "|")

	if err := os.RemoveAll("guides"); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll("guides", 0o755); err != nil {
		log.Fatal(err)
	}

	guides, err := filepath.Glob(filepath.Join(dir, "docs", "*.md"))
	if err != nil || len(guides) == 0 {
		log.Fatalf("no guides in %s/docs", dir)
	}
	for _, guide := range guides {
		text, err := os.ReadFile(guide)
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("guides", filepath.Base(guide)), text, 0o644); err != nil {
			log.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join("guides", "VERSION"), []byte(version), 0o644); err != nil {
		log.Fatal(err)
	}
}
