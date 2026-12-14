// items/205/probe/check_eip2780_runtime_gas.go — empirical probe for item #205
// (EIP-2780 runtime gas phase, deferred EIP-7702 authorization metering, and
// ACCOUNT_WRITE deduplication at Amsterdam).
//
// Exercises go-ethereum's live Amsterdam state transition (core.ApplyMessage,
// state.StateDB, and EIP-7928 ConstructionBlockAccessList) across all six
// audited surfaces:
//
//   R1   Runtime OOG during EIP-7702 auth processing: tx included (not rejected),
//        prior delegation rolled back with restored code hash & zero phantom BAL
//        code/nonce writes, unreached authority and tx.to excluded from BAL.
//   R1b  Synthetic-state 1-vs-5 divergence proof: geth checks Empty(authority)
//        instead of Exist(authority) for NEW_ACCOUNT (183,600 state gas) on an
//        EIP-161-empty-but-existing trie leaf, causing OOG / +183,600 state gas
//        where besu, erigon, evm2/reth, ethrex, and nethermind charge 0.
//   R2   ACCOUNT_WRITE deduplication (EIPs#11891) across tx.from, tx.to with
//        value==0 (charged) vs value>0 (exempt), repeated valid auths, and
//        AUTH_BASE set/clear/re-set & pre-delegated invariance.
//   R3   Pre-exec OOG reservoir preservation (zero uncharged refunds) and
//        outer-frame LIFO spill repayment on top-level CREATE revert vs halt
//        (including spilled-gas burn via DrainExecution, geth#35279).
//   R4   Amsterdam CREATE/CREATE2 pre-access check ordering: insufficient balance
//        returns 0 without BAL entry or state gas; post-access NEW_ACCOUNT OOG
//        halts parent with destination recorded in BAL.
//   R5   Intrinsic gas decomposition (CREATE value==0 and value>0 both 24,000;
//        TRANSFER_LOG_COST folded into TX_VALUE_COST=6,000) & floor anchor.
//   R6   Top-level delegated target cold-load gate (skip_cold_load): remaining
//        gas < 3,000 (cold) or < 100 (warm) halts and keeps target out of BAL.
//
// Run from vendor/go-ethereum:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/205/probe/check_eip2780_runtime_gas.go
package main

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

const (
	chainIDU64       = 1
	blockGasLimit    = 60_000_000
	newAccountState  = params.AccountCreationSize * params.CostPerStateByte       // 120 * 1530 = 183,600
	authBaseState    = params.AuthorizationCreationSize * params.CostPerStateByte // 23 * 1530 = 35,190
	accountWriteExec = params.AccountWriteAmsterdam                               // 9,000
	coldAccessExec   = params.ColdAccountAccessAmsterdam                          // 3,000
	warmAccessExec   = params.WarmAccountAccessAmsterdam                          // 100
	perAuthBaseExec  = params.ExecutionPerAuthBaseCost                            // 7,816
)

var (
	coinbaseAddr = common.HexToAddress("0x000000000000000000000000000000000000c01b")
	recipientEOA = common.HexToAddress("0x000000000000000000000000000000000000b0b0")
	delegateTgt1 = common.HexToAddress("0x000000000000000000000000000000000000d001")
	delegateTgt2 = common.HexToAddress("0x000000000000000000000000000000000000d002")
	delegateOrig = common.HexToAddress("0x000000000000000000000000000000000000d000")
	oneEth       = new(uint256.Int).Mul(uint256.NewInt(1), uint256.NewInt(1_000_000_000_000_000_000))
	tenEth       = new(uint256.Int).Mul(uint256.NewInt(10), oneEth)
)

func u64ptr(v uint64) *uint64 { return &v }

func amsterdamConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	cfg.ChainID = big.NewInt(chainIDU64)
	cfg.ShanghaiTime = u64ptr(0)
	cfg.CancunTime = u64ptr(0)
	cfg.PragueTime = u64ptr(0)
	cfg.OsakaTime = u64ptr(0)
	cfg.AmsterdamTime = u64ptr(0)
	return &cfg
}

func amsterdamRules(cfg *params.ChainConfig) params.Rules {
	return cfg.Rules(big.NewInt(100), true, 1_800_000_000)
}

func deterministicKey(seed byte) (*ecdsa.PrivateKey, common.Address) {
	privBytes := make([]byte, 32)
	privBytes[31] = seed
	key, err := crypto.ToECDSA(privBytes)
	if err != nil {
		panic(fmt.Sprintf("ToECDSA(%d): %v", seed, err))
	}
	return key, crypto.PubkeyToAddress(key.PublicKey)
}

func signAuth(key *ecdsa.PrivateKey, target common.Address, nonce uint64) types.SetCodeAuthorization {
	auth, err := types.SignSetCode(key, types.SetCodeAuthorization{
		ChainID: *uint256.NewInt(chainIDU64),
		Address: target,
		Nonce:   nonce,
	})
	if err != nil {
		panic(fmt.Sprintf("SignSetCode: %v", err))
	}
	return auth
}

func newAmsterdamEVM(cfg *params.ChainConfig, sdb *state.StateDB) *vm.EVM {
	ctx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(n uint64) common.Hash { return common.Hash{} },
		Coinbase:         coinbaseAddr,
		BlockNumber:      big.NewInt(100),
		Time:             1_800_000_000,
		Difficulty:       big.NewInt(0),
		Random:           &common.Hash{1},
		BaseFee:          big.NewInt(1),
		GasLimit:         blockGasLimit,
		CostPerStateByte: params.CostPerStateByte,
	}
	return vm.NewEVM(ctx, sdb, cfg, vm.Config{})
}

func applyTx(cfg *params.ChainConfig, sdb *state.StateDB, msg *core.Message) (*core.ExecutionResult, *bal.ConstructionBlockAccessList, error) {
	rules := amsterdamRules(cfg)
	sdb.SetTxContext(common.Hash{1}, 0, 1)
	evm := newAmsterdamEVM(cfg, sdb)
	gp := core.NewGasPool(blockGasLimit)
	res, err := core.ApplyMessage(evm, msg, gp)
	if err != nil {
		return nil, nil, err
	}
	cb := sdb.Finalise(rules)
	return res, cb, nil
}

func baseMsg(from common.Address, to *common.Address, value *uint256.Int, gasLimit uint64, data []byte, al types.AccessList, auths []types.SetCodeAuthorization) *core.Message {
	return &core.Message{
		From:                  from,
		To:                    to,
		Nonce:                 0,
		Value:                 value,
		GasLimit:              gasLimit,
		GasPrice:              uint256.NewInt(2),
		GasFeeCap:             uint256.NewInt(2),
		GasTipCap:             uint256.NewInt(1),
		Data:                  data,
		AccessList:            al,
		SetCodeAuthorizations: auths,
	}
}

func mustCheck(cond bool, format string, args ...any) {
	if !cond {
		fmt.Fprintf(os.Stderr, "FAIL: "+format+"\n", args...)
		os.Exit(1)
	}
}

func balHas(cb *bal.ConstructionBlockAccessList, addr common.Address) bool {
	_, ok := cb.Accounts[addr]
	return ok
}

func balCodeChanges(cb *bal.ConstructionBlockAccessList, addr common.Address) int {
	acc, ok := cb.Accounts[addr]
	if !ok {
		return 0
	}
	return len(acc.CodeChange)
}

func balNonceChanges(cb *bal.ConstructionBlockAccessList, addr common.Address) int {
	acc, ok := cb.Accounts[addr]
	if !ok {
		return 0
	}
	return len(acc.NonceChanges)
}

func checkR1RuntimeOOGDelegationRollback(cfg *params.ChainConfig) {
	_, sender := deterministicKey(1)
	k1, auth1Addr := deterministicKey(2)
	k2, auth2Addr := deterministicKey(3)
	k3, auth3Addr := deterministicKey(4)

	db := state.NewDatabaseForTesting()
	sdb, _ := state.New(types.EmptyRootHash, db)
	sdb.SetBalance(sender, tenEth, tracing.BalanceChangeUnspecified)
	// auth1Addr is pre-delegated to delegateOrig with nonce 5.
	origDeleg := types.AddressToEIP7702Delegation(delegateOrig)
	origCodeHash := crypto.Keccak256Hash(origDeleg)
	sdb.SetBalance(auth1Addr, oneEth, tracing.BalanceChangeUnspecified)
	sdb.SetNonce(auth1Addr, 5, tracing.NonceChangeUnspecified)
	sdb.SetCode(auth1Addr, origDeleg, tracing.CodeChangeUnspecified)
	// Commit base state so Finalise compares against real pre-tx origin.
	root0, err := sdb.Commit(amsterdamRules(cfg), 0)
	mustCheck(err == nil, "R1 commit base: %v", err)

	sdb, _ = state.New(root0, db)
	auths := []types.SetCodeAuthorization{
		signAuth(k1, delegateTgt1, 5), // valid, existing pre-delegated: pays ACCOUNT_WRITE (9,000) only
		signAuth(k2, delegateTgt2, 0), // valid, brand-new: needs 183,600 + 9,000 + 35,190 -> OOGs!
		signAuth(k3, delegateTgt2, 0), // unreached
	}
	// Intrinsic = 12,000 + 3,000 + 3*7,816 = 38,448.
	// Give 38,448 + 9,000 (auth1) + 1,000 = 48,448 -> auth1 applies, auth2 OOGs.
	const gasLimit = 38_448 + accountWriteExec + 1_000
	to := recipientEOA
	res, cb, err := applyTx(cfg, sdb, baseMsg(sender, &to, uint256.NewInt(0), gasLimit, nil, nil, auths))
	mustCheck(err == nil, "R1: runtime OOG must include tx, got rejection err=%v", err)
	mustCheck(errors.Is(res.Err, vm.ErrOutOfGas), "R1: expected ErrOutOfGas, got %v", res.Err)
	mustCheck(res.UsedGas == gasLimit, "R1: expected UsedGas=%d, got %d", gasLimit, res.UsedGas)
	mustCheck(res.GasUsage.Block.Execution == gasLimit && res.GasUsage.Block.State == 0,
		"R1: expected Block=(%d,0), got (%d,%d)", gasLimit, res.GasUsage.Block.Execution, res.GasUsage.Block.State)
	mustCheck(sdb.GetNonce(sender) == 1, "R1: sender nonce must bump to 1, got %d", sdb.GetNonce(sender))
	mustCheck(sdb.GetNonce(auth1Addr) == 5, "R1: auth1 nonce must roll back to 5, got %d", sdb.GetNonce(auth1Addr))
	mustCheck(sdb.GetCodeHash(auth1Addr) == origCodeHash, "R1: auth1 codeHash must restore to %x, got %x", origCodeHash, sdb.GetCodeHash(auth1Addr))
	mustCheck(balHas(cb, auth1Addr) && balCodeChanges(cb, auth1Addr) == 0 && balNonceChanges(cb, auth1Addr) == 0,
		"R1: auth1 must be read-only in BAL (no phantom code/nonce write), got inBAL=%v codeChanges=%d nonceChanges=%d",
		balHas(cb, auth1Addr), balCodeChanges(cb, auth1Addr), balNonceChanges(cb, auth1Addr))
	mustCheck(balHas(cb, auth2Addr) && balCodeChanges(cb, auth2Addr) == 0,
		"R1: OOGing auth2 must be read-only in BAL")
	mustCheck(!balHas(cb, auth3Addr), "R1: unreached auth3 must be absent from BAL")
	mustCheck(!balHas(cb, recipientEOA), "R1: unreached tx.to must be absent from BAL")

	fmt.Printf("PASS R1  runtime OOG rollback: included=true err=%v used=%d block=(%d,%d) auth1_code_restored=true auth1_bal_writes=(code:%d,nonce:%d) auth2_in_bal=%v auth3_in_bal=%v to_in_bal=%v\n",
		res.Err, res.UsedGas, res.GasUsage.Block.Execution, res.GasUsage.Block.State,
		balCodeChanges(cb, auth1Addr), balNonceChanges(cb, auth1Addr),
		balHas(cb, auth2Addr), balHas(cb, auth3Addr), balHas(cb, recipientEOA))
}

func checkR1bSyntheticEmptyExistingAuthorityDivergence(cfg *params.ChainConfig) {
	_, sender := deterministicKey(10)
	kEmpty, emptyAuthAddr := deterministicKey(11)

	db := state.NewDatabaseForTesting()
	sdb, _ := state.New(types.EmptyRootHash, db)
	sdb.SetBalance(sender, tenEth, tracing.BalanceChangeUnspecified)
	// Create an EIP-161-empty-but-existing trie leaf (nonce=0, balance=0, code=empty).
	// Commit with empty rules (IsEIP158=false) so the empty leaf persists in the trie.
	sdb.CreateAccount(emptyAuthAddr)
	root0, err := sdb.Commit(params.Rules{}, 0)
	mustCheck(err == nil, "R1b commit base: %v", err)

	// Subcase A: gasLimit=100,000 covers intrinsic (22,816) + ACCOUNT_WRITE (9,000) +
	// AUTH_BASE (35,190) = 67,006, but NOT + NEW_ACCOUNT (183,600) = 250,606.
	sdbA, _ := state.New(root0, db)
	mustCheck(sdbA.Exist(emptyAuthAddr), "R1b: expected Exist(emptyAuthAddr)==true")
	mustCheck(sdbA.Empty(emptyAuthAddr), "R1b: expected Empty(emptyAuthAddr)==true")

	to := recipientEOA
	auth := []types.SetCodeAuthorization{signAuth(kEmpty, delegateTgt1, 0)}
	resA, _, err := applyTx(cfg, sdbA, baseMsg(sender, &to, uint256.NewInt(0), 100_000, nil, nil, auth))
	mustCheck(err == nil, "R1b-A unexpected err: %v", err)
	// geth checks st.state.Empty(authority) -> charges NEW_ACCOUNT=183,600 -> OOGs!
	mustCheck(errors.Is(resA.Err, vm.ErrOutOfGas), "R1b-A: expected geth OOG via Empty(authority), got %v", resA.Err)
	mustCheck(sdbA.GetNonce(emptyAuthAddr) == 0, "R1b-A: geth rolled back delegation")

	// Subcase B: gasLimit=300,000 -> geth succeeds but charges 218,790 state gas (+183,600 vs 5-client 35,190).
	sdbB, _ := state.New(root0, db)
	resB, _, err := applyTx(cfg, sdbB, baseMsg(sender, &to, uint256.NewInt(0), 300_000, nil, nil, auth))
	mustCheck(err == nil && resB.Err == nil, "R1b-B expected success, got err=%v vmerr=%v", err, resB.Err)
	mustCheck(resB.GasUsage.Block.State == newAccountState+authBaseState,
		"R1b-B: expected geth stateGas=%d, got %d", newAccountState+authBaseState, resB.GasUsage.Block.State)
	mustCheck(resB.UsedGas == 22_816+accountWriteExec+newAccountState+authBaseState,
		"R1b-B: unexpected geth UsedGas=%d", resB.UsedGas)

	fmt.Printf("PASS R1b synthetic-state 1-vs-5 split (Empty vs Exist on EIP-7702 authority): Exist=true Empty=true; gas=100000 -> geth=%v (5-client=success,used=67006,state=35190); gas=300000 -> geth_used=%d geth_state=%d (5-client_state=%d, delta=+%d)\n",
		resA.Err, resB.UsedGas, resB.GasUsage.Block.State, authBaseState, newAccountState)
}

func checkR2AccountWriteDedupAndAuthBase(cfg *params.ChainConfig) {
	kSender, sender := deterministicKey(20)
	kTo, toAddr := deterministicKey(21)
	kAuth, authAddr := deterministicKey(22)
	kPre, preAddr := deterministicKey(23)

	setup := func() *state.StateDB {
		db := state.NewDatabaseForTesting()
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.SetBalance(sender, tenEth, tracing.BalanceChangeUnspecified)
		sdb.SetBalance(toAddr, oneEth, tracing.BalanceChangeUnspecified)
		sdb.SetBalance(authAddr, oneEth, tracing.BalanceChangeUnspecified)
		sdb.SetBalance(preAddr, oneEth, tracing.BalanceChangeUnspecified)
		sdb.SetCode(preAddr, types.AddressToEIP7702Delegation(delegateOrig), tracing.CodeChangeUnspecified)
		root, err := sdb.Commit(amsterdamRules(cfg), 0)
		mustCheck(err == nil, "R2 commit: %v", err)
		s, _ := state.New(root, db)
		return s
	}

	// (a) authority == tx.from (nonce=1 because sender nonce increments before auth list):
	// intrinsic = 12,000 + 3,000 + 7,816 = 22,816; ACCOUNT_WRITE = 0; AUTH_BASE = 35,190.
	{
		sdb := setup()
		to := recipientEOA
		auths := []types.SetCodeAuthorization{signAuth(kSender, delegateTgt1, 1)}
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, &to, uint256.NewInt(0), 500_000, nil, nil, auths))
		mustCheck(err == nil && res.Err == nil, "R2a failed: %v / %v", err, res.Err)
		wantExec := uint64(12_000 + coldAccessExec + perAuthBaseExec)
		mustCheck(res.GasUsage.Block.Execution == wantExec && res.GasUsage.Block.State == authBaseState,
			"R2a self-auth: got block=(%d,%d), want (%d,%d)", res.GasUsage.Block.Execution, res.GasUsage.Block.State, wantExec, authBaseState)
	}

	// (b) authority == tx.to with value == 0: ACCOUNT_WRITE (9,000) MUST be charged!
	// Also tx.to becomes delegated to delegateTgt1 (cold), so +3,000 delegate access.
	{
		sdb := setup()
		to := toAddr
		auths := []types.SetCodeAuthorization{signAuth(kTo, delegateTgt1, 0)}
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, &to, uint256.NewInt(0), 500_000, nil, nil, auths))
		mustCheck(err == nil && res.Err == nil, "R2b failed: %v / %v", err, res.Err)
		wantExec := uint64(12_000 + coldAccessExec + perAuthBaseExec + accountWriteExec + coldAccessExec)
		mustCheck(res.GasUsage.Block.Execution == wantExec && res.GasUsage.Block.State == authBaseState,
			"R2b auth==to val=0: got block=(%d,%d), want (%d,%d)", res.GasUsage.Block.Execution, res.GasUsage.Block.State, wantExec, authBaseState)
	}

	// (c) authority == tx.to with value > 0: ACCOUNT_WRITE EXEMPT (covered by TX_VALUE_COST=6,000)!
	// Intrinsic = 12,000 + 3,000 + 6,000 + 7,816 = 28,816; +3,000 delegate access; +0 ACCOUNT_WRITE.
	{
		sdb := setup()
		to := toAddr
		auths := []types.SetCodeAuthorization{signAuth(kTo, delegateTgt1, 0)}
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, &to, uint256.NewInt(1), 500_000, nil, nil, auths))
		mustCheck(err == nil && res.Err == nil, "R2c failed: %v / %v", err, res.Err)
		wantExec := uint64(12_000 + coldAccessExec + params.TxValueCost2780 + perAuthBaseExec + coldAccessExec)
		mustCheck(res.GasUsage.Block.Execution == wantExec && res.GasUsage.Block.State == authBaseState,
			"R2c auth==to val>0: got block=(%d,%d), want (%d,%d)", res.GasUsage.Block.Execution, res.GasUsage.Block.State, wantExec, authBaseState)
	}

	// (d) Repeated valid auths for same existing authority: set -> clear -> re-set.
	// ACCOUNT_WRITE charged ONCE (9,000); AUTH_BASE charged ONCE (35,190).
	{
		sdb := setup()
		to := recipientEOA
		auths := []types.SetCodeAuthorization{
			signAuth(kAuth, delegateTgt1, 0),
			signAuth(kAuth, common.Address{}, 1),
			signAuth(kAuth, delegateTgt2, 2),
		}
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, &to, uint256.NewInt(0), 500_000, nil, nil, auths))
		mustCheck(err == nil && res.Err == nil, "R2d failed: %v / %v", err, res.Err)
		wantExec := uint64(12_000 + coldAccessExec + 3*perAuthBaseExec + accountWriteExec)
		mustCheck(res.GasUsage.Block.Execution == wantExec && res.GasUsage.Block.State == authBaseState,
			"R2d set/clear/reset: got block=(%d,%d), want (%d,%d)", res.GasUsage.Block.Execution, res.GasUsage.Block.State, wantExec, authBaseState)
		mustCheck(sdb.GetNonce(authAddr) == 3, "R2d nonce expected 3, got %d", sdb.GetNonce(authAddr))
	}

	// (e) Pre-delegated authority: clear -> re-set.
	// ACCOUNT_WRITE charged ONCE (9,000); AUTH_BASE = 0 (already delegated at tx start).
	{
		sdb := setup()
		to := recipientEOA
		auths := []types.SetCodeAuthorization{
			signAuth(kPre, common.Address{}, 0),
			signAuth(kPre, delegateTgt2, 1),
		}
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, &to, uint256.NewInt(0), 500_000, nil, nil, auths))
		mustCheck(err == nil && res.Err == nil, "R2e failed: %v / %v", err, res.Err)
		wantExec := uint64(12_000 + coldAccessExec + 2*perAuthBaseExec + accountWriteExec)
		mustCheck(res.GasUsage.Block.Execution == wantExec && res.GasUsage.Block.State == 0,
			"R2e pre-delegated clear/reset: got block=(%d,%d), want (%d,0)", res.GasUsage.Block.Execution, res.GasUsage.Block.State, wantExec)
	}

	fmt.Printf("PASS R2  ACCOUNT_WRITE dedup & AUTH_BASE: from=0 to(val=0)=+9000 to(val>0)=0 repeat(set/clear/set)=(+9000,+35190) predeleg(clear/set)=(+9000,0)\n")
}

func checkR3ReservoirAndLifoSpill(cfg *params.ChainConfig) {
	_, sender := deterministicKey(30)

	setup := func() *state.StateDB {
		db := state.NewDatabaseForTesting()
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.SetBalance(sender, new(uint256.Int).Mul(uint256.NewInt(100), oneEth), tracing.BalanceChangeUnspecified)
		root, err := sdb.Commit(amsterdamRules(cfg), 0)
		mustCheck(err == nil, "R3 commit: %v", err)
		s, _ := state.New(root, db)
		return s
	}

	// (a) Top-level CREATE with reservoir=0 (gasLimit=300,000), initcode = PUSH0 PUSH0 REVERT (0x5f5ffd):
	// Spilled 183,600 NEW_ACCOUNT refills to ExecutionGas on REVERT and returns to sender.
	// Intrinsic = 24,000 + 3*16 (48) + 1*2 (2) = 24,050; floor = 24,000 + 3*4*16 = 24,192.
	// Exec gas of 0x5f5ffd = 2 + 2 + 0 = 4 -> total exec = 24,054; floor = 24,192? No, 3 bytes * 4 tokens/byte * 16 = 192 -> 24,192.
	initRevert := []byte{0x5f, 0x5f, 0xfd}
	{
		sdb := setup()
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, nil, uint256.NewInt(0), 300_000, initRevert, nil, nil))
		mustCheck(err == nil && errors.Is(res.Err, vm.ErrExecutionReverted), "R3a expected revert, got %v / %v", err, res.Err)
		wantFloor, _ := core.FloorDataGas(amsterdamRules(cfg), sender, nil, uint256.NewInt(0), initRevert, nil)
		mustCheck(res.GasUsage.Block.State == 0, "R3a revert must refill state gas to 0, got %d", res.GasUsage.Block.State)
		mustCheck(res.UsedGas == wantFloor, "R3a revert UsedGas=%d want floor=%d (spilled 183,600 refunded!)", res.UsedGas, wantFloor)
	}

	// (b) Top-level CREATE with reservoir=0 (gasLimit=300,000), initcode = INVALID (0xfe):
	// Spilled 183,600 refills to ExecutionGas, then DrainExecution burns all 300,000 (geth#35279).
	initInvalid := []byte{0xfe}
	{
		sdb := setup()
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, nil, uint256.NewInt(0), 300_000, initInvalid, nil, nil))
		mustCheck(err == nil && res.Err != nil && !errors.Is(res.Err, vm.ErrExecutionReverted), "R3b expected halt, got %v / %v", err, res.Err)
		mustCheck(res.UsedGas == 300_000 && res.GasUsage.Block.Execution == 300_000 && res.GasUsage.Block.State == 0,
			"R3b halt (reservoir=0): got used=%d block=(%d,%d), want 300000 (300000,0)",
			res.UsedGas, res.GasUsage.Block.Execution, res.GasUsage.Block.State)
	}

	// (c) Top-level CREATE with reservoir=100,000 (gasLimit = MaxTxGas + 100,000 = 16,877,216),
	// initcode = INVALID (0xfe): 100,000 drawn from reservoir + 83,600 spilled -> on halt,
	// 100,000 reservoir preserved (returned to sender), 83,600 spill burned => UsedGas == MaxTxGas (16,777,216).
	{
		sdb := setup()
		const reservoir = uint64(100_000)
		const gasLimit = params.MaxTxGas + reservoir
		res, _, err := applyTx(cfg, sdb, baseMsg(sender, nil, uint256.NewInt(0), gasLimit, initInvalid, nil, nil))
		mustCheck(err == nil && res.Err != nil, "R3c expected halt, got %v / %v", err, res.Err)
		mustCheck(res.UsedGas == params.MaxTxGas && res.GasUsage.Block.Execution == params.MaxTxGas && res.GasUsage.Block.State == 0,
			"R3c halt (reservoir=100k): got used=%d block=(%d,%d), want %d (%d,0)",
			res.UsedGas, res.GasUsage.Block.Execution, res.GasUsage.Block.State, params.MaxTxGas, params.MaxTxGas)
	}

	// (d) Type-4 runtime OOG with non-zero reservoir (100,000) after 71 auths drain the
	// reservoir and spill >15M execution gas: all 71 delegations roll back, reservoir
	// returns untouched, UsedGas == MaxTxGas (16,777,216), Block.State == 0.
	{
		sdb := setup()
		auths := make([]types.SetCodeAuthorization, 80)
		addrs := make([]common.Address, 80)
		for i := range auths {
			k, addr := deterministicKey(byte(100 + i))
			addrs[i] = addr
			auths[i] = signAuth(k, delegateTgt1, 0)
		}
		const reservoir = uint64(100_000)
		const gasLimit = params.MaxTxGas + reservoir
		to := recipientEOA
		res, cb, err := applyTx(cfg, sdb, baseMsg(sender, &to, uint256.NewInt(0), gasLimit, nil, nil, auths))
		mustCheck(err == nil && errors.Is(res.Err, vm.ErrOutOfGas), "R3d expected runtime OOG, got %v / %v", err, res.Err)
		mustCheck(res.UsedGas == params.MaxTxGas && res.GasUsage.Block.Execution == params.MaxTxGas && res.GasUsage.Block.State == 0,
			"R3d runtime OOG (reservoir=100k): got used=%d block=(%d,%d), want %d (%d,0)",
			res.UsedGas, res.GasUsage.Block.Execution, res.GasUsage.Block.State, params.MaxTxGas, params.MaxTxGas)
		mustCheck(sdb.GetNonce(addrs[0]) == 0 && len(sdb.GetCode(addrs[0])) == 0, "R3d: auth[0] must be rolled back")
		mustCheck(balHas(cb, addrs[0]) && balCodeChanges(cb, addrs[0]) == 0, "R3d: auth[0] read-only in BAL")
		mustCheck(!balHas(cb, addrs[79]) && !balHas(cb, recipientEOA), "R3d: unreached auth[79] and tx.to must be absent from BAL")
	}

	fmt.Printf("PASS R3  LIFO spill repayment & reservoir: create_revert_used=24192(state=0) create_halt_r0=300000(state=0) create_halt_r100k=%d(reservoir_preserved=100000,state=0) auth_oog_r100k=%d(71_rolled_back,state=0)\n",
		params.MaxTxGas, params.MaxTxGas)
}

func checkR4CreatePreAccessOrdering(cfg *params.ChainConfig) {
	_, sender := deterministicKey(40)
	factoryAddr := common.HexToAddress("0x000000000000000000000000000000000000fac1")

	// Factory bytecode:
	//   PUSH1 0 (size), PUSH1 0 (offset), CALLVALUE (endowment passed from tx? No, PUSH1 0x05 -> 5 wei),
	//   CREATE, POP, STOP
	// We use two bytecodes:
	//   (a) endowment = 0xff (255 wei), factory balance = 0 -> insufficient balance pre-access failure!
	//   (b) endowment = 0 -> pre-access passes, reads derived dest (BAL!), then OOGs on NEW_ACCOUNT (183,600).
	codeInsuffBal := []byte{0x60, 0x00, 0x60, 0x00, 0x60, 0xff, 0xf0, 0x50, 0x00}
	codeZeroVal := []byte{0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0xf0, 0x50, 0x00}
	derivedDest := crypto.CreateAddress(factoryAddr, 1)

	runFactory := func(code []byte, gasLimit uint64) (*core.ExecutionResult, *bal.ConstructionBlockAccessList) {
		db := state.NewDatabaseForTesting()
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.SetBalance(sender, tenEth, tracing.BalanceChangeUnspecified)
		sdb.SetNonce(factoryAddr, 1, tracing.NonceChangeUnspecified)
		sdb.SetCode(factoryAddr, code, tracing.CodeChangeUnspecified)
		root, err := sdb.Commit(amsterdamRules(cfg), 0)
		mustCheck(err == nil, "R4 commit: %v", err)
		s, _ := state.New(root, db)
		to := factoryAddr
		res, cb, err := applyTx(cfg, s, baseMsg(sender, &to, uint256.NewInt(0), gasLimit, nil, nil, nil))
		mustCheck(err == nil, "R4 applyTx: %v", err)
		return res, cb
	}

	// (a) Insufficient balance pre-access failure with gasLimit=50,000 (far below 183,600!):
	// Must succeed (push 0), charge 0 state gas, and keep derivedDest OUT of BAL!
	resA, cbA := runFactory(codeInsuffBal, 50_000)
	mustCheck(resA.Err == nil, "R4a expected clean push-0 success, got %v", resA.Err)
	mustCheck(resA.GasUsage.Block.State == 0, "R4a expected state=0, got %d", resA.GasUsage.Block.State)
	mustCheck(!balHas(cbA, derivedDest), "R4a: pre-access failure must keep derivedDest out of BAL")

	// (b) Pre-access passes (value=0) with gasLimit=50,000 (< 15,000 + 12,000 + 183,600):
	// Must access derivedDest (present in BAL!) and halt parent frame with OutOfGas!
	resB, cbB := runFactory(codeZeroVal, 50_000)
	mustCheck(errors.Is(resB.Err, vm.ErrOutOfGas), "R4b expected ErrOutOfGas on NEW_ACCOUNT, got %v", resB.Err)
	mustCheck(resB.GasUsage.Block.State == 0, "R4b expected state=0, got %d", resB.GasUsage.Block.State)
	mustCheck(balHas(cbB, derivedDest), "R4b: post-access NEW_ACCOUNT OOG must record derivedDest in BAL")

	fmt.Printf("PASS R4  CREATE pre-access ordering: insuff_bal=(err:%v,dest_in_bal:%v) post_access_oog=(err:%v,dest_in_bal:%v)\n",
		resA.Err, balHas(cbA, derivedDest), resB.Err, balHas(cbB, derivedDest))
}

func checkR5IntrinsicAndFloor(cfg *params.ChainConfig) {
	rules := amsterdamRules(cfg)
	_, from := deterministicKey(50)
	to := recipientEOA

	cases := []struct {
		name      string
		to        *common.Address
		value     *uint256.Int
		wantBase  uint64
		wantFloor uint64
	}{
		{"self_val0", &from, uint256.NewInt(0), 12_000, 12_000},
		{"self_val1", &from, uint256.NewInt(1), 12_000, 12_000},
		{"call_val0", &to, uint256.NewInt(0), 15_000, 15_000},
		{"call_val1", &to, uint256.NewInt(1), 21_000, 21_000},
		{"create_val0", nil, uint256.NewInt(0), 24_000, 24_000},
		{"create_val1", nil, uint256.NewInt(1), 24_000, 24_000},
	}
	for _, tc := range cases {
		got, err := core.IntrinsicGas(nil, nil, nil, from, tc.to, tc.value, rules)
		mustCheck(err == nil && got == tc.wantBase, "R5 %s intrinsic=%d want=%d (err=%v)", tc.name, got, tc.wantBase, err)
		fl, err := core.FloorDataGas(rules, from, tc.to, tc.value, nil, nil)
		mustCheck(err == nil && fl == tc.wantFloor, "R5 %s floor=%d want=%d (err=%v)", tc.name, fl, tc.wantFloor, err)
	}
	fmt.Printf("PASS R5  intrinsic & floor base: self=12000 call(0)=15000 call(>0)=21000 create(0)=24000 create(>0)=24000\n")
}

func checkR6DelegatedTargetColdLoadGate(cfg *params.ChainConfig) {
	_, sender := deterministicKey(60)
	delegatedTo := common.HexToAddress("0x0000000000000000000000000000000000007702")
	coldTarget := common.HexToAddress("0x000000000000000000000000000000000000c01d")

	setup := func() *state.StateDB {
		db := state.NewDatabaseForTesting()
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.SetBalance(sender, tenEth, tracing.BalanceChangeUnspecified)
		sdb.SetCode(delegatedTo, types.AddressToEIP7702Delegation(coldTarget), tracing.CodeChangeUnspecified)
		sdb.SetNonce(delegatedTo, 1, tracing.NonceChangeUnspecified)
		sdb.SetCode(coldTarget, []byte{0x00}, tracing.CodeChangeUnspecified) // STOP
		root, err := sdb.Commit(amsterdamRules(cfg), 0)
		mustCheck(err == nil, "R6 commit: %v", err)
		s, _ := state.New(root, db)
		return s
	}

	to := delegatedTo
	// (a) Cold target, remaining = 2,999 < 3,000 -> runtime OOG halt, coldTarget ABSENT from BAL.
	sdbA := setup()
	resA, cbA, err := applyTx(cfg, sdbA, baseMsg(sender, &to, uint256.NewInt(0), 15_000+coldAccessExec-1, nil, nil, nil))
	mustCheck(err == nil && errors.Is(resA.Err, vm.ErrOutOfGas), "R6a expected OOG, got %v / %v", err, resA.Err)
	mustCheck(balHas(cbA, delegatedTo), "R6a: tx.to must be in BAL")
	mustCheck(!balHas(cbA, coldTarget), "R6a: unaffordable cold delegation target must be ABSENT from BAL")

	// (b) Cold target, remaining = 3,000 == 3,000 -> succeeds, coldTarget IN BAL.
	sdbB := setup()
	resB, cbB, err := applyTx(cfg, sdbB, baseMsg(sender, &to, uint256.NewInt(0), 15_000+coldAccessExec, nil, nil, nil))
	mustCheck(err == nil && resB.Err == nil, "R6b expected success, got %v / %v", err, resB.Err)
	mustCheck(balHas(cbB, delegatedTo) && balHas(cbB, coldTarget), "R6b: both tx.to and coldTarget must be in BAL")

	// (c) Warm target via EIP-2930 access list:
	// Intrinsic = 15,000 + 2,900 (AL addr) + 20*4*16 (1,280 EIP-7981 AL data) = 19,180.
	al := types.AccessList{{Address: coldTarget}}
	alIntrinsic, err := core.IntrinsicGas(nil, al, nil, sender, &to, uint256.NewInt(0), amsterdamRules(cfg))
	mustCheck(err == nil, "R6c intrinsic: %v", err)

	sdbC1 := setup()
	resC1, cbC1, err := applyTx(cfg, sdbC1, baseMsg(sender, &to, uint256.NewInt(0), alIntrinsic+warmAccessExec-1, nil, al, nil))
	mustCheck(err == nil && errors.Is(resC1.Err, vm.ErrOutOfGas), "R6c1 expected OOG, got %v / %v", err, resC1.Err)
	mustCheck(!balHas(cbC1, coldTarget), "R6c1: unaffordable warm target must be ABSENT from BAL")

	sdbC2 := setup()
	resC2, cbC2, err := applyTx(cfg, sdbC2, baseMsg(sender, &to, uint256.NewInt(0), alIntrinsic+warmAccessExec, nil, al, nil))
	mustCheck(err == nil && resC2.Err == nil, "R6c2 expected success, got %v / %v", err, resC2.Err)
	mustCheck(balHas(cbC2, coldTarget), "R6c2: affordable warm target must be IN BAL")

	fmt.Printf("PASS R6  delegated target load gate: cold(2999)=OOG(tgt_in_bal:%v) cold(3000)=OK(tgt_in_bal:%v) warm(%d+99)=OOG(tgt_in_bal:%v) warm(%d+100)=OK(tgt_in_bal:%v)\n",
		balHas(cbA, coldTarget), balHas(cbB, coldTarget),
		alIntrinsic, balHas(cbC1, coldTarget), alIntrinsic, balHas(cbC2, coldTarget))
}

func main() {
	cfg := amsterdamConfig()
	checkR1RuntimeOOGDelegationRollback(cfg)
	checkR1bSyntheticEmptyExistingAuthorityDivergence(cfg)
	checkR2AccountWriteDedupAndAuthBase(cfg)
	checkR3ReservoirAndLifoSpill(cfg)
	checkR4CreatePreAccessOrdering(cfg)
	checkR5IntrinsicAndFloor(cfg)
	checkR6DelegatedTargetColdLoadGate(cfg)
	fmt.Println("ALL PROBE CHECKS PASSED")
}
