/*
 * Copyright 2024 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package reflect

import (
	"errors"
	"reflect"
	"sync"
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
)

var (
	sdsmu sync.Mutex
	sds   = newMapStructDesc()
)

func getOrcreateStructDesc(rv reflect.Value) (*structDesc, error) {
	sd := sds.Get(rvTypePtr(rv))
	if sd != nil {
		return sd, nil
	}
	return createStructDesc(rv)
}

func getStructDesc(rv reflect.Value) *structDesc {
	return sds.Get(rvTypePtr(rv))
}

var errType = errors.New("not pointer to struct")

func createStructDesc(rv reflect.Value) (*structDesc, error) {
	rt := rv.Type()
	if rt.Kind() != reflect.Struct {
		if rt.Kind() != reflect.Pointer {
			return nil, errType
		}
		rt = rt.Elem()
		if rt.Kind() != reflect.Struct {
			return nil, errType
		}
	}
	abiType := rtTypePtr(rt)
	sdsmu.Lock()
	defer sdsmu.Unlock()
	if sd := sds.Get(abiType); sd != nil {
		// A value may have been encountered first. Publish the pointer
		// alias once so later pointer calls stay on the read path.
		if rv.Kind() == reflect.Pointer {
			sds.Set(rvTypePtr(rv), sd)
		}
		return sd, nil
	}
	b := descBuild{nodes: make(map[reflect.Type]*pendingDesc)}
	defer b.release()
	sd, err := b.visit(rt)
	if err != nil {
		return nil, err
	}
	// Publish links only after the entire recursive graph has succeeded.
	// Other builders may have completed a shared subgraph while we ran
	// an initializer. Never rewrite links visible to an existing reader.
	for _, link := range b.links {
		if link.t.Sd == nil {
			link.t.Sd = link.sd
		}
	}
	for t, node := range b.nodes {
		prefetchStructDescCache[t] = node.sd
	}
	sds.Set(abiType, sd)
	if rv.Kind() == reflect.Pointer {
		sds.Set(rvTypePtr(rv), sd) // *struct and struct share the same structDesc
	}
	return sd, nil
}

var (
	prefetchStructDescCache = map[reflect.Type]*structDesc{}
	pendingDescs            = map[reflect.Type]*pendingDesc{}
	descLocks               defs.BuildLocks[reflect.Type]
)

// The descriptor exists before all its edges do. It can be shared by
// concurrent builders, but only a complete graph can enter the read cache.
type pendingDesc struct {
	sd    *structDesc
	users int
}

type descBuild struct {
	nodes map[reflect.Type]*pendingDesc
	links []structLink
}

type structLink struct {
	t  *tType
	sd *structDesc
}

// All graph operations hold sdsmu except while resolving a new type.
// Each node has a single builder, and no per-type lock spans a graph edge.
func (b *descBuild) release() {
	for t, node := range b.nodes {
		node.users--
		if node.users == 0 {
			delete(pendingDescs, t)
		}
	}
}

// prepareDesc releases sdsmu before waiting for the same type or invoking
// InitDefault. The caller always gets sdsmu back, even on panic.
func prepareDesc(t reflect.Type) error {
	rt := t
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return errType
	}
	// A root T and an embedded *T use different descriptor keys but
	// invoke the same initializer. Serialize that callback by struct type.
	sdsmu.Unlock()
	descLocks.Lock(rt)
	sdsmu.Lock()
	defer descLocks.Unlock(rt)
	if prefetchStructDescCache[t] != nil || pendingDescs[t] != nil {
		return nil
	}
	ff, err := func() ([]defs.Field, error) {
		sdsmu.Unlock()
		defer sdsmu.Lock()
		return defs.DoResolveFields(rt)
	}()
	if err != nil {
		return err
	}
	pendingDescs[t] = &pendingDesc{sd: newStructDesc(rt, ff)}
	return nil
}

func (b *descBuild) visit(t reflect.Type) (*structDesc, error) {
	if sd := prefetchStructDescCache[t]; sd != nil {
		return sd, nil
	}
	if node := b.nodes[t]; node != nil {
		return node.sd, nil
	}
	if pendingDescs[t] == nil {
		if err := prepareDesc(t); err != nil {
			return nil, err
		}
		if sd := prefetchStructDescCache[t]; sd != nil {
			return sd, nil
		}
	}
	node := pendingDescs[t]
	node.users++
	b.nodes[t] = node
	for _, f := range node.sd.fields {
		if err := b.fetch(f.Type); err != nil {
			return nil, err
		}
	}
	return node.sd, nil
}

func (b *descBuild) fetch(t *tType) error {
	if t.T == tMAP {
		if err := b.fetch(t.K); err != nil {
			return err
		}
		return b.fetch(t.V)
	}
	if t.T == tLIST || t.T == tSET {
		return b.fetch(t.V)
	}
	if t.T != tSTRUCT || t.Sd != nil {
		return nil
	}
	sd, err := b.visit(t.RT)
	if err != nil {
		return err
	}
	b.links = append(b.links, structLink{t, sd})
	return nil
}

type iInitDefault interface {
	InitDefault()
}

type structDesc struct {
	appendPlan *defs.AppendPlan
	rt         reflect.Type // always Kind() == reflect.Struct

	// tmp var for direct type, need to copy to heap before using unsafe.Pointer
	rvPool sync.Pool

	maxID    uint16 // protect fieldIdx
	fieldIdx []int  // directly maps field id to Field for performance
	fields   []*tField

	hasInitFunc bool         // true if reflect.Type implements iInitDefault
	initFunc    iInitDefault // need to change the data pointer when calling

	hasUnknownFields    bool // for the _unknownFields feature
	unknownFieldsOffset uintptr

	fixedLenFieldSize int   // sum of f.EncodedSize() > 0
	varLenFields      []int // maps to fields. list of fields that f.EncodedSize() <= 0
	requiredFieldIDs  []uint16
}

func newStructDesc(t reflect.Type, ff []defs.Field) *structDesc {
	d := &structDesc{rt: t, appendPlan: defs.PlanAppend(t)}
	d.rvPool = sync.Pool{
		New: func() interface{} {
			rv := reflect.New(t)
			return &rv
		},
	}
	d.fromDefsFields(ff)

	eface := reflect.New(t).Interface()
	d.initFunc, d.hasInitFunc = eface.(iInitDefault)

	d.unknownFieldsOffset, d.hasUnknownFields = unknownFieldsOffset(t)
	return d
}

// unknownFieldsOffset returns the byte offset of _unknownFields in t.
// For embedded structs, it adds each struct offset and ignores pointer embeds.
func unknownFieldsOffset(t reflect.Type) (uintptr, bool) {
	f, ok := t.FieldByName("_unknownFields")
	if !ok || f.Type.Kind() != reflect.Slice || f.Type.Elem().Kind() != reflect.Uint8 {
		return 0, false
	}
	off := f.Offset
	for _, i := range f.Index[:len(f.Index)-1] {
		ef := t.Field(i)
		if ef.Type.Kind() != reflect.Struct {
			return 0, false
		}
		off += ef.Offset
		t = ef.Type
	}
	return off, true
}

func (d *structDesc) Name() string {
	return d.rt.String()
}

func (d *structDesc) GetField(fid uint16) *tField {
	if fid > d.maxID {
		return nil
	}
	i := d.fieldIdx[fid]
	if i < 0 {
		return nil
	}
	return d.fields[i]
}

func (d *structDesc) fromDefsFields(ff []defs.Field) {
	maxFieldID := uint16(0)
	for _, f := range ff {
		if f.ID > maxFieldID {
			maxFieldID = f.ID
		}
	}
	d.maxID = maxFieldID
	d.fieldIdx = make([]int, int(maxFieldID)+1)
	for i := range d.fieldIdx {
		d.fieldIdx[i] = -1
	}
	fields := make([]tField, len(ff))
	d.fields = make([]*tField, len(ff))
	for i, f := range ff {
		d.fields[i] = &fields[i]
		d.fields[i].fromDefsField(f)
		d.fieldIdx[f.ID] = i
	}
	d.varLenFields = make([]int, 0, len(ff))
	d.requiredFieldIDs = make([]uint16, 0, len(ff))
	for i, f := range d.fields {
		if n := f.EncodedSize(); n > 0 {
			d.fixedLenFieldSize += n
		} else {
			d.varLenFields = append(d.varLenFields, i)
		}
		if f.Spec == defs.Required {
			d.requiredFieldIDs = append(d.requiredFieldIDs, f.ID)
		}
	}
}

type tField struct {
	ID     uint16
	Offset uintptr
	Type   *tType

	Spec    defs.Requiredness
	Default unsafe.Pointer

	NoCopy             bool
	CanSkipEncodeIfNil bool
	CanSkipIfDefault   bool
}

var containerTypes = [256]bool{
	tMAP:  true,
	tLIST: true,
	tSET:  true,
}

// typeToSize maps wire types to their fixed byte sizes.
// Do not add internal types like tENUM, because skipValue indexes it with wire types.
var typeToSize = [256]int8{
	tBOOL:   1,
	tBYTE:   1,
	tDOUBLE: 8,
	tI16:    2,
	tI32:    4,
	tI64:    8,
}

// EncodedSize returns encoded size of the field, -1 if can not be determined.
func (f *tField) EncodedSize() int {
	if f.Type.IsPointer { // may be nil, then skip encoding
		return -1
	}
	if f.Spec == defs.Optional {
		return -1 // may have default value, then skip encoding
	}
	if f.Type.FixedSize > 0 {
		return fieldHeaderLen + f.Type.FixedSize // type + id + len
	}
	return -1
}

func (f *tField) fromDefsField(x defs.Field) {
	f.ID = x.ID
	f.Offset = uintptr(x.F)
	f.Type = newTType(x.Type)
	f.Spec = x.Spec

	t := f.Type

	f.NoCopy = (x.Opts & defs.NoCopy) != 0
	if f.NoCopy && f.Type.WT != tSTRING {
		// never goes here, defs will check the tag
		panic("[BUG] nocopy on non-STRING type")
	}
	// for map or slice, t.IsPointer() is false,
	// but we can consider the types as pointer as per lang spec
	// for defs.T_binary, actually it's []byte, like tLIST
	f.CanSkipEncodeIfNil = f.Spec == defs.Optional &&
		(t.Tag == defs.T_pointer || t.Tag == defs.T_binary || containerTypes[t.T])

	// for SkipEncodeDefault
	v := x.Default
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if !v.IsValid() {
		return
	}
	f.Default = unsafe.Pointer(v.UnsafeAddr())
	f.CanSkipIfDefault = (f.Spec == defs.Optional) &&
		t.Tag != defs.T_pointer && // normally if fields with default values, it's non-pointer
		f.Default != nil // the field must have default value
}
