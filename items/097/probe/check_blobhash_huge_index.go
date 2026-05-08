// check_blobhash_huge_index.go — empirical anchor for item #97's
// BLOBHASH huge-index conversion audit.
//
// Strategy: pre-populate runtime.Config.BlobHashes with N known
// blob hashes, then run scaffold bytecode that PUSH32s various
// indices and calls BLOBHASH(0x49). Each scaffold MSTOREs the
// returned 32-byte hash at memory[0] and RETURNs 32 bytes for
// assertion.
//
// Priority cases:
//   T1.1: indices 0..N-1 → returns the N blob hashes.
//   T1.2: index = N → returns 0 (out of range, strict <).
//   T2.1: index = u256::MAX → 0.
//   T2.2: index = 2^255 → 0.
//   T2.3: index = u64::MAX → 0.
//   T2.5: besu int boundary — indices 2^31 - 1, 2^31, 2^32 - 1
//         (verifies geth's LtUint64 path is consistent — these
//         are huge indices for our N=3 blob_hashes).
//   T3.2: legacy tx (BlobHashes = nil) → BLOBHASH(0) = 0.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/097/probe/check_blobhash_huge_index.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
)

// runWithBlobs runs `code` against an EVM with the given blob hashes
// configured. Returns the RETURN data (or nil) and any error.
func runWithBlobs(code []byte, blobHashes []common.Hash) ([]byte, error) {
	cfg := &runtime.Config{
		GasLimit:   100_000,
		Origin:     common.HexToAddress("0xcafe"),
		BlobHashes: blobHashes,
	}
	out, _, err := runtime.Execute(code, nil, cfg)
	return out, err
}

// blobHashAtIndex returns bytecode that pushes `idx` (32-byte
// big-endian), executes BLOBHASH, MSTOREs the result at memory[0],
// and RETURNs 32 bytes.
func blobHashAtIndex(idx *big.Int) []byte {
	be := make([]byte, 32)
	idx.FillBytes(be)
	out := []byte{0x7f}
	out = append(out, be...)
	out = append(out, 0x49)                                 // BLOBHASH
	out = append(out, 0x60, 0x00, 0x52)                     // PUSH1 0, MSTORE
	out = append(out, 0x60, 0x20, 0x60, 0x00, 0xf3)         // PUSH1 32, PUSH1 0, RETURN
	return out
}

// makeBlobs returns a deterministic list of N versioned blob hashes
// (each a 32-byte hash with the EIP-4844 0x01 version byte).
func makeBlobs(n int) []common.Hash {
	out := make([]common.Hash, n)
	for i := range out {
		out[i] = common.BytesToHash(append(
			[]byte{0x01},
			[]byte(fmt.Sprintf("blob-%d----------------------------", i))[:31]...,
		))
	}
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

	// 3-blob configuration: indices 0, 1, 2 are valid.
	blobs := makeBlobs(3)
	zero32 := make([]byte, 32)

	// ── T1.1: each valid index returns the matching hash ────
	fmt.Println("[T1.1] valid indices (0, 1, 2) return the matching blob hash")
	for i := 0; i < 3; i++ {
		out, err := runWithBlobs(blobHashAtIndex(big.NewInt(int64(i))), blobs)
		want := blobs[i].Bytes()
		check(fmt.Sprintf("T1.1: BLOBHASH(%d) = blobs[%d] (got %x... err=%v)",
			i, i, out[:8], err),
			err == nil && bytes.Equal(out, want))
	}

	// ── T1.2 / T1.3: index = len, len+1 ─────────────────────
	fmt.Println("\n[T1.2/1.3] BLOBHASH(N) and BLOBHASH(N+1) return 0 (strict-less)")
	{
		out, err := runWithBlobs(blobHashAtIndex(big.NewInt(3)), blobs)
		check(fmt.Sprintf("T1.2: BLOBHASH(3) = 0 (out of range; got %x err=%v)", out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}
	{
		out, err := runWithBlobs(blobHashAtIndex(big.NewInt(4)), blobs)
		check(fmt.Sprintf("T1.3: BLOBHASH(4) = 0 (got %x err=%v)", out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T2.1 (priority): u256::MAX ──────────────────────────
	fmt.Println("\n[T2.1 priority] BLOBHASH(u256::MAX) = 0")
	{
		max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
		out, err := runWithBlobs(blobHashAtIndex(max), blobs)
		check(fmt.Sprintf("T2.1 (priority): BLOBHASH(u256::MAX) = 0 (got %x err=%v)", out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T2.2 (priority): 2^255 ──────────────────────────────
	fmt.Println("\n[T2.2 priority] BLOBHASH(2^255) = 0")
	{
		v := new(big.Int).Lsh(big.NewInt(1), 255)
		out, err := runWithBlobs(blobHashAtIndex(v), blobs)
		check(fmt.Sprintf("T2.2 (priority): BLOBHASH(2^255) = 0 (got %x err=%v)", out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T2.3 (priority): u64::MAX ───────────────────────────
	fmt.Println("\n[T2.3 priority] BLOBHASH(u64::MAX) = 0")
	{
		v := new(big.Int).SetUint64(0xFFFFFFFFFFFFFFFF)
		out, err := runWithBlobs(blobHashAtIndex(v), blobs)
		check(fmt.Sprintf("T2.3 (priority): BLOBHASH(u64::MAX) = 0 (got %x err=%v)", out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T2.4: 2^32 ──────────────────────────────────────────
	fmt.Println("\n[T2.4] BLOBHASH(2^32) = 0")
	{
		v := new(big.Int).Lsh(big.NewInt(1), 32)
		out, err := runWithBlobs(blobHashAtIndex(v), blobs)
		check(fmt.Sprintf("T2.4: BLOBHASH(2^32) = 0 (got %x err=%v)", out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T2.5: besu int boundary indices ─────────────────────
	fmt.Println("\n[T2.5] besu int-boundary indices: 2^31-1, 2^31, 2^32-1")
	for _, c := range []struct {
		name string
		v    *big.Int
	}{
		{"2^31 - 1", new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 31), big.NewInt(1))},
		{"2^31", new(big.Int).Lsh(big.NewInt(1), 31)},
		{"2^32 - 1", new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 32), big.NewInt(1))},
	} {
		out, err := runWithBlobs(blobHashAtIndex(c.v), blobs)
		check(fmt.Sprintf("T2.5: BLOBHASH(%s) = 0 (got %x err=%v)", c.name, out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T3.1: index = 0 with no blobs in tx ─────────────────
	fmt.Println("\n[T3.1] no blobs configured (BlobHashes = nil) — BLOBHASH(0) = 0")
	{
		out, err := runWithBlobs(blobHashAtIndex(big.NewInt(0)), nil)
		check(fmt.Sprintf("T3.1: BLOBHASH(0) on legacy tx = 0 (got %x err=%v)", out[:8], err),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T3.2: BLOBHASH on legacy tx (empty BlobHashes slice) ─
	fmt.Println("\n[T3.2] empty blob hashes slice — BLOBHASH at any index = 0")
	for _, idx := range []int64{0, 1, 100, 1000000000} {
		out, err := runWithBlobs(blobHashAtIndex(big.NewInt(idx)), []common.Hash{})
		check(fmt.Sprintf("T3.2: BLOBHASH(%d) on empty blobs = 0 (got %x)", idx, out[:8]),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── T2.6: blob_hashes max valid index = N-1 ─────────────
	fmt.Println("\n[T2.6] valid max index in 6-blob tx (current Prague cap)")
	{
		blobs6 := makeBlobs(6)
		// Max valid index = 5.
		out, err := runWithBlobs(blobHashAtIndex(big.NewInt(5)), blobs6)
		want := blobs6[5].Bytes()
		check(fmt.Sprintf("T2.6: BLOBHASH(5) on 6-blob tx = blobs[5] (got %x...)", out[:8]),
			err == nil && bytes.Equal(out, want))
		// And index = 6 → 0.
		out, err = runWithBlobs(blobHashAtIndex(big.NewInt(6)), blobs6)
		check(fmt.Sprintf("T2.6: BLOBHASH(6) on 6-blob tx = 0 (got %x)", out[:8]),
			err == nil && bytes.Equal(out, zero32))
	}

	// ── Boundary scan: every index in {0, 1, 2, 3, 4, 5, 6} ─
	fmt.Println("\n[boundary scan] 6-blob tx: indices 0..6 — first 6 return hashes, then 0")
	{
		blobs6 := makeBlobs(6)
		mismatches := 0
		for i := int64(0); i < 7; i++ {
			out, err := runWithBlobs(blobHashAtIndex(big.NewInt(i)), blobs6)
			var want []byte
			if i < int64(len(blobs6)) {
				want = blobs6[i].Bytes()
			} else {
				want = zero32
			}
			if err != nil || !bytes.Equal(out, want) {
				mismatches++
				fmt.Printf("  FAIL  idx=%d got=%x want=%x err=%v\n",
					i, out[:8], want[:8], err)
			}
		}
		if mismatches == 0 {
			checks++
			fmt.Printf("  PASS  boundary scan: 7/7 indices in [0, 7) match the formula\n")
		} else {
			failures++
			checks++
			fmt.Printf("  FAIL  boundary scan: %d/7 mismatches\n", mismatches)
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
