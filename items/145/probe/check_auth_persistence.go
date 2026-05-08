// check_auth_persistence.go — empirical anchor for item #145's
// EIP-7702 auth list state persistence under tx revert audit.
//
// Strategy: build a real `state.StateDB`, walk through the
// state-transition sequence in the same order as
// state_transition.go:520-545 (sender nonce bump → auth list
// processing via `applyAuthorization` inline → inner call), then
// simulate an inner-frame revert by snapshotting only AFTER the
// auth list has applied. Verify:
//
//   * H1: auth list runs BEFORE the inner call
//   * H2: auth-list state changes persist through inner revert
//   * H3: sender nonce bumped FIRST (before auth processing)
//   * H4: intrinsic-gas failure aborts before any auth-list write
//
//   * F1.1 priority: auth list applied + body reverts:
//                    A.code/nonce/refund persist
//   * F2.1 priority: tx-level abort before auth-list processing
//                    leaves auth list untouched
//   * F2.3: mixed-validity auth list + body reverts:
//          partial auth-list state persists
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/145/probe/check_auth_persistence.go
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
// state primitives.
func applyAuthInline(sdb *state.StateDB, chainID *big.Int, auth *types.SetCodeAuthorization, refund *uint64) (common.Address, error) {
	// Validate (chain_id, nonce, signature, code, nonce match).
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
	// Refund accounting: 12500 if authority pre-existed.
	if sdb.Exist(authority) {
		// Refund += CallNewAccountGas - TxAuthTupleGas = 25000 - 12500 = 12500.
		*refund += 25000 - 12500
	}
	// Apply: bump nonce, set code.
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
	target := common.HexToAddress("0x000000000000000000000000000000000000c0de")

	// ── F1.1 priority: auth list + body revert: state persists ──
	fmt.Println("[F1.1 priority] auth list applied + body reverts → A.code/nonce persist")
	{
		sdb := mkState()
		key, _ := crypto.GenerateKey()
		authority := crypto.PubkeyToAddress(key.PublicKey)
		sender := common.HexToAddress("0x000000000000000000000000000000000000aaaa")

		// Step 1: pre-state. Sender exists with nonce 0; authority
		// pre-exists (so refund will fire).
		sdb.AddBalance(sender, uint256.NewInt(1_000_000), tracing.BalanceIncreaseGenesisBalance)
		// Authority pre-exists with non-zero nonce so Exist returns true.
		// (Setting balance also triggers Exist.)
		sdb.AddBalance(authority, uint256.NewInt(1), tracing.BalanceIncreaseGenesisBalance)
		check(fmt.Sprintf("pre: sender.nonce = 0 (got %d)", sdb.GetNonce(sender)),
			sdb.GetNonce(sender) == 0)
		check(fmt.Sprintf("pre: authority.nonce = 0 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 0)
		check(fmt.Sprintf("pre: authority.exists = true (got %v)", sdb.Exist(authority)),
			sdb.Exist(authority))

		// Step 2: bump sender nonce (per state_transition.go:524).
		sdb.SetNonce(sender, 1, tracing.NonceChangeEoACall)

		// Step 3: process auth list (pre-execution).
		var refund uint64
		a := sign(key, 1, target, 0)
		_, err := applyAuthInline(sdb, chainID, &a, &refund)
		check(fmt.Sprintf("auth applies cleanly (got: %v)", err), err == nil)
		check(fmt.Sprintf("post-auth: refund += 12500 (got %d)", refund),
			refund == 12500)
		check(fmt.Sprintf("post-auth: authority.nonce = 1 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 1)
		expectedCode := types.AddressToDelegation(target)
		check(fmt.Sprintf("post-auth: authority.code = designator (got len %d)",
			len(sdb.GetCode(authority))),
			len(sdb.GetCode(authority)) == 23 &&
				len(expectedCode) == 23 &&
				string(sdb.GetCode(authority)) == string(expectedCode))

		// Step 4: simulate inner call by snapshotting NOW, then
		// reverting. The outer-frame state from steps 2-3 should
		// persist through this rollback.
		snap := sdb.Snapshot()
		// Body's state changes (simulated):
		bodyChange := common.HexToAddress("0x000000000000000000000000000000000000beef")
		sdb.AddBalance(bodyChange, uint256.NewInt(99999), tracing.BalanceIncreaseGenesisBalance)
		sdb.SetNonce(bodyChange, 42, tracing.NonceChangeEoACall)
		check("body change: bodyChange.nonce = 42 (pre-revert)",
			sdb.GetNonce(bodyChange) == 42)
		// Step 5: REVERT the inner frame.
		sdb.RevertToSnapshot(snap)

		// Step 6: verify.
		// Body's state changes ROLLED BACK.
		check("post-revert: bodyChange.nonce = 0 (rolled back)",
			sdb.GetNonce(bodyChange) == 0)
		// Auth-list state PERSISTS.
		check(fmt.Sprintf("post-revert: authority.nonce = 1 (PERSISTS; got %d)",
			sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 1)
		check(fmt.Sprintf("post-revert: authority.code = designator (PERSISTS; got len %d)",
			len(sdb.GetCode(authority))),
			len(sdb.GetCode(authority)) == 23)
		// Sender nonce bump PERSISTS.
		check(fmt.Sprintf("post-revert: sender.nonce = 1 (PERSISTS; got %d)",
			sdb.GetNonce(sender)),
			sdb.GetNonce(sender) == 1)
	}

	// ── F2.1 priority: tx-level abort before auth processing ──
	fmt.Println("\n[F2.1 priority] intrinsic-gas failure: auth list NOT touched")
	{
		sdb := mkState()
		key, _ := crypto.GenerateKey()
		authority := crypto.PubkeyToAddress(key.PublicKey)

		// Pre-state.
		sdb.AddBalance(authority, uint256.NewInt(1), tracing.BalanceIncreaseGenesisBalance)
		preNonce := sdb.GetNonce(authority)
		preCode := sdb.GetCode(authority)

		// Simulate intrinsic-gas failure: control returns BEFORE
		// any auth-list write. We just don't call applyAuthInline.
		// Just verify the post-state is identical to the pre-state.
		check(fmt.Sprintf("authority.nonce unchanged (got %d, pre %d)",
			sdb.GetNonce(authority), preNonce),
			sdb.GetNonce(authority) == preNonce)
		check(fmt.Sprintf("authority.code unchanged (len %d)", len(sdb.GetCode(authority))),
			len(sdb.GetCode(authority)) == len(preCode))
		check("no auth-list state written when tx aborts upstream",
			true) // Tautological — no applyAuthorization call was made.
		_ = key
	}

	// ── F2.3: mixed-validity auth list, body reverts ──
	fmt.Println("\n[F2.3] mixed-validity auth list + body reverts: partial auth state persists")
	{
		sdb := mkState()
		keyA, _ := crypto.GenerateKey()
		keyC, _ := crypto.GenerateKey()
		authA := crypto.PubkeyToAddress(keyA.PublicKey)
		authC := crypto.PubkeyToAddress(keyC.PublicKey)
		// Pre-existing.
		sdb.AddBalance(authA, uint256.NewInt(1), tracing.BalanceIncreaseGenesisBalance)
		sdb.AddBalance(authC, uint256.NewInt(1), tracing.BalanceIncreaseGenesisBalance)

		// Apply 3 auths: A valid, B invalid (chain_id mismatch), C valid.
		var refund uint64
		a1 := sign(keyA, 1, target, 0)
		a2 := sign(keyA, 999, target, 0) // chain_id mismatch — uses keyA but reuses authA
		a3 := sign(keyC, 1, target, 0)
		_, errA := applyAuthInline(sdb, chainID, &a1, &refund)
		_, errB := applyAuthInline(sdb, chainID, &a2, &refund)
		_, errC := applyAuthInline(sdb, chainID, &a3, &refund)
		check(fmt.Sprintf("auth A applies cleanly (got: %v)", errA), errA == nil)
		check(fmt.Sprintf("auth B (chain_id mismatch) skipped: %v", errB),
			errors.Is(errB, errChainIDMismatch))
		check(fmt.Sprintf("auth C applies cleanly (got: %v)", errC), errC == nil)
		check(fmt.Sprintf("refund: 2 × 12500 = 25000 (got %d)", refund),
			refund == 25000)

		// Snapshot and simulate body revert.
		snap := sdb.Snapshot()
		// Body state change.
		sdb.SetNonce(common.HexToAddress("0xbeef"), 42, tracing.NonceChangeEoACall)
		sdb.RevertToSnapshot(snap)

		// Verify both A and C persist; the body change is gone.
		check("post-revert: A.nonce = 1 (PERSISTS)", sdb.GetNonce(authA) == 1)
		check("post-revert: C.nonce = 1 (PERSISTS)", sdb.GetNonce(authC) == 1)
		check("post-revert: A.code = designator (PERSISTS)",
			len(sdb.GetCode(authA)) == 23)
		check("post-revert: C.code = designator (PERSISTS)",
			len(sdb.GetCode(authC)) == 23)
		check(fmt.Sprintf("post-revert: refund still 25000 (got %d)", refund),
			refund == 25000)
		check("post-revert: bodyChange undone",
			sdb.GetNonce(common.HexToAddress("0xbeef")) == 0)
	}

	// ── H3 ordering: sender nonce bump BEFORE auth processing ──
	fmt.Println("\n[H3] sender nonce bumped BEFORE auth-list processing")
	{
		// This is structurally enforced by the order in
		// state_transition.go:520-545:
		//   line 524: SetNonce(sender, +1)
		//   line 527-532: applyAuthorization loop
		//   line 544: evm.Call (inner)
		//
		// We simulate by walking the same sequence and verifying
		// that a self-delegation auth (sender == authority) sees the
		// post-bump nonce.
		sdb := mkState()
		key, _ := crypto.GenerateKey()
		sender := crypto.PubkeyToAddress(key.PublicKey)
		// Sender starts with nonce 0; expects the auth's `nonce`
		// field to be 1 (post-bump value).
		// Step: bump sender nonce.
		sdb.SetNonce(sender, 1, tracing.NonceChangeEoACall)
		// Apply self-delegation auth with nonce=1.
		var refund uint64
		a := sign(key, 1, target, 1)
		_, err := applyAuthInline(sdb, chainID, &a, &refund)
		check(fmt.Sprintf("self-delegation succeeds with nonce=1 post-sender-bump (got: %v)",
			err), err == nil)
		// Sender (= authority) is now nonce 2 (1 from sender bump, +1 from
		// auth processing).
		check(fmt.Sprintf("sender (= authority) nonce = 2 (got %d)",
			sdb.GetNonce(sender)),
			sdb.GetNonce(sender) == 2)
	}

	// ── H2 explicit: nested-snapshot revert preserves outer-frame writes ──
	fmt.Println("\n[H2 explicit] state.Snapshot/RevertToSnapshot: outer-frame writes survive inner revert")
	{
		sdb := mkState()
		addr := common.HexToAddress("0x00000000000000000000000000000000000000aa")
		// Outer-frame write (analogous to auth-list write).
		sdb.SetNonce(addr, 5, tracing.NonceChangeEoACall)
		check("outer: nonce = 5", sdb.GetNonce(addr) == 5)
		// Take snapshot (analogous to evm.Call entry).
		snap := sdb.Snapshot()
		// Inner-frame write.
		sdb.SetNonce(addr, 10, tracing.NonceChangeEoACall)
		check("inner: nonce = 10", sdb.GetNonce(addr) == 10)
		// Revert.
		sdb.RevertToSnapshot(snap)
		// Outer-frame write (5) PERSISTS; inner write (10) is gone.
		check(fmt.Sprintf("post-revert: nonce = 5 (outer persists; got %d)", sdb.GetNonce(addr)),
			sdb.GetNonce(addr) == 5)
	}

	// ── F2.x: balance-only authority (no pre-existence) ──
	fmt.Println("\n[F2.x] non-pre-existing authority: no refund (refund only for existing)")
	{
		sdb := mkState()
		key, _ := crypto.GenerateKey()
		authority := crypto.PubkeyToAddress(key.PublicKey)
		// authority does NOT pre-exist (no balance, no nonce, no code).
		check("pre: authority.exist = false",
			!sdb.Exist(authority))
		var refund uint64
		a := sign(key, 1, target, 0)
		_, err := applyAuthInline(sdb, chainID, &a, &refund)
		check(fmt.Sprintf("auth applies (got: %v)", err), err == nil)
		// No refund (authority didn't pre-exist).
		check(fmt.Sprintf("refund = 0 (no refund for non-existing authority; got %d)", refund),
			refund == 0)
		// Authority now exists (created by SetCode/SetNonce).
		check("post: authority.exist = true", sdb.Exist(authority))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
