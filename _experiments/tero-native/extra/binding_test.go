package tests

import (
	"fmt"
	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

// Can the first child keep an unrelated replacement alive? The returned
// reference is exactly what a caller may decide to retain after processing.
func keepOneChild(w []byte, action string) any {
	var dst simShort
	if n, err := frugal.DecodeObject(w, &dst); err != nil || n != len(w) {
		panic("bad decode")
	}
	list := dst.Rows[7]
	first := list[0]
	if first.ID != 42 || list[1].ID != 43 || list[2].ID != 44 || first.Name != "first" {
		panic("bad list")
	}
	switch action {
	case "replace":
		list[1] = &ArchMapVal{ID: 22, Name: strings.Repeat("a", 64<<10)}
		return first
	case "clear":
		for i := range list {
			list[i] = nil
		}
		return list
	case "first":
		return first
	case "all":
		return &dst
	case "drop":
		return nil
	}
	panic("case")
}

func TestBinding(t *testing.T) {
	const size = 384
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	mem := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	for _, n := range []int{12, 65536} {
		obj := &simShort{Rows: map[int32][]*ArchMapVal{7: {{ID: 42, Name: "first"}, {ID: 43, Name: strings.Repeat("b", n)}, {ID: 44, Name: "third"}}}}
		w, err := freflect.Append(nil, obj)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"drop", "first", "all", "clear", "replace"} {
			keep := make([]any, size)
			for k := 0; k < 4; k++ {
				keepOneChild(w, action)
			}
			before := mem()
			for i := range keep {
				keep[i] = keepOneChild(w, action)
			}
			after := mem()
			fmt.Printf("BIND,%d,%s,%.4f\n", n, action, float64(int64(after)-int64(before))/size)
			runtime.KeepAlive(keep)
		}
	}
}
