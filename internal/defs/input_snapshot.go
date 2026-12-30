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
	"sort"
	"unsafe"
)

// Source returns the original typed value unless the destination can
// overwrite a binary field. Never repoint fields on the
// caller's object, even temporarily. A type initializer can reenter Tero.
//
// A byte slice that can be overwritten is copied before the first header
// is written. Other payloads stay in place. Rebuild containers that can
// lead to such slices and keep shared pointers shared, including map keys.
// The ordinary encoder still writes to the actual destination exactly once.
func (p *AppendPlan) Source(out []byte, src unsafe.Pointer) unsafe.Pointer {
	if !p.Overlaps(out, src) {
		return src
	}
	return p.Snapshot(out, src, false)
}

// Snapshot builds the private input after Overlaps reports a collision.
// A writer may keep any individual binary field after the call returns.
func (p *AppendPlan) Snapshot(out []byte, src unsafe.Pointer, writer bool) unsafe.Pointer {
	s := inputSnapshot{out: out}
	root := reflect.New(p.typ)
	s.assign(p, root.Elem(), reflect.NewAt(p.typ, src).Elem())
	// Deep or cyclic references must not recurse on the Go stack.
	for len(s.pending) != 0 {
		i := len(s.pending) - 1
		job := s.pending[i]
		s.pending = s.pending[:i]
		s.fill(job)
	}
	s.copyBodies(writer)
	// Map insertion copies the key and element, including slice headers.
	// Install the entries only after those headers have their final values.
	for _, e := range s.entries {
		e.m.SetMapIndex(e.k, e.v)
	}
	return root.UnsafePointer()
}

type inputRef struct {
	plan *AppendPlan
	base unsafe.Pointer
	n    int
}

type inputJob struct {
	plan     *AppendPlan
	dst, src reflect.Value
}

type bodyView struct {
	src []byte
	dst reflect.Value
}
type inputEntry struct {
	m, k, v reflect.Value
}

type inputSnapshot struct {
	entries []inputEntry
	bodies  []bodyView
	out     []byte
	seen    map[inputRef]reflect.Value
	pending []inputJob
}

func (s *inputSnapshot) assign(p *AppendPlan, dst, src reflect.Value) {
	if p == nil || (!p.live && p.kind != reflect.Struct) {
		dst.Set(src)
		return
	}
	if p.kind == reflect.Struct {
		// Map contents are not addressable. Keep the entire original key
		// so fields that participate in Go equality retain their values.
		if !src.CanAddr() {
			temp := reflect.New(p.typ).Elem()
			temp.Set(src)
			dst.Set(src)
			src = temp
		}
		d, v := dst.Addr().UnsafePointer(), src.Addr().UnsafePointer()
		for _, f := range p.selected {
			t := f.plan.typ
			s.assign(f.plan, reflect.NewAt(t, unsafe.Add(d, f.off)).Elem(),
				reflect.NewAt(t, unsafe.Add(v, f.off)).Elem())
		}
		return
	}
	if src.IsNil() {
		dst.SetZero()
		return
	}
	ref := inputRef{plan: p, base: src.UnsafePointer()}
	if p.kind == reflect.Slice {
		ref.n = src.Len()
		if p.elem == nil {
			if overlapsRange(s.out, ref.base, ref.n) {
				s.bodies = append(s.bodies, bodyView{src.Bytes(), dst})
			} else {
				dst.Set(src)
			}
			return
		}
	}
	if s.seen == nil {
		s.seen = make(map[inputRef]reflect.Value)
	}
	if q, ok := s.seen[ref]; ok {
		dst.Set(q)
		return
	}
	var v reflect.Value
	switch p.kind {
	case reflect.Pointer:
		v = reflect.New(p.typ.Elem())
	case reflect.Slice:
		v = reflect.MakeSlice(p.typ, ref.n, ref.n)
	case reflect.Map:
		v = reflect.MakeMapWithSize(p.typ, src.Len())
	}
	s.seen[ref] = v
	dst.Set(v)
	s.pending = append(s.pending, inputJob{p, v, src})
}

func (s *inputSnapshot) entry(p *AppendPlan, src reflect.Value) reflect.Value {
	if p == nil {
		return src
	}
	dst := reflect.New(p.typ).Elem()
	s.assign(p, dst, src)
	return dst
}

func (s *inputSnapshot) fill(j inputJob) {
	p, dst, src := j.plan, j.dst, j.src
	switch p.kind {
	case reflect.Pointer:
		s.assign(p.elem, dst.Elem(), src.Elem())
	case reflect.Slice:
		for i := 0; i < src.Len(); i++ {
			s.assign(p.elem, dst.Index(i), src.Index(i))
		}
	case reflect.Map:
		it := src.MapRange()
		for it.Next() {
			k := s.entry(p.key, it.Key())
			v := s.entry(p.elem, it.Value())
			s.entries = append(s.entries, inputEntry{dst, k, v})
		}
	}
}

// Keep source slices as GC references. Use integer addresses only to order
// their starts and compute distances, never to construct another pointer.
func bodyStart(b []byte) uintptr {
	return uintptr(unsafe.Pointer(unsafe.SliceData(b)))
}

func (s *inputSnapshot) copyBodies(writer bool) {
	b := s.bodies
	if !writer || len(b) < 2 {
		copyBodyRanges(b, ^uintptr(0))
		return
	}

	// Group similar lengths before sorting by address. Otherwise alternating
	// small and large views could force a separate large copy at every step.
	// Each band starts at m. A span of starts up to m/2 and lengths up to
	// m + m/2 keep the backing allocation at most twice any retained view.
	sort.Slice(b, func(i, j int) bool { return len(b[i].src) < len(b[j].src) })
	for len(b) > 0 {
		m, k := len(b[0].src), 1
		for k < len(b) && len(b[k].src)-m <= m/2 {
			k++
		}
		copyBodyRanges(b[:k], uintptr(m/2))
		b = b[k:]
	}
}

// copyBodyRanges never reads beyond a slice, even when the union is
// larger than any one input.
func copyBodyRanges(b []bodyView, maxShift uintptr) {
	if len(b) > 1 {
		sort.Slice(b, func(i, j int) bool { return bodyStart(b[i].src) < bodyStart(b[j].src) })
	}
	for len(b) > 0 {
		first := b[0].src
		n, k := len(first), 1
		for k < len(b) {
			part := b[k].src
			d := bodyStart(part) - bodyStart(first)
			if d > maxShift || d >= uintptr(n) || d > uintptr(^uint(0)>>1)-uintptr(len(part)) {
				break
			}
			if end := int(d) + len(part); end > n {
				n = end
			}
			k++
		}
		buf := make([]byte, n)
		filled := 0
		for _, v := range b[:k] {
			off := int(bodyStart(v.src) - bodyStart(first))
			end := off + len(v.src)
			if end > filled {
				copy(buf[filled:end], v.src[filled-off:])
				filled = end
			}
			v.dst.SetBytes(buf[off:end:end])
		}
		b = b[k:]
	}
}
