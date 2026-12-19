//go:build (arm64 || amd64) && !race

package codec

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

type collisionListItem struct {
	ID    int64             `frugal:"1,required,i64"`
	Tags  []string          `frugal:"5,optional,list<string>"`
	Attrs map[string]string `frugal:"6,optional,map<string:string>"`
}

type collisionList struct {
	Items  []*collisionListItem `frugal:"1,default,list<collisionListItem>"`
	Offset int32                `frugal:"2,default,i32"`
}

// Deliver at least nine distinct pointers in the same seen bucket, even
// with randomized placement of the original array. No synthetic pointers.
func collidingRows(t *testing.T, storage []collisionListItem) []*collisionListItem {
	var selected [seenTableSize][]*collisionListItem
	for i := range storage {
		p := &storage[i]
		u := uintptr(unsafe.Pointer(p))
		h := ((u >> 4) ^ (u >> 13)) & (seenTableSize - 1)
		selected[h] = append(selected[h], p)
		if len(selected[h]) == 9 {
			return selected[h]
		}
	}
	t.Fatal("insufficient space")
	return nil
}

// The eighth slot is the last probe. If the ninth address still holds its
// payload and the output contains a sibling, both remain live together.
// Check the edge itself, independently of GC timing or heap size rounding.
func TestListCollision(t *testing.T) {
	for _, mode := range []string{"collision", "unknown", "over512", "alias"} {
		want := collisionList{Items: []*collisionListItem{{ID: 42}, {ID: -56}}, Offset: 127}
		buf := make([]byte, EncodedSize(&want))
		n, e := EncodeObject(buf, nil, &want)
		if n != len(buf) || e != nil {
			t.Fatal(n, e)
		}
		if mode == "unknown" {
			buf = append([]byte{8, 117, 48, 0, 0, 0, 9}, buf...)
		}
		storage := make([]collisionListItem, seenTableSize*9)
		children := collidingRows(t, storage)
		if mode == "over512" {
			children = nil
			for i := 0; i < 1600; i++ {
				children = append(children, &storage[i])
			}
		}
		tail := children[len(children)-1]
		payload := strings.Repeat("L", 1<<20)
		tail.Tags = []string{payload}
		tail.Attrs = map[string]string{"k": payload}
		tail.ID = 99
		if mode == "alias" {
			children = append(children, children[1], tail, nil)
		}
		old := append([]*collisionListItem(nil), children...)
		out := collisionList{Items: children}
		d := NewReusableDecoder()
		n, e = d.DecodeObject(buf, &out)
		if n != len(buf) || e != nil || !reflect.DeepEqual(out, want) || out.Items[0] == out.Items[1] {
			t.Fatalf("decode %s %d %v %#v", mode, n, e, out)
		}
		refs := 0
		for _, item := range out.Items {
			for _, p := range old {
				if p == item {
					refs++
					break
				}
			}
		}
		kept := 0
		if v := tail.Attrs["k"]; len(v) != 0 {
			kept = len(v)
		}
		if len(tail.Tags) != 0 && len(tail.Tags[0]) > kept {
			kept = len(tail.Tags[0])
		}
		if refs == 0 {
			kept = 0
		}
		fmt.Println("RETENTION", mode, len(old), refs, kept)
		runtime.KeepAlive(out)
	}
}
