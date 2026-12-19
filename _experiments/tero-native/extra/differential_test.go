package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
)

type diffRow struct {
	ID    int64             `frugal:"1,required,i64"`
	Label *string           `frugal:"3,optional,string"`
	Delta *int32            `frugal:"4,optional,i32"`
	Num   int64             `frugal:"5,default,i64"`
	Names []string          `frugal:"8,optional,list<string>"`
	Attrs map[string]string `frugal:"12,optional,map<string:string>"`
	Bits  ArchEnum          `frugal:"30,default,ArchEnum"`
}
type diffRecord struct {
	Prefix int32               `frugal:"1,required,i32"`
	Rows   []*diffRow          `frugal:"2,default,list<diffRow>"`
	Tables []map[string]string `frugal:"4,optional,list<map<string:string>>"`
	Group  map[string]string   `frugal:"5,optional,map<string:string>"`
	Suffix *string             `frugal:"6,optional,string"`
}

func diffString(s string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(s))), s...)
}
func diffMap(entries ...string) []byte {
	b := binary.BigEndian.AppendUint32([]byte{11, 11}, uint32(len(entries)/2))
	for _, s := range entries {
		b = append(b, diffString(s)...)
	}
	return b
}
func diffStrings(entries ...string) []byte {
	b := binary.BigEndian.AppendUint32([]byte{11}, uint32(len(entries)))
	for _, s := range entries {
		b = append(b, diffString(s)...)
	}
	return b
}
func diffPayload(r *rand.Rand, n, variant int) []byte {
	b := []byte{8, 0, 1, 255, 255, 255, 254, 15, 0, 2, 12}
	b = binary.BigEndian.AppendUint32(b, uint32(n))
	for i := 0; i < n; i++ {
		code := 0
		if i == n/2 {
			code = variant
		}
		id := binary.BigEndian.AppendUint64([]byte{10, 0, 1}, uint64(i+17))
		title := append([]byte{11, 0, 3}, diffString("short")...)
		delta := []byte{8, 0, 4, 255, 255, 255, 253}
		num := binary.BigEndian.AppendUint64([]byte{10, 0, 5}, uint64(i))
		names := append([]byte{15, 0, 8}, diffStrings("q", "ab", "three")...)
		attrs := append([]byte{13, 0, 12}, diffMap("a", "1", "b", "2")...)
		status := []byte{8, 0, 30, 255, 255, 255, 249}
		var unknown []byte
		switch code {
		case 1:
			title = nil
			delta = nil
		case 2:
			names, attrs = attrs, names
		case 3:
			attrs = append([]byte{13, 0, 12}, diffMap("duplicate", "one", "duplicate", "two")...)
		case 4:
			attrs = append([]byte{13, 0, 12}, diffMap("", "", "key", "")...)
		case 5:
			names = append([]byte{15, 0, 8}, diffStrings("", "item", "")...)
		case 6:
			unknown = []byte{12, 0, 100, 15, 0, 17, 6, 0, 0, 0, 1, 1, 2, 0}
		case 7:
			attrs = append(attrs, append([]byte{13, 0, 12}, diffMap("z", "42")...)...)
		case 8:
			attrs[3] = 8
		case 9:
			attrs[4] = 8
		case 10:
			attrs[5] = 255
		case 11:
			attrs[9] = 255
		case 12:
			names[4] = 255
		case 13:
			names[8] = 255
		case 14:
			id = nil
		case 15:
			attrs = append([]byte{13, 0, 12}, diffMap()...)
		case 16:
			names = append([]byte{15, 0, 8}, diffStrings()...)
		case 17:
			title = append([]byte{11, 0, 3}, diffString(strings.Repeat("x", 2049))...)
		case 18:
			attrs = append([]byte{13, 0, 12}, diffMap("key", strings.Repeat("b", 2048), "a", "v")...)
		case 19:
			names = append([]byte{15, 0, 8}, diffStrings("a", strings.Repeat("b", 2049), "c")...)
		case 20:
			attrs = append([]byte{13, 0, 12}, diffMap("A", "1", "B", "2", "C", "3")...)
		case 21:
			attrs = append([]byte{13, 0, 12}, diffMap("A", "1", "B", "2")...)
			names = append(names, names...)
		case 22:
			id = append(id, id...)
			title = append(title, title...)
		case 23:
			attrs[0] = 11
		case 24:
			names = append([]byte{15, 0, 8}, diffStrings("a", "b")...)
		case 25:
			attrs = nil
			names = nil
		case 26:
			attrs = append([]byte{13, 0, 12}, diffMap("a", strings.Repeat("1", 2000), "b", strings.Repeat("2", 46))...)
		case 27:
			status, attrs = attrs, status
		}
		parts := [][]byte{id, title, delta, num, names, unknown, attrs, status}
		if code == 28 {
			r.Shuffle(len(parts), func(i, j int) { parts[i], parts[j] = parts[j], parts[i] })
		}
		for _, field := range parts {
			b = append(b, field...)
		}
		b = append(b, 0)
	}
	b = append(b, 15, 0, 4, 13, 0, 0, 0, 3)
	b = append(b, diffMap("one", "x", "two", "y")...)
	b = append(b, diffMap("k", "v", "k", "z")...)
	b = append(b, diffMap("", "v", "k", "")...)
	b = append(b, 13, 0, 5)
	b = append(b, diffMap("a", "42", "foo", "123")...)
	b = append(b, 11, 0, 6)
	b = append(b, diffString("complete")...)
	return append(b, 0)
}

func TestDifferentialWire(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		rng := rand.New(rand.NewSource(918287))
		d := frugal.NewReusableDecoder()
		h := sha256.New()
		total, valid := 0, 0
		var dst diffRecord
		run := func(in []byte) {
			b := bytes.Clone(in)
			var n int
			var err error
			if reuse {
				n, err = d.DecodeObject(b, &dst)
			} else {
				dst = diffRecord{}
				n, err = frugal.DecodeObject(b, &dst)
			}
			if n < 0 || n > len(b) {
				t.Fatalf("bad consumption %d/%d", n, len(b))
			}
			val, e := json.Marshal(&dst)
			if e != nil {
				t.Fatal(e)
			}
			if err == nil {
				valid++
			}
			total++
			fmt.Fprintf(h, "%d/%d %v %s\n", len(in), n, err, val)
			for j := range b {
				b[j] ^= 255
			}
			if total%257 == 0 {
				runtime.GC()
			}
			owned, _ := json.Marshal(&dst)
			if !bytes.Equal(val, owned) {
				t.Fatalf("input alias at case %d", total)
			}
		}
		for variant := 0; variant <= 28; variant++ {
			for _, n := range []int{0, 1, 3, 4, 5, 7, 8, 9, 15, 16, 17, 63, 64, 65, 129} {
				b := diffPayload(rng, n, variant)
				run(b)
				if n == 1 || (n == 9 && variant < 10) {
					for cut := range b {
						run(b[:cut])
					}
				}
			}
		}
		for i := 0; i < 2200; i++ {
			b := diffPayload(rng, 1+rng.Intn(12), i%29)
			j := rng.Intn(len(b))
			b[j] ^= 1 << uint(rng.Intn(8))
			run(b)
		}
		fmt.Printf("DIFF reuse=%t total=%d success=%d sha=%x\n", reuse, total, valid, h.Sum(nil))
	}
}
