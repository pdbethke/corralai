// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// breakCase is one runner's proof that BreakTests makes a file's own tests
// fail when they run, fails nothing when a filter leaves them out, and leaves
// another file's tests alone. The filter selects names (or tags) holding
// "unit": dev always has it, miss does not, hit does.
type breakCase struct {
	name, lang  string
	files       map[string]string // the project, its passing dev test among them
	path        string            // where the authored test lands
	miss, hit   string            // the authored test, left out by and selected by the filter
	cmd, filter []string
	needs       string // the program that must be on PATH
	jsRunners   bool   // needs CORRALAI_JEST_NODE_MODULES
}

func breakCases() []breakCase {
	goT := func(n string) string {
		return "package m\n\nimport \"testing\"\n\nfunc " + n + "(t *testing.T) {\n\tdefer func() {}()\n}\n"
	}
	jsT := func(imp, call string) func(string) string {
		return func(n string) string { return imp + call + "('" + n + "', () => {});\n" }
	}
	node := jsT("const { test } = require('node:test');\n", "test")
	nodeESM := func(n string) string {
		return "import { describe, it } from 'node:test';\ndescribe('g', () => { it('" + n + "', () => {}); });\n"
	}
	nodeAwait := func(n string) string {
		return "import { test } from 'node:test';\nawait test('" + n + "', () => {});\n"
	}
	jest := jsT("/** @jest-environment node */\n", "test")
	vitest := jsT("import { test } from 'vitest';\n", "test")
	mocha := jsT("'use strict';\n", "it")
	rspec := func(tag string) string {
		return "RSpec.describe('k') do\n  it('kills'" + tag + ") { expect(1).to eq(1) }\nend\n"
	}
	mini := func(n string) string {
		return "require 'minitest/autorun'\nclass K < Minitest::Test\n  def setup; end\n  def test_" + n + "\n    assert true\n  end\nend\n"
	}
	php := func(class, m string) string {
		return "<?php\nuse PHPUnit\\Framework\\TestCase;\n// class Not {\nfinal class " + class + " extends TestCase\n{\n    protected function setUp(): void {}\n    public function " + m + "(): void { $this->assertSame(TestCase::class, TestCase::class); }\n}\n"
	}
	swiftPkg := map[string]string{
		"Package.swift":               "// swift-tools-version:6.0\nimport PackageDescription\nlet package = Package(name: \"M\", targets: [.target(name: \"M\"), .testTarget(name: \"MTests\", dependencies: [\"M\"])])\n",
		"Sources/M/M.swift":           "public let m = 1\n",
		"Tests/MTests/DevTests.swift": "import XCTest\nfinal class DevTests: XCTestCase {\n  func testUnitDev() {}\n}\n",
	}
	xct := func(m string) string {
		return "import XCTest\nfinal class KTests: XCTestCase {\n  func " + m + "() throws { XCTAssertEqual(1, 1) }\n}\n"
	}
	return []breakCase{
		{name: "go test", lang: "go", needs: "go", files: map[string]string{"go.mod": "module m\n\ngo 1.21\n", "a_test.go": goT("Test_unit_dev")}, path: "k_test.go",
			miss: goT("TestK"), hit: goT("Test_unit"), cmd: []string{"go", "test", "-count=1", "./..."}, filter: []string{"-run", "_unit"}},
		{name: "pytest", lang: "python", needs: "pytest", files: map[string]string{"test_dev.py": "def test_unit_dev():\n    pass\n"}, path: "test_k.py",
			miss: "def test_k():\n    pass", hit: "class TestK:\n    def test_unit(self):\n        pass\n", cmd: []string{"python3", "-m", "pytest", "-q", "-p", "no:cacheprovider"}, filter: []string{"-k", "unit"}},
		{name: "unittest", lang: "python", needs: "python3", files: map[string]string{"test_dev.py": "import unittest\nclass D(unittest.TestCase):\n    def test_unit_dev(self): pass\n"}, path: "test_k.py",
			miss: "import unittest\nclass K(unittest.TestCase):\n    def test_k(self): pass\n", hit: "import unittest\nclass K(unittest.TestCase):\n    def test_unit(self): pass\n", cmd: []string{"python3", "-m", "unittest", "discover"}, filter: []string{"-k", "unit"}},
		{name: "node:test require", lang: "javascript", needs: "node", files: map[string]string{"dev.test.js": node("unit dev")}, path: "k.test.js",
			miss: node("kills"), hit: node("unit"), cmd: []string{"node", "--test"}, filter: []string{"--test-name-pattern=unit"}},
		{name: "node:test import", lang: "javascript", needs: "node", files: map[string]string{"dev.test.mjs": nodeESM("unit dev")}, path: "k.test.mjs",
			miss: nodeESM("kills"), hit: nodeESM("unit"), cmd: []string{"node", "--test"}, filter: []string{"--test-name-pattern=unit"}},
		{name: "node:test top-level await", lang: "javascript", needs: "node", files: map[string]string{"dev.test.mjs": nodeESM("unit dev")}, path: "k.test.mjs",
			miss: nodeAwait("kills"), hit: nodeAwait("unit"), cmd: []string{"node", "--test"}, filter: []string{"--test-name-pattern=unit"}},
		{name: "jest", lang: "javascript", needs: "node", jsRunners: true, files: map[string]string{"package.json": "{}", "dev.test.js": jest("unit dev")}, path: "k.test.js",
			miss: jest("kills"), hit: jest("unit"), cmd: []string{"node", "node_modules/jest/bin/jest.js", "--no-cache"}, filter: []string{"-t", "unit"}},
		{name: "vitest", lang: "typescript", needs: "node", jsRunners: true, files: map[string]string{"package.json": "{}", "dev.test.ts": vitest("unit dev")}, path: "k.test.ts",
			miss: vitest("kills"), hit: vitest("unit"), cmd: []string{"node", "node_modules/vitest/vitest.mjs", "run"}, filter: []string{"-t", "unit"}},
		{name: "mocha", lang: "javascript", needs: "node", jsRunners: true, files: map[string]string{"package.json": "{}", "test/dev.js": mocha("unit dev")}, path: "test/k.js",
			miss: mocha("kills"), hit: mocha("unit"), cmd: []string{"node", "node_modules/mocha/bin/mocha.js"}, filter: []string{"--grep", "unit"}},
		{name: "mocha tdd", lang: "javascript", needs: "node", jsRunners: true, files: map[string]string{"package.json": "{}", "test/dev.js": "test('unit dev', () => {});\n"}, path: "test/k.js",
			miss: "test('kills', () => {});\n", hit: "test('unit', () => {});\n", cmd: []string{"node", "node_modules/mocha/bin/mocha.js", "--ui", "tdd"}, filter: []string{"--grep", "unit"}},
		{name: "rspec", lang: "ruby", needs: "rspec", files: map[string]string{"dev_spec.rb": "RSpec.describe('d') { it('dev', :unit) {} }\n"}, path: "k_spec.rb",
			miss: rspec(""), hit: rspec(", :unit"), cmd: []string{"rspec", "dev_spec.rb", "k_spec.rb"}, filter: []string{"--tag", "unit"}},
		{name: "minitest", lang: "ruby", needs: "ruby", files: map[string]string{"dev_test.rb": "require 'minitest/autorun'\nclass D < Minitest::Test\n  def test_unit_dev; assert true; end\nend\n"}, path: "k_test.rb",
			miss: mini("k"), hit: mini("unit"), cmd: []string{"ruby", "-I.", "-e", "%w[dev_test k_test].each { |f| require f }", "--"}, filter: []string{"-n", "/unit/"}},
		{name: "cargo test", lang: "rust", needs: "cargo", files: map[string]string{"Cargo.toml": "[package]\nname = \"m\"\nversion = \"0.1.0\"\nedition = \"2021\"\n", "src/lib.rs": "#![deny(warnings)]\n#[test]\nfn unit_dev() {}\n"}, path: "tests/k.rs",
			miss: "#![deny(warnings)]\n#[test]\nfn kills() -> Result<(), String> { let x = 1; assert_eq!(x, 1); Ok(()) }\n",
			hit:  "#![deny(warnings)]\n#[test]\n#[should_panic]\nfn unit() { let x = 1; assert_eq!(x, 2); }\n",
			cmd:  []string{"cargo", "test", "--offline"}, filter: []string{"unit"}},
		{name: "phpunit", lang: "php", needs: os.Getenv("CORRALAI_PHPUNIT"), files: map[string]string{"tests/DevTest.php": php("DevTest", "testUnitDev")}, path: "tests/KTest.php",
			miss: php("KTest", "testKills"), hit: php("KTest", "testUnit"), cmd: []string{os.Getenv("CORRALAI_PHPUNIT"), "tests"}, filter: []string{"--filter", "Unit"}},
		{name: "swift xctest", lang: "swift", needs: "swift", files: swiftPkg, path: "Tests/MTests/KTests.swift",
			miss: xct("testKills"), hit: xct("testUnit"), cmd: []string{"swift", "test"}, filter: []string{"--filter", "[uU]nit"}},
		{name: "swift-testing", lang: "swift", needs: "swift", files: swiftPkg, path: "Tests/MTests/KTests.swift",
			miss: "import Testing\n@Test func kills() throws { #expect(1 == 1) }\n", hit: "import Testing\n@Test func unitK() async { #expect(1 == 1) }\n", cmd: []string{"swift", "test"}, filter: []string{"--filter", "[uU]nit"}},
	}
}

func runBreak(t *testing.T, dir string, argv ...string) (bool, string) {
	t.Helper()
	c := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- the test's own fixed commands
	c.Dir = dir
	// A second run in the same second must not read the first one's bytecode.
	c.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1", "CI=1")
	out, err := c.CombinedOutput()
	return err == nil, string(out)
}

func writeBreak(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBreakTestsOnRealRunners(t *testing.T) {
	for _, tc := range breakCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.needs == "" {
				t.Skip("SKIP: CORRALAI_PHPUNIT names no phpunit")
			}
			if _, err := exec.LookPath(tc.needs); err != nil {
				t.Skipf("SKIP: %s is not on PATH: %v", tc.needs, err)
			}
			dir := t.TempDir()
			if tc.jsRunners {
				nm := os.Getenv("CORRALAI_JEST_NODE_MODULES")
				if nm == "" {
					t.Skip("SKIP: CORRALAI_JEST_NODE_MODULES names no installed JS runners")
				}
				if err := os.Symlink(nm, filepath.Join(dir, "node_modules")); err != nil {
					t.Fatal(err)
				}
			}
			for rel, body := range tc.files {
				writeBreak(t, dir, rel, body)
			}
			p, _ := ByName(tc.lang)
			filtered := append(append([]string{}, tc.cmd...), tc.filter...)
			for _, v := range []struct {
				name, src      string
				argv           []string
				broken, passes bool
			}{
				{"intact, no filter", tc.miss, tc.cmd, false, true},
				{"intact and selected", tc.hit, filtered, false, true},
				{"broken, no filter", tc.miss, tc.cmd, true, false},
				{"broken and filtered out", tc.miss, filtered, true, true},
				{"broken and selected", tc.hit, filtered, true, false},
			} {
				src := v.src
				if v.broken {
					var ok bool
					if src, ok = BreakTests(p, tc.path, v.src); !ok {
						t.Fatalf("%s: BreakTests refused:\n%s", v.name, v.src)
					}
				}
				writeBreak(t, dir, tc.path, src)
				pass, out := runBreak(t, dir, v.argv...)
				if pass != v.passes {
					t.Fatalf("%s: passed=%v, want %v\n%s\n--- output\n%s", v.name, pass, v.passes, src, out)
				}
				// Failing is not enough: the failure must be the planted one.
				if v.broken && !v.passes && !strings.Contains(out, breakMessage) && !strings.Contains(out, "did not panic as expected") {
					t.Fatalf("%s: failed, but not on the planted failure\n%s\n--- output\n%s", v.name, src, out)
				}
			}
		})
	}
}

// The runners with no toolchain on every machine (PHPUnit, swift) and the
// shapes: what is inserted, and where.
func TestBreakTestsSource(t *testing.T) {
	for _, tc := range []struct{ lang, path, src, want string }{
		{"swift", "Tests/ATests/K.swift", "import XCTest\nfinal class K: XCTestCase {\n  func testA() throws { XCTAssertEqual(1, 1) }\n  func helper() {}\n}\n",
			"import XCTest\nfinal class K: XCTestCase {\n  func testA() throws { if Bool(true) { fatalError(\"" + breakMessage + "\") }; XCTAssertEqual(1, 1) }\n  func helper() {}\n}\n"},
		{"swift", "Tests/ATests/K.swift", "import Testing\n@Test(\"a { brace\") func a() async {}\n",
			"import Testing\n@Test(\"a { brace\") func a() async { if Bool(true) { fatalError(\"" + breakMessage + "\") };}\n"},
		{"rust", "src/a.rs", "mod t {\n  // fn x() {\n  #[test]\n  fn a() {}\n  fn helper() {}\n}\n",
			"mod t {\n  // fn x() {\n  #[test]\n  fn a() { if true { panic!(\"" + breakMessage + "\"); }}\n  fn helper() {}\n}\n"},
	} {
		p, _ := ByName(tc.lang)
		if got, ok := BreakTests(p, tc.path, tc.src); !ok || got != tc.want {
			t.Errorf("%s: ok=%v got\n%s\nwant\n%s", tc.lang, ok, got, tc.want)
		}
	}
}

// A file whose tests may be meant to fail, or that the reader cannot list
// completely, is refused: a broken copy of it could pass although it ran, and
// the command would be blamed for a filter it does not have.
func TestBreakTestsRefusesWhatItCannotBreak(t *testing.T) {
	for _, tc := range []struct{ lang, path, src string }{
		{"go", "a_test.go", "package a\n\nfunc helper() {}\n"},
		{"go", "a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\nfunc FuzzB(f *testing.F) {}\n"},
		{"go", "a_test.go", "not go"},
		{"python", "test_a.py", "import pytest\n@pytest.mark.xfail\ndef test_a(): assert False\n"},
		{"python", "test_a.py", "import unittest\nclass T(unittest.TestCase):\n    @unittest.expectedFailure\n    def test_a(self): self.fail()\n"},
		{"javascript", "a.test.js", "test.failing('a', () => { throw 1 });\n"},
		{"javascript", "a.test.js", "const {test}=require('node:test');\ntest('a', { todo: true }, () => {});\n"},
		{"typescript", "a.test.ts", "import {test} from 'vitest';\ntest.fails('a', () => { throw 1 });\n"},
		{"ruby", "a_spec.rb", "RSpec.describe('a') { pending('b') { fail } }\n"},
		{"ruby", "a_test.rb", "class A < Minitest::Test\n  def test_a; end\nend\n__END__\nx\n"},
		{"php", "ATest.php", "<?php\nit('works', function () {});\n"},
		{"rust", "src/a.rs", "#[test_case(1 => panics)]\nfn a(x: i32) {}\n"},
		{"rust", "src/a.rs", "#[test]\n#[cfg_attr(unix, should_panic)]\nfn a() { panic!() }\n"},
		{"swift", "Tests/ATests/K.swift", "import Testing\n@Test(arguments: [1]) func a(x: Int) {}\n"},
	} {
		p, _ := ByName(tc.lang)
		if got, ok := BreakTests(p, tc.path, tc.src); ok {
			t.Errorf("%s: accepted\n%s\nas\n%s", tc.lang, tc.src, got)
		}
	}
}
