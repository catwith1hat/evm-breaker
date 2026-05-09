// items/169/probe/check_amount_zero_withdrawal.go — empirical anchor
// for item #169 (EIP-7928 withdrawal recipient amount=0 inclusion in
// BAL).
//
// Source-level audit (item #169 §Findings) found that all six clients
// record the recipient address in the BAL on amount=0 withdrawals
// (the recipient must be present per EIP-7928 §"Scope and Inclusion",
// "Withdrawal recipient addresses, regardless of whether the
// withdrawal amount is non-zero"). Geth in particular has an explicit
// `state.GetBalance(w.Address)` at `consensus/beacon/consensus.go:354`
// with a deliberate comment:
//
//     // ensure that target account is included as a read in the BAL
//     // even if the withdrawal amount is zero
//     state.GetBalance(w.Address)
//
// This probe drives the analogous code path on an in-memory
// `state.StateDB`, applies an amount=0 withdrawal to recipient A,
// builds the resulting BAL via `ConstructionBlockAccessList`, and
// asserts:
//
//   1. A is present in the BAL.
//   2. A has NO `balanceChanges` field (the balance was unchanged
//      because amount=0).
//
// The empirical witness completes the audit picture for #169:
// geth's BAL is spec-aligned. The active divergence is on the
// state-transition side and is the existing #60/#96 finding for
// ethrex (`process_withdrawals` filter at
// `crates/vm/backends/levm/mod.rs:1877, 2109`); the BAL hashes
// match across all six clients, so the chain-split signal is the
// state root, not the BAL hash.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/169/probe/check_amount_zero_withdrawal.go
package main

import (
	"fmt"
	"math/big"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

func mkState() *state.StateDB {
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

// applyWithdrawals replicates the inner loop of
// vendor/go-ethereum/consensus/beacon/consensus.go:Finalize:347-361.
// We inline it instead of wiring the full Beacon engine so the probe
// stays focused on the BAL surface.
func applyWithdrawals(sdb *state.StateDB, withdrawals types.Withdrawals) (*bal.StateAccessList, *bal.StateMutations) {
	for _, w := range withdrawals {
		// Line 354 in beacon/consensus.go: explicit "ensure target
		// account is included as a read in the BAL even if amount=0".
		sdb.GetBalance(w.Address)

		// Lines 356-359: gwei → wei conversion and AddBalance.
		amount := new(uint256.Int).SetUint64(w.Amount)
		amount = amount.Mul(amount, uint256.NewInt(params.GWei))
		sdb.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)
	}
	return sdb.Finalise(true)
}

func balContainsAddress(json string, addr common.Address) bool {
	hexLower := strings.ToLower(addr.Hex())
	plainLower := strings.ToLower(strings.TrimPrefix(addr.Hex(), "0x"))
	js := strings.ToLower(json)
	return strings.Contains(js, hexLower) || strings.Contains(js, plainLower)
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

	recipient := common.HexToAddress("0x" + strings.Repeat("AA", 20))
	otherRecipient := common.HexToAddress("0x" + strings.Repeat("BB", 20))

	// ── C1: amount=0 withdrawal to recipient A ─────────────────
	sdb := mkState()
	body := types.Withdrawals{
		{Index: 0, Validator: 1, Address: recipient, Amount: 0},
	}
	accesses, mutations := applyWithdrawals(sdb, body)

	cbal := bal.NewConstructionBlockAccessList()
	// Per state_processor.go, withdrawals run in the post-execution
	// finalize phase (block_access_index = n+1). For this isolated
	// probe with no user txs, n=0 so post-exec index = 1.
	cbal.AddBlockFinalizeMutations(mutations)
	cbal.AddAccesses(accesses)
	json := cbal.ToEncodingObj().JSONString()

	fmt.Println("=== C1: amount=0 withdrawal to A ===")
	fmt.Println(json)
	fmt.Println()

	hasA := balContainsAddress(json, recipient)
	check(fmt.Sprintf("C1: recipient %s is in BAL on amount=0 withdrawal "+
		"(spec mandate)", recipient.Hex()), hasA)

	// Also: no balance_changes for A (the balance was unchanged).
	// Search for "balanceChanges" inside the recipient's JSON object.
	addrLower := strings.ToLower(recipient.Hex())
	idx := strings.Index(strings.ToLower(json), addrLower)
	hasBalChange := false
	if idx >= 0 {
		// Look forward 400 chars for "balanceChanges" (the JSON object
		// for this address).
		end := idx + 400
		if end > len(json) {
			end = len(json)
		}
		hasBalChange = strings.Contains(json[idx:end], "balanceChanges")
	}
	check(fmt.Sprintf("C1: recipient %s has NO balanceChanges "+
		"(amount was 0 → no balance to record)", recipient.Hex()), !hasBalChange)

	// ── C2: amount>0 withdrawal to B (positive control) ────────
	sdb2 := mkState()
	body2 := types.Withdrawals{
		{Index: 1, Validator: 2, Address: otherRecipient, Amount: 32_000_000_000},
	}
	accesses2, mutations2 := applyWithdrawals(sdb2, body2)
	cbal2 := bal.NewConstructionBlockAccessList()
	cbal2.AddBlockFinalizeMutations(mutations2)
	cbal2.AddAccesses(accesses2)
	json2 := cbal2.ToEncodingObj().JSONString()

	fmt.Println("=== C2: amount>0 withdrawal to B (positive control) ===")
	fmt.Println(json2)
	fmt.Println()

	hasB := balContainsAddress(json2, otherRecipient)
	check(fmt.Sprintf("C2: recipient %s in BAL on amount>0 withdrawal",
		otherRecipient.Hex()), hasB)

	addr2Lower := strings.ToLower(otherRecipient.Hex())
	idx2 := strings.Index(strings.ToLower(json2), addr2Lower)
	hasBalChange2 := false
	if idx2 >= 0 {
		end := idx2 + 400
		if end > len(json2) {
			end = len(json2)
		}
		hasBalChange2 = strings.Contains(json2[idx2:end], "balanceChanges")
	}
	check(fmt.Sprintf("C2: recipient %s HAS balanceChanges "+
		"(amount>0 → balance change)", otherRecipient.Hex()), hasBalChange2)

	// ── _ ──
	_ = big.NewInt(0)

	fmt.Println()
	fmt.Println("Summary:")
	fmt.Println("  C1 confirms geth's spec-aligned behaviour on amount=0:")
	fmt.Println("  the recipient is in BAL with empty balance_changes,")
	fmt.Println("  matching consensus/beacon/consensus.go:354's explicit")
	fmt.Println("  GetBalance comment. The other 5 clients reach the same")
	fmt.Println("  observable via their own withdrawal-touch paths (per")
	fmt.Println("  item #169 §Findings).")
	fmt.Println()
	fmt.Println("  ethrex's internal inconsistency (BAL records, state pipeline")
	fmt.Println("  filters amount > 0 in process_withdrawals) is the existing")
	fmt.Println("  #60 / #96 finding — chain-split signal is the state root,")
	fmt.Println("  NOT the BAL hash. This probe doesn't witness the ethrex")
	fmt.Println("  divergence (it's a state-side bug); it confirms the BAL-side")
	fmt.Println("  picture is uniform.")

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
