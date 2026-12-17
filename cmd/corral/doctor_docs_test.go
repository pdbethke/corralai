// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/lang"
)

// doctor makes one real model call when --derive-model is named, and both
// pages that introduce it said no model is ever called (CR-20261214-10).
func TestDocsDoctorNamesItsOnePaidCheck(t *testing.T) {
	for _, page := range []string{"README.md", "site/src/content/docs/docs/getting-started.mdx"} {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(page)))
		if err != nil {
			t.Fatal(err)
		}
		_, rest, ok := strings.Cut(string(b), "\n### Before you spend a run: `corral doctor`")
		if !ok {
			t.Fatalf("%s: doctor's section is gone; move this check to where it is introduced", page)
		}
		section, _, _ := strings.Cut(rest, "\n## ")
		section, _, _ = strings.Cut(section, "\n### ")
		if strings.Contains(strings.Join(strings.Fields(section), " "), "no model is ever called") {
			t.Errorf("%s says doctor never calls a model; with --derive-model it makes one call", page)
		}
		if !strings.Contains(section, "--derive-model") {
			t.Errorf("%s introduces doctor without naming --derive-model, the one flag that makes it spend", page)
		}
	}
}

// The "Corral today" diagram counts what corral supports. It said six
// languages and seven runners long after the table held more.
func TestDocsDiagramCountsTheLanguagesAndRunners(t *testing.T) {
	words := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve",
		"thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"}
	var langs []string
	for _, r := range lang.Runners() {
		for _, l := range r.Languages {
			if !slices.Contains(langs, l) {
				langs = append(langs, l)
			}
		}
	}
	if len(langs) >= len(words) || len(lang.Runners()) >= len(words) {
		t.Fatalf("%d languages, %d runners: extend the word list", len(langs), len(lang.Runners()))
	}
	want := fmt.Sprintf("%s languages, %s runners", words[len(langs)], words[len(lang.Runners())])
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "design", "corral-today.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), want) {
		t.Errorf("docs/design/corral-today.svg does not say %q; correct it and re-render corral-today.png", want)
	}
}
