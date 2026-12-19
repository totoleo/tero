package tests

import (
	"fmt"
	"testing"

	"github.com/cloudwego/frugal"
	"github.com/cloudwego/frugal/internal/jit/codec"
)

// Count decisions in a separate single-threaded executable. These counters
// are never linked into the timed binaries.
func TestSyntheticSizingTrace(t *testing.T) {
	c, e := simLoad()
	if e != nil {
		t.Fatal(e)
	}
	for _, seed := range []int64{1031, 3787, 6703, 9677} {
		for _, p := range []string{"Fleet", "Plus5", "Plus20", "Long", "Groups", "Ten", "OneI32"} {
			tr, e := simGenerate(c, p, seed)
			if e != nil {
				t.Fatal(e)
			}
			for _, space := range []int{0, 1024} {
				var scratch []byte
				if space != 0 {
					scratch = make([]byte, 0, space)
				}
				for pass := 0; pass < 5; pass++ {
					before := codec.SizingTrace
					var input, okBytes, outside, retained, slack int64
					for _, f := range tr.frames {
						out, e := frugal.AppendObject(scratch, f.value)
						if e != nil || len(out) != f.size {
							t.Fatal(seed, p, space, e)
						}
						input += int64(len(out))
						if f.size > space {
							outside++
						}
						if space == 0 || &out[0] != &scratch[:1][0] {
							retained += int64(cap(out))
							slack += int64(cap(out) - len(out))
						} else {
							okBytes += int64(len(out))
						}
					}
					after := codec.SizingTrace
					if pass != 4 {
						continue
					}
					if after.Attempts-before.Attempts != int64(len(tr.frames)) {
						t.Fatal("uninstrumented call")
					}
					fmt.Printf("ADVICE,%s,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d\n", p, seed, space, len(tr.frames), input, outside, after.Retry-before.Retry, after.Preflight-before.Preflight, after.Requested-before.Requested, retained, slack, okBytes)
				}
			}
		}
	}
}
