/*
 * Copyright 2026 CloudWeGo Authors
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

package tests

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand"
	"os"
	"sort"
	"strings"

	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/cloudwego/gopkg/protocol/thrift"
)

//go:embed synthetic_mix.json
var simDefault []byte

type simWeights map[string]int
type simProfile struct {
	Geometry    string     `json:"geometry,omitempty"`
	SpreadAttrs bool       `json:"spread_attrs,omitempty"`
	Weights     simWeights `json:"weights"`
	Burst       int        `json:"burst"`
	Evolve      int        `json:"evolve"`
	Keys        string     `json:"keys"`
}
type simConfig struct {
	Batch    int                   `json:"batch"`
	Services map[string]simWeights `json:"services"`
	Profiles map[string]simProfile `json:"profiles"`
}
type simShort struct {
	Rows map[int32][]*ArchMapVal `frugal:"1,default,map<i32:list<ArchMapVal>>"`
}
type simGroups struct {
	Rows map[int32][]map[string]string `frugal:"1,default,map<i32:list<map<string:string>>>"`
}
type simDeep struct {
	Rows [][][][][][][][][][]map[string]string `frugal:"1,default,list<list<list<list<list<list<list<list<list<list<map<string:string>>>>>>>>>>>"`
}

type simFactory func() any
type simFrame struct {
	kind    string
	service string
	variant string
	newV    simFactory
	value   any
	wire    []byte
	size    int
	edited  int
	evolved bool
}
type simTrace struct {
	frames []simFrame
	max    int
	digest string
}

func simFactories() map[string]simFactory {
	out := map[string]simFactory{
		"ShortI32":    func() any { return new(simShort) },
		"GroupedMaps": func() any { return new(simGroups) },
		"TenLists":    func() any { return new(simDeep) },
	}
	for _, c := range allArchetypeCases() {
		out[c.name] = c.newV
	}
	return out
}

func simConfigFrom(src []byte) (simConfig, error) {
	var c simConfig
	dec := json.NewDecoder(bytes.NewReader(src))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return c, fmt.Errorf("trailing data in workload file")
	}
	if c.Batch < 1 || c.Batch > 20000 || len(c.Profiles) == 0 {
		return c, fmt.Errorf("need profiles and batch in [1,20000]")
	}
	names := simFactories()
	for name, m := range c.Services {
		if name == "" || len(m) == 0 {
			return c, fmt.Errorf("empty service %q", name)
		}
		for kind, n := range m {
			if names[kind] == nil || n < 1 || n > 1000000 {
				return c, fmt.Errorf("%s: invalid weight %s=%d", name, kind, n)
			}
		}
	}
	for key, p := range c.Profiles {
		if key == "" || len(p.Weights) == 0 || p.Burst < 0 || p.Burst > c.Batch || p.Evolve < 0 || p.Evolve > 100 {
			return c, fmt.Errorf("invalid profile %q", key)
		}
		switch p.Geometry {
		case "", "fixed", "even", "varied", "wide", "skew":
		default:
			return c, fmt.Errorf("%s: invalid geometry %q", key, p.Geometry)
		}
		switch p.Keys {
		case "", "mixed", "stable", "alternate", "phase", "churn":
		default:
			return c, fmt.Errorf("%s: invalid keys %q", key, p.Keys)
		}
		for name, n := range p.Weights {
			if len(c.Services[name]) == 0 || n < 1 || n > 1000000 {
				return c, fmt.Errorf("%s: invalid weight %s=%d", key, name, n)
			}
		}
	}
	return c, nil
}

func simLoad() (simConfig, error) {
	b := simDefault
	if path := os.Getenv("TERO_MIX_CONFIG"); path != "" {
		var err error
		if b, err = os.ReadFile(path); err != nil {
			return simConfig{}, err
		}
	}
	return simConfigFrom(b)
}

// Largest remainder apportionment, with name as a deterministic tie breaker.
// Quotas are by message count, never by bytes or observed execution time.
func simQuotas(m simWeights, total int) []string {
	var sum int64
	for _, n := range m {
		sum += int64(n)
	}
	keys := make([]string, 0, len(m))
	result := make([]string, 0, total)
	for key, n := range m {
		keys = append(keys, key)
		for i := int64(0); i < int64(n)*int64(total)/sum; i++ {
			result = append(result, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := int64(m[keys[i]])*int64(total)%sum, int64(m[keys[j]])*int64(total)%sum
		if a == b {
			return keys[i] < keys[j]
		}
		return a > b
	})
	result = append(result, keys[:total-len(result)]...)
	sort.Strings(result)
	return result
}

func simSeed(seed int64, service, kind string) int64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d/%q/%q", seed, service, kind)
	return int64(h.Sum64())
}

func simText(r *rand.Rand, n int) string {
	const chars = "0123456789abcdefghijklmnopqrstuvwxyz"
	buf := make([]byte, n)
	for i := range buf {
		buf[i] = chars[r.Intn(len(chars))]
	}
	return string(buf)
}
func simWidth(r *rand.Rand, n int) int { return n - n/4 + r.Intn(n/2+1) }
func simKeys(mode string, index int) string {
	if mode != "" && mode != "mixed" {
		return mode
	}
	switch index % 10 {
	case 5, 6:
		return "alternate"
	case 7, 8:
		return "phase"
	case 9:
		return "churn"
	default:
		return "stable"
	}
}
func simAttrs(mode string, i int, token string) map[string]string {
	k := 0
	switch mode {
	case "alternate":
		k = i % 2
	case "phase":
		k = i / 16
	case "churn":
		k = i
	}
	return map[string]string{fmt.Sprintf("k%03d", k): token, "cat": fmt.Sprintf("c%02d", i%11)}
}

// Use different values per frame. The key mode never consumes random numbers:
// changing a prediction scenario preserves string widths and the other fields.
func simObject(kind, mode string, r *rand.Rand) any {
	id := r.Int63()
	token := simText(r, 4+r.Intn(29))
	switch kind {
	case "SmallRPCEnvelope":
		x := makeArchSmallRPCEnvelope()
		x.Payload.ID = id
		x.Payload.Token = token
		x.Base.LogID = simText(r, 24)
		if id%4 == 0 {
			x.Payload.Tag = nil
		}
		if id%3 == 0 {
			x.Base.Extra = nil
		}
		return x
	case "StringHeavyOptional_Dense", "StringHeavyOptional_Sparse":
		x := makeArchStringHeavyOptional(strings.HasSuffix(kind, "_Sparse"))
		*x.S1 = token
		*x.I2 = id
		if id%3 == 0 {
			x.S5 = nil
		}
		if id%5 == 0 {
			x.S2 = archStrPtr(token)
		}
		return x
	case "DeepStructTree":
		x := makeArchDeepStructTree()
		x.ReqID = id
		x.Main.Title = token
		if id%4 == 0 {
			x.Alt = nil
		}
		return x
	case "ListOfPtrStructs_8", "ListOfPtrStructs_64":
		n := 8
		if kind == "ListOfPtrStructs_64" {
			n = 64
		}
		x := makeArchListOfPtrStructs(simWidth(r, n))
		x.Base.LogID = token
		for i, row := range x.Items {
			row.ID += id >> 1
			row.Title = archStrPtr(simText(r, 6+r.Intn(32)))
			row.Attrs = simAttrs(mode, i, token)
			if r.Intn(10) == 0 {
				row.Title = nil
			}
			if r.Intn(10) == 0 {
				row.Tags = nil
			}
			if r.Intn(10) == 0 {
				row.Attrs = nil
			}
		}
		return x
	case "PrimAndStringSlices_32", "PrimAndStringSlices_256":
		n := 32
		if kind == "PrimAndStringSlices_256" {
			n = 256
		}
		x := makeArchPrimAndStringSlices(simWidth(r, n))
		for i := range x.Strings {
			x.Strings[i] = simText(r, r.Intn(43))
			x.I64s[i] ^= id
		}
		return x
	case "ProdMapMatrix":
		x := makeArchProdMapMatrix()
		x.I64ListPtr[500][0].ID = id
		x.StrStr["k01"] = token
		if id%5 == 0 {
			x.I64Ptr = nil
		}
		return x
	case "ScalarAndRequiredDense":
		x := makeArchScalarAndRequiredDense()
		x.F1 = id
		x.F9 = r.Float64()
		return x
	case "UltraWideSparse_136F":
		x := makeArchUltraWideSparse()
		x.R01 = id
		x.SparseStr = token
		if id%2 == 0 {
			x.P01 = nil
		}
		return x
	case "NestedContainersAndSets":
		x := makeArchNestedContainersAndSets()
		x.MatI64[0][0] = id
		x.ListMap[0]["k1"] = token
		return x
	case "BinaryPayload_4KB":
		x := makeArchBinaryPayload()
		x.ID = id
		x.Raw = make([]byte, simWidth(r, 4096))
		r.Read(x.Raw)
		if id%3 == 0 {
			x.OptRaw = nil
		}
		return x
	case "UnionLike":
		x := makeArchUnionLike()
		x.AsSub.ID = id
		x.AsSub.Name = token
		return x
	case "EmptyStruct":
		return new(ArchEmptyStruct)
	case "ShortI32":
		x := &simShort{Rows: make(map[int32][]*ArchMapVal, 64)}
		for i := 0; i < 64; i++ {
			n := []int{1, 2, 2, 3}[r.Intn(4)]
			a := make([]*ArchMapVal, n)
			for j := range a {
				a[j] = &ArchMapVal{ID: r.Int63(), Name: simText(r, 4+r.Intn(12)), Score: r.Float64()}
			}
			x.Rows[int32(i-32)] = a
		}
		return x
	case "GroupedMaps":
		x := &simGroups{Rows: make(map[int32][]map[string]string, 64)}
		for i := 0; i < 64; i++ {
			x.Rows[int32(i-32)] = []map[string]string{simAttrs(mode, i, token)}
		}
		return x
	case "TenLists":
		// 4 branches, 7 single-child levels, 16 siblings, one map per leaf.
		var rows [][][][][][][][][][]map[string]string
		for i := 0; i < 4; i++ {
			var line [][]map[string]string
			for j := 0; j < 16; j++ {
				line = append(line, []map[string]string{simAttrs(mode, i*16+j, token)})
			}
			rows = append(rows, [][][][][][][][][]map[string]string{{{{{{{line}}}}}}})
		}
		return &simDeep{Rows: rows}
	}
	panic("unknown synthetic fixture " + kind)
}

// Redistribute the same number of key/value pairs within each message.
// Keep nil fields, map count, total string bytes and wire length unchanged.
// Full groups of 20 present maps include a 10-entry outlier. Shorter tails
// use smaller groups that each retain a mean of two entries per map.
func simSpreadAttrs(list *ArchListOfPtrStructs) {
	type entry struct{ key, value string }
	var rows []*ArchListItem
	var items []entry
	for _, row := range list.Items {
		if row.Attrs == nil {
			continue
		}
		rows = append(rows, row)
		// simAttrs always creates "cat" and one four-byte key.
		items = append(items, entry{"cat", row.Attrs["cat"]})
		for k, v := range row.Attrs {
			if k != "cat" {
				items = append(items, entry{k, v})
			}
		}
	}
	if len(rows) == 0 {
		return
	}
	var sizes []int
	for n := len(rows); n > 0; {
		var group []int
		switch {
		case n >= 20:
			group = []int{0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 3, 3, 4, 10}
		case n >= 5:
			group = []int{0, 1, 2, 3, 4}
		case n >= 2:
			group = []int{1, 3}
		default:
			group = []int{2}
		}
		sizes = append(sizes, group...)
		n -= len(group)
	}
	r := rand.New(rand.NewSource(rows[0].ID))
	r.Shuffle(len(sizes), func(i, j int) { sizes[i], sizes[j] = sizes[j], sizes[i] })
	for i, row := range rows {
		m := make(map[string]string, sizes[i])
		for j, it := range items[:sizes[i]] {
			key := it.key
			if _, exists := m[key]; exists {
				key = fmt.Sprintf("x%0*d", len(key)-1, j)
			}
			m[key] = it.value
		}
		row.Attrs = m
		items = items[sizes[i]:]
	}
}

// Normalize Go's unspecified Map iteration order ONLY on trusted, generated
// reference frames. This keeps input bytes identical across test binaries.
// Encode benchmarks still range over ordinary Go maps.
func simOrder(buf []byte, tag thrift.TType, seed uint64) int {
	switch tag {
	case thrift.STRUCT:
		pos := 0
		for buf[pos] != 0 {
			typ := thrift.TType(buf[pos])
			pos += 3
			pos += simOrder(buf[pos:], typ, seed)
		}
		return pos + 1
	case thrift.LIST, thrift.SET:
		n := int(binary.BigEndian.Uint32(buf[1:]))
		pos := 5
		for i := 0; i < n; i++ {
			pos += simOrder(buf[pos:], thrift.TType(buf[0]), seed)
		}
		return pos
	case thrift.MAP:
		n := int(binary.BigEndian.Uint32(buf[2:]))
		pos := 6
		entries := make([][]byte, 0, n)
		for i := 0; i < n; i++ {
			start := pos
			pos += simOrder(buf[pos:], thrift.TType(buf[0]), seed)
			pos += simOrder(buf[pos:], thrift.TType(buf[1]), seed)
			entries = append(entries, buf[start:pos])
		}
		sort.Slice(entries, func(i, j int) bool { return bytes.Compare(entries[i], entries[j]) < 0 })
		// Use a local seed independent of the order in which nested maps were visited.
		if n > 1 {
			h := fnv.New64a()
			h.Write(entries[0])
			offset := int((h.Sum64() ^ seed) % uint64(n))
			tmp := make([]byte, 0, pos-6)
			for i := range entries {
				tmp = append(tmp, entries[(i+offset)%n]...)
			}
			copy(buf[6:pos], tmp)
		}
		return pos
	default:
		n, err := thrift.Binary.Skip(buf, tag)
		if err != nil {
			panic(err)
		}
		return n
	}
}

// Move the first known field to the end, when possible, and prepend an
// unknown i32. Decode should skip it. Re-encoding omits that field.
func simEvolve(w []byte) []byte {
	b := []byte{byte(thrift.I32), 0x75, 0x30, 0, 0, 0, 9}
	if w[0] == 0 {
		return append(b, 0)
	}
	n, err := thrift.Binary.Skip(w[3:], thrift.TType(w[0]))
	if err != nil {
		panic(err)
	}
	end := 3 + n
	b = append(b, w[end:len(w)-1]...)
	b = append(b, w[:end]...)
	return append(b, 0)
}

func simGenerate(c simConfig, name string, seed int64) (*simTrace, error) {
	p, ok := c.Profiles[name]
	if !ok {
		return nil, fmt.Errorf("unknown workload %q", name)
	}
	factories := simFactories()
	trace := &simTrace{frames: make([]simFrame, 0, c.Batch)}
	var blocks [][]simFrame
	services := simQuotas(p.Weights, c.Batch)
	burst := p.Burst
	if burst < 1 {
		burst = 1
	}
	for a := 0; a < len(services); {
		service := services[a]
		b := a + 1
		for b < len(services) && services[b] == service {
			b++
		}
		kinds := simQuotas(c.Services[service], b-a)
		for i := 0; i < len(kinds); {
			kind := kinds[i]
			r := rand.New(rand.NewSource(simSeed(seed, service, kind)))
			start := i
			for i < len(kinds) && kinds[i] == kind {
				mode := simKeys(p.Keys, i-start)
				obj := simObject(kind, mode, r)
				if p.Geometry != "" && p.Geometry != "fixed" {
					simReshape(obj, p.Geometry, mode, i-start, simSeed(seed, service, kind))
				}
				if p.SpreadAttrs {
					if list, ok := obj.(*ArchListOfPtrStructs); ok {
						simSpreadAttrs(list)
					}
				}
				w, err := freflect.Append(nil, obj)
				if err != nil {
					return nil, err
				}
				if simOrder(w, thrift.STRUCT, r.Uint64()) != len(w) {
					return nil, fmt.Errorf("reference length mismatch for %s", kind)
				}
				if (i-start)%burst == 0 {
					blocks = append(blocks, nil)
				}
				last := len(blocks) - 1
				blocks[last] = append(blocks[last], simFrame{kind: kind, service: service, variant: mode, newV: factories[kind], value: obj, wire: w, size: len(w)})
				i++
			}
		}
		a = b
	}
	order := rand.New(rand.NewSource(seed))
	order.Shuffle(len(blocks), func(i, j int) { blocks[i], blocks[j] = blocks[j], blocks[i] })
	for _, b := range blocks {
		trace.frames = append(trace.frames, b...)
	}
	if p.Evolve > 0 {
		for _, idx := range order.Perm(c.Batch)[:c.Batch*p.Evolve/100] {
			f := &trace.frames[idx]
			f.wire = simEvolve(f.wire)
			f.evolved = true
		}
	}
	hash := sha256.New()
	for _, f := range trace.frames {
		fmt.Fprintf(hash, "%q/%q/%d/", f.service, f.kind, len(f.wire))
		hash.Write(f.wire)
		if f.size > trace.max {
			trace.max = f.size
		}
	}
	trace.digest = fmt.Sprintf("%x", hash.Sum(nil))
	return trace, nil
}

// Redistribute a fixed number of rows, leaves and payload bytes per block
// of 16 messages of the same service and kind. This separates variation in
// shape from a change in total work. The normal generator remains the default.
func simReshape(obj any, geometry, mode string, frame int, seed int64) {
	switch obj.(type) {
	case *simShort, *simGroups, *simDeep:
	default:
		return
	}
	widths := [...]int{2, 4, 6, 8, 10, 12, 16, 20, 24, 30, 36, 42, 52, 64, 80, 106}
	if geometry == "wide" || geometry == "skew" {
		widths = [...]int{2, 2, 2, 2, 2, 2, 4, 4, 4, 6, 8, 12, 16, 24, 102, 320}
	}
	if geometry == "even" {
		for i := range widths {
			widths[i] = 32
		}
	}
	// A seed-dependent rotation also varies which widths appear at the
	// end of a partial block. Keep the position within the row sequence.
	phase := (frame + int(seed&15)) % 16
	base := 0
	for _, c := range widths[:phase] {
		base += c
	}
	width := widths[phase]
	r := rand.New(rand.NewSource(seed ^ int64(frame+1)*111871))
	if x, ok := obj.(*simShort); ok {
		counts := [...]int{0, 1, 1, 2, 2, 2, 3, 3, 4, 4, 5, 6, 6, 7, 8, 10}
		x.Rows = make(map[int32][]*ArchMapVal, width)
		for i := 0; i < width; i++ {
			n := counts[(base+i)%16]
			if geometry == "even" {
				n = 4
			}
			row := make([]*ArchMapVal, n)
			for j := range row {
				row[j] = &ArchMapVal{ID: r.Int63(), Name: simText(r, 12), Score: r.Float64()}
			}
			x.Rows[int32(i-width/2)] = row
		}
		return
	}
	lengths := [...]int{0, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 3, 3, 4, 6}
	sizes := [...]int{0, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 3, 4, 8}
	id := (base / 16) * 32
	for _, n := range lengths[:base%16] {
		id += n
	}
	if geometry == "even" {
		id = base * 2
	}
	rows := make([][]map[string]string, width)
	for i := range rows {
		n := lengths[(base+i)%16]
		if geometry == "even" {
			n = 2
		}
		rows[i] = make([]map[string]string, n)
		for j := range rows[i] {
			keys := sizes[id%16]
			switch geometry {
			case "even":
				keys = 2
			case "skew":
				// Every 64 tables contain 128 entries, including one
				// table just over the inner map reuse limit.
				keys = 1
				switch id % 64 {
				case 0:
					keys = 0
				case 1:
					keys = 2
				case 63:
					keys = 65
				}
			}
			offset := 0
			switch mode {
			case "alternate":
				offset = 100 * (id % 2)
			case "phase":
				offset = 100 * ((id / 16) % 10)
			case "churn":
				offset = (id * 67) % 1000
			}
			m := make(map[string]string, keys)
			for k := 0; k < keys; k++ {
				label := fmt.Sprintf("%03d", (offset+k)%1000)
				if k == 0 {
					label = "cat"
				}
				m[label] = simText(r, 12)
			}
			rows[i][j] = m
			id++
		}
	}
	switch x := obj.(type) {
	case *simGroups:
		x.Rows = make(map[int32][]map[string]string, width)
		for i, row := range rows {
			x.Rows[int32(i-width/2)] = row
		}
	case *simDeep:
		x.Rows = [][][][][][][][][][]map[string]string{{{{{{{{rows}}}}}}}}
	}
}
