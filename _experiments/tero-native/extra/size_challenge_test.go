package tests

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

func TestSizeContrast(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []int64{57037, 59557, 61843, 63929} {
		for _, family := range []string{"Groups", "Ten", "OneI32"} {
			for _, suffix := range []string{"Block64", "Text", "Thin"} {
				if family == "OneI32" && suffix == "Thin" {
					continue
				}
				name := family + suffix
				original := family + "Even"
				if suffix == "Block64" {
					original = family + "Wide"
				}
				a, err := simGenerate(cfg, original, seed)
				if err != nil {
					t.Fatal(err)
				}
				b, err := simGenerate(cfg, name, seed)
				if err != nil {
					t.Fatal(err)
				}
				count := 0
				for i, base := range a.frames {
					f := b.frames[i]
					x, y := base.wire, f.wire
					if f.kind != base.kind || base.service != f.service {
						t.Fatal("shape", i)
					}
					switch suffix {
					case "Block64":
						start := 65536 - len(x)
						if !f.evolved || f.size != base.size || len(y) != 65536 || !bytes.Equal(y[:3], []byte{11, 127, 249}) ||
							int(binary.BigEndian.Uint32(y[3:]))+7 != start || !bytes.Equal(y[start:], x) ||
							!bytes.Equal(y[7:start], make([]byte, start-7)) {
							t.Fatal("unexpected padding", i)
						}
					case "Text":
						if i%2 == 0 {
							if !bytes.Equal(x, y) {
								t.Fatal("modified even frame", i)
							}
							continue
						}
						if len(y)-len(x) != 128*(192-12) {
							t.Fatal("long strings", name, len(x), len(y))
						}
						switch q := f.value.(type) {
						case *simShort:
							for _, v := range q.Rows {
								for _, p := range v {
									if len(p.Name) != 192 || p.Name != strings.Repeat(p.Name[:12], 16) {
										t.Fatal("name")
									}
								}
							}
						case *simGroups:
							if len(q.Rows) != 32 {
								t.Fatal("groups")
							}
						case *simDeep:
							if len(q.Rows[0][0][0][0][0][0][0][0]) != 32 {
								t.Fatal("depth")
							}
						}
					case "Thin":
						if len(x)-len(y) != 128*(8+3+12) {
							t.Fatal("empty inner tables", name, len(x), len(y))
						}
					}
					count++
				}
				fmt.Printf("VOLUME %s %d %d %s %s\n", name, seed, count, a.digest, b.digest)
			}
		}
	}
}
