// check_cross_tx_exists.go — empirical anchor for item #163's
// cross-tx EIP-7702 / EIP-8037 "exists pollution" finding.
//
// Strategy: build a real `state.StateDB` and walk through the
// scenario fixed by ethrex commit d71b53d68 ("fix(levm): restore
// exists flag on transaction revert"):
//
//   1. Pre-state has a fresh authority address X that is NOT in
//      the trie (state.Exist(X) == false).
//   2. Tx A (a normal EIP-1559 tx) calls a helper which CALLs X
//      with 1 wei (touching X), then top-level REVERTs. This is
//      simulated here by AddBalance(X, 1) inside a snapshot, then
//      RevertToSnapshot.
//   3. After the revert, geth's StateDB correctly resets the
//      "exists" view of X — Exist(X) returns false again, because
//      RevertToSnapshot rolls back the create-on-touch journal
//      entry that AddBalance produces for a previously-empty
//      account.
//   4. Tx B (the EIP-7702 SetCode tx) processes its auth tuple
//      with authority X. The refund formula
//      (state_transition.go:applyAuthorization) is:
//          if sdb.Exist(authority) { refund += 25000 - 12500 }
//      Because Exist(X) is false post-revert, refund == 0. Net
//      authority cost is the full PER_EMPTY_ACCOUNT_COST = 25000.
//
//   In ethrex pre-fix (≤ v11.0.0-4-g3aaeae948), the analogous
//   "exists" flag in the per-tx cache was never restored on
//   restore_cache_state, so step 4 saw exists=true and refunded
//   12500 (or, on Amsterdam, credited STATE_GAS_NEW_ACCOUNT to
//   the state-gas reservoir). Probe confirms the canonical
//   geth path; ethrex parity is exercised separately by the
//   blockchain_test fixture in items/163/fixture/.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/163/probe/check_cross_tx_exists.go
package main

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

var (
	errChainIDMismatch    = errors.New("authorization wrong chain id")
	errInvalidSignature   = errors.New("authorization invalid signature")
	errDestinationHasCode = errors.New("authorization destination has code")
	errNonceMismatch      = errors.New("authorization nonce mismatch")
)

// applyAuthInline mirrors stateTransition.applyAuthorization
// from state_transition.go:644-668 verbatim using geth's live
// state primitives. The single behaviour we care about for this
// probe is the `if sdb.Exist(authority)` refund branch, which is
// the exact predicate ethrex got wrong cross-tx.
func applyAuthInline(sdb *state.StateDB, chainID *big.Int, auth *types.SetCodeAuthorization, refund *uint64) (common.Address, error) {
	if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(chainID) != 0 {
		return common.Address{}, errChainIDMismatch
	}
	if auth.Nonce+1 < auth.Nonce {
		return common.Address{}, errors.New("nonce overflow")
	}
	authority, err := auth.Authority()
	if err != nil {
		return common.Address{}, fmt.Errorf("%w: %v", errInvalidSignature, err)
	}
	sdb.AddAddressToAccessList(authority)
	code := sdb.GetCode(authority)
	if _, ok := types.ParseDelegation(code); len(code) != 0 && !ok {
		return authority, errDestinationHasCode
	}
	if have := sdb.GetNonce(authority); have != auth.Nonce {
		return authority, errNonceMismatch
	}
	if sdb.Exist(authority) {
		*refund += 25000 - 12500
	}
	sdb.SetNonce(authority, auth.Nonce+1, tracing.NonceChangeAuthorization)
	if auth.Address == (common.Address{}) {
		sdb.SetCode(authority, nil, tracing.CodeChangeAuthorizationClear)
	} else {
		sdb.SetCode(authority, types.AddressToDelegation(auth.Address),
			tracing.CodeChangeAuthorization)
	}
	return authority, nil
}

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

func sign(key *ecdsa.PrivateKey, chainID uint64, target common.Address, nonce uint64) types.SetCodeAuthorization {
	auth := types.SetCodeAuthorization{
		ChainID: *uint256.NewInt(chainID),
		Address: target,
		Nonce:   nonce,
	}
	signed, err := types.SignSetCode(key, auth)
	if err != nil {
		panic(err)
	}
	return signed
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

	chainID := big.NewInt(1)
	delegationTarget := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	sender := common.HexToAddress("0x000000000000000000000000000000000000aaaa")

	// ── Scenario A (control): no preceding revert-touch tx ──
	// The EIP-7702 SetCode tx authorizes a fresh authority X. X is
	// NOT in the pre-state. Refund must be 0.
	fmt.Println("[A] control: only EIP-7702 tx; authority X is fresh → refund == 0")
	var refundA uint64
	{
		sdb := mkState()
		key, _ := crypto.GenerateKey()
		authority := crypto.PubkeyToAddress(key.PublicKey)
		sdb.AddBalance(sender, uint256.NewInt(1_000_000), tracing.BalanceIncreaseGenesisBalance)

		check("pre-A: sdb.Exist(X) == false (fresh authority)",
			!sdb.Exist(authority))

		// Bump sender nonce (per state_transition.go).
		sdb.SetNonce(sender, 1, tracing.NonceChangeEoACall)

		// EIP-7702 auth processing.
		a := sign(key, 1, delegationTarget, 0)
		_, err := applyAuthInline(sdb, chainID, &a, &refundA)
		check(fmt.Sprintf("A: applyAuthInline ok (got %v)", err), err == nil)
		check(fmt.Sprintf("A: refund == 0 (got %d) — fresh authority, no refund",
			refundA), refundA == 0)
		check(fmt.Sprintf("A: authority.nonce == 1 post-auth (got %d)",
			sdb.GetNonce(authority)), sdb.GetNonce(authority) == 1)
	}

	// ── Scenario B (the bug surface): preceding tx touched X, then reverted ──
	// Tx 1 simulates: helper CALLs X with 1 wei (touch via
	// AddBalance which marks X dirty + creates X), then top-level
	// REVERTs. We model the revert as RevertToSnapshot. In geth,
	// this rolls back the create-on-touch entry → Exist(X) is false
	// again. Tx 2 (EIP-7702) then sees a fresh X → no refund.
	fmt.Println()
	fmt.Println("[B] bug surface: preceding revert-touch tx ran on X → still no refund")
	var refundB uint64
	{
		sdb := mkState()
		key, _ := crypto.GenerateKey()
		authority := crypto.PubkeyToAddress(key.PublicKey)
		sdb.AddBalance(sender, uint256.NewInt(1_000_000), tracing.BalanceIncreaseGenesisBalance)

		check("pre-B: sdb.Exist(X) == false (fresh authority)",
			!sdb.Exist(authority))

		// ─── Tx 1: revert-touch of X ───
		// Open a snapshot at top-of-tx (geth semantic: each tx
		// stages its writes on top of the block's accumulated state
		// inside a snapshot, and reverts roll back to that snapshot).
		snap := sdb.Snapshot()
		// The helper does CALL X with 1 wei. AddBalance creates X
		// (marks it dirty in journal.dirties), so a naive cache that
		// sets exists=true on the touch path would observe X as
		// existing right here.
		sdb.AddBalance(authority, uint256.NewInt(1), tracing.BalanceIncreaseSelfdestruct)
		check("B mid-tx-1: sdb.Exist(X) == true (touched via AddBalance)",
			sdb.Exist(authority))

		// Top-level REVERT of tx 1: roll back to the snapshot.
		sdb.RevertToSnapshot(snap)

		// CRITICAL: post-revert geth must NOT remember X as
		// existing. This is the predicate ethrex pre-fix got wrong:
		// LEVM.restore_cache_state did not restore the `exists`
		// flag, so X's exists stayed at true after the revert.
		check("B post-tx-1-revert: sdb.Exist(X) == false (RevertToSnapshot rolled back the touch)",
			!sdb.Exist(authority))
		check(fmt.Sprintf("B post-tx-1-revert: sdb.GetBalance(X) == 0 (got %s)",
			sdb.GetBalance(authority)),
			sdb.GetBalance(authority).IsZero())

		// In a real block, Finalise(deleteEmptyObjects=true) would
		// run between txs and drop dirty-but-empty entries from
		// the journal (EIP-161 cleanup). Calling it here is the
		// equivalent of geth's per-tx end-of-tx call.
		sdb.Finalise(true)
		check("B post-Finalise: sdb.Exist(X) still false",
			!sdb.Exist(authority))

		// ─── Tx 2: EIP-7702 SetCode tx ───
		sdb.SetNonce(sender, 1, tracing.NonceChangeEoACall)
		a := sign(key, 1, delegationTarget, 0)
		_, err := applyAuthInline(sdb, chainID, &a, &refundB)
		check(fmt.Sprintf("B: applyAuthInline ok (got %v)", err), err == nil)
		check(fmt.Sprintf("B: refund == 0 (got %d) — X did not survive revert, no refund",
			refundB), refundB == 0)
	}

	// ── Equivalence assertion: scenario A and B must produce
	// the same gas accounting for tx 2.
	fmt.Println()
	fmt.Println("[Cross] A and B must agree on refund (otherwise pre/post-revert state leaks)")
	check(fmt.Sprintf("refundA == refundB (got %d vs %d) — canonical no-leak property",
		refundA, refundB), refundA == refundB)

	// ── Negative control: when X really does pre-exist in the
	// trie (e.g., loaded from genesis), refund DOES fire.
	fmt.Println()
	fmt.Println("[C] negative control: X is pre-funded in genesis → refund == 12500")
	var refundC uint64
	{
		sdb := mkState()
		key, _ := crypto.GenerateKey()
		authority := crypto.PubkeyToAddress(key.PublicKey)
		sdb.AddBalance(sender, uint256.NewInt(1_000_000), tracing.BalanceIncreaseGenesisBalance)
		// Genesis pre-allocates X with 1 wei (not via revert path).
		sdb.AddBalance(authority, uint256.NewInt(1), tracing.BalanceIncreaseGenesisBalance)
		check("pre-C: sdb.Exist(X) == true (pre-funded)",
			sdb.Exist(authority))
		// Commit so X lands in the trie before tx execution.
		sdb.Finalise(true)

		sdb.SetNonce(sender, 1, tracing.NonceChangeEoACall)
		a := sign(key, 1, delegationTarget, 0)
		_, err := applyAuthInline(sdb, chainID, &a, &refundC)
		check(fmt.Sprintf("C: applyAuthInline ok (got %v)", err), err == nil)
		check(fmt.Sprintf("C: refund == 12500 (got %d) — authority pre-existed",
			refundC), refundC == 12500)
	}

	fmt.Println()
	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
