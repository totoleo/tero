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

package frugal

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// frozenPublicPackages defines the exact set of non-internal packages allowed
// to expose public Go APIs in this repository. Adding new top-level public
// packages is forbidden.
var frozenPublicPackages = map[string]bool{
	"frugal": true,
	"debug":  true,
	"iov":    true,
}

// frozenPublicAPI defines the exact frozen set of exported symbols across all
// non-internal packages (matching origin/master). Adding new exported types,
// functions, methods, fields, constants, or variables is forbidden by lint.
var frozenPublicAPI = map[string]bool{
	// package debug
	"debug.CacheStats":       true,
	"debug.CacheStats.Hit":   true,
	"debug.CacheStats.Miss":  true,
	"debug.CacheStats.Size":  true,
	"debug.GetStats":         true,
	"debug.MemStats":         true,
	"debug.MemStats.Alloc":   true,
	"debug.MemStats.Count":   true,
	"debug.Stats":            true,
	"debug.Stats.Decoder":    true,
	"debug.Stats.Encoder":    true,
	"debug.Stats.Memory":     true,

	// package frugal
	"frugal.AppendObject":                  true,
	"frugal.DecodeObject":                  true,
	"frugal.DecodeProjected":               true,
	"frugal.EncodeObject":                  true,
	"frugal.EncodedSize":                   true,
	"frugal.FieldMask":                     true,
	"frugal.MaskOption":                    true,
	"frugal.NewFieldMask":                  true,
	"frugal.NewReusableDecoder":            true,
	"frugal.NoJIT":                         true,
	"frugal.Option":                        true,
	"frugal.Pretouch":                      true,
	"frugal.ReusableDecoder":               true,
	"frugal.ReusableDecoder.DecodeObject":  true,
	"frugal.ReusableDecoder.Reset":         true,
	"frugal.SetMaxInlineDepth":             true,
	"frugal.SetMaxInlineILSize":            true,
	"frugal.WithFullFrameScan":             true,
	"frugal.WithMapKeys":                   true,
	"frugal.WithMaskCopy":                  true,
	"frugal.WithMaxInlineDepth":            true,
	"frugal.WithMaxInlineILSize":           true,
	"frugal.WithMaxPretouchDepth":          true,
	"frugal.WithSubMask":                   true,
	"frugal.jitReusableDecoder.DecodeObject": true,
	"frugal.jitReusableDecoder.Reset":        true,

	// package iov
	"iov.BufferWriter": true,
}

type exportedSymbol struct {
	name string
	pos  string
}

func astExprTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return astExprTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.IndexExpr:
		return astExprTypeName(t.X)
	case *ast.IndexListExpr:
		return astExprTypeName(t.X)
	default:
		return ""
	}
}

func collectExportedSymbolsFromAST(fset *token.FileSet, pkgKey string, f *ast.File) []exportedSymbol {
	var out []exportedSymbol
	add := func(sym string, pos token.Pos) {
		p := fset.Position(pos)
		out = append(out, exportedSymbol{
			name: sym,
			pos:  fmt.Sprintf("%s:%d", filepath.ToSlash(p.Filename), p.Line),
		})
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if !d.Name.IsExported() {
				continue
			}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				rt := astExprTypeName(d.Recv.List[0].Type)
				add(pkgKey+"."+rt+"."+d.Name.Name, d.Name.Pos())
			} else {
				add(pkgKey+"."+d.Name.Name, d.Name.Pos())
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					for _, n := range s.Names {
						if n.IsExported() {
							add(pkgKey+"."+n.Name, n.Pos())
						}
					}
				case *ast.TypeSpec:
					if !s.Name.IsExported() {
						continue
					}
					add(pkgKey+"."+s.Name.Name, s.Name.Pos())
					switch t := s.Type.(type) {
					case *ast.StructType:
						if t.Fields != nil {
							for _, fl := range t.Fields.List {
								if len(fl.Names) == 0 {
									en := astExprTypeName(fl.Type)
									if ast.IsExported(en) {
										add(pkgKey+"."+s.Name.Name+"."+en, fl.Type.Pos())
									}
									continue
								}
								for _, n := range fl.Names {
									if n.IsExported() {
										add(pkgKey+"."+s.Name.Name+"."+n.Name, n.Pos())
									}
								}
							}
						}
					case *ast.InterfaceType:
						if t.Methods != nil {
							for _, ml := range t.Methods.List {
								if len(ml.Names) == 0 {
									en := astExprTypeName(ml.Type)
									if ast.IsExported(en) {
										add(pkgKey+"."+s.Name.Name+"."+en, ml.Type.Pos())
									}
									continue
								}
								for _, n := range ml.Names {
									if n.IsExported() {
										add(pkgKey+"."+s.Name.Name+"."+n.Name, n.Pos())
									}
								}
							}
						}
					}
				}
			}
		}
	}
	return out
}

func checkPublicAPIFreezeDir(root string, allowedPkgs, allowedSyms map[string]bool) ([]string, error) {
	skipDirs := map[string]bool{
		".git":     true,
		".github":  true,
		"internal": true,
		"tests":    true,
		"fuzz":     true,
		"docs":     true,
		"licenses": true,
	}
	fset := token.NewFileSet()
	var violations []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel != "." && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		pkgKey := dir
		if dir == "." {
			pkgKey = f.Name.Name
		}
		if !allowedPkgs[pkgKey] {
			violations = append(violations, fmt.Sprintf("new public package %q at %s (adding new public packages is forbidden)", pkgKey, filepath.ToSlash(rel)))
			return nil
		}
		for _, sym := range collectExportedSymbolsFromAST(fset, pkgKey, f) {
			if !allowedSyms[sym.name] {
				violations = append(violations, fmt.Sprintf("new exported symbol %q at %s (adding new public APIs is forbidden)", sym.name, sym.pos))
			}
		}
		return nil
	})
	sort.Strings(violations)
	return violations, err
}

// TestPublicAPIFreeze enforces the repository lint rule forbidding any new
// public packages or exported Go APIs outside internal/.
func TestPublicAPIFreeze(t *testing.T) {
	violations, err := checkPublicAPIFreezeDir(".", frozenPublicPackages, frozenPublicAPI)
	if err != nil {
		t.Fatalf("public API freeze scan failed: %v", err)
	}
	for _, v := range violations {
		t.Errorf("public API freeze violation: %s", v)
	}
}

func TestPublicAPIFreeze_RejectsNewExports(t *testing.T) {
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
	syms := collectExportedSymbolsFromAST(fset, "frugal", f)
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
			t.Errorf("expected public API freeze lint to flag %q, got=%v", w, got)
		}
	}

	// Verify new public packages are rejected while internal/ and *_test.go are allowed.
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
	violations, err := checkPublicAPIFreezeDir(tmp, frozenPublicPackages, frozenPublicAPI)
	if err != nil {
		t.Fatalf("checkPublicAPIFreezeDir: %v", err)
	}
	if len(violations) != 1 || !strings.Contains(violations[0], `new public package "wire"`) {
		t.Fatalf("expected exactly 1 new public package violation for wire, got: %v", violations)
	}
}
