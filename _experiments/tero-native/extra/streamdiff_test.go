package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
)

type streamText string
type streamOuter struct {
	Prefix   *string      `frugal:"1,optional,string"`
	Names    []string     `frugal:"3,optional,list<string>"`
	Named    []streamText `frugal:"5,optional,list<string>"`
	Suffix   string       `frugal:"7,default,string"`
	Blobs    [][]byte     `frugal:"9,optional,list<binary>"`
	More     [][]string   `frugal:"11,optional,list<list<string>>"`
	Sequence int32        `frugal:"13,required,i32"`
}

func TestStringStreamDiff(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		h := sha256.New()
		count, passed := 0, 0
		d := frugal.NewReusableDecoder()
		var got streamOuter
		test := func(wire []byte, want *streamOuter) {
			b := bytes.Clone(wire)
			var n int
			var err error
			if reuse {
				n, err = d.DecodeObject(b, &got)
			} else {
				got = streamOuter{}
				n, err = frugal.DecodeObject(b, &got)
			}
			if n < 0 || n > len(b) {
				t.Fatalf("n=%d len=%d", n, len(b))
			}
			if err == nil {
				passed++
			}
			if want != nil && (n != len(b) || err != nil || !reflect.DeepEqual(&got, want)) {
				t.Fatalf("mismatch %d consumption %d/%d err=%v", count, n, len(b), err)
			}
			// Re-encode the fields of interest, including invalid UTF-8.
			hashed := func() [32]byte {
				t.Helper()
				value, e := freflect.Append(nil, &got)
				if e != nil {
					t.Fatal(e)
				}
				return sha256.Sum256(value)
			}
			digest := hashed()
			for i := range b {
				b[i] ^= 0xff
			}
			if count%137 == 0 {
				runtime.GC()
			}
			if hashed() != digest {
				t.Fatalf("retained bytes from input at %d", count)
			}
			fmt.Fprintf(h, "%d/%d %v %x\n", len(wire), n, err, digest)
			count++
		}
		rng := rand.New(rand.NewSource(2317))
		for _, n := range []int{0, 1, 2, 3, 4, 5, 7, 8, 9, 15, 16, 17, 31, 32, 63, 64, 127, 128, 129, 255, 256, 511, 512, 513, 1025} {
			for fixture := 0; fixture < 5; fixture++ {
				first := strings.Repeat("p", []int{1, 2041, 2049, 0, 123}[fixture])
				src := &streamOuter{Prefix: &first, Names: make([]string, n), Named: []streamText{"a", "", "\xff"}, Suffix: "value", Blobs: [][]byte{{3, 5, 7}, {}, {7, 2, 3}}, More: [][]string{{"one", "", "two"}, {"a", "b", "c"}, {}}, Sequence: -8192}
				for j := range src.Names {
					size := []int{0, 3, j % 29, rng.Intn(128), 11}[fixture]
					if fixture == 4 && j == n/2 {
						size = 2049
					}
					src.Names[j] = strings.Repeat(string([]byte{byte(j)}), size)
				}
				b, err := freflect.Append(nil, src)
				if err != nil {
					t.Fatal(err)
				}
				test(b, src)
				// Locate selected length words in a list preceded by a string.
				off := 3 + 4 + len(first) + 3 + 5
				for j, x := range src.Names {
					if j == 0 || j == n/2 || j == n-1 || j == 31 || j == 127 {
						for _, size := range []uint32{0xffffffff, 0x80000000, 0x7fffffff, 2049} {
							mutant := bytes.Clone(b)
							binary.BigEndian.PutUint32(mutant[off:], size)
							test(mutant, nil)
						}
						for _, cut := range []int{0, 1, 3, 4, 4 + len(x)/2, 4 + len(x)} {
							test(b[:off+cut], nil)
						}
					}
					off += 4 + len(x)
				}
			}
		}
		fmt.Printf("STREAM reuse=%v total=%d passed=%d sha=%x\n", reuse, count, passed, h.Sum(nil))
	}
}
