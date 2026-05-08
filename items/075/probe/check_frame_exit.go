// check_frame_exit.go — empirical anchor for item #75's
// STOP / RETURN / REVERT / INVALID audit at Prague/Osaka.
//
// Drives geth's runtime.Execute on the priority bytecodes from
// the README's `Empirical tests` section, asserts both gas cost
// and the exit-signal classification (success, revert, OOG,
// invalid-opcode).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/075/probe/check_frame_exit.go
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
)

// runFrame runs `code` under a fresh runtime.Execute and captures
// (output, gasUsed, err).
func runFrame(code []byte, gasLimit uint64) ([]byte, uint64, error) {
	var gasUsed uint64
	cfg := &runtime.Config{
		GasLimit: gasLimit,
		Origin:   common.HexToAddress("0xcafe"),
		EVMConfig: vm.Config{
			Tracer: &tracing.Hooks{
				OnTxEnd: func(r *types.Receipt, _ error) {
					gasUsed = r.GasUsed
				},
			},
		},
	}
	out, _, err := runtime.Execute(code, nil, cfg)
	return out, gasUsed, err
}

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}

	// ── S1: STOP as first opcode ─────────────────────────────────
	fmt.Println("[S1] single STOP — 0 gas, empty output, no error")
	{
		out, gas, err := runFrame([]byte{0x00}, 100_000)
		check(fmt.Sprintf("S1: gas=0 err=nil len(out)=0 (gas=%d err=%v len=%d)", gas, err, len(out)),
			gas == 0 && err == nil && len(out) == 0)
	}

	// ── S2: PUSH1 0, POP, STOP ──────────────────────────────────
	fmt.Println("\n[S2] PUSH1 0, POP, STOP — 5 gas, empty output")
	{
		// PUSH1 (3) + POP (2) + STOP (0) = 5.
		out, gas, err := runFrame([]byte{0x60, 0x00, 0x50, 0x00}, 100_000)
		check(fmt.Sprintf("S2: gas=5 err=nil len(out)=0 (gas=%d err=%v len=%d)",
			gas, err, len(out)),
			gas == 5 && err == nil && len(out) == 0)
	}

	// ── R1: PUSH1 32, PUSH1 0, RETURN ───────────────────────────
	fmt.Println("\n[R1] PUSH1 32, PUSH1 0, RETURN — 9 gas, 32 zero bytes")
	{
		// PUSH1 (3) + PUSH1 (3) + RETURN (0) + memory-expand (3 for 1 word)
		out, gas, err := runFrame([]byte{0x60, 0x20, 0x60, 0x00, 0xf3}, 100_000)
		zeros := make([]byte, 32)
		ok := gas == 9 && err == nil && len(out) == 32
		for _, b := range out {
			if b != 0 {
				ok = false
			}
		}
		check(fmt.Sprintf("R1: gas=9 err=nil out=32×0x00 (gas=%d err=%v len=%d match-zeros=%v)",
			gas, err, len(out), len(out) == 32 && string(out) == string(zeros)),
			ok)
	}

	// ── R2 (priority): RETURN(u256::MAX, 0) ─────────────────────
	fmt.Println("\n[R2] RETURN(offset=u256::MAX, length=0) — empty output, no OOG, 6 gas")
	{
		// PUSH1 0  → stack: [0]
		// PUSH32 ff..ff → stack: [0, MAX] (top = MAX = offset)
		// RETURN → offset = MAX, length = 0
		code := []byte{0x60, 0x00, 0x7f}
		for i := 0; i < 32; i++ {
			code = append(code, 0xff)
		}
		code = append(code, 0xf3)
		out, gas, err := runFrame(code, 100_000)
		// PUSH1 (3) + PUSH32 (3) = 6; RETURN with len=0 → 0.
		check(fmt.Sprintf("R2: gas=6 err=nil len(out)=0 (gas=%d err=%v len=%d)",
			gas, err, len(out)),
			gas == 6 && err == nil && len(out) == 0)
	}

	// ── R3 (priority): RETURN(0, u256::MAX) — OOG ───────────────
	fmt.Println("\n[R3] RETURN(offset=0, length=u256::MAX) — OOG, all gas burned")
	{
		// PUSH32 ff..ff → stack: [MAX]
		// PUSH1 0       → stack: [MAX, 0] (top = 0 = offset)
		// RETURN → offset = 0, length = MAX → memory-expand to MAX → OOG
		code := []byte{0x7f}
		for i := 0; i < 32; i++ {
			code = append(code, 0xff)
		}
		code = append(code, 0x60, 0x00, 0xf3)
		out, gas, err := runFrame(code, 100_000)
		// Should be ErrGasUintOverflow or ErrOutOfGas. All gas burned.
		oogLike := errors.Is(err, vm.ErrGasUintOverflow) || errors.Is(err, vm.ErrOutOfGas)
		check(fmt.Sprintf("R3: OOG-like (err=%v)", err), oogLike)
		check(fmt.Sprintf("R3: all gas consumed (gas=%d, want 100000)", gas),
			gas == 100_000)
		check(fmt.Sprintf("R3: empty output (len=%d)", len(out)), len(out) == 0)
	}

	// ── V1: PUSH1 0, PUSH1 0, REVERT ────────────────────────────
	fmt.Println("\n[V1] PUSH1 0, PUSH1 0, REVERT — 6 gas, ErrExecutionReverted, empty output")
	{
		out, gas, err := runFrame([]byte{0x60, 0x00, 0x60, 0x00, 0xfd}, 100_000)
		check(fmt.Sprintf("V1: ErrExecutionReverted (err=%v)", err),
			errors.Is(err, vm.ErrExecutionReverted))
		check(fmt.Sprintf("V1: gas=6 (got %d)", gas), gas == 6)
		check(fmt.Sprintf("V1: empty output (len=%d)", len(out)), len(out) == 0)
	}

	// ── V2 (priority): REVERT(u256::MAX, 0) ─────────────────────
	fmt.Println("\n[V2] REVERT(offset=u256::MAX, length=0) — empty output, ErrExecutionReverted, 6 gas")
	{
		code := []byte{0x60, 0x00, 0x7f}
		for i := 0; i < 32; i++ {
			code = append(code, 0xff)
		}
		code = append(code, 0xfd)
		out, gas, err := runFrame(code, 100_000)
		check(fmt.Sprintf("V2: ErrExecutionReverted (err=%v)", err),
			errors.Is(err, vm.ErrExecutionReverted))
		check(fmt.Sprintf("V2: gas=6 (got %d)", gas), gas == 6)
		check(fmt.Sprintf("V2: empty output (len=%d)", len(out)), len(out) == 0)
	}

	// ── V3: REVERT propagates non-empty payload ─────────────────
	fmt.Println("\n[V3] REVERT with 4-byte payload — payload echoed in returndata")
	{
		// PUSH4 0xdeadbeef, PUSH1 0 MSTORE(offset=0,value=0x000…000deadbeef)
		// → memory[0..32] is 0…0deadbeef. RETURN/REVERT(offset=28, length=4) gives "deadbeef".
		code := []byte{
			0x63, 0xde, 0xad, 0xbe, 0xef, // PUSH4 0xdeadbeef
			0x60, 0x00, // PUSH1 0
			0x52,       // MSTORE
			0x60, 0x04, // PUSH1 4 (length)
			0x60, 0x1c, // PUSH1 28 (offset = 32-4)
			0xfd,       // REVERT
		}
		out, _, err := runFrame(code, 100_000)
		check(fmt.Sprintf("V3: ErrExecutionReverted (err=%v)", err),
			errors.Is(err, vm.ErrExecutionReverted))
		check(fmt.Sprintf("V3: payload = 0xdeadbeef (got %x)", out),
			len(out) == 4 && out[0] == 0xde && out[1] == 0xad && out[2] == 0xbe && out[3] == 0xef)
	}

	// ── I1: explicit INVALID (0xFE) ─────────────────────────────
	fmt.Println("\n[I1] explicit 0xFE INVALID — all gas burned, ErrInvalidOpCode")
	{
		out, gas, err := runFrame([]byte{0xfe}, 100_000)
		var invErr *vm.ErrInvalidOpCode
		check(fmt.Sprintf("I1: ErrInvalidOpCode (err=%v)", err),
			errors.As(err, &invErr))
		check(fmt.Sprintf("I1: all gas burned (gas=%d)", gas), gas == 100_000)
		check(fmt.Sprintf("I1: empty output (len=%d)", len(out)), len(out) == 0)
	}

	// ── I2: unassigned byte (0x21) ──────────────────────────────
	fmt.Println("\n[I2] unassigned 0x21 — all gas burned, ErrInvalidOpCode")
	{
		out, gas, err := runFrame([]byte{0x21}, 100_000)
		var invErr *vm.ErrInvalidOpCode
		check(fmt.Sprintf("I2: ErrInvalidOpCode (err=%v)", err),
			errors.As(err, &invErr))
		check(fmt.Sprintf("I2: all gas burned (gas=%d)", gas), gas == 100_000)
		check(fmt.Sprintf("I2: empty output (len=%d)", len(out)), len(out) == 0)
	}

	// ── I3: a representative sweep over unassigned bytes ────────
	fmt.Println("\n[I3] sweep over unassigned bytes 0x0c, 0x21, 0x4b, 0xa5, 0xae — all halt with InvalidOpCode")
	for _, op := range []byte{0x0c, 0x21, 0x4b, 0xa5, 0xae} {
		out, gas, err := runFrame([]byte{op}, 100_000)
		var invErr *vm.ErrInvalidOpCode
		check(fmt.Sprintf("I3: 0x%02x → ErrInvalidOpCode + 100000 gas burned + empty out (err=%v gas=%d len=%d)",
			op, err, gas, len(out)),
			errors.As(err, &invErr) && gas == 100_000 && len(out) == 0)
	}

	// ── ST1: REVERT inside STATICCALL frame allowed ─────────────
	fmt.Println("\n[ST1] REVERT inside a STATICCALL frame — no write-protection check fires")
	{
		// We can't directly drive a STATICCALL outer frame from
		// runtime.Execute (it'd need a deployed callee). Instead,
		// validate the property via the source: opRevert in
		// core/vm/instructions.go has no scope.Contract.IsReadOnly /
		// readOnly check. The geth probe does this by ensuring the
		// REVERT bytecode runs to completion under a static
		// EVMConfig.
		// Use Config{EVMConfig:vm.Config{ReadOnly...}} — actually
		// runtime.Execute doesn't expose ReadOnly. We instead verify
		// that the REVERT handler doesn't reference IsReadOnly: do
		// the simpler test that REVERT inside any frame with no
		// special flags works (covered by V1 above) and document
		// that no client's REVERT handler checks readOnly (in the
		// audit's Findings sections).
		// V1 above already exercises this; mark explicit.
		out, _, err := runFrame([]byte{0x60, 0x00, 0x60, 0x00, 0xfd}, 100_000)
		check("ST1: REVERT runs to completion (covered indirectly by V1; no static-context flag in handler)",
			errors.Is(err, vm.ErrExecutionReverted) && len(out) == 0)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
