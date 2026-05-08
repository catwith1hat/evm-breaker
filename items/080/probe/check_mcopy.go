// check_mcopy.go — empirical anchor for item #80's MCOPY
// (EIP-5656) overlap-semantics audit at Prague/Osaka.
//
// Each test pre-fills a 64-byte (or larger) memory region with a
// distinguishable byte pattern, runs the MCOPY priority case
// from the README, and RETURNs the post-copy memory for
// comparison against the canonical memmove reference.
//
// Stack semantics: MCOPY pops (dst, src, len) with dst on top.
// Push order: PUSH len, PUSH src, PUSH dst (then MCOPY).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/080/probe/check_mcopy.go
package main

import (
	"bytes"
	"errors"
	"fmt"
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

// fillMemory64 emits bytecode that uses CALLDATACOPY-from-zero-pad
// to set memory[0..64] = [0x00, 0x01, ..., 0x3F]. Since we have no
// calldata, we instead build the pattern via 2 × MSTORE of two
// 32-byte big-endian constants.
func fillMemory64() []byte {
	// First 32 bytes: 0x00, 0x01, ..., 0x1F.
	// Second 32 bytes: 0x20, 0x21, ..., 0x3F.
	out := []byte{0x7f}
	for i := 0; i < 32; i++ {
		out = append(out, byte(i))
	}
	out = append(out, 0x60, 0x00) // PUSH1 0
	out = append(out, 0x52)       // MSTORE — writes [0..32]

	out = append(out, 0x7f)
	for i := 32; i < 64; i++ {
		out = append(out, byte(i))
	}
	out = append(out, 0x60, 0x20) // PUSH1 32
	out = append(out, 0x52)       // MSTORE — writes [32..64]
	return out
}

// emitMcopy emits PUSH-PUSH-PUSH-MCOPY with the given operands.
// MCOPY pops (dst, src, len) with dst on top.
func emitMcopy(dst, src, length int) []byte {
	out := []byte{}
	// PUSH4 len
	out = append(out, 0x63, byte(length>>24), byte(length>>16), byte(length>>8), byte(length))
	// PUSH4 src
	out = append(out, 0x63, byte(src>>24), byte(src>>16), byte(src>>8), byte(src))
	// PUSH4 dst
	out = append(out, 0x63, byte(dst>>24), byte(dst>>16), byte(dst>>8), byte(dst))
	// MCOPY
	out = append(out, 0x5e)
	return out
}

// emitMcopyMax emits PUSH operands for the zero-length-with-MAX-offsets case.
//   PUSH1 0 (len), PUSH32 MAX (src), PUSH32 MAX (dst), MCOPY
func emitMcopyMaxMax(dst, src bool) []byte {
	out := []byte{0x60, 0x00} // PUSH1 0 (len)
	if src {
		out = append(out, 0x7f)
		for i := 0; i < 32; i++ {
			out = append(out, 0xff)
		}
	} else {
		out = append(out, 0x60, 0x00)
	}
	if dst {
		out = append(out, 0x7f)
		for i := 0; i < 32; i++ {
			out = append(out, 0xff)
		}
	} else {
		out = append(out, 0x60, 0x00)
	}
	out = append(out, 0x5e) // MCOPY
	return out
}

// returnMem emits PUSH PUSH RETURN to return memory[0..size].
func returnMem(size int) []byte {
	out := []byte{}
	out = append(out, 0x63, byte(size>>24), byte(size>>16), byte(size>>8), byte(size))
	out = append(out, 0x60, 0x00, 0xf3)
	return out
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

	// ── F1: simple non-overlapping copy ──────────────────────────
	fmt.Println("[F1] non-overlapping: MCOPY(0, 16, 16) on m[0..63]=[0..63]")
	{
		// Expect: m[0..15] = [0x10, ..., 0x1F]; m[16..63] unchanged.
		code := fillMemory64()
		code = append(code, emitMcopy(0, 16, 16)...)
		code = append(code, returnMem(64)...)
		out, _, err := runFrame(code, 100_000)
		check(fmt.Sprintf("F1: returned 64 bytes (err=%v len=%d)", err, len(out)),
			err == nil && len(out) == 64)
		want := make([]byte, 64)
		for i := 0; i < 64; i++ {
			want[i] = byte(i)
		}
		// Apply MCOPY: copy m[16..32] to m[0..16].
		copy(want[0:16], want[16:32])
		check(fmt.Sprintf("F1: m[0..15] = [0x10..0x1F] and m[16..63] unchanged (got first 16: %x)", out[0:16]),
			bytes.Equal(out, want))
	}

	// ── B1 (priority): canonical memmove trap ────────────────────
	fmt.Println("\n[B1 priority] memmove trap: MCOPY(16, 0, 32) on m[0..63]=[0..63]")
	{
		// Expect (memmove-correct): m[16..47] = m[0..31] = [0x00..0x1F].
		// Naïve forward-loop bug would produce m[16..47] = [0x00..0x0F, 0x00, 0x00, ..., 0x00].
		code := fillMemory64()
		code = append(code, emitMcopy(16, 0, 32)...)
		code = append(code, returnMem(64)...)
		out, _, err := runFrame(code, 100_000)
		check(fmt.Sprintf("B1: returned 64 bytes (err=%v len=%d)", err, len(out)),
			err == nil && len(out) == 64)

		want := make([]byte, 64)
		for i := 0; i < 64; i++ {
			want[i] = byte(i)
		}
		// Memmove-correct: snapshot m[0..32] before write.
		src := make([]byte, 32)
		copy(src, want[0:32])
		copy(want[16:48], src)

		// Verify m[16..47] = [0x00..0x1F] (the memmove-correct output).
		check(fmt.Sprintf("B1 (priority): m[16..47] = m[0..31] (memmove-correct, NOT memcpy-corrupted)"),
			bytes.Equal(out[16:48], src))
		// Cross-check: explicitly distinguish from naïve memcpy output.
		naive := make([]byte, 32)
		copy(naive, src[:16])
		// after the first 16 writes, m[16..31] is overwritten with [0x00..0x0F];
		// then naïve loop reads m[16..32] (now [0x00..0x0F, 0x10..0x1F])... actually
		// for the memcpy-bug analysis: writes m[dst+i] = m[src+i] in order. With
		// dst=16, src=0: m[16+i] = m[0+i] for i in 0..32.
		// At i=0..15, m[16+i] = m[i] (original 0..15). m[16..31] now holds 0..15.
		// At i=16..31, m[16+i] = m[i] = m[16+i-16] (already overwritten). So m[32..47]
		// becomes m[16..31] = [0..15]. So naïve output: m[16..47] = [0..15, 0..15].
		// memmove-correct output: m[16..47] = [0..31]. They differ at positions 16..31.
		check(fmt.Sprintf("B1: out[32..47] = [0x10..0x1F] (memmove correct), NOT [0x00..0x0F] (memcpy bug)"),
			out[32] == 0x10 && out[47] == 0x1f)
	}

	// ── B2 (priority): one-byte-offset maximal overlap ──────────
	fmt.Println("\n[B2 priority] maximal overlap: MCOPY(1, 0, 32) on m[0..63]=[0..63]")
	{
		// Expect (memmove-correct): m[1..32] = m[0..31] (right-shift by 1).
		code := fillMemory64()
		code = append(code, emitMcopy(1, 0, 32)...)
		code = append(code, returnMem(64)...)
		out, _, err := runFrame(code, 100_000)
		check(fmt.Sprintf("B2: returned 64 bytes (err=%v len=%d)", err, len(out)),
			err == nil && len(out) == 64)
		// Memmove correct:
		// Pre-state: m = [0, 1, 2, ..., 63].
		// MCOPY(1, 0, 32): m[1..32] := m[0..31] (snapshot).
		// Post-state: m[0]=0, m[1]=0, m[2]=1, m[3]=2, ..., m[32]=31,
		// m[33..63] unchanged.
		want := make([]byte, 64)
		for i := 0; i < 64; i++ {
			want[i] = byte(i)
		}
		src := make([]byte, 32)
		copy(src, want[0:32])
		copy(want[1:33], src)
		check(fmt.Sprintf("B2 (priority): m[1..32] = right-shift of m[0..31] (got m[2]=0x%02x m[10]=0x%02x m[32]=0x%02x)",
			out[2], out[10], out[32]),
			bytes.Equal(out, want))
		// Cross-check: distinguish from memcpy bug.
		// Naïve forward: m[1] = m[0] = 0; m[2] = m[1] (just written = 0); ...
		// → m[1..32] = [0, 0, 0, ..., 0] (all zeros). So out[10] would be 0,
		// out[32] would be 0.
		check(fmt.Sprintf("B2: out[32] = 0x1F (memmove correct), NOT 0x00 (memcpy bug)"),
			out[32] == 0x1f)
	}

	// ── C1: identity copy ───────────────────────────────────────
	fmt.Println("\n[C1] identity copy: MCOPY(0, 0, 32) — memory unchanged")
	{
		code := fillMemory64()
		code = append(code, emitMcopy(0, 0, 32)...)
		code = append(code, returnMem(64)...)
		out, _, err := runFrame(code, 100_000)
		want := make([]byte, 64)
		for i := 0; i < 64; i++ {
			want[i] = byte(i)
		}
		check(fmt.Sprintf("C1: identity MCOPY → memory unchanged (err=%v)", err),
			err == nil && bytes.Equal(out, want))
	}

	// ── Z1 (priority): zero-length with both offsets u256::MAX ──
	fmt.Println("\n[Z1 priority] MCOPY(MAX, MAX, 0) — zero-length-with-huge-offsets")
	{
		// MCOPY-only: PUSH1 0, PUSH32 MAX, PUSH32 MAX, MCOPY, STOP.
		// We can't return memory because there isn't any expansion;
		// we just verify no error occurs and gas = baseline + 3.
		code := emitMcopyMaxMax(true, true)
		code = append(code, 0x00) // STOP
		_, gas, err := runFrame(code, 100_000)
		// Gas: PUSH1 (3) + PUSH32 (3) + PUSH32 (3) + MCOPY base (3) + 0 dynamic + 0 expansion + STOP (0) = 12.
		check(fmt.Sprintf("Z1: MCOPY(MAX, MAX, 0) succeeds — gas=12 (got %d, err=%v)",
			gas, err),
			err == nil && gas == 12)
	}

	// ── Z2: zero-length with huge src ───────────────────────────
	fmt.Println("\n[Z2] MCOPY(0, MAX, 0) — huge src, zero length")
	{
		// PUSH1 0 (len), PUSH32 MAX (src), PUSH1 0 (dst), MCOPY, STOP.
		code := []byte{0x60, 0x00, 0x7f}
		for i := 0; i < 32; i++ {
			code = append(code, 0xff)
		}
		code = append(code, 0x60, 0x00, 0x5e, 0x00)
		_, gas, err := runFrame(code, 100_000)
		// PUSH1 (3) + PUSH32 (3) + PUSH1 (3) + MCOPY (3) = 12.
		check(fmt.Sprintf("Z2: gas=12 err=nil (got %d, err=%v)", gas, err),
			err == nil && gas == 12)
	}

	// ── Z3: zero-length with huge dst ───────────────────────────
	fmt.Println("\n[Z3] MCOPY(MAX, 0, 0) — huge dst, zero length")
	{
		// PUSH1 0 (len), PUSH1 0 (src), PUSH32 MAX (dst), MCOPY, STOP.
		code := []byte{0x60, 0x00, 0x60, 0x00, 0x7f}
		for i := 0; i < 32; i++ {
			code = append(code, 0xff)
		}
		code = append(code, 0x5e, 0x00)
		_, gas, err := runFrame(code, 100_000)
		check(fmt.Sprintf("Z3: gas=12 err=nil (got %d, err=%v)", gas, err),
			err == nil && gas == 12)
	}

	// ── M4 (priority): expansion overflow ──────────────────────
	fmt.Println("\n[M4 priority] MCOPY(u256::MAX, 0, 1) — memory-expansion overflow → OOG")
	{
		// PUSH1 1 (len), PUSH1 0 (src), PUSH32 MAX (dst), MCOPY.
		code := []byte{0x60, 0x01, 0x60, 0x00, 0x7f}
		for i := 0; i < 32; i++ {
			code = append(code, 0xff)
		}
		code = append(code, 0x5e, 0x00)
		_, gas, err := runFrame(code, 100_000)
		oogLike := errors.Is(err, vm.ErrGasUintOverflow) || errors.Is(err, vm.ErrOutOfGas)
		check(fmt.Sprintf("M4: OOG-like (err=%v gas=%d)", err, gas),
			oogLike && gas == 100_000)
	}

	// ── P1 (priority): backward-overlap at scale ────────────────
	fmt.Println("\n[P1 priority] backward overlap at scale: MCOPY(512, 0, 1024) on m[0..1023]")
	{
		// Build initial 1024-byte memory via 32 × MSTORE: m[i] = i & 0xFF.
		// 1024 bytes = 32 32-byte words. Each word k ∈ [0, 32) holds
		// m[k*32 .. k*32+32].
		var prefill []byte
		for k := 0; k < 32; k++ {
			// PUSH32 word value
			prefill = append(prefill, 0x7f)
			for j := 0; j < 32; j++ {
				prefill = append(prefill, byte((k*32+j)&0xff))
			}
			// PUSH2 offset
			off := k * 32
			prefill = append(prefill, 0x61, byte(off>>8), byte(off))
			prefill = append(prefill, 0x52) // MSTORE
		}
		// MCOPY(512, 0, 1024): copies m[0..1024] to m[512..1536].
		mcopy := []byte{
			0x61, 0x04, 0x00, // PUSH2 1024 (len)
			0x60, 0x00,       // PUSH1 0 (src)
			0x61, 0x02, 0x00, // PUSH2 512 (dst)
			0x5e,             // MCOPY
		}
		// RETURN m[0..1536].
		ret := []byte{
			0x61, 0x06, 0x00, // PUSH2 1536
			0x60, 0x00,       // PUSH1 0
			0xf3,             // RETURN
		}
		code := append(prefill, mcopy...)
		code = append(code, ret...)
		out, _, err := runFrame(code, 1_000_000)
		check(fmt.Sprintf("P1: returned 1536 bytes (err=%v len=%d)", err, len(out)),
			err == nil && len(out) == 1536)
		// Memmove-correct: post-state m[k] for:
		//   k in [0..511]:    unchanged from pre-state (m[k] = k & 0xff)
		//   k in [512..1535]: m[k] = (k - 512) & 0xff  (snapshot of pre-state m[0..1023])
		mismatches := 0
		for k := 0; k < 512; k++ {
			if out[k] != byte(k&0xff) {
				mismatches++
			}
		}
		for k := 512; k < 1536; k++ {
			if out[k] != byte((k-512)&0xff) {
				mismatches++
			}
		}
		check(fmt.Sprintf("P1: 1536 bytes match memmove reference (mismatches: %d)", mismatches),
			mismatches == 0)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
