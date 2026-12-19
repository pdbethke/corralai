// SPDX-License-Identifier: Elastic-2.0

package auditpush

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// filledRow is like with every field the fixture left at its zero value set
// to a value of its own, by reflection: a new field of Row is filled without
// anyone remembering to.
func filledRow(t *testing.T, like Row) Row {
	t.Helper()
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	v := reflect.ValueOf(&like).Elem()
	for i := range v.NumField() {
		f, name := v.Field(i), v.Type().Field(i).Name
		if !f.IsZero() {
			continue
		}
		fill := func(f reflect.Value) bool {
			switch f.Kind() {
			case reflect.String:
				f.SetString("filled " + name)
			case reflect.Int, reflect.Int64:
				f.SetInt(int64(i + 1))
			case reflect.Float64:
				f.SetFloat(0.5)
			case reflect.Bool:
				f.SetBool(true)
			default:
				if f.Type() == reflect.TypeOf(time.Time{}) {
					f.Set(reflect.ValueOf(at))
					return true
				}
				return false
			}
			return true
		}
		ok := fill(f)
		if !ok && f.Kind() == reflect.Pointer {
			p := reflect.New(f.Type().Elem())
			if ok = fill(p.Elem()); !ok && p.Elem().Kind() == reflect.Struct {
				ok = true
				for j := range p.Elem().NumField() {
					ok = fill(p.Elem().Field(j)) && ok
				}
			}
			f.Set(p)
		}
		if !ok {
			t.Fatalf("Row.%s has a type (%s) this test cannot fill; teach filledRow that type", name, f.Type())
		}
	}
	return like
}

// TestEveryRowFieldSurvivesAPushAndARead holds the warehouse to every field
// of a file's row. PushBundle and ReadBundle name their columns one by one,
// so a field nobody added to both is dropped without an error, and the
// round-trip test beside this one cannot see a field its fixture leaves at
// zero: SelectionUnreported, SelectionExcluded, SelectionExcludedRed and
// AuthoredFallback were recorded in the ledger and lost on a push, so the
// rows read back no longer hashed to what was signed (CR-20261214-20). Here
// every field is set by reflection, pushed and read, and each is compared.
func TestEveryRowFieldSurvivesAPushAndARead(t *testing.T) {
	b := sampleBundle()
	b.SourcePushed = true
	b.Scan.SourcePushed = true
	want := filledRow(t, b.Files[0])
	// A rule, not a loss: an uncovered file's kill rate is written NULL
	// whatever the row carries (insertFileRow), so the row here is covered.
	want.Uncovered = false
	b.Files = []Row{want}

	target := filepath.Join(t.TempDir(), "w.duckdb")
	if _, err := PushBundle(target, b); err != nil {
		t.Fatalf("PushBundle: %v", err)
	}
	got, err := ReadBundle(openWarehouse(t, target), b.Scan.Repo, b.Scan.ScanID)
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	if len(got.Files) != 1 {
		t.Fatalf("read %d file rows, want 1", len(got.Files))
	}
	wv, gv := reflect.ValueOf(want), reflect.ValueOf(got.Files[0])
	for i := range wv.NumField() {
		name := wv.Type().Field(i).Name
		w, _ := json.Marshal(wv.Field(i).Interface())
		g, _ := json.Marshal(gv.Field(i).Interface())
		if string(w) != string(g) {
			t.Errorf("Row.%s did not survive the warehouse: pushed %s, read %s", name, w, g)
		}
	}
}
