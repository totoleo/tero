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

// Command apilint enforces that no new public packages or exported Go APIs are
// added outside internal/.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// frozenPublicPackages defines the exact set of non-internal packages allowed
// to expose public Go APIs in this repository.
var frozenPublicPackages = map[string]bool{
	"frugal": true,
	"debug":  true,
	"iov":    true,
}

// frozenPublicAPI defines the exact frozen set of exported symbols across all
// non-internal packages (matching origin/master). Adding new exported types,
// functions, methods, fields, constants, or variables is forbidden.
var frozenPublicAPI = map[string]bool{
	// package debug
	"debug.CacheStats":      true,
	"debug.CacheStats.Hit":  true,
	"debug.CacheStats.Miss": true,
	"debug.CacheStats.Size": true,
	"debug.GetStats":        true,
	"debug.MemStats":        true,
	"debug.MemStats.Alloc":  true,
	"debug.MemStats.Count":  true,
	"debug.Stats":           true,
	"debug.Stats.Decoder":   true,
	"debug.Stats.Encoder":   true,
	"debug.Stats.Memory":    true,

	// package frugal
	"frugal.AppendObject":                    true,
	"frugal.DecodeObject":                    true,
	"frugal.DecodeProjected":                 true,
	"frugal.EncodeObject":                    true,
	"frugal.EncodedSize":                     true,
	"frugal.FieldMask":                       true,
	"frugal.MaskOption":                      true,
	"frugal.NewFieldMask":                    true,
	"frugal.NewReusableDecoder":              true,
	"frugal.NoJIT":                           true,
	"frugal.Option":                          true,
	"frugal.Pretouch":                        true,
	"frugal.ReusableDecoder":                 true,
	"frugal.ReusableDecoder.DecodeObject":    true,
	"frugal.ReusableDecoder.Reset":           true,
	"frugal.SetMaxInlineDepth":               true,
	"frugal.SetMaxInlineILSize":              true,
	"frugal.WithFullFrameScan":               true,
	"frugal.WithMapKeys":                     true,
	"frugal.WithMaskCopy":                    true,
	"frugal.WithMaxInlineDepth":              true,
	"frugal.WithMaxInlineILSize":             true,
	"frugal.WithMaxPretouchDepth":            true,
	"frugal.WithSubMask":                     true,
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

func collectExportedSymbols(fset *token.FileSet, pkgKey string, f *ast.File) []exportedSymbol {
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

func checkDir(root string, allowedPkgs, allowedSyms map[string]bool) ([]string, error) {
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
			violations = append(violations, fmt.Sprintf("%s:1: public-api-freeze: new public package %q is forbidden", filepath.ToSlash(rel), pkgKey))
			return nil
		}
		for _, sym := range collectExportedSymbols(fset, pkgKey, f) {
			if !allowedSyms[sym.name] {
				relPos := sym.pos
				if r, rerr := filepath.Rel(root, sym.pos); rerr == nil {
					relPos = filepath.ToSlash(r)
				}
				violations = append(violations, fmt.Sprintf("%s: public-api-freeze: new exported symbol %q is forbidden", relPos, sym.name))
			}
		}
		return nil
	})
	sort.Strings(violations)
	return violations, err
}

func main() {
	root := flag.String("root", ".", "repository root directory to lint")
	flag.Parse()

	violations, err := checkDir(*root, frozenPublicPackages, frozenPublicAPI)
	if err != nil {
		fmt.Fprintf(os.Stderr, "apilint: %v\n", err)
		os.Exit(2)
	}
	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Fprintln(os.Stderr, v)
		}
		os.Exit(1)
	}
}
