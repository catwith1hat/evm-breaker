// check_multi_auth_cascade.go — empirical anchor for item
// #113's EIP-7702 multi-auth-same-authority cascade audit.
//
// Strategy: drive geth's actual `state.StateDB` via the
// same primitives `applyAuthorization` uses
// (`SetNonce`, `SetCode`, `GetNonce`, `GetCode`,
// `types.ParseDelegation`, `types.AddressToDelegation`,
// `types.SetCodeAuthorization.Authority`), inlining the
// `validate + apply` logic verbatim from
// `state_transition.go:614-668`. Then run scenarios:
//
//   * T1.1 cascade: 3 auths from same authority A with
//     nonces N, N+1, N+2 → final code = designator(T3),
//     nonce = N+3.
//   * T1.2 skip-middle: 3 auths with second one having
//     wrong nonce → first and third apply, A.code =
//     designator(T3), A.nonce = N+2.
//   * T1.3 re-delegation cycle: clear (delegate to 0x0) in
//     the middle — empty code is also accepted by the
//     "empty-or-delegated" check.
//   * T2.1 authority has non-7702 code → all auths
//     rejected with ErrAuthorizationDestinationHasCode.
//   * T2.2 wrong chain_id in middle → first and third
//     apply.
//   * T2.3 reverse-ordered nonces → only the
//     forward-aligned tail succeeds.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/113/probe/check_multi_auth_cascade.go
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
	errChainIDMismatch       = errors.New("authorization wrong chain id")
	errNonceOverflow         = errors.New("authorization nonce overflow")
	errInvalidSignature      = errors.New("authorization invalid signature")
	errDestinationHasCode    = errors.New("authorization destination has code")
	errNonceMismatch         = errors.New("authorization nonce mismatch")
)

// applyAuthInline mirrors stateTransition.validateAuthorization +
// applyAuthorization at vendor/go-ethereum/core/state_transition.go:614-668.
// It uses the same state primitives geth uses; behavior is bit-identical.
func applyAuthInline(sdb *state.StateDB, chainID *big.Int, auth *types.SetCodeAuthorization) (common.Address, error) {
	// Verify chain ID.
	if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(chainID) != 0 {
		return common.Address{}, errChainIDMismatch
	}
	// EIP-2681 nonce overflow.
	if auth.Nonce+1 < auth.Nonce {
		return common.Address{}, errNonceOverflow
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
	// Apply.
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
	key, _ := crypto.GenerateKey()
	authority := crypto.PubkeyToAddress(key.PublicKey)
	T1 := common.HexToAddress("0x000000000000000000000000000000000000c0d1")
	T2 := common.HexToAddress("0x000000000000000000000000000000000000c0d2")
	T3 := common.HexToAddress("0x000000000000000000000000000000000000c0d3")

	expectDelegated := func(sdb *state.StateDB, target common.Address) bool {
		got, ok := types.ParseDelegation(sdb.GetCode(authority))
		return ok && got == target
	}
	expectEmpty := func(sdb *state.StateDB) bool {
		return len(sdb.GetCode(authority)) == 0
	}

	// ── T1.1 cascade ────────────────────────────────
	fmt.Println("[T1.1] cascade: 3 auths from same authority, sequential nonces N, N+1, N+2")
	{
		sdb := mkState()
		// authority starts at nonce 0, no code.
		auths := []types.SetCodeAuthorization{
			sign(key, 1, T1, 0),
			sign(key, 1, T2, 1),
			sign(key, 1, T3, 2),
		}
		for i, a := range auths {
			ix := i
			ai := a
			_, err := applyAuthInline(sdb, chainID, &ai)
			check(fmt.Sprintf("auth[%d] applies cleanly (target=%s, declared nonce=%d)",
				ix, ai.Address.Hex()[:10], ai.Nonce), err == nil)
		}
		check("final code = designator(T3)", expectDelegated(sdb, T3))
		check(fmt.Sprintf("final nonce = 3 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 3)
	}

	// ── T1.2 skip-middle ────────────────────────────
	fmt.Println("\n[T1.2] skip-middle: middle auth has wrong nonce, gets skipped")
	{
		sdb := mkState()
		auths := []types.SetCodeAuthorization{
			sign(key, 1, T1, 0),       // matches → applies
			sign(key, 1, T2, 99),      // wrong nonce → skipped
			sign(key, 1, T3, 1),       // matches re-read nonce → applies
		}
		for i, a := range auths {
			ai := a
			_, err := applyAuthInline(sdb, chainID, &ai)
			if i == 1 {
				check(fmt.Sprintf("auth[1] (wrong nonce) → errNonceMismatch (got: %v)", err),
					errors.Is(err, errNonceMismatch))
			} else {
				check(fmt.Sprintf("auth[%d] applies cleanly", i), err == nil)
			}
		}
		check("final code = designator(T3) (skipped middle did not roll back T1)",
			expectDelegated(sdb, T3))
		check(fmt.Sprintf("final nonce = 2 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 2)
	}

	// ── T1.3 re-delegation cycle (clear in middle) ──
	fmt.Println("\n[T1.3] re-delegation cycle: clear-to-0x0 in middle, then re-delegate")
	{
		sdb := mkState()
		auths := []types.SetCodeAuthorization{
			sign(key, 1, T1, 0),                   // delegate to T1
			sign(key, 1, common.Address{}, 1),     // clear (delegate to 0x0)
			sign(key, 1, T2, 2),                   // re-delegate to T2
		}
		for i, a := range auths {
			ai := a
			_, err := applyAuthInline(sdb, chainID, &ai)
			check(fmt.Sprintf("auth[%d] applies cleanly", i), err == nil)
		}
		check("final code = designator(T2)", expectDelegated(sdb, T2))
		check(fmt.Sprintf("final nonce = 3 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 3)
		// Verify intermediate "empty" was visible: re-run
		// scenario with snapshot after iter 2 to confirm.
		sdb2 := mkState()
		ai0 := auths[0]
		applyAuthInline(sdb2, chainID, &ai0)
		ai1 := auths[1]
		applyAuthInline(sdb2, chainID, &ai1)
		check("after clear, code is empty (intermediate state observable)",
			expectEmpty(sdb2))
	}

	// ── T2.1 authority has non-7702 code → all rejected ──
	fmt.Println("\n[T2.1] authority has non-7702 code (e.g., regular contract) → all auths rejected")
	{
		sdb := mkState()
		// Plant non-delegation bytecode on the authority.
		sdb.SetCode(authority, []byte{0x60, 0x00, 0x60, 0x00, 0xfd},
			tracing.CodeChangeUnspecified)
		// Now try to delegate.
		auths := []types.SetCodeAuthorization{
			sign(key, 1, T1, 0),
		}
		ai := auths[0]
		_, err := applyAuthInline(sdb, chainID, &ai)
		check(fmt.Sprintf("auth → errDestinationHasCode (got: %v)", err),
			errors.Is(err, errDestinationHasCode))
		// Code unchanged (not a 7702 designator).
		_, isDelegation := types.ParseDelegation(sdb.GetCode(authority))
		check("authority code remains non-delegation (auth had no effect)",
			!isDelegation && len(sdb.GetCode(authority)) > 0)
		check(fmt.Sprintf("authority nonce unchanged (= 0; got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 0)
	}

	// ── T2.2 wrong chain_id in middle ───────────────
	fmt.Println("\n[T2.2] wrong chain_id in middle auth → middle skipped")
	{
		sdb := mkState()
		auths := []types.SetCodeAuthorization{
			sign(key, 1, T1, 0),
			sign(key, 999, T2, 1),     // wrong chain_id → skipped
			sign(key, 1, T3, 1),       // re-read sees nonce 1 → applies
		}
		for i, a := range auths {
			ai := a
			_, err := applyAuthInline(sdb, chainID, &ai)
			if i == 1 {
				check("auth[1] (wrong chain_id) → errChainIDMismatch",
					errors.Is(err, errChainIDMismatch))
			} else {
				check(fmt.Sprintf("auth[%d] applies cleanly", i), err == nil)
			}
		}
		check("final code = designator(T3)", expectDelegated(sdb, T3))
		check(fmt.Sprintf("final nonce = 2 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 2)
	}

	// ── T2.3 reverse-ordered nonces ─────────────────
	fmt.Println("\n[T2.3] reverse-ordered nonces: [N+2, N+1, N] — only N matches")
	{
		sdb := mkState()
		auths := []types.SetCodeAuthorization{
			sign(key, 1, T1, 2), // mismatch (auth.Nonce=2 vs state=0)
			sign(key, 1, T2, 1), // mismatch (auth.Nonce=1 vs state=0)
			sign(key, 1, T3, 0), // match
		}
		for i, a := range auths {
			ai := a
			_, err := applyAuthInline(sdb, chainID, &ai)
			if i < 2 {
				check(fmt.Sprintf("auth[%d] (reverse-nonce) → errNonceMismatch", i),
					errors.Is(err, errNonceMismatch))
			} else {
				check(fmt.Sprintf("auth[%d] applies cleanly", i), err == nil)
			}
		}
		check("final code = designator(T3) (only forward-aligned tail succeeds)",
			expectDelegated(sdb, T3))
		check(fmt.Sprintf("final nonce = 1 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 1)
	}

	// ── T2.4 cascade with chain_id == 0 universal mix ──
	fmt.Println("\n[T2.4] cascade: chain_id == 0 (universal) interleaved with explicit chain_id")
	{
		sdb := mkState()
		auths := []types.SetCodeAuthorization{
			sign(key, 1, T1, 0),
			sign(key, 0, T2, 1), // universal — applies on any chain
			sign(key, 1, T3, 2),
		}
		for i, a := range auths {
			ai := a
			_, err := applyAuthInline(sdb, chainID, &ai)
			check(fmt.Sprintf("auth[%d] applies cleanly", i), err == nil)
		}
		check("final code = designator(T3)", expectDelegated(sdb, T3))
		check(fmt.Sprintf("final nonce = 3 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 3)
	}

	// ── stress: 50-element cascade ─────────────────
	fmt.Println("\n[stress] 50 sequential auths from same authority")
	{
		sdb := mkState()
		var lastTarget common.Address
		for i := uint64(0); i < 50; i++ {
			t := common.BigToAddress(big.NewInt(int64(0x1000 + i)))
			lastTarget = t
			a := sign(key, 1, t, i)
			_, err := applyAuthInline(sdb, chainID, &a)
			if err != nil {
				failures++
				fmt.Printf("  FAIL  iter %d: err=%v\n", i, err)
				break
			}
		}
		check("final code = designator(T_49)", expectDelegated(sdb, lastTarget))
		check(fmt.Sprintf("final nonce = 50 (got %d)", sdb.GetNonce(authority)),
			sdb.GetNonce(authority) == 50)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
