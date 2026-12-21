/*
 * Copyright 2026 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckDir_RejectsNewExportsAndPackages(t *testing.T) {
	src := `package frugal

const NewConst = 1
var NewVar = 2
type WireMapStrStr struct {
	Raw []byte
}
func PatchWire() {}
func (w WireMapStrStr) Get() {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "wire_patch.go", src, 0)
	if err != nil {
		t.Fatalf("parse synthetic source: %v", err)
	}
	syms := collectExportedSymbols(fset, "frugal", f)
	got := make(map[string]bool, len(syms))
	for _, s := range syms {
		if !frozenPublicAPI[s.name] {
			got[s.name] = true
		}
	}
	want := []string{
		"frugal.NewConst",
		"frugal.NewVar",
		"frugal.WireMapStrStr",
		"frugal.WireMapStrStr.Raw",
		"frugal.PatchWire",
		"frugal.WireMapStrStr.Get",
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("expected apilint to flag %q, got=%v", w, got)
		}
	}

	tmp := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("internal/newpkg/a.go", "package newpkg\nfunc AllowedInternal() {}\n")
	mustWrite("helper_test.go", "package frugal\nfunc AllowedTestHelper() {}\n")
	mustWrite("wire/api.go", "package wire\nfunc ForbiddenPkg() {}\n")
	violations, err := checkDir(tmp, frozenPublicPackages, frozenPublicAPI)
	if err != nil {
		t.Fatalf("checkDir: %v", err)
	}
	if len(violations) != 1 || !strings.Contains(violations[0], `new public package "wire"`) {
		t.Fatalf("expected exactly 1 new public package violation for wire, got: %v", violations)
	}
}
