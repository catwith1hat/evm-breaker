// check_selfdestruct.go — empirical anchor for item #70's
// SELFDESTRUCT 2×2 semantic matrix at Prague/Osaka.
//
// Covers H1 (constants), H2 (same-tx-create flag via
// StateDB.IsNewContract), H3 (the four end-states of the (sameTxCreate?
// × selfTarget?) matrix), H6 (journal rollback on REVERT), and H7
// (EIP-7702 EOA self-destruct case).
//
// The four matrix cases:
//   A (Y, N): self created in same tx, self != beneficiary →
//             balance moves to beneficiary; self deleted at tx end.
//   B (Y, Y): self created in same tx, self == beneficiary →
//             balance burned (transferred to self then zeroed);
//             self deleted at tx end.
//   C (N, N): self pre-existing, self != beneficiary → balance moves
//             to beneficiary; self persists with zero balance.
//   D (N, Y): self pre-existing, self == beneficiary → balance
//             unchanged (no-op).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/070/probe/check_selfdestruct.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

func newState() *state.StateDB {
	db, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return db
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

	// ── H1: constants ────────────────────────────────────────────
	fmt.Println("[H1] SELFDESTRUCT gas constants")
	check(fmt.Sprintf("SelfdestructGasEIP150 = 5000 (got %d)", params.SelfdestructGasEIP150),
		params.SelfdestructGasEIP150 == 5000)
	check(fmt.Sprintf("ColdAccountAccessCostEIP2929 = 2600 (got %d)", params.ColdAccountAccessCostEIP2929),
		params.ColdAccountAccessCostEIP2929 == 2600)
	check(fmt.Sprintf("CreateBySelfdestructGas = 25000 (got %d)", params.CreateBySelfdestructGas),
		params.CreateBySelfdestructGas == 25000)
	// Refund variable still exists at 24000 but is post-London disabled
	// at the gas-table level (refund_enabled=false post-EIP-3529).
	check(fmt.Sprintf("SelfdestructRefundGas = 24000 (variable; post-London not triggered) (got %d)",
		params.SelfdestructRefundGas),
		params.SelfdestructRefundGas == 24000)

	// ── H2 + H3 + H7: 2×2 matrix on geth's StateDB ───────────────
	fmt.Println("\n[H2 + H3] 2×2 semantic matrix on StateDB")

	type matrixCase struct {
		name              string
		sameTxCreate      bool
		selfIsBeneficiary bool
		preBalance        uint64
		// Expected post-state:
		wantSelfBalance        uint64
		wantBeneficiaryBalance uint64
		wantSelfDestructed     bool
	}
	for _, c := range []matrixCase{
		{
			name:                   "A (Y, N): same-tx + external beneficiary → transfer + delete",
			sameTxCreate:           true,
			selfIsBeneficiary:      false,
			preBalance:             100,
			wantSelfBalance:        0,
			wantBeneficiaryBalance: 100,
			wantSelfDestructed:     true,
		},
		{
			name:                   "B (Y, Y): same-tx + self-beneficiary → BURN",
			sameTxCreate:           true,
			selfIsBeneficiary:      true,
			preBalance:             100,
			wantSelfBalance:        0, // burned: balance → self → zeroed
			wantBeneficiaryBalance: 0, // = self
			wantSelfDestructed:     true,
		},
		{
			name:                   "C (N, N): pre-existing + external beneficiary → transfer, persist",
			sameTxCreate:           false,
			selfIsBeneficiary:      false,
			preBalance:             100,
			wantSelfBalance:        0, // drained but not destroyed
			wantBeneficiaryBalance: 100,
			wantSelfDestructed:     false,
		},
		{
			name:                   "D (N, Y): pre-existing + self-beneficiary → NO-OP",
			sameTxCreate:           false,
			selfIsBeneficiary:      true,
			preBalance:             100,
			wantSelfBalance:        100, // unchanged
			wantBeneficiaryBalance: 100, // = self
			wantSelfDestructed:     false,
		},
	} {
		s := newState()
		self := common.HexToAddress("0xa1aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		var beneficiary common.Address
		if c.selfIsBeneficiary {
			beneficiary = self
		} else {
			beneficiary = common.HexToAddress("0xb1bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
		}

		// Set up self's state.
		s.AddBalance(self, uint256.NewInt(c.preBalance), tracing.BalanceIncreaseRewardTransactionFee)
		if c.sameTxCreate {
			s.CreateContract(self) // marks newContract=true
		}
		// Confirm sameTxCreate flag.
		gotIsNew := s.IsNewContract(self)
		check(fmt.Sprintf("[%s] IsNewContract(self) = %v (want %v)",
			c.name, gotIsNew, c.sameTxCreate),
			gotIsNew == c.sameTxCreate)

		// Simulate opSelfdestruct6780's logic verbatim:
		//   if newContract {
		//     if self != beneficiary { AddBalance(beneficiary) }
		//     SubBalance(self); SelfDestruct(self);
		//   }
		//   if !newContract && self != beneficiary {
		//     SubBalance(self); AddBalance(beneficiary)
		//   }
		balance := s.GetBalance(self).Clone()
		newContract := s.IsNewContract(self)
		if newContract {
			if self != beneficiary {
				s.AddBalance(beneficiary, balance, tracing.BalanceIncreaseSelfdestruct)
			}
			s.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
			s.SelfDestruct(self)
		}
		if !newContract && self != beneficiary {
			s.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
			s.AddBalance(beneficiary, balance, tracing.BalanceIncreaseSelfdestruct)
		}

		// Inspect end-state.
		gotSelfBal := s.GetBalance(self).Uint64()
		gotBeneficiaryBal := s.GetBalance(beneficiary).Uint64()
		gotDestructed := s.HasSelfDestructed(self)
		check(fmt.Sprintf("[%s] self balance = %d (want %d)",
			c.name, gotSelfBal, c.wantSelfBalance),
			gotSelfBal == c.wantSelfBalance)
		check(fmt.Sprintf("[%s] beneficiary balance = %d (want %d)",
			c.name, gotBeneficiaryBal, c.wantBeneficiaryBalance),
			gotBeneficiaryBal == c.wantBeneficiaryBalance)
		check(fmt.Sprintf("[%s] HasSelfDestructed(self) = %v (want %v)",
			c.name, gotDestructed, c.wantSelfDestructed),
			gotDestructed == c.wantSelfDestructed)
	}

	// ── H6: journal rollback on REVERT after SELFDESTRUCT ────────
	fmt.Println("\n[H6] journal rollback: REVERT after SELFDESTRUCT undoes destruction")
	{
		s := newState()
		self := common.HexToAddress("0xc1ccccccccccccccccccccccccccccccccccccc1")
		beneficiary := common.HexToAddress("0xc2cccccccccccccccccccccccccccccccccccccc")
		s.AddBalance(self, uint256.NewInt(500), tracing.BalanceIncreaseRewardTransactionFee)
		s.CreateContract(self)

		// Outer snapshot at frame entry.
		snap := s.Snapshot()

		// Execute SELFDESTRUCT (Case A: same-tx + external).
		balance := s.GetBalance(self).Clone()
		s.AddBalance(beneficiary, balance, tracing.BalanceIncreaseSelfdestruct)
		s.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
		s.SelfDestruct(self)

		// Verify in-frame: destroyed, balance moved.
		check("after SELFDESTRUCT: HasSelfDestructed = true",
			s.HasSelfDestructed(self))
		check("after SELFDESTRUCT: self balance = 0",
			s.GetBalance(self).Uint64() == 0)
		check("after SELFDESTRUCT: beneficiary balance = 500",
			s.GetBalance(beneficiary).Uint64() == 500)

		// Frame REVERTs.
		s.RevertToSnapshot(snap)

		// Verify after revert: destruction undone, balance restored.
		check("after REVERT: HasSelfDestructed = false (rolled back)",
			!s.HasSelfDestructed(self))
		check("after REVERT: self balance = 500 (restored)",
			s.GetBalance(self).Uint64() == 500)
		check("after REVERT: beneficiary balance = 0 (transfer rolled back)",
			s.GetBalance(beneficiary).Uint64() == 0)
		check("after REVERT: IsNewContract still true (CreateContract preserved across snapshot)",
			s.IsNewContract(self))
	}

	// ── H7: EIP-7702 EOA self-destruct ───────────────────────────
	// Setup: A is an EOA with a 7702 designator; the EOA's own state
	// has nonce ≥ 1 + designator code, but `IsNewContract` returns
	// false because the EOA was not created via CREATE in this tx.
	// Therefore SELFDESTRUCT against itself falls into Case D (no-op).
	fmt.Println("\n[H7] EIP-7702 EOA self-destruct → Case D (no deletion)")
	{
		s := newState()
		eoa := common.HexToAddress("0xee0aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		target := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
		designator := types.AddressToDelegation(target)

		// Install 7702 designator at the EOA: code + nonce, but NO
		// CreateContract call (this is auth-installed, not CREATE).
		s.SetCode(eoa, designator, tracing.CodeChangeAuthorization)
		s.SetNonce(eoa, 1, tracing.NonceChangeAuthorization)
		s.AddBalance(eoa, uint256.NewInt(777), tracing.BalanceIncreaseRewardTransactionFee)

		// Confirm the EOA was NOT created in this tx (no CreateContract
		// call → newContract = false).
		check("EOA via 7702 auth: IsNewContract = false (no CreateContract call)",
			!s.IsNewContract(eoa))

		// Self-destruct against self. Per geth's logic, both branches
		// skip → Case D (no-op).
		balance := s.GetBalance(eoa).Clone()
		newContract := s.IsNewContract(eoa)
		// Inline opSelfdestruct6780 logic with self == beneficiary:
		if newContract {
			// self == beneficiary, skip AddBalance.
			s.SubBalance(eoa, balance, tracing.BalanceDecreaseSelfdestruct)
			s.SelfDestruct(eoa)
		}
		// !newContract && self != beneficiary is false (since self == beneficiary).
		// → both branches skip.

		check("Case D: HasSelfDestructed(EOA) = false",
			!s.HasSelfDestructed(eoa))
		check("Case D: EOA balance unchanged = 777",
			s.GetBalance(eoa).Uint64() == 777)
		check("Case D: EOA designator code preserved",
			len(s.GetCode(eoa)) == 23)
	}

	// ── Final-tx-end deletion semantics (Case A) ─────────────────
	// HasSelfDestructed marks for deletion; actual delete happens on
	// Finalise(deleteEmptyObjects=true). Verify the lifecycle.
	fmt.Println("\n[lifecycle] HasSelfDestructed → Finalise → account gone")
	{
		s := newState()
		self := common.HexToAddress("0xd1dddddddddddddddddddddddddddddddddddddd")
		s.AddBalance(self, uint256.NewInt(1), tracing.BalanceIncreaseRewardTransactionFee)
		s.CreateContract(self)
		balance := s.GetBalance(self).Clone()
		s.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
		s.SelfDestruct(self)
		check("before Finalise: HasSelfDestructed = true",
			s.HasSelfDestructed(self))
		s.Finalise(true)
		check("after Finalise: account is Empty (deleted)",
			s.Empty(self))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
