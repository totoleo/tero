//go:build (amd64 || arm64) && !race

package codec

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

type storedRow struct {
	ID    int64             `frugal:"1,required,i64"`
	Tags  []string          `frugal:"2,optional,list<string>"`
	Attrs map[string]string `frugal:"3,optional,map<string:string>"`
	Title string            `frugal:"4,default,string"`
}
type storedRows struct {
	Items []*storedRow `frugal:"1,default,list<storedRow>"`
}
type storageFixture struct {
	d      *ReusableDecoder
	target storedRows
}

func storageBytes(t *testing.T, v *storedRows) []byte {
	b := make([]byte, EncodedSize(v))
	n, err := EncodeObject(b, nil, v)
	if err != nil || n != len(b) {
		t.Fatal("encode", n, err)
	}
	return b
}

// Let the decoder itself create the large array. A field may be changed
// by the user between calls. Its replacement has a separate allocation,
// outside the reusable string arena. Do not keep a copy after return.
//
//go:noinline
func storageShrink(t *testing.T, prev, next []byte, size, repeats int) storageFixture {
	h := storageFixture{d: NewReusableDecoder()}
	n, e := h.d.DecodeObject(prev, &h.target)
	if n != len(prev) || e != nil || len(h.target.Items) != 1600 {
		t.Fatal(n, e)
	}
	a := &h.target.Items
	first := uintptr(unsafe.Pointer((*a)[0]))
	step := unsafe.Sizeof(storedRow{})
	for i, p := range *a {
		if uintptr(unsafe.Pointer(p)) != first+uintptr(i)*step {
			t.Fatalf("not one packed array at %d", i)
		}
	}
	final := (*a)[len(*a)-1]
	final.Title = strings.Repeat("H", size)
	for k := 0; k < repeats; k++ {
		n, e = h.d.DecodeObject(next, &h.target)
		if n != len(next) || e != nil || len(*a) != 2 || (*a)[0].ID != 11 || (*a)[1].ID != 22 || (*a)[0] == (*a)[1] {
			t.Fatal("short", n, e)
		}
		for _, p := range *a {
			addr := uintptr(unsafe.Pointer(p))
			if addr < first || addr >= first+1600*step || p == final || p.Title != "" {
				t.Fatal("lost siblings", k)
			}
		}
	}
	fmt.Printf("OLD %d %d %d\n", size, repeats, len(final.Title))
	return h
}

func storageLive() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func TestRejectedStorageHeap(t *testing.T) {
	rows := &storedRows{}
	for i := 0; i < 1600; i++ {
		rows.Items = append(rows.Items, &storedRow{ID: int64(i)})
	}
	prev := storageBytes(t, rows)
	next := storageBytes(t, &storedRows{Items: []*storedRow{{ID: 11}, {ID: 22}}})
	control := storageShrink(t, prev, next, 0, 1)
	runtime.KeepAlive(control)
	for _, n := range []int{1, 68} {
		for k := 0; k < 3; k++ {
			var live [2]int64
			for i := 0; i < 2; i++ {
				index := (i + k) % 2
				_ = storageLive()
				held := storageShrink(t, prev, next, index<<21, n)
				live[index] = storageLive()
				runtime.KeepAlive(held)
			}
			fmt.Printf("LIVE %d %d %d %d %d\n", n, k, live[0], live[1], live[1]-live[0])
		}
	}
}

// Exercise references that must remain separate from the list storage.
// The ignored handle is a distinct object, never reached via a mapped field.
type storedWithHandle struct {
	Rows    []*storedRow `frugal:"1,default,list<storedRow>"`
	Ignored *storedRow
}

func TestRejectedStorageOwnership(t *testing.T) {
	other := storedRow{ID: 808, Title: "retain", Tags: []string{"one"}, Attrs: map[string]string{"a": "b"}}
	expect := storedRow{ID: 808, Title: "retain", Tags: []string{"one"}, Attrs: map[string]string{"a": "b"}}
	shared := &storedRow{Title: "old"}
	dst := storedWithHandle{Ignored: &other}
	for i := 0; i < 1600; i++ {
		dst.Rows = append(dst.Rows, shared)
	}
	next := &storedRows{Items: []*storedRow{{ID: 3, Tags: []string{"one"}, Attrs: map[string]string{"k": "a"}}, {ID: 5, Tags: []string{"two"}, Attrs: map[string]string{"k": "b"}}}}
	buf := storageBytes(t, next)
	d := NewReusableDecoder()
	n, e := d.DecodeObject(buf, &dst)
	if e != nil || n != len(buf) || !reflect.DeepEqual(dst.Rows, next.Items) || dst.Ignored != nil || !reflect.DeepEqual(other, expect) {
		t.Fatal(n, e)
	}
	dst.Rows[0].Title = "changed"
	dst.Rows[0].Tags[0] = "other"
	dst.Rows[0].Attrs["k"] = "new"
	if !reflect.DeepEqual(dst.Rows[1], next.Items[1]) {
		t.Fatal("duplicate object or storage")
	}
}
