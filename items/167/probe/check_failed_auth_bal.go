// items/167/probe/check_failed_auth_bal.go — empirical anchor for
// item #167 (EIP-7702 authority recording on failed delegation).
//
// Updated 2026-12-13 for go-ethereum v1.17.11-40-gd8087aba2: drives geth's real
// core.ApplyMessage + StateDB.Finalise(rules) path under Amsterdam (EIP-7928 +
// EIP-2780 + EIP-8037), replacing the May 2026 inline mirror.
//
// Spec (EIP-7928 §"Edge Cases (Normative) / EIP-7702 Delegations"):
//
//   The authority address MUST be included after any successful authorization.
//   If authorization fails after the authority address has been loaded and
//   added to `accessed_addresses` (per EIP-2929), the authority MUST still be
//   included, and the failed authorization contributes no changes. If
//   authorization fails before the authority is loaded, it MUST NOT, by
//   itself, cause the authority to be included. The delegation target MUST NOT
//   be included during delegation creation or modification...
//
// This probe drives geth's real state transition through seven scenarios:
//
//   C1  chain_id mismatch        : fail at step 1, before load
//                                  → authority NOT in BAL
//   C2  nonce-overflow           : fail at step 2, before load
//                                  → authority NOT in BAL
//   C3  ecrecover failure        : fail at step 3, before load
//                                  → authority NOT in BAL
//   C4  authority code non-empty : fail at step 5, after load
//                                  → authority IN BAL, empty change set
//   C5  authority nonce mismatch : fail at step 6, after load
//                                  → authority IN BAL, empty change set
//   C6  success                  : full auth-applied path
//                                  → authority IN BAL with nonceChanges + codeChanges,
//                                    delegation target NOT in BAL
//   C7  runtime OOG in auth list : fail at step 7 (EIP-2780/8037), after A0 load
//                                  → A0 IN BAL with empty change set (rolled back),
//                                    later authority A1 NOT in BAL, tx.To NOT in BAL
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/167/probe/check_failed_auth_bal.go
package main

import (
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"math/big"
	"os"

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

func amsterdamConfig() *params.ChainConfig {
	zero := uint64(0)
	return &params.ChainConfig{
		ChainID:                 big.NewInt(1),
		HomesteadBlock:          big.NewInt(0),
		EIP150Block:             big.NewInt(0),
		EIP155Block:             big.NewInt(0),
		EIP158Block:             big.NewInt(0),
		ByzantiumBlock:          big.NewInt(0),
		ConstantinopleBlock:     big.NewInt(0),
		PetersburgBlock:         big.NewInt(0),
		IstanbulBlock:           big.NewInt(0),
		BerlinBlock:             big.NewInt(0),
		LondonBlock:             big.NewInt(0),
		TerminalTotalDifficulty: big.NewInt(0),
		ShanghaiTime:            &zero,
		CancunTime:              &zero,
		PragueTime:              &zero,
		OsakaTime:               &zero,
		AmsterdamTime:           &zero,
	}
}

func mkState(
	cfg *params.ChainConfig,
	rules params.Rules,
	sender common.Address,
	authority common.Address,
	authExists bool,
	withCode []byte,
	withNonce uint64,
) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	tenEth := uint256.MustFromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(19), nil))
	sdb.AddBalance(sender, tenEth, tracing.BalanceChangeUnspecified)
	if authExists {
		sdb.AddBalance(authority, tenEth, tracing.BalanceChangeUnspecified)
		if len(withCode) > 0 {
			sdb.SetCode(authority, withCode, tracing.CodeChangeUnspecified)
		}
		if withNonce > 0 {
			sdb.SetNonce(authority, withNonce, tracing.NonceChangeUnspecified)
		}
	}
	sdb.Finalise(rules)
	root, err := sdb.Commit(rules, 0)
	if err != nil {
		panic(err)
	}
	sdb2, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return sdb2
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

func findAccount(b *bal.BlockAccessList, addr common.Address) *bal.AccountAccess {
	for i := range *b {
		if (*b)[i].Address == addr {
			return &(*b)[i]
		}
	}
	return nil
}

func isEmptyChangeSet(acc *bal.AccountAccess) bool {
	return len(acc.StorageChanges) == 0 &&
		len(acc.StorageReads) == 0 &&
		len(acc.BalanceChanges) == 0 &&
		len(acc.NonceChanges) == 0 &&
		len(acc.CodeChanges) == 0
}

func runTx(
	sender common.Address,
	recipient common.Address,
	coinbase common.Address,
	authority common.Address,
	authExists bool,
	withCode []byte,
	withNonce uint64,
	auths []types.SetCodeAuthorization,
	gasLimit uint64,
) (*core.ExecutionResult, *bal.BlockAccessList) {
	cfg := amsterdamConfig()
	rules := cfg.Rules(big.NewInt(1), true, 1)
	sdb := mkState(cfg, rules, sender, authority, authExists, withCode, withNonce)
	sdb.SetTxContext(common.Hash{1}, 0, 1)

	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		Coinbase:         coinbase,
		GasLimit:         30_000_000,
		BlockNumber:      big.NewInt(1),
		Time:             1,
		Difficulty:       big.NewInt(0),
		BaseFee:          big.NewInt(1),
		BlobBaseFee:      big.NewInt(1),
		Random:           &common.Hash{},
		CostPerStateByte: params.CostPerStateByte,
	}
	evm := vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})

	msg := &core.Message{
		From:                  sender,
		To:                    &recipient,
		Nonce:                 0,
		Value:                 uint256.NewInt(0),
		GasLimit:              gasLimit,
		GasPrice:              uint256.NewInt(1),
		GasFeeCap:             uint256.NewInt(1),
		GasTipCap:             uint256.NewInt(0),
		SetCodeAuthorizations: auths,
	}
	gp := core.NewGasPool(blockCtx.GasLimit)
	res, err := core.ApplyMessage(evm, msg, gp)
	if err != nil {
		panic(fmt.Errorf("ApplyMessage returned protocol error: %w", err))
	}
	cbal := sdb.Finalise(rules)
	return res, cbal.ToEncodingObj()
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

	sender := common.HexToAddress("0x0000000000000000000000000000000000001111")
	recipient := common.HexToAddress("0x0000000000000000000000000000000000002222")
	coinbase := common.HexToAddress("0x0000000000000000000000000000000000003333")
	target := common.HexToAddress("0x000000000000000000000000000000000000beef")

	authKey, err := crypto.HexToECDSA("850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c")
	if err != nil {
		panic(err)
	}
	authority := crypto.PubkeyToAddress(authKey.PublicKey)

	authKey2, err := crypto.HexToECDSA("4c0883a69102937d6231471b5dbb6204fe5129617082792ae468d01a3f362318")
	if err != nil {
		panic(err)
	}
	authority2 := crypto.PubkeyToAddress(authKey2.PublicKey)

	fmt.Printf("Setup (Amsterdam, chain_id=1):\n  sender     = %s\n  recipient  = %s\n  authority  = %s\n  authority2 = %s\n  target     = %s\n\n",
		sender.Hex(), recipient.Hex(), authority.Hex(), authority2.Hex(), target.Hex())

	// ── C1: chain_id mismatch (fail step 1, before load) ──
	fmt.Println("=== C1: chain_id mismatch (fail step 1, before load) ===")
	{
		a := signAuth(authKey, 999, target, 0)
		res, b := runTx(sender, recipient, coinbase, authority, true, nil, 0, []types.SetCodeAuthorization{a}, 500_000)
		check("tx succeeds (invalid auth tuple skipped)", res.Err == nil)
		check("authority NOT in BAL (spec: not loaded → not included)", findAccount(b, authority) == nil)
		check("delegation target NOT in BAL", findAccount(b, target) == nil)
	}
	fmt.Println()

	// ── C2: nonce overflow (fail step 2, before load) ──
	fmt.Println("=== C2: nonce overflow (fail step 2, before load) ===")
	{
		a := signAuth(authKey, 1, target, ^uint64(0))
		res, b := runTx(sender, recipient, coinbase, authority, true, nil, 0, []types.SetCodeAuthorization{a}, 500_000)
		check("tx succeeds (invalid auth tuple skipped)", res.Err == nil)
		check("authority NOT in BAL (spec: not loaded → not included)", findAccount(b, authority) == nil)
	}
	fmt.Println()

	// ── C3: ecrecover failure (fail step 3, before load) ──
	fmt.Println("=== C3: ecrecover failure (fail step 3, before load) ===")
	{
		a := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: target,
			Nonce:   0,
			V:       0,
			R:       *uint256.NewInt(0),
			S:       *uint256.NewInt(0),
		}
		res, b := runTx(sender, recipient, coinbase, authority, true, nil, 0, []types.SetCodeAuthorization{a}, 500_000)
		check("tx succeeds (invalid auth tuple skipped)", res.Err == nil)
		check("authority NOT in BAL (spec: ecrecover never produced authority)", findAccount(b, authority) == nil)
	}
	fmt.Println()

	// ── C4: authority code non-empty (fail step 5, after load) ──
	fmt.Println("=== C4: code-not-empty (fail step 5, after load) ===")
	{
		nonDelegCode := []byte{0x60, 0x00, 0x60, 0x00, 0x52, 0x00}
		a := signAuth(authKey, 1, target, 0)
		res, b := runTx(sender, recipient, coinbase, authority, true, nonDelegCode, 0, []types.SetCodeAuthorization{a}, 500_000)
		acc := findAccount(b, authority)
		check("tx succeeds (invalid auth tuple skipped)", res.Err == nil)
		check("authority IN BAL (spec: loaded → included)", acc != nil)
		check("authority entry has EMPTY change set", acc != nil && isEmptyChangeSet(acc))
		if acc != nil {
			raw, _ := json.Marshal(acc)
			fmt.Printf("    authority BAL entry: %s\n", string(raw))
		}
	}
	fmt.Println()

	// ── C5: nonce mismatch (fail step 6, after load) ──
	fmt.Println("=== C5: nonce mismatch (fail step 6, after load) ===")
	{
		a := signAuth(authKey, 1, target, 0)
		res, b := runTx(sender, recipient, coinbase, authority, true, nil, 7, []types.SetCodeAuthorization{a}, 500_000)
		acc := findAccount(b, authority)
		check("tx succeeds (invalid auth tuple skipped)", res.Err == nil)
		check("authority IN BAL (spec: loaded → included)", acc != nil)
		check("authority entry has EMPTY change set", acc != nil && isEmptyChangeSet(acc))
		if acc != nil {
			raw, _ := json.Marshal(acc)
			fmt.Printf("    authority BAL entry: %s\n", string(raw))
		}
	}
	fmt.Println()

	// ── C6: success (full auth-applied path) ──
	fmt.Println("=== C6: success (full auth-applied path) ===")
	{
		a := signAuth(authKey, 1, target, 0)
		res, b := runTx(sender, recipient, coinbase, authority, true, nil, 0, []types.SetCodeAuthorization{a}, 500_000)
		acc := findAccount(b, authority)
		check("tx succeeds", res.Err == nil)
		check("authority IN BAL", acc != nil)
		check("authority entry HAS nonceChanges + codeChanges", acc != nil && len(acc.NonceChanges) == 1 && len(acc.CodeChanges) == 1)
		check("delegation target NOT in BAL (not executed)", findAccount(b, target) == nil)
		if acc != nil {
			raw, _ := json.Marshal(acc)
			fmt.Printf("    authority BAL entry: %s\n", string(raw))
		}
	}
	fmt.Println()

	// ── C7: Amsterdam EIP-2780 runtime OOG during auth list ──
	fmt.Println("=== C7: Amsterdam EIP-2780 runtime OOG during auth list ===")
	{
		// Intrinsic gas = TX_BASE (12000) + COLD_ACCOUNT_ACCESS (3000) + 2 * 7816 = 30632.
		// GasLimit = 32000 leaves 1368 gas — enough to pass intrinsic, not enough for
		// authority's runtime charges (ACCOUNT_WRITE 9000 + AUTH_BASE 35190).
		a1 := signAuth(authKey, 1, target, 0)
		a2 := signAuth(authKey2, 1, target, 0)
		res, b := runTx(sender, recipient, coinbase, authority, true, nil, 0, []types.SetCodeAuthorization{a1, a2}, 32_000)
		acc1 := findAccount(b, authority)
		acc2 := findAccount(b, authority2)
		accTo := findAccount(b, recipient)
		check("tx halts with ErrOutOfGas (valid tx, runtime halt)", res.Err == vm.ErrOutOfGas)
		check("first authority IN BAL (loaded before OOG)", acc1 != nil)
		check("first authority has EMPTY change set (delegation rolled back)", acc1 != nil && isEmptyChangeSet(acc1))
		check("second authority NOT in BAL (OOG aborted loop before load)", acc2 == nil)
		check("tx.To NOT in BAL (halted before recipient load)", accTo == nil)
	}
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
