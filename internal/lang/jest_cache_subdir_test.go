// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"io/fs"
	"testing"
)

// TestJestSharesNoCacheWhenTheTSJestProjectIsBelowTheTreeRoot: the ts-jest
// refusal read package.json and node_modules/ts-jest at the tree's root
// only. A repository whose JavaScript project sits in a directory (web/,
// packages/app/) and whose command points jest at it has neither at the
// root, so it shared a cache whose transforms ts-jest keys without the files
// a file imports (CR-20261214-31). The refusal now reads every directory the
// command names, and each directory above it.
func TestJestSharesNoCacheWhenTheTSJestProjectIsBelowTheTreeRoot(t *testing.T) {
	ts, _ := ByName("typescript")
	tree := func(files map[string]string) func(string) ([]byte, error) {
		return func(rel string) ([]byte, error) {
			if b, ok := files[rel]; ok {
				return []byte(b), nil
			}
			return nil, fs.ErrNotExist
		}
	}
	named := `{"devDependencies":{"jest":"29","ts-jest":"29.4.0"}}`
	babel := `{"devDependencies":{"jest":"30","babel-jest":"30"}}`
	for _, c := range []struct {
		name  string
		argv  []string
		files map[string]string
		share bool
	}{
		{"jest's own path under web", []string{"node", "web/node_modules/jest/bin/jest.js", "--rootDir", "web"}, map[string]string{"web/package.json": named}, false},
		{"--rootDir=web, installed", []string{"npx", "jest", "--rootDir=web"}, map[string]string{"web/package.json": babel, "web/node_modules/ts-jest/package.json": `{"name":"ts-jest"}`}, false},
		{"--config in the project", []string{"npx", "jest", "--config", "web/jest.config.js"}, map[string]string{"web/package.json": named}, false},
		{"-c two levels down, named one level up", []string{"npx", "jest", "-c", "packages/app/jest.config.js"}, map[string]string{"packages/package.json": named}, false},
		{"--projects, the second one", []string{"npx", "jest", "--projects", "api", "web"}, map[string]string{"api/package.json": babel, "web/package.json": named}, false},
		{"a test path under the project", []string{"npx", "jest", "./web/src"}, map[string]string{"web/package.json": named}, false},
		{"control: babel under web", []string{"npx", "jest", "--rootDir", "web"}, map[string]string{"web/package.json": babel}, true},
		{"control: ts-jest in a directory the command does not name", []string{"npx", "jest", "--rootDir", "web"}, map[string]string{"web/package.json": babel, "other/package.json": named}, true},
	} {
		cache, why := RunCacheFor(ts, Invocation{Argv: c.argv}, tree(c.files))
		if (cache != nil) != c.share {
			t.Errorf("%s: %v: shares a cache = %v (why %q), want %v", c.name, c.argv, cache != nil, why, c.share)
		}
	}
}
