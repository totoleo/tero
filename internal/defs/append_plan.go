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
		fields := p.fields[:0]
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

func (p *AppendPlan) Separate(dst []byte, value unsafe.Pointer) []byte {
	if len(dst) < cap(dst) && p.intersects(dst[len(dst):cap(dst)], value, 0) {
		return dst[:len(dst):len(dst)]
	}
	return dst
}

func overlapsBytes(tail []byte, p unsafe.Pointer) bool {
	b := *(*[]byte)(p)
	if len(b) == 0 {
		return false
	}
	x := uintptr(unsafe.Pointer(unsafe.SliceData(tail)))
	y := uintptr(unsafe.Pointer(unsafe.SliceData(b)))
	return x-y < uintptr(len(b)) || y-x < uintptr(len(tail))
}

func (p *AppendPlan) intersects(tail []byte, v unsafe.Pointer, depth int) bool {
	if p.direct != 0 {
		return overlapsBytes(tail, unsafe.Add(v, p.direct-1))
	}
	if depth >= 64 {
		return true
	}
	switch p.kind {
	case reflect.Pointer:
		child := *(*unsafe.Pointer)(v)
		return child != nil && p.elem.intersects(tail, child, depth+1)
	case reflect.Struct:
		for _, f := range p.fields {
			if f.plan.intersects(tail, unsafe.Add(v, f.off), depth+1) {
				return true
			}
		}
	case reflect.Slice:
		// Only the header is read. The element size belongs to the actual slice type.
		h := (*struct {
			base   unsafe.Pointer
			n, cap int
		})(v)
		if p.elem.direct != 0 {
			for i := 0; i < h.n; i++ {
				if overlapsBytes(tail, unsafe.Add(h.base, uintptr(i)*p.stride+(p.elem.direct-1))) {
					return true
				}
			}
		} else if p.elem.kind == reflect.Pointer && p.elem.elem.direct != 0 {
			for _, q := range unsafe.Slice((*unsafe.Pointer)(h.base), h.n) {
				if q != nil && overlapsBytes(tail, unsafe.Add(q, p.elem.elem.direct-1)) {
					return true
				}
			}
		} else {
			for i := 0; i < h.n; i++ {
				if p.elem.intersects(tail, unsafe.Add(h.base, uintptr(i)*p.stride), depth+1) {
					return true
				}
			}
		}
	case reflect.Map:
		return p.checkMap(tail, v, depth)
	}
	return false
}

func (p *AppendPlan) checkMap(tail []byte, v unsafe.Pointer, depth int) bool {
	if p.typ == reflect.TypeOf(map[string][]byte(nil)) {
		for _, x := range *(*map[string][]byte)(v) {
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
	if p.key != nil {
		k = reflect.New(p.typ.Key())
	}
	if p.elem != nil {
		elem = reflect.New(p.typ.Elem())
	}
	it := m.MapRange()
	for it.Next() {
		if p.key != nil {
			k.Elem().SetIterKey(it)
			if p.key.intersects(tail, k.UnsafePointer(), depth+1) {
				return true
			}
		}
		if p.elem != nil {
			elem.Elem().SetIterValue(it)
			if p.elem.intersects(tail, elem.UnsafePointer(), depth+1) {
				return true
			}
		}
	}
	return false
}
