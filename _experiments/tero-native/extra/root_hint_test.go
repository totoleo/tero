//go:build (arm64 || amd64) && !race

package codec

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"
	"unsafe"
)

type previewBox struct {
	Meta map[string]string `frugal:"1,default,map<string:string>"`
}
type previewGroups struct {
	ID    int32                         `frugal:"2,required,i32"`
	Label string                        `frugal:"3,default,string"`
	Rows  map[int32][]map[string]string `frugal:"513,default,map<i32:list<map<string:string>>>"`
	Base  *previewBox                   `frugal:"1024,optional,previewBox"`
}

var previewInits int

func (x *previewGroups) InitDefault() { previewInits++; x.Label = "default" }

type previewNested struct {
	Children [][][]map[string]string `frugal:"9,default,list<list<list<map<string:string>>>>"`
}
type previewSecond struct {
	A map[int32][]map[string]string `frugal:"1,default,map<i32:list<map<string:string>>>"`
	B map[int32][]map[string]string `frugal:"2,default,map<i32:list<map<string:string>>>"`
}

func TestReuseRootPeek(t *testing.T) {
	planFor := func(x any) *reusePlan {
		return getReusePlan(&decProg{vt: reflect.TypeOf(x)})
	}
	x := previewGroups{ID: -8, Label: "normal", Rows: map[int32][]map[string]string{
		1: {{"a": "B"}}, 3: {{"aa": "bb"}},
	}, Base: &previewBox{Meta: map[string]string{"one": "two"}}}
	raw := rowWire(t, &x)
	n0 := previewInits
	p := planFor(x)
	if previewInits != n0 || p.rootHeader != 0x0d020108 || previewRoot(p, raw) != 2 {
		t.Fatalf("root %x %d %v", p.rootHeader, previewInits-n0, raw[:24])
	}
	at := bytes.Index(raw, []byte{13, 2, 1, 8, 15})
	if at < 0 {
		t.Fatal("tag missing")
	}
	body := raw[at:]
	for _, prefix := range [][]byte{
		{3, 0, 1, 23}, {2, 0, 1, 0}, {6, 0, 1, 0, 5}, {4, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0},
		{8, 0, 1, 0, 0, 0, 121}, {10, 1, 2, 0, 0, 0, 0, 0, 0, 0, 17}, {11, 1, 9, 0, 0, 0, 3, 1, 2, 3},
		bytes.Repeat([]byte{2, 0, 1, 1}, 11),
	} {
		if previewRoot(p, append(prefix, body...)) != 2 {
			t.Fatal("scalar", prefix)
		}
	}
	for _, prefix := range [][]byte{
		{0}, {12, 0, 1, 0}, {15, 0, 2, 12, 0, 0, 0, 0}, {11, 0, 2, 128, 0, 0, 0},
		{11, 0, 1, 0, 0, 12, 1}, bytes.Repeat([]byte{2, 0, 1, 1}, 12),
		{13, 0, 1, 8, 15}, {13, 2, 1, 10, 15}, {13, 2, 1, 8, 14},
	} {
		if previewRoot(p, append(prefix, body...)) != 0 {
			t.Fatal("invalid prefix", prefix)
		}
	}
	for i := 0; i < 11; i++ {
		if previewRoot(p, body[:i]) != 0 {
			t.Fatal("truncation", i)
		}
	}
	for _, n := range []uint32{0, 1, 2, 256, 257, 1 << 31, 0xffffffff} {
		b := make([]byte, 300)
		copy(b, body[:9])
		binary.BigEndian.PutUint32(b[5:], n)
		if got := previewRoot(p, b); n >= 2 && n <= 256 && int(got) != int(n) || (n < 2 || n > 256) && got != 0 {
			t.Fatal("boundary", n, got)
		}
	}
	y := previewNested{Children: [][][]map[string]string{{{{"a": "b"}}, {{"c": "d"}}, {{"e": "f"}}}}}
	nested := rowWire(t, &y)
	q := planFor(y)
	if q.rootHeader != 0x0f00090f || previewRoot(q, nested) != 3 {
		t.Fatalf("nested %x %v", q.rootHeader, nested)
	}
	for i := 0; i < 16; i++ {
		if previewRoot(q, nested[:i]) != 0 {
			t.Fatal("short list", i)
		}
	}
	for _, i := range []int{1, 3, 7, 8, 12} {
		bad := bytes.Clone(nested)
		bad[i] ^= 128
		if previewRoot(q, bad) != 0 {
			t.Fatal("bad list", i)
		}
	}
	for _, check := range []struct {
		v    any
		want uint32
	}{
		{leafI32Group{}, 0x0d000108}, {leafI64Group{}, 0x0d00010a}, {leafTextGroup{}, 0x0d00010b}, {previewBox{}, 0},
	} {
		if planFor(check.v).rootHeader != check.want {
			t.Fatal("map key", check)
		}
	}

	// The hint controls traversal of only the first group. The second
	// field must still make all of its rows available.
	group := func(n int) map[int32][]map[string]string {
		m := make(map[int32][]map[string]string)
		for i := 0; i < n; i++ {
			m[int32(i)] = []map[string]string{{"k": "v"}}
		}
		return m
	}
	old := previewSecond{A: group(12), B: group(4)}
	var s reuseStash
	s.nextGen()
	s.rowLimit = 2
	harvestAndZeroRoot(planFor(old), unsafe.Pointer(&old), &s, 8)
	if s.totalSlices != 6 || s.totalMaps != 8 || s.rowLimit != 0 {
		t.Fatalf("limit %d %d %d", s.totalSlices, s.totalMaps, s.rowLimit)
	}
	s.wipe()
	s.nextGen()
	s.rowLimit = 2
	s.markRoot(unsafe.Pointer(&old), 1)
	if s.renewGroup != 0 {
		t.Fatal("spurious renewal")
	}
	for i := 3; i <= 64; i++ {
		s.nextGen()
		s.markRoot(unsafe.Pointer(&old), 1)
		if i%8 == 0 && s.renewGroup != uint8(i/8) {
			t.Fatal("missed retirement", i)
		}
	}

	dec := NewReusableDecoder()
	var warm previewGroups
	if _, err := dec.DecodeObject(raw, &warm); err != nil {
		t.Fatal(err)
	}
	dst := previewGroups{Rows: group(53)}
	leading := append([]byte{8, 9, 8, 0, 0, 0, 5}, raw...)
	unknown := append([]byte{12, 8, 8, 0}, raw...)
	repeated := append(bytes.Clone(raw[:len(raw)-1]), raw...)
	for _, wire := range [][]byte{raw, leading, unknown, repeated, raw} {
		n0 = previewInits
		n, e := dec.DecodeObject(wire, &dst)
		if e != nil || n != len(wire) || !reflect.DeepEqual(dst, x) || previewInits != n0+1 || dec.stash.rowLimit != 0 {
			t.Fatal("result", n, e, previewInits-n0, dst)
		}
		dst.Rows[1][0]["a"] = "changed"
		if dst.Rows[3][0]["a"] != "" || dst.Base.Meta["a"] != "" {
			t.Fatal("alias")
		}
		if _, e = dec.DecodeObject(wire[:len(wire)-1], &dst); e == nil || dec.stash.rowLimit != 0 {
			t.Fatal("missing stop")
		}
	}
	for i := 0; i <= len(raw); i++ {
		_ = previewRoot(p, raw[:i])
	}
	dec.Reset()
}
