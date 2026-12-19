//go:build (amd64 || arm64) && !race && !appengine

package codec

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

type flatProbe struct {
	Padding [3]uint64
	A       float64 `frugal:"8,required,double"`
	Text    string  `frugal:"9,default,string"`
	B       int64   `frugal:"312,default,i64"`
}
type flatBlock struct {
	Rows map[int32][]*flatProbe `frugal:"24,default,map<i32:list<flatProbe>>"`
}
type flatNamed64 struct {
	Rows map[int64][]*flatProbe `frugal:"11,default,map<i64:list<flatProbe>>"`
}
type flatStrings struct {
	Rows map[string][]*flatProbe `frugal:"31,default,map<string:list<flatProbe>>"`
}
type flatOther struct {
	A int32   `frugal:"1,default,i32"`
	B float64 `frugal:"2,default,double"`
}
type flatOtherBlock struct {
	Rows map[int32][]*flatOther `frugal:"12,default,map<i32:list<flatOther>>"`
}
type nonflatEntry struct {
	Title *string  `frugal:"1,optional,string"`
	List  []string `frugal:"2,default,list<string>"`
}
type nonflatBlock struct {
	Rows map[int32][]*nonflatEntry `frugal:"1,default,map<i32:list<nonflatEntry>>"`
}
type flatWriteSink struct {
	raw   []byte
	calls int
}

func (w *flatWriteSink) WriteDirect(b []byte, left int) error {
	start := len(w.raw) - len(b) - left
	if start < 0 || left < 0 {
		return fmt.Errorf("bad writer position")
	}
	w.calls++
	copy(w.raw[start:start+len(b)], b)
	return nil
}

// One map key per input makes both successful and partial wires comparable
// across processes. All test object values are rebuilt on each invocation.
func TestFlatRowWires(t *testing.T) {
	h := sha256.New()
	messages, cuts, callbacks := 0, 0, 0
	check := func(v any) {
		t.Helper()
		size := EncodedSize(v)
		dst := make([]byte, size)
		n, err := EncodeObject(dst, nil, v)
		if err != nil || n != size {
			t.Fatal("size", size, n, err)
		}
		fmt.Fprintf(h, "n=%d/", size)
		h.Write(dst)
		out, e := AppendObject([]byte{1, 2, 3}, v)
		if e != nil || len(out) != 3+n || !bytes.Equal(out[:3], []byte{1, 2, 3}) || !bytes.Equal(out[3:], dst) {
			t.Fatal("append", size, e)
		}
		w := &flatWriteSink{raw: make([]byte, size)}
		n, e = EncodeObject(w.raw, w, v)
		if e != nil || n != size || !bytes.Equal(w.raw, dst) {
			t.Fatal("direct write", e)
		}
		callbacks += w.calls
		limits := []int{0, 1, 2, 3, 4, 7, 8, 9, 10, 11, 12, 13, 14, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 29, 30, 31, 32,
			size / 2, size - 32, size - 24, size - 12, size - 8, size - 5, size - 4, size - 3, size - 2, size - 1}
		if size < 300 {
			limits = nil
			for i := 0; i < size; i++ {
				limits = append(limits, i)
			}
		}
		for _, limit := range limits {
			if limit < 0 || limit >= size {
				continue
			}
			work := bytes.Repeat([]byte{0xc4}, size+2)
			count, cause := EncodeObject(work[:limit], nil, v)
			if cause == nil || !bytes.Equal(work[limit:], bytes.Repeat([]byte{0xc4}, len(work)-limit)) {
				t.Fatal("short", size, limit, count, cause)
			}
			fmt.Fprintf(h, "limit=%d/n=%d/err=%v/", limit, count, cause)
			h.Write(work[:limit])
			cuts++
		}
		messages++
	}
	b := &flatBlock{}
	check(b)
	for _, n := range []int{0, 1, 2, 3, 4, 7, 8, 15, 16, 17, 31, 32, 33, 129, 255, 256, 257, 4095, 4096, 4097, 16387} {
		data := strings.Repeat("x", n)
		x := &flatProbe{A: math.Float64frombits(0x7ff8000000000123), Text: data, B: int64(-n)}
		y := &flatProbe{A: math.Copysign(0, -1), Text: "\x00好", B: (1 << 60) + 9}
		row := []*flatProbe{nil, x, y, x, nil}
		b.Rows = map[int32][]*flatProbe{-23: row}
		check(b)
		x.Text = "mutated"
		x.B = 42
		check(b)
		check(&flatNamed64{Rows: map[int64][]*flatProbe{30000000000: row}})
		check(&flatStrings{Rows: map[string][]*flatProbe{data: row}})
		check(&flatOtherBlock{Rows: map[int32][]*flatOther{1: {nil, {A: int32(n), B: 8}, nil}}})
		check(&nonflatBlock{Rows: map[int32][]*nonflatEntry{-1: {{Title: &data, List: []string{"x", "y", data}}}}})
	}
	b.Rows = map[int32][]*flatProbe{1: nil}
	check(b)
	b.Rows[1] = []*flatProbe{nil, nil}
	check(b)
	if callbacks == 0 {
		t.Fatal("no direct calls")
	}
	fmt.Printf("FLAT %d %d %d %x\n", messages, cuts, callbacks, h.Sum(nil))
}

func TestFlatMapMutation(t *testing.T) {
	q := &flatBlock{Rows: map[int32][]*flatProbe{}}
	for i := 0; i < 97; i++ {
		var line []*flatProbe
		for j := 0; j < i%13; j++ {
			line = append(line, &flatProbe{A: float64(j), Text: strings.Repeat("abc", i), B: int64(j - i)})
		}
		if line != nil {
			q.Rows[int32(i)] = line
		}
	}
	for j := 0; j < 5; j++ {
		raw, err := AppendObject(nil, q)
		if err != nil || len(raw) != EncodedSize(q) {
			t.Fatal(j, err)
		}
		var z flatBlock
		n, e := DecodeObject(raw, &z)
		if n != len(raw) || e != nil || !reflect.DeepEqual(z, *q) {
			t.Fatal("decode after mutation", j, n, e)
		}
		q.Rows[int32(3+j)][0].Text = strings.Repeat("w", j*97)
		delete(q.Rows, int32(9+j))
	}
}
