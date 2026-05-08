// check_self_delegation_nonce.go — empirical anchor for item #101's
// EIP-7702 self-delegation nonce-ordering audit.
//
// Strategy: faithfully replicate geth's pre-execution flow at
// `core/state_transition.go:520-532` and `:638-660` directly
// against a StateDB. Each test:
//   1. Pre-state: authorityAddr E with nonce N, no code.
//   2. Bump E's nonce to N+1 (the tx-level bump).
//   3. Construct a SetCodeAuthorization with various nonce values.
//   4. Apply geth's authorization flow:
//        if state.GetNonce(authority) == auth.Nonce {
//            SetCode(authority, designator);
//            SetNonce(authority, auth.Nonce + 1);
//        } else { skip silently }
//   5. Verify post-state (E's code, nonce).
//
// Priority cases:
//   T1.1: auth.nonce = N+1 → ACCEPTED; post: E.code=designator, nonce=N+2
//   T1.2: auth.nonce = N (pre-bump) → REJECTED; post: no code, nonce=N+1
//   T1.3: auth.nonce = N+2 (future) → REJECTED; post: no code, nonce=N+1
//   T2.1: 3 sequential self-auths with N+1, N+2, N+3 → all accepted; final
//         code = designator(T3), nonce = N+4
//   T2.2: middle auth wrong-nonce → only first and third applied; final
//         code = designator(T3), nonce = N+3
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/101/probe/check_self_delegation_nonce.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	gtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
)

// applyGethAuth faithfully replicates geth's validateAuthorization +
// applyAuthorization flow for a single auth tuple. Returns true if
// the auth was accepted, false if skipped.
func applyGethAuth(st *state.StateDB, auth *gtypes.SetCodeAuthorization) bool {
	authority, err := auth.Authority()
	if err != nil {
		return false
	}
	// Replicate geth's chain_id check (item #100).
	if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(big.NewInt(1)) != 0 {
		return false
	}
	// Replicate geth's nonce equality check at state_transition.go:638-640.
	if st.GetNonce(authority) != auth.Nonce {
		return false
	}
	// Replicate the success path: set code to designator, bump nonce.
	if auth.Address == (common.Address{}) {
		// Per EIP-7702 §7: zero-address means clear delegation.
		st.SetCode(authority, nil, tracing.CodeChangeAuthorizationClear)
	} else {
		st.SetCode(authority, gtypes.AddressToDelegation(auth.Address), tracing.CodeChangeAuthorization)
	}
	st.SetNonce(authority, auth.Nonce+1, tracing.NonceChangeAuthorization)
	return true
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

	// E is both the tx.origin and the authority (self-delegation).
	priv, err := crypto.HexToECDSA("ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")
	if err != nil {
		panic(err)
	}
	addrE := crypto.PubkeyToAddress(priv.PublicKey)
	addrT := common.HexToAddress("0xdeadbeefcafebabedeadbeefcafebabedeadbeef")
	addrT2 := common.HexToAddress("0x1111222233334444555566667777888899990000")
	addrT3 := common.HexToAddress("0xaabbccddeeff00112233445566778899aabbccdd")

	// Pre-state setup helper.
	N := uint64(10)
	makeState := func() *state.StateDB {
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrE)
		st.SetNonce(addrE, N, tracing.NonceChangeUnspecified)
		st.SetBalance(addrE, uint256.NewInt(1_000_000_000), tracing.BalanceChangeUnspecified)
		// Simulate the tx-level nonce bump: N → N+1.
		st.SetNonce(addrE, N+1, tracing.NonceChangeEoACall)
		return st
	}

	// Helper to construct and sign a SetCodeAuthorization for E.
	signAuth := func(target common.Address, nonce uint64) *gtypes.SetCodeAuthorization {
		auth := gtypes.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: target,
			Nonce:   nonce,
		}
		signed, err := gtypes.SignSetCode(priv, auth)
		if err != nil {
			panic(err)
		}
		return &signed
	}

	// ── T1.1 (priority): auth.nonce = N+1 → ACCEPTED ──────────
	fmt.Println("[T1.1 priority] self-delegation with auth.nonce = N+1 → ACCEPTED")
	{
		st := makeState()
		auth := signAuth(addrT, N+1)
		// Pre-check: E's nonce is N+1 post-tx-bump.
		check(fmt.Sprintf("T1.1: pre-auth E.nonce = %d (= N+1)", st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+1)

		accepted := applyGethAuth(st, auth)
		check(fmt.Sprintf("T1.1: auth accepted (got %v)", accepted), accepted)
		check(fmt.Sprintf("T1.1: E.nonce = N+2 = %d (got %d)", N+2, st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+2)
		want := gtypes.AddressToDelegation(addrT)
		check(fmt.Sprintf("T1.1: E.code = designator(T) (23 bytes)"),
			bytes.Equal(st.GetCode(addrE), want))
	}

	// ── T1.2 (priority): auth.nonce = N (pre-bump) → REJECTED ─
	fmt.Println("\n[T1.2 priority] self-delegation with auth.nonce = N (pre-bump) → REJECTED")
	{
		st := makeState()
		auth := signAuth(addrT, N) // pre-bump value

		accepted := applyGethAuth(st, auth)
		check(fmt.Sprintf("T1.2 (priority): auth REJECTED (got %v) — canonical bug-detection probe",
			accepted), !accepted)
		check(fmt.Sprintf("T1.2: E.nonce unchanged at N+1 = %d (got %d)",
			N+1, st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+1)
		check(fmt.Sprintf("T1.2: E.code unchanged (no delegation; len=%d)",
			len(st.GetCode(addrE))),
			len(st.GetCode(addrE)) == 0)
	}

	// ── T1.3: auth.nonce = N+2 (future) → REJECTED ────────────
	fmt.Println("\n[T1.3] self-delegation with auth.nonce = N+2 (future) → REJECTED")
	{
		st := makeState()
		auth := signAuth(addrT, N+2)

		accepted := applyGethAuth(st, auth)
		check(fmt.Sprintf("T1.3: auth REJECTED (got %v)", accepted), !accepted)
		check(fmt.Sprintf("T1.3: E.nonce unchanged at N+1 = %d", st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+1)
		check(fmt.Sprintf("T1.3: E.code unchanged"), len(st.GetCode(addrE)) == 0)
	}

	// ── T2.1 (priority): three sequential self-auths cascade ──
	fmt.Println("\n[T2.1 priority] 3 sequential self-auths with nonces N+1, N+2, N+3")
	{
		st := makeState()
		auths := []*gtypes.SetCodeAuthorization{
			signAuth(addrT, N+1),
			signAuth(addrT2, N+2),
			signAuth(addrT3, N+3),
		}

		for i, auth := range auths {
			accepted := applyGethAuth(st, auth)
			check(fmt.Sprintf("T2.1: auth[%d] accepted (target=%s, expected nonce=%d, got accepted=%v)",
				i, []string{"T", "T2", "T3"}[i], N+1+uint64(i), accepted),
				accepted)
		}

		// Final state: code = designator(T3), nonce = N+4.
		check(fmt.Sprintf("T2.1 (priority): final E.nonce = N+4 = %d (got %d)",
			N+4, st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+4)
		want := gtypes.AddressToDelegation(addrT3)
		check(fmt.Sprintf("T2.1: final E.code = designator(T3) — last successful auth wins"),
			bytes.Equal(st.GetCode(addrE), want))
	}

	// ── T2.2: skip middle auth ───────────────────────────────
	fmt.Println("\n[T2.2] auth list with middle entry having wrong nonce")
	{
		st := makeState()
		auths := []*gtypes.SetCodeAuthorization{
			signAuth(addrT, N+1),  // accepted: matches N+1
			signAuth(addrT2, 999), // wrong nonce; E.nonce will be N+2 here
			signAuth(addrT3, N+2), // accepted: matches N+2 (post-first-auth)
		}

		results := make([]bool, 3)
		for i, auth := range auths {
			results[i] = applyGethAuth(st, auth)
		}
		check(fmt.Sprintf("T2.2: auth[0] accepted (got %v)", results[0]), results[0])
		check(fmt.Sprintf("T2.2: auth[1] REJECTED (wrong nonce; got %v)", results[1]),
			!results[1])
		check(fmt.Sprintf("T2.2: auth[2] accepted (matches post-first-auth nonce; got %v)",
			results[2]),
			results[2])

		// Final state: code = designator(T3), nonce = N+3.
		check(fmt.Sprintf("T2.2: final E.nonce = N+3 = %d (got %d)",
			N+3, st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+3)
		want := gtypes.AddressToDelegation(addrT3)
		check(fmt.Sprintf("T2.2: final E.code = designator(T3)"),
			bytes.Equal(st.GetCode(addrE), want))
	}

	// ── T3.2: self-delegation to zero address (clear) ────────
	fmt.Println("\n[T3.2] self-delegation to 0x0 (clear) with auth.nonce = N+1")
	{
		// Pre-state: E already has a delegation (we set it manually).
		st := makeState()
		preExisting := gtypes.AddressToDelegation(addrT)
		st.SetCode(addrE, preExisting, tracing.CodeChangeAuthorization)

		auth := signAuth(common.Address{}, N+1)
		accepted := applyGethAuth(st, auth)
		check(fmt.Sprintf("T3.2: auth to zero-address accepted (got %v)", accepted),
			accepted)
		check(fmt.Sprintf("T3.2: E.code cleared (got %d bytes)", len(st.GetCode(addrE))),
			len(st.GetCode(addrE)) == 0)
		check(fmt.Sprintf("T3.2: E.nonce = N+2 = %d", st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+2)
	}

	// ── N1.1: regular non-self delegation ────────────────────
	fmt.Println("\n[N1.1 control] non-self delegation: authority A != tx.origin")
	{
		// A is a different account at nonce M.
		privA, _ := crypto.HexToECDSA("0fb5d96e64c4b73a5e6e7c3d6a8b51b3d33c4cb5a40f5d5d52a7b2c9b7f5d5d5")
		addrA := crypto.PubkeyToAddress(privA.PublicKey)
		M := uint64(7)

		st := makeState() // E pre-bumped to N+1 (tx-level)
		st.CreateAccount(addrA)
		st.SetNonce(addrA, M, tracing.NonceChangeUnspecified) // A NOT bumped
		st.SetBalance(addrA, uint256.NewInt(0), tracing.BalanceChangeUnspecified)

		// A signs an auth with auth.nonce = M (not M+1, because A is NOT the tx.origin)
		auth := gtypes.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: addrT,
			Nonce:   M,
		}
		signed, _ := gtypes.SignSetCode(privA, auth)

		accepted := applyGethAuth(st, &signed)
		check(fmt.Sprintf("N1.1: non-self auth.nonce = M (no tx-bump for A) accepted (got %v)",
			accepted),
			accepted)
		check(fmt.Sprintf("N1.1: A.nonce bumped to M+1 = %d (got %d)",
			M+1, st.GetNonce(addrA)),
			st.GetNonce(addrA) == M+1)
		check(fmt.Sprintf("N1.1: E.nonce unchanged at N+1 = %d (no auth from E)",
			st.GetNonce(addrE)),
			st.GetNonce(addrE) == N+1)
		want := gtypes.AddressToDelegation(addrT)
		check(fmt.Sprintf("N1.1: A.code = designator(T)"),
			bytes.Equal(st.GetCode(addrA), want))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
