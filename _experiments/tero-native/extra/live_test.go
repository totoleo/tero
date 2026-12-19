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
	"fmt"
	"github.com/cloudwego/frugal"
	"runtime"
	"testing"
)

func retainSample(f *simFrame, mode string) any {
	dst := f.newV()
	if n, e := frugal.DecodeObject(f.wire, dst); n != len(f.wire) || e != nil {
		panic("incomplete decode")
	}
	switch mode {
	case "nothing":
		return nil
	case "whole":
		return dst
	}
	switch v := dst.(type) {
	case *simShort:
		return v.Rows[0][0]
	case *ArchProdMapMatrix:
		if mode == "stringChild" {
			return v.StrListPtr["slp_0"][0]
		}
		return v.I64ListPtr[500][0]
	case *ArchListOfPtrStructs:
		if mode == "title" {
			for _, it := range v.Items {
				if it.Title != nil {
					return it.Title
				}
			}
			panic("no title")
		}
		if mode == "middle" {
			return v.Items[len(v.Items)/2]
		}
		if mode == "last" {
			return v.Items[len(v.Items)-1]
		}
		return v.Items[0]
	}
	panic("unknown kind")
}

func sampleHeap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestSyntheticLive(t *testing.T) {
	c, e := simConfigFrom(simDefault)
	if e != nil {
		t.Fatal(e)
	}
	seed := simInt("TERO_MIX_SEED", 7301)
	tr, e := simGenerate(c, "Plus5", int64(seed))
	if e != nil {
		t.Fatal(e)
	}
	if e = tr.validate(); e != nil {
		t.Fatal(e)
	}
	const N = 1536
	for _, kind := range []string{"ShortI32", "ProdMapMatrix", "ListOfPtrStructs_64"} {
		var frames []simFrame
		for _, f := range tr.frames {
			if f.kind == kind {
				frames = append(frames, f)
			}
		}
		modes := []string{"nothing", "child", "whole"}
		if kind == "ProdMapMatrix" {
			modes = append(modes, "stringChild")
		}
		if kind == "ListOfPtrStructs_64" {
			modes = append(modes, "title", "middle", "last")
		}
		for _, mode := range modes {
			slots := make([]any, N)
			before := sampleHeap()
			for i := range slots {
				slots[i] = retainSample(&frames[i%len(frames)], mode)
			}
			after := sampleHeap()
			runtime.KeepAlive(slots)
			runtime.KeepAlive(frames)
			fmt.Printf("LIVE,%d,%s,%s,%s,%d,%d,%d\n", seed, tr.digest, kind, mode, N, before, after)
		}
	}
	runtime.KeepAlive(tr)
}
