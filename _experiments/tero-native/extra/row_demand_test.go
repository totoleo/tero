//go:build (amd64 || arm64) && !race

package codec

import (
	"bytes"
	"github.com/stretchr/testify/require"
	"reflect"
	"runtime"
	"testing"
)

type requestLists struct {
	Rows [][][]map[string]string `frugal:"1,default,list<list<list<map<string:string>>>>"`
}

type requestInit rowReuseMaps

func (*requestInit) InitDefault() {}

func TestReuseDemand(t *testing.T) {
	sources := []any{
		&rowReuseMaps{Tables: map[int32][]map[string]string{8: {{"x": "a"}}, 9: {{"x": "b"}}}},
		&requestLists{Rows: [][][]map[string]string{{{{"x": "a"}}, {{"x": "b"}}}}},
		&leafI32Group{Rows: map[int32][]*leafRow{-1: {{ID: 101}}, 9: {{ID: 102}}}},
		&leafI64Group{Rows: map[int64][]*leafRow{-1: {{ID: 101}}, 9: {{ID: 102}}}},
		&leafTextGroup{Rows: map[string][]*leafRow{"l": {{ID: 101}}, "r": {{ID: 102}}}},
	}
	before := []byte{8, 117, 48, 0, 0, 0, 9}
	for _, x := range sources {
		typ := reflect.TypeOf(x).Elem()
		dst := reflect.New(typ).Interface()
		plain := rowWire(t, x)
		d := NewReusableDecoder()
		wire := append(bytes.Clone(before), plain...)
		twice := append(bytes.Clone(wire[:len(wire)-1]), wire...)
		w := append(bytes.Clone(wire), make([]byte, 1<<17)...)
		for i := 0; i < len(wire); i++ {
			for _, good := range [][]byte{twice, w} {
				n, err := d.DecodeObject(good, dst)
				require.NoError(t, err)
				if len(good) > len(twice) {
					require.Equal(t, len(wire), n)
				} else {
					require.Equal(t, len(twice), n)
				}
				require.Equal(t, x, dst)
				require.Zero(t, d.stash.pending)
			}
			_, err := d.DecodeObject(wire[:i], dst)
			require.Error(t, err)
			require.Zero(t, d.stash.pending)
		}
		_, err := d.DecodeObject(w, dst)
		require.NoError(t, err)
		_, err = d.DecodeObject(append(bytes.Clone(before), 0), dst)
		require.NoError(t, err)
		require.Zero(t, d.stash.pending)
		require.Equal(t, reflect.New(typ).Interface(), dst)
		d.Reset()
		require.Zero(t, d.stash.pending)
	}
	for _, tc := range []struct {
		input    any
		eligible bool
	}{
		{rowReuseMaps{}, true}, {requestLists{}, true}, {leafI64Group{}, true}, {leafTextGroup{}, true},
		{requestInit{}, false}, {rowReuseCase{}, false}, {leafI32Group{}, false},
	} {
		reusePlanMu.Lock()
		plan := buildReusePlanLocked(reflect.TypeOf(tc.input))
		reusePlanMu.Unlock()
		require.Equal(t, tc.eligible, plan.byCount)
	}
}

func TestReuseDemandVisitLimit(t *testing.T) {
	for _, kind := range []string{"map", "list", "leaf"} {
		d := NewReusableDecoder()
		old := make([]map[string]string, 8)
		var rows rowReuseMaps
		rows.Tables = map[int32][]map[string]string{}
		list := requestLists{Rows: [][][]map[string]string{make([][]map[string]string, 8)}}
		leaf := leafTextGroup{Rows: map[string][]*leafRow{}}
		var prev []*leafRow
		for i := range old {
			old[i] = map[string]string{"original": "1"}
			rows.Tables[int32(i)] = []map[string]string{old[i]}
			list.Rows[0][i] = []map[string]string{old[i]}
			child := &leafRow{ID: -100}
			prev = append(prev, child)
			leaf.Rows[string(rune('a'+i))] = []*leafRow{child}
		}
		var src, dst any
		switch kind {
		case "map":
			src = &rowReuseMaps{Tables: map[int32][]map[string]string{7: {{"x": "1"}}, 8: {{"x": "2"}}}}
			dst = &rows
		case "list":
			src = &requestLists{Rows: [][][]map[string]string{{{{"x": "1"}}, {{"x": "2"}}}}}
			dst = &list
		case "leaf":
			src = &leafTextGroup{Rows: map[string][]*leafRow{"j": {{ID: 1}}, "k": {{ID: 2}}}}
			dst = &leaf
		}
		w := append([]byte{8, 117, 48, 0, 0, 0, 9}, rowWire(t, src)...)
		n, err := d.DecodeObject(w, dst)
		require.NoError(t, err)
		runtime.GC()
		require.Equal(t, len(w), n)
		require.Equal(t, src, dst)
		changed := 0
		for i, m := range old {
			if m["original"] == "" || prev[i].ID != -100 {
				changed++
			}
		}
		require.Equal(t, 2, changed, kind)
		require.Zero(t, d.stash.pending)
	}
}

func TestReuseDemandOverlap(t *testing.T) {
	d := NewReusableDecoder()
	x := &requestLists{Rows: [][][]map[string]string{{{{"p": "1"}}, {{"p": "2"}}}}}
	w := rowWire(t, x)
	for i := 0; i < 80; i++ {
		shared := map[string]string{"stale": "x"}
		a := []map[string]string{shared, shared, {"private": "do not touch"}}
		b := [][]map[string]string{a[:1], a[1:2]}
		if i%2 != 0 {
			b[1] = a[:1]
		}
		dst := requestLists{Rows: [][][]map[string]string{b}}
		_, err := d.DecodeObject(w, &dst)
		require.NoError(t, err)
		require.Equal(t, x, &dst)
		dst.Rows[0][0][0]["p"] = "changed"
		require.Equal(t, "2", dst.Rows[0][1][0]["p"])
		require.Equal(t, "do not touch", a[2]["private"])
		require.Zero(t, d.stash.pending)
	}
}
