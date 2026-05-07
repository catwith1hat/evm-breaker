// check_refund_cap.go — empirical anchor for item #55's structural
// claims about the EIP-3529 refund cap and the EIP-7702 12500-per-
// existing-authority credit. Verifies, at the current Fusaka go-ethereum
// checkout:
//
//   1. Load-bearing constants:
//        params.RefundQuotientEIP3529 == 5
//        params.TxAuthTupleGas == 12500
//        params.CallNewAccountGas == 25000
//        params.SstoreClearsScheduleRefundEIP3529 == 4800
//      (CallNewAccountGas - TxAuthTupleGas == 12500, matching the
//      `state.AddRefund(...)` post in state_transition.go:654.)
//
//   2. Cap formula on canonical tuples:
//        actualRefund = min(executionRefund, gasUsedBeforeRefund / 5)
//      Tests the cap-binding case (refund > spent/5), the cap-non-
//      binding case (refund <= spent/5), and zero-refund / zero-spent
//      edges.
//
//   3. Cap formula composed with the EIP-7623 floor:
//        gasUsed = max(floor, gasUsedBeforeRefund - actualRefund)
//      Tests the floor-binding case (refund would push gasUsed below
//      floor → floor clamps upward) and the floor-non-binding case.
//
// Item #55's structural review confirmed every client implements the
// formula above; this probe validates the constants and the formula
// against geth's params package and reproduces the arithmetic that
// geth's calcRefund / Prague floor branch performs.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/055/probe/check_refund_cap.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/params"
)

func main() {
	failures := 0
	checks := 0

	// ── (1) Constant validation ────────────────────────────────────
	fmt.Println("[1] EIP-3529 / EIP-7702 / floor constants")
	type konst struct {
		name string
		got  uint64
		want uint64
	}
	for _, c := range []konst{
		{"params.RefundQuotientEIP3529", params.RefundQuotientEIP3529, 5},
		{"params.TxAuthTupleGas", params.TxAuthTupleGas, 12500},
		{"params.CallNewAccountGas", params.CallNewAccountGas, 25000},
		{"CallNewAccountGas - TxAuthTupleGas (EIP-7702 existing-authority refund)",
			params.CallNewAccountGas - params.TxAuthTupleGas, 12500},
		{"params.SstoreClearsScheduleRefundEIP3529", params.SstoreClearsScheduleRefundEIP3529, 4800},
		{"params.RefundQuotient (pre-London)", params.RefundQuotient, 2},
	} {
		checks++
		ok := c.got == c.want
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  %s = %d (want %d)\n", mark, c.name, c.got, c.want)
	}

	// ── (2) Cap formula on canonical tuples ────────────────────────
	fmt.Println("\n[2] cap formula  actualRefund = min(refund, spent / 5)")
	type capCase struct {
		name   string
		spent  uint64
		refund uint64
		want   uint64 // expected actualRefund
	}
	for _, c := range []capCase{
		{"cap binding: refund > spent/5",
			100_000, 30_000, 20_000}, // 100000/5 = 20000 < refund, cap binds
		{"cap not binding: refund < spent/5",
			100_000, 5_000, 5_000},
		{"cap exactly at refund",
			100_000, 20_000, 20_000},
		{"zero spent",
			0, 12500, 0},
		{"zero refund",
			100_000, 0, 0},
		{"single SSTORE clear post-3529 with 100K spent",
			100_000, params.SstoreClearsScheduleRefundEIP3529, 4800}, // 4800 < 20000
		{"single EIP-7702 existing-authority credit with 60K spent",
			60_000, params.CallNewAccountGas - params.TxAuthTupleGas, 12000}, // 60000/5 = 12000 < 12500, cap binds
		{"five SSTORE clears with 200K spent (4800*5 = 24000 < 200000/5 = 40000)",
			200_000, 5 * params.SstoreClearsScheduleRefundEIP3529, 24_000},
	} {
		checks++
		got := c.refund
		cap := c.spent / params.RefundQuotientEIP3529
		if got > cap {
			got = cap
		}
		ok := got == c.want
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  spent=%d refund=%d → actual=%d (want %d)  [%s]\n",
			mark, c.spent, c.refund, got, c.want, c.name)
	}

	// ── (3) Floor composition (EIP-7623 / Prague+) ─────────────────
	// gasUsed = max(floor, spent - actualRefund)
	fmt.Println("\n[3] floor composition  gasUsed = max(floor, spent - actualRefund)")
	type floorCase struct {
		name   string
		spent  uint64
		refund uint64
		floor  uint64
		want   uint64
	}
	for _, c := range []floorCase{
		{"floor binding: refund would push below",
			100_000, 30_000, 90_000, 90_000}, // capped refund 20000, post-refund 80000 < floor 90000
		{"floor not binding",
			100_000, 30_000, 50_000, 80_000},
		{"floor == post-refund",
			100_000, 30_000, 80_000, 80_000},
		{"refund cap ≥ post-refund-floor (refund 0 doesn't help)",
			100_000, 0, 75_000, 100_000}, // no refund; gasUsed = 100000 > floor 75000
	} {
		checks++
		actualRefund := c.refund
		cap := c.spent / params.RefundQuotientEIP3529
		if actualRefund > cap {
			actualRefund = cap
		}
		postRefund := c.spent - actualRefund
		gasUsed := postRefund
		if gasUsed < c.floor {
			gasUsed = c.floor
		}
		ok := gasUsed == c.want
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  spent=%d refund=%d floor=%d → gasUsed=%d (want %d)  [%s]\n",
			mark, c.spent, c.refund, c.floor, gasUsed, c.want, c.name)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
