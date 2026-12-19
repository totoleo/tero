package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
)

type itemWithInit ArchListItem

func (it *itemWithInit) InitDefault() {
	s := "init"
	rank := int32(919)
	it.Title = &s
	it.Rank = &rank
	it.Tags = []string{"initialized"}
	it.Attrs = map[string]string{"default": "set"}
}

type collectionWithInit struct {
	Items []*itemWithInit `frugal:"1,default,list<itemWithInit>"`
	Total int64           `frugal:"2,default,i64"`
}

// All cases have a dense prefix. Vary only an interior row. In particular,
// the fallback may start part way through a JIT-decoded array.
func itemInput(shape int) []byte {
	b := stateFrame{}
	b.header(15, 1)
	b.list(12, 4)
	for i := 0; i < 4; i++ {
		k := 0
		if i == 2 {
			k = shape
		}
		if k != 15 {
			b.header(10, 1)
			b = binary.BigEndian.AppendUint64(b, uint64(i+899))
		}
		if k == 1 {
			b.header(8, 8)
			b.i32(8844)
		}
		if k != 2 && k != 3 {
			b.header(11, 2)
			switch k {
			case 5:
				b.str("")
			case 6:
				b.str(strings.Repeat("big", 620))
			case 7:
				b.str(strings.Repeat("big", 1500))
			case 18:
				b.i32(-1)
			default:
				b.str(fmt.Sprint("name-of-", i))
			}
		}
		if k != 2 && k != 4 {
			b.header(8, 3)
			b.i32(-2100 + i)
		}
		b.header(4, 4)
		b = binary.BigEndian.AppendUint64(b, 0xc008000000000000)
		if k != 2 {
			b.header(15, 5)
			n := 3
			switch k {
			case 8:
				n = 8
			case 9:
				n = 9
			case 10:
				n = 0
			case 16:
				n = -1
			}
			if k == 17 {
				b.list(8, 1)
				b.i32(1)
			} else {
				b.list(11, n)
				for j := 0; j < n; j++ {
					if k == 5 {
						b.str("")
					} else {
						b.str(fmt.Sprint("t", i, j))
					}
				}
			}
			b.header(13, 6)
			pairs := 2
			switch k {
			case 11:
				pairs = 0
			case 12:
				pairs = 8
			case 13:
				pairs = 9
			case 19:
				pairs = -1
			}
			b.table(11, 11, pairs)
			for j := 0; j < pairs; j++ {
				if k == 14 {
					b.str("dup")
				} else if k == 5 {
					b.str("")
				} else {
					b.str(fmt.Sprint("k", i, j))
				}
				if k == 5 {
					b.str("")
				} else {
					b.str(fmt.Sprint("v", i, j))
				}
			}
		}
		if k == 20 {
			b.header(8, 3)
			b.i32(5)
		}
		if k == 21 {
			b.header(11, 9)
			b.str("extra")
		}
		b.header(8, 7)
		b.i32(-1)
		b = append(b, 0)
	}
	b.header(10, 2)
	b = binary.BigEndian.AppendUint64(b, 42)
	return append(b, 0)
}

func TestItemEdges(t *testing.T) {
	for family := 0; family < 2; family++ {
		for mode := 0; mode < 2; mode++ {
			var dst any
			mk := func() any {
				if family == 0 {
					return new(ArchListOfPtrStructs)
				}
				return new(collectionWithInit)
			}
			d := frugal.NewReusableDecoder()
			h := sha256.New()
			success, failure := 0, 0
			warm := itemInput(0)
			for k := 0; k < 22; k++ {
				wire := itemInput(k)
				for cut := 0; cut <= len(wire); cut++ {
					if len(wire) > 900 && cut > 225 && cut < len(wire)-225 && cut%101 != 0 {
						continue
					}
					dst = mk()
					var n int
					var err error
					raw := bytes.Clone(wire[:cut])
					if mode == 0 {
						n, err = frugal.DecodeObject(raw, dst)
					} else {
						if _, e := d.DecodeObject(warm, dst); e != nil {
							t.Fatal(e)
						}
						n, err = d.DecodeObject(raw, dst)
					}
					if err == nil {
						if n != cut || cut != len(wire) {
							t.Fatal(k, cut, n)
						}
						success++
					} else {
						failure++
					}
					for i := range raw {
						raw[i] = 0xda
					}
					b, e := json.Marshal(dst)
					if e != nil {
						t.Fatal(e)
					}
					fmt.Fprintf(h, "%d %d %d %T %v %s\n", k, cut, n, err, err, b)
				}
			}
			fmt.Printf("ITEMS family=%d reuse=%d success=%d failure=%d hash=%x\n", family, mode, success, failure, h.Sum(nil))
		}
	}
}
