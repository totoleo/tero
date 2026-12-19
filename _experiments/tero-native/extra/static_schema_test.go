package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/cloudwego/frugal/internal/defs"
)

// Export the resolved Go types, not instance data. The experiment is limited
// to acyclic schemas with standard primitive/struct/list/map fields. Reject
// the entire root when any child would need other semantics.
type emitType struct {
	Tag        int
	Name       string      `json:",omitempty"`
	Key, Value *emitType   `json:",omitempty"`
	Pointer    bool        `json:",omitempty"`
	Fields     []emitField `json:",omitempty"`
}
type emitField struct {
	Name              string
	Id                uint16
	OmitNil, OmitZero bool
	Type              *emitType
}

func staticStruct(v reflect.Type, path map[reflect.Type]bool) *emitType {
	if v.Kind() != reflect.Struct || v.Name() == "" || v.PkgPath() != reflect.TypeOf(simGroups{}).PkgPath() ||
		path[v] || v.NumField() > 32 || len(path) > 10 {
		return nil
	}
	path[v] = true
	defer delete(path, v)
	fields, err := defs.ResolveFields(v)
	if err != nil {
		return nil
	}
	info := &emitType{Tag: int(defs.T_struct), Name: v.Name()}
	for _, f := range fields {
		name := ""
		for i := 0; i < v.NumField(); i++ {
			slot := v.Field(i)
			if int(slot.Offset) == f.F && slot.Type == f.Type.S && slot.IsExported() && !slot.Anonymous {
				if name != "" {
					return nil
				}
				name = slot.Name
			}
		}
		if name == "" || f.Opts != 0 || f.Default.IsValid() && !f.Default.IsZero() {
			return nil
		}
		item := staticDesc(f.Type, path)
		if item == nil {
			return nil
		}
		part := emitField{Name: name, Type: item, Id: f.ID}
		if f.Spec == defs.Optional {
			switch f.Type.T {
			case defs.T_pointer, defs.T_map, defs.T_list:
				part.OmitNil = true
			case defs.T_struct:
			default:
				part.OmitZero = f.Default.IsValid()
			}
		}
		info.Fields = append(info.Fields, part)
	}
	return info
}
func staticDesc(t *defs.Type, path map[reflect.Type]bool) *emitType {
	x := &emitType{Tag: int(t.Tag())}
	switch t.T {
	case defs.T_bool, defs.T_i8, defs.T_i16, defs.T_i32, defs.T_i64, defs.T_enum, defs.T_double:
	case defs.T_string:
		if t.S != reflect.TypeOf("") {
			return nil
		}
	case defs.T_struct:
		return staticStruct(t.S, path)
	case defs.T_pointer:
		x = staticDesc(t.V, path)
		if x == nil || x.Pointer {
			return nil
		}
		x.Pointer = true
	case defs.T_list:
		x.Value = staticDesc(t.V, path)
		if x.Value == nil {
			return nil
		}
	case defs.T_map:
		x.Key = staticDesc(t.K, path)
		x.Value = staticDesc(t.V, path)
		if x.Key == nil || x.Value == nil || x.Key.Pointer || x.Key.Tag == 12 {
			return nil
		}
	default:
		return nil
	}
	return x
}
func TestExportSchema(t *testing.T) {
	roots := map[string]*emitType{}
	for name, newValue := range simFactories() {
		roots[name] = staticStruct(reflect.TypeOf(newValue()).Elem(), map[reflect.Type]bool{})
	}
	raw, err := json.MarshalIndent(roots, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("TERO_SCHEMA"), append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("SCHEMAS %d\n", len(roots))
}
