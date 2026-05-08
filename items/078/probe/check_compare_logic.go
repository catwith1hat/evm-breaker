// check_compare_logic.go — empirical anchor for item #78's
// LT / GT / SLT / SGT / EQ / ISZERO / AND / OR / XOR / NOT audit
// at Prague/Osaka.
//
// Drives geth's runtime.Execute on the priority bytecodes from
// the README and asserts the 32-byte big-endian result and gas
// consumed. Stack semantics: for binary OP, PUSH b first, then
// PUSH a; OP pops a (top), peeks b → result = OP(a, b). For
// unary OP, just PUSH a, OP.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/078/probe/check_compare_logic.go
package main

import (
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
// (PUSH32 always). Negative input is encoded as 2^256 + v.
func pushVal(v *big.Int) []byte {
	be := make([]byte, 32)
	if v.Sign() < 0 {
		bigV := new(big.Int).Add(mask256, v)
		bigV.FillBytes(be)
	} else {
		v.FillBytes(be)
	}
	out := []byte{0x7f}
	out = append(out, be...)
	return out
}

// emit2 produces bytecode for binary op:
//   PUSH32 b, PUSH32 a, OP, MSTORE(0, .), RETURN(32, 0)
func emit2(a, b *big.Int, op byte) []byte {
	code := pushVal(b)
	code = append(code, pushVal(a)...)
	code = append(code, op)
	code = append(code, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3)
	return code
}

// emit1 produces bytecode for unary op:
//   PUSH32 a, OP, MSTORE(0, .), RETURN(32, 0)
func emit1(a *big.Int, op byte) []byte {
	code := pushVal(a)
	code = append(code, op)
	code = append(code, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3)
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
	max     = bigFromHex("ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	bit255  = new(big.Int).Lsh(one, 255)                 // MIN_NEG
	maxPos  = new(big.Int).Sub(bit255, one)              // MAX_POS = 2^255 - 1 (= 0x7F…FF)
	mask256 = new(big.Int).Lsh(one, 256)
)

// twoCompl converts signed big.Int to its 256-bit unsigned representation.
func twoCompl(v *big.Int) *big.Int {
	if v.Sign() < 0 {
		return new(big.Int).Add(mask256, v)
	}
	return new(big.Int).Set(v)
}

// signedBig: returns big.Int with two's-complement signed
// interpretation of u256 (treats bit 255 as sign).
func signedBig(u *big.Int) *big.Int {
	if u.Bit(255) == 1 {
		return new(big.Int).Sub(u, mask256)
	}
	return new(big.Int).Set(u)
}

func main() {
	failures := 0
	checks := 0

	exec1 := func(a *big.Int, op byte) (*big.Int, uint64, error) {
		out, gas, err := runFrame(emit1(a, op), 100_000)
		if err != nil || len(out) != 32 {
			return nil, gas, err
		}
		return new(big.Int).SetBytes(out), gas, nil
	}
	exec2 := func(a, b *big.Int, op byte) (*big.Int, uint64, error) {
		out, gas, err := runFrame(emit2(a, b, op), 100_000)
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

	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}

	// Bookkeeping: binary op = 21 + 3 = 24; unary op = 18 + 3 = 21.
	// 1×PUSH32 (3) + OP (3) + PUSH1 0 (3) + MSTORE (3+3) + PUSH1 32 (3) + PUSH1 0 (3) + RETURN(0) = 21
	// 2×PUSH32 (6) + ... = 24
	bk1 := uint64(21)
	bk2 := uint64(24)

	// ── H1: gas constants ───────────────────────────────────────
	fmt.Println("[H1] gas constants — all 10 ops cost 3 (VeryLow / GasFastestStep)")
	check(fmt.Sprintf("vm.GasFastestStep = 3 (got %d)", vm.GasFastestStep),
		vm.GasFastestStep == 3)

	// ── LT/GT ────────────────────────────────────────────────────
	fmt.Println("\n[LT/GT] unsigned compare")
	{
		got, gas, err := exec2(one, big.NewInt(2), 0x10) // LT(1, 2)
		expect("L1: LT(1, 2) = 1 (1 < 2)", got, one, gas, bk2, err)
	}
	{
		got, gas, err := exec2(zero, max, 0x10) // LT(0, MAX) = 1
		expect("L2: LT(0, MAX) = 1", got, one, gas, bk2, err)
	}
	{
		got, gas, err := exec2(max, zero, 0x10) // LT(MAX, 0) = 0
		expect("LT(MAX, 0) = 0", got, zero, gas, bk2, err)
	}
	{
		got, gas, err := exec2(big.NewInt(2), one, 0x11) // GT(2, 1)
		expect("G1: GT(2, 1) = 1", got, one, gas, bk2, err)
	}

	// ── SLT/SGT priority cases ──────────────────────────────────
	fmt.Println("\n[SLT/SGT] signed compare priority cases")
	{
		// SLT(-1, 0) — cross-sign, -1 is smaller → 1.
		negOne := twoCompl(big.NewInt(-1)) // = MAX
		got, gas, err := exec2(negOne, zero, 0x12)
		expect("SL3 (priority): SLT(-1, 0) = 1 (cross-sign)",
			got, one, gas, bk2, err)
	}
	{
		// SLT(MIN_NEG, MAX_POS) → 1.
		got, gas, err := exec2(bit255, maxPos, 0x12)
		expect("SL6 (priority): SLT(MIN_NEG, MAX_POS) = 1",
			got, one, gas, bk2, err)
	}
	{
		// SLT(-2, -1) → 1 (same-sign-negative monotonicity).
		negTwo := twoCompl(big.NewInt(-2))
		negOne := twoCompl(big.NewInt(-1))
		got, gas, err := exec2(negTwo, negOne, 0x12)
		expect("SL7 (priority): SLT(-2, -1) = 1 (same-sign neg, two's-complement monotonic)",
			got, one, gas, bk2, err)
	}
	{
		// SLT(0, -1) = 0.
		negOne := twoCompl(big.NewInt(-1))
		got, gas, err := exec2(zero, negOne, 0x12)
		expect("SLT(0, -1) = 0 (0 not less than -1)",
			got, zero, gas, bk2, err)
	}
	{
		// SGT(MAX_POS, MIN_NEG) → 1.
		got, gas, err := exec2(maxPos, bit255, 0x13)
		expect("SG3: SGT(MAX_POS, MIN_NEG) = 1",
			got, one, gas, bk2, err)
	}
	{
		// SGT(-1, 0) = 0.
		negOne := twoCompl(big.NewInt(-1))
		got, gas, err := exec2(negOne, zero, 0x13)
		expect("SGT(-1, 0) = 0",
			got, zero, gas, bk2, err)
	}

	// ── EQ ──────────────────────────────────────────────────────
	fmt.Println("\n[EQ]")
	{
		got, gas, err := exec2(one, one, 0x14)
		expect("E5 (priority): EQ(1, 1) = 1 (besu firstNonZeroIndex+suffix path)",
			got, one, gas, bk2, err)
	}
	{
		got, gas, err := exec2(max, max, 0x14)
		expect("E4: EQ(MAX, MAX) = 1", got, one, gas, bk2, err)
	}
	{
		got, gas, err := exec2(zero, zero, 0x14)
		expect("EQ(0, 0) = 1", got, one, gas, bk2, err)
	}
	{
		got, gas, err := exec2(one, big.NewInt(2), 0x14)
		expect("EQ(1, 2) = 0", got, zero, gas, bk2, err)
	}

	// ── ISZERO ─────────────────────────────────────────────────
	fmt.Println("\n[ISZERO]")
	{
		got, gas, err := exec1(zero, 0x15)
		expect("Z1 (priority): ISZERO(0) = 1", got, one, gas, bk1, err)
	}
	{
		got, gas, err := exec1(one, 0x15)
		expect("ISZERO(1) = 0", got, zero, gas, bk1, err)
	}
	{
		got, gas, err := exec1(max, 0x15)
		expect("ISZERO(MAX) = 0", got, zero, gas, bk1, err)
	}

	// ── AND/OR/XOR ─────────────────────────────────────────────
	fmt.Println("\n[AND/OR/XOR]")
	{
		got, gas, err := exec2(big.NewInt(0xff), big.NewInt(0x0f), 0x16) // AND(0xff, 0x0f) = 0x0f
		expect("A1: AND(0xFF, 0x0F) = 0x0F", got, big.NewInt(0x0f), gas, bk2, err)
	}
	{
		got, gas, err := exec2(big.NewInt(0xf0), big.NewInt(0x0f), 0x17) // OR(0xf0, 0x0f) = 0xff
		expect("OR(0xF0, 0x0F) = 0xFF", got, big.NewInt(0xff), gas, bk2, err)
	}
	{
		got, gas, err := exec2(max, max, 0x18) // XOR(MAX, MAX) = 0
		expect("X2: XOR(MAX, MAX) = 0", got, zero, gas, bk2, err)
	}
	{
		got, gas, err := exec2(max, zero, 0x16) // AND(MAX, 0) = 0
		expect("AND(MAX, 0) = 0", got, zero, gas, bk2, err)
	}
	{
		got, gas, err := exec2(max, zero, 0x17) // OR(MAX, 0) = MAX
		expect("OR(MAX, 0) = MAX", got, max, gas, bk2, err)
	}

	// ── NOT ─────────────────────────────────────────────────────
	fmt.Println("\n[NOT]")
	{
		got, gas, err := exec1(zero, 0x19)
		expect("N1 (priority): NOT(0) = MAX (besu Bytes32.leftPad path)",
			got, max, gas, bk1, err)
	}
	{
		got, gas, err := exec1(max, 0x19)
		expect("NOT(MAX) = 0", got, zero, gas, bk1, err)
	}
	{
		got, gas, err := exec1(one, 0x19)
		// NOT(1) = 0xFF…FE = MAX - 1.
		want := new(big.Int).Sub(max, one)
		expect("NOT(1) = MAX - 1", got, want, gas, bk1, err)
	}

	// ── SLT/SGT random sweep ─────────────────────────────────────
	fmt.Println("\n[SLT/SGT random sweep] 100 random pairs cross-checked vs signed big.Int")
	mismatches := 0
	for i := 0; i < 100; i++ {
		var aBuf, bBuf [32]byte
		_, _ = rand.Read(aBuf[:])
		_, _ = rand.Read(bBuf[:])
		a := new(big.Int).SetBytes(aBuf[:])
		b := new(big.Int).SetBytes(bBuf[:])

		// Reference signed compare.
		sa := signedBig(a)
		sb := signedBig(b)
		var wantSlt, wantSgt *big.Int
		if sa.Cmp(sb) < 0 {
			wantSlt = one
		} else {
			wantSlt = zero
		}
		if sa.Cmp(sb) > 0 {
			wantSgt = one
		} else {
			wantSgt = zero
		}

		gotSlt, _, errS := exec2(a, b, 0x12)
		gotSgt, _, errG := exec2(a, b, 0x13)
		if errS != nil || errG != nil ||
			gotSlt.Cmp(wantSlt) != 0 || gotSgt.Cmp(wantSgt) != 0 {
			mismatches++
			fmt.Printf("  FAIL  SLT/SGT a=0x%x b=0x%x: SLT got=%d want=%d (sa=%s sb=%s); SGT got=%d want=%d errS=%v errG=%v\n",
				a, b, gotSlt, wantSlt, sa, sb, gotSgt, wantSgt, errS, errG)
		}
	}
	if mismatches == 0 {
		fmt.Printf("  PASS  SLT/SGT random sweep — 100/100 match signed big.Int reference\n")
		checks++
	} else {
		fmt.Printf("  FAIL  SLT/SGT random sweep — %d/100 mismatches\n", mismatches)
		failures++
		checks++
	}

	// ── EQ random sweep ─────────────────────────────────────────
	fmt.Println("\n[EQ/AND/OR/XOR random sweep] 50 random pairs cross-checked")
	mm := 0
	for i := 0; i < 50; i++ {
		var aBuf, bBuf [32]byte
		_, _ = rand.Read(aBuf[:])
		_, _ = rand.Read(bBuf[:])
		a := new(big.Int).SetBytes(aBuf[:])
		b := new(big.Int).SetBytes(bBuf[:])

		// EQ
		wantEq := zero
		if a.Cmp(b) == 0 {
			wantEq = one
		}
		gotEq, _, _ := exec2(a, b, 0x14)
		if gotEq.Cmp(wantEq) != 0 {
			mm++
			fmt.Printf("  FAIL  EQ a=0x%x b=0x%x got=%d want=%d\n", a, b, gotEq, wantEq)
		}

		// AND
		wantAnd := new(big.Int).And(a, b)
		gotAnd, _, _ := exec2(a, b, 0x16)
		if gotAnd.Cmp(wantAnd) != 0 {
			mm++
			fmt.Printf("  FAIL  AND a=0x%x b=0x%x got=0x%x want=0x%x\n", a, b, gotAnd, wantAnd)
		}

		// OR
		wantOr := new(big.Int).Or(a, b)
		gotOr, _, _ := exec2(a, b, 0x17)
		if gotOr.Cmp(wantOr) != 0 {
			mm++
			fmt.Printf("  FAIL  OR a=0x%x b=0x%x got=0x%x want=0x%x\n", a, b, gotOr, wantOr)
		}

		// XOR
		wantXor := new(big.Int).Xor(a, b)
		gotXor, _, _ := exec2(a, b, 0x18)
		if gotXor.Cmp(wantXor) != 0 {
			mm++
			fmt.Printf("  FAIL  XOR a=0x%x b=0x%x got=0x%x want=0x%x\n", a, b, gotXor, wantXor)
		}
	}
	if mm == 0 {
		fmt.Printf("  PASS  EQ/AND/OR/XOR random sweep — 200/200 (50 × 4 ops) match big.Int reference\n")
		checks++
	} else {
		fmt.Printf("  FAIL  EQ/AND/OR/XOR random sweep — %d/200 mismatches\n", mm)
		failures++
		checks++
	}

	// ── NOT random sweep ────────────────────────────────────────
	fmt.Println("\n[NOT random sweep] 30 random inputs vs big.Int (XOR with MAX)")
	mm = 0
	for i := 0; i < 30; i++ {
		var aBuf [32]byte
		_, _ = rand.Read(aBuf[:])
		a := new(big.Int).SetBytes(aBuf[:])
		want := new(big.Int).Xor(a, max)
		got, _, _ := exec1(a, 0x19)
		if got.Cmp(want) != 0 {
			mm++
			fmt.Printf("  FAIL  NOT a=0x%x got=0x%x want=0x%x\n", a, got, want)
		}
	}
	if mm == 0 {
		fmt.Printf("  PASS  NOT random sweep — 30/30 match (a XOR MAX)\n")
		checks++
	} else {
		fmt.Printf("  FAIL  NOT random sweep — %d/30 mismatches\n", mm)
		failures++
		checks++
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
