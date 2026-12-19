package tests

import (
	"encoding/binary"
	"fmt"
	"github.com/cloudwego/frugal"
	"runtime"
	"testing"
	"time"
)

type rowHeapMap struct {
	Rows map[int32][]map[string]string `frugal:"1,default,map<i32:list<map<string:string>>>"`
}

func heapRowsWire(count int, repeat bool) []byte {
	// Struct field, outer map (i32 -> list), key, list of one string map.
	w := []byte{13, 0, 1, 8, 15, 0, 0, 0, 1, 0, 0, 0, 1, 13, 0, 0, 0, 1, 11, 11}
	w = binary.BigEndian.AppendUint32(w, uint32(count))
	for i := 0; i < count; i++ {
		k := i
		if repeat {
			k %= 2
		}
		w = binary.BigEndian.AppendUint32(w, 4)
		w = binary.BigEndian.AppendUint32(w, uint32(k))
		w = append(w, 0, 0, 0, 1, byte(i))
	}
	return append(w, 0)
}
func TestRowHeap(t *testing.T) {
	const slots = 32
	type state struct {
		d   *frugal.ReusableDecoder
		dst rowHeapMap
	}
	small := heapRowsWire(2, false)
	steady := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	dec := func(s *state, buf []byte, want int) {
		n, err := s.d.DecodeObject(buf, &s.dst)
		if err != nil || n != len(buf) || len(s.dst.Rows) != 1 || len(s.dst.Rows[1]) != 1 || len(s.dst.Rows[1][0]) != want {
			t.Fatalf("decode %d/%d %v", n, len(buf), err)
		}
	}
	for _, test := range []struct {
		name             string
		n                int
		repeat, external bool
	}{
		{"flat", 2, false, false}, {"n64", 64, false, false}, {"n65", 65, false, false}, {"n256", 256, false, false},
		{"n8192", 8192, false, false}, {"duplicates", 8192, true, false}, {"prealloc", 8192, false, true}, {"regrown", 8192, false, true},
	} {
		wire := heapRowsWire(test.n, test.repeat)
		var states [slots]state
		for j := range states {
			states[j].d = frugal.NewReusableDecoder()
			for k := 0; k < 4; k++ {
				dec(&states[j], small, 2)
			}
		}
		before := steady()
		for j := range states {
			s := &states[j]
			if test.external {
				m := make(map[string]string, test.n)
				if test.name == "regrown" {
					m = s.dst.Rows[1][0]
					for k := 0; k < test.n; k++ {
						m[fmt.Sprint(k)] = "temporary"
					}
					for k := range m {
						delete(m, k)
					}
				}
				m["x"] = "x"
				m["y"] = "y"
				s.dst.Rows[1][0] = m
			} else {
				count := test.n
				if test.repeat {
					count = 2
				}
				dec(s, wire, count)
			}
			for k := 0; k < 4; k++ {
				dec(s, small, 2)
			}
		}
		after := steady()
		start := time.Now()
		for k := 0; k < 64; k++ {
			for j := range states {
				dec(&states[j], small, 2)
			}
		}
		took := time.Since(start)
		later := steady()
		start = time.Now()
		for k := 0; k < 64; k++ {
			for j := range states {
				dec(&states[j], small, 2)
			}
		}
		late := time.Since(start)
		fmt.Printf("ROWLATE,%s,%d,%d,%d,%d,%d,%d\n", test.name, slots, before, later, 0, late.Nanoseconds(), 64*slots)
		for j := range states {
			if got := states[j].dst.Rows[1][0]; got["\x00\x00\x00\x00"] != "\x00" || got["\x00\x00\x00\x01"] != "\x01" {
				t.Fatal("wrong value")
			}
		}
		for j := range states {
			states[j].d.Reset()
			states[j].dst = rowHeapMap{}
		}
		reset := steady()
		fmt.Printf("ROWHEAP,%s,%d,%d,%d,%d,%d,%d\n", test.name, slots, before, after, reset, took.Nanoseconds(), 64*slots)
		runtime.KeepAlive(wire)
		runtime.KeepAlive(states)
	}
}
