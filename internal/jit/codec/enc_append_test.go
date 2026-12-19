//go:build (amd64 || arm64) && !race && !appengine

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
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudwego/frugal/internal/opts"
)

type appendProbe struct {
	Ignored []int64
	Header  int32        `frugal:"2,required,i32"`
	Label   string       `frugal:"99,default,string"`
	Rows    [][][]string `frugal:"4,default,list<list<list<string>>>"`
	Other   []string     `frugal:"8,default,list<string>"`
}
type appendBlob struct {
	M [][]byte `frugal:"1,default,list<binary>"`
}
type appendTable struct {
	Data map[int32]string `thrift:"Data,12,default"`
}
type appendOnlySet struct {
	Values [][]int32 `frugal:"1,default,list<set<i32>>"`
}

func appendProgram(t *testing.T, value any) *encProg {
	t.Helper()
	typ := reflect.TypeOf(value)
	p, err := resolveEncoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEmptyHintLayout(t *testing.T) {
	probe := appendProbe{Ignored: make([]int64, 36), Other: make([]string, 65)}
	p := appendProgram(t, probe)
	if p.appendField != (appendField{index: 4, wrappers: 2}) {
		t.Fatal("field", p.appendField)
	}
	check := func(v any, slot int) {
		t.Helper()
		if got := p.emptyHint(v); got != &p.emptySizes.Load()[slot] {
			t.Fatalf("%T expected class %d", v, slot)
		}
	}
	check(probe, 0)
	for _, pair := range [][2]int{{0, 0}, {1, 1}, {2, 2}, {3, 2}, {8, 4}, {321, 9}, {32768, 15}, {65537, 15}} {
		probe.Rows = [][][]string{{make([]string, pair[0])}}
		check(probe, pair[1])
		check(&probe, pair[1])
	}
	probe.Rows = append(probe.Rows, nil)
	check(&probe, 2)
	probe.Rows = probe.Rows[:1]
	probe.Rows[0] = nil
	check(probe, 0)
	p = appendProgram(t, appendBlob{})
	check(&appendBlob{M: [][]byte{bytes.Repeat([]byte{0xff}, 700)}}, 1)
	p = appendProgram(t, appendTable{})
	check(appendTable{}, 0)
	check(&appendTable{Data: map[int32]string{1: "a", 3: "b"}}, 2)
	p = appendProgram(t, appendOnlySet{})
	check(&appendOnlySet{Values: [][]int32{{1, 2, 3, 4}}}, 3)
	type outer struct {
		Items *appendProbe `frugal:"1,optional,appendProbe"`
	}
	if appendProgram(t, outer{}).appendField.index != 0 {
		t.Fatal("picked a nested struct")
	}
}

func TestEmptyHintBoundaries(t *testing.T) {
	type series []int64
	type record struct {
		List []series `frugal:"1,optional,list<list<i64>>"`
	}
	type opaque struct {
		Data []byte `frugal:"1,default,binary"`
	}
	type tables struct {
		Items []map[int32]string `frugal:"1,default,list<map<i32:string>>"`
	}
	deep := reflect.TypeOf(int32(0))
	tag := "i32"
	for i := 0; i < 14; i++ {
		deep = reflect.SliceOf(deep)
		tag = "list<" + tag + ">"
	}
	root := reflect.StructOf([]reflect.StructField{{
		Name: "Items", Type: deep, Tag: reflect.StructTag(`frugal:"1,default,` + tag + `"`),
	}})
	// A branch after the twelfth level must not be inspected for sizing.
	branch := reflect.ValueOf(make([]int32, 43))
	for i := 0; i < 13; i++ {
		outer := reflect.MakeSlice(reflect.SliceOf(branch.Type()), 1, 1)
		outer.Index(0).Set(branch)
		branch = outer
	}
	item := reflect.New(root)
	item.Elem().Field(0).Set(branch)
	for _, tc := range []struct {
		v     any
		depth uint8
		slot  int
	}{
		{&record{List: []series{{1, 2, 3, 4}}}, 1, 3},
		{&opaque{Data: []byte("abc")}, 0, 2},
		{&tables{Items: []map[int32]string{{1: "x", 2: "y"}}}, 0, 1},
		{item.Interface(), 12, 1},
	} {
		p := appendProgram(t, reflect.Indirect(reflect.ValueOf(tc.v)).Interface())
		if p.appendField.index == 0 || p.appendField.wrappers != tc.depth {
			t.Fatalf("%T unexpected plan %+v", tc.v, p.appendField)
		}
		if ptr := p.emptyHint(tc.v); ptr != &p.emptySizes.Load()[tc.slot] {
			t.Fatalf("%T expected class %d", tc.v, tc.slot)
		}
		if p.emptyHint((*record)(nil)) != &p.encSizeHint || p.emptyHint(&tc.v) != &p.encSizeHint {
			t.Fatal("did not fall back")
		}
	}
	if b, err := AppendObject(nil, (*record)(nil)); err != nil || len(b) != 0 {
		t.Fatal(b, err)
	}
}

func TestEmptyHintOutput(t *testing.T) {
	type outputRows struct {
		Rows []string `frugal:"1,default,list<string>"`
	}
	p := appendProgram(t, outputRows{})
	original := p.emptySizes.Load()
	test := func(v any, base, room int) {
		t.Helper()
		wire := make([]byte, EncodedSize(v))
		if n, e := EncodeObject(wire, nil, v); e != nil || n != len(wire) {
			t.Fatal(n, e)
		}
		buffer := bytes.Repeat([]byte{0x87}, base+room+1)
		out, e := AppendObject(buffer[:base:base+room], v)
		if e != nil || buffer[base+room] != 0x87 || !bytes.Equal(out, append(bytes.Repeat([]byte{0x87}, base), wire...)) {
			t.Fatalf("%T prefix %d room %d err %v", v, base, room, e)
		}
	}
	v := &outputRows{Rows: []string{"first", "second", "third"}}
	n := EncodedSize(v)
	for _, space := range []int{1, 2, n - 1, n, n + 1, 4096} {
		test(v, 0, space)
		test(*v, 5, space)
	}
	test(v, 5, 0)
	if p.emptySizes.Load() != original {
		t.Fatal("storage already supplied")
	}
	old := p.encSizeHint.Load()
	for _, size := range []int{0, 8000, 3, maxAdaptiveEncHint + 1, 0, 128, 32} {
		v.Rows[1] = strings.Repeat("x", size)
		test(*v, 0, 0)
		test(v, 0, 0)
		groups := p.emptySizes.Load()
		if groups == nil || groups[2].Load() == 0 || groups[2].Load() > maxAdaptiveEncHint || old != p.encSizeHint.Load() {
			t.Fatal("shared size state")
		}
	}
	for _, value := range []any{
		&appendBlob{M: [][]byte{{0, 1}, nil, bytes.Repeat([]byte("z"), 123)}},
		appendTable{Data: map[int32]string{21: "single"}},
		&appendProbe{Rows: [][][]string{{{"nested"}}}},
	} {
		test(value, 0, 0)
	}
	set := &appendOnlySet{Values: [][]int32{{1, 2, 3, 4}}}
	test(set, 0, 0)
	set.Values[0][2] = 2
	if _, err := AppendObject(nil, set); err == nil {
		t.Fatal("duplicate set")
	}
}

func TestEmptyHintConcurrent(t *testing.T) {
	type stream struct {
		Rows [][]string `frugal:"2,default,list<list<string>>"`
	}
	start := make(chan struct{})
	done := make(chan error, 12)
	for id := 0; id < 12; id++ {
		go func(id int) {
			<-start
			for j := 0; j < 48; j++ {
				row := make([]string, (j*7+id)%65)
				for k := range row {
					row[k] = strings.Repeat("y", (k*29+j+id)%93)
				}
				v := &stream{Rows: [][]string{row}}
				b, e := AppendObject(nil, v)
				want := make([]byte, EncodedSize(v))
				n, err := EncodeObject(want, nil, v)
				if e != nil || err != nil || n != len(b) || !bytes.Equal(b, want) {
					done <- fmt.Errorf("worker %d pass %d append %v encode %v", id, j, e, err)
					return
				}
			}
			done <- nil
		}(id)
	}
	close(start)
	for i := 0; i < 12; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}
