// Single-threaded diagnostic. It is deliberately absent from timed binaries.
package tests

import (
	"fmt"
	"sort"
	"testing"

	"github.com/cloudwego/frugal/internal/jit/codec"
)

type appendEvents struct {
	frames, bytes, retries, failedCapacity, slack int
}

func TestAppendAccount(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range simProfiles(cfg) {
		for _, seed := range []int64{1409003, 1415017, 1437107, 1460309, 1479917, 1510007, 1532039, 1553441, 1575071, 1611061, 1630303, 1660619} {
			trace, e := simGenerate(cfg, profile, seed)
			if e != nil {
				t.Fatal(e)
			}
			if e = trace.validate(); e != nil {
				t.Fatal(e)
			}
			for _, op := range []string{"Encode", "ReuseEdit"} {
				w := simNewWorker(trace, op)
				w.pass(op, trace)
				counts := map[string]*appendEvents{}
				for i := range trace.frames {
					f := &trace.frames[i]
					size := f.size
					if op == "ReuseEdit" {
						size = f.edited
					}
					codec.ResetAppendStats()
					w.do(op, f, i)
					first, retries, attempts := codec.AppendStats()
					if attempts != 1 || first <= 0 || retries < 0 || retries > 1 || (retries == 1) != (first < size) {
						t.Fatalf("%s %d %d: first=%d size=%d retries=%d attempts=%d", profile, seed, i, first, size, retries, attempts)
					}
					out := w.pending[(w.slot-1)%len(w.pending)]
					if len(out) != size || (retries == 0 && cap(out) != first) || (retries != 0 && cap(out) != size) {
						t.Fatal("returned size/capacity", size, len(out), cap(out), first, retries)
					}
					v := counts[f.kind]
					if v == nil {
						v = &appendEvents{}
						counts[f.kind] = v
					}
					v.frames++
					v.bytes += size
					v.retries += retries
					v.failedCapacity += retries * first
					v.slack += cap(out) - size
				}
				var keys []string
				for k := range counts {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					v := counts[k]
					fmt.Printf("APPEND %s %d %s %s %d %d %d %d %d %s\n", profile, seed, op, k,
						v.frames, v.bytes, v.retries, v.failedCapacity, v.slack, trace.digest)
				}
			}
		}
	}
}
