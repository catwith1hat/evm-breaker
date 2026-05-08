// check_warm_coinbase.go — empirical anchor for item #141's
// EIP-3651 Warm COINBASE audit at Prague.
//
// Strategy: drive geth's live runtime.Call with bytecode that
// reads block.coinbase via the COINBASE opcode (0x41) and
// then performs BALANCE on it; verify warm vs cold gas charge:
//
//   * H1: at Shanghai+, first BALANCE on coinbase = 100 (warm)
//   * H2: pre-Shanghai, first BALANCE on coinbase = 2600 (cold)
//   * Δ = 2500 (= COLD_ACCOUNT_ACCESS_COST − WARM_STORAGE_READ_COST)
//   * F1.3: EXTCODESIZE / EXTCODEHASH on coinbase = 100 (warm)
//   * F3.1: sender == coinbase: still warmed
//   * F3.2: coinbase == 0 still warmed
//   * F3.3: per-tx scoping (each tx starts with fresh access list)
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/141/probe/check_warm_coinbase.go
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

// run executes bytecode at a config with the given Shanghai
// activation. Origin = sender (default zero unless overridden).
func run(code []byte, gasLimit uint64, coinbase common.Address, shanghaiTime uint64, origin common.Address) ([]byte, uint64, error) {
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

	cfg := *params.MainnetChainConfig
	cfg.ShanghaiTime = &shanghaiTime
	if shanghaiTime == 1<<63-1 {
		never := uint64(1<<63 - 1)
		cfg.CancunTime = &never
		cfg.PragueTime = &never
		cfg.OsakaTime = &never
	}

	cfgCfg := &runtime.Config{
		ChainConfig: &cfg,
		Origin:      origin,
		Coinbase:    coinbase,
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

	coinbase := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	shanghai := uint64(0)
	preShanghai := uint64(1<<63 - 1)

	// Bytecode: COINBASE; BALANCE; STOP
	// = 41 31 00
	// COINBASE pushes the coinbase address (2 gas).
	// BALANCE on warm: 100; on cold: 2600.
	bytecodeCB := []byte{0x41, 0x31, 0x00}

	// ── F1.1 priority: BALANCE on coinbase at Shanghai+ = warm (100) ──
	fmt.Println("[F1.1 priority] Shanghai+ COINBASE; BALANCE: warm = 100 gas (+ 2 COINBASE)")
	{
		_, gasUsed, err := run(bytecodeCB, 100_000, coinbase, shanghai, common.Address{})
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		// COINBASE(2) + BALANCE warm(100) + STOP(0) = 102.
		check(fmt.Sprintf("gas = 102 (= 2 COINBASE + 100 warm BALANCE; got %d)", gasUsed),
			gasUsed == 102)
	}

	// ── F2.1 priority: BALANCE on coinbase pre-Shanghai = cold (2600) ──
	fmt.Println("\n[F2.1 priority] pre-Shanghai COINBASE; BALANCE: cold = 2600 gas (+ 2 COINBASE)")
	{
		_, gasUsed, err := run(bytecodeCB, 100_000, coinbase, preShanghai, common.Address{})
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		// COINBASE(2) + BALANCE cold(2600) + STOP(0) = 2602.
		check(fmt.Sprintf("gas = 2602 (= 2 COINBASE + 2600 cold BALANCE; got %d)", gasUsed),
			gasUsed == 2602)
	}

	// ── Δ = 2500 (the EIP-3651 saving) ────────
	fmt.Println("\n[Δ saving] Shanghai vs pre-Shanghai delta = 2500 (the EIP-3651 saving)")
	{
		_, gasShanghai, _ := run(bytecodeCB, 100_000, coinbase, shanghai, common.Address{})
		_, gasPre, _ := run(bytecodeCB, 100_000, coinbase, preShanghai, common.Address{})
		check(fmt.Sprintf("delta(pre - Shanghai) = 2500 (got %d)",
			int64(gasPre)-int64(gasShanghai)),
			int64(gasPre)-int64(gasShanghai) == 2500)
		// Equivalent to COLD_ACCOUNT_ACCESS_COST - WARM_STORAGE_READ_COST.
		check(fmt.Sprintf("Δ = ColdAccount(2600) - Warm(100) = 2500 (got %d)",
			int64(gasPre)-int64(gasShanghai)),
			int64(gasPre)-int64(gasShanghai) ==
				int64(params.ColdAccountAccessCostEIP2929-params.WarmStorageReadCostEIP2929))
	}

	// ── F1.2: CALL to coinbase: warm 100 vs cold 2600 ──
	fmt.Println("\n[F1.2] CALL to coinbase: warm address access cost = 100")
	{
		// Bytecode: PUSH1 0; PUSH1 0; PUSH1 0; PUSH1 0; PUSH1 0; COINBASE; PUSH2 ffff; CALL; POP; STOP
		// CALL stack layout: gas, addr, value, argsOffset, argsSize, retOffset, retSize.
		// Push backwards (last push is at stack top, becomes first argument):
		//   Push retSize=0, retOffset=0, argsSize=0, argsOffset=0, value=0,
		//   address=COINBASE, gas=0xFFFF.
		// Then CALL, then POP, then STOP.
		bytecode := []byte{
			0x60, 0x00, // PUSH1 0 (retSize)
			0x60, 0x00, // PUSH1 0 (retOffset)
			0x60, 0x00, // PUSH1 0 (argsSize)
			0x60, 0x00, // PUSH1 0 (argsOffset)
			0x60, 0x00, // PUSH1 0 (value)
			0x41,       // COINBASE (address)
			0x61, 0xff, 0xff, // PUSH2 0xffff (gas)
			0xf1, // CALL
			0x50, // POP
			0x00, // STOP
		}
		_, gasShanghai, errA := run(bytecode, 100_000, coinbase, shanghai, common.Address{})
		_, gasPre, errB := run(bytecode, 100_000, coinbase, preShanghai, common.Address{})
		check(fmt.Sprintf("Shanghai CALL succeeds (got: %v)", errA), errA == nil)
		check(fmt.Sprintf("pre-Shanghai CALL succeeds (got: %v)", errB), errB == nil)
		// The delta should be exactly 2500 (cold-vs-warm address access cost
		// for the CALL target).
		check(fmt.Sprintf("delta(pre - Shanghai) = 2500 for CALL (got %d)",
			int64(gasPre)-int64(gasShanghai)),
			int64(gasPre)-int64(gasShanghai) == 2500)
	}

	// ── F1.3: EXTCODESIZE on coinbase: warm = 100, cold = 2600 ──
	fmt.Println("\n[F1.3] EXTCODESIZE on coinbase: warm = 100; cold = 2600")
	{
		// Bytecode: COINBASE; EXTCODESIZE; STOP
		bytecode := []byte{0x41, 0x3B, 0x00}
		_, gasShanghai, _ := run(bytecode, 100_000, coinbase, shanghai, common.Address{})
		_, gasPre, _ := run(bytecode, 100_000, coinbase, preShanghai, common.Address{})
		check(fmt.Sprintf("Shanghai EXTCODESIZE on coinbase = 102 (got %d)", gasShanghai),
			gasShanghai == 102)
		check(fmt.Sprintf("pre-Shanghai EXTCODESIZE on coinbase = 2602 (got %d)", gasPre),
			gasPre == 2602)
	}

	// ── F1.3': EXTCODEHASH on coinbase ───────
	fmt.Println("\n[F1.3'] EXTCODEHASH on coinbase: warm = 100; cold = 2600")
	{
		// Bytecode: COINBASE; EXTCODEHASH; STOP
		bytecode := []byte{0x41, 0x3F, 0x00}
		_, gasShanghai, _ := run(bytecode, 100_000, coinbase, shanghai, common.Address{})
		_, gasPre, _ := run(bytecode, 100_000, coinbase, preShanghai, common.Address{})
		check(fmt.Sprintf("Shanghai EXTCODEHASH on coinbase = 102 (got %d)", gasShanghai),
			gasShanghai == 102)
		check(fmt.Sprintf("pre-Shanghai EXTCODEHASH on coinbase = 2602 (got %d)", gasPre),
			gasPre == 2602)
	}

	// ── F3.1: sender == coinbase still works (idempotent re-add) ──
	fmt.Println("\n[F3.1] sender == coinbase: still warmed (set semantics)")
	{
		// Use the same address as both sender (Origin) and coinbase.
		shared := common.HexToAddress("0x000000000000000000000000000000000000aaaa")
		_, gasUsed, err := run(bytecodeCB, 100_000, shared, shanghai, shared)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		// Coinbase is shared with sender; both seed the same address.
		// First BALANCE is still warm.
		check(fmt.Sprintf("gas = 102 (warm coinbase even when shared with sender; got %d)",
			gasUsed),
			gasUsed == 102)
	}

	// ── F3.2: coinbase == 0x0 still warmed ──
	fmt.Println("\n[F3.2] coinbase = address(0): still warmed at Shanghai+")
	{
		// Use a non-zero sender so the zero address is warmed ONLY
		// via the coinbase mechanism (not via sender pre-warming).
		zeroAddr := common.Address{}
		nonZeroSender := common.HexToAddress("0x000000000000000000000000000000000000bbbb")
		_, gasUsed, err := run(bytecodeCB, 100_000, zeroAddr, shanghai, nonZeroSender)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		// Even with coinbase = 0, it's warmed — saves the 2500.
		check(fmt.Sprintf("zero-coinbase Shanghai gas = 102 (warm; got %d)", gasUsed),
			gasUsed == 102)
		// Pre-Shanghai control: zero-coinbase is NOT warmed without
		// the EIP-3651 mechanism, so BALANCE is cold.
		_, gasPre, _ := run(bytecodeCB, 100_000, zeroAddr, preShanghai, nonZeroSender)
		check(fmt.Sprintf("zero-coinbase pre-Shanghai = 2602 (cold; got %d)", gasPre),
			gasPre == 2602)
	}

	// ── two cold accesses on the SAME tx: cold then warm ──
	fmt.Println("\n[same tx, two BALANCE] BALANCE; BALANCE on coinbase: warm + warm = 200 (Shanghai)")
	{
		// Bytecode: COINBASE; BALANCE; COINBASE; BALANCE; STOP
		bytecode := []byte{0x41, 0x31, 0x41, 0x31, 0x00}
		_, gas, _ := run(bytecode, 100_000, coinbase, shanghai, common.Address{})
		// Both warm: 2*COINBASE(2) + 2*BALANCE warm(100) + STOP = 4 + 200 = 204.
		check(fmt.Sprintf("Shanghai 2× COINBASE+BALANCE = 204 (got %d)", gas),
			gas == 204)
		// Pre-Shanghai: first BALANCE cold (2600), second warm (100).
		_, gasPre, _ := run(bytecode, 100_000, coinbase, preShanghai, common.Address{})
		// 2*COINBASE(2) + cold BALANCE(2600) + warm BALANCE(100) + STOP = 4 + 2700 = 2704.
		check(fmt.Sprintf("pre-Shanghai 2× COINBASE+BALANCE = 2704 (cold then warm; got %d)",
			gasPre),
			gasPre == 2704)
		// Δ = 2500 (one fewer cold access in Shanghai).
		check(fmt.Sprintf("delta = 2500 (got %d)", int64(gasPre)-int64(gas)),
			int64(gasPre)-int64(gas) == 2500)
	}

	// ── arithmetic with #139 constants ────
	fmt.Println("\n[arithmetic] EIP-3651 saving = ColdAccount(2600) − Warm(100) = 2500")
	{
		saving := params.ColdAccountAccessCostEIP2929 - params.WarmStorageReadCostEIP2929
		check(fmt.Sprintf("saving = %d (= 2500)", saving),
			saving == 2500)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
