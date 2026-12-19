package tests

import (
	"fmt"
	"github.com/cloudwego/frugal"
	"github.com/cloudwego/frugal/internal/jit/codec"
	"testing"
)

// Counters exist only in a separate instrumented copy.
func TestFlatHits(t *testing.T) {
	c, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{"OneI32", "OneI32Even", "OneI32Varied", "OneI32Wide", "Plus20", "Plan10", "Plus20Drift", "Fleet", "GroupsWide"} {
		tr, e := simGenerate(c, profile, 405021)
		if e != nil {
			t.Fatal(e)
		}
		buf := make([]byte, tr.max)
		for _, f := range tr.frames {
			frugal.EncodedSize(f.value)
		}
		sized, written, targets := 0, 0, 0
		for _, f := range tr.frames {
			if f.kind == "ShortI32" {
				targets++
			}
			beforeS, beforeW := codec.FlatSizes, codec.FlatWrites
			n := frugal.EncodedSize(f.value)
			if codec.FlatSizes > beforeS {
				sized++
			}
			if n != f.size {
				t.Fatal("size")
			}
			k, e := frugal.EncodeObject(buf[:n], nil, f.value)
			if k != n || e != nil {
				t.Fatal(k, n, e)
			}
			if codec.FlatWrites > beforeW {
				written++
			}
		}
		if written != targets || sized < targets {
			t.Fatal(profile, "actual path", targets, sized, written)
		}
		fmt.Println("HITS", profile, len(tr.frames), targets, sized, written, tr.digest)
	}
}
