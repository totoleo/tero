//go:build (arm64 || amd64) && !race

package codec

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"runtime"
	"testing"
	"unsafe"
)

type capEntry struct {
	ID    int64             `frugal:"1,required,i64"`
	Tags  []string          `frugal:"5,optional,list<string>"`
	Attrs map[string]string `frugal:"6,optional,map<string:string>"`
}
type capList struct {
	Sequence int64
	Items    []*capEntry `frugal:"132,default,list<capEntry>"`
	Offset   int32       `frugal:"133,default,i32"`
}

func TestReuseChildLimit(t *testing.T) {
	root := reflect.TypeOf(capList{})
	reusePlanMu.Lock()
	plan := buildReusePlanLocked(root)
	reusePlanMu.Unlock()
	if plan.itemHeader != 0x0f00840c {
		t.Fatal("wrong tag", plan.itemHeader)
	}
	x := capList{Items: []*capEntry{
		{ID: 12, Attrs: map[string]string{"new": "value"}, Tags: []string{"news"}},
		{ID: 45, Attrs: map[string]string{"new": "x"}, Tags: []string{"Y", "Z"}},
	}, Offset: -32}
	raw := rowWire(t, &x)
	leading := append([]byte{8, 117, 48, 0, 0, 0, 9}, raw...)
	twice := append(bytes.Clone(raw[:len(raw)-1]), raw...)
	if childRequest(plan.itemHeader, raw) != 2 || childRequest(plan.itemHeader, leading) != -1 {
		t.Fatal("bad gate")
	}
	for i := 0; i < 10; i++ {
		if childRequest(plan.itemHeader, raw[:i]) != -1 {
			t.Fatal("short header", i)
		}
	}
	bad := bytes.Clone(raw)
	binary.BigEndian.PutUint32(bad[4:], 0xffffffff)
	if childRequest(plan.itemHeader, bad) != -1 {
		t.Fatal("malformed length")
	}
	d := NewReusableDecoder()
	for _, b := range [][]byte{raw, leading, twice} {
		for pass := 0; pass < 2; pass++ {
			storage := make([]capEntry, 40)
			dst := capList{Items: make([]*capEntry, len(storage))}
			for i := range storage {
				storage[i] = capEntry{ID: int64(i + 10), Attrs: map[string]string{"old": "held"}, Tags: []string{"zz"}}
				dst.Items[i] = &storage[i]
			}
			if pass == 1 {
				dst.Items[0] = nil
				dst.Items[1] = dst.Items[2]
				dst.Items[3].Attrs = dst.Items[4].Attrs
				dst.Items[5].Tags = dst.Items[6].Tags
			}
			n, err := d.DecodeObject(b, &dst)
			if err != nil || n != len(b) || !reflect.DeepEqual(dst, x) {
				t.Fatalf("first %d %v %#v", n, err, dst)
			}
			if pass == 0 && len(b) != len(twice) {
				used := map[*capEntry]bool{}
				for _, p := range dst.Items {
					used[p] = true
				}
				for i := range storage {
					if !used[&storage[i]] && !reflect.DeepEqual(storage[i], capEntry{}) {
						t.Fatal("old reference", i)
					}
				}
			}
			dst.Items[0].Attrs["new"] = "z"
			dst.Items[0].Tags[0] = "edit"
			if dst.Items[1].Attrs["new"] != "x" || dst.Items[1].Tags[0] != "Y" {
				t.Fatal("alias")
			}
			_, err = d.DecodeObject(bad, &dst)
			if err == nil {
				t.Fatal("invalid count")
			}
			n, err = d.DecodeObject(raw, &dst)
			runtime.GC()
			if err != nil || n != len(raw) || !reflect.DeepEqual(dst, x) {
				t.Fatal("recovery", n, err)
			}
		}
	}
	// The first two elements have independent storage. With fewer than
	// eight addresses in play, neither of these elements can be lost
	// to a full probe chain. A later item can be rejected, but all
	// children must still be zero even when the table is full.
	old := make([]capEntry, 40)
	ptrs := make([]unsafe.Pointer, len(old))
	for i := range old {
		old[i].Tags = []string{"tag"}
		old[i].Attrs = map[string]string{"x": "1"}
		ptrs[i] = unsafe.Pointer(&old[i])
	}
	var stash reuseStash
	stash.nextGen()
	harvestChildList(plan.fields[0].subPlan, ptrs, &stash, 2)
	for i := range old {
		if !reflect.DeepEqual(old[i], capEntry{}) {
			t.Fatalf("old index %d kept a field", i)
		}
	}
	claimed := 0
	for _, p := range ptrs {
		for _, entry := range stash.seen {
			if entry.gen == stash.gen && entry.ptr == uintptr(p) {
				claimed++
				break
			}
		}
	}
	if stash.totalMaps < 2 || stash.totalMaps > childCollectionLimit || stash.totalSlices < 2 || stash.totalSlices > childCollectionLimit || stash.totalStructs != claimed || claimed < 2 {
		t.Fatalf("map %d slice %d struct %d", stash.totalMaps, stash.totalSlices, stash.totalStructs)
	}
	stash.wipe()
	d.Reset()
}
