package tests

import (
	"bytes"
	"fmt"
	"testing"
)

func TestRowOrder(t *testing.T) {
	c, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	prefix := []byte{8, 117, 48, 0, 0, 0, 9}
	big := append([]byte{11, 127, 249, 0, 0, 64, 0}, make([]byte, 16384)...)
	for _, seed := range []int64{46663, 48109, 50441, 52009} {
		for _, family := range []string{"Groups", "Ten", "OneI32", "Plus20"} {
			base, err := simGenerate(c, family+"Even", seed)
			if err != nil {
				t.Fatal(err)
			}
			tail, err := simGenerate(c, family+"Tail", seed)
			if err != nil {
				t.Fatal(err)
			}
			front, err := simGenerate(c, family+"Front", seed)
			if err != nil {
				t.Fatal(err)
			}
			added, huge := 0, 0
			counts := map[string]int{}
			for i, x := range base.frames {
				a, b := tail.frames[i], front.frames[i]
				if x.kind != a.kind || a.kind != b.kind || x.service != a.service || a.service != b.service ||
					x.size != a.size || a.size != b.size || len(a.wire) != len(b.wire) {
					t.Fatal("shape", i)
				}
				w := x.wire
				switch x.kind {
				case "ShortI32", "GroupedMaps", "TenLists":
					counts[x.kind]++
					added++
				default:
					if !bytes.Equal(w, a.wire) || !bytes.Equal(w, b.wire) {
						t.Fatal("unrelated", i)
					}
					continue
				}
				payload := w[: len(w)-1 : len(w)-1]
				if counts[x.kind]%2 == 0 {
					payload = append(payload, big...)
					huge++
				}
				end := len(payload)
				if len(a.wire) != end+8 || a.wire[end+7] != 0 || b.wire[end+7] != 0 ||
					!bytes.Equal(payload, a.wire[:end]) || !bytes.Equal(payload, b.wire[7:end+7]) ||
					!bytes.Equal(prefix, a.wire[end:end+7]) || !bytes.Equal(prefix, b.wire[:7]) {
					t.Fatal("unexpected reorder", i)
				}
			}
			fmt.Printf("MOVE %s %d %d %d %s %s\n", family, seed, added, huge, tail.digest, front.digest)
		}
	}
}
