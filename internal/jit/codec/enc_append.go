//go:build arm64 || amd64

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

package codec

import (
	"math"
	"math/bits"
	"reflect"
	"sync/atomic"

	"github.com/cloudwego/frugal/internal/defs"
)

// appendField identifies the first directly encoded container in the root.
// Use the resolved schema so skipped fields and thrift tags work as usual.
// Do not keep type descriptors, input values or caller storage in this hint.
type appendField struct {
	index    uint16 // one-based, zero if this type has no eligible field
	wrappers uint8
}

func selectAppendField(t reflect.Type, fields []defs.Field) appendField {
	for _, f := range fields {
		switch f.Type.T {
		case defs.T_list, defs.T_set, defs.T_binary:
			if f.Type.S.Kind() != reflect.Slice {
				continue
			}
		case defs.T_map:
			if f.Type.S.Kind() != reflect.Map {
				continue
			}
		default:
			continue
		}
		for i := 0; i < t.NumField() && i < math.MaxUint16; i++ {
			sf := t.Field(i)
			if sf.Offset != uintptr(f.F) || sf.Type != f.Type.S {
				continue
			}
			result := appendField{index: uint16(i + 1)}
			// Ignore singleton wrappers, but never follow a map value, a
			// string or a binary payload. Stop after a bounded number of hops.
			for elem := f.Type; result.wrappers < 12 && (elem.T == defs.T_list || elem.T == defs.T_set); elem = elem.V {
				if elem.V == nil || (elem.V.T != defs.T_list && elem.V.T != defs.T_set) || elem.V.S.Kind() != reflect.Slice {
					break
				}
				result.wrappers++
			}
			return result
		}
		break
	}
	return appendField{}
}

// Allocate the size hints on the first append into a zero-capacity slice.
// A stale size can only change the initial allocation. The normal writer
// still checks its bounds, validates sets and retries with the exact size.
type appendSizes [16]atomic.Uint32

func (p *encProg) emptyHint(val any) *atomic.Uint32 {
	root := reflect.Indirect(reflect.ValueOf(val))
	if root.Kind() != reflect.Struct || root.Type() != p.vt {
		return &p.encSizeHint
	}
	field := root.Field(int(p.appendField.index) - 1)
	for depth := p.appendField.wrappers; depth > 0 && field.Len() == 1; depth-- {
		field = field.Index(0)
	}
	slot := bits.Len(uint(field.Len()))
	sizes := p.emptySizes.Load()
	if sizes == nil {
		sizes = new(appendSizes)
		if !p.emptySizes.CompareAndSwap(nil, sizes) {
			sizes = p.emptySizes.Load()
		}
	}
	if slot >= len(sizes) {
		slot = len(sizes) - 1
	}
	return &sizes[slot]
}
