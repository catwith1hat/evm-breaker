// check_gas_used_formula.go — empirical anchor for item
// #114's per-tx gasUsed audit: refund cap (EIP-3529) +
// floor (EIP-7623) + composition formula `gasUsed =
// max(floor, gasSpent - refund)`.
//
// Strategy: drive geth's live `core.FloorDataGas` and
// `params.RefundQuotientEIP3529` against an inlined verbatim
// re-statement of the geth formula:
//
//   refund   = min(stateRefund, gasSpent / 5)
//   floor    = core.FloorDataGas(prague-rules, data)
//   gasUsed  = max(floor, gasSpent - refund)
//
// Cumulative-gas-used accumulation is verified across a
// synthetic block of varying tx shapes.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/114/probe/check_gas_used_formula.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/params"
)

// computeGasUsed mirrors the spec-mandated per-tx gasUsed
// formula at Prague.
func computeGasUsed(gasSpent, stateRefund, floor uint64) uint64 {
	cap := gasSpent / params.RefundQuotientEIP3529
	refund := stateRefund
	if cap < refund {
		refund = cap
	}
	postRefund := gasSpent - refund
	if postRefund < floor {
		return floor
	}
	return postRefund
}

func pragueRules() params.Rules {
	cfg := params.MainnetChainConfig
	cfgPragueTime := uint64(0)
	cfg.PragueTime = &cfgPragueTime
	// Use a recent block + timestamp; merged.
	return cfg.Rules(big.NewInt(20_000_000), true, 1<<31)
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

	rules := pragueRules()
	if !rules.IsPrague {
		fmt.Println("FATAL: rules.IsPrague is false; cannot exercise EIP-7623")
		os.Exit(2)
	}

	// ── precondition: refund quotient = 5 ────────
	fmt.Println("[precondition] params.RefundQuotientEIP3529 = 5")
	check(fmt.Sprintf("RefundQuotientEIP3529 = %d", params.RefundQuotientEIP3529),
		params.RefundQuotientEIP3529 == 5)
	check(fmt.Sprintf("legacy RefundQuotient = 2 (= %d)", params.RefundQuotient),
		params.RefundQuotient == 2)

	// ── floor formula sanity ─────────────────────
	fmt.Println("\n[floor] core.FloorDataGas vs hand calc")
	{
		// no data → floor = TxGas = 21000.
		floor, err := core.FloorDataGas(rules, nil)
		check(fmt.Sprintf("floor(nil) = TxGas = %d (got %d, err=%v)",
			params.TxGas, floor, err),
			err == nil && floor == params.TxGas)

		// 100 nonzero bytes → floor =
		//   TxGas + (nz * TxTokenPerNonZeroByte + z) * TxCostFloorPerToken
		//        = 21000 + (100 * 4 + 0) * 10
		//        = 21000 + 4000 = 25000.
		data := make([]byte, 100)
		for i := range data {
			data[i] = byte(i + 1) // ensure nonzero
		}
		want := params.TxGas + uint64(100)*params.TxTokenPerNonZeroByte*params.TxCostFloorPerToken
		floor, err = core.FloorDataGas(rules, data)
		check(fmt.Sprintf("floor(100 nz bytes) = %d (got %d, err=%v)",
			want, floor, err),
			err == nil && floor == want)

		// 1024 nonzero bytes → floor = 21000 + 1024*4*10 = 61960.
		data2 := make([]byte, 1024)
		for i := range data2 {
			data2[i] = byte(i%255 + 1)
		}
		floor, err = core.FloorDataGas(rules, data2)
		check(fmt.Sprintf("floor(1024 nz bytes) = 61960 (got %d, err=%v)", floor, err),
			err == nil && floor == 61960)

		// 50 zero + 50 nonzero → floor =
		//   21000 + (50*4 + 50)*10 = 21000 + 2500 = 23500.
		data3 := make([]byte, 100)
		for i := 0; i < 50; i++ {
			data3[50+i] = byte(i + 1)
		}
		floor, err = core.FloorDataGas(rules, data3)
		check(fmt.Sprintf("floor(50 zero + 50 nz) = 23500 (got %d, err=%v)", floor, err),
			err == nil && floor == 23500)
	}

	// ── T1.1 canonical 21000 ────────────────────
	fmt.Println("\n[T1.1] canonical 21000-gas tx, no refund, no data")
	{
		floor, _ := core.FloorDataGas(rules, nil)
		got := computeGasUsed(21000, 0, floor)
		check(fmt.Sprintf("gasUsed = 21000 (got %d)", got), got == 21000)
	}

	// ── T1.2 refund < spent/5: applied fully ────
	fmt.Println("\n[T1.2] refund < gasSpent/5: applied fully")
	{
		// gasSpent = 100_000, refund = 5_000 (cap = 20_000).
		floor, _ := core.FloorDataGas(rules, nil)
		got := computeGasUsed(100_000, 5_000, floor)
		want := uint64(100_000 - 5_000)
		check(fmt.Sprintf("gasUsed = 95000 (got %d)", got), got == want)
	}

	// ── T1.3 refund > spent/5: capped ──────────
	fmt.Println("\n[T1.3] refund > gasSpent/5: capped at gasSpent/5")
	{
		// gasSpent = 100_000, refund = 50_000 (cap = 20_000).
		floor, _ := core.FloorDataGas(rules, nil)
		got := computeGasUsed(100_000, 50_000, floor)
		// Cap = 100_000 / 5 = 20_000; gasUsed = 100_000 - 20_000 = 80_000.
		check(fmt.Sprintf("gasUsed = 80000 (got %d) — refund capped at gasSpent/5", got),
			got == 80_000)
	}

	// ── T1.4 floor binds (data > 0, low spent) ──
	fmt.Println("\n[T1.4] floor binds: calldata-heavy tx with low gasSpent")
	{
		// 100 nonzero bytes → floor = 25000.
		// gasSpent = 22000 (slightly above TxGas), no refund.
		// post-refund = 22000 < floor=25000 → gasUsed = 25000.
		data := make([]byte, 100)
		for i := range data {
			data[i] = byte(i + 1)
		}
		floor, _ := core.FloorDataGas(rules, data)
		got := computeGasUsed(22000, 0, floor)
		check(fmt.Sprintf("gasUsed = 25000 (= floor; got %d, floor=%d)", got, floor),
			got == floor && floor == 25000)
	}

	// ── T2.1 priority: calldata-heavy with full refund ──
	fmt.Println("\n[T2.1 priority] calldata-heavy + full refund: floor still binds")
	{
		// 1024 nonzero → floor = 61960.
		// gasSpent = 100_000, refund cap = 20_000.
		// post-refund = 100_000 - 20_000 = 80_000.
		// Wait, 80_000 > 61960, so floor doesn't bind here.
		// Use bigger refund / smaller spent. Try gasSpent=70_000, refund=15_000.
		// cap = 70_000/5 = 14_000. post-refund = 70_000 - 14_000 = 56_000.
		// 56_000 < floor=61960 → gasUsed = 61960.
		data := make([]byte, 1024)
		for i := range data {
			data[i] = byte(i%255 + 1)
		}
		floor, _ := core.FloorDataGas(rules, data)
		got := computeGasUsed(70_000, 15_000, floor)
		check(fmt.Sprintf("gasUsed = 61960 (= floor; got %d, floor=%d)", got, floor),
			got == floor && floor == 61960)
		// Sanity: sub-floor pre-refund ALSO binds at floor.
		got = computeGasUsed(50_000, 0, floor)
		check(fmt.Sprintf("gasUsed = 61960 (= floor; gasSpent=50_000 < floor; got %d)", got),
			got == 61960)
	}

	// ── T2.2 boundary: spent - refund == floor ─
	fmt.Println("\n[T2.2 boundary] gasSpent - refund == floor exactly")
	{
		data := make([]byte, 100)
		for i := range data {
			data[i] = byte(i + 1)
		}
		floor, _ := core.FloorDataGas(rules, data)
		// Pick gasSpent and refund so spent-refund == floor exactly.
		// spent = 31250, refund = 6250 (cap = 6250 = 31250/5). 31250-6250 = 25000 = floor.
		got := computeGasUsed(31250, 6250, floor)
		check(fmt.Sprintf("at boundary spent-refund == floor: gasUsed = floor = %d (got %d)",
			floor, got), got == floor)
	}

	// ── T2.3 cumulative accumulation ──────────
	fmt.Println("\n[T2.3] cumulative gasUsed accumulation across 5 txs")
	{
		type tx struct {
			gasSpent, stateRefund uint64
			data                  []byte
		}
		txs := []tx{
			{21000, 0, nil},                                   // 21000
			{50_000, 0, nil},                                  // 50_000
			{100_000, 50_000, nil},                            // 80_000 (refund capped at 20_000)
			{22000, 0, fillNz(100)},                           // 25000 (floor binds)
			{70_000, 15_000, fillNz(1024)},                    // 61960 (floor binds)
		}
		want := []uint64{21000, 50_000, 80_000, 25000, 61960}
		var cum uint64
		for i, t := range txs {
			floor, _ := core.FloorDataGas(rules, t.data)
			got := computeGasUsed(t.gasSpent, t.stateRefund, floor)
			cum += got
			check(fmt.Sprintf("tx[%d] gasUsed = %d (got %d)", i, want[i], got),
				got == want[i])
		}
		expectedCum := uint64(21000 + 50_000 + 80_000 + 25000 + 61960)
		check(fmt.Sprintf("cumulativeGasUsed = %d (got %d)", expectedCum, cum),
			cum == expectedCum)
	}

	// ── ordering invariant: refund-then-floor ─
	fmt.Println("\n[invariant] refund applied BEFORE floor — order matters")
	{
		// Counter-example: if floor were applied BEFORE refund,
		// the result would be different in some cases.
		// Spec order: post = max(floor, spent - refund).
		// Wrong order: post = max(floor, spent) - refund.
		// With spent=22000, refund=5000, floor=25000:
		//   spec:  max(25000, 22000-5000) = max(25000, 17000) = 25000
		//   wrong: max(25000, 22000) - 5000 = 25000 - 5000 = 20000
		// They differ → ordering matters.
		data := fillNz(100)
		floor, _ := core.FloorDataGas(rules, data)
		spec := computeGasUsed(22000, 5000, floor)
		wrong := uint64(25000)
		if 22000 > floor {
			wrong = 22000
		}
		// Apply refund cap to wrong's post-max value.
		wrongCap := wrong / params.RefundQuotientEIP3529
		var wrongRefund uint64
		if 5000 < wrongCap {
			wrongRefund = 5000
		} else {
			wrongRefund = wrongCap
		}
		wrong -= wrongRefund
		check(fmt.Sprintf("spec gasUsed=25000 (got %d); wrong-order gasUsed=%d (different)",
			spec, wrong),
			spec == 25000 && spec != wrong)
	}

	// ── exhaustive sanity: refund cap exact ──
	fmt.Println("\n[exhaustive] refund cap is `gasSpent / 5` exactly (integer division)")
	{
		for _, spent := range []uint64{21000, 50_000, 100_000, 250_000, 1_000_000} {
			cap := spent / 5
			// stateRefund = cap+1 → applied refund should be cap.
			got := computeGasUsed(spent, cap+1, 0)
			want := spent - cap
			check(fmt.Sprintf("spent=%d: refund cap=%d → gasUsed=%d (got %d)",
				spent, cap, want, got), got == want)
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}

func fillNz(n int) []byte {
	d := make([]byte, n)
	for i := range d {
		d[i] = byte(i%255 + 1)
	}
	return d
}
