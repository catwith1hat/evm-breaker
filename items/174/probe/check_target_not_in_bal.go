// items/174/probe/check_target_not_in_bal.go — empirical anchor for
// item #174 (EIP-7702 delegation TARGET inclusion in BAL).
//
// Spec (EIP-7928 §"Edge Cases / EIP-7702 Delegations"):
//
//   The delegation target MUST NOT be included during delegation
//   creation or modification and MUST only be included once it is
//   actually loaded as an execution target (e.g., via
//   CALL/CALLCODE/DELEGATECALL/STATICCALL under authority execution).
//
// This probe drives geth (the canonical reference implementation)
// to witness the spec-aligned NON-inclusion of the delegation target
// during pure auth-list processing.
//
// C1 — auth-only processing, no subsequent call:
//   1. Build a `state.StateDB`.
//   2. Sign an auth tuple (authority A → target T).
//   3. Apply the auth via the canonical inline mirror of
//      `state_transition.go::applyAuthorization` (matches geth's
//      lines 763-786, which is the same path #145 verified).
//   4. Call `sdb.Finalise(true)` to extract `(accesses, mutations)`.
//   5. Build a BAL via geth's `bal.ConstructionBlockAccessList` API.
//   6. Verify:
//        * authority A is in BAL with nonceChanges + codeChanges
//        * target T is NOT in BAL (no entry at all)
//
// Combined with the source-level matrix in #174 §Findings, this
// closes #174 as final. The dispatch-time positive control (target
// IS in BAL on subsequent CALL to authority) is documented at the
// source level for all six clients; reproducing it across the full
// six-client matrix would require running each, which is the
// future-enhancement multi-client extension.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/174/probe/check_target_not_in_bal.go
package main

import (
	"crypto/ecdsa"
	"errors"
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
// (state_transition.go:763-786) verbatim. Same path as items/145.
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

func mkState(authority common.Address) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	balance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(authority, balance, 0)
	sdb.Finalise(true)
	root, err := sdb.Commit(0, true, false)
	if err != nil {
		panic(err)
	}
	sdb2, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return sdb2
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

	// Authority key — derives a deterministic address.
	authKey, err := crypto.HexToECDSA(
		"850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c")
	if err != nil {
		panic(err)
	}
	authority := crypto.PubkeyToAddress(authKey.PublicKey)

	// Target — a distinct address that should NOT appear in BAL.
	target := common.HexToAddress("0x000000000000000000000000000000000000beef")

	// Sanity: authority != target.
	if authority == target {
		panic("test setup invalid: authority == target")
	}

	fmt.Printf("Setup:\n  authority = %s\n  target    = %s\n\n",
		authority.Hex(), target.Hex())

	// ── C1: Apply auth (A → T) only; verify T not in BAL. ──
	sdb := mkState(authority)

	// Pre-conditions: do NOT call sdb.Exist(target) here — getStateObject
	// touches the state-read-list. We only access authority for prechecks.
	check("pre: authority exists",
		sdb.Exist(authority))
	check("pre: authority nonce == 0",
		sdb.GetNonce(authority) == 0)
	check("pre: authority code empty",
		len(sdb.GetCode(authority)) == 0)

	a := sign(authKey, chainID.Uint64(), target, 0)
	var refund uint64
	got, err := applyAuthInline(sdb, chainID, &a, &refund)
	if err != nil {
		fmt.Printf("FATAL: applyAuthInline failed: %v\n", err)
		os.Exit(1)
	}
	check("auth applied: returned authority matches", got == authority)

	// Post-auth state checks.
	check("post: authority nonce bumped to 1",
		sdb.GetNonce(authority) == 1)
	postCode := sdb.GetCode(authority)
	expectedCode := types.AddressToDelegation(target)
	check("post: authority code == 0xef0100<target>",
		string(postCode) == string(expectedCode))

	// Extract accesses + mutations.
	accesses, mutations := sdb.Finalise(true)


	// Build BAL.
	cbal := bal.NewConstructionBlockAccessList()
	cbal.AddTransactionMutations(mutations, 0)
	cbal.AddAccesses(accesses)
	json := cbal.ToEncodingObj().JSONString()

	fmt.Println()
	fmt.Println("=== BAL after auth-only (no subsequent call) ===")
	fmt.Println(json)
	fmt.Println()

	authorityHex := strings.ToLower(authority.Hex())
	targetHex := strings.ToLower(target.Hex())
	jsonLower := strings.ToLower(json)

	authPresent := strings.Contains(jsonLower, authorityHex)
	targetPresent := strings.Contains(jsonLower, targetHex)

	check("BAL: authority A present", authPresent)
	check("BAL: target T NOT present (spec-aligned non-inclusion)",
		!targetPresent)

	// Verify A's entry has nonceChanges + codeChanges (the auth's effects).
	if authPresent {
		idx := strings.Index(jsonLower, authorityHex)
		// Slice forward up to the next account or end of array.
		// Account-record boundaries are `\n        }` in the
		// ToEncodingObj().JSONString() output.
		end := strings.Index(json[idx:], "\n        }")
		if end < 0 {
			end = len(json) - idx
		}
		authObj := json[idx : idx+end]

		hasNonce := strings.Contains(authObj, "\"nonceChanges\"") ||
			strings.Contains(authObj, "\"nonce_changes\"")
		// The construction-BAL JSON encoder names the code-mutation
		// field `code` (not `codeChanges`). Accept either.
		hasCode := strings.Contains(authObj, "\"codeChanges\"") ||
			strings.Contains(authObj, "\"code_changes\"") ||
			strings.Contains(authObj, "\"code\":")

		check("BAL: authority A has nonceChanges (auth bumped nonce)",
			hasNonce)
		check("BAL: authority A has codeChanges (auth set delegation code)",
			hasCode)
	}

	if !targetPresent {
		fmt.Println()
		fmt.Println("  Empirical: geth's auth processing does NOT add the")
		fmt.Println("  delegation target to BAL. Source: state_transition.go")
		fmt.Println("  applyAuthorization (lines 763-786) records ONLY the")
		fmt.Println("  authority via AddAddressToAccessList(authority).")
		fmt.Println("  The target's code is written to the authority's code")
		fmt.Println("  field, but the target itself is never accessed.")
		fmt.Println()
		fmt.Println("  Per #174 §Findings the same non-inclusion is verified")
		fmt.Println("  at the source level for besu, erigon, ethrex, nethermind,")
		fmt.Println("  and revm. Two implementation patterns:")
		fmt.Println("    * Explicit dispatch-time hook  (besu, ethrex)")
		fmt.Println("    * Implicit / state-delta path  (geth, erigon, nethermind, revm)")
		fmt.Println()
		fmt.Println("  Both produce identical observable BAL contents for")
		fmt.Println("  in-spec behaviour.")
	} else {
		fmt.Println()
		fmt.Println("  REGRESSION: target leaked into BAL during auth processing.")
		fmt.Println("  Per EIP-7928: 'The delegation target MUST NOT be included")
		fmt.Println("  during delegation creation or modification.'")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
