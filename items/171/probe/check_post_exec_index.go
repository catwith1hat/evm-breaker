//go:build ignore

// items/171/probe/check_post_exec_index.go — live geth probe for item #171
// (EIP-7928 post-execution BAL index assignment: pre=0, txs=1..n, post=n+1).
//
// Updated 2026-12-13 for go-ethereum v1.17.11-40-gd8087aba2 (replacing the
// removed May 2026 ConstructionBlockAccessList.Add*Mutations API with real
// core.PreExecution, core.ApplyTransactionWithEVM, and core.PostExecution
// execution covering EIP-4788, EIP-2935, EIP-4895 withdrawals, EIP-7002,
// EIP-7251, and EIP-8282 builder deposit/exit system calls).
//
// EIP-7928 §"BlockAccessIndex Assignment" & §"Edge Cases (Normative)":
//
//   * 0       for pre-execution system contract calls (EIP-4788, EIP-2935).
//   * 1 ... n for transactions (in block order).
//   * n + 1   for post-execution withdrawals & system contract calls
//             (EIP-4895, EIP-7002, EIP-7251, EIP-8282).
//
// Cases:
//
//   C1  n=1 user tx + pre-exec + post-exec (F1):
//        pre=0, tx0=1, withdrawal & EIP-7002/7251/8282 = 2 (= n+1).
//   C2  n=0 user txs + pre-exec + post-exec (F2 minimum reproducer):
//        pre=0, withdrawal & EIP-7002/7251/8282 = 1 (= 0+1; distinct from 0).
//   C3  n=5 user txs + pre-exec + post-exec (F4 sweep):
//        pre=0, txs=1..5, withdrawal & EIP-7002/7251/8282 = 6 (= 5+1).
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && GOCACHE=/tmp/gocache go run \
//     ../../items/171/probe/check_post_exec_index.go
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

// Minimal system-contract stub: PUSH1 0x42; PUSH1 0x00; SSTORE; STOP.
// Writes slot 0 = 0x42 and returns empty output so PostExecution succeeds
// while producing a deterministic storage change observable in the BAL.
var stubSystemContractCode = []byte{0x60, 0x42, 0x60, 0x00, 0x55, 0x00}

func addrFor(suffix byte) common.Address {
	var a common.Address
	a[19] = suffix
	return a
}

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
	bigBalance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(sender, bigBalance, tracing.BalanceChangeUnspecified)

	// Deploy stub bytecode at all Amsterdam pre- and post-execution system contracts.
	sysAddrs := []common.Address{
		params.BeaconRootsAddress,
		params.HistoryStorageAddress,
		params.WithdrawalQueueAddress,
		params.ConsolidationQueueAddress,
		params.BuilderDepositAddress,
		params.BuilderExitAddress,
	}
	for _, addr := range sysAddrs {
		sdb.SetCode(addr, stubSystemContractCode, tracing.CodeChangeUnspecified)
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

func runScenario(
	cfg *params.ChainConfig,
	key *ecdsa.PrivateKey,
	sender common.Address,
	txRecipients []common.Address,
	withdrawalAddr common.Address,
) (*bal.BlockAccessList, error) {
	now := uint64(1700000000)
	blockNum := big.NewInt(1)
	gasLimit := uint64(30_000_000)
	sdb := makeState(cfg, sender)

	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		Coinbase:         addrFor(0xc0),
		BlockNumber:      blockNum,
		Time:             now,
		Difficulty:       new(big.Int),
		GasLimit:         gasLimit,
		BaseFee:          big.NewInt(7),
		Random:           &common.Hash{},
		BlobBaseFee:      big.NewInt(1),
		CostPerStateByte: params.CostPerStateByte,
	}
	evm := vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
	defer evm.Release()

	blockBAL := bal.NewConstructionBlockAccessList()

	// 1. Pre-execution system calls (EIP-4788 + EIP-2935) -> index 0.
	beaconRoot := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
	parent := &types.Header{Number: big.NewInt(0)}
	blockBAL.Merge(core.PreExecution(context.Background(), &beaconRoot, parent, cfg, evm, blockNum, now))

	// 2. User transactions 0..n-1 -> indices 1..n.
	signer := types.MakeSigner(cfg, blockNum, now)
	gp := core.NewGasPool(gasLimit)
	var allLogs []*types.Log
	for i, to := range txRecipients {
		tx, err := types.SignNewTx(key, signer, &types.DynamicFeeTx{
			ChainID:   cfg.ChainID,
			Nonce:     uint64(i),
			GasTipCap: big.NewInt(1),
			GasFeeCap: big.NewInt(20),
			Gas:       500_000,
			To:        &to,
			Value:     big.NewInt(100),
		})
		if err != nil {
			return nil, fmt.Errorf("sign tx %d: %w", i, err)
		}
		msg, err := core.TransactionToMessage(tx, signer, blockCtx.BaseFee)
		if err != nil {
			return nil, fmt.Errorf("tx %d to msg: %w", i, err)
		}
		sdb.SetTxContext(tx.Hash(), i, uint32(i+1))
		receipt, txBAL, err := core.ApplyTransactionWithEVM(context.Background(), msg, gp, sdb, blockNum, common.Hash{}, now, tx, evm)
		if err != nil {
			return nil, fmt.Errorf("apply tx %d: %w", i, err)
		}
		if receipt.Status != types.ReceiptStatusSuccessful {
			return nil, fmt.Errorf("tx %d reverted (gasUsed=%d)", i, receipt.GasUsed)
		}
		allLogs = append(allLogs, receipt.Logs...)
		blockBAL.Merge(txBAL)
	}

	// 3. Post-execution (EIP-4895 withdrawals + EIP-7002 + EIP-7251 + EIP-8282) -> index n+1.
	withdrawals := types.Withdrawals{
		&types.Withdrawal{Index: 0, Validator: 1, Address: withdrawalAddr, Amount: 100},
	}
	postIndex := uint32(len(txRecipients) + 1)
	_, postBAL, err := core.PostExecution(context.Background(), cfg, blockNum, now, allLogs, withdrawals, evm, postIndex)
	if err != nil {
		return nil, fmt.Errorf("post-execution: %w", err)
	}
	blockBAL.Merge(postBAL)

	enc := blockBAL.ToEncodingObj()
	if err := enc.Validate(gasLimit, len(txRecipients)); err != nil {
		return nil, fmt.Errorf("BAL validate: %w", err)
	}
	return enc, nil
}

func findAccount(list *bal.BlockAccessList, addr common.Address) *bal.AccountAccess {
	for i := range *list {
		if (*list)[i].Address == addr {
			return &(*list)[i]
		}
	}
	return nil
}

func storageWriteIndicesForSlot0(aa *bal.AccountAccess) []uint32 {
	if aa == nil {
		return nil
	}
	var out []uint32
	for _, sc := range aa.StorageChanges {
		if sc.Slot.IsZero() {
			for _, w := range sc.SlotChanges {
				out = append(out, w.BlockAccessIndex)
			}
		}
	}
	return out
}

func balanceChangeIndices(aa *bal.AccountAccess) []uint32 {
	if aa == nil {
		return nil
	}
	out := make([]uint32, 0, len(aa.BalanceChanges))
	for _, bc := range aa.BalanceChanges {
		out = append(out, bc.BlockAccessIndex)
	}
	return out
}

func main() {
	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	cfg := makeChainConfig()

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

	verifyPhaseIndices := func(label string, txRecipients []common.Address) {
		fmt.Printf("=== %s ===\n", label)
		withdrawalAddr := addrFor(0xff)
		enc, err := runScenario(cfg, key, sender, txRecipients, withdrawalAddr)
		if err != nil {
			fmt.Printf("    FAIL  scenario execution error: %v\n", err)
			failures++
			checks++
			return
		}
		n := uint32(len(txRecipients))
		expectedPost := n + 1

		// Pre-execution contracts: EIP-4788 & EIP-2935 must write slot 0 at index 0.
		for _, pair := range []struct {
			name string
			addr common.Address
		}{
			{"EIP-4788 beacon roots", params.BeaconRootsAddress},
			{"EIP-2935 history storage", params.HistoryStorageAddress},
		} {
			got := storageWriteIndicesForSlot0(findAccount(enc, pair.addr))
			check(fmt.Sprintf("%s slot 0 written at index 0 (got %v)", pair.name, got),
				len(got) == 1 && got[0] == 0)
		}

		// User transaction recipients: tx i (0-indexed) must record balance change at i+1.
		for i, to := range txRecipients {
			expected := uint32(i + 1)
			got := balanceChangeIndices(findAccount(enc, to))
			check(fmt.Sprintf("tx %d recipient balanceChange at index %d (got %v)", i, expected, got),
				len(got) == 1 && got[0] == expected)
		}

		// Post-execution EIP-4895 withdrawal must record balance change at n+1.
		gotW := balanceChangeIndices(findAccount(enc, withdrawalAddr))
		check(fmt.Sprintf("EIP-4895 withdrawal balanceChange at index %d (= n+1) (got %v)", expectedPost, gotW),
			len(gotW) == 1 && gotW[0] == expectedPost)

		// Post-execution system contracts: EIP-7002, EIP-7251, EIP-8282 deposit & exit must write slot 0 at n+1.
		for _, pair := range []struct {
			name string
			addr common.Address
		}{
			{"EIP-7002 withdrawal queue", params.WithdrawalQueueAddress},
			{"EIP-7251 consolidation queue", params.ConsolidationQueueAddress},
			{"EIP-8282 builder deposit queue", params.BuilderDepositAddress},
			{"EIP-8282 builder exit queue", params.BuilderExitAddress},
		} {
			got := storageWriteIndicesForSlot0(findAccount(enc, pair.addr))
			check(fmt.Sprintf("%s slot 0 written at index %d (= n+1) (got %v)", pair.name, expectedPost, got),
				len(got) == 1 && got[0] == expectedPost)
		}
		fmt.Println()
	}

	verifyPhaseIndices("C1: n=1 user tx + pre-exec + post-exec (F1)", []common.Address{addrFor(0xb0)})
	verifyPhaseIndices("C2: n=0 user txs + pre-exec + post-exec (F2 minimum reproducer)", nil)
	verifyPhaseIndices("C3: n=5 user txs + pre-exec + post-exec (F4 sweep)", []common.Address{
		addrFor(0xb0), addrFor(0xb1), addrFor(0xb2), addrFor(0xb3), addrFor(0xb4),
	})

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
