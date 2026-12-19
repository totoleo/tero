//go:build amd64

#include "funcdata.h"
#include "textflag.h"

// func Enter(entryPC uintptr, ctx unsafe.Pointer) int
// Intentionally NOT NOSPLIT: Go's assembler inserts the version-exact stack split
// check and preserves RBP (FP) in our Go frame.
// Leaf-Frame JIT code MUST NOT modify RSP, RBP (FP), or R14 (g),
// and MUST NOT issue nested CALL instructions.
TEXT ·Enter(SB), $32-24
	NO_LOCAL_POINTERS
	MOVQ entryPC+0(FP), AX
	MOVQ ctx+8(FP), DI
	CALL AX
	PXOR X15, X15
	MOVQ AX, ret+16(FP)
	RET

// func HasSSSE3() bool
TEXT ·HasSSSE3(SB), NOSPLIT, $0-1
	MOVL $1, AX
	CPUID
	SHRL $9, CX
	ANDL $1, CX
	MOVB CL, ret+0(FP)
	RET

// func HasFSRM() bool
TEXT ·HasFSRM(SB), NOSPLIT, $0-1
	XORL AX, AX
	CPUID
	CMPL AX, $7
	JB nofsrm
	MOVL $7, AX
	XORL CX, CX
	CPUID
	SHRL $4, DX
	ANDL $1, DX
	MOVB DL, ret+0(FP)
	RET
nofsrm:
	MOVB $0, ret+0(FP)
	RET
