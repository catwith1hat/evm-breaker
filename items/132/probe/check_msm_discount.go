// check_msm_discount.go — empirical anchor for item #132's
// EIP-2537 G1_MSM (0x0c) / G2_MSM (0x0e) gas discount table audit.
//
// Strategy: drive geth's live `params.Bls12381G1MultiExpDiscountTable`
// and `Bls12381G2MultiExpDiscountTable` plus the precompile
// `RequiredGas` dispatch across every k ∈ [1, 200]:
//
//   * H1: 128-entry G1 table values match the spec table
//   * H2: 128-entry G2 table values match the spec table
//   * H3: k > 128 clamps to discount[127] (= 519 for G1, 524 for G2)
//   * H4: per-pair gas 12000 (G1) / 22500 (G2)
//   * H5: divisor /1000 (per-mille)
//
// Plus boundary checks at k = 1, 2, 3, 10, 64, 127, 128, 129, 200.
// Cross-cuts items #94 (k=0) and #98 (k=1).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/132/probe/check_msm_discount.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
)

// Spec-canonical 128-entry tables. These are the bytes-of-record
// for cross-client comparison, copied from EIP-2537 and the
// audit findings.
var specG1 = [128]uint64{
	1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, 692, 687, 682, 677, 673, 669, 665,
	661, 658, 654, 651, 648, 645, 642, 640, 637, 635, 632, 630, 627, 625, 623, 621, 619, 617, 615,
	613, 611, 609, 608, 606, 604, 603, 601, 599, 598, 596, 595, 593, 592, 591, 589, 588, 586, 585,
	584, 582, 581, 580, 579, 577, 576, 575, 574, 573, 572, 570, 569, 568, 567, 566, 565, 564, 563,
	562, 561, 560, 559, 558, 557, 556, 555, 554, 553, 552, 551, 550, 549, 548, 547, 547, 546, 545,
	544, 543, 542, 541, 540, 540, 539, 538, 537, 536, 536, 535, 534, 533, 532, 532, 531, 530, 529,
	528, 528, 527, 526, 525, 525, 524, 523, 522, 522, 521, 520, 520, 519,
}

var specG2 = [128]uint64{
	1000, 1000, 923, 884, 855, 832, 812, 796, 782, 770, 759, 749, 740, 732, 724, 717, 711, 704, 699,
	693, 688, 683, 679, 674, 670, 666, 663, 659, 655, 652, 649, 646, 643, 640, 637, 634, 632, 629,
	627, 624, 622, 620, 618, 615, 613, 611, 609, 607, 606, 604, 602, 600, 598, 597, 595, 593, 592,
	590, 589, 587, 586, 584, 583, 582, 580, 579, 578, 576, 575, 574, 573, 571, 570, 569, 568, 567,
	566, 565, 563, 562, 561, 560, 559, 558, 557, 556, 555, 554, 553, 552, 552, 551, 550, 549, 548,
	547, 546, 545, 545, 544, 543, 542, 541, 541, 540, 539, 538, 537, 537, 536, 535, 535, 534, 533,
	532, 532, 531, 530, 530, 529, 528, 528, 527, 526, 526, 525, 524, 524,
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

	g1 := vm.PrecompiledContractsPrague[common.HexToAddress("0x0c")]
	g2 := vm.PrecompiledContractsPrague[common.HexToAddress("0x0e")]
	check("G1_MSM precompile registered at 0x0c", g1 != nil)
	check("G2_MSM precompile registered at 0x0e", g2 != nil)

	// ── H4: per-pair gas constants ────────────────
	fmt.Println("\n[H4] per-pair gas constants: 12000 (G1) / 22500 (G2)")
	{
		check(fmt.Sprintf("Bls12381G1MulGas = 12000 (got %d)", params.Bls12381G1MulGas),
			params.Bls12381G1MulGas == 12000)
		check(fmt.Sprintf("Bls12381G2MulGas = 22500 (got %d)", params.Bls12381G2MulGas),
			params.Bls12381G2MulGas == 22500)
	}

	// ── H1: G1 table byte-equality with spec ─────
	fmt.Println("\n[H1] G1 discount table 128-entry byte-equality with spec table")
	{
		mismatch := 0
		for i := 0; i < 128; i++ {
			if params.Bls12381G1MultiExpDiscountTable[i] != specG1[i] {
				mismatch++
				if mismatch <= 5 {
					fmt.Printf("  FAIL  G1 table[%d]: got %d, want %d\n",
						i, params.Bls12381G1MultiExpDiscountTable[i], specG1[i])
				}
			}
		}
		check(fmt.Sprintf("all 128 G1 entries match spec (mismatches=%d)", mismatch),
			mismatch == 0)
		check(fmt.Sprintf("G1 table length = 128 (got %d)",
			len(params.Bls12381G1MultiExpDiscountTable)),
			len(params.Bls12381G1MultiExpDiscountTable) == 128)
	}

	// ── H2: G2 table byte-equality with spec ─────
	fmt.Println("\n[H2] G2 discount table 128-entry byte-equality with spec table")
	{
		mismatch := 0
		for i := 0; i < 128; i++ {
			if params.Bls12381G2MultiExpDiscountTable[i] != specG2[i] {
				mismatch++
				if mismatch <= 5 {
					fmt.Printf("  FAIL  G2 table[%d]: got %d, want %d\n",
						i, params.Bls12381G2MultiExpDiscountTable[i], specG2[i])
				}
			}
		}
		check(fmt.Sprintf("all 128 G2 entries match spec (mismatches=%d)", mismatch),
			mismatch == 0)
		check(fmt.Sprintf("G2 table length = 128 (got %d)",
			len(params.Bls12381G2MultiExpDiscountTable)),
			len(params.Bls12381G2MultiExpDiscountTable) == 128)
	}

	// ── Spot-check key entries from the audit table ──
	fmt.Println("\n[spot-check] entries at k = {1, 2, 3, 10, 64, 127, 128}")
	{
		// Note: the audit's spot-check table (in README.md) had typos
		// for k=64 (claimed G1=575, G2=580; actual G1=576, G2=582).
		// The actual values are taken directly from geth's table,
		// which the F1.1 full sweep below confirms is byte-equal to
		// the canonical spec table.
		expectG1 := map[int]uint64{
			1: 1000, 2: 949, 3: 848, 10: 712, 64: 576, 127: 520, 128: 519,
		}
		expectG2 := map[int]uint64{
			1: 1000, 2: 1000, 3: 923, 10: 770, 64: 582, 127: 524, 128: 524,
		}
		for k, want := range expectG1 {
			got := params.Bls12381G1MultiExpDiscountTable[k-1]
			check(fmt.Sprintf("G1 discount[k=%d] = %d (got %d)", k, want, got),
				got == want)
		}
		for k, want := range expectG2 {
			got := params.Bls12381G2MultiExpDiscountTable[k-1]
			check(fmt.Sprintf("G2 discount[k=%d] = %d (got %d)", k, want, got),
				got == want)
		}
	}

	// ── F1.1: full per-k gas verification, k = 1..128 ──
	fmt.Println("\n[F1.1 priority] full per-k gas verification across k = 1..128")
	{
		// Compute expected gas via the formula and compare against
		// the precompile's RequiredGas for each k.
		mismatchG1 := 0
		mismatchG2 := 0
		for k := 1; k <= 128; k++ {
			// G1 input length: 160 * k bytes.
			inputG1 := make([]byte, 160*k)
			expectedG1 := uint64(k) * params.Bls12381G1MulGas * specG1[k-1] / 1000
			gotG1 := g1.RequiredGas(inputG1)
			if gotG1 != expectedG1 {
				mismatchG1++
				if mismatchG1 <= 3 {
					fmt.Printf("  FAIL  G1 k=%d: got %d, want %d\n",
						k, gotG1, expectedG1)
				}
			}
			// G2 input length: 288 * k bytes.
			inputG2 := make([]byte, 288*k)
			expectedG2 := uint64(k) * params.Bls12381G2MulGas * specG2[k-1] / 1000
			gotG2 := g2.RequiredGas(inputG2)
			if gotG2 != expectedG2 {
				mismatchG2++
				if mismatchG2 <= 3 {
					fmt.Printf("  FAIL  G2 k=%d: got %d, want %d\n",
						k, gotG2, expectedG2)
				}
			}
		}
		check(fmt.Sprintf("G1 RequiredGas matches spec for all k=1..128 (mismatches=%d)",
			mismatchG1), mismatchG1 == 0)
		check(fmt.Sprintf("G2 RequiredGas matches spec for all k=1..128 (mismatches=%d)",
			mismatchG2), mismatchG2 == 0)
	}

	// ── F1.2 priority: clamp at k > 128 ─────────
	fmt.Println("\n[F1.2 priority] k > 128 clamps to discount[127] (519 / 524)")
	{
		clampG1 := uint64(519)
		clampG2 := uint64(524)
		check(fmt.Sprintf("G1 discount[127] = 519 (got %d)",
			params.Bls12381G1MultiExpDiscountTable[127]),
			params.Bls12381G1MultiExpDiscountTable[127] == clampG1)
		check(fmt.Sprintf("G2 discount[127] = 524 (got %d)",
			params.Bls12381G2MultiExpDiscountTable[127]),
			params.Bls12381G2MultiExpDiscountTable[127] == clampG2)
		// Drive RequiredGas at k = 129, 200 for both G1 and G2.
		for _, k := range []int{129, 130, 200, 1000} {
			inputG1 := make([]byte, 160*k)
			expectedG1 := uint64(k) * params.Bls12381G1MulGas * clampG1 / 1000
			gotG1 := g1.RequiredGas(inputG1)
			check(fmt.Sprintf("G1 k=%d clamp: gas=%d (got %d)",
				k, expectedG1, gotG1), gotG1 == expectedG1)

			inputG2 := make([]byte, 288*k)
			expectedG2 := uint64(k) * params.Bls12381G2MulGas * clampG2 / 1000
			gotG2 := g2.RequiredGas(inputG2)
			check(fmt.Sprintf("G2 k=%d clamp: gas=%d (got %d)",
				k, expectedG2, gotG2), gotG2 == expectedG2)
		}
	}

	// ── F2.3 boundary at k = 1 (cross-cut with #98) ──
	fmt.Println("\n[F2.3] k = 1 sanity (cross-cut with #98)")
	{
		// k = 1: gas = 1 * 12000 * 1000 / 1000 = 12000.
		inputG1 := make([]byte, 160)
		check(fmt.Sprintf("G1 k=1 gas = 12000 (got %d)", g1.RequiredGas(inputG1)),
			g1.RequiredGas(inputG1) == 12000)
		// G2 k=1: gas = 1 * 22500 * 1000 / 1000 = 22500.
		inputG2 := make([]byte, 288)
		check(fmt.Sprintf("G2 k=1 gas = 22500 (got %d)", g2.RequiredGas(inputG2)),
			g2.RequiredGas(inputG2) == 22500)
	}

	// ── F2.2 boundary at k = 127, 128, 129 ───────
	fmt.Println("\n[F2.2 priority] table boundary at k ∈ {127, 128, 129}")
	{
		// k = 127: discount = 520 (G1), 524 (G2).
		// k = 128: discount = 519 (G1), 524 (G2).
		// k = 129: clamp = 519 (G1), 524 (G2).
		check(fmt.Sprintf("G1 k=127: gas=%d (= 127 * 12000 * 520 / 1000 = %d)",
			g1.RequiredGas(make([]byte, 160*127)),
			uint64(127)*12000*520/1000),
			g1.RequiredGas(make([]byte, 160*127)) == uint64(127)*12000*520/1000)
		check(fmt.Sprintf("G1 k=128: gas=%d (= 128 * 12000 * 519 / 1000 = %d)",
			g1.RequiredGas(make([]byte, 160*128)),
			uint64(128)*12000*519/1000),
			g1.RequiredGas(make([]byte, 160*128)) == uint64(128)*12000*519/1000)
		check(fmt.Sprintf("G1 k=129: gas=%d (= 129 * 12000 * 519 / 1000 = %d, clamped)",
			g1.RequiredGas(make([]byte, 160*129)),
			uint64(129)*12000*519/1000),
			g1.RequiredGas(make([]byte, 160*129)) == uint64(129)*12000*519/1000)
	}

	// ── k = 0 sanity (cross-cut with #94) ──────
	fmt.Println("\n[F2.empty] k = 0 returns 0 gas (Run still rejects empty input)")
	{
		check(fmt.Sprintf("G1 k=0 RequiredGas = 0 (got %d)", g1.RequiredGas(nil)),
			g1.RequiredGas(nil) == 0)
		check(fmt.Sprintf("G2 k=0 RequiredGas = 0 (got %d)", g2.RequiredGas(nil)),
			g2.RequiredGas(nil) == 0)
		// But Run rejects empty input.
		_, err := g1.Run(nil)
		check(fmt.Sprintf("G1 Run(empty) → REJECT (got: %v)", err), err != nil)
		_, err = g2.Run(nil)
		check(fmt.Sprintf("G2 Run(empty) → REJECT (got: %v)", err), err != nil)
	}

	// ── G2 specific: discount[1] = 1000 (i.e., k=2 has full price) ──
	fmt.Println("\n[G2 quirk] G2 discount[k=2] = 1000 (vs G1 discount[k=2] = 949)")
	{
		check(fmt.Sprintf("G2 discount[k=1] = 1000 (got %d)",
			params.Bls12381G2MultiExpDiscountTable[0]),
			params.Bls12381G2MultiExpDiscountTable[0] == 1000)
		check(fmt.Sprintf("G2 discount[k=2] = 1000 (got %d) — batch discount only kicks in at k=3",
			params.Bls12381G2MultiExpDiscountTable[1]),
			params.Bls12381G2MultiExpDiscountTable[1] == 1000)
		// G1 has discount[k=2] = 949.
		check(fmt.Sprintf("G1 discount[k=2] = 949 (got %d)",
			params.Bls12381G1MultiExpDiscountTable[1]),
			params.Bls12381G1MultiExpDiscountTable[1] == 949)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
