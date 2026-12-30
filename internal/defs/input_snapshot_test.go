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
	"bytes"
	"reflect"
	"runtime"
	"testing"
	"unsafe"
)

func TestSnapshotKeepsGraphIdentity(t *testing.T) {
	type body []byte
	type node struct {
		Body    body  `frugal:"1,default,binary"`
		Next    *node `frugal:"2,optional,node"`
		Ignored []byte
	}
	type key struct {
		Payload *body `frugal:"1,optional,binary"`
		// Still part of Go equality even though both keys serialize alike.
		Order int
	}
	type doc struct {
		Head           *node           `frugal:"1,optional,node"`
		ByPointer      map[*node]*node `frugal:"2,default,map<node:node>"`
		ByValue        map[key]node    `frugal:"3,default,map<key:node>"`
		Units          []body          `thrift:"units,4,optional"`
		_unknownFields []byte
	}
	buf := body("abcdefghijklmnop")
	a, b := &node{Body: buf[:1], Ignored: buf}, &node{Body: buf[:1]}
	a.Next, b.Next = b, a
	k := body(buf[2:3])
	x := doc{a, map[*node]*node{a: b, b: a, nil: nil}, map[key]node{{&k, 1}: *a, {&k, 2}: *b},
		[]body{nil, {}, buf[:2], buf[8:]}, buf[1:3]}
	p := PlanAppend(reflect.TypeOf(x))
	// A cycle can conservatively trigger a copy at the depth guard.
	flat := doc{Head: &node{Body: buf}}
	if p.Source([]byte("outside"), unsafe.Pointer(&flat)) != unsafe.Pointer(&flat) {
		t.Fatal("copied a disjoint value")
	}
	got := (*doc)(p.Source(buf[:4], unsafe.Pointer(&x)))
	if got == &x || got.Head == a || got.Head == got.Head.Next || got.Head.Next.Next != got.Head ||
		len(got.ByPointer) != 3 || got.ByPointer[got.Head] != got.Head.Next ||
		got.ByPointer[got.Head.Next] != got.Head || len(got.ByValue) != 2 {
		t.Fatal("lost sharing, a cycle or a key")
	}
	if got.Head.Ignored != nil || x.Head != a || a.Next != b || &a.Body[0] != &buf[0] ||
		got.Units[0] != nil || got.Units[1] == nil || &got.Units[3][0] != &buf[8] {
		t.Fatal("changed non-wire state, nil/empty, or disjoint payload")
	}
	copy(buf, "XXXX")
	runtime.GC()
	if !bytes.Equal(got.Head.Body, []byte("a")) || string(got.Units[2]) != "ab" || string(got._unknownFields) != "bc" {
		t.Fatal("binary data overwritten")
	}
	for k, v := range got.ByValue {
		if string(*k.Payload) != "c" || string(v.Body) != "a" || v.Next != got.Head && v.Next != got.Head.Next {
			t.Fatalf("map key %d lost its referenced data", k.Order)
		}
	}
}

func TestSnapshotLongChain(t *testing.T) {
	type node struct {
		B    []byte `frugal:"1,default,binary"`
		Next *node  `frugal:"2,optional,node"`
	}
	tail := &node{B: []byte("end")}
	head := tail
	for i := 0; i < 3000; i++ {
		head = &node{Next: head}
	}
	p := PlanAppend(reflect.TypeOf(*head))
	y := (*node)(p.Source(tail.B, unsafe.Pointer(head)))
	copy(tail.B, "bad")
	for y.Next != nil {
		y = y.Next
	}
	if string(y.B) != "end" {
		t.Fatal("deep payload lost")
	}
}

func TestSnapshotSharedAndDeepInputs(t *testing.T) {
	type leaf struct {
		B []byte `frugal:"1,default,binary"`
	}
	type node struct {
		L    *node          `frugal:"1,optional,node"`
		R    *node          `frugal:"2,optional,node"`
		List [][]byte       `frugal:"3,default,list<binary>"`
		More map[*leaf]leaf `frugal:"4,default,map<leaf:leaf>"`
	}
	p := PlanAppend(reflect.TypeOf(node{}))
	buf := []byte("touch")
	separate := []byte("other")
	l := [][]byte{separate, buf}
	end := &node{}
	n := end
	for i := 0; i < 25; i++ {
		n = &node{L: n, R: n}
	}
	check := func(want bool) {
		t.Helper()
		if got := p.Overlaps(buf, unsafe.Pointer(n)); got != want {
			t.Fatalf("got overlap %t want %t", got, want)
		}
		if want == (p.Source(buf, unsafe.Pointer(n)) == unsafe.Pointer(n)) {
			t.Fatal("wrong source choice")
		}
	}
	check(false)
	end.More = map[*leaf]leaf{{separate}: {buf}}
	check(true)
	end.More = map[*leaf]leaf{{buf}: {separate}}
	check(true)
	end.More = nil
	end.R = n
	check(false)
	end.List = l
	n.List = l[:1]
	check(true)
	end.R = nil
	end.List = nil
	for i := 0; i < 3000; i++ {
		n = &node{L: n}
	}
	check(false)
	end.List = l
	check(true)
}

func TestSnapshotOverlappingRanges(t *testing.T) {
	type namedByte uint8
	type numbers []namedByte
	type piece struct {
		Data []byte `frugal:"1,default,binary"`
	}
	type sample struct {
		Pieces map[int32]piece `frugal:"1,default,map<i32:piece>"`
		Whole  numbers         `frugal:"2,default,binary"`
		Tail   []byte          `frugal:"3,default,binary"`
	}
	data := []byte("abcdefghijklmnopqrstuvwxyz")
	full := numbers(unsafe.Slice((*namedByte)(unsafe.Pointer(&data[2])), 13))
	x := sample{map[int32]piece{1: {data[0:8]}, 2: {data[7:12]}, 3: {data[12:19]}}, full, data[24:]}
	p := PlanAppend(reflect.TypeOf(x))
	y := (*sample)(p.Source(data, unsafe.Pointer(&x)))
	for i := range data {
		data[i] = 0
	}
	runtime.GC()
	if string(y.Pieces[1].Data) != "abcdefgh" || string(y.Pieces[2].Data) != "hijkl" ||
		string(y.Pieces[3].Data) != "mnopqrs" || string(y.Tail) != "yz" {
		t.Fatal("map value or independent range changed")
	}
	if !reflect.DeepEqual(y.Whole, numbers{'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n', 'o'}) {
		t.Fatal("bad named slice")
	}
	if &y.Pieces[1].Data[7] != &y.Pieces[2].Data[0] || unsafe.Pointer(&y.Whole[10]) != unsafe.Pointer(&y.Pieces[3].Data[0]) {
		t.Fatal("duplicate backing for overlapping ranges")
	}
	for _, v := range y.Pieces {
		if len(v.Data) != cap(v.Data) {
			t.Fatal("capacity extends outside range")
		}
	}
}

func TestOverlapDirectWorkBudget(t *testing.T) {
	type leaf struct {
		Data []byte `frugal:"1,default,binary"`
	}
	out, detached := []byte("output"), []byte("data")
	binaries := make([][]byte, 2049)
	objects := make([]*leaf, len(binaries))
	fastMap := make(map[string][]byte, len(binaries))
	values := make(map[int32]leaf, len(binaries))
	keys := make(map[*leaf]bool, len(binaries))
	for i := range binaries {
		binaries[i] = detached
		objects[i] = &leaf{Data: detached}
		fastMap[string(rune(i))] = detached
		values[int32(i)] = leaf{Data: detached}
		keys[objects[i]] = true
	}
	check := func(large, repeated any) {
		t.Helper()
		v := reflect.ValueOf(large).Elem()
		p := PlanAppend(v.Type())
		left := 1024
		if p.intersects(out, v.Addr().UnsafePointer(), 0, &left) || left != 0 {
			t.Fatalf("%s: a complete direct scan should consume the budget without restarting, left=%d", v.Type(), left)
		}
		v = reflect.ValueOf(repeated).Elem()
		p = PlanAppend(v.Type())
		left = 1024
		if !p.intersects(out, v.Addr().UnsafePointer(), 0, &left) || left >= 0 {
			t.Fatalf("%s: second scan must hand off to graph, left=%d", v.Type(), left)
		}
		if p.Overlaps(out, v.Addr().UnsafePointer()) {
			t.Fatalf("%s: shared storage alone is not a hit", v.Type())
		}
	}
	check(&binaries, &[][][]byte{binaries, binaries})
	check(&objects, &[][]*leaf{objects, objects})
	check(&fastMap, &[]map[string][]byte{fastMap, fastMap})
	check(&values, &[]map[int32]leaf{values, values})
	check(&keys, &[]map[*leaf]bool{keys, keys})

	binaries[len(binaries)-1] = out
	views := [][][]byte{binaries[:len(binaries)-1], binaries}
	if !PlanAppend(reflect.TypeOf(views)).Overlaps(out, unsafe.Pointer(&views)) {
		t.Fatal("missed the last element of a longer view")
	}
}

func TestOverlapGraphIterator(t *testing.T) {
	type leaf struct {
		Next *leaf  `frugal:"1,optional,leaf"`
		Data []byte `frugal:"2,default,binary"`
	}
	type key struct {
		Ref *leaf `frugal:"1,optional,leaf"`
	}
	type row struct {
		Bodies [][]byte `frugal:"1,default,list<binary>"`
	}
	dst, other := []byte("touch"), []byte("other")
	m := map[key]row{}
	for i := 0; i < 8; i++ {
		k := &leaf{Data: other}
		k.Next = k
		m[key{k}] = row{[][]byte{other}}
	}
	plan := PlanAppend(reflect.TypeOf(m))
	check := func(want bool) {
		t.Helper()
		if plan.graphOverlaps(dst, unsafe.Pointer(&m)) != want || plan.Overlaps(dst, unsafe.Pointer(&m)) != want {
			t.Fatalf("want overlap %t", want)
		}
	}
	check(false)
	for k, v := range m {
		k.Ref.Data = dst
		check(true)
		k.Ref.Data = other
		v.Bodies[0] = dst
		check(true)
		v.Bodies[0] = other
		check(false)
	}
}

// A writer can hold just one result beyond EncodeObject. Overlapping views
// close in size and address should still share the same snapshot.
func TestWriterSnapshotGroups(t *testing.T) {
	type record struct {
		Parts [][]byte `frugal:"1,default,list<binary>"`
	}
	data := make([]byte, 65536+128)
	for i := range data {
		data[i] = byte(i*17 + i/251)
	}
	x := &record{}
	for i := 0; i < 64; i += 2 {
		x.Parts = append(x.Parts, data[i:i+4096], data[i+1:i+1+65536])
	}
	p := PlanAppend(reflect.TypeOf(*x))
	y := (*record)(p.Snapshot(data, unsafe.Pointer(x), true))
	if &y.Parts[0][1] == &y.Parts[1][0] {
		t.Fatal("held short view would retain the large backing store")
	}
	for i, b := range y.Parts {
		if &b[0] != &y.Parts[i%2][i-i%2] {
			t.Fatalf("lost shared backing for part %d", i)
		}
		if cap(b) != len(b) || !bytes.Equal(b, x.Parts[i]) {
			t.Fatalf("bad part %d", i)
		}
	}

	// Inclusive bounds for length and offset, followed by each first miss.
	x.Parts = [][]byte{data[:4096], data[2048 : 2048+6144], data[2049 : 2049+4096], data[1 : 1+6145]}
	z := (*record)(p.Snapshot(data, unsafe.Pointer(x), true))
	if &z.Parts[0][2048] != &z.Parts[1][0] || &z.Parts[0][2049] == &z.Parts[2][0] || &z.Parts[0][1] == &z.Parts[3][0] {
		t.Fatal("wrong group boundary")
	}
	ordinary := (*record)(p.Source(data, unsafe.Pointer(x)))
	if &ordinary.Parts[0][1] != &ordinary.Parts[3][0] {
		t.Fatal("bounded a snapshot without an external writer")
	}
	copyOfData := bytes.Clone(data)
	for i := range data {
		data[i] = 0
	}
	runtime.GC()
	for i, b := range y.Parts {
		if !bytes.Equal(b, copyOfData[i:i+len(b)]) {
			t.Fatalf("held part %d changed", i)
		}
	}
}
