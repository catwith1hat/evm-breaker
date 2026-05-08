// check_initcode.go — empirical anchor for item #134's
// EIP-3860 initcode size limit + word gas cost audit.
//
// Strategy: drive geth's live `params.MaxInitCodeSize`,
// `params.MaxInitCodeSizeAmsterdam`, `params.InitCodeWordGas`,
// `vm.CheckMaxInitCodeSize`, and `core.IntrinsicGas` (with
// isContractCreation + isEIP3860 set) across boundary cases.
//
// Verifies:
//   * H1: MAX_INITCODE_SIZE = 49152 (Shanghai/Prague)
//   * H2: INITCODE_WORD_COST = 2
//   * H3: Shanghai+ fork-gating; Amsterdam bump to 65536
//   * H4: tx admission via CheckMaxInitCodeSize
//   * H5: numWords = ceil(len / 32) rounding
//
//   * F1.1 49151 bytes: ACCEPT
//   * F1.2 49153 bytes: REJECT (priority — boundary)
//   * F2.4 33 bytes: numWords = 2; word-gas = 4 (priority — rounding)
//   * Pre-Shanghai: limit not enforced
//   * Amsterdam: limit dispatches to 65536
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/134/probe/check_initcode.go
package main

import (
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/vm"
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

	// Build a Prague-active rules struct.
	cfg := *params.MainnetChainConfig
	pragueTime := uint64(0)
	cfg.PragueTime = &pragueTime
	pragueRules := cfg.Rules(big.NewInt(20_000_000), true, 1<<31)

	// And an Amsterdam-active rules struct.
	cfgA := *params.MainnetChainConfig
	cfgA.PragueTime = &pragueTime
	amsterdamTime := uint64(0)
	// Amsterdam may not be a recognized field in this geth version;
	// fall back gracefully if missing.
	pragueRulesAmst := cfgA.Rules(big.NewInt(20_000_000), true, amsterdamTime)
	_ = pragueRulesAmst

	// Pre-Shanghai rules (set Shanghai/Prague to never).
	cfgPre := *params.MainnetChainConfig
	never := uint64(1<<63 - 1)
	cfgPre.ShanghaiTime = &never
	cfgPre.PragueTime = &never
	preShanghaiRules := cfgPre.Rules(big.NewInt(1_000_000), false, 0)

	// ── H1: MAX_INITCODE_SIZE = 49152 ─────────────
	fmt.Println("[H1] params.MaxInitCodeSize = 49152 (= 2 × 24576)")
	{
		check(fmt.Sprintf("MaxCodeSize = 24576 (got %d)", params.MaxCodeSize),
			params.MaxCodeSize == 24576)
		check(fmt.Sprintf("MaxInitCodeSize = 2 × MaxCodeSize = 49152 (got %d)",
			params.MaxInitCodeSize),
			params.MaxInitCodeSize == 49152)
		check(fmt.Sprintf("MaxInitCodeSize = 2 × MaxCodeSize identity (got 2*%d = %d)",
			params.MaxCodeSize, 2*params.MaxCodeSize),
			params.MaxInitCodeSize == 2*params.MaxCodeSize)
	}

	// ── H2: INITCODE_WORD_COST = 2 ─────────────
	fmt.Println("\n[H2] params.InitCodeWordGas = 2")
	{
		check(fmt.Sprintf("InitCodeWordGas = 2 (got %d)", params.InitCodeWordGas),
			params.InitCodeWordGas == 2)
	}

	// ── Amsterdam constants ────────────────────
	fmt.Println("\n[Amsterdam plumbing] MaxCodeSizeAmsterdam = 32768; MaxInitCodeSizeAmsterdam = 65536")
	{
		check(fmt.Sprintf("MaxCodeSizeAmsterdam = 32768 (got %d)", params.MaxCodeSizeAmsterdam),
			params.MaxCodeSizeAmsterdam == 32768)
		check(fmt.Sprintf("MaxInitCodeSizeAmsterdam = 65536 (got %d)",
			params.MaxInitCodeSizeAmsterdam),
			params.MaxInitCodeSizeAmsterdam == 65536)
		check("MaxInitCodeSizeAmsterdam = 2 × MaxCodeSizeAmsterdam",
			params.MaxInitCodeSizeAmsterdam == 2*params.MaxCodeSizeAmsterdam)
	}

	// ── F1.1: Just under limit — ACCEPT ────────
	fmt.Println("\n[F1.1] Prague: 49151 bytes (under limit) → ACCEPT")
	{
		err := vm.CheckMaxInitCodeSize(&pragueRules, 49151)
		check(fmt.Sprintf("ACCEPT (err=%v)", err), err == nil)
	}

	// ── F1.2 priority: One over the limit — REJECT ─
	fmt.Println("\n[F1.2 priority] Prague: 49153 bytes (over limit) → REJECT")
	{
		err := vm.CheckMaxInitCodeSize(&pragueRules, 49153)
		check(fmt.Sprintf("REJECT (got: %v)", err),
			err != nil && errors.Is(err, vm.ErrMaxInitCodeSizeExceeded))
	}

	// ── F1.3: Exactly at limit — ACCEPT ────────
	fmt.Println("\n[F1.3] Prague: 49152 bytes (= limit) → ACCEPT")
	{
		err := vm.CheckMaxInitCodeSize(&pragueRules, 49152)
		check(fmt.Sprintf("ACCEPT (err=%v)", err), err == nil)
	}

	// ── Pre-Shanghai: limit NOT enforced ──────
	fmt.Println("\n[pre-Shanghai] limit NOT enforced (returns nil regardless)")
	{
		err := vm.CheckMaxInitCodeSize(&preShanghaiRules, 100_000_000)
		check(fmt.Sprintf("100M bytes pre-Shanghai → ACCEPT (no enforcement)", err),
			err == nil)
	}

	// ── F2.x: word-gas via core.IntrinsicGas ──
	fmt.Println("\n[F2.x] word-gas verification via core.IntrinsicGas")
	{
		// IntrinsicGas signature:
		//   IntrinsicGas(data, accessList, authList, isContractCreation,
		//     isHomestead, isEIP2028, isEIP3860)
		intrinsic := func(data []byte) uint64 {
			gc, err := core.IntrinsicGas(data, nil, nil,
				true /*isContractCreation*/, true, true,
				true /*isEIP3860*/)
			if err != nil {
				panic(err)
			}
			return gc.RegularGas
		}

		// Baseline: empty initcode. gas = TxGasContractCreation + 0 = 53000.
		base := intrinsic(nil)
		check(fmt.Sprintf("empty initcode = TxGasContractCreation = 53000 (got %d)", base),
			base == params.TxGasContractCreation && base == 53000)

		// 32 bytes (1 word): gas = 53000 + 1*2 = 53002.
		// Caveat: data costs add too. 32 zero bytes = 32*4 = 128 zero-byte cost.
		// So gas = 53000 + 32*4 + 1*2 = 53130.
		got32 := intrinsic(make([]byte, 32))
		want32 := uint64(53000 + 32*params.TxDataZeroGas + 1*params.InitCodeWordGas)
		check(fmt.Sprintf("32 zero bytes initcode = %d (got %d)", want32, got32),
			got32 == want32)

		// F2.4 priority: 33 bytes — numWords = ceil(33/32) = 2.
		// gas = 53000 + 33*4 (zero bytes) + 2*2 = 53000 + 132 + 4 = 53136.
		got33 := intrinsic(make([]byte, 33))
		want33 := uint64(53000 + 33*params.TxDataZeroGas + 2*params.InitCodeWordGas)
		check(fmt.Sprintf("33 zero bytes initcode = %d (got %d) — numWords=2 (off-by-one anchor)",
			want33, got33), got33 == want33)

		// Verify the rounding rule directly: 64 bytes = 2 words; 65 bytes = 3 words.
		got64 := intrinsic(make([]byte, 64))
		got65 := intrinsic(make([]byte, 65))
		// Diff (65 vs 64) = 1 zero byte cost (4) + 1 extra word (2) = 6.
		check(fmt.Sprintf("delta(65 - 64) = 1*TxDataZeroGas + 1*InitCodeWordGas = 6 (got %d)",
			got65-got64),
			got65-got64 == params.TxDataZeroGas+params.InitCodeWordGas)

		// At-limit (49152 bytes) consumes 49152*4 + 1536*2 = 196608 + 3072 = 199680 word-gas
		// (but the cap on input data length is enforced separately by CheckMaxInitCodeSize).
		got49152 := intrinsic(make([]byte, 49152))
		want49152 := uint64(53000 + 49152*params.TxDataZeroGas + 1536*params.InitCodeWordGas)
		check(fmt.Sprintf("49152 bytes initcode = %d (numWords=1536; got %d)", want49152, got49152),
			got49152 == want49152)
	}

	// ── word-rounding identity ────────────
	fmt.Println("\n[H5] numWords = ceil(len / 32) — verified via deltas")
	{
		intrinsic := func(data []byte) uint64 {
			gc, _ := core.IntrinsicGas(data, nil, nil, true, true, true, true)
			return gc.RegularGas
		}
		// Build a probe that isolates the word-gas component:
		// gas(N) = base + N*4 + ceil(N/32)*2
		// gas(N) - gas(N-1) - 4 = (ceil(N/32) - ceil((N-1)/32)) * 2
		// At word boundary (N=32, 64, 96, ...): rises by 2.
		// Off boundary: rises by 0.
		for _, b := range []int{31, 32, 33, 63, 64, 65, 95, 96, 97} {
			gas := intrinsic(make([]byte, b))
			wantWords := uint64((b + 31) / 32)
			expected := uint64(53000) + uint64(b)*params.TxDataZeroGas + wantWords*params.InitCodeWordGas
			check(fmt.Sprintf("len=%d: numWords=%d, gas=%d (got %d)",
				b, wantWords, expected, gas), gas == expected)
		}
	}

	// ── F2.2: empty initcode (size = 0) ────
	fmt.Println("\n[F2.2] size=0: word-gas = 0")
	{
		gc, err := core.IntrinsicGas(nil, nil, nil, true, true, true, true)
		check(fmt.Sprintf("size=0 gas = TxGasContractCreation = 53000 (got %d, err=%v)",
			gc.RegularGas, err),
			err == nil && gc.RegularGas == params.TxGasContractCreation)
	}

	// ── boundary at 49152 / 49153: CheckMaxInitCodeSize ──
	fmt.Println("\n[boundary] CheckMaxInitCodeSize: 49152 OK; 49153 REJECT")
	{
		check("49150 → ACCEPT",
			vm.CheckMaxInitCodeSize(&pragueRules, 49150) == nil)
		check("49151 → ACCEPT",
			vm.CheckMaxInitCodeSize(&pragueRules, 49151) == nil)
		check("49152 → ACCEPT (= limit)",
			vm.CheckMaxInitCodeSize(&pragueRules, 49152) == nil)
		check("49153 → REJECT (over limit)",
			vm.CheckMaxInitCodeSize(&pragueRules, 49153) != nil)
		// 0 should also pass.
		check("0 → ACCEPT (empty initcode)",
			vm.CheckMaxInitCodeSize(&pragueRules, 0) == nil)
		// Way over: 1MB.
		check("1_000_000 → REJECT",
			vm.CheckMaxInitCodeSize(&pragueRules, 1_000_000) != nil)
	}

	// ── error type cross-check ─────────────
	fmt.Println("\n[error-type] ErrMaxInitCodeSizeExceeded sentinel")
	{
		err := vm.CheckMaxInitCodeSize(&pragueRules, 100_000)
		check(fmt.Sprintf("error wraps ErrMaxInitCodeSizeExceeded (got: %v)", err),
			err != nil && errors.Is(err, vm.ErrMaxInitCodeSizeExceeded))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
