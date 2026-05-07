// check_requests_and_ring.go — empirical anchor for item #59's F3 and
// F5 follow-up vectors:
//
//   F3 (requests-hash sort order + skip-empty-payload):
//     Verify geth's `types.CalcRequestsHash` against a hand-rolled
//     reference for several scenarios — empty list, single entry,
//     multi-entry, skip-empty-payload (len ≤ 1), and order-sensitivity
//     (deposit 0x00 before withdrawal 0x01 before consolidation 0x02).
//
//   F5 (8191-th block ring-buffer wrap):
//     Verify the EIP-2935 slot-index formula `(blockNum - 1) % 8191`
//     wraps correctly across the boundary. The HistoryServeWindow
//     constant is 8191 in geth's params package; this probe locks the
//     arithmetic against the wrap point.
//
// The first probe directly cross-checks geth's CalcRequestsHash output
// against a textbook sha256(sha256(req_i) || ...) reference. The second
// is a constant + arithmetic check that anchors the audit's claim
// about ring-buffer behaviour.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/059/probe/check_requests_and_ring.go
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
)

// referenceRequestsHash is a textbook implementation of EIP-7685's
// requests-hash algorithm: sha256(sha256(req_1) || sha256(req_2) ||
// ... || sha256(req_n)), with len ≤ 1 entries skipped.
func referenceRequestsHash(requests [][]byte) common.Hash {
	outer := sha256.New()
	for _, req := range requests {
		if len(req) <= 1 {
			continue
		}
		inner := sha256.Sum256(req)
		outer.Write(inner[:])
	}
	var out common.Hash
	outer.Sum(out[:0])
	return out
}

func main() {
	failures := 0
	checks := 0

	// ── F3: requests-hash bit-equivalence ────────────────────────
	fmt.Println("[F3] requests-hash bit-equivalence vs textbook sha256(sha256(req_i) || ...)")

	// Build a few representative requests. Type prefix in byte[0]:
	// 0x00 = deposit, 0x01 = withdrawal, 0x02 = consolidation.
	deposit1 := append([]byte{0x00}, []byte("deposit-payload-1")...)
	deposit2 := append([]byte{0x00}, []byte("deposit-payload-2")...)
	withdraw1 := append([]byte{0x01}, []byte("withdrawal-payload-1")...)
	withdraw2 := append([]byte{0x01}, []byte("withdrawal-payload-2")...)
	consol1 := append([]byte{0x02}, []byte("consolidation-payload-1")...)

	// Empty (just a type byte, no data) — must be skipped.
	emptyDeposit := []byte{0x00}
	emptyWithdraw := []byte{0x01}

	scenarios := []struct {
		name string
		reqs [][]byte
	}{
		{"empty list", [][]byte{}},
		{"single deposit", [][]byte{deposit1}},
		{"single withdrawal", [][]byte{withdraw1}},
		{"single consolidation", [][]byte{consol1}},
		{"deposit + withdrawal + consolidation (canonical order)",
			[][]byte{deposit1, withdraw1, consol1}},
		{"two deposits + withdrawal + consolidation",
			[][]byte{deposit1, deposit2, withdraw1, consol1}},
		{"deposit + two withdrawals + consolidation",
			[][]byte{deposit1, withdraw1, withdraw2, consol1}},
		{"only empty entries (must yield same as empty list)",
			[][]byte{emptyDeposit, emptyWithdraw}},
		{"mixed: deposit + empty-withdraw + consolidation (skip empty)",
			[][]byte{deposit1, emptyWithdraw, consol1}},
	}

	for _, sc := range scenarios {
		checks++
		got := types.CalcRequestsHash(sc.reqs)
		want := referenceRequestsHash(sc.reqs)
		ok := got == want
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  %s\n     got=%s\n    want=%s\n",
			mark, sc.name, got.Hex(), want.Hex())
	}

	// Order-sensitivity: hash should differ when the request order changes.
	checks++
	canonical := types.CalcRequestsHash([][]byte{deposit1, withdraw1, consol1})
	swapped := types.CalcRequestsHash([][]byte{withdraw1, deposit1, consol1})
	if canonical != swapped {
		fmt.Printf("  PASS  order matters: canonical(%s) != swapped(%s)\n",
			canonical.Hex()[:16], swapped.Hex()[:16])
	} else {
		failures++
		fmt.Printf("  FAIL  order DID NOT matter (would break consensus)\n")
	}

	// Skip-empty equivalence: [empty, x] same as [x] iff empty has len ≤ 1.
	checks++
	withEmpty := types.CalcRequestsHash([][]byte{emptyDeposit, withdraw1, emptyWithdraw, consol1})
	withoutEmpty := types.CalcRequestsHash([][]byte{withdraw1, consol1})
	if withEmpty == withoutEmpty {
		fmt.Printf("  PASS  skip-empty equivalence: hash matches without-empty list\n")
	} else {
		failures++
		fmt.Printf("  FAIL  skip-empty equivalence broken (with=%s without=%s)\n",
			withEmpty.Hex()[:16], withoutEmpty.Hex()[:16])
	}

	// Single-byte len == 1 entry is *type-only*, skipped per len ≤ 1 rule.
	// Non-empty len == 2 entry is NOT skipped.
	checks++
	twoByte := types.CalcRequestsHash([][]byte{{0x00, 0xFF}, deposit1})
	withoutTwo := types.CalcRequestsHash([][]byte{deposit1})
	if twoByte != withoutTwo {
		fmt.Printf("  PASS  len=2 entry NOT skipped: hash differs from list-without-it\n")
	} else {
		failures++
		fmt.Printf("  FAIL  len=2 entry was incorrectly skipped\n")
	}

	// ── F5: 8191-th block ring-buffer wrap ───────────────────────
	fmt.Println("\n[F5] EIP-2935 ring-buffer slot index = (blockNum - 1) % 8191")

	// Verify the constant.
	checks++
	if params.HistoryServeWindow == 8191 {
		fmt.Printf("  PASS  params.HistoryServeWindow = %d\n", params.HistoryServeWindow)
	} else {
		failures++
		fmt.Printf("  FAIL  params.HistoryServeWindow = %d (want 8191)\n", params.HistoryServeWindow)
	}

	type slotCase struct {
		blockNum, expectedSlot uint64
	}
	for _, c := range []slotCase{
		{1, 0},          // block 1 → slot 0
		{2, 1},          // block 2 → slot 1
		{8191, 8190},    // last slot before wrap
		{8192, 0},       // first wrap: overwrites block 1's slot
		{8193, 1},       // second wrap entry
		{16382, 8190},   // 2-cycle boundary
		{16383, 0},      // start of 3rd cycle
		{1<<32 - 1, (1<<32 - 2) % 8191}, // u32 max — wrap arithmetic stable
	} {
		checks++
		got := (c.blockNum - 1) % uint64(params.HistoryServeWindow)
		ok := got == c.expectedSlot
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  block=%d → slot=%d (want %d)\n", mark, c.blockNum, got, c.expectedSlot)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		fmt.Fprintln(os.Stderr, "FAIL")
		os.Exit(1)
	}
	_ = hex.EncodeToString // silence import in case of refactor
}
