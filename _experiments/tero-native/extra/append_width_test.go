//go:build (amd64 || arm64) && !race && !appengine

package codec

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

type widthList struct {
	Ignored []string
	Head    int64    `frugal:"1,default,i64"`
	Items   []string `frugal:"2,default,list<string>"`
	Label   string   `frugal:"3,default,string"`
}
type widthMap struct {
	Rows map[int32]string `frugal:"2,default,map<i32:string>"`
}

func TestWidthHints(t *testing.T) {
	v := widthList{Ignored: make([]string, 8)}
	h := newAppendHints(reflect.TypeOf(v))
	if h == nil || h.offset != unsafe.Offsetof(v.Items) || h.mapType != nil {
		t.Fatal("unmapped data affected the prediction")
	}
	p := unsafe.Pointer(&v)
	for _, x := range [][2]int{{0, 0}, {1, 1}, {2, 2}, {3, 2}, {7, 3}, {8, 4}, {64, 7}, {32768, 15}, {65537, 15}} {
		v.Items = make([]string, x[0])
		if h.slot(p) != &h.sizes[x[1]] {
			t.Fatalf("length %d", x[0])
		}
	}
	var m widthMap
	h = newAppendHints(reflect.TypeOf(m))
	if h == nil || h.mapType != reflect.TypeOf(m.Rows) {
		t.Fatal("map")
	}
	if h.slot(unsafe.Pointer(&m)) != &h.sizes[0] {
		t.Fatal("nil map")
	}
	m.Rows = map[int32]string{3: "x", 4: "y"}
	if h.slot(unsafe.Pointer(&m)) != &h.sizes[2] {
		t.Fatal("map cardinality")
	}
	delete(m.Rows, 3)
	if h.slot(unsafe.Pointer(&m)) != &h.sizes[1] {
		t.Fatal("map shrank")
	}
	for _, n := range []int{1, 64, 1, 0, 128, 2} {
		want := widthMap{Rows: map[int32]string{}}
		for i := 0; i < n; i++ {
			want.Rows[int32(i)] = strings.Repeat("v", i%9)
		}
		for _, val := range []any{want, &want} {
			out, err := AppendObject(nil, val)
			if err != nil || len(out) != EncodedSize(val) {
				t.Fatal("map size", n, err)
			}
			var got widthMap
			if end, e := DecodeObject(out, &got); e != nil || end != len(out) || !reflect.DeepEqual(want, got) {
				t.Fatal("map contents", n, end, e)
			}
		}
	}
	type single struct {
		X int64 `frugal:"1,required,i64"`
	}
	if newAppendHints(reflect.TypeOf(single{})) != nil {
		t.Fatal("unnecessary table")
	}
}

func TestWidthConcurrentAppend(t *testing.T) {
	for id := 0; id < 6; id++ {
		id := id
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			t.Parallel()
			v := &widthList{Head: int64(id)}
			for i := 0; i < 80; i++ {
				n := []int{64, 2, 3, 64, 0, 8, 8}[(id+i)%7]
				v.Items = make([]string, n)
				for j := range v.Items {
					v.Items[j] = strings.Repeat("t", (i*17+j+id)%31)
				}
				v.Label = strings.Repeat("x", []int{6, 9000, 1, 10}[(id+3*i)%4])
				size := EncodedSize(v)
				want := make([]byte, size)
				if k, e := EncodeObject(want, nil, v); e != nil || k != size {
					t.Fatal(i, k, e)
				}
				for _, prefix := range []int{0, 11} {
					for _, space := range []int{0, 1, size - 1, size, size + 127} {
						buf := bytes.Repeat([]byte{0xa6}, prefix+space+1)
						out, err := AppendObject(buf[:prefix:prefix+space], v)
						if err != nil || len(out) != prefix+size || buf[len(buf)-1] != 0xa6 ||
							!bytes.Equal(out[:prefix], bytes.Repeat([]byte{0xa6}, prefix)) || !bytes.Equal(out[prefix:], want) {
							t.Fatal(id, i, prefix, space, len(out), err)
						}
					}
				}
			}
		})
	}
}

func TestWidthStaleHint(t *testing.T) {
	v := &widthList{Items: []string{"a"}, Label: strings.Repeat("b", maxAdaptiveEncHint+1)}
	out, e := AppendObject(nil, v)
	if e != nil || len(out) != EncodedSize(v) {
		t.Fatal(e)
	}
	v.Label = "c"
	out, e = AppendObject(nil, v)
	if e != nil || len(out) != EncodedSize(v) || cap(out) > maxAdaptiveEncHint {
		t.Fatal("unbounded", cap(out), e)
	}
	type listSet struct {
		S []string `frugal:"1,default,set<string>"`
	}
	s := &listSet{S: []string{"a", strings.Repeat("c", 8000)}}
	if _, err := AppendObject(nil, s); err != nil {
		t.Fatal(err)
	}
	s.S[1] = "a"
	for _, cap := range []int{0, 1, 1024, 8192} {
		if _, err := AppendObject(make([]byte, 0, cap), s); err == nil {
			t.Fatal("accepted duplicate set element")
		}
	}
}
