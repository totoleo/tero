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

package defs

import (
	"reflect"
	"unsafe"
)

// graphOverlaps only runs when a bounded tree walk was inconclusive.
// A repeated pointer is safe to skip here: the only question is whether
// any byte source intersects the output, not how often it is serialized.
func (p *AppendPlan) graphOverlaps(dst []byte, src unsafe.Pointer) bool {
	// A container keeps only its continuation, never all its children.
	// The key and value boxes stay valid until both descendants finish.
	type mapCursor struct {
		iter      reflect.MapIter
		key, elem reflect.Value
	}
	type item struct {
		plan *AppendPlan
		src  unsafe.Pointer
		next int
		m    *mapCursor
	}
	seen := make(map[inputRef]bool)
	work := []item{{plan: p, src: src}}
	for len(work) > 0 {
		i := len(work) - 1
		cur := &work[i]
		plan, v := cur.plan, cur.src
		if plan.direct != 0 {
			if overlapsBytes(dst, unsafe.Add(v, plan.direct-1)) {
				return true
			}
			work = work[:i]
			continue
		}
		switch plan.kind {
		case reflect.Struct:
			// Scan direct fields here. Keep a continuation only if a
			// second child needs the parent after the first finishes.
			var child item
			for ; cur.next < len(plan.fields); cur.next++ {
				f := plan.fields[cur.next]
				ptr := unsafe.Add(v, f.off)
				if f.plan.direct != 0 {
					if overlapsBytes(dst, unsafe.Add(ptr, f.plan.direct-1)) {
						return true
					}
					continue
				}
				switch f.plan.kind {
				case reflect.Pointer, reflect.Map:
					if *(*unsafe.Pointer)(ptr) == nil {
						continue
					}
				case reflect.Slice:
					if (*overlapSlice)(ptr).n == 0 {
						continue
					}
				}
				if child.plan != nil {
					break
				}
				child = item{plan: f.plan, src: ptr}
			}
			if child.plan != nil {
				if cur.next == len(plan.fields) {
					*cur = child
				} else {
					work = append(work, child)
				}
				continue
			}
		case reflect.Pointer:
			child := *(*unsafe.Pointer)(v)
			if child == nil {
				break
			}
			// Direct targets cannot lead back into the graph.
			if plan.elem.direct == 0 {
				ref := inputRef{plan: plan, base: child}
				if seen[ref] {
					break
				}
				seen[ref] = true
			}
			*cur = item{plan: plan.elem, src: child}
			continue
		case reflect.Slice:
			h := (*overlapSlice)(v)
			if cur.next == 0 {
				ref := inputRef{plan: plan, base: h.base, n: h.n}
				if h.n == 0 || seen[ref] {
					break
				}
				seen[ref] = true
				if plan.directSlice() {
					if plan.checkDirectSlice(dst, h) {
						return true
					}
					break
				}
			}
			if cur.next < h.n {
				ptr := unsafe.Add(h.base, uintptr(cur.next)*plan.stride)
				cur.next++
				work = append(work, item{plan: plan.elem, src: ptr})
				continue
			}
		case reflect.Map:
			if cur.m == nil {
				value := reflect.NewAt(plan.typ, v).Elem()
				ref := inputRef{plan: plan, base: value.UnsafePointer()}
				if value.Len() == 0 || seen[ref] {
					break
				}
				seen[ref] = true
				cur.m = &mapCursor{}
				cur.m.iter.Reset(value)
				if plan.key != nil {
					cur.m.key = reflect.New(plan.key.typ).Elem()
				}
				if plan.elem != nil {
					cur.m.elem = reflect.New(plan.elem.typ).Elem()
				}
			}
			m := cur.m
			if m.iter.Next() {
				if plan.elem != nil {
					m.elem.SetIterValue(&m.iter)
					work = append(work, item{plan: plan.elem, src: m.elem.Addr().UnsafePointer()})
				}
				if plan.key != nil {
					m.key.SetIterKey(&m.iter)
					work = append(work, item{plan: plan.key, src: m.key.Addr().UnsafePointer()})
				}
				continue
			}
		}
		work = work[:i]
	}
	return false
}
