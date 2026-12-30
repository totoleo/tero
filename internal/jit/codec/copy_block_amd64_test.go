//go:build amd64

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

package codec

import (
	"bytes"
	"sync"
	"testing"

	x86_64 "github.com/cloudwego/frugal/internal/jit/x64"
)

func TestInlineCopyRelocation(t *testing.T) {
	emit := func(pad int, cached bool) []byte {
		p := x86_64.DefaultArch.CreateProgram()
		defer p.Free()
		g := encGenX64{p: p}
		start, end := g.newLabel("start"), g.newLabel("end")
		p.Link(start)
		p.JZ(end)
		p.Data(bytes.Repeat([]byte{0x90}, pad))
		if cached {
			emitFastCopyX64(p)
		} else {
			assembleFastCopyX64(p, g.newLabel)
		}
		p.JNZ(start)
		p.Link(end)
		p.RET()
		return p.Assemble(uintptr(0x20000000 + pad))
	}
	var wg sync.WaitGroup
	for _, n := range []int{0, 1, 7, 15, 16, 31, 63, 126, 127, 128, 256, 4095} {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if !bytes.Equal(emit(n, true), emit(n, false)) {
				t.Errorf("different copy code at padding %d", n)
			}
		}(n)
	}
	wg.Wait()
}

func TestFixedX64FailedBuild(t *testing.T) {
	var block fixedX64
	p := x86_64.DefaultArch.CreateProgram()
	defer p.Free()
	func() {
		defer func() {
			if recover() != "assembly failed" {
				t.Fatal("expected builder panic")
			}
		}()
		block.emit(p, func(*x86_64.Program) { panic("assembly failed") })
	}()
	block.emit(p, func(q *x86_64.Program) { q.RET() })
	if got := p.Assemble(0); !bytes.Equal(got, []byte{0xc3}) {
		t.Fatalf("subsequent program lost instructions: %x", got)
	}
}
