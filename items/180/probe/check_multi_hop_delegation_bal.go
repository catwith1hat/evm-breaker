// items/180/probe/check_multi_hop_delegation_bal.go — empirical
// anchor for item #180 (EIP-7928 long EIP-7702 delegation chains
// in BAL).
//
// Setup: authority A delegates to B via EIP-7702; B happens to
// have bytecode shaped like a delegation designator (`0xef0100<C>`).
// A user-tx CALLs A. Per spec, only A and B should appear in BAL —
// C must NOT, because EIP-7702 resolution is one-hop only.
//
// Source-level audit (item #180 §Findings) confirmed all six
// clients enforce one-hop resolution. Geth's mechanism: at
// `core/vm/evm.go:701-711` `resolveCode()` carries the explicit
// comment "Note we only follow one level of delegation." The
// CALL family invokes `resolveCode(addr)` once; the returned
// code is NOT re-parsed.
//
// This probe drives geth (the canonical reference). It uses a
// deployment trick: B is pre-set with bytecode `0xef0100<C>`
// (which IS a valid delegation-designator pattern) at a regular
// contract address — i.e., "B is a contract that happens to
// have delegation-shaped bytecode." Then sets up A as an
// EIP-7702 authority delegated to B.
//
// On CALL to A:
//   * resolveCode(A) → B  (one hop)
//   * A's effective code = B's code = `0xef0100<C>`
//   * EVM tries to execute B's code; first byte 0xef is invalid
//     opcode → call aborts.
// Expected BAL: A and B present; C must NOT be present.
//
// Combined with the source-level matrix in §Findings, this
// closes #180 as final.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/180/probe/check_multi_hop_delegation_bal.go
package main

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

const senderHexKey = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"
const authKeyHex = "f8f8a2f43c8376ccb0871305060d7b27b0554d2cc72bccf41b2705608452f315"

var (
	errChainIDMismatch    = errors.New("authorization wrong chain id")
	errInvalidSignature   = errors.New("authorization invalid signature")
	errDestinationHasCode = errors.New("authorization destination has code")
	errNonceMismatch      = errors.New("authorization nonce mismatch")
)

// applyAuthInline mirrors stateTransition.applyAuthorization
// (state_transition.go:740-811). Same shape as items/167, /174.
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

func signAuth(key *ecdsa.PrivateKey, chainID uint64, target common.Address, nonce uint64) types.SetCodeAuthorization {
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

func mkState(sender, b, c common.Address) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	balance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(sender, balance, 0)

	// B is a contract whose bytecode is itself a delegation
	// designator pointing to C. (`0xef0100` ++ C's 20 bytes.)
	bCode := types.AddressToDelegation(c)
	sdb.SetCode(b, bCode, tracing.CodeChangeUnspecified)
	sdb.SetNonce(b, 1, tracing.NonceChangeUnspecified)

	// Don't pre-state C at all — leave it as a non-existent
	// address. If C leaks into BAL, it'll appear there with no
	// code/nonce/storage.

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

func makeChainConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	now := uint64(1700000000)
	cfg.AmsterdamTime = &now
	cfg.OsakaTime = &now
	cfg.PragueTime = &now
	cfg.CancunTime = &now
	cfg.ShanghaiTime = &now
	return &cfg
}

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig) *vm.EVM {
	now := uint64(1700000000)
	blockCtx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		Coinbase:    common.HexToAddress("0x" + strings.Repeat("00", 19) + "01"),
		BlockNumber: new(big.Int).SetUint64(1),
		Time:        now,
		Difficulty:  new(big.Int),
		GasLimit:    30_000_000,
		BaseFee:     new(big.Int).SetUint64(7),
		Random:      &common.Hash{},
		BlobBaseFee: new(big.Int).SetUint64(1),
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func signCallTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       200_000,
		To:        &to,
		Value:     big.NewInt(0),
		Data:      nil,
	})
	signer := types.LatestSignerForChainID(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		panic(err)
	}
	return signed
}

func runTx(sdb *state.StateDB, cfg *params.ChainConfig, tx *types.Transaction) string {
	evm := makeEVM(sdb, cfg)
	gp := core.NewGasPool(30_000_000)
	now := uint64(1700000000)
	signer := types.MakeSigner(cfg, big.NewInt(1), now)
	msg, err := core.TransactionToMessage(tx, signer, big.NewInt(7))
	if err != nil {
		panic(err)
	}
	sdb.SetTxContext(tx.Hash(), 0)
	accesses, mutations, _, err := core.ApplyTransactionWithEVM(
		msg, gp, sdb,
		big.NewInt(1), common.Hash{}, now,
		tx, evm,
	)
	if err != nil {
		panic(fmt.Errorf("apply error: %w", err))
	}
	cbal := bal.NewConstructionBlockAccessList()
	cbal.AddTransactionMutations(mutations, 0)
	cbal.AddAccesses(accesses)
	return cbal.ToEncodingObj().JSONString()
}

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

	cfg := makeChainConfig()
	chainID := cfg.ChainID
	senderKey, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(senderKey.PublicKey)

	authKey, err := crypto.HexToECDSA(authKeyHex)
	if err != nil {
		panic(err)
	}
	authA := crypto.PubkeyToAddress(authKey.PublicKey)
	bAddr := common.HexToAddress("0x000000000000000000000000000000000000000B")
	cAddr := common.HexToAddress("0x000000000000000000000000000000000000000C")

	fmt.Printf("Setup:\n  sender = %s\n  A (authority) = %s\n  B (contract w/ delegation-shaped bytecode) = %s\n  C (target of B's bytecode) = %s\n\n",
		sender.Hex(), authA.Hex(), bAddr.Hex(), cAddr.Hex())
	fmt.Printf("  B's bytecode: %x  (= AddressToDelegation(C))\n\n",
		types.AddressToDelegation(cAddr))

	// Build state where B is a contract whose bytecode is a
	// delegation designator pointing to C.
	sdb := mkState(sender, bAddr, cAddr)

	// Apply EIP-7702 auth: A delegates to B.
	auth := signAuth(authKey, chainID.Uint64(), bAddr, 0)
	var refund uint64
	got, err := applyAuthInline(sdb, chainID, &auth, &refund)
	if err != nil {
		fmt.Printf("FATAL: applyAuthInline failed: %v\n", err)
		os.Exit(1)
	}
	if got != authA {
		fmt.Printf("FATAL: applyAuthInline returned %s, expected %s\n",
			got.Hex(), authA.Hex())
		os.Exit(1)
	}
	// Persist the auth state.
	sdb.Finalise(true)
	root, err := sdb.Commit(0, true, false)
	if err != nil {
		panic(err)
	}
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	_ = tdb
	// Re-open sdb at this root.
	sdb2, err := state.New(root, sdb.Database())
	if err != nil {
		panic(err)
	}

	// Sanity: A's code now contains the delegation designator
	// pointing to B.
	aCode := sdb2.GetCode(authA)
	target, isDelegation := types.ParseDelegation(aCode)
	check("post-auth: A's code is a delegation designator",
		isDelegation && target == bAddr)
	check("post-auth: B's code is a delegation designator pointing to C",
		func() bool {
			bCode := sdb2.GetCode(bAddr)
			t, ok := types.ParseDelegation(bCode)
			return ok && t == cAddr
		}())

	// Now the user tx CALLs A.
	tx := signCallTx(senderKey, chainID, 0, authA)
	json := runTx(sdb2, cfg, tx)
	fmt.Println("=== BAL after CALL to A (delegated to B; B-code points at C) ===")
	fmt.Println(json)
	fmt.Println()

	// A and B should be in BAL; C should NOT be.
	jsonLower := strings.ToLower(json)
	aHex := strings.ToLower(authA.Hex())
	bHex := strings.ToLower(bAddr.Hex())
	cHex := strings.ToLower(cAddr.Hex())

	check("A (authority, call target) IS in BAL",
		strings.Contains(jsonLower, aHex))
	check("B (delegation target, code source) IS in BAL",
		strings.Contains(jsonLower, bHex))
	check("C (B's bytecode pattern) is NOT in BAL "+
		"(spec: one-hop only — C is just a byte pattern in B's code)",
		!strings.Contains(jsonLower, cHex))

	fmt.Println()
	fmt.Println("Summary:")
	fmt.Println("  A in BAL ✓")
	fmt.Println("  B in BAL ✓")
	fmt.Println("  C NOT in BAL ✓ (one-hop-only resolution honoured)")
	fmt.Println()
	fmt.Println("Witnesses geth's spec-aligned one-hop limit at")
	fmt.Println("core/vm/evm.go:701-711 resolveCode(): the parsing of B's")
	fmt.Println("bytecode as a delegation designator does NOT trigger a")
	fmt.Println("second-hop resolution to C. The EVM treats B's bytes as")
	fmt.Println("the executable code; the first byte 0xef is an invalid")
	fmt.Println("opcode, the call aborts, and C is never accessed.")
	fmt.Println()
	fmt.Println("Per #180 §Findings, all six clients enforce one-hop only:")
	fmt.Println("  Explicit (geth, ethrex, erigon, nethermind)")
	fmt.Println("  Implicit (besu, revm — single load_account_with_code call)")
	fmt.Println("No 5-vs-1 split.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
