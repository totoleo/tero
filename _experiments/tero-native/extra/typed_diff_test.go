package tests

import (
	"bytes"
	"github.com/cloudwego/frugal"
	other "github.com/cloudwego/frugal/internal/reflect"
	"math"
	"reflect"
	"runtime"
	"testing"
)

type typedRowValue struct {
	A     int64  `frugal:"1,default,i64"`
	Label string `frugal:"257,default,string"`
	B     int64  `frugal:"513,default,i64"`
}
type typedRowShape struct {
	Rows map[int32][]*typedRowValue `frugal:"1,optional,map<i32:list<typedRowValue>>"`
	End  int32                      `frugal:"3,required,i32"`
}
type typedRowSparse struct {
	A       int64  `frugal:"1,default,i64"`
	Label   string `frugal:"257,default,string"`
	B       int64  `frugal:"513,default,i64"`
	Tracked string
}
type typedHiddenShape struct {
	Rows map[int32][]*typedRowSparse `frugal:"1,optional,map<i32:list<typedRowSparse>>"`
	End  int32                       `frugal:"3,required,i32"`
}

func TestTypedRowDiff(t *testing.T) {
	records := []typedRowShape{
		{End: 1},
		{Rows: map[int32][]*typedRowValue{}, End: 2},
		{Rows: map[int32][]*typedRowValue{-1: {}}, End: 3},
		{Rows: map[int32][]*typedRowValue{1: {{1, "one", -1}}}, End: 4},
		{Rows: map[int32][]*typedRowValue{1: {{-2, "", -2}, {3, "three", 3}}}, End: 5},
		{Rows: map[int32][]*typedRowValue{1: {{math.MinInt64, "a", 1}, {4, "\x00\xff", math.MaxInt64}, {5, "123", 6}}}, End: 6},
	}
	runRowDiff(t, "rows", records)
	raw := func(v any) []byte {
		wire, err := other.Append(nil, v)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}
	d := frugal.NewReusableDecoder()
	src := typedRowShape{Rows: map[int32][]*typedRowValue{-1: {{2, "abc", 9}, {3, "b", 8}}, 7: {{4, "ccc", 7}, {5, "def", 6}}, 12: {{-10, "zzz", 22}}}, End: 9}
	wire := raw(&src)
	for i := 0; i < 128; i++ {
		old := &typedRowValue{55, "old", 66}
		untouched := &typedRowValue{1, "kept", 2}
		slots := []*typedRowValue{old, nil, old, old, old, untouched}
		out := typedRowShape{Rows: map[int32][]*typedRowValue{1: slots[:2], 2: slots[1:4], 3: slots[3:5]}, End: 55}
		tmp := bytes.Clone(wire)
		n, err := d.DecodeObject(tmp, &out)
		if err != nil || n != len(tmp) {
			t.Fatal("alias", n, err)
		}
		for j := range tmp {
			tmp[j] = 0
		}
		if i%9 == 2 {
			runtime.GC()
		}
		if slots[5] != untouched || *untouched != (typedRowValue{1, "kept", 2}) || !reflect.DeepEqual(out, src) {
			t.Fatal("alias or tail", i, out)
		}
		out.Rows[-1][0].Label = "changed"
		out.Rows[7][1] = nil
		if out.Rows[-1][1].Label != "b" || out.Rows[7][0].Label != "ccc" || out.Rows[12][0].Label != "zzz" {
			t.Fatal("aliased results")
		}
		older := out
		var hidden typedHiddenShape
		hidden.Rows = map[int32][]*typedRowSparse{1: {{4, "stale", 7, "private"}}}
		n, err = d.DecodeObject(raw(&records[3]), &hidden)
		if err != nil || hidden.Rows[1][0].Tracked != "" || hidden.Rows[1][0].A != 1 {
			t.Fatal("nonwire fields were not reset", err)
		}
		if older.Rows[-1][0].A != 2 {
			t.Fatal("cross-destination reuse")
		}
		d.Reset()
	}
}
