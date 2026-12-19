// Diagnostic only: count harvested resources that are unused at the end of
// the same call. This file is never compiled into a benchmark binary.
package tests

import (
	"fmt"
	"testing"

	"github.com/cloudwego/frugal"
	"github.com/cloudwego/frugal/internal/jit/codec"
)

func outerRows(v any) (int, int) {
	switch x := v.(type) {
	case *simShort:
		return len(x.Rows), 1
	case *simGroups:
		return len(x.Rows), 1
	case *simDeep:
		return len(x.Rows[0][0][0][0][0][0][0][0]), 0
	}
	panic("not a row fixture")
}

func TestRowAccount(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range simProfiles(cfg) {
		for _, seed := range []int64{2089, 3769, 6151, 8779} {
			trace, e := simGenerate(cfg, profile, seed)
			if e != nil {
				t.Fatal(e)
			}
			for _, edit := range []bool{false, true} {
				decoder := frugal.NewReusableDecoder()
				dst := trace.frames[0].newV()
				counts := [5][5]int{}
				var prev int
				for pass := 0; pass < 2; pass++ {
					for _, f := range trace.frames {
						n, e := decoder.DecodeObject(f.wire, dst)
						if e != nil || n != len(f.wire) {
							t.Fatalf("%v %d %d", e, n, len(f.wire))
						}
						if edit {
							simEdit(dst)
						}
						rows, outer := outerRows(dst)
						if pass == 1 {
							// Both map-backed fixtures reserve the first slot for
							// the outer map. Do not count it as a reused inner table.
							m, s, lost, left := codec.RowStats()
							m -= outer
							if m < lost || s < left || lost < 0 || left < 0 {
								t.Fatal(m, lost, s, left)
							}
							ix := 2
							switch {
							case prev >= 4*rows:
								ix = 0
							case prev > rows:
								ix = 1
							case rows >= 4*prev:
								ix = 4
							case rows > prev:
								ix = 3
							}
							c := &counts[ix]
							c[0]++
							c[1] += m
							c[2] += lost
							c[3] += s
							c[4] += left
						}
						prev = rows
					}
				}
				for i, label := range []string{"drop4", "drop", "equal", "rise", "rise4"} {
					c := counts[i]
					fmt.Printf("ACCOUNT %s %d %t %s %d %d %d %d %d %s\n", profile, seed, edit, label,
						c[0], c[1], c[2], c[3], c[4], trace.digest)
				}
			}
		}
	}
}
