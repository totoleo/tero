package tests

import (
	"bytes"
	"fmt"
	"github.com/cloudwego/frugal"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func activeListTarget() string {
	switch filepath.Base(os.Args[0]) {
	case "oneList.test", "oneList8.test":
		return "one"
	case "bytesList.test":
		return "bytes"
	case "prefixList.test":
		return "prefix"
	case "countList.test", "countList8.test":
		return "count"
	}
	panic("unknown placement policy")
}
func routeWarm(trace *simTrace) []*simReuse {
	w := simNewWorker(trace, "Reuse")
	for j := 0; j < 2; j++ {
		w.pass("Reuse", trace)
	}
	var keep []*simReuse
	seen := map[*simReuse]bool{}
	for _, r := range w.reuse {
		if seen[r] {
			continue
		}
		seen[r] = true
		keep = append(keep, r)
	}
	return keep
}
func routeHeap(trace *simTrace) (int, int, int64) {
	const repeats = 12
	var roots [repeats][]*simReuse
	var a, b runtime.MemStats
	routeWarm(trace)
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&a)
	for i := range roots {
		roots[i] = routeWarm(trace)
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&b)
	decoders := len(roots[0])
	outputs := decoders
	for _, r := range roots[0] {
		if r.spare != nil {
			outputs++
		}
	}
	runtime.KeepAlive(roots)
	runtime.KeepAlive(trace)
	return decoders, outputs, (int64(b.HeapAlloc) - int64(a.HeapAlloc)) / repeats
}
func TestRouteMix(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range simProfiles(cfg) {
		for _, seed := range []int64{ROUTE_SEEDS} {
			trace, e := simGenerate(cfg, k, seed)
			if e != nil {
				t.Fatal(e)
			}
			if err := trace.validate(); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(k, "Front") {
				twin, e := simGenerate(cfg, strings.TrimSuffix(k, "Front")+"Pad", seed)
				if e != nil {
					t.Fatal(e)
				}
				for i, f := range trace.frames {
					if _, ok := f.value.(*ArchListOfPtrStructs); !ok {
						continue
					}
					b := twin.frames[i].wire
					if len(f.wire) != 16384 || len(b) != 16384 {
						t.Fatal("length mismatch")
					}
					size := int(f.wire[5])<<8 | int(f.wire[6])
					end := 7 + size
					if end >= len(b) || !bytes.Equal(f.wire[:end], b[len(b)-1-end:len(b)-1]) || !bytes.Equal(f.wire[end:len(b)-1], b[:len(b)-1-end]) {
						t.Fatal("moved more than one field", i)
					}
				}
			}
			w := simNewWorker(trace, "ReuseEdit")
			short, long, misplaced, swaps := 0, 0, 0, 0
			targets := map[bool]any{}
			var owner *frugal.ReusableDecoder
			var previous bool
			for pass := 0; pass < 2; pass++ {
				for i := range trace.frames {
					f := &trace.frames[i]
					n := w.do("ReuseEdit", f, i)
					if n != len(f.wire)+f.edited {
						t.Fatal("wrong size")
					}
					obj, ok := f.value.(*ArchListOfPtrStructs)
					if !ok {
						continue
					}
					v := f.newV()
					n, err := frugal.DecodeObject(f.wire, v)
					if n != len(f.wire) || err != nil {
						t.Fatal("fresh", i)
					}
					simEdit(v)
					r := w.reuse[i]
					if !reflect.DeepEqual(v, r.v) {
						t.Fatal("stale or incorrect list", i)
					}
					if owner != nil && owner != r.d {
						t.Fatal("new decoder")
					}
					owner = r.d
					if targets[r.large] != nil && targets[r.large] != r.v {
						t.Fatal("new target")
					}
					targets[r.large] = r.v
					if len(targets) == 2 && targets[true] == targets[false] {
						t.Fatal("shared output")
					}
					if pass == 1 {
						want := len(obj.Items) >= 32
						if want {
							long++
						} else {
							short++
						}
						if r.large != want {
							misplaced++
						}
						if r.large != previous {
							swaps++
						}
					}
					previous = r.large
				}
			}
			d, n, h := routeHeap(trace)
			fmt.Printf("ROUTE %s %d %s %d %d %d %d %d %d %d %s\n", k, seed, listMode, short, long, misplaced, swaps, d, n, h, trace.digest)
		}
	}
}
