/*
 * Copyright 2022 CloudWeGo Authors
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

package defs

import (
	"reflect"
	"unsafe"
)

// AppendPlan restricts an overlap check to serialized fields that can
// reference mutable bytes. Never retain a value or buffer between calls.
type AppendPlan struct {
	key, elem *AppendPlan
	fields    []appendEdge
	selected  []appendEdge // serialized fields, including those without binary descendants
	live      bool
	kind      reflect.Kind
	typ       reflect.Type
	stride    uintptr
	// Positive offset + 1, for a single direct []byte region.
	direct uintptr
}
type appendEdge struct {
	off  uintptr
	plan *AppendPlan
}

// PlanAppend follows the same exported tag selection as DoResolveFields.
// Do not instantiate other types or invoke any user initializer.
func PlanAppend(t reflect.Type) *AppendPlan {
	seen := make(map[reflect.Type]*AppendPlan)
	var build func(reflect.Type) *AppendPlan
	build = func(t reflect.Type) *AppendPlan {
		if p := seen[t]; p != nil {
			return p
		}
		p := &AppendPlan{kind: t.Kind(), typ: t}
		seen[t] = p
		switch t.Kind() {
		case reflect.Slice:
			if t.Elem().Kind() == reflect.Uint8 {
				p.live = true
				p.direct = 1
			} else {
				p.elem = build(t.Elem())
				p.stride = t.Elem().Size()
			}
		case reflect.Pointer:
			p.elem = build(t.Elem())
		case reflect.Map:
			p.key, p.elem = build(t.Key()), build(t.Elem())
		case reflect.Struct:
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				if f.Anonymous || f.PkgPath != "" {
					continue
				}
				if _, ok := f.Tag.Lookup("frugal"); !ok {
					if _, ok := f.Tag.Lookup("thrift"); !ok {
						continue
					}
				}
				p.fields = append(p.fields, appendEdge{f.Offset, build(f.Type)})
			}
			if f, ok := t.FieldByName("_unknownFields"); ok && f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.Uint8 {
				off, typ := f.Offset, t
				for _, i := range f.Index[:len(f.Index)-1] {
					field := typ.Field(i)
					if field.Type.Kind() != reflect.Struct {
						return p
					}
					off += field.Offset
					typ = field.Type
				}
				p.fields = append(p.fields, appendEdge{off, build(f.Type)})
			}
		}
		return p
	}
	root := build(t)
	// Propagate reachability through recursive schemas before pruning.
	for changed := true; changed; {
		changed = false
		for _, p := range seen {
			if p.live {
				continue
			}
			p.live = (p.elem != nil && p.elem.live) || (p.key != nil && p.key.live)
			for _, f := range p.fields {
				p.live = p.live || f.plan.live
			}
			changed = changed || p.live
		}
	}
	if !root.live {
		return nil
	}
	for _, p := range seen {
		if p.key != nil && !p.key.live {
			p.key = nil
		}
		if p.elem != nil && !p.elem.live {
			p.elem = nil
		}
		p.selected = p.fields
		var fields []appendEdge
		for _, f := range p.fields {
			if f.plan.live {
				fields = append(fields, f)
			}
		}
		p.fields = fields
		if len(fields) == 1 && fields[0].plan.kind == reflect.Slice && fields[0].plan.elem == nil {
			p.direct = fields[0].off + 1
		}
	}
	return root
}

// Overlaps checks small values without a visited table. The budget
// counts visits as well as depth: a short DAG may have many paths.
func (p *AppendPlan) Overlaps(dst []byte, value unsafe.Pointer) bool {
	if len(dst) == 0 || value == nil {
		return false
	}
	if p.direct != 0 {
		return overlapsBytes(dst, unsafe.Add(value, p.direct-1))
	}
	left := 1024
	hit := p.intersects(dst, value, 0, &left)
	if left < 0 {
		return p.graphOverlaps(dst, value)
	}
	return hit
}

func (p *AppendPlan) Separate(dst []byte, value unsafe.Pointer) []byte {
	if len(dst) < cap(dst) && p.Overlaps(dst[len(dst):cap(dst)], value) {
		return dst[:len(dst):len(dst)]
	}
	return dst
}

func overlapsBytes(tail []byte, p unsafe.Pointer) bool {
	b := *(*[]byte)(p)
	return overlapsRange(tail, unsafe.Pointer(unsafe.SliceData(b)), len(b))
}

func overlapsRange(tail []byte, base unsafe.Pointer, n int) bool {
	if n == 0 || len(tail) == 0 {
		return false
	}
	// The source start must lie between the first destination byte
	// minus n-1 and its last byte, inclusive. Unsigned subtraction
	// covers both orders. The sum of two int lengths fits uintptr.
	last := len(tail) - 1
	return uintptr(unsafe.Pointer(&tail[last]))-uintptr(base) < uintptr(last)+uintptr(n)
}

// Count work already completed without forcing a second traversal of a
// wide terminal container. Only a subsequent descent needs the graph walk.
func spendOverlap(left *int, n int) {
	if n > *left {
		n = *left
	}
	*left -= n
}

// Only the header is read. The element size belongs to the actual slice type.
type overlapSlice struct {
	base   unsafe.Pointer
	n, cap int
}

func (p *AppendPlan) directSlice() bool {
	return p.elem.direct != 0 || p.elem.kind == reflect.Pointer && p.elem.elem.direct != 0
}

func (p *AppendPlan) checkDirectSlice(tail []byte, h *overlapSlice) bool {
	if len(tail) == 0 {
		return false
	}
	if p.elem.direct != 0 {
		base, off, stride := h.base, p.elem.direct-1, p.stride
		end := uintptr(h.n) * stride
		for i := uintptr(0); i < end; i += stride {
			if overlapsBytes(tail, unsafe.Add(base, i+off)) {
				return true
			}
		}
	} else {
		off := p.elem.elem.direct - 1
		for _, q := range unsafe.Slice((*unsafe.Pointer)(h.base), h.n) {
			if q != nil && overlapsBytes(tail, unsafe.Add(q, off)) {
				return true
			}
		}
	}
	return false
}

func (p *AppendPlan) intersects(tail []byte, v unsafe.Pointer, depth int, left *int) bool {
	if p.direct != 0 {
		spendOverlap(left, 1)
		return overlapsBytes(tail, unsafe.Add(v, p.direct-1))
	}
	*left--
	if depth >= 64 || *left < 0 {
		*left = -1
		return true
	}
	switch p.kind {
	case reflect.Pointer:
		child := *(*unsafe.Pointer)(v)
		return child != nil && p.elem.intersects(tail, child, depth+1, left)
	case reflect.Struct:
		for _, f := range p.fields {
			if f.plan.intersects(tail, unsafe.Add(v, f.off), depth+1, left) {
				return true
			}
		}
	case reflect.Slice:
		h := (*overlapSlice)(v)
		if p.directSlice() {
			spendOverlap(left, h.n)
			return p.checkDirectSlice(tail, h)
		}
		for i := 0; i < h.n; i++ {
			if p.elem.intersects(tail, unsafe.Add(h.base, uintptr(i)*p.stride), depth+1, left) {
				return true
			}
		}
	case reflect.Map:
		return p.checkMap(tail, v, depth, left)
	}
	return false
}

// A pointer-valued key or element is already its own pointer-sized
// representation. Follow it without allocating a box for each traversal.
func (p *AppendPlan) pointerTarget(tail []byte, ptr unsafe.Pointer, depth int, left *int) bool {
	if ptr == nil {
		spendOverlap(left, 1)
		return false
	}
	return p.elem.intersects(tail, ptr, depth+1, left)
}

func (p *AppendPlan) checkMap(tail []byte, v unsafe.Pointer, depth int, left *int) bool {
	if p.typ == reflect.TypeOf(map[string][]byte(nil)) {
		m := *(*map[string][]byte)(v)
		spendOverlap(left, len(m))
		for _, x := range m {
			if overlapsBytes(tail, unsafe.Pointer(&x)) {
				return true
			}
		}
		return false
	}
	m := reflect.NewAt(p.typ, v).Elem()
	if m.Len() == 0 {
		return false
	}
	var k, elem reflect.Value
	if p.key != nil && p.key.kind != reflect.Pointer {
		k = reflect.New(p.typ.Key())
	}
	if p.elem != nil && p.elem.kind != reflect.Pointer {
		elem = reflect.New(p.typ.Elem())
	}
	it := m.MapRange()
	for it.Next() {
		if p.key != nil && p.key.kind == reflect.Pointer {
			if p.key.pointerTarget(tail, it.Key().UnsafePointer(), depth+1, left) {
				return true
			}
		} else if p.key != nil {
			k.Elem().SetIterKey(it)
			if p.key.intersects(tail, k.UnsafePointer(), depth+1, left) {
				return true
			}
		}
		if p.elem != nil && p.elem.kind == reflect.Pointer {
			if p.elem.pointerTarget(tail, it.Value().UnsafePointer(), depth+1, left) {
				return true
			}
		} else if p.elem != nil {
			elem.Elem().SetIterValue(it)
			if p.elem.intersects(tail, elem.UnsafePointer(), depth+1, left) {
				return true
			}
		}
	}
	return false
}
