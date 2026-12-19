package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
	other "github.com/cloudwego/frugal/internal/reflect"
)

type rowDiffValue struct {
	Num   int32  `frugal:"1,required,i32"`
	Label string `frugal:"2,default,string"`
}
type rowDiffRecord struct {
	Direct  []*rowDiffValue               `frugal:"1,optional,list<rowDiffValue>"`
	ID      map[int32][]*rowDiffValue     `frugal:"2,optional,map<i32:list<rowDiffValue>>"`
	Objects [][]*rowDiffValue             `frugal:"3,optional,list<list<rowDiffValue>>"`
	Tables  [][][]map[string]string       `frugal:"4,optional,list<list<list<map<string:string>>>>"`
	Grouped map[int32][]map[string]string `frugal:"5,optional,map<i32:list<map<string:string>>>"`
	End     int32                         `frugal:"6,required,i32"`
}

type mapRowsRecord struct {
	Direct  []map[string]string           `frugal:"1,optional,list<map<string:string>>"`
	Tables  [][][]map[string]string       `frugal:"4,optional,list<list<list<map<string:string>>>>"`
	Grouped map[int32][]map[string]string `frugal:"5,optional,map<i32:list<map<string:string>>>"`
	End     int32                         `frugal:"6,required,i32"`
}

func TestRowDifferential(t *testing.T) {
	elem := func(k int32) *rowDiffValue { return &rowDiffValue{k, strings.Repeat(fmt.Sprint(k), int(k)+1)} }
	records := []rowDiffRecord{
		{End: 1},
		{Direct: []*rowDiffValue{elem(1), elem(2), elem(3)}, End: 2},
		{ID: map[int32][]*rowDiffValue{-5: {elem(4), elem(5), elem(6)}}, End: 3},
		{Objects: [][]*rowDiffValue{{elem(7), elem(8)}, {}, {elem(9)}}, End: 4},
		{Tables: [][][]map[string]string{{{{"foo": "bar"}, {}, {"x": "y"}}}, {}}, End: 5},
		{Grouped: map[int32][]map[string]string{-64: {{"abc": "def"}, {"s": "t"}, {}}}, End: 6},
	}
	records = append(records, rowDiffRecord{records[1].Direct, records[2].ID, records[3].Objects, records[4].Tables, records[5].Grouped, 7})
	runRowDiff(t, "mixed", records)
	plain := []mapRowsRecord{
		{End: 1},
		{Direct: []map[string]string{{"a": "b"}, {}, {"c": "d"}}, End: 2},
		{Tables: records[4].Tables, End: 3},
		{Grouped: records[5].Grouped, End: 4},
		{Tables: [][][]map[string]string{{}, {{{"long key": "some value"}}}}, Grouped: map[int32][]map[string]string{21: {}}, End: 5},
	}
	plain = append(plain, mapRowsRecord{plain[1].Direct, plain[2].Tables, plain[3].Grouped, 6})
	runRowDiff(t, "tables", plain)
}

func runRowDiff[T any](t *testing.T, group string, records []T) {
	encode := func(v *T) []byte {
		b, err := other.Append(nil, v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// All nested maps have at most one key, so every input is deterministic.
	wires := make([][]byte, len(records))
	for i := range records {
		wires[i] = encode(&records[i])
	}
	for _, reuse := range []bool{false, true} {
		hash := sha256.New()
		traces, success := 0, 0
		d := frugal.NewReusableDecoder()
		var out T
		var zero T
		for warm, pre := range wires {
			if !reuse && warm != 0 {
				continue
			}
			for target, wire := range wires {
				check := func(mode string, i int, data []byte) {
					var n int
					var err error
					if reuse {
						d.Reset()
						out = zero
						if n, err = d.DecodeObject(pre, &out); n != len(pre) || err != nil {
							t.Fatal(warm, n, err)
						}
						n, err = d.DecodeObject(data, &out)
					} else {
						out = zero
						n, err = frugal.DecodeObject(data, &out)
					}
					if n < 0 || n > len(data) {
						t.Fatal(warm, target, i, n, len(data))
					}
					traces++
					if err == nil {
						success++
					}
					dump, e := json.Marshal(out)
					if e != nil {
						t.Fatal(e)
					}
					line := fmt.Sprintf("%v %d %d %s %d %d %v %s", reuse, warm, target, group+"/"+mode, i, n, err, dump)
					fmt.Fprintln(hash, line)
					if testing.Verbose() {
						fmt.Println("OUT", line)
					}
					if reuse {
						n, e = d.DecodeObject(wires[0], &out)
						if e != nil || n != len(wires[0]) || !reflect.DeepEqual(out, records[0]) {
							t.Fatal("recovery", warm, target, mode, i, n, e)
						}
					}
				}
				for cut := 0; cut <= len(wire); cut++ {
					check("cut", cut, wire[:cut])
				}
				for i := 3; i < len(wire)-3; i++ {
					if binary.BigEndian.Uint32(wire[i:]) > 15 {
						continue
					}
					b := bytes.Clone(wire)
					binary.BigEndian.PutUint32(b[i:], 0xffffffff)
					check("large", i, b)
				}
			}
			runtime.GC()
		}
		fmt.Printf("ROWS %s reuse=%t count=%d success=%d sha=%x\n", group, reuse, traces, success, hash.Sum(nil))
	}
}
