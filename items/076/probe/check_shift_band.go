// check_shift_band.go — empirical anchor for item #76's
// SIGNEXTEND / BYTE / SHL / SHR / SAR audit at Prague/Osaka.
//
// Drives geth's runtime.Execute on the priority bytecodes from
// the README and asserts the 32-byte result and gas consumed.
// The probe encodes each test as
//   <push value> <push shift/index> <op> PUSH1 0 MSTORE PUSH1 32 PUSH1 0 RETURN
// so the result lands in returndata as a 32-byte big-endian word.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/076/probe/check_shift_band.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
)

// runFrame runs `code` and returns (output, gasUsed, err).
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

// pushVal returns bytecode that pushes a 32-byte big-endian value
// (using PUSH32 always, for uniformity).
func pushVal(v *big.Int) []byte {
	be := make([]byte, 32)
	v.FillBytes(be) // big-endian, zero-padded
	out := []byte{0x7f}
	out = append(out, be...)
	return out
}

// emit produces bytecode that pushes value then op-arg (so op-arg
// is on top), runs the opcode, MSTOREs result at memory[0], and
// RETURNs 32 bytes.
func emit(value, opArg *big.Int, op byte) []byte {
	code := pushVal(value)
	code = append(code, pushVal(opArg)...)
	code = append(code, op)
	// MSTORE at offset 0: stack must have [offset, value]; top = offset.
	code = append(code, 0x60, 0x00) // PUSH1 0
	code = append(code, 0x52)       // MSTORE
	code = append(code, 0x60, 0x20) // PUSH1 32
	code = append(code, 0x60, 0x00) // PUSH1 0
	code = append(code, 0xf3)       // RETURN
	return code
}

func bigFromHex(h string) *big.Int {
	v, ok := new(big.Int).SetString(h, 16)
	if !ok {
		panic("bad hex: " + h)
	}
	return v
}

var (
	zero     = big.NewInt(0)
	one      = big.NewInt(1)
	max      = bigFromHex("ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	bit255   = new(big.Int).Lsh(one, 255)
	mask256  = new(big.Int).Lsh(one, 256)
)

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

	// ── op execute helper that returns the 32-byte big-endian result.
	exec := func(value, opArg *big.Int, op byte) (*big.Int, uint64, error) {
		code := emit(value, opArg, op)
		out, gas, err := runFrame(code, 100_000)
		if err != nil || len(out) != 32 {
			return nil, gas, err
		}
		return new(big.Int).SetBytes(out), gas, nil
	}

	expectVal := func(name string, got, want *big.Int, gas, wantGas uint64, err error) {
		ok := err == nil && got != nil && got.Cmp(want) == 0 && gas == wantGas
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		checks++
		var gotHex, wantHex string
		if got != nil {
			gotHex = fmt.Sprintf("0x%x", got)
		} else {
			gotHex = "nil"
		}
		wantHex = fmt.Sprintf("0x%x", want)
		fmt.Printf("  %s  %s: got=%s gas=%d (want=%s gas=%d err=%v)\n",
			mark, name, gotHex, gas, wantHex, wantGas, err)
	}

	// Per-op gas: each emit() runs PUSH32 (3) + PUSH32 (3) + OP (X)
	// + PUSH1 (3) + MSTORE (3 base + 3 mem-expand for 1 word) + PUSH1 (3)
	// + PUSH1 (3) + RETURN (0). Total bookkeeping = 21 + OP.
	bookkeep := uint64(21)

	// ── H1: gas constants ────────────────────────────────────────
	fmt.Println("[H1] gas constants for the bitwise-shift band")
	check(fmt.Sprintf("vm.GasFastStep = 5 (SIGNEXTEND tier) — got %d", vm.GasFastStep),
		vm.GasFastStep == 5)
	check(fmt.Sprintf("vm.GasFastestStep = 3 (BYTE/SHL/SHR/SAR tier) — got %d", vm.GasFastestStep),
		vm.GasFastestStep == 3)

	// ── S1: SHL identity (shift = 0, value = 1) → 1 ─────────────
	fmt.Println("\n[S1/S2/S3/S4] SHL: identity / drop-out / boundary / u256::MAX shift")
	{
		got, gas, err := exec(one, zero, 0x1b) // SHL
		expectVal("S1: SHL(0, 1) = 1", got, one, gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(bit255, one, 0x1b) // SHL(1, 2^255)
		expectVal("S2: SHL(1, 2^255) = 0 (high bit drops out)", got, zero, gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(one, big.NewInt(256), 0x1b)
		expectVal("S3: SHL(256, 1) = 0 (boundary saturation)", got, zero, gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(one, max, 0x1b)
		expectVal("S4: SHL(u256::MAX, 1) = 0 (u256-decoder saturation)", got, zero, gas, bookkeep+3, err)
	}

	// ── SHR sanity ──────────────────────────────────────────────
	fmt.Println("\n[SHR] basic and saturation")
	{
		got, gas, err := exec(big.NewInt(8), big.NewInt(2), 0x1c) // SHR(2, 8)
		expectVal("SHR(2, 8) = 2", got, big.NewInt(2), gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(max, big.NewInt(256), 0x1c)
		expectVal("SHR(256, MAX) = 0", got, zero, gas, bookkeep+3, err)
	}

	// ── A1/A2/A3: SAR ───────────────────────────────────────────
	fmt.Println("\n[A1/A2/A3] SAR: identity / shift=256 boundary (-1, 1)")
	{
		got, gas, err := exec(max, zero, 0x1d) // SAR(0, -1)
		expectVal("A1: SAR(0, -1) = -1 (= MAX)", got, max, gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(max, big.NewInt(256), 0x1d) // priority: SAR(256, -1)
		expectVal("A2 (priority): SAR(256, -1) = MAX (geth boundary asymmetry must converge)",
			got, max, gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(one, big.NewInt(256), 0x1d) // SAR(256, 1)
		expectVal("A3: SAR(256, 1) = 0", got, zero, gas, bookkeep+3, err)
	}
	// SAR with shift=257 (clearly out of bounds):
	{
		got, gas, err := exec(max, big.NewInt(257), 0x1d)
		expectVal("SAR(257, -1) = MAX", got, max, gas, bookkeep+3, err)
	}
	// SAR with u256::MAX shift, value = -1:
	{
		got, gas, err := exec(max, max, 0x1d)
		expectVal("SAR(MAX, -1) = MAX", got, max, gas, bookkeep+3, err)
	}
	// SAR with u256::MAX shift, value = 1:
	{
		got, gas, err := exec(one, max, 0x1d)
		expectVal("SAR(MAX, 1) = 0", got, zero, gas, bookkeep+3, err)
	}
	// SAR with shift = 1, value = -1: arithmetic right shift of -1 is -1.
	{
		got, gas, err := exec(max, one, 0x1d)
		expectVal("SAR(1, -1) = -1 (= MAX) — sign carries", got, max, gas, bookkeep+3, err)
	}

	// ── B1: BYTE identity ───────────────────────────────────────
	fmt.Println("\n[B1/B2/B3] BYTE: high-end indexing / out-of-range / u256::MAX index")
	{
		// Value with high byte = 0xFF, rest 0. value = 0xFF << 248.
		val := new(big.Int).Lsh(big.NewInt(0xff), 248)
		got, gas, err := exec(val, zero, 0x1a) // BYTE(0, val)
		expectVal("B1: BYTE(0, 0xFF00...00) = 0xFF (high-end indexing)",
			got, big.NewInt(0xff), gas, bookkeep+3, err)
	}
	{
		// Value = 0x...AB (low byte). BYTE(31, val) returns LSB.
		val := big.NewInt(0xab)
		got, gas, err := exec(val, big.NewInt(31), 0x1a)
		expectVal("BYTE(31, 0xAB) = 0xAB (LSB at index 31)",
			got, big.NewInt(0xab), gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(max, big.NewInt(32), 0x1a)
		expectVal("B2: BYTE(32, MAX) = 0 (out-of-range)", got, zero, gas, bookkeep+3, err)
	}
	{
		got, gas, err := exec(max, max, 0x1a) // priority
		expectVal("B3 (priority): BYTE(u256::MAX, MAX) = 0 (u256-decoder saturation)",
			got, zero, gas, bookkeep+3, err)
	}

	// ── X1: SIGNEXTEND identity (positive byte) ─────────────────
	fmt.Println("\n[X1/X2/X3/X4] SIGNEXTEND: positive byte / negative byte / b=31 / b=u256::MAX")
	{
		got, gas, err := exec(big.NewInt(0x7f), zero, 0x0b) // SIGNEXTEND(0, 0x7F)
		expectVal("X1: SIGNEXTEND(0, 0x7F) = 0x7F (top bit clear → no extend)",
			got, big.NewInt(0x7f), gas, bookkeep+5, err)
	}
	{
		// 0x80 → top bit of byte[0] is set → extend with 1s in high 31 bytes.
		// Result = 0xFF...FF80
		want := new(big.Int).Sub(mask256, big.NewInt(0x80))
		// 2^256 - 0x80 = 0xFF...FF80.
		got, gas, err := exec(big.NewInt(0x80), zero, 0x0b)
		expectVal("X2: SIGNEXTEND(0, 0x80) = 0xFF…FF80 (sign-extend)",
			got, want, gas, bookkeep+5, err)
	}
	{
		got, gas, err := exec(max, big.NewInt(31), 0x0b)
		expectVal("X3 (priority): SIGNEXTEND(31, MAX) = MAX (b ≥ 31 pass-through)",
			got, max, gas, bookkeep+5, err)
	}
	{
		got, gas, err := exec(max, max, 0x0b)
		expectVal("X4 (priority): SIGNEXTEND(MAX, MAX) = MAX (u256-decoder saturation)",
			got, max, gas, bookkeep+5, err)
	}
	// SIGNEXTEND with b=31 and value=2^255 (high bit of byte 0 set, but
	// byte 0 is always the sign byte at b=31).
	{
		got, gas, err := exec(bit255, big.NewInt(31), 0x0b)
		// b=31 → no-op pass-through; value = 2^255.
		expectVal("SIGNEXTEND(31, 2^255) = 2^255 (b=31 pass-through, ethrex bit-set edge)",
			got, bit255, gas, bookkeep+5, err)
	}
	// SIGNEXTEND(b=1, value=0x80FF) — byte at position 1 is 0x80 (top
	// bit set) → extend.
	{
		val := big.NewInt(0x80ff)
		// Sign-extended result: bytes 2..31 filled with 0xFF.
		// Equivalent to 2^256 - 0x7f01? Let's compute:
		// 0x...FFFF_FFFF80FF where FF runs from byte 2 to byte 31.
		// = 2^256 - 1 - (0x00FF & not-sign-bytes)
		// Easier: result = -0x7f01 in two's complement if interpreted as
		// signed. Actually byte 1 = 0x80, top bit set → result =
		// 0xFF…FF80FF = 2^256 - 0x7F01.
		want := new(big.Int).Sub(mask256, big.NewInt(0x7f01))
		got, gas, err := exec(val, big.NewInt(1), 0x0b)
		expectVal("SIGNEXTEND(1, 0x80FF) = 0xFF…FF80FF (sign carry from byte 1)",
			got, want, gas, bookkeep+5, err)
	}

	// ── SHL/SHR/SAR with shift=255 (the boundary just below 256) ─
	fmt.Println("\n[boundary] shift=255 — last in-range value")
	{
		// SHL(255, 1) = 2^255 = 0x80...00.
		got, gas, err := exec(one, big.NewInt(255), 0x1b)
		expectVal("SHL(255, 1) = 2^255", got, bit255, gas, bookkeep+3, err)
	}
	{
		// SHR(255, MAX) = 1 (only LSB survives after right-shift by 255).
		got, gas, err := exec(max, big.NewInt(255), 0x1c)
		expectVal("SHR(255, MAX) = 1", got, one, gas, bookkeep+3, err)
	}
	{
		// SAR(255, -1) = -1 = MAX (sign carries).
		got, gas, err := exec(max, big.NewInt(255), 0x1d)
		expectVal("SAR(255, -1) = MAX (sign carry)", got, max, gas, bookkeep+3, err)
	}
	{
		// SAR(255, 1) = 0 (positive shifted out).
		got, gas, err := exec(one, big.NewInt(255), 0x1d)
		expectVal("SAR(255, 1) = 0", got, zero, gas, bookkeep+3, err)
	}

	// ── verify our pushVal helper for a corner case ─────────────
	// (PUSH32 of 0x00...00 followed by RETURN should give 32 zeros.)
	{
		code := pushVal(zero)
		code = append(code, 0x60, 0x00, 0x52)
		code = append(code, 0x60, 0x20, 0x60, 0x00, 0xf3)
		out, _, err := runFrame(code, 100_000)
		zeros := make([]byte, 32)
		check(fmt.Sprintf("sanity: PUSH32 0 → MSTORE → RETURN 32-zero (err=%v)", err),
			err == nil && bytes.Equal(out, zeros))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
