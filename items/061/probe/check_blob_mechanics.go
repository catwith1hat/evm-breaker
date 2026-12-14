// check_blob_mechanics.go — empirical anchor for item #61's
// EIP-4844/7691/7918/7594/7892 cross-client claims (updated for 2026-12-13
// go-ethereum where DefaultOsakaBlobConfig / BlobScheduleConfig.Osaka were
// removed per EIP-7892 in favor of BPO1..BPO5).
//
// Covers H1 (Cancun/Prague/Osaka/BPO1/BPO2 schedule constants), H2 (canonical
// and EIP-7918 excess_blob_gas derivation), H3 (fake_exponential cross-check
// via BigInt reference, plus extreme-regime bitLen / u128 / U256 / 2^256
// thresholds), H5 (opBlobBaseFee SetFromBig mod-2^256 truncation), and H6
// (Osaka/BPO per-tx 6-blob cap constant).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/061/probe/check_blob_mechanics.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

func canonicalExcess(parentExcess, parentUsed uint64, target int) uint64 {
	combined := parentExcess + parentUsed
	targetGas := uint64(target) * params.BlobTxBlobGasPerBlob
	if combined < targetGas {
		return 0
	}
	return combined - targetGas
}

func fakeExpReference(factor, numerator, denominator *big.Int) *big.Int {
	output := new(big.Int)
	accum := new(big.Int).Mul(factor, denominator)
	for i := int64(1); accum.Sign() > 0; i++ {
		output.Add(output, accum)
		accum.Mul(accum, numerator)
		accum.Div(accum, denominator)
		accum.Div(accum, big.NewInt(i))
	}
	return output.Div(output, denominator)
}

func referenceBlobBaseFee(excessBlobGas, updateFraction uint64) *big.Int {
	return fakeExpReference(
		big.NewInt(1),
		new(big.Int).SetUint64(excessBlobGas),
		new(big.Int).SetUint64(updateFraction),
	)
}

func ptrU64(v uint64) *uint64 { return &v }

func main() {
	failures := 0
	checks := 0

	check := func(name string, ok bool, detail string) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s  [%s]\n", name, detail)
		} else {
			failures++
			fmt.Printf("  FAIL  %s  [%s]\n", name, detail)
		}
	}
	checkConst := func(name string, got, want any) {
		check(name, fmt.Sprintf("%v", got) == fmt.Sprintf("%v", want), fmt.Sprintf("got=%v want=%v", got, want))
	}

	// ── H1: schedule constants (Cancun / Prague / Osaka-inherited / BPO1 / BPO2) ──
	fmt.Println("[H1] schedule constants (2026-12-13 EIP-7892 BPO layout)")
	checkConst("params.BlobTxBlobGasPerBlob", params.BlobTxBlobGasPerBlob, 1<<17)
	checkConst("params.BlobTxMaxBlobs", params.BlobTxMaxBlobs, 6)
	checkConst("params.BlobBaseCost", params.BlobBaseCost, 1<<13)
	checkConst("Cancun.Target", params.DefaultCancunBlobConfig.Target, 3)
	checkConst("Cancun.Max", params.DefaultCancunBlobConfig.Max, 6)
	checkConst("Cancun.UpdateFraction", params.DefaultCancunBlobConfig.UpdateFraction, 3338477)
	checkConst("Prague.Target", params.DefaultPragueBlobConfig.Target, 6)
	checkConst("Prague.Max", params.DefaultPragueBlobConfig.Max, 9)
	checkConst("Prague.UpdateFraction", params.DefaultPragueBlobConfig.UpdateFraction, 5007716)
	checkConst("BPO1.Target", params.DefaultBPO1BlobConfig.Target, 10)
	checkConst("BPO1.Max", params.DefaultBPO1BlobConfig.Max, 15)
	checkConst("BPO1.UpdateFraction", params.DefaultBPO1BlobConfig.UpdateFraction, 8346193)
	checkConst("BPO2.Target", params.DefaultBPO2BlobConfig.Target, 14)
	checkConst("BPO2.Max", params.DefaultBPO2BlobConfig.Max, 21)
	checkConst("BPO2.UpdateFraction", params.DefaultBPO2BlobConfig.UpdateFraction, 11684671)

	cfg := &params.ChainConfig{
		ChainID:     big.NewInt(1),
		LondonBlock: big.NewInt(0),
		BlobScheduleConfig: &params.BlobScheduleConfig{
			Cancun: params.DefaultCancunBlobConfig,
			Prague: params.DefaultPragueBlobConfig,
			BPO1:   params.DefaultBPO1BlobConfig,
			BPO2:   params.DefaultBPO2BlobConfig,
		},
		ShanghaiTime: ptrU64(0),
		CancunTime:   ptrU64(0),
		PragueTime:   ptrU64(0),
		OsakaTime:    ptrU64(100),
		BPO1Time:     ptrU64(200),
		BPO2Time:     ptrU64(300),
	}
	// Osaka inherits Prague's (6, 9) before BPO1 activates.
	checkConst("Osaka inherits Prague Target", eip4844.TargetBlobsPerBlock(cfg, 100), 6)
	checkConst("Osaka inherits Prague Max", eip4844.MaxBlobsPerBlock(cfg, 100), 9)
	checkConst("BPO1 Target", eip4844.TargetBlobsPerBlock(cfg, 200), 10)
	checkConst("BPO1 Max", eip4844.MaxBlobsPerBlock(cfg, 200), 15)
	checkConst("BPO2 Target", eip4844.TargetBlobsPerBlock(cfg, 300), 14)
	checkConst("BPO2 Max", eip4844.MaxBlobsPerBlock(cfg, 300), 21)

	// ── H2: canonical & EIP-7918 excess_blob_gas derivation ──
	fmt.Println("\n[H2] excess_blob_gas derivation (Prague canonical + Osaka EIP-7918)")
	const blobGas = uint64(params.BlobTxBlobGasPerBlob) // 131072
	for _, c := range []struct {
		pE, pU, want uint64
		desc         string
	}{
		{0, 0, 0, "fresh start, no blobs"},
		{0, 6 * blobGas, 0, "fresh + 6 blobs (target met)"},
		{0, 9 * blobGas, 3 * blobGas, "fresh + 9 blobs (max)"},
		{0, 5 * blobGas, 0, "fresh + 5 blobs (under target)"},
		{1 * blobGas, 6 * blobGas, 1 * blobGas, "carryover 1 + 6 blobs"},
		{1 * blobGas, 5 * blobGas, 0, "carryover 1 + 5 blobs"},
		{3 * blobGas, 9 * blobGas, 6 * blobGas, "carryover 3 + 9 blobs"},
	} {
		got := canonicalExcess(c.pE, c.pU, 6)
		check(fmt.Sprintf("Prague pE=%d pU=%d", c.pE, c.pU), got == c.want, fmt.Sprintf("got=%d want=%d (%s)", got, c.want, c.desc))
	}

	// Osaka EIP-7918 reserve branch: BLOB_BASE_COST(8192) * baseFee > 131072 * blobBaseFee
	// At pE=0, blobBaseFee=1, reserve triggers for parent BaseFee >= 17 (8192*17 = 139264 > 131072).
	pLow := &types.Header{Number: big.NewInt(1), Time: 100, ExcessBlobGas: ptrU64(0), BlobGasUsed: ptrU64(9 * blobGas), BaseFee: big.NewInt(16)}
	pReserve := &types.Header{Number: big.NewInt(1), Time: 100, ExcessBlobGas: ptrU64(0), BlobGasUsed: ptrU64(9 * blobGas), BaseFee: big.NewInt(17)}
	check("Osaka EIP-7918 BaseFee=16 (no reserve)", eip4844.CalcExcessBlobGas(cfg, pLow, 112) == 3*blobGas,
		fmt.Sprintf("got=%d want=%d", eip4844.CalcExcessBlobGas(cfg, pLow, 112), 3*blobGas))
	check("Osaka EIP-7918 BaseFee=17 (reserve active)", eip4844.CalcExcessBlobGas(cfg, pReserve, 112) == 3*blobGas,
		fmt.Sprintf("got=%d want=%d", eip4844.CalcExcessBlobGas(cfg, pReserve, 112), 3*blobGas))
	// With pE=6*blobGas, pU=6*blobGas (at target): normal gives 6*blobGas, reserve gives 6*blobGas + 6*blobGas*(9-6)/9 = 8*blobGas.
	pTargetReserve := &types.Header{Number: big.NewInt(1), Time: 100, ExcessBlobGas: ptrU64(6 * blobGas), BlobGasUsed: ptrU64(6 * blobGas), BaseFee: big.NewInt(1_000_000_000)}
	check("Osaka EIP-7918 reserve scales carryover", eip4844.CalcExcessBlobGas(cfg, pTargetReserve, 112) == 8*blobGas,
		fmt.Sprintf("got=%d want=%d", eip4844.CalcExcessBlobGas(cfg, pTargetReserve, 112), 8*blobGas))

	// ── H3: fake_exponential across normal + extreme thresholds ──
	fmt.Println("\n[H3] CalcBlobFee == reference fakeExponential + extreme threshold bitLen")
	for _, tc := range []struct {
		time   uint64
		frac   uint64
		excess uint64
		label  string
	}{
		{0, 5007716, 0, "Prague excess=0"},
		{0, 5007716, 131072, "Prague excess=131072"},
		{0, 5007716, 100_000_000, "Prague excess=100M"},
		{0, 5007716, 284_284_039, "legacy revm #45b threshold (284,284,039)"},
		{0, 5007716, 444_300_000, "near u128 ceiling (~444.3M)"},
		{0, 5007716, 811_346_079, "Erigon uint256 overflow threshold (811,346,079)"},
		{0, 5007716, 900_000_000, "item #89 >2^256 threshold (900M)"},
		{200, 8346193, 200_000_000, "BPO1 excess=200M"},
		{300, 11684671, 200_000_000, "BPO2 excess=200M"},
	} {
		exc := tc.excess
		hdr := &types.Header{Number: big.NewInt(1), Time: tc.time, ExcessBlobGas: &exc, BlobGasUsed: ptrU64(0), BaseFee: big.NewInt(1)}
		got := eip4844.CalcBlobFee(cfg, hdr)
		want := referenceBlobBaseFee(tc.excess, tc.frac)
		check(tc.label, got.Cmp(want) == 0, fmt.Sprintf("bitLen=%d prefix=%s", got.BitLen(), got.String()))
	}

	// Verify geth opBlobBaseFee SetFromBig silently truncates mod 2^256 at excess=900M.
	exc900 := uint64(900_000_000)
	fee900 := eip4844.CalcBlobFee(cfg, &types.Header{Number: big.NewInt(1), Time: 100, ExcessBlobGas: &exc900})
	var u uint256.Int
	overflowed := u.SetFromBig(fee900)
	mod256 := new(big.Int).Mod(fee900, new(big.Int).Lsh(big.NewInt(1), 256))
	check("H5 geth SetFromBig overflows & truncates mod 2^256 at excess=900M",
		overflowed && u.ToBig().Cmp(mod256) == 0,
		fmt.Sprintf("bitLen=%d overflowed=%v", fee900.BitLen(), overflowed))

	// ── H6: Osaka per-tx 6-blob cap <= per-block max across Osaka/BPO1/BPO2 ──
	fmt.Println("\n[H6] Osaka per-tx 6-blob cap <= per-block max")
	check("Osaka cap (6) <= block max (9)", params.BlobTxMaxBlobs <= eip4844.MaxBlobsPerBlock(cfg, 100), "6 <= 9")
	check("BPO1 cap (6) <= block max (15)", params.BlobTxMaxBlobs <= eip4844.MaxBlobsPerBlock(cfg, 200), "6 <= 15")
	check("BPO2 cap (6) <= block max (21)", params.BlobTxMaxBlobs <= eip4844.MaxBlobsPerBlock(cfg, 300), "6 <= 21")

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
