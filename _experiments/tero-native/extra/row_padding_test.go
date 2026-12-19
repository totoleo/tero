// Verify exactly which bytes changed, independently of decoded value checks.
package tests

import (
	"bytes"
	"fmt"
	"testing"
)

func TestRowPadding(t *testing.T) {
	c, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []int64{37547, 39343, 41117, 43051} {
		for _, family := range []string{"Groups", "Ten", "OneI32", "Plus20"} {
			a, e := simGenerate(c, family+"Even", seed)
			if e != nil {
				t.Fatal(e)
			}
			b, e := simGenerate(c, family+"Extra", seed)
			if e != nil {
				t.Fatal(e)
			}
			count := 0
			for j, f := range a.frames {
				x, y := f.wire, b.frames[j].wire
				if f.kind != b.frames[j].kind || f.service != b.frames[j].service || f.size != b.frames[j].size {
					t.Fatal("changed original message", j)
				}
				if bytes.Equal(x, y) {
					continue
				}
				pos := len(x) - 1
				if len(y) != len(x)+16391 || x[pos] != 0 || y[len(y)-1] != 0 ||
					!bytes.Equal(x[:pos], y[:pos]) || !bytes.Equal(y[pos:pos+7], []byte{11, 127, 249, 0, 0, 64, 0}) {
					t.Fatal("unexpected field", j)
				}
				count++
			}
			if count != 800 && family != "Plus20" || family == "Plus20" && count != 160 {
				t.Fatal(family, count)
			}
			fmt.Printf("PAD %s %d %d %s %s\n", family, seed, count, a.digest, b.digest)
		}
	}
}
