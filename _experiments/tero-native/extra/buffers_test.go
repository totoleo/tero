package tests

import (
	"bytes"
	"reflect"
	"testing"

	freflect "github.com/cloudwego/frugal/internal/reflect"
)

// Assert lifetime and correctness at the real output buffer boundary.
// Retain the most recent eight messages while reusing the ninth slot.
func TestSyntheticOutputBuffers(t *testing.T) {
	c, e := simConfigFrom(simDefault)
	if e != nil {
		t.Fatal(e)
	}
	c.Batch = 131
	for _, p := range []string{"Fleet", "Plus20", "Evolved"} {
		tr, e := simGenerate(c, p, 7241)
		if e != nil {
			t.Fatal(e)
		}
		if err := tr.validate(); err != nil {
			t.Fatal(err)
		}
		for _, op := range []string{"Encode", "ReuseEdit", "EditWrite"} {
			var copies [8][]byte
			w := simNewWorker(tr, op)
			for i := range tr.frames {
				f := &tr.frames[i]
				slot := w.slot % 8
				w.do(op, f, i)
				v := f.newV()
				got, e := freflect.Decode(w.pending[slot], v)
				if e != nil || got != len(w.pending[slot]) {
					t.Fatal(p, op, i, got, e)
				}
				want := f.newV()
				if _, err := freflect.Decode(f.wire, want); err != nil {
					t.Fatal(err)
				}
				if op != "Encode" {
					simEdit(want)
				}
				if !reflect.DeepEqual(want, v) {
					t.Fatal("round trip", p, op, i)
				}
				copies[slot] = bytes.Clone(w.pending[slot])
				for j, b := range copies {
					if !bytes.Equal(b, w.pending[j]) {
						t.Fatal("pending output changed", p, op, i, j)
					}
				}
			}
		}
	}
}
