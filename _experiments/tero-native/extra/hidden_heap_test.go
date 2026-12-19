package tests

import (
	"fmt"
	"github.com/cloudwego/frugal"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

type hiddenLeaf struct {
	ID   int64  `frugal:"1,default,i64"`
	Text string `frugal:"2,default,string"`
}

type hiddenLeafBox struct {
	Groups map[int32][]*hiddenLeaf `frugal:"1,default,map<i32:list<hiddenLeaf>>"`
}
type hiddenMapBox struct {
	Groups map[int32][]map[string]string `frugal:"1,default,map<i32:list<map<string:string>>>"`
}
type hiddenNest struct {
	Rows [][]map[string]string `frugal:"1,default,list<list<map<string:string>>>"`
}
type hiddenState struct {
	d    *frugal.ReusableDecoder
	leaf hiddenLeafBox
	maps hiddenMapBox
	nest hiddenNest
}

//go:noinline
func injectHidden(s *hiddenState, which string) {
	const width = 8192
	large := strings.Repeat("h", 64<<10)
	switch which {
	case "leaf-crop":
		items := make([]*hiddenLeaf, width)
		items[0] = &hiddenLeaf{1, "a"}
		items[width-1] = &hiddenLeaf{-1, large}
		s.leaf.Groups[7] = items[:1:1]
	case "leaf-interior":
		items := make([]hiddenLeaf, width)
		items[width-1] = hiddenLeaf{-1, large}
		s.leaf.Groups[7] = []*hiddenLeaf{&items[width/2]}
	case "map-crop", "nested-crop":
		items := make([]map[string]string, width)
		items[0] = map[string]string{"a": "b"}
		items[width-1] = map[string]string{"x": large}
		if which == "map-crop" {
			s.maps.Groups[7] = items[:1:1]
		} else {
			s.nest.Rows[0] = items[:1:1]
		}
	case "nested-outer":
		items := make([][]map[string]string, width)
		items[0] = []map[string]string{{"a": "b"}}
		items[width-1] = []map[string]string{{"x": large}}
		s.nest.Rows = items[:1:1]
	case "control":
		s.leaf.Groups[7] = []*hiddenLeaf{{1, large}}
	}
}

func TestHiddenRetention(t *testing.T) {
	const count = 32
	encode := func(obj any) []byte {
		b, err := frugal.AppendObject(nil, obj)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	leaf := encode(&hiddenLeafBox{Groups: map[int32][]*hiddenLeaf{7: {{123, "small"}}}})
	tabs := encode(&hiddenMapBox{Groups: map[int32][]map[string]string{7: {{"a": "b", "c": "d"}}}})
	nested := encode(&hiddenNest{Rows: [][]map[string]string{{{"a": "b", "c": "d"}}}})
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var st runtime.MemStats
		runtime.ReadMemStats(&st)
		return st.HeapAlloc
	}
	for _, mode := range []string{"control", "leaf-crop", "leaf-interior", "map-crop", "nested-crop", "nested-outer"} {
		var states [count]hiddenState
		for j := range states {
			states[j].d = frugal.NewReusableDecoder()
		}
		read := func(steps int) {
			for i := 0; i < steps; i++ {
				for j := range states {
					s := &states[j]
					var err error
					var n int
					switch mode {
					case "nested-crop", "nested-outer":
						n, err = s.d.DecodeObject(nested, &s.nest)
						if err != nil || n != len(nested) || s.nest.Rows[0][0]["a"] != "b" || len(s.nest.Rows[0][0]) != 2 {
							t.Fatal(mode, err)
						}
					case "map-crop":
						n, err = s.d.DecodeObject(tabs, &s.maps)
						if err != nil || n != len(tabs) || s.maps.Groups[7][0]["c"] != "d" || len(s.maps.Groups[7][0]) != 2 {
							t.Fatal(mode, err)
						}
					default:
						n, err = s.d.DecodeObject(leaf, &s.leaf)
						if err != nil || n != len(leaf) || *s.leaf.Groups[7][0] != (hiddenLeaf{123, "small"}) {
							t.Fatal(mode, err)
						}
					}
				}
			}
		}
		read(4)
		base := heap()
		for i := range states {
			injectHidden(&states[i], mode)
		}
		read(1)
		early := heap()
		read(67)
		middle := heap()
		read(956)
		late := heap()
		runtime.KeepAlive(&states)
		for j := range states {
			states[j] = hiddenState{}
		}
		end := heap()
		fmt.Printf("HIDDEN,%s,%d,%d,%d,%d,%d,%d\n", mode, count, base, early, middle, late, end)
	}
}

// Alternate the same decoder among independent destinations. The only
// state observed from expired values is map identity. Read the decoded
// fields exclusively before the next call.
func TestRenewalCadence(t *testing.T) {
	wire, err := frugal.AppendObject(nil, &hiddenMapBox{Groups: map[int32][]map[string]string{7: {{"x": "a", "y": "b"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1, 2, 8, 64, 65, 67, 128, 131} {
		targets := make([]hiddenMapBox, width)
		old := make([]map[string]string, width)
		d := frugal.NewReusableDecoder()
		for i := range targets {
			old[i] = make(map[string]string, 512)
			old[i]["x"] = "z"
			targets[i].Groups = map[int32][]map[string]string{7: {old[i]}}
		}
		// Four full renewal periods, separately for each destination.
		for j := 0; j < 4*67; j++ {
			for i := range targets {
				n, err := d.DecodeObject(wire, &targets[i])
				if err != nil || n != len(wire) || targets[i].Groups[7][0]["y"] != "b" {
					t.Fatal(width, j, err)
				}
			}
		}
		kept := 0
		for i := range targets {
			// Compare map identity only after all decodes. This avoids
			// observing a string invalidated by a subsequent operation.
			current := targets[i].Groups[7][0]
			if reflect.ValueOf(old[i]).Pointer() == reflect.ValueOf(current).Pointer() {
				kept++
			}
		}
		fmt.Printf("CADENCE,%d,%d\n", width, kept)
		runtime.KeepAlive(old)
	}
}
