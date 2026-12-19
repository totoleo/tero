package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
	other "github.com/cloudwego/frugal/internal/reflect"
)

// Construct binary frames in a fixed order, including duplicate keys and
// unknown fields. Go's randomized map iteration must not affect the corpus.
type stateFrame []byte

func (b *stateFrame) i32(n int)              { *b = binary.BigEndian.AppendUint32(*b, uint32(n)) }
func (b *stateFrame) str(s string)           { b.i32(len(s)); *b = append(*b, s...) }
func (b *stateFrame) header(t byte, id int)  { *b = append(*b, t, byte(id>>8), byte(id)) }
func (b *stateFrame) list(t byte, n int)     { *b = append(*b, t); b.i32(n) }
func (b *stateFrame) table(k, v byte, n int) { *b = append(*b, k); b.list(v, n) }
func (b *stateFrame) dict(r *rand.Rand, j int) {
	count := 2
	if r.Intn(4) == 0 {
		count = r.Intn(6)
	}
	if j%271 == 0 {
		count = 65
	}
	b.table(11, 11, count)
	for k := 0; k < count; k++ {
		// Include repeated, empty, short and zero-containing keys.
		label := k
		if k > 0 && r.Intn(6) == 1 {
			label = k - 1
		}
		name := fmt.Sprintf("k%d\x00%d", label, j%7)
		if r.Intn(15) == 0 {
			name = ""
		}
		b.str(name)
		n := r.Intn(32)
		if (j+3*k)%193 == 7 {
			n = 2047 + r.Intn(3)
		}
		b.str(strings.Repeat(string(rune(65+r.Intn(26))), n))
	}
}

func stateInput(r *rand.Rand, shape, j int) stateFrame {
	var b stateFrame
	if j%6 == 0 {
		b.header(15, 611)
		b.list(11, 2)
		b.str("future")
		b.str("\x00")
	}
	end := func() { b.header(8, 3); b.i32(-j) }
	if j%2 == 0 {
		end()
	}
	if j%11 != 4 {
		if shape == 0 {
			b.header(13, 5)
			n := r.Intn(6)
			b.table(8, 15, n)
			for k := 0; k < n; k++ {
				b.i32(r.Intn(7) - 4)
				l := r.Intn(4)
				b.list(13, l)
				for i := 0; i < l; i++ {
					b.dict(r, j+i)
				}
			}
			if j%3 != 2 {
				b.header(15, 4)
				n := r.Intn(3)
				b.list(15, n)
				for k := 0; k < n; k++ {
					l := r.Intn(3)
					b.list(15, l)
					for i := 0; i < l; i++ {
						o := r.Intn(4)
						b.list(13, o)
						for z := 0; z < o; z++ {
							b.dict(r, j+z+1)
						}
					}
				}
			}
		} else {
			b.header(13, 1)
			n := r.Intn(6)
			key := []byte{0, 8, 10, 11}[shape]
			b.table(key, 15, n)
			for k := 0; k < n; k++ {
				tag := r.Intn(8)
				switch key {
				case 8:
					b.i32(tag - 4)
				case 10:
					b.i32(-5)
					b.i32(tag)
				case 11:
					b.str(fmt.Sprintf("key_%d", tag))
				}
				l := r.Intn(5)
				b.list(12, l)
				for i := 0; i < l; i++ {
					if r.Intn(4) != 1 {
						b.header(10, 1)
						b.i32(-1)
						b.i32(j + k)
					}
					if r.Intn(5) != 2 {
						b.header(11, 257)
						b.str(fmt.Sprintf("value/%d/%d/%d", j, k, i))
					}
					if r.Intn(3) != 0 {
						b.header(10, 513)
						b.i32(0)
						b.i32(i)
					}
					b = append(b, 0)
				}
			}
		}
	}
	if j%2 != 0 {
		end()
	}
	return append(b, 0)
}

type rowState struct {
	Tables  [][][]map[string]string       `frugal:"4,optional,list<list<list<map<string:string>>>>"`
	Grouped map[int32][]map[string]string `frugal:"5,optional,map<i32:list<map<string:string>>>"`
	End     int32                         `frugal:"3,required,i32"`
}
type stateLeaf struct {
	A     int64  `frugal:"1,default,i64"`
	Label string `frugal:"257,default,string"`
	B     int64  `frugal:"513,default,i64"`
}
type row32 struct {
	Rows map[int32][]*stateLeaf `frugal:"1,optional,map<i32:list<stateLeaf>>"`
	End  int32                  `frugal:"3,required,i32"`
}
type row64 struct {
	Rows map[int64][]*stateLeaf `frugal:"1,optional,map<i64:list<stateLeaf>>"`
	End  int32                  `frugal:"3,required,i32"`
}
type rowText struct {
	Rows map[string][]*stateLeaf `frugal:"1,optional,map<string:list<stateLeaf>>"`
	End  int32                   `frugal:"3,required,i32"`
}

func checkState[T any](t *testing.T, d *frugal.ReusableDecoder, r *rand.Rand, dst *T, shape, j int) string {
	t.Helper()
	b := stateInput(r, shape, j)
	stop := len(b)
	valid := j%7 != 2 && j%13 != 1
	if !valid {
		stop = r.Intn(len(b))
	}
	input := bytes.Clone(b[:stop])
	if valid && j%10 == 0 {
		input = append(input, 8, 0, 3, 0, 0, 0, 1, 0)
	}
	n, err := d.DecodeObject(input, dst)
	if n < 0 || n > stop || valid != (err == nil) || valid && n != stop {
		t.Fatalf("shape=%d index=%d input=%d/%d cursor=%d err=%v", shape, j, stop, len(b), n, err)
	}
	for i := range input {
		input[i] = 0xbc
	}
	if j%127 == 0 {
		runtime.GC()
	}
	if valid {
		var want T
		got, e := other.Decode(b, &want)
		if e != nil || got != len(b) || !reflect.DeepEqual(&want, dst) {
			t.Fatalf("independent reader shape=%d j=%d len=%d/%d e=%v want=%+v got=%+v", shape, j, got, len(b), e, want, *dst)
		}
		// Exercise both writers before the next call can borrow this object.
		if j%4 == 0 {
			size := frugal.EncodedSize(dst)
			buf := bytes.Repeat([]byte{0xd3}, size+16)
			written, e := frugal.EncodeObject(buf[:size:size], nil, dst)
			if e != nil || written != size || !bytes.Equal(buf[size:], bytes.Repeat([]byte{0xd3}, 16)) {
				t.Fatalf("fixed output %d/%d %v", written, size, e)
			}
			prefix := []byte("prefix")
			extended, e := frugal.AppendObject(bytes.Clone(prefix), dst)
			if e != nil || len(extended) != len(prefix)+size || !bytes.HasPrefix(extended, prefix) {
				t.Fatal("append", shape, j, e)
			}
			for _, q := range [][]byte{buf[:size], extended[len(prefix):]} {
				var again T
				k, e := other.Decode(q, &again)
				if e != nil || k != size || !reflect.DeepEqual(&again, dst) {
					t.Fatalf("writeback %d/%d %d/%d %v", shape, j, k, size, e)
				}
			}
		}
	}
	obj, e := json.Marshal(dst)
	if e != nil {
		t.Fatal(e)
	}
	line := fmt.Sprintf("%d %d %d %d %v %s", shape, j, stop, n, err, obj)
	// Sometimes modify the previous result, including its alias graph.
	if j%5 == 0 {
		switch x := any(dst).(type) {
		case *rowState:
			m := map[string]string{"old": "value"}
			row := []map[string]string{m, nil, m}
			x.Grouped = map[int32][]map[string]string{1: row[:2], 2: row[1:3]}
			x.Tables = [][][]map[string]string{{row}}
		case *row32:
			a := &stateLeaf{A: 8, Label: "old"}
			row := []*stateLeaf{a, nil, a}
			x.Rows = map[int32][]*stateLeaf{-2: row[:2], 1: row[1:]}
		case *row64:
			a := &stateLeaf{A: -1, Label: "old"}
			x.Rows = map[int64][]*stateLeaf{-2: {a, a}, 1: {a, nil}}
		case *rowText:
			a := &stateLeaf{A: 3, B: 9}
			x.Rows = map[string][]*stateLeaf{"a": {a, nil}, "b": {a}}
		}
	}
	return line
}

func TestContinuousRows(t *testing.T) {
	const steps = 4096
	for _, width := range []int{1, 2, 8, 64, 65, 128, 131} {
		r := rand.New(rand.NewSource(int64(8561 + width)))
		d := frugal.NewReusableDecoder()
		var a [131]rowState
		var b [131]row32
		var c [131]row64
		var e [131]rowText
		hash := sha256.New()
		for j := 0; j < steps; j++ {
			if j == 2879 {
				d.Reset()
			}
			i := j % width
			shape := (j / width) % 4
			if width == 1 {
				shape = (j / 256) % 4
			}
			var line string
			switch shape {
			case 0:
				line = checkState(t, d, r, &a[i], shape, j)
			case 1:
				line = checkState(t, d, r, &b[i], shape, j)
			case 2:
				line = checkState(t, d, r, &c[i], shape, j)
			case 3:
				line = checkState(t, d, r, &e[i], shape, j)
			}
			fmt.Fprintln(hash, line)
		}
		fmt.Printf("STATE width=%d count=%d sha=%x\n", width, steps, hash.Sum(nil))
	}
}
