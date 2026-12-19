package tests

import (
	"bytes"
	"fmt"
	"github.com/cloudwego/frugal"
	"github.com/cloudwego/gopkg/protocol/thrift"
	"reflect"
	"testing"
)

func removeViewField(w []byte, id uint16) []byte {
	for i := 0; i < len(w)-2; {
		end, e := thrift.Binary.Skip(w[i+3:], thrift.TType(w[i]))
		if e != nil {
			panic(e)
		}
		next := i + 3 + end
		if int(w[i+1])<<8|int(w[i+2]) == int(id) {
			return append(bytes.Clone(w[:i]), w[next:]...)
		}
		i = next
	}
	panic("field not found")
}

func TestSchemaViews(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Batch = 32
	digest := 0
	for _, prefix := range []string{"GroupsWide", "TenFront", "OneI32Wide", "Plan10"} {
		var original *simTrace
		for _, view := range []string{"Solo", "Scalar", "Init", "Rpc"} {
			tr, err := simGenerate(cfg, prefix+view, 1543)
			if err != nil {
				t.Fatal(err)
			}
			if err = tr.validate(); err != nil {
				t.Fatal(prefix, view, err)
			}
			if original == nil {
				original = tr
			}
			calls := 0
			dec := frugal.NewReusableDecoder()
			for i, f := range tr.frames {
				if !bytes.Equal(f.wire, original.frames[i].wire) {
					t.Fatal(prefix, view, i)
				}
				switch f.kind {
				case "GroupedMaps", "TenLists", "ShortI32":
				default:
					continue
				}
				delta := map[string]int{"Solo": 0, "Scalar": 28, "Init": 28, "Rpc": 125}[view]
				if n := f.size - original.frames[i].size; n != delta {
					t.Fatalf("%s sizes %d, want %d", view, n, delta)
				}
				v := f.newV()
				n, e := dec.DecodeObject(f.wire, v)
				if n != len(f.wire) || e != nil || !reflect.DeepEqual(v, f.value) {
					t.Fatal(i, n, e)
				}
				without := removeViewField(f.wire, 2)
				_, e = dec.DecodeObject(without, v)
				if (e == nil) != (view == "Solo") {
					t.Fatal(prefix, view, i, "required", e)
				}
				missing := removeViewField(f.wire, 3)
				if n, e = dec.DecodeObject(missing, v); e != nil || n != len(missing) {
					t.Fatal(prefix, view, i, e)
				}
				if view != "Solo" {
					expected := ""
					if view != "Scalar" {
						expected = "unset"
					}
					if got := reflect.ValueOf(v).Elem().FieldByName("Label").String(); got != expected {
						t.Fatal("default", got, expected)
					}
				}
				if _, e := dec.DecodeObject(f.wire[:len(f.wire)-1], v); e == nil {
					t.Fatal("missing STOP")
				}
				extra := append(bytes.Clone(f.wire), f.wire...)
				if end, e := dec.DecodeObject(extra, v); end != len(f.wire) || e != nil || !reflect.DeepEqual(f.value, v) {
					t.Fatal(i, end, e)
				}
				calls++
			}
			if calls == 0 {
				t.Fatal("no rows")
			}
			digest += calls
			fmt.Println("VIEW", prefix, view, calls, tr.digest)
		}
	}
	fmt.Println("VERIFIED", digest)
}
