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
	"testing"
	"unsafe"
)

func TestAppendPlanMapPointers(t *testing.T) {
	type node struct {
		B    []byte `frugal:"1,default,binary"`
		Next *node  `frugal:"2,optional,node"`
	}
	type row struct {
		B []byte `frugal:"1,default,binary"`
	}
	type holder struct {
		Keys   map[*node]*node `frugal:"1,default,map<node:node>"`
		Values map[int64]row   `frugal:"2,default,map<i64:row>"`
	}
	p := PlanAppend(reflect.TypeOf(holder{}))
	a := make([]byte, 20)
	k := &node{Next: &node{B: a[:3]}}
	v := &node{B: a[5:8]}
	h := holder{map[*node]*node{nil: nil, k: v}, map[int64]row{3: {B: a[12:16]}}}
	for i := range a {
		want := i < 3 || i >= 5 && i < 8 || i >= 12 && i < 16
		if got := p.Overlaps(a[i:i+1], unsafe.Pointer(&h)); got != want {
			t.Fatalf("at %d: got %t", i, got)
		}
	}
	k.Next = k
	if p.Overlaps(a[18:], unsafe.Pointer(&h)) {
		t.Fatal("cycle in a key alone is not an intersection")
	}
	k.B = a[18:]
	if !p.Overlaps(a[18:], unsafe.Pointer(&h)) {
		t.Fatal("missed intersecting recursive key")
	}
	k.Next, k.B = nil, nil
	v.Next = v
	if p.Overlaps(a[18:], unsafe.Pointer(&h)) {
		t.Fatal("cycle in a value alone is not an intersection")
	}
	v.B = a[18:]
	if !p.Overlaps(a[18:], unsafe.Pointer(&h)) {
		t.Fatal("missed intersecting recursive value")
	}
}

func TestOverlapByteIntervals(t *testing.T) {
	var buf [32]byte
	for i := 0; i <= len(buf); i++ {
		for j := i; j <= len(buf); j++ {
			for k := 0; k <= len(buf); k++ {
				for l := k; l <= len(buf); l++ {
					dst, src := buf[i:j], buf[k:l]
					want := i < j && k < l && i < l && k < j
					if got := overlapsBytes(dst, unsafe.Pointer(&src)); got != want {
						t.Fatalf("[%d:%d] vs [%d:%d] = %t, want %t", i, j, k, l, got, want)
					}
				}
			}
		}
	}
}

func TestOverlapDirectStride(t *testing.T) {
	type row struct {
		ID   int64  `frugal:"1,default,i64"`
		Body []byte `frugal:"2,default,binary"`
		Flag bool   `frugal:"3,default,bool"`
	}
	data := make([]byte, 256)
	values := make([]row, 17)
	ptrs := make([]*row, 2*len(values))
	for i := range values {
		values[i].Body = data[i*7 : i*7+3]
		ptrs[2*i+1] = &values[i]
	}
	for _, src := range []any{&values, &ptrs} {
		v := reflect.ValueOf(src).Elem()
		p := PlanAppend(v.Type())
		for i := range data {
			want := i/7 < len(values) && i%7 < 3
			if got := p.Overlaps(data[i:i+1], v.Addr().UnsafePointer()); got != want {
				t.Fatalf("%v at %d: got %v", v.Type(), i, got)
			}
		}
	}
}
