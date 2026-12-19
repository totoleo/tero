//go:build (amd64 || arm64) && !race && !appengine

package codec

import (
	"bytes"
	"reflect"
	"testing"
	"unsafe"
)

type widthWrappers struct {
	Ignored [][]int64
	ID      int32                      `frugal:"1,default,i32"`
	Rows    [][][][][][][][][][]string `frugal:"9,default,list<list<list<list<list<list<list<list<list<list<string>>>>>>>>>>"`
}
type widthBytes struct {
	Blobs [][]byte `frugal:"3,default,list<binary>"`
}
type widthSets struct {
	Groups [][]int32 `frugal:"4,default,list<set<i32>>"`
}

func TestWidthWrappers(t *testing.T) {
	v := widthWrappers{Ignored: make([][]int64, 1024), ID: -42}
	h := newAppendHints(reflect.TypeOf(v))
	if h == nil || h.wrappers != 9 || h.offset != unsafe.Offsetof(v.Rows) {
		t.Fatal("depth", h)
	}
	check := func(want int) {
		t.Helper()
		if h.slot(unsafe.Pointer(&v)) != &h.sizes[want] {
			t.Fatal("bucket", want)
		}
		for _, x := range []any{v, &v} {
			wire := make([]byte, EncodedSize(x))
			if n, e := EncodeObject(wire, nil, x); e != nil || n != len(wire) {
				t.Fatal("size", n, e)
			}
			for _, pre := range []int{0, 7} {
				for _, size := range []int{0, 1, len(wire) - 1, len(wire), len(wire) + 100} {
					b := bytes.Repeat([]byte{42}, pre+size+1)
					p, e := AppendObject(b[:pre:pre+size], x)
					if e != nil || !bytes.Equal(p, append(bytes.Repeat([]byte{42}, pre), wire...)) || b[len(b)-1] != 42 {
						t.Fatal("append", pre, size, e)
					}
				}
			}
		}
	}
	check(0)
	for _, test := range [][2]int{{2, 2}, {320, 9}, {0, 0}, {1, 1}, {64, 7}, {3, 2}} {
		inner := make([]string, test[0])
		for i := range inner {
			inner[i] = "longer payload"
		}
		v.Rows = [][][][][][][][][][]string{{{{{{{{{inner}}}}}}}}}
		check(test[1])
	}
	v.Rows = append(v.Rows, nil, nil, nil)
	check(3)
	v.Rows = v.Rows[:1]
	v.Rows[0] = nil
	check(0)
	// A binary value is one item. Never interpret its payload as a child header.
	x := widthBytes{Blobs: [][]byte{bytes.Repeat([]byte{0xff}, 47)}}
	b := newAppendHints(reflect.TypeOf(x))
	if b == nil || b.wrappers != 0 || b.slot(unsafe.Pointer(&x)) != &b.sizes[1] {
		t.Fatal("binary")
	}
	w, e := AppendObject(nil, &x)
	if e != nil || len(w) != EncodedSize(&x) {
		t.Fatal("bytes", e)
	}
	s := widthSets{Groups: [][]int32{{7, 1, 9, 3}}}
	z := newAppendHints(reflect.TypeOf(s))
	if z == nil || z.wrappers != 1 || z.slot(unsafe.Pointer(&s)) != &z.sizes[3] {
		t.Fatal("set")
	}
	if _, e = AppendObject(nil, &s); e != nil {
		t.Fatal("set", e)
	}
	s.Groups[0][1] = 7
	if _, e = AppendObject(nil, &s); e == nil {
		t.Fatal("duplicate")
	}
}
