// check_cold_warm.go — empirical anchor for item #139's
// EIP-2929 cold-vs-warm access cost constants audit at Prague.
//
// Strategy: drive geth's live EIP-2929 / EIP-3529 constants
// (`params.ColdSloadCostEIP2929`, `params.ColdAccountAccessCostEIP2929`,
// `params.WarmStorageReadCostEIP2929`,
// `params.SstoreClearsScheduleRefundEIP3529`) plus end-to-end
// bytecode verification via `runtime.Call` to confirm the
// cold/warm dichotomy at the opcode level:
//
//   * H1: COLD_SLOAD_COST = 2100
//   * H2: COLD_ACCOUNT_ACCESS_COST = 2600
//   * H3: WARM_STORAGE_READ_COST = 100
//   * H6: EIP-3529 derived refund = 4800 (= 5000 - 2100 + 1900)
//
// Bytecode tests:
//   * F1.1: SLOAD on cold slot → 2100
//   * F1.2: SLOAD on warm slot → 100
//   * F1.4: BALANCE on cold address → 2600; warm → 100
//   * differential: cold-vs-warm delta = 2600-100 = 2500 (account)
//                                       2100-100 = 2000 (storage)
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/139/probe/check_cold_warm.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
)

// run executes bytecode at a Prague-active config. Returns
// (returnData, gasUsed, err).
func run(code []byte, gasLimit uint64) ([]byte, uint64, error) {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	addr := common.BytesToAddress([]byte("contract"))
	sdb.CreateAccount(addr)
	sdb.SetCode(addr, code, tracing.CodeChangeUnspecified)

	pragueTime := uint64(0)
	cfg := *params.MainnetChainConfig
	cfg.PragueTime = &pragueTime

	cfgCfg := &runtime.Config{
		ChainConfig: &cfg,
		BlockNumber: big.NewInt(20_000_000),
		Time:        1 << 31,
		GasLimit:    gasLimit,
		State:       sdb,
		EVMConfig:   vm.Config{},
	}
	ret, leftOverGas, err := runtime.Call(addr, nil, cfgCfg)
	gasUsed := gasLimit - leftOverGas
	return ret, gasUsed, err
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

	// ── H1, H2, H3: constants ────────────────────
	fmt.Println("[H1, H2, H3] EIP-2929 cold/warm constants")
	{
		check(fmt.Sprintf("ColdSloadCostEIP2929 = 2100 (got %d)",
			params.ColdSloadCostEIP2929),
			params.ColdSloadCostEIP2929 == 2100)
		check(fmt.Sprintf("ColdAccountAccessCostEIP2929 = 2600 (got %d)",
			params.ColdAccountAccessCostEIP2929),
			params.ColdAccountAccessCostEIP2929 == 2600)
		check(fmt.Sprintf("WarmStorageReadCostEIP2929 = 100 (got %d)",
			params.WarmStorageReadCostEIP2929),
			params.WarmStorageReadCostEIP2929 == 100)
	}

	// ── H6: EIP-3529 derived refund = 4800 ────
	fmt.Println("\n[H6] EIP-3529 derived refund: 5000 - 2100 + 1900 = 4800")
	{
		// SstoreClearsScheduleRefundEIP3529 = SstoreResetGasEIP2200 -
		//   ColdSloadCostEIP2929 + TxAccessListStorageKeyGas
		// = 5000 - 2100 + 1900 = 4800
		check(fmt.Sprintf("SstoreClearsScheduleRefundEIP3529 = 4800 (got %d)",
			params.SstoreClearsScheduleRefundEIP3529),
			params.SstoreClearsScheduleRefundEIP3529 == 4800)
		// And derive manually to confirm the formula.
		manual := params.SstoreResetGasEIP2200 - params.ColdSloadCostEIP2929 + params.TxAccessListStorageKeyGas
		check(fmt.Sprintf("manual: 5000-2100+1900 = %d (got %d)",
			manual, params.SstoreClearsScheduleRefundEIP3529),
			manual == params.SstoreClearsScheduleRefundEIP3529 && manual == 4800)
	}

	// ── arithmetic identities ─────────────────
	fmt.Println("\n[arithmetic] derived constants")
	{
		// cold_account - warm = 2500 (the additional CALL-target charge).
		check(fmt.Sprintf("cold_account - warm = 2500 (got %d)",
			params.ColdAccountAccessCostEIP2929-params.WarmStorageReadCostEIP2929),
			params.ColdAccountAccessCostEIP2929-params.WarmStorageReadCostEIP2929 == 2500)
		// cold_sload - warm = 2000 (the additional cold-slot charge).
		check(fmt.Sprintf("cold_sload - warm = 2000 (got %d)",
			params.ColdSloadCostEIP2929-params.WarmStorageReadCostEIP2929),
			params.ColdSloadCostEIP2929-params.WarmStorageReadCostEIP2929 == 2000)
		// cold_account = cold_sload + 500.
		check(fmt.Sprintf("cold_account - cold_sload = 500 (got %d)",
			params.ColdAccountAccessCostEIP2929-params.ColdSloadCostEIP2929),
			params.ColdAccountAccessCostEIP2929-params.ColdSloadCostEIP2929 == 500)
	}

	// ── F1.1, F1.2: SLOAD cold then warm ─────
	fmt.Println("\n[F1.1, F1.2 priority] SLOAD: cold = 2100, warm = 100")
	{
		// Bytecode: PUSH1 0; SLOAD; PUSH1 0; SLOAD; STOP
		// First SLOAD: cold (= 2100); second SLOAD on same slot: warm (= 100).
		// Total gas: 2*PUSH1(3) + cold_SLOAD(2100) + warm_SLOAD(100) + STOP(0)
		//          = 6 + 2100 + 100 + 0 = 2206
		bytecode := []byte{0x60, 0x00, 0x54, 0x60, 0x00, 0x54, 0x00}
		_, gasUsed, err := run(bytecode, 100_000)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		want := uint64(2*3 + 2100 + 100 + 0)
		check(fmt.Sprintf("gas = %d (= 6 PUSH1 + 2100 cold + 100 warm; got %d)",
			want, gasUsed),
			gasUsed == want)
	}

	// ── F1.1 single cold SLOAD ─────────────────
	fmt.Println("\n[F1.1] single cold SLOAD: 2103 (= PUSH1=3 + SLOAD=2100)")
	{
		// Bytecode: PUSH1 0; SLOAD; STOP
		bytecode := []byte{0x60, 0x00, 0x54, 0x00}
		_, gasUsed, err := run(bytecode, 100_000)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		want := uint64(3 + 2100 + 0)
		check(fmt.Sprintf("gas = %d (got %d)", want, gasUsed),
			gasUsed == want)
	}

	// ── F1.4: BALANCE cold then warm ──────────
	fmt.Println("\n[F1.4 priority] BALANCE: cold = 2600, warm = 100")
	{
		// Bytecode: PUSH20 <addr>; BALANCE; PUSH20 <addr>; BALANCE; STOP
		// Use the contract's own address (non-self-warming for the
		// `addr` operand, because that's a constant pushed onto stack).
		// Actually, the contract's address IS pre-warmed via Prepare().
		// Use a different address.
		// 0x73 = PUSH20.
		other := common.HexToAddress("0x000000000000000000000000000000000000c0de")
		bytecode := []byte{}
		// PUSH20 + addr bytes:
		bytecode = append(bytecode, 0x73)
		bytecode = append(bytecode, other.Bytes()...)
		bytecode = append(bytecode, 0x31) // BALANCE
		bytecode = append(bytecode, 0x73)
		bytecode = append(bytecode, other.Bytes()...)
		bytecode = append(bytecode, 0x31) // BALANCE
		bytecode = append(bytecode, 0x00) // STOP
		_, gasUsed, err := run(bytecode, 100_000)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		// 2*PUSH20(3) + cold_BALANCE(2600) + warm_BALANCE(100) + STOP(0)
		// = 6 + 2600 + 100 + 0 = 2706
		want := uint64(2*3 + 2600 + 100 + 0)
		check(fmt.Sprintf("gas = %d (= 6 PUSH20 + 2600 cold + 100 warm; got %d)",
			want, gasUsed),
			gasUsed == want)
	}

	// ── F1.4 single cold BALANCE ─────────────
	fmt.Println("\n[F1.4 single] single cold BALANCE: 2603 (= PUSH20=3 + BALANCE=2600)")
	{
		other := common.HexToAddress("0x0000000000000000000000000000000000babe1f")
		bytecode := []byte{0x73}
		bytecode = append(bytecode, other.Bytes()...)
		bytecode = append(bytecode, 0x31) // BALANCE
		bytecode = append(bytecode, 0x00) // STOP
		_, gasUsed, err := run(bytecode, 100_000)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		want := uint64(3 + 2600 + 0)
		check(fmt.Sprintf("gas = %d (got %d)", want, gasUsed),
			gasUsed == want)
	}

	// ── differential: cold-vs-warm SLOAD = 2000 ─
	fmt.Println("\n[differential] cold-vs-warm SLOAD delta = 2000 (= 2100-100)")
	{
		// Bytecode A: cold SLOAD then warm SLOAD (same slot)
		// Bytecode B: warm SLOAD then warm SLOAD (same slot, both warm)
		// Wait, B can't be both warm without prior touch. Different
		// slots: first cold (2100), second cold (2100). Total = 4200.
		// vs same slot: cold (2100) + warm (100) = 2200.
		// Δ = 4200 - 2200 = 2000.
		bytecodeSame := []byte{0x60, 0x00, 0x54, 0x60, 0x00, 0x54, 0x00}
		bytecodeDiff := []byte{0x60, 0x00, 0x54, 0x60, 0x01, 0x54, 0x00}
		_, gasSame, _ := run(bytecodeSame, 100_000)
		_, gasDiff, _ := run(bytecodeDiff, 100_000)
		// gasSame = 6 + 2100 + 100 = 2206
		// gasDiff = 6 + 2100 + 2100 = 4206
		// Δ = 2000
		check(fmt.Sprintf("Δ(2 cold - 1 cold + 1 warm) = 2000 (got %d)",
			int64(gasDiff)-int64(gasSame)),
			int64(gasDiff)-int64(gasSame) == 2000)
	}

	// ── differential: cold-vs-warm BALANCE = 2500 ──
	fmt.Println("\n[differential] cold-vs-warm BALANCE delta = 2500 (= 2600-100)")
	{
		other := common.HexToAddress("0x0000000000000000000000000000000000d00d1f")
		other2 := common.HexToAddress("0x000000000000000000000000000000000babe2bb")
		// Bytecode A: BALANCE on same address twice (cold + warm).
		bytecodeSame := []byte{0x73}
		bytecodeSame = append(bytecodeSame, other.Bytes()...)
		bytecodeSame = append(bytecodeSame, 0x31)
		bytecodeSame = append(bytecodeSame, 0x73)
		bytecodeSame = append(bytecodeSame, other.Bytes()...)
		bytecodeSame = append(bytecodeSame, 0x31, 0x00)
		// Bytecode B: BALANCE on two different addresses (both cold).
		bytecodeDiff := []byte{0x73}
		bytecodeDiff = append(bytecodeDiff, other.Bytes()...)
		bytecodeDiff = append(bytecodeDiff, 0x31)
		bytecodeDiff = append(bytecodeDiff, 0x73)
		bytecodeDiff = append(bytecodeDiff, other2.Bytes()...)
		bytecodeDiff = append(bytecodeDiff, 0x31, 0x00)
		_, gasSame, _ := run(bytecodeSame, 100_000)
		_, gasDiff, _ := run(bytecodeDiff, 100_000)
		// gasSame = 6 + 2600 + 100 + 0 = 2706
		// gasDiff = 6 + 2600 + 2600 + 0 = 5206
		// Δ = 2500
		check(fmt.Sprintf("Δ(2 cold BALANCE - 1 cold + 1 warm BALANCE) = 2500 (got %d)",
			int64(gasDiff)-int64(gasSame)),
			int64(gasDiff)-int64(gasSame) == 2500)
	}

	// ── EXTCODESIZE cold then warm ───────────
	fmt.Println("\n[F1.4 extcodesize] EXTCODESIZE: cold = 2600, warm = 100")
	{
		other := common.HexToAddress("0x00000000000000000000000000000000000eecc0de")
		bytecode := []byte{0x73}
		bytecode = append(bytecode, other.Bytes()...)
		bytecode = append(bytecode, 0x3B) // EXTCODESIZE
		bytecode = append(bytecode, 0x73)
		bytecode = append(bytecode, other.Bytes()...)
		bytecode = append(bytecode, 0x3B, 0x00)
		_, gasUsed, err := run(bytecode, 100_000)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		want := uint64(2*3 + 2600 + 100)
		check(fmt.Sprintf("gas = %d (got %d) — cold EXTCODESIZE then warm",
			want, gasUsed), gasUsed == want)
	}

	// ── EXTCODEHASH cold then warm ───────────
	fmt.Println("\n[F1.4 extcodehash] EXTCODEHASH: cold = 2600, warm = 100")
	{
		other := common.HexToAddress("0x00000000000000000000000000000000000ec00de")
		bytecode := []byte{0x73}
		bytecode = append(bytecode, other.Bytes()...)
		bytecode = append(bytecode, 0x3F) // EXTCODEHASH
		bytecode = append(bytecode, 0x73)
		bytecode = append(bytecode, other.Bytes()...)
		bytecode = append(bytecode, 0x3F, 0x00)
		_, gasUsed, err := run(bytecode, 100_000)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		want := uint64(2*3 + 2600 + 100)
		check(fmt.Sprintf("gas = %d (got %d) — cold EXTCODEHASH then warm",
			want, gasUsed), gasUsed == want)
	}

	// ── F3.1: EIP-3529 refund formula 4800 ────
	fmt.Println("\n[F3.1] EIP-3529 refund: 5000 - 2100 + 1900 = 4800 verified")
	{
		// Already verified via H6 above; this re-anchors the formula
		// against the named constant.
		check(fmt.Sprintf("SstoreClearsScheduleRefundEIP3529 = %d",
			params.SstoreClearsScheduleRefundEIP3529),
			params.SstoreClearsScheduleRefundEIP3529 == 4800)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
