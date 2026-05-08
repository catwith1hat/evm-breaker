// check_max_blobs.go — empirical anchor for item #125's
// `MAX_BLOBS_PER_BLOCK` enforcement audit (EIP-7691 raises
// max from 6 (Cancun) to 9 (Prague)).
//
// Strategy: drive geth's live `eip4844.MaxBlobsPerBlock`,
// `eip4844.MaxBlobGasPerBlock`, and `eip4844.VerifyEIP4844Header`
// across the boundary with crafted parent/header pairs. Verifies:
//
//   * H1: Prague max = 9 (= 1179648 gas) via timestamp dispatch.
//   * H3: boundary correct — last Cancun caps at 6, first Prague
//     accepts up to 9.
//   * F1.1: 9-blob Prague block accepted.
//   * F2.1: 10-blob Prague block rejected with cap-exceeded error.
//   * F2.2: 7-blob Cancun block rejected (Cancun max = 6).
//   * F2.5: blobGasUsed not multiple of GAS_PER_BLOB rejected.
//   * F4.1: Cancun-at-pragueTime-1 with 9 blobs rejected
//     (no Prague-max leak into Cancun).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/125/probe/check_max_blobs.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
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

	// Build a chain config with Cancun at t0 and Prague at t1.
	cfg := *params.MainnetChainConfig
	t0 := uint64(1_000_000_000)
	t1 := t0 + 100*12
	cfg.CancunTime = &t0
	cfg.PragueTime = &t1

	// ── H1: per-fork max constants ──────────────
	fmt.Println("[H1] Per-fork blob max via eip4844.MaxBlobsPerBlock / MaxBlobGasPerBlock")
	{
		cancunMax := eip4844.MaxBlobsPerBlock(&cfg, t0)
		pragueMax := eip4844.MaxBlobsPerBlock(&cfg, t1)
		check(fmt.Sprintf("Cancun max blobs = 6 (got %d)", cancunMax), cancunMax == 6)
		check(fmt.Sprintf("Prague max blobs = 9 (got %d)", pragueMax), pragueMax == 9)

		cancunGas := eip4844.MaxBlobGasPerBlock(&cfg, t0)
		pragueGas := eip4844.MaxBlobGasPerBlock(&cfg, t1)
		check(fmt.Sprintf("Cancun max blob gas = 6×131072 = 786432 (got %d)", cancunGas),
			cancunGas == 786432)
		check(fmt.Sprintf("Prague max blob gas = 9×131072 = 1179648 (got %d)", pragueGas),
			pragueGas == 1179648)
	}

	// Build a parent header at the last Cancun slot. Use 0 blob
	// fields so the child's expected excessBlobGas is 0 (simpler
	// to sync with verification logic).
	zero := uint64(0)
	parentLastCancun := &types.Header{
		Number:        big.NewInt(20_000_000),
		Time:          t1 - 12,
		BlobGasUsed:   &zero,
		ExcessBlobGas: &zero,
	}
	parentDeepCancun := &types.Header{
		Number:        big.NewInt(20_000_000 - 1),
		Time:          t1 - 24,
		BlobGasUsed:   &zero,
		ExcessBlobGas: &zero,
	}

	mkHeader := func(parent *types.Header, time uint64, blobs uint64) *types.Header {
		used := blobs * params.BlobTxBlobGasPerBlob
		excess := eip4844.CalcExcessBlobGas(&cfg, parent, time)
		return &types.Header{
			Number:        new(big.Int).Add(parent.Number, big.NewInt(1)),
			Time:          time,
			BlobGasUsed:   &used,
			ExcessBlobGas: &excess,
		}
	}

	// ── F1.1 priority: Prague block with 9 blobs accepted ──
	fmt.Println("\n[F1.1 priority] Prague block with 9 blobs (= Prague max) accepted")
	{
		header := mkHeader(parentLastCancun, t1, 9)
		err := eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header)
		check(fmt.Sprintf("ACCEPT (blobGasUsed=1179648=9×GAS_PER_BLOB) — err=%v", err),
			err == nil)
	}

	// ── F1.2: Prague block with 0 blobs accepted ──
	fmt.Println("\n[F1.2] Prague block with 0 blobs accepted")
	{
		header := mkHeader(parentLastCancun, t1, 0)
		err := eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header)
		check(fmt.Sprintf("ACCEPT (blobGasUsed=0) — err=%v", err), err == nil)
	}

	// ── F1.3: Prague block with 6 blobs (Cancun-era max) accepted ──
	fmt.Println("\n[F1.3] Prague block with 6 blobs (legal under Prague) accepted")
	{
		header := mkHeader(parentLastCancun, t1, 6)
		err := eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header)
		check(fmt.Sprintf("ACCEPT (blobGasUsed=786432=6×GAS_PER_BLOB) — err=%v", err),
			err == nil)
	}

	// ── F2.1 priority: Prague block with 10 blobs rejected ──
	fmt.Println("\n[F2.1 priority] Prague block with 10 blobs (above Prague max) rejected")
	{
		header := mkHeader(parentLastCancun, t1, 10)
		err := eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header)
		check(fmt.Sprintf("REJECT \"exceeds maximum allowance\" (got: %v)", err),
			err != nil)
	}

	// ── F2.2 priority: Cancun block with 7 blobs rejected ──
	fmt.Println("\n[F2.2 priority] Cancun block with 7 blobs (above Cancun max) rejected")
	{
		// Build at last-Cancun timestamp.
		header := mkHeader(parentDeepCancun, t1-12, 7)
		err := eip4844.VerifyEIP4844Header(&cfg, parentDeepCancun, header)
		check(fmt.Sprintf("REJECT (Cancun cap=786432; got: %v)", err),
			err != nil)
	}

	// ── F2.3: Cancun block with 6 blobs accepted ──
	fmt.Println("\n[F2.3] Cancun block with 6 blobs (= Cancun max) accepted")
	{
		header := mkHeader(parentDeepCancun, t1-12, 6)
		err := eip4844.VerifyEIP4844Header(&cfg, parentDeepCancun, header)
		check(fmt.Sprintf("ACCEPT (blobGasUsed=786432) — err=%v", err), err == nil)
	}

	// ── F2.5: blobGasUsed not multiple of GAS_PER_BLOB rejected ──
	fmt.Println("\n[F2.5] blobGasUsed not a multiple of GAS_PER_BLOB rejected")
	{
		bogus := uint64(200000) // not divisible by 131072
		excess := eip4844.CalcExcessBlobGas(&cfg, parentLastCancun, t1)
		header := &types.Header{
			Number:        new(big.Int).Add(parentLastCancun.Number, big.NewInt(1)),
			Time:          t1,
			BlobGasUsed:   &bogus,
			ExcessBlobGas: &excess,
		}
		err := eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header)
		check(fmt.Sprintf("REJECT \"not a multiple of blob gas per blob\" (got: %v)", err),
			err != nil)
	}

	// ── F4.1 priority: Cancun-at-(pragueTime-1) with 9 blobs rejected ──
	fmt.Println("\n[F4.1 priority] Cancun block (time=pragueTime-1) with 9 blobs rejected")
	{
		// Build at t1-12 (still Cancun) with 9 blobs.
		header := mkHeader(parentDeepCancun, t1-12, 9)
		err := eip4844.VerifyEIP4844Header(&cfg, parentDeepCancun, header)
		check(fmt.Sprintf("REJECT (Cancun max=6; got: %v)", err), err != nil)
		// Demonstrate that the SAME blob count at PRAGUE time accepts.
		err = eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, mkHeader(parentLastCancun, t1, 9))
		check(fmt.Sprintf("ACCEPT same 9 blobs at Prague timestamp (got: %v)", err),
			err == nil)
	}

	// ── F3.1 priority: first Prague block with 9 blobs accepted ──
	fmt.Println("\n[F3.1 priority] First Prague block (parent: last Cancun) with 9 blobs accepted")
	{
		header := mkHeader(parentLastCancun, t1, 9)
		err := eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header)
		check(fmt.Sprintf("ACCEPT (boundary handles both new max + new target atomically) — err=%v", err),
			err == nil)
	}

	// ── F3.2: sequence test ─────────────────
	fmt.Println("\n[F3.2] Sequence: last Cancun (6 blobs) → first Prague (9 blobs) — both validate")
	{
		// Last Cancun: 6 blobs.
		hdrCancun := mkHeader(parentDeepCancun, t1-12, 6)
		errCancun := eip4844.VerifyEIP4844Header(&cfg, parentDeepCancun, hdrCancun)
		check(fmt.Sprintf("last Cancun (6 blobs) — err=%v", errCancun), errCancun == nil)

		// First Prague: 9 blobs.
		// Use parent = our just-validated Cancun header.
		hdrPrague := mkHeader(hdrCancun, t1, 9)
		errPrague := eip4844.VerifyEIP4844Header(&cfg, hdrCancun, hdrPrague)
		check(fmt.Sprintf("first Prague (9 blobs) — err=%v", errPrague), errPrague == nil)
	}

	// ── boundary-aware MaxBlobsPerBlock at exact pragueTime ──
	fmt.Println("\n[boundary] MaxBlobsPerBlock(t1) = 9 (Prague active inclusively at pragueTime)")
	{
		check(fmt.Sprintf("MaxBlobsPerBlock(t1) = 9 (got %d)",
			eip4844.MaxBlobsPerBlock(&cfg, t1)),
			eip4844.MaxBlobsPerBlock(&cfg, t1) == 9)
		check(fmt.Sprintf("MaxBlobsPerBlock(t1-1) = 6 (got %d)",
			eip4844.MaxBlobsPerBlock(&cfg, t1-1)),
			eip4844.MaxBlobsPerBlock(&cfg, t1-1) == 6)
	}

	// ── max gas exact boundary: 9 × GAS_PER_BLOB and 9 × +1 ──
	fmt.Println("\n[exact boundary] 9 × GAS_PER_BLOB accepted; +1 above rejected (multiple-of check)")
	{
		// 9 × 131072 = 1179648 (accepted at Prague).
		header := mkHeader(parentLastCancun, t1, 9)
		err := eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header)
		check("9 × GAS_PER_BLOB (= 1179648) accepted", err == nil)
		// 1179649 (= 9×131072 + 1): not a multiple → rejected.
		bogus := uint64(1179649)
		excess := eip4844.CalcExcessBlobGas(&cfg, parentLastCancun, t1)
		header2 := &types.Header{
			Number:        new(big.Int).Add(parentLastCancun.Number, big.NewInt(1)),
			Time:          t1,
			BlobGasUsed:   &bogus,
			ExcessBlobGas: &excess,
		}
		err = eip4844.VerifyEIP4844Header(&cfg, parentLastCancun, header2)
		check(fmt.Sprintf("1179649 rejected (not a multiple) — err=%v", err),
			err != nil)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
