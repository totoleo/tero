// Test-only control. Run identical binaries with a fresh target, a per-type
// target and decoder, or a per-type target and one decoder per worker.
package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cloudwego/frugal"
)

var targetPolicy = func() string {
	switch name := filepath.Base(os.Args[0]); name {
	case "fresh8.test", "freshFull.test":
		return "fresh"
	case "worker8.test", "workerFull.test":
		return "worker"
	case "type8.test", "typeFull.test":
		return "type"
	default:
		if os.Getenv("TERO_SIMLAB") == "1" {
			panic("unknown target policy: " + name)
		}
		return "type"
	}
}()

func prepareDestination(f *simFrame, r *simReuse) {
	if targetPolicy == "fresh" {
		r.v = f.newV()
	}
}

func TestTargetLifetime(t *testing.T) {
	c, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := simGenerate(c, "Plus20", 1571)
	if err != nil {
		t.Fatal(err)
	}
	if err = tr.validate(); err != nil {
		t.Fatal(err)
	}
	var types int
	for _, op := range []string{"Reuse", "ReuseEdit"} {
		w := simNewWorker(tr, op)
		all := map[reflect.Type]*simReuse{}
		owners := map[any]bool{}
		for i, f := range tr.frames {
			typ := reflect.TypeOf(f.value)
			r := w.reuse[i]
			if q := all[typ]; q != nil && q != r {
				t.Fatal("inconsistent destination")
			}
			all[typ] = r
			owners[r.d] = true
		}
		types = len(all)
		if types < 10 || (targetPolicy == "worker" && len(owners) != 1) ||
			(targetPolicy != "worker" && len(owners) != types) {
			t.Fatal(types, len(owners))
		}
		for pass := 0; pass < 2; pass++ {
			for i := range tr.frames {
				f := &tr.frames[i]
				r := w.reuse[i]
				before := r.v
				count := w.do(op, f, i)
				if reflect.TypeOf(r.v).Elem().Size() != 0 && (r.v == before) != (targetPolicy != "fresh") {
					t.Fatalf("target lifetime at %d", i)
				}
				// Finish comparison before the next call to this decoder.
				want := f.value
				n := len(f.wire)
				if op == "ReuseEdit" {
					n += f.edited
					want = f.newV()
					if got, e := frugal.DecodeObject(f.wire, want); e != nil || got != len(f.wire) {
						t.Fatal(got, e)
					}
					simEdit(want)
				}
				if count != n || !reflect.DeepEqual(want, r.v) {
					t.Fatalf("%s pass=%d frame=%d kind=%s", op, pass, i, f.kind)
				}
			}
		}
	}
	fmt.Printf("TARGET %s types=%d calls=%d\n", targetPolicy, types, 4*len(tr.frames))
}
