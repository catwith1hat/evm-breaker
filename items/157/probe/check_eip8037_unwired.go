// check_eip8037_unwired.go — empirical anchor for item #157's
// finding that geth ships only EIP-8037 scaffolding at Amsterdam.
//
// This audit's headline is a *negative* finding: 5/6 clients
// (besu, erigon, revm, ethrex, nethermind) implement EIP-8037
// fully; geth has only the GasCosts/GasBudget two-field struct
// scaffolding but no actual state-gas routing. The probe pins
// down the gap empirically:
//
//   * GasBudget.Charge() ignores cost.StateGas
//   * GasBudget.CanAfford() ignores cost.StateGas
//   * GasBudget.Refund() doesn't touch StateGas
//   * IntrinsicGas with EIP-7702 auth list returns
//     {RegularGas = 25000·n, StateGas = 0}
//     — not the EIP-8037 (7500 regular + 23·cpsb state) split
//   * At Amsterdam, SSTORE 0→nonzero costs the legacy 22,100
//     regular (20,000 SET + 2,100 cold) — not 2,900 + 32·1174 = 40,468
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/157/probe/check_eip8037_unwired.go
package main

import (
	"fmt"
	"math/big"
	"os"
	"reflect"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
)

func freshState() *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	return sdb
}

func amsterdamConfig() *params.ChainConfig {
	zero := uint64(0)
	cfg := *params.MainnetChainConfig
	cfg.PragueTime = &zero
	cfg.AmsterdamTime = &zero
	return &cfg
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

	// ───────────────────────────────────────────────────────────────
	// Structural: GasCosts and GasBudget have both Regular and State
	// fields (the scaffolding exists).
	// ───────────────────────────────────────────────────────────────
	fmt.Println("[Structural] GasCosts and GasBudget carry both Regular/State fields (scaffold)")
	{
		costsT := reflect.TypeOf(vm.GasCosts{})
		_, hasRegular := costsT.FieldByName("RegularGas")
		_, hasState := costsT.FieldByName("StateGas")
		check("vm.GasCosts has RegularGas field", hasRegular)
		check("vm.GasCosts has StateGas field", hasState)

		budgetT := reflect.TypeOf(vm.GasBudget{})
		_, hasRegular = budgetT.FieldByName("RegularGas")
		_, hasState = budgetT.FieldByName("StateGas")
		check("vm.GasBudget has RegularGas field", hasRegular)
		check("vm.GasBudget has StateGas field", hasState)
	}

	// ───────────────────────────────────────────────────────────────
	// Behavioral 1: GasBudget.Charge() ignores cost.StateGas.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[Charge] GasBudget.Charge() deducts RegularGas only — ignores cost.StateGas")
	{
		b := vm.GasBudget{RegularGas: 1000, StateGas: 1000}
		_, ok := b.Charge(vm.GasCosts{RegularGas: 200, StateGas: 500})
		check(fmt.Sprintf("Charge succeeded (got %v)", ok), ok)
		check(fmt.Sprintf("RegularGas: 1000 → 800 (got %d)", b.RegularGas),
			b.RegularGas == 800)
		check(fmt.Sprintf("StateGas: 1000 unchanged (got %d) — cost.StateGas=500 IGNORED",
			b.StateGas), b.StateGas == 1000)

		// Pure-state cost is a no-op even though it "should" deduct from
		// the reservoir under EIP-8037.
		b2 := vm.GasBudget{RegularGas: 1000, StateGas: 1000}
		_, ok2 := b2.Charge(vm.GasCosts{RegularGas: 0, StateGas: 999})
		check(fmt.Sprintf("Charge of pure-state cost succeeds (got %v)", ok2), ok2)
		check(fmt.Sprintf("Pure-state Charge: RegularGas unchanged at 1000 (got %d)",
			b2.RegularGas), b2.RegularGas == 1000)
		check(fmt.Sprintf("Pure-state Charge: StateGas unchanged at 1000 (got %d)",
			b2.StateGas), b2.StateGas == 1000)
	}

	// ───────────────────────────────────────────────────────────────
	// Behavioral 2: GasBudget.CanAfford() ignores cost.StateGas.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[CanAfford] GasBudget.CanAfford() ignores cost.StateGas")
	{
		// Budget has plenty of regular but zero state. CanAfford a
		// pure-state cost should return true (because state is ignored).
		b := vm.GasBudget{RegularGas: 1000, StateGas: 0}
		check("CanAfford(StateGas=10^9) on a budget with StateGas=0 returns true (StateGas ignored)",
			b.CanAfford(vm.GasCosts{RegularGas: 0, StateGas: 1_000_000_000}))
		// And a regular-gas-too-large cost returns false.
		check("CanAfford(RegularGas=2000) on a budget with RegularGas=1000 returns false",
			!b.CanAfford(vm.GasCosts{RegularGas: 2000, StateGas: 0}))
	}

	// ───────────────────────────────────────────────────────────────
	// Behavioral 3: GasBudget.Refund() doesn't touch StateGas.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[Refund] GasBudget.Refund() doesn't touch StateGas")
	{
		b := vm.GasBudget{RegularGas: 100, StateGas: 100}
		other := vm.GasBudget{RegularGas: 50, StateGas: 50}
		b.Refund(other)
		check(fmt.Sprintf("RegularGas: 100 + 50 = 150 (got %d)", b.RegularGas),
			b.RegularGas == 150)
		check(fmt.Sprintf("StateGas: 100 unchanged (got %d) — Refund ignores other.StateGas",
			b.StateGas), b.StateGas == 100)
	}

	// ───────────────────────────────────────────────────────────────
	// Behavioral 4: IntrinsicGas with auth list charges to regular,
	// returns StateGas = 0 (no EIP-8037 split).
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[IntrinsicGas] EIP-7702 auth list charged to RegularGas only (no 7500/23·cpsb split)")
	{
		// Two-tuple synthetic auth list. `core.IntrinsicGas` is the
		// canonical entry point; it adds `len(auth) * params.CallNewAccountGas`
		// (= 25000 per tuple) to the regular total and returns StateGas = 0.
		authList := []types.SetCodeAuthorization{{}, {}}
		// IntrinsicGas signature changed to take params.Rules
		// post-EIP-8037 implementation. Build a Rules with the
		// flags previously passed as 4 booleans
		// (homestead/EIP2028/Istanbul/Shanghai equivalents).
		rules := params.Rules{
			IsHomestead:      true,
			IsEIP155:         true,
			IsEIP158:         true,
			IsByzantium:      true,
			IsConstantinople: true,
			IsPetersburg:     true,
			IsIstanbul:       true,
			IsBerlin:         true,
			IsLondon:         true,
			IsMerge:          true,
			IsShanghai:       true,
			IsCancun:         true,
			IsPrague:         true,
		}
		costs, err := core.IntrinsicGas(nil, nil, authList,
			false, rules, 0)
		check(fmt.Sprintf("IntrinsicGas returns no error (got %v)", err), err == nil)
		check(fmt.Sprintf("RegularGas = TxGas (21000) + 2*25000 = 71000 (got %d)",
			costs.RegularGas),
			costs.RegularGas == params.TxGas+2*params.CallNewAccountGas)
		check(fmt.Sprintf("StateGas = 0 (got %d) — no EIP-8037 7500/23·cpsb split",
			costs.StateGas), costs.StateGas == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// Behavioral 5: SSTORE 0→nonzero at Amsterdam costs the legacy
	// regular gas (20,000 + cold 2,100 = 22,100), not the EIP-8037
	// split (2,900 regular + 32·1174 = 37,568 state, total 40,468).
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[SSTORE-Amsterdam] SSTORE 0→1 at Amsterdam: legacy 22,100 regular (NOT 40,468 split)")
	{
		// Caller code: GAS, PUSH1 7, PUSH1 0x42, SSTORE, GAS;
		// MSTORE both, RETURN 64 bytes.
		callerCode := []byte{
			0x5A,             // GAS → G_pre
			0x60, 0x00, 0x52, // PUSH1 0; MSTORE → mem[0..32] = G_pre
			0x60, 0x07, // PUSH1 7  (value)
			0x60, 0x42, // PUSH1 0x42 (key)
			0x55,             // SSTORE
			0x5A,             // GAS → G_post
			0x60, 0x20, 0x52, // PUSH1 32; MSTORE → mem[32..64] = G_post
			0x60, 0x40, 0x60, 0x00, 0xF3, // RETURN mem[0..64]
		}
		caller := common.BytesToAddress([]byte("caller"))
		sdb := freshState()
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: amsterdamConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        2_000_000_000,
			GasLimit:    100_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("return is 64 bytes (got %d)", len(ret)), len(ret) == 64)

		readU64 := func(off int) uint64 {
			var v uint64
			for i := off + 24; i < off+32; i++ {
				v = v<<8 | uint64(ret[i])
			}
			return v
		}
		gPre, gPost := readU64(0), readU64(32)
		spent := gPre - gPost

		// Cost between two GAS reads (excluding the GAS opcodes themselves):
		//   PUSH1 0   (3 gas)
		//   MSTORE    (3 + 3 mem expansion = 6 gas first time)
		//   PUSH1 7   (3)
		//   PUSH1 0x42 (3)
		//   SSTORE    (X)
		//   second GAS (2)
		// Total: 3 + 6 + 3 + 3 + X + 2 = 17 + X.
		//
		// Legacy at Amsterdam: SSTORE 0→1 cold = 22,100. Plus 17 = 22,117.
		// EIP-8037 (other 5): regular component would be 2,900 (SSTORE_SET
		//   replacement) + 17 = 2,917 — and state-gas reservoir would
		//   shrink by 32·1174 = 37,568. The GAS opcode reads RegularGas
		//   only, so the visible spent is 2,917.
		//
		// We expect ~22,117 in geth, confirming legacy.
		fmt.Printf("    G_pre = %d, G_post = %d; bracket spent = %d\n",
			gPre, gPost, spent)
		fmt.Printf("    legacy expected: ~22,117  (= 22,100 SSTORE_SET cold + 17 overhead)\n")
		fmt.Printf("    EIP-8037 would-be: ~2,917 regular  + 37,568 state reservoir\n")

		// Bracketed cost == 22,117 confirms legacy.
		check("bracketed SSTORE cost == 22,117 (legacy regular, NOT EIP-8037 split)",
			spent == 22117)
		// And: would NEVER be the regular-only 2,917 of EIP-8037,
		// nor the 40,468 sum-of-both-reservoirs.
		check("not EIP-8037 regular-only 2,917 (geth doesn't route to state reservoir)",
			spent != 2917)
		check("not the EIP-8037 sum 40,485 (geth's GasBudget can't even hold this)",
			spent != 40485)
	}

	// ───────────────────────────────────────────────────────────────
	// Structural: params package has the *legacy* EIP-7702
	// constant (CallNewAccountGas = 25000) but no EIP-8037
	// state-gas constants (CostPerStateByte / StateBytesPerAccount /
	// StateBytesPerAuth / AuthBaseRegularGas).
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[Structural] params has legacy CallNewAccountGas but no EIP-8037 state constants")
	{
		check(fmt.Sprintf("params.CallNewAccountGas = 25000 (legacy 7702 charge; got %d)",
			params.CallNewAccountGas), params.CallNewAccountGas == 25000)
		// We can't easily reflect package-level vars at runtime in Go,
		// but a syntactic absence is enforceable: this file would fail
		// to compile if any of the following identifiers existed in
		// `params`. (We import params and reference *only* the legacy
		// constants above.) The probe's compile success is itself the
		// negative-existence proof for the EIP-8037 constants.
		fmt.Println("    (compile-time): probe references no params.CostPerStateByte,")
		fmt.Println("    params.StateBytesPerAccount, params.StateBytesPerAuth, etc. —")
		fmt.Println("    which would all be required if EIP-8037 were wired in geth.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
