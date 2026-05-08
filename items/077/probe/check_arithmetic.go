// check_arithmetic.go — empirical anchor for item #77's
// ADD / SUB / MUL / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD audit.
//
// Drives geth's runtime.Execute on the priority bytecodes from
// the README and asserts the 32-byte big-endian result and the
// gas consumed. Each test pushes operands (deepest first), runs
// the opcode, MSTOREs the result at offset 0, and RETURNs 32
// bytes.
//
// EVM stack semantics:
//   binary op:  PUSH <b>, PUSH <a>, OP   →  pops a (top), peeks b
//                                            → result = OP(a, b)
//   ternary op: PUSH <N>, PUSH <b>, PUSH <a>, OP →
//                                            pops a, b, peeks N
//                                            → result = OP(a, b, N)
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/077/probe/check_arithmetic.go
package main

import (
	"bytes"
	"crypto/rand"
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

// pushVal returns bytecode that pushes a 32-byte big-endian value.
func pushVal(v *big.Int) []byte {
	be := make([]byte, 32)
	if v.Sign() < 0 {
		// Two's-complement: 2^256 + v.
		bigV := new(big.Int).Add(mask256, v)
		bigV.FillBytes(be)
	} else {
		v.FillBytes(be)
	}
	out := []byte{0x7f}
	out = append(out, be...)
	return out
}

// emit2 produces bytecode for a binary op:
//   PUSH32 b, PUSH32 a, OP, MSTORE(0, .), RETURN(32, 0)
// Stack order: b deepest, then a; OP pops a (top), peeks b → result = OP(a, b).
func emit2(a, b *big.Int, op byte) []byte {
	code := pushVal(b)
	code = append(code, pushVal(a)...)
	code = append(code, op)
	code = append(code, 0x60, 0x00) // PUSH1 0
	code = append(code, 0x52)       // MSTORE
	code = append(code, 0x60, 0x20) // PUSH1 32
	code = append(code, 0x60, 0x00) // PUSH1 0
	code = append(code, 0xf3)       // RETURN
	return code
}

// emit3 produces bytecode for a ternary op:
//   PUSH32 N, PUSH32 b, PUSH32 a, OP, MSTORE(0, .), RETURN(32, 0)
// OP pops a, b, peeks N → result = OP(a, b, N).
func emit3(a, b, N *big.Int, op byte) []byte {
	code := pushVal(N)
	code = append(code, pushVal(b)...)
	code = append(code, pushVal(a)...)
	code = append(code, op)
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
	zero    = big.NewInt(0)
	one     = big.NewInt(1)
	two     = big.NewInt(2)
	three   = big.NewInt(3)
	five    = big.NewInt(5)
	seven   = big.NewInt(7)
	max     = bigFromHex("ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	bit255  = new(big.Int).Lsh(one, 255) // 2^255 = MIN_NEG (signed)
	mask256 = new(big.Int).Lsh(one, 256) // 2^256
)

// twoCompl converts a signed big.Int to its 256-bit unsigned representation.
func twoCompl(v *big.Int) *big.Int {
	if v.Sign() < 0 {
		return new(big.Int).Add(mask256, v)
	}
	return new(big.Int).Set(v)
}

func main() {
	failures := 0
	checks := 0

	exec2 := func(a, b *big.Int, op byte) (*big.Int, uint64, error) {
		out, gas, err := runFrame(emit2(a, b, op), 100_000)
		if err != nil || len(out) != 32 {
			return nil, gas, err
		}
		return new(big.Int).SetBytes(out), gas, nil
	}
	exec3 := func(a, b, N *big.Int, op byte) (*big.Int, uint64, error) {
		out, gas, err := runFrame(emit3(a, b, N, op), 100_000)
		if err != nil || len(out) != 32 {
			return nil, gas, err
		}
		return new(big.Int).SetBytes(out), gas, nil
	}

	expect := func(name string, got, want *big.Int, gas, wantGas uint64, err error) {
		ok := err == nil && got != nil && got.Cmp(want) == 0 && gas == wantGas
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		checks++
		gotS := "nil"
		if got != nil {
			gotS = fmt.Sprintf("0x%x", got)
		}
		fmt.Printf("  %s  %s: got=%s gas=%d (want=0x%x gas=%d err=%v)\n",
			mark, name, gotS, gas, want, wantGas, err)
	}

	// Per-frame bookkeeping for binary ops:
	//   2 × PUSH32 (3) + OP + PUSH1 0 (3) + MSTORE (3 + 3 mem-expand)
	//   + PUSH1 32 (3) + PUSH1 0 (3) + RETURN (0) = 21 + OP.
	// For ternary ops: 3 × PUSH32 (3) → 24 + OP.
	bk2 := uint64(21)
	bk3 := uint64(24)

	// ── H1: gas constants ───────────────────────────────────────
	fmt.Println("[H1] gas constants for the arithmetic band")
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}
	check(fmt.Sprintf("vm.GasFastestStep = 3 (ADD/SUB tier) — got %d", vm.GasFastestStep),
		vm.GasFastestStep == 3)
	check(fmt.Sprintf("vm.GasFastStep = 5 (MUL/DIV/SDIV/MOD/SMOD tier) — got %d", vm.GasFastStep),
		vm.GasFastStep == 5)
	check(fmt.Sprintf("vm.GasMidStep = 8 (ADDMOD/MULMOD tier) — got %d", vm.GasMidStep),
		vm.GasMidStep == 8)

	// ── ADD ──────────────────────────────────────────────────────
	fmt.Println("\n[ADD]")
	{
		got, gas, err := exec2(big.NewInt(1), big.NewInt(2), 0x01)
		expect("A1: ADD(1, 2) = 3", got, three, gas, bk2+3, err)
	}
	{
		// A2: ADD(MAX, 1) = (MAX + 1) mod 2^256 = 0.
		got, gas, err := exec2(one, max, 0x01)
		expect("A2: ADD(1, MAX) = 0 (wraparound)", got, zero, gas, bk2+3, err)
	}

	// ── SUB ──────────────────────────────────────────────────────
	fmt.Println("\n[SUB]")
	{
		// SUB(0, MAX) = 0 - MAX mod 2^256 = 1.
		got, gas, err := exec2(zero, max, 0x03)
		expect("S1 (priority): SUB(0, MAX) = 1 (besu 33-byte path)", got, one, gas, bk2+3, err)
	}
	{
		// SUB(5, 7) = -2 → 0xFF...FE (= MAX - 1).
		want := new(big.Int).Sub(max, one)
		got, gas, err := exec2(big.NewInt(5), seven, 0x03)
		expect("SUB(5, 7) = -2 (= 0xFF...FE)", got, want, gas, bk2+3, err)
	}

	// ── MUL ──────────────────────────────────────────────────────
	fmt.Println("\n[MUL]")
	{
		// MUL(2, MAX) = (2 * MAX) mod 2^256 = MAX - 1.
		want := new(big.Int).Sub(max, one)
		got, gas, err := exec2(two, max, 0x02)
		expect("M1: MUL(2, MAX) = MAX - 1 (wraparound)", got, want, gas, bk2+5, err)
	}
	{
		got, gas, err := exec2(big.NewInt(7), big.NewInt(11), 0x02)
		expect("MUL(7, 11) = 77", got, big.NewInt(77), gas, bk2+5, err)
	}

	// ── DIV ──────────────────────────────────────────────────────
	fmt.Println("\n[DIV]")
	{
		got, gas, err := exec2(seven, zero, 0x04)
		expect("D1: DIV(7, 0) = 0 (zero divisor)", got, zero, gas, bk2+5, err)
	}
	{
		got, gas, err := exec2(big.NewInt(20), seven, 0x04)
		expect("DIV(20, 7) = 2", got, big.NewInt(2), gas, bk2+5, err)
	}

	// ── SDIV ─────────────────────────────────────────────────────
	fmt.Println("\n[SDIV]")
	{
		// Priority: SDIV(MIN_NEG, -1) = MIN_NEG (yellow paper carve-out).
		negOne := big.NewInt(-1) // = MAX as unsigned.
		got, gas, err := exec2(bit255, negOne, 0x05)
		expect("SD1 (priority): SDIV(MIN_NEG, -1) = MIN_NEG (yellow paper)",
			got, bit255, gas, bk2+5, err)
	}
	{
		// SDIV(-8, 2) = -4. -8 in 2c = 2^256 - 8; -4 in 2c = 2^256 - 4.
		negEight := new(big.Int).Sub(mask256, big.NewInt(8))
		negFour := new(big.Int).Sub(mask256, big.NewInt(4))
		got, gas, err := exec2(negEight, two, 0x05)
		expect("SDIV(-8, 2) = -4", got, negFour, gas, bk2+5, err)
	}
	{
		// SDIV(0, -3) = 0.
		negThree := twoCompl(big.NewInt(-3))
		got, gas, err := exec2(zero, negThree, 0x05)
		expect("SDIV(0, -3) = 0", got, zero, gas, bk2+5, err)
	}

	// ── MOD ──────────────────────────────────────────────────────
	fmt.Println("\n[MOD]")
	{
		got, gas, err := exec2(seven, one, 0x06)
		expect("MD1 (priority): MOD(7, 1) = 0 (nethermind IsZeroOrOne short-circuit)",
			got, zero, gas, bk2+5, err)
	}
	{
		got, gas, err := exec2(seven, zero, 0x06)
		expect("MOD(7, 0) = 0 (zero modulus)", got, zero, gas, bk2+5, err)
	}
	{
		got, gas, err := exec2(big.NewInt(20), seven, 0x06)
		expect("MOD(20, 7) = 6", got, big.NewInt(6), gas, bk2+5, err)
	}

	// ── SMOD ─────────────────────────────────────────────────────
	fmt.Println("\n[SMOD]")
	{
		// SMOD(-8, 3) = -2 (sign of dividend).
		negEight := twoCompl(big.NewInt(-8))
		negTwo := twoCompl(big.NewInt(-2))
		got, gas, err := exec2(negEight, three, 0x07)
		expect("SMD1: SMOD(-8, 3) = -2 (sign of dividend)",
			got, negTwo, gas, bk2+5, err)
	}
	{
		// SMOD(8, -3) = 2 (sign of dividend).
		negThree := twoCompl(big.NewInt(-3))
		got, gas, err := exec2(big.NewInt(8), negThree, 0x07)
		expect("SMOD(8, -3) = 2", got, two, gas, bk2+5, err)
	}

	// ── ADDMOD ───────────────────────────────────────────────────
	fmt.Println("\n[ADDMOD]")
	{
		// AM1 (priority): ADDMOD(2^255, 2^255, 3) = 1.
		got, gas, err := exec3(bit255, bit255, three, 0x08)
		expect("AM1 (priority): ADDMOD(2^255, 2^255, 3) = 1 (257-bit precision)",
			got, one, gas, bk3+8, err)
	}
	{
		// ADDMOD(MAX, 1, 7) = (2^256) mod 7 = let's compute: 2^256 mod 7.
		// 2^256 mod 7: 2^3 = 8 = 1 mod 7. 256 = 3*85 + 1, so 2^256 = 2^(3*85+1)
		// = (1)^85 * 2 = 2 mod 7.
		got, gas, err := exec3(max, one, seven, 0x08)
		expect("ADDMOD(MAX, 1, 7) = 2", got, two, gas, bk3+8, err)
	}
	{
		// ADDMOD(_, _, 0) = 0.
		got, gas, err := exec3(big.NewInt(123), big.NewInt(456), zero, 0x08)
		expect("ADDMOD(123, 456, 0) = 0 (zero modulus)", got, zero, gas, bk3+8, err)
	}

	// ── MULMOD ───────────────────────────────────────────────────
	fmt.Println("\n[MULMOD]")
	{
		// MM1 (priority): MULMOD(2^255, 2, 5) = 1.
		got, gas, err := exec3(bit255, two, five, 0x09)
		expect("MM1 (priority): MULMOD(2^255, 2, 5) = 1 (512-bit precision)",
			got, one, gas, bk3+8, err)
	}
	{
		// MULMOD(MAX, MAX, MAX) = 0 (since MAX * MAX mod MAX = 0).
		got, gas, err := exec3(max, max, max, 0x09)
		expect("MULMOD(MAX, MAX, MAX) = 0", got, zero, gas, bk3+8, err)
	}
	{
		// MULMOD(_, _, 0) = 0.
		got, gas, err := exec3(big.NewInt(7), big.NewInt(11), zero, 0x09)
		expect("MULMOD(7, 11, 0) = 0 (zero modulus)", got, zero, gas, bk3+8, err)
	}

	// ── MULMOD random sweep — exercises the 512-bit precision path ─
	fmt.Println("\n[MULMOD random sweep] 50 random non-trivial inputs cross-checked vs big.Int")
	mismatches := 0
	for i := 0; i < 50; i++ {
		// Generate 3 random 256-bit values; ensure modulus > 1.
		var aBuf, bBuf, nBuf [32]byte
		_, _ = rand.Read(aBuf[:])
		_, _ = rand.Read(bBuf[:])
		_, _ = rand.Read(nBuf[:])
		a := new(big.Int).SetBytes(aBuf[:])
		b := new(big.Int).SetBytes(bBuf[:])
		N := new(big.Int).SetBytes(nBuf[:])
		if N.Cmp(two) < 0 {
			N.SetInt64(2)
		}
		want := new(big.Int).Mul(a, b)
		want.Mod(want, N)
		got, _, err := exec3(a, b, N, 0x09)
		if err != nil || got.Cmp(want) != 0 {
			mismatches++
			fmt.Printf("  FAIL  MULMOD(%x, %x, %x) — got %x want %x err=%v\n",
				a, b, N, got, want, err)
		}
	}
	if mismatches == 0 {
		fmt.Printf("  PASS  MULMOD random sweep — 50/50 match big.Int reference\n")
		checks++
	} else {
		fmt.Printf("  FAIL  MULMOD random sweep — %d/50 mismatches\n", mismatches)
		failures++
		checks++
	}

	// ── ADDMOD random sweep ─────────────────────────────────────
	fmt.Println("\n[ADDMOD random sweep] 50 random non-trivial inputs cross-checked vs big.Int")
	mismatches = 0
	for i := 0; i < 50; i++ {
		var aBuf, bBuf, nBuf [32]byte
		_, _ = rand.Read(aBuf[:])
		_, _ = rand.Read(bBuf[:])
		_, _ = rand.Read(nBuf[:])
		a := new(big.Int).SetBytes(aBuf[:])
		b := new(big.Int).SetBytes(bBuf[:])
		N := new(big.Int).SetBytes(nBuf[:])
		if N.Cmp(two) < 0 {
			N.SetInt64(2)
		}
		want := new(big.Int).Add(a, b)
		want.Mod(want, N)
		got, _, err := exec3(a, b, N, 0x08)
		if err != nil || got.Cmp(want) != 0 {
			mismatches++
			fmt.Printf("  FAIL  ADDMOD(%x, %x, %x) — got %x want %x err=%v\n",
				a, b, N, got, want, err)
		}
	}
	if mismatches == 0 {
		fmt.Printf("  PASS  ADDMOD random sweep — 50/50 match big.Int reference\n")
		checks++
	} else {
		fmt.Printf("  FAIL  ADDMOD random sweep — %d/50 mismatches\n", mismatches)
		failures++
		checks++
	}

	// ── Bookkeeping sanity: PUSH32 0 → 32 zeros ─────────────────
	{
		code := pushVal(zero)
		code = append(code, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3)
		out, _, err := runFrame(code, 100_000)
		zeros := make([]byte, 32)
		check(fmt.Sprintf("sanity: PUSH32 0 → 32 zeros (err=%v)", err),
			err == nil && bytes.Equal(out, zeros))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
