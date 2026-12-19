// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"slices"
	"strings"
	"testing"
)

// TestARunnersNameAsAnArgumentNamesNoRunner: a row was chosen by its word
// anywhere in the command, so a make target, a tox environment, a directory
// or a package called after a runner selected that runner's row and had its
// flags appended: `make pytest` became `make pytest -x -rfE` and make looked
// for a target called E (CR-20261214-15). A word names a runner only where a
// program's name can stand.
func TestARunnersNameAsAnArgumentNamesNoRunner(t *testing.T) {
	cases := []struct {
		lang, cmd string
		// want is the row the command itself names, "" for none.
		want string
	}{
		{"python", "make pytest", ""},
		{"ruby", "make rspec", ""},
		{"python", "tox -e pytest", ""},
		{"python", "python -m unittest discover -s tests/pytest", "unittest"},
		{"rust", "cargo test -p nextest", "cargo-test"},
		{"typescript", "npx vitest run packages/jest", "vitest"},
		{"javascript", "npx mocha test/jest", "mocha"},
		{"php", "make phpunit", ""},
		{"python", "docker run pytest", ""},
		{"python", "docker run -e pytest img make test", ""},
		{"javascript", "npx vitest run -- jest", "vitest"},
	}
	for _, c := range cases {
		t.Run(c.cmd, func(t *testing.T) {
			p, _ := ByName(c.lang)
			argv := strings.Fields(c.cmd)
			r, ok := namedRunner(p, argv)
			if got := r.ID; got != c.want || ok != (c.want != "") {
				t.Fatalf("namedRunner(%q) = %q, %v; want %q", c.cmd, got, ok, c.want)
			}
			if c.want != "" {
				return
			}
			if out, _ := ReportCmd(p, Cmd(argv), argv); !slices.Equal(out, argv) {
				t.Errorf("ReportCmd changed a command that names no runner: %v", out)
			}
			if out, ok := FailFastCmd(p, Cmd(argv)); ok && !slices.Equal(out, argv) {
				t.Errorf("FailFastCmd changed a command that names no runner: %v", out)
			}
		})
	}
}

// TestARunnerBehindALauncherIsStillNamed is the control: the ways a runner is
// ordinarily started keep their row.
func TestARunnerBehindALauncherIsStillNamed(t *testing.T) {
	cases := []struct{ lang, cmd, want string }{
		{"python", "pytest -q", "pytest"},
		{"python", ".venv/bin/pytest -x", "pytest"},
		{"python", "python3 -m pytest -q", "pytest"},
		{"python", "python3.12 -X dev -W error -m pytest tests", "pytest"},
		{"python", "env PYTHONPATH=. pytest", "pytest"},
		{"python", "PYTHONPATH=src python -m pytest", "pytest"},
		{"python", "uv run pytest", "pytest"},
		{"python", "uv run --with pytest-cov pytest", "pytest"},
		{"python", "poetry run pytest tests", "pytest"},
		{"python", "pipenv run python -m unittest", "unittest"},
		{"python", "coverage run -m pytest", "pytest"},
		{"python", "timeout 600 pytest", "pytest"},
		{"python", "nice -n 10 time pytest", "pytest"},
		{"python", "doppler run -- pytest", "pytest"},
		{"ruby", "bundle exec rspec", "rspec"},
		{"ruby", "ruby -S rspec spec", "rspec"},
		{"ruby", "ruby -Itest test/t_test.rb", "minitest"},
		{"ruby", "bundle exec rake test", "minitest"},
		{"javascript", "npx jest", "jest"},
		{"javascript", "npx --yes -p jest jest --ci", "jest"},
		{"javascript", "npm exec -- jest", "jest"},
		{"javascript", "yarn jest", "jest"},
		{"javascript", "pnpm exec mocha", "mocha"},
		{"javascript", "xvfb-run -a npx jest", "jest"},
		{"javascript", "node node_modules/.bin/jest", "jest"},
		{"javascript", "node ./node_modules/jest/bin/jest.js", "jest"},
		{"typescript", "node ./node_modules/vitest/vitest.mjs run", "vitest"},
		{"typescript", "bunx vitest run", "vitest"},
		{"php", "php vendor/bin/phpunit", "phpunit"},
		{"php", "php -d memory_limit=-1 vendor/bin/phpunit", "phpunit"},
		{"php", "./tools/phpunit/vendor/bin/phpunit", "phpunit"},
		{"rust", "cargo nextest run", "cargo-nextest"},
		{"rust", "cargo +nightly nextest run", "cargo-nextest"},
		{"rust", "cargo-nextest nextest run", "cargo-nextest"},
		{"rust", "rustup run nightly cargo test", "cargo-test"},
		{"go", "gotestsum -- ./...", "gotestsum"},
		{"swift", "swift test", "swift-test"},
		{"swift", "xcrun swift test -c release", "swift-test"},
		{"python", "tox -e py -- pytest tests", "pytest"},
		{"python", "nox -s tests -- pytest", "pytest"},
		{"python", "docker run --rm -v .:/src img pytest tests", "pytest"},
		{"python", "/usr/bin/podman run img pytest", "pytest"},
		{"python", "/opt/py/bin/python-of-the-operator -m pytest tests", "pytest"},
	}
	for _, c := range cases {
		t.Run(c.cmd, func(t *testing.T) {
			p, _ := ByName(c.lang)
			if r, _ := namedRunner(p, strings.Fields(c.cmd)); r.ID != c.want {
				t.Fatalf("namedRunner(%q) = %q, want %q", c.cmd, r.ID, c.want)
			}
		})
	}
}
