//go:build arm64 || amd64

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

import "github.com/cloudwego/frugal/internal/jit/vm"

// frameSlots returns one-based inline slots. Zero indicates no frame access.
// Each fresh VM program starts at depth zero. A deferred child gets its own
// context, and resuming a Go exit preserves the current frame. Only the
// IR edges below can change depth, even for recursive Thrift schemas.
// Once the VM grows its stack, even the low slots move to the new
// backing array. Use the dynamic addressing mode for the whole program.
func (ir *encIR) frameSlots() []uint8 {
	const limit = vm.EncInlineStackCap
	n := len(ir.ins)
	if n == 0 || limit >= 255 {
		return nil
	}
	depth := make([]uint8, n) // depth + 1, zero means unseen
	slots := make([]uint8, n)
	pending := []int{0}
	depth[0] = 1
	visit := func(pc, d int) bool {
		if pc < 0 || pc >= n {
			return false
		}
		if depth[pc] == 0 {
			depth[pc] = uint8(d + 1)
			pending = append(pending, pc)
		}
		return int(depth[pc]) == d+1
	}
	for len(pending) > 0 {
		pc := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		d := int(depth[pc]) - 1
		in := ir.ins[pc]
		switch in.op {
		case ePush, eListBegin:
			if d >= limit {
				return nil
			}
			d++
			slots[pc] = uint8(d)
		case ePop, eListNext:
			if d == 0 {
				return nil
			}
			slots[pc] = uint8(d)
			if in.op == ePop {
				d--
			}
		case eHalt:
			if d != 0 {
				return nil
			}
			continue
		}
		if in.isBranch() && !visit(in.to, d) {
			return nil
		}
		if in.op != eGoto && !visit(pc+1, d) {
			return nil
		}
	}
	return slots
}
