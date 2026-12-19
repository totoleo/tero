//go:build (amd64 || arm64) && !race

package codec

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/opts"
)

type itemEnum int64
type itemExample struct {
	ID     int64             `frugal:"1,required,i64"`
	Title  *string           `frugal:"2,optional,string"`
	Rank   *int32            `frugal:"3,optional,i32"`
	Score  float64           `frugal:"4,default,double"`
	Tags   []string          `frugal:"5,optional,list<string>"`
	Attrs  map[string]string `frugal:"6,optional,map<string:string>"`
	Status itemEnum          `frugal:"7,default,itemEnum"`
}

func (e *itemExample) InitDefault() {}

type itemCollection struct {
	Items []*itemExample `frugal:"1,default,list<itemExample>"`
	Total int64          `frugal:"2,default,i64"`
}

func TestReuseItemProbe(t *testing.T) {
	title := "ab\x00cd"
	rank := int32(-323)
	item := itemExample{ID: 123, Title: &title, Rank: &rank, Score: -1.25, Tags: []string{"", "xy", "z"}, Attrs: map[string]string{"": "x", "a": ""}, Status: -4}
	source := rowWire(t, &item)
	typ := reflect.TypeOf(item)
	plan := itemProgram(typ)
	if len(plan) != 7 {
		t.Fatal("did not recognize eligible layout", plan)
	}
	coll := reflect.TypeOf(itemCollection{})
	compiled, err := resolveDecoder(rtypeKey(coll), coll, opts.GetDefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(compiled.slices) == 0 {
		t.Fatal("no nested list")
	}
	// CHECK_FRESH
	fallback := itemProgram(reflect.TypeOf(struct {
		Tags  []string          `frugal:"1,optional,list<string>"`
		Attrs map[string]string `frugal:"2,optional,map<string:string>"`
		Held  string            `frugal:"3,default,string,nocopy"`
	}{}))
	if fallback != nil {
		t.Fatal("accepted nocopy")
	}
	slab := noscanSlab{buf: make([]byte, 4096), pos: 73, reusable: true}
	var stash reuseStash
	sentinel := itemExample{ID: -1, Tags: []string{"control"}, Attrs: map[string]string{"a": "b"}}
	for i := 0; i < len(source); i++ {
		dst := sentinel
		if n := plan.try(source[:i], unsafe.Pointer(&dst), &slab, &stash, nil); n != 0 || slab.pos != 73 || slab.strPos != 0 || !reflect.DeepEqual(dst, sentinel) {
			t.Fatal("destructive speculative read", i, n)
		}
	}
	var dst itemExample
	if n := plan.try(source, unsafe.Pointer(&dst), &slab, &stash, nil); n != len(source) {
		t.Fatal("complete", n)
	}
	for j := range source {
		source[j] = 0xd5
	}
	if !reflect.DeepEqual(dst, item) {
		t.Fatal("wrong owned result", dst)
	}
	for _, size := range []int{1, 2, 3, 8, 9, 13, 31, 64, 257} {
		batch := itemCollection{Total: int64(size), Items: make([]*itemExample, size)}
		for i := range batch.Items {
			it := item
			it.ID = int64(i)
			if i%4 == 0 {
				it.Title = nil
			}
			if i == size/2 {
				v := strings.Repeat("x", itemMaxBytes+1)
				it.Title = &v
			}
			batch.Items[i] = &it
		}
		wire := rowWire(t, &batch)
		rd := NewReusableDecoder()
		var got itemCollection
		for j := 0; j < 4; j++ {
			in := bytes.Clone(wire)
			var n int
			var err error
			if j == 0 {
				n, err = DecodeObject(in, &got)
			} else {
				n, err = rd.DecodeObject(in, &got)
			}
			for k := range in {
				in[k] = 0xd3
			}
			if err != nil || n != len(wire) || !reflect.DeepEqual(got, batch) {
				t.Fatal("mixed prefix", size, j, n, len(wire), err)
			}
		}
	}
}
