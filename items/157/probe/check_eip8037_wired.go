// check_eip8037_wired.go — empirical anchor for item #157's
// **REMEDIATED** finding: geth at the current vendor pin
// implements EIP-8037 (state-gas reservoir) fully.
//
// Replaces the prior `check_eip8037_unwired.go` which asserted
// the absence of EIP-8037 wiring. That probe was committed
// against an outdated assumption (geth = scaffolding only) and
// against an outdated `core.IntrinsicGas` signature; it didn't
// compile and never actually witnessed the asserted behaviour.
//
// In the meantime, geth has merged EIP-8037 fully:
//
//   * vendor/go-ethereum commit `3c21252fe core: implement
//     EIP-8037: state creation gas cost increase` (2026-04-26)
//     plus 5 follow-up "core: apply fixes for 8037" commits.
//     All ancestors of HEAD (`73944e3`).
//
// This probe witnesses the wiring positively:
//
//   * vm.GasCosts and vm.GasBudget carry StateGas (scaffolding,
//     unchanged).
//   * GasBudget.Charge() consumes StateGas correctly.
//   * GasBudget.CanAfford() returns false when StateGas
//     insufficient (with spillover to RegularGas considered).
//   * GasBudget.Refund() adds StateGas.
//   * core.IntrinsicGas() with EIP-7702 auth list and
//     cost_per_state_byte > 0 returns StateGas reflecting
//     `auth_count * (AuthorizationCreationSize + AccountCreationSize) * cpsb`.
//   * params has the EIP-8037 constants (AccountCreationSize,
//     AuthorizationCreationSize, CreateGasAmsterdam).
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/157/probe/check_eip8037_wired.go
package main

import (
	"fmt"
	"os"
	"reflect"

	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
)

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("    PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("    FAIL  %s\n", name)
		}
	}

	// ── [Structural] vm.GasCosts and vm.GasBudget have RegularGas + StateGas ──
	fmt.Println("[Structural] vm.GasCosts and vm.GasBudget carry RegularGas + StateGas")
	{
		gc := reflect.TypeOf(vm.GasCosts{})
		_, hasReg := gc.FieldByName("RegularGas")
		_, hasState := gc.FieldByName("StateGas")
		check("vm.GasCosts has RegularGas field", hasReg)
		check("vm.GasCosts has StateGas field", hasState)

		gb := reflect.TypeOf(vm.GasBudget{})
		_, hasRegB := gb.FieldByName("RegularGas")
		_, hasStateB := gb.FieldByName("StateGas")
		check("vm.GasBudget has RegularGas field", hasRegB)
		check("vm.GasBudget has StateGas field", hasStateB)
	}
	fmt.Println()

	// ── [Charge] GasBudget.Charge() correctly consumes StateGas ──
	fmt.Println("[Charge] GasBudget.Charge() consumes StateGas (EIP-8037 wired)")
	{
		// Mixed-cost charge: RegularGas=200, StateGas=500.
		gb := vm.GasBudget{RegularGas: 1000, StateGas: 1000}
		cost := vm.GasCosts{RegularGas: 200, StateGas: 500}
		_, ok := gb.Charge(cost)
		check("Charge succeeded (got true)", ok)
		check(fmt.Sprintf("RegularGas: 1000 → 800 (got %d)", gb.RegularGas),
			gb.RegularGas == 800)
		check(fmt.Sprintf("StateGas: 1000 → 500 — cost.StateGas=500 CONSUMED (got %d)",
			gb.StateGas), gb.StateGas == 500)

		// Pure-state charge.
		gb2 := vm.GasBudget{RegularGas: 1000, StateGas: 1000}
		_, ok2 := gb2.Charge(vm.GasCosts{StateGas: 999})
		check("Pure-state Charge succeeds", ok2)
		check(fmt.Sprintf("Pure-state Charge: RegularGas unchanged at 1000 (got %d)",
			gb2.RegularGas), gb2.RegularGas == 1000)
		check(fmt.Sprintf("Pure-state Charge: StateGas 1000 → 1 (got %d)",
			gb2.StateGas), gb2.StateGas == 1)
	}
	fmt.Println()

	// ── [CanAfford] GasBudget.CanAfford() considers StateGas ──
	fmt.Println("[CanAfford] GasBudget.CanAfford() considers StateGas (with spillover)")
	{
		// Budget has no StateGas, no RegularGas to spill — should reject huge state cost.
		gb := vm.GasBudget{RegularGas: 100, StateGas: 0}
		costs := vm.GasCosts{StateGas: 1_000_000_000}
		check("CanAfford(StateGas=10^9) on a budget with StateGas=0 + RegularGas=100 returns false (insufficient)",
			!gb.CanAfford(costs))

		// Budget has enough RegularGas to spill — should accept.
		gb2 := vm.GasBudget{RegularGas: 10_000_000_000, StateGas: 0}
		check("CanAfford(StateGas=10^9) when RegularGas can absorb spillover returns true",
			gb2.CanAfford(costs))

		// Regular insufficient regardless of state.
		gb3 := vm.GasBudget{RegularGas: 1000, StateGas: 0}
		check("CanAfford(RegularGas=2000) on a budget with RegularGas=1000 returns false",
			!gb3.CanAfford(vm.GasCosts{RegularGas: 2000}))
	}
	fmt.Println()

	// ── [Refund] GasBudget.Refund() adds StateGas ──
	fmt.Println("[Refund] GasBudget.Refund() adds StateGas (EIP-8037 wired)")
	{
		// Refund of mixed budget.
		gb := vm.GasBudget{RegularGas: 100, StateGas: 100}
		other := vm.GasBudget{RegularGas: 50, StateGas: 50}
		_, _ = gb.Refund(other)
		check(fmt.Sprintf("RegularGas: 100 + 50 = 150 (got %d)", gb.RegularGas),
			gb.RegularGas == 150)
		check(fmt.Sprintf("StateGas: 100 + 50 = 150 — Refund ADDS other.StateGas (got %d)",
			gb.StateGas), gb.StateGas == 150)
	}
	fmt.Println()

	// ── [IntrinsicGas] EIP-7702 auth list with cpsb=1174 charges StateGas ──
	fmt.Println("[IntrinsicGas] EIP-7702 auth list with cpsb=1174 charges StateGas (EIP-8037 wired)")
	{
		authList := []types.SetCodeAuthorization{{}, {}}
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
			IsAmsterdam:      true,
		}
		// cpsb = 1174 (the bal-devnet pinned value); auth cost
		// = 2 * (AuthorizationCreationSize + AccountCreationSize) * cpsb
		// = 2 * (23 + 112) * 1174 = 2 * 135 * 1174 = 316,980
		const cpsb uint64 = 1174
		expectedStateGas := uint64(2) * (params.AuthorizationCreationSize + params.AccountCreationSize) * cpsb

		costs, err := core.IntrinsicGas(nil, nil, authList, false, rules, cpsb)
		check(fmt.Sprintf("IntrinsicGas returns no error (got %v)", err),
			err == nil)
		// EIP-8037 splits the prior 25000-per-auth-tuple charge:
		//   regular = TxAuthTupleRegularGas (= 7500) per tuple
		//   state   = (AuthorizationCreationSize + AccountCreationSize) * cpsb per tuple
		expectedRegular := params.TxGas + uint64(len(authList))*params.TxAuthTupleRegularGas
		check(fmt.Sprintf("RegularGas = TxGas + 2*TxAuthTupleRegularGas (= 21000 + 2*7500 = %d) (got %d)",
			expectedRegular, costs.RegularGas),
			costs.RegularGas == expectedRegular)
		check(fmt.Sprintf("StateGas = 2 * (23+112) * %d = %d (got %d) — EIP-8037 wired",
			cpsb, expectedStateGas, costs.StateGas),
			costs.StateGas == expectedStateGas)

		// Negative control: cpsb=0 → StateGas=0.
		costs0, err0 := core.IntrinsicGas(nil, nil, authList, false, rules, 0)
		check("IntrinsicGas with cpsb=0 returns no error", err0 == nil)
		check(fmt.Sprintf("StateGas = 0 with cpsb=0 (got %d)", costs0.StateGas),
			costs0.StateGas == 0)
	}
	fmt.Println()

	// ── [Constants] EIP-8037 constants present ──
	fmt.Println("[Constants] EIP-8037 constants in params")
	{
		check(fmt.Sprintf("params.AccountCreationSize = 112 (got %d)",
			params.AccountCreationSize),
			params.AccountCreationSize == 112)
		check(fmt.Sprintf("params.AuthorizationCreationSize = 23 (got %d)",
			params.AuthorizationCreationSize),
			params.AuthorizationCreationSize == 23)
		check(fmt.Sprintf("params.CreateGasAmsterdam = 9000 (got %d)",
			params.CreateGasAmsterdam),
			params.CreateGasAmsterdam == 9000)
	}
	fmt.Println()

	fmt.Println("Summary:")
	fmt.Println("  geth at vendor pin v1.17.2-116-g73944e329 implements EIP-8037 fully.")
	fmt.Println("  Witness:")
	fmt.Println("    * vm.GasCosts/GasBudget carry StateGas (was already scaffold).")
	fmt.Println("    * GasBudget.Charge / CanAfford / Refund correctly handle StateGas.")
	fmt.Println("    * IntrinsicGas(authList, cpsb>0) returns StateGas =")
	fmt.Println("      n * (AuthorizationCreationSize + AccountCreationSize) * cpsb.")
	fmt.Println("    * params has AccountCreationSize=112, AuthorizationCreationSize=23,")
	fmt.Println("      CreateGasAmsterdam=9000.")
	fmt.Println()
	fmt.Println("Item #157 closes as remediated; splits=[geth] → []; impact=custom-chain")
	fmt.Println("→ none. The original audit's 'geth ships only scaffolding' headline was")
	fmt.Println("inaccurate from day one — the EIP-8037 implementation commit")
	fmt.Println("3c21252fe (2026-04-26) is an ancestor of the audit's original vendor pin.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
