// items/169/probe/check_amount_zero_withdrawal.go — empirical anchor
// for item #169 (EIP-7928 withdrawal recipient amount=0 inclusion in
// BAL).
//
// Source-level audit (item #169 §Findings) found that all six clients
// record the recipient address in the BAL on amount=0 withdrawals
// (the recipient must be present per EIP-7928 §"Scope and Inclusion",
// "Withdrawal recipient addresses, regardless of whether the
// withdrawal amount is non-zero"). In geth v1.17.11-40,
// `core/state_processor.go:ProcessWithdrawals` calls `StateDB.AddBalance`
// unconditionally for every withdrawal, which calls `getOrNewStateObject` ->
// `getStateObject` -> `s.stateAccessList.AccountRead(addr)` even when
// `amount == 0`, while `finaliseAmsterdam` omits `BalanceChange` when the
// balance did not change and triggers EIP-161 empty-account deletion via
// `stateObject.AddBalance` -> `s.touch()`.
//
// This probe drives `core.ProcessWithdrawals` directly on an in-memory
// `state.StateDB`, applies:
//   C1: amount=0 withdrawal to absent recipient A
//   C2: amount>0 withdrawal to recipient B (positive control)
//   C3: amount=0 withdrawal to pre-existing empty account C (checks EIP-161
//       deletion in sequential path + BAL inclusion, and contrasts with
//       `StateDB.ApplyBlockAccessList` parallel root path)
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/169/probe/check_amount_zero_withdrawal.go
package main

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

func mkState(db state.Database, root common.Hash) *state.StateDB {
	sdb, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return sdb
}

func runWithdrawals(sdb *state.StateDB, withdrawals types.Withdrawals) *bal.BlockAccessList {
	blockCtx := vm.BlockContext{
		BlockNumber: big.NewInt(1),
		Time:        1,
		Random:      &common.Hash{},
	}
	evm := vm.NewEVM(blockCtx, sdb, params.AllDevChainProtocolChanges, vm.Config{})
	cbal := bal.NewConstructionBlockAccessList()
	core.ProcessWithdrawals(withdrawals, evm, 1, cbal)
	return cbal.ToEncodingObj()
}

func findAccount(list *bal.BlockAccessList, addr common.Address) (bal.AccountAccess, bool) {
	for _, acc := range *list {
		if acc.Address == addr {
			return acc, true
		}
	}
	return bal.AccountAccess{}, false
}

func mustJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "    ")
	if err != nil {
		panic(err)
	}
	return string(b)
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
	emptyAccount := common.HexToAddress("0x" + strings.Repeat("CC", 20))

	// ── C1: amount=0 withdrawal to recipient A ─────────────────
	db1 := state.NewDatabaseForTesting()
	sdb := mkState(db1, types.EmptyRootHash)
	body := types.Withdrawals{
		{Index: 0, Validator: 1, Address: recipient, Amount: 0},
	}
	enc1 := runWithdrawals(sdb, body)

	fmt.Println("=== C1: amount=0 withdrawal to A ===")
	fmt.Println(mustJSON(enc1))
	fmt.Println()

	accA, hasA := findAccount(enc1, recipient)
	check(fmt.Sprintf("C1: recipient %s is in BAL on amount=0 withdrawal "+
		"(spec mandate)", recipient.Hex()), hasA)
	check(fmt.Sprintf("C1: recipient %s has NO balanceChanges "+
		"(amount was 0 → no balance to record)", recipient.Hex()), len(accA.BalanceChanges) == 0)

	// ── C2: amount>0 withdrawal to B (positive control) ────────
	db2 := state.NewDatabaseForTesting()
	sdb2 := mkState(db2, types.EmptyRootHash)
	body2 := types.Withdrawals{
		{Index: 1, Validator: 2, Address: otherRecipient, Amount: 32_000_000_000},
	}
	enc2 := runWithdrawals(sdb2, body2)

	fmt.Println("=== C2: amount>0 withdrawal to B (positive control) ===")
	fmt.Println(mustJSON(enc2))
	fmt.Println()

	accB, hasB := findAccount(enc2, otherRecipient)
	check(fmt.Sprintf("C2: recipient %s in BAL on amount>0 withdrawal",
		otherRecipient.Hex()), hasB)
	check(fmt.Sprintf("C2: recipient %s HAS balanceChanges "+
		"(amount>0 → balance change)", otherRecipient.Hex()), len(accB.BalanceChanges) == 1 && accB.BalanceChanges[0].PostBalance.Cmp(new(uint256.Int).Mul(uint256.NewInt(32_000_000_000), uint256.NewInt(params.GWei))) == 0)

	// ── C3: amount=0 withdrawal to pre-existing empty account C ─
	db3 := state.NewDatabaseForTesting()
	seed := mkState(db3, types.EmptyRootHash)
	seed.CreateAccount(emptyAccount)
	rootPre, err := seed.Commit(params.Rules{IsEIP158: false}, 0)
	if err != nil {
		panic(err)
	}

	rules := params.AllDevChainProtocolChanges.Rules(big.NewInt(1), true, 1)

	seq := mkState(db3, rootPre)
	body3 := types.Withdrawals{
		{Index: 2, Validator: 3, Address: emptyAccount, Amount: 0},
	}
	enc3 := runWithdrawals(seq, body3)
	seqRoot := seq.IntermediateRoot(rules)

	fmt.Println("=== C3: amount=0 withdrawal to pre-existing empty account C ===")
	fmt.Println(mustJSON(enc3))
	fmt.Printf("rootPre=%s  seqRoot=%s  emptyRoot=%s\n", rootPre.Hex(), seqRoot.Hex(), types.EmptyRootHash.Hex())

	accC, hasC := findAccount(enc3, emptyAccount)
	check("C3: pre-existing empty recipient C is in BAL", hasC)
	check("C3: pre-existing empty recipient C has NO balanceChanges", len(accC.BalanceChanges) == 0)
	check("C3: sequential ProcessWithdrawals deletes pre-existing empty C (EIP-161)", seqRoot == types.EmptyRootHash)

	balOnly := mkState(db3, rootPre)
	if err := balOnly.ApplyBlockAccessList(enc3); err != nil {
		panic(err)
	}
	balRoot := balOnly.IntermediateRoot(rules)
	fmt.Printf("ApplyBlockAccessList root=%s (matches seqRoot? %v)\n", balRoot.Hex(), balRoot == seqRoot)

	fmt.Println()
	fmt.Println("Summary:")
	fmt.Println("  C1/C2/C3 confirm geth sequential ProcessWithdrawals is spec-aligned on")
	fmt.Println("  both BAL inclusion (amount=0 recipient in BAL with empty balanceChanges)")
	fmt.Println("  and state-side EIP-161 deletion of pre-existing empty accounts.")
	fmt.Println("  Note: ApplyBlockAccessList skips !entry.mutated() entries, so on a")
	fmt.Println("  synthetic pre-existing empty account C, parallel BAL root computation")
	fmt.Println("  retains C unless caught downstream.")

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
