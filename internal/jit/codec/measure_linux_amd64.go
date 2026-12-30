//go:build linux && amd64 && gc && !android && !race && !asan && !msan && !appengine && !purego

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

import x86_64 "github.com/cloudwego/frugal/internal/jit/x64"

func init() {
	emitShortMeasure = emitShortMeasureX64
}

// The first instruction of the normal encoder branches over the measurement
// to its writer. Compile just the fallthrough, with a typed input pointer in
// RDI and a byte count in RAX. No EncodeCtx or VM exits. A failed map guard
// returns -1 before any side effects, so the normal program can start afresh.
func emitShortMeasureX64(ir *encIR) []byte {
	ins := ir.ins
	if ir.flatMeasure || len(ins) < 4 || ins[0].op != eIfHasBuf {
		return nil
	}
	end := ins[0].to - 1
	if end < 2 || end > maxInlineIRLen || end >= len(ins) || ins[end].op != eGoto ||
		ins[end].to != len(ins)-1 || ins[len(ins)-1].op != eHalt || ir.frameSlots() == nil {
		return nil
	}

	// Base registers survive the packed string map measurement. R8 is
	// available to address a default comparison or a map. Require the same
	// register and field displacements on every edge into a join.
	bases := [...]x86_64.Register64{x86_64.R12, x86_64.R13, x86_64.R9, x86_64.R15}
	type cursor struct {
		depth int
		off   [len(bases)]int64
	}
	var cur cursor
	target := make([]cursor, end+1)
	p := x86_64.DefaultArch.CreateProgram()
	defer p.Free()
	g := encGenX64{p: p, ir: ir, lbl: make([]*x86_64.Label, end+1)}
	p.MOVQ(x86_64.RDI, bases[0])
	p.XORL(x86_64.EBX, x86_64.EBX)
	for pc := 1; pc <= end; pc++ {
		if g.lbl[pc] != nil {
			if cur != target[pc] {
				return nil
			}
			g.flushBuf()
			p.Link(g.lbl[pc])
		}
		if pc == end {
			break
		}
		in := ins[pc]
		if in.isBranch() {
			if in.to <= pc || in.to > end {
				return nil
			}
			if g.lbl[in.to] == nil {
				g.lbl[in.to] = g.newLabel("join")
				target[in.to] = cur
			} else if cur != target[in.to] {
				return nil
			}
		}
		reg := bases[cur.depth]
		off := int32(cur.off[cur.depth])
		switch in.op {
		case eNop, eSizeConst, eGoto:
			g.emitInstr(in)
		case eSeek:
			next := int64(off) + in.iv
			if next < 0 || !fitsInt32(next+8) {
				return nil
			}
			cur.off[cur.depth] = next
		case eSizeDyn:
			// Accumulate length words directly at the current base.
			// Header constants stay coalesced in g.bufOff until a branch.
			switch in.iv {
			case 1:
				p.ADDQ(xPtr(reg, off+8), x86_64.RBX)
			case 2, 4, 8:
				p.MOVQ(xPtr(reg, off+8), x86_64.RAX)
				p.LEAQ(xSib(x86_64.RBX, x86_64.RAX, uint8(in.iv), 0), x86_64.RBX)
			default:
				return nil
			}
		case eIfNil:
			if in.uv != 0 {
				return nil // A sequence loop has a typed guard.
			}
			g.flushBuf()
			// For a pointer field, load the child once and keep its
			// parent live. No other branch may enter the folded prefix.
			if pc+3 < in.to && ins[pc+1].op == eSizeConst &&
				ins[pc+2].op == ePush && ins[pc+3].op == eDeref {
				if cur.depth+1 == len(bases) || g.lbl[pc+1] != nil ||
					g.lbl[pc+2] != nil || g.lbl[pc+3] != nil {
					return nil
				}
				cur.depth++
				child := bases[cur.depth]
				p.MOVQ(xPtr(reg, off), child)
				p.TESTQ(child, child)
				p.JZ(g.lbl[in.to])
				g.emitInstr(ins[pc+1])
				pc += 3
			} else {
				p.CMPQ(int64(0), xPtr(reg, off))
				p.JE(g.lbl[in.to])
			}
		case ePop:
			if cur.depth == 0 {
				return nil
			}
			cur.off[cur.depth] = 0
			cur.depth--
		case eIfEqImm:
			// Preserve full enum comparisons and bitwise double defaults.
			if in.uv != 1 && in.uv != 2 && in.uv != 4 && in.uv != 8 {
				return nil
			}
			p.LEAQ(xPtr(reg, off), x86_64.R8)
			g.emitInstr(in)
		case eIfEqStr:
			if in.str != "" {
				return nil
			}
			g.flushBuf()
			p.CMPQ(int64(0), xPtr(reg, off+8))
			p.JE(g.lbl[in.to])
		case eMeasureMap:
			if emitStringMapX64 == nil || in.iv < 0 || in.iv >= int64(len(ir.maps)) ||
				ir.maps[in.iv].fast != mapFastStrStr {
				return nil
			}
			g.flushBuf()
			p.LEAQ(xPtr(reg, off), x86_64.R8)
			done := emitStringMapX64(&g, true)
			p.MOVQ(int64(-1), x86_64.RAX)
			p.RET()
			p.Link(done)
		default:
			return nil // Includes defer, unchecked dereference and all loops.
		}
	}
	if cur.depth != 0 {
		return nil
	}
	g.flushBuf()
	p.MOVQ(x86_64.RBX, x86_64.RAX)
	p.RET()
	code := p.Assemble(0)
	if len(code) > 1024 {
		return nil // Cap duplication of the general program.
	}
	return code
}
