// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"fmt"
	"regexp"
	"strings"
)

// rustUseRe is the first line of an import, on one line or opening a group
// that later lines close (headerStatement reads to the closing brace).
var rustUseRe = regexp.MustCompile(`^use\s`)

// rustImport is one name a `use` line brings in: the path it comes from and
// the name it is bound to. A glob and `as _` bind no name (name is "").
type rustImport struct{ path, name string }

// line is the import written as a `use` line of its own.
func (im rustImport) line() string {
	switch {
	case strings.HasSuffix(im.path, "::*"):
		return "use " + im.path + ";"
	case im.name == "":
		return "use " + im.path + " as _;"
	case im.name != rustLastSegment(im.path):
		return "use " + im.path + " as " + im.name + ";"
	}
	return "use " + im.path + ";"
}

func rustLastSegment(path string) string {
	return path[strings.LastIndex(path, ":")+1:]
}

// rustUsePathRe is one leaf of a use tree: a path, a trailing `*`, an alias.
var rustUsePathRe = regexp.MustCompile(`^((?:::)?(?:(?:r#)?[A-Za-z_]\w*::)*(?:(?:r#)?[A-Za-z_]\w*|\*))(?:\s+as\s+((?:r#)?[A-Za-z_]\w*))?$`)

// rustImports is every name the `use` statement stmt brings in, in written
// order. ok=false when some part of it is not a plain path, group, glob or
// alias (a block comment inside a group, say): what it binds is then not known.
func rustImports(stmt string) (ims []rustImport, ok bool) {
	lines := strings.Split(stmt, "\n")
	for i, l := range lines {
		lines[i], _, _ = strings.Cut(l, "//") // no path holds one
	}
	tree := strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
	if !strings.HasPrefix(tree, "use ") || !strings.HasSuffix(tree, ";") {
		return nil, false
	}
	return rustUseTree("", strings.TrimSuffix(strings.TrimPrefix(tree, "use "), ";"))
}

// rustUseTree reads one use tree under prefix, "" or a path ending in `::`.
func rustUseTree(prefix, tree string) ([]rustImport, bool) {
	tree = strings.TrimSpace(tree)
	if open := strings.IndexByte(tree, '{'); open >= 0 {
		head := strings.TrimSpace(tree[:open])
		if !strings.HasSuffix(tree, "}") || (head != "" && !strings.HasSuffix(head, "::")) {
			return nil, false
		}
		var out []rustImport
		depth, start := 0, open+1
		inner := tree[:len(tree)-1]
		for i := start; i <= len(inner); i++ {
			if i < len(inner) {
				switch inner[i] {
				case '{':
					depth++
				case '}':
					depth--
				}
				if inner[i] != ',' || depth != 0 {
					continue
				}
			}
			if strings.TrimSpace(inner[start:i]) != "" { // a trailing comma leaves nothing
				ims, ok := rustUseTree(prefix+head, inner[start:i])
				if !ok {
					return nil, false
				}
				out = append(out, ims...)
			}
			start = i + 1
		}
		return out, depth == 0
	}
	m := rustUsePathRe.FindStringSubmatch(tree)
	if m == nil {
		return nil, false
	}
	path, name := prefix+m[1], m[2]
	if m[1] == "self" && prefix != "" { // `a::{self}` names a itself
		path = strings.TrimSuffix(prefix, "::")
	}
	switch {
	case name == "_" || strings.HasSuffix(path, "::*"):
		name = ""
	case name == "":
		name = rustLastSegment(path)
	}
	return []rustImport{{path: path, name: name}}, true
}

// rustImportsClash refuses parts whose imports cannot be put in one module:
// one name brought in from two paths, which rustc rejects (E0252) and where
// either choice could leave a test calling the wrong item, or, beside another
// part, an import rustImports cannot read. Two paths can name one item
// (`super::X` and `crate::X`); the text does not say so, and the part is then
// handed back apart, which is a block that still compiles.
func rustImportsClash(parts []AuthoredPart) error {
	bound := map[string]string{} // name -> the path that bound it
	for _, part := range parts {
		for _, stmt := range headerStatements(part.Source, rustUseRe.MatchString) {
			ims, ok := rustImports(stmt)
			if !ok {
				if len(parts) == 1 {
					continue
				}
				return fmt.Errorf("lang: authored part %s's import %q is not one this merge reads", part.MutantID, stmt)
			}
			for _, im := range ims {
				if prev, ok := bound[im.name]; ok && im.name != "" && prev != im.path {
					return fmt.Errorf("lang: two authored parts import %s from two paths (%s and %s); one module can bind it once", im.name, prev, im.path)
				}
				bound[im.name] = im.path
			}
		}
	}
	return nil
}

// rustUnionImports writes the merged block's imports so each is brought in
// once. A statement that repeats nothing is left exactly as the writer wrote
// it; one that repeats some names gives way to a line for each name it adds.
// rustImportsClash has already refused every set this cannot union.
func rustUnionImports(headers []string) string {
	seen := map[rustImport]bool{}
	var out []string
	for _, h := range headers {
		ims, ok := rustImports(h)
		if !ok {
			out = append(out, h)
			continue
		}
		var added []string
		for _, im := range ims {
			if !seen[im] {
				seen[im] = true
				added = append(added, im.line())
			}
		}
		if len(added) == len(ims) {
			added = []string{h}
		}
		out = append(out, added...)
	}
	return strings.Join(out, "\n")
}
