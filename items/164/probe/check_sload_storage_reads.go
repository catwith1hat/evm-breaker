//go:build ignore

// items/164/probe/check_sload_storage_reads.go — live geth probe
// for item #164 (EIP-7928 BAL recording model: SLOAD-only storage reads
// and accessed-but-unchanged accounts).
//
// Updated 2026-12-13 for go-ethereum v1.17.11-40-gd8087aba2 (StateDB
// Finalise/Commit take params.Rules, SetTxContext takes blockAccessIndex,
// ApplyTransactionWithEVM returns (*types.Receipt, *bal.ConstructionBlockAccessList, error)).
//
// EIP-7928 §"Recording Semantics by Change Type / Storage":
//
//   Reads include:
//     - Slots accessed via SLOAD that are not written.
//     - Slots written with unchanged values (no-op SSTORE).
//
// EIP-7928 §"Edge Cases (Normative)" / "Exceptional halts":
//   State changes from a reverted call are discarded, but accessed
//   addresses and read storage keys MUST remain in the BAL.
//
// Scenarios:
//
//   C1  Minimum SLOAD probe (F1):
//        Contract C bytecode = PUSH1 0; SLOAD; POP; STOP
//        Expected: C in BAL with storageReads=[0x0], storageChanges=[].
//   C2  Multi-slot SLOAD probe (F3-shrunk):
//        Contract C reads slots 0, 1, 2 via SLOAD.
//        Expected: C in BAL with storageReads=[0x0, 0x1, 0x2], storageChanges=[].
//   C3  Account-level negative control (F5):
//        Contract C bytecode = PUSH20 B; BALANCE; POP; STOP.
//        Expected: B in BAL with empty storageReads/storageChanges/balance/nonce/code.
//   C4  No-op SSTORE (F2):
//        Contract C bytecode = PUSH1 0; PUSH1 0; SSTORE; STOP (slot 0 starts 0).
//        Expected: C in BAL with storageReads=[0x0], storageChanges=[].
//   C5  Reverted SSTORE (Question #4):
//        Contract C bytecode = PUSH1 1; PUSH1 0; SSTORE; PUSH1 0; PUSH1 0; REVERT.
//        Expected: tx reverts; C in BAL with storageReads=[0x0], storageChanges=[].
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/164/probe/check_sload_storage_reads.go
package main

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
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

// PUSH1 0; SLOAD; POP; STOP — 5 bytes.
var bytecodeSloadOne = []byte{0x60, 0x00, 0x54, 0x50, 0x00}

// PUSH1 0; SLOAD; POP;
// PUSH1 1; SLOAD; POP;
// PUSH1 2; SLOAD; POP;
// STOP                — 13 bytes.
var bytecodeSloadThree = []byte{
	0x60, 0x00, 0x54, 0x50,
	0x60, 0x01, 0x54, 0x50,
	0x60, 0x02, 0x54, 0x50,
	0x00,
}

// PUSH1 0; PUSH1 0; SSTORE; STOP — 6 bytes (no-op write on zero slot 0).
var bytecodeSstoreNoop = []byte{0x60, 0x00, 0x60, 0x00, 0x55, 0x00}

// PUSH1 1; PUSH1 0; SSTORE; PUSH1 0; PUSH1 0; REVERT — 10 bytes.
var bytecodeSstoreRevert = []byte{
	0x60, 0x01, 0x60, 0x00, 0x55,
	0x60, 0x00, 0x60, 0x00, 0xfd,
}

// PUSH20 <target>; BALANCE; POP; STOP — 24 bytes.
func bytecodeBalanceProbe(target common.Address) []byte {
	out := []byte{0x73}
	out = append(out, target.Bytes()...)
	out = append(out, 0x31, 0x50, 0x00)
	return out
}

func mkState(cfg *params.ChainConfig, sender common.Address, contracts map[common.Address][]byte, extras []common.Address) *state.StateDB {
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

	for addr, code := range contracts {
		sdb.SetCode(addr, code, tracing.CodeChangeUnspecified)
		sdb.SetNonce(addr, 1, tracing.NonceChangeUnspecified)
	}
	for _, addr := range extras {
		sdb.AddBalance(addr, uint256.NewInt(0), tracing.BalanceChangeUnspecified)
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

func makeChainConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	now := uint64(1700000000)
	cfg.AmsterdamTime = &now
	cfg.OsakaTime = &now
	cfg.PragueTime = &now
	cfg.CancunTime = &now
	cfg.ShanghaiTime = &now
	cfg.BogotaTime = nil
	return &cfg
}

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig) *vm.EVM {
	now := uint64(1700000000)
	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		Coinbase:         common.HexToAddress("0x" + strings.Repeat("00", 19) + "01"),
		BlockNumber:      new(big.Int).SetUint64(1),
		Time:             now,
		Difficulty:       new(big.Int),
		GasLimit:         30_000_000,
		BaseFee:          new(big.Int).SetUint64(7),
		Random:           &common.Hash{},
		BlobBaseFee:      new(big.Int).SetUint64(1),
		CostPerStateByte: params.CostPerStateByte,
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func signCallTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       500_000,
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

func runTx(sdb *state.StateDB, cfg *params.ChainConfig, tx *types.Transaction) (*types.Receipt, *bal.BlockAccessList, string) {
	evm := makeEVM(sdb, cfg)
	gp := core.NewGasPool(30_000_000)
	now := uint64(1700000000)
	signer := types.MakeSigner(cfg, big.NewInt(1), now)
	msg, err := core.TransactionToMessage(tx, signer, big.NewInt(7))
	if err != nil {
		panic(err)
	}
	sdb.SetTxContext(tx.Hash(), 0, 1)
	receipt, cbal, err := core.ApplyTransactionWithEVM(
		context.Background(), msg, gp, sdb,
		big.NewInt(1), common.Hash{}, now,
		tx, evm,
	)
	if err != nil {
		panic(fmt.Errorf("apply error: %w", err))
	}
	enc := cbal.ToEncodingObj()
	raw, err := json.MarshalIndent(enc, "", "  ")
	if err != nil {
		panic(err)
	}
	return receipt, enc, string(raw)
}

func findAccount(enc *bal.BlockAccessList, addr common.Address) *bal.AccountAccess {
	for i := range *enc {
		if (*enc)[i].Address == addr {
			return &(*enc)[i]
		}
	}
	return nil
}

func hasReadSlot(acc *bal.AccountAccess, slot uint64) bool {
	if acc == nil {
		return false
	}
	want := uint256.NewInt(slot)
	for _, s := range acc.StorageReads {
		if s.Eq(want) {
			return true
		}
	}
	return false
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
	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	contractC := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	contractB := common.HexToAddress("0x000000000000000000000000000000000000beef")

	fmt.Printf("Setup:\n  sender     = %s\n  contract C = %s\n  account B  = %s\n\n",
		sender.Hex(), contractC.Hex(), contractB.Hex())

	// ── C1: minimum SLOAD probe (F1). ──
	fmt.Println("=== C1: SLOAD slot 0 (minimum reproducer, F1) ===")
	{
		sdb := mkState(cfg, sender, map[common.Address][]byte{
			contractC: bytecodeSloadOne,
		}, nil)
		tx := signCallTx(key, chainID, 0, contractC)
		receipt, enc, js := runTx(sdb, cfg, tx)
		fmt.Println(js)
		acc := findAccount(enc, contractC)
		check("tx succeeded", receipt.Status == types.ReceiptStatusSuccessful)
		check("C in BAL", acc != nil)
		check("C has 1 storageRead", acc != nil && len(acc.StorageReads) == 1)
		check("C storageReads contains slot 0", hasReadSlot(acc, 0))
		check("C has NO storageChanges", acc != nil && len(acc.StorageChanges) == 0)
	}
	fmt.Println()

	// ── C2: multi-slot SLOAD probe (F3-shrunk). ──
	fmt.Println("=== C2: SLOAD slots 0, 1, 2 (multi-slot, F3) ===")
	{
		sdb := mkState(cfg, sender, map[common.Address][]byte{
			contractC: bytecodeSloadThree,
		}, nil)
		tx := signCallTx(key, chainID, 0, contractC)
		receipt, enc, js := runTx(sdb, cfg, tx)
		fmt.Println(js)
		acc := findAccount(enc, contractC)
		check("tx succeeded", receipt.Status == types.ReceiptStatusSuccessful)
		check("C in BAL", acc != nil)
		check("C has 3 storageReads", acc != nil && len(acc.StorageReads) == 3)
		check("C storageReads contains slot 0", hasReadSlot(acc, 0))
		check("C storageReads contains slot 1", hasReadSlot(acc, 1))
		check("C storageReads contains slot 2", hasReadSlot(acc, 2))
		check("C has NO storageChanges", acc != nil && len(acc.StorageChanges) == 0)
	}
	fmt.Println()

	// ── C3: account-level negative control (F5). ──
	fmt.Println("=== C3: BALANCE on account B (account-level inclusion control, F5) ===")
	{
		sdb := mkState(cfg, sender, map[common.Address][]byte{
			contractC: bytecodeBalanceProbe(contractB),
		}, []common.Address{contractB})
		tx := signCallTx(key, chainID, 0, contractC)
		receipt, enc, js := runTx(sdb, cfg, tx)
		fmt.Println(js)
		accB := findAccount(enc, contractB)
		check("tx succeeded", receipt.Status == types.ReceiptStatusSuccessful)
		check("B in BAL (account-level inclusion required)", accB != nil)
		check("B has NO storageReads", accB != nil && len(accB.StorageReads) == 0)
		check("B has NO storageChanges", accB != nil && len(accB.StorageChanges) == 0)
		check("B has NO balanceChanges", accB != nil && len(accB.BalanceChanges) == 0)
		check("B has NO nonceChanges", accB != nil && len(accB.NonceChanges) == 0)
		check("B has NO codeChanges", accB != nil && len(accB.CodeChanges) == 0)
	}
	fmt.Println()

	// ── C4: no-op SSTORE (F2). ──
	fmt.Println("=== C4: No-op SSTORE 0->0 on slot 0 (F2) ===")
	{
		sdb := mkState(cfg, sender, map[common.Address][]byte{
			contractC: bytecodeSstoreNoop,
		}, nil)
		tx := signCallTx(key, chainID, 0, contractC)
		receipt, enc, js := runTx(sdb, cfg, tx)
		fmt.Println(js)
		acc := findAccount(enc, contractC)
		check("tx succeeded", receipt.Status == types.ReceiptStatusSuccessful)
		check("C in BAL", acc != nil)
		check("C has 1 storageRead (demoted no-op SSTORE)", acc != nil && len(acc.StorageReads) == 1)
		check("C storageReads contains slot 0", hasReadSlot(acc, 0))
		check("C has NO storageChanges", acc != nil && len(acc.StorageChanges) == 0)
	}
	fmt.Println()

	// ── C5: reverted SSTORE (Question #4). ──
	fmt.Println("=== C5: SSTORE 0->1 then REVERT on slot 0 (Question #4) ===")
	{
		sdb := mkState(cfg, sender, map[common.Address][]byte{
			contractC: bytecodeSstoreRevert,
		}, nil)
		tx := signCallTx(key, chainID, 0, contractC)
		receipt, enc, js := runTx(sdb, cfg, tx)
		fmt.Println(js)
		acc := findAccount(enc, contractC)
		check("tx reverted", receipt.Status == types.ReceiptStatusFailed)
		check("C in BAL", acc != nil)
		check("C has 1 storageRead (reverted SSTORE preserved as read)", acc != nil && len(acc.StorageReads) == 1)
		check("C storageReads contains slot 0", hasReadSlot(acc, 0))
		check("C has NO storageChanges", acc != nil && len(acc.StorageChanges) == 0)
	}
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
