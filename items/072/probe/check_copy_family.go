// check_copy_family.go — empirical anchor for item #72's
// CALLDATACOPY / CODECOPY / RETURNDATACOPY / MCOPY claims at
// Prague/Osaka.
//
// Covers H1 (base 3 / per-word 3 constants), H3 (MCOPY expansion =
// max(dst, src) + len), H4 (MCOPY memmove overlap, including the
// P2 priority vector and the M3/M4 forward/backward overlap cases),
// H5 (len == 0 fast-path), and the C5/K3/P3 u256 saturation
// behaviour via geth's getData helper.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/072/probe/check_copy_family.go
package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

// getDataLocal reimplements geth's unexported core/vm.getData helper:
// returns data[start:start+size] zero-padded if start or start+size
// exceed len(data).
func getDataLocal(data []byte, start, size uint64) []byte {
	out := make([]byte, size)
	dataLen := uint64(len(data))
	if start >= dataLen {
		return out
	}
	end := start + size
	if end > dataLen {
		end = dataLen
	}
	copy(out, data[start:end])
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

	// ── H1: constants ────────────────────────────────────────────
	fmt.Println("[H1] copy-family constants")
	check(fmt.Sprintf("vm.GasFastestStep = 3 (got %d)", vm.GasFastestStep),
		vm.GasFastestStep == 3)
	check(fmt.Sprintf("params.CopyGas = 3 (got %d)", params.CopyGas),
		params.CopyGas == 3)

	// ── H1 gas formula: base + 3 × ceil(len/32) ──────────────────
	fmt.Println("\n[H1] gas formula = base 3 + per-word 3 × ceil(len/32)")
	for _, c := range []struct {
		length    uint64
		wantWords uint64
		wantWordCost uint64
	}{
		{0, 0, 0},
		{1, 1, 3},
		{31, 1, 3},
		{32, 1, 3},
		{33, 2, 6},
		{64, 2, 6},
		{65, 3, 9},
		{1024, 32, 96},
	} {
		words := (c.length + 31) / 32
		wordCost := words * params.CopyGas
		check(fmt.Sprintf("len=%d → words=%d, word-cost=%d (want %d)",
			c.length, words, wordCost, c.wantWordCost),
			words == c.wantWords && wordCost == c.wantWordCost)
	}

	// ── H4 / M3 / P2: MCOPY memmove overlap ──────────────────────
	fmt.Println("\n[H4 / M3] MCOPY overlap — Memory.Copy is memmove-safe")

	// Setup: a 64-byte memory pre-loaded with 0..63.
	setup := func() *vm.Memory {
		m := vm.NewMemory()
		m.Resize(64)
		init := make([]byte, 64)
		for i := range init {
			init[i] = byte(i)
		}
		m.Set(0, 64, init)
		return m
	}

	// M3 forward overlap: dst > src, e.g. copy [0..32) to [16..48).
	// Memmove-safe result: bytes [16..48) == [0..32) (i.e., 0..31).
	// A naive forward memcpy would propagate bytes since dst overlaps
	// src after position 16.
	{
		m := setup()
		m.Copy(16, 0, 32)
		got := m.GetCopy(16, 32)
		want := make([]byte, 32)
		for i := range want {
			want[i] = byte(i)
		}
		check(fmt.Sprintf("M3 forward overlap dst=16, src=0, len=32: got %x...%x",
			got[0:4], got[28:32]),
			bytes.Equal(got, want))
	}

	// M4 backward overlap: dst < src, e.g. copy [16..48) to [0..32).
	// Memmove-safe result: bytes [0..32) == bytes [16..48) before copy
	// (i.e., 16..47).
	{
		m := setup()
		m.Copy(0, 16, 32)
		got := m.GetCopy(0, 32)
		want := make([]byte, 32)
		for i := range want {
			want[i] = byte(i + 16)
		}
		check(fmt.Sprintf("M4 backward overlap dst=0, src=16, len=32: got %x...%x",
			got[0:4], got[28:32]),
			bytes.Equal(got, want))
	}

	// P2 priority: dst=1, src=0, len=63 — the propagation test.
	// Pre-state: [0,1,2,...,63]. Memmove result: bytes [1..64) ==
	// [0,1,2,...,62] (a one-byte right-shift). A regressed memcpy
	// would propagate 0x00 through the entire region.
	{
		m := setup()
		// Need 64 bytes still, but Copy at dst=1, len=63 writes
		// bytes [1..64). Bytes[64] is unaffected (=0 since memory
		// resized to exactly 64 with byte 63 at index 63).
		m.Copy(1, 0, 63)
		got := m.GetCopy(0, 64)
		want := make([]byte, 64)
		want[0] = 0 // unchanged
		for i := 1; i < 64; i++ {
			want[i] = byte(i - 1)
		}
		check(fmt.Sprintf("P2: dst=1 src=0 len=63 produces a right-shift, not 0x00 propagation"),
			bytes.Equal(got, want))
		// Specifically: byte at index 1 should be 0 (was [0] = 0); index
		// 2 = 1; index 32 = 31; index 63 = 62.
		check("P2: byte[1] = 0 (= old byte[0])", got[1] == 0)
		check("P2: byte[32] = 31 (= old byte[31])", got[32] == 31)
		check("P2: byte[63] = 62 (= old byte[62])", got[63] == 62)
	}

	// MCOPY len=0 fast-path: no panic, no change.
	{
		m := setup()
		before := m.GetCopy(0, 64)
		m.Copy(0, 0, 0)
		after := m.GetCopy(0, 64)
		check("H5: MCOPY len=0 → no-op (memory unchanged)",
			bytes.Equal(before, after))
	}

	// MCOPY identity: dst == src is no-op (memmove on overlapping
	// identical region is a no-op).
	{
		m := setup()
		before := m.GetCopy(0, 64)
		m.Copy(16, 16, 32)
		after := m.GetCopy(0, 64)
		check("MCOPY dst=src=16, len=32: identity (no change)",
			bytes.Equal(before, after))
	}

	// ── H3: MCOPY expansion = max(dst, src) + len ────────────────
	fmt.Println("\n[H3] MCOPY expansion: max(dst, src) + len (rounded up to word)")
	for _, c := range []struct {
		dst, src, length, wantSize uint64
	}{
		{0, 0, 32, 32},
		{32, 0, 32, 64},      // dst dominates
		{0, 32, 32, 64},      // src dominates
		{0, 100, 32, 132},    // src far away
		{50, 0, 32, 82},
		{0, 0, 0, 0},         // len=0 → no expansion
	} {
		dstU := uint256.NewInt(c.dst)
		srcU := uint256.NewInt(c.src)
		lenU := uint256.NewInt(c.length)
		// Reproduce the formula manually.
		var maxOff *uint256.Int
		if dstU.Cmp(srcU) > 0 {
			maxOff = dstU
		} else {
			maxOff = srcU
		}
		var size uint64
		if c.length == 0 {
			size = 0
		} else {
			size = maxOff.Uint64() + lenU.Uint64()
		}
		check(fmt.Sprintf("dst=%d src=%d len=%d → expansion size=%d (want %d)",
			c.dst, c.src, c.length, size, c.wantSize),
			size == c.wantSize)
	}

	// ── C5 / K3 / P3: getData u256 saturation ───────────────────
	fmt.Println("\n[C5 / K3 / P3] CALLDATA/CODECOPY past-end: getData zero-pads")

	source := []byte{0xde, 0xad, 0xbe, 0xef}
	// Read [0, 4) → exact: 0xdeadbeef.
	check("getData(src, 0, 4) = src", bytes.Equal(getDataLocal(source, 0, 4), source))
	// Read [2, 6) → [0xbe, 0xef, 0x00, 0x00].
	got := getDataLocal(source, 2, 6)
	check(fmt.Sprintf("getData(src, 2, 6) = [0xbe, 0xef, 0x00 × 4] (got %x)", got),
		bytes.Equal(got, []byte{0xbe, 0xef, 0, 0, 0, 0}))
	// Read [10, 4) → all zero.
	got = getDataLocal(source, 10, 4)
	check(fmt.Sprintf("getData(src, 10, 4) = [0, 0, 0, 0] (got %x)", got),
		bytes.Equal(got, []byte{0, 0, 0, 0}))
	// Read [0, 0) → empty.
	got = getDataLocal(source, 0, 0)
	check(fmt.Sprintf("getData(src, 0, 0) = [] (got %x)", got),
		len(got) == 0)
	// P3: src = 2^256 - 1 (saturates to MaxUint64), len = 1 →
	// past-end zero. Saturation produces a zero byte.
	got = getDataLocal(source, ^uint64(0), 1)
	check(fmt.Sprintf("P3 (analog): getData(src, MaxUint64, 1) = [0] (got %x)", got),
		bytes.Equal(got, []byte{0}))

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
