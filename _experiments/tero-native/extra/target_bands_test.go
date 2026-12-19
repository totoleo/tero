// Call-site experiment only. A worker consumes each result before invoking
// the same decoder again. Decoders remain strictly per type and per worker.
package tests

import (
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/cloudwego/frugal"
)

var useBands = func() bool {
	switch alias := filepath.Base(os.Args[0]); alias {
	case "bands8.test", "bandsFull.test":
		return true
	case "single8.test", "singleFull.test":
		return false
	default:
		if os.Getenv("TERO_SIMLAB") == "1" {
			panic("unknown mode: " + alias)
		}
		return false
	}
}()

func bandFor(n int) int {
	// [0,1 KiB), [1,2), [2,4), [4,8), [8,16), and [16 KiB,+infinity).
	ix := bits.Len(uint(n) >> 10)
	if ix > 5 {
		return 5
	}
	return ix
}

func chooseBySize(f *simFrame, r *simReuse) {
	if !useBands {
		return
	}
	ix := bandFor(len(f.wire))
	if r.hold[ix] == nil {
		r.hold[ix] = f.newV()
	}
	r.v = r.hold[ix]
}

// Keep just the per-type decoder and its targets alive. Do not retain the
// benchmark's list of input-to-type references or its output buffers.
func warmBandTargets(tr *simTrace) []*simReuse {
	w := simNewWorker(tr, "Reuse")
	w.pass("Reuse", tr)
	w.pass("Reuse", tr)
	seen := map[*simReuse]bool{}
	var result []*simReuse
	for _, r := range w.reuse {
		if !seen[r] {
			result = append(result, r)
			seen[r] = true
		}
	}
	return result
}

func measureBandHeap(tr *simTrace) (int64, int, int) {
	const n = 12
	var keep [n][]*simReuse
	warmBandTargets(tr)
	var a, b runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&a)
	for i := range keep {
		keep[i] = warmBandTargets(tr)
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&b)
	targets := 0
	for _, r := range keep[0] {
		if useBands {
			for _, v := range r.hold {
				if v != nil {
					targets++
				}
			}
		} else {
			targets++
		}
	}
	runtime.KeepAlive(keep)
	runtime.KeepAlive(tr)
	return (int64(b.HeapAlloc) - int64(a.HeapAlloc)) / n, len(keep[0]), targets
}

func TestTargetBands(t *testing.T) {
	for _, tc := range [][2]int{{0, 0}, {1023, 0}, {1024, 1}, {2047, 1}, {2048, 2}, {4096, 3}, {8192, 4}, {16383, 4}, {16384, 5}, {1000000, 5}} {
		if bandFor(tc[0]) != tc[1] {
			t.Fatal(tc)
		}
	}
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range simProfiles(cfg) {
		for _, seed := range []int64{2389, 5741, 8389} {
			tr, e := simGenerate(cfg, name, seed)
			if e != nil {
				t.Fatal(e)
			}
			if e = tr.validate(); e != nil {
				t.Fatal(e)
			}
			w := simNewWorker(tr, "ReuseEdit")
			type slot struct {
				typ reflect.Type
				ix  int
			}
			targets := map[slot]any{}
			owners := map[reflect.Type]any{}
			for pass := 0; pass < 2; pass++ {
				for i := range tr.frames {
					f := &tr.frames[i]
					r := w.reuse[i]
					got := w.do("ReuseEdit", f, i)
					if got != len(f.wire)+f.edited {
						t.Fatal(name, i, got)
					}
					v := f.newV()
					n, err := frugal.DecodeObject(f.wire, v)
					if err != nil || n != len(f.wire) {
						t.Fatal(name, i, n, err)
					}
					simEdit(v)
					if !reflect.DeepEqual(v, r.v) {
						t.Fatalf("%s %d frame=%d", name, seed, i)
					}
					typ := reflect.TypeOf(v)
					ix := 0
					if useBands {
						ix = bandFor(len(f.wire))
					}
					key := slot{typ, ix}
					if old := targets[key]; old != nil && r.v != old {
						t.Fatal("target replaced", key)
					}
					targets[key] = r.v
					if d := owners[typ]; d != nil && d != r.d {
						t.Fatal("decoder replaced", typ)
					}
					owners[typ] = r.d
				}
			}
			live, decoders, slots := measureBandHeap(tr)
			if len(owners) != decoders || len(targets) != slots {
				t.Fatal(name, decoders, slots, len(owners), len(targets))
			}
			fmt.Printf("BANDS %s %d %t %d %d %d %s\n", name, seed, useBands, decoders, slots, live, tr.digest)
		}
	}
}
