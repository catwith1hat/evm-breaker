//go:build ignore

// items/166/probe/check_coinbase_in_bal.go — live geth probe for item #166
// (EIP-7928 Last Call coinbase inclusion semantics on Amsterdam).
//
// Updated 2026-12-13 for go-ethereum v1.17.11-40-gd8087aba2 and EIP-7928 Last
// Call (`vendor/EIPs/EIPS/eip-7928.md:242, 261`):
//
//   * Every block with >= 1 user transaction MUST include the coinbase address
//     in `AccountChanges`, even when `priority_fee == 0` or `gas_price == 0`,
//     with NO `balance_changes` entry for zero-tip indices.
//   * Empty blocks (0 user transactions, pre/post system calls only) MUST NOT,
//     by themselves, include the coinbase address.
//
// Cases:
//   C1: Single user tx with priority_fee = 0 (base_fee = 7) -> coinbase IN BAL, 0 balance changes.
//   C2: Single user tx with gas_price = 0 (base_fee = 0) -> coinbase IN BAL, 0 balance changes.
//   C3: Single user tx with priority_fee = 1 (base_fee = 7) -> coinbase IN BAL, 1 balance change at index 1.
//   C4: Empty block (0 user txs, PreExecution + PostExecution) -> coinbase NOT in BAL.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run ../../items/166/probe/check_coinbase_in_bal.go
package main

import (
	"context"
	"crypto/ecdsa"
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

const senderHexKey = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"

func makeChainConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	now := uint64(1700000000)
	cfg.ShanghaiTime = &now
	cfg.CancunTime = &now
	cfg.PragueTime = &now
	cfg.OsakaTime = &now
	cfg.AmsterdamTime = &now
	cfg.BogotaTime = nil
	return &cfg
}

func makeState(cfg *params.ChainConfig, sender common.Address) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	balance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(sender, balance, tracing.BalanceChangeUnspecified)
	// Minimal STOP code at system contracts so PostExecution succeeds on empty block.
	for _, addr := range []common.Address{
		params.BeaconRootsAddress,
		params.HistoryStorageAddress,
		params.WithdrawalQueueAddress,
		params.ConsolidationQueueAddress,
		params.BuilderDepositAddress,
		params.BuilderExitAddress,
	} {
		sdb.SetCode(addr, []byte{0x00}, tracing.CodeChangeUnspecified)
		sdb.SetNonce(addr, 1, tracing.NonceChangeUnspecified)
	}
	rules := cfg.Rules(big.NewInt(0), true, 1700000000)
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

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig, coinbase common.Address, baseFee *big.Int) *vm.EVM {
	now := uint64(1700000000)
	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		Coinbase:         coinbase,
		BlockNumber:      big.NewInt(1),
		Time:             now,
		Difficulty:       new(big.Int),
		GasLimit:         30_000_000,
		BaseFee:          baseFee,
		Random:           &common.Hash{},
		BlobBaseFee:      big.NewInt(1),
		CostPerStateByte: params.CostPerStateByte,
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func signTx(key *ecdsa.PrivateKey, cfg *params.ChainConfig, nonce uint64, tipCap, feeCap *big.Int) *types.Transaction {
	to := common.HexToAddress("0x00000000000000000000000000000000000000ff")
	signer := types.MakeSigner(cfg, big.NewInt(1), 1700000000)
	signed, err := types.SignNewTx(key, signer, &types.DynamicFeeTx{
		ChainID:   cfg.ChainID,
		Nonce:     nonce,
		GasTipCap: tipCap,
		GasFeeCap: feeCap,
		Gas:       50_000,
		To:        &to,
		Value:     big.NewInt(0),
	})
	if err != nil {
		panic(err)
	}
	return signed
}

func findAccount(list *bal.BlockAccessList, addr common.Address) *bal.AccountAccess {
	for i := range *list {
		if (*list)[i].Address == addr {
			return &(*list)[i]
		}
	}
	return nil
}

func runSingleTx(cfg *params.ChainConfig, key *ecdsa.PrivateKey, sender, coinbase common.Address, baseFee, tipCap, feeCap *big.Int) *bal.BlockAccessList {
	now := uint64(1700000000)
	blockNum := big.NewInt(1)
	sdb := makeState(cfg, sender)
	evm := makeEVM(sdb, cfg, coinbase, baseFee)
	defer evm.Release()

	tx := signTx(key, cfg, 0, tipCap, feeCap)
	signer := types.MakeSigner(cfg, blockNum, now)
	msg, err := core.TransactionToMessage(tx, signer, baseFee)
	if err != nil {
		panic(err)
	}
	gp := core.NewGasPool(30_000_000)
	sdb.SetTxContext(tx.Hash(), 0, 1)
	_, txBAL, err := core.ApplyTransactionWithEVM(context.Background(), msg, gp, sdb, blockNum, common.Hash{}, now, tx, evm)
	if err != nil {
		panic(err)
	}
	blockBAL := bal.NewConstructionBlockAccessList()
	blockBAL.Merge(txBAL)
	enc := blockBAL.ToEncodingObj()
	if err := enc.Validate(30_000_000, 1); err != nil {
		panic(err)
	}
	return enc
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

	cfg := makeChainConfig()
	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	coinbase := common.HexToAddress("0x0000000000000000000000000000000000000001")

	// C1: priority_fee = 0, base_fee = 7
	bal1 := runSingleTx(cfg, key, sender, coinbase, big.NewInt(7), big.NewInt(0), big.NewInt(7))
	cb1 := findAccount(bal1, coinbase)
	check("C1: sender in BAL", findAccount(bal1, sender) != nil)
	check("C1: coinbase in BAL on priority_fee=0 (EIP-7928 Last Call)", cb1 != nil)
	check("C1: coinbase has 0 balanceChanges", cb1 != nil && len(cb1.BalanceChanges) == 0)
	check("C1: coinbase has 0 nonce/code/storage entries",
		cb1 != nil && len(cb1.NonceChanges) == 0 && len(cb1.CodeChanges) == 0 && len(cb1.StorageChanges) == 0 && len(cb1.StorageReads) == 0)

	// C2: gas_price = 0, base_fee = 0
	bal2 := runSingleTx(cfg, key, sender, coinbase, big.NewInt(0), big.NewInt(0), big.NewInt(0))
	cb2 := findAccount(bal2, coinbase)
	check("C2: coinbase in BAL on gas_price=0 / base_fee=0", cb2 != nil)
	check("C2: coinbase has 0 balanceChanges on gas_price=0", cb2 != nil && len(cb2.BalanceChanges) == 0)

	// C3: priority_fee = 1, base_fee = 7
	bal3 := runSingleTx(cfg, key, sender, coinbase, big.NewInt(7), big.NewInt(1), big.NewInt(8))
	cb3 := findAccount(bal3, coinbase)
	check("C3: coinbase in BAL on priority_fee=1", cb3 != nil)
	check("C3: coinbase has 1 balanceChange at index 1",
		cb3 != nil && len(cb3.BalanceChanges) == 1 && cb3.BalanceChanges[0].BlockAccessIndex == 1)

	// C4: Empty block (0 user txs, PreExecution + PostExecution only)
	now := uint64(1700000000)
	blockNum := big.NewInt(1)
	sdb4 := makeState(cfg, sender)
	evm4 := makeEVM(sdb4, cfg, coinbase, big.NewInt(7))
	defer evm4.Release()
	blockBAL4 := bal.NewConstructionBlockAccessList()
	beaconRoot := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
	blockBAL4.Merge(core.PreExecution(context.Background(), &beaconRoot, &types.Header{Number: big.NewInt(0)}, cfg, evm4, blockNum, now))
	_, postBAL4, err := core.PostExecution(context.Background(), cfg, blockNum, now, nil, nil, evm4, 1)
	if err != nil {
		panic(err)
	}
	blockBAL4.Merge(postBAL4)
	enc4 := blockBAL4.ToEncodingObj()
	if err := enc4.Validate(30_000_000, 0); err != nil {
		panic(err)
	}
	check("C4: empty block excludes coinbase from BAL", findAccount(enc4, coinbase) == nil)

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
