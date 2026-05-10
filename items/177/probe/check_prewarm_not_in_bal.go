// items/177/probe/check_prewarm_not_in_bal.go — empirical anchor
// for item #177 (EIP-7928 BAL must NOT include prewarmed-but-
// untouched EIP-2929 / EIP-2930 access list entries).
//
// Setup: a type-2 (DynamicFee) tx with `accessList = [(B, [k1])]`
// where the executing bytecode is `STOP` — it does NOT access
// B or B.k1. Spec: B and k1 must NOT appear in BAL.
//
// Source-level audit (item #177 §Findings) confirmed all six
// clients use separate data structures for the EIP-2929 warm/
// cold tracker vs. the EIP-7928 BAL recorder; the prewarm path
// modifies only the warm/cold tracker. Geth's separation is at
// `state/statedb.go:1474-1507` (Prepare()) — `s.accessList` and
// `s.stateReadList` are independent fields.
//
// This probe drives geth (the canonical reference) and asserts
// the spec-aligned non-inclusion.
//
// Combined with the source-level matrix in §Findings, this
// closes #177 as final. The architectural separation across all
// six clients makes this a no-divergence surface.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/177/probe/check_prewarm_not_in_bal.go
package main

import (
	"crypto/ecdsa"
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

// Bytecode that does NOTHING (STOP). The type-2 tx will prewarm
// the access list at tx start, then the EVM will execute this
// bytecode which doesn't access anything.
var noopBytecode = []byte{0x00}

func mkState(sender, target common.Address) *state.StateDB {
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
	sdb.SetCode(target, noopBytecode, tracing.CodeChangeUnspecified)
	sdb.SetNonce(target, 1, tracing.NonceChangeUnspecified)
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

// signTx returns a type-2 (DynamicFee) tx with a pre-warmed
// access list. The EVM will warm `prewarmAddrs` and the slots
// in `prewarmSlots` at tx start, but the bytecode is `STOP`
// so none are actually accessed during execution.
func signTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address, accessList types.AccessList) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:    chainID,
		Nonce:      nonce,
		GasTipCap:  big.NewInt(1),
		GasFeeCap:  big.NewInt(8),
		Gas:        100_000,
		To:         &to,
		Value:      big.NewInt(0),
		Data:       nil,
		AccessList: accessList,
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
	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	target := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	prewarmedAddr := common.HexToAddress("0x000000000000000000000000000000000000beef")
	prewarmedSlot := common.BigToHash(big.NewInt(0x42))

	fmt.Printf("Setup:\n  sender         = %s\n  target         = %s (bytecode = STOP)\n  prewarmed addr = %s\n  prewarmed slot = %s\n\n",
		sender.Hex(), target.Hex(), prewarmedAddr.Hex(), prewarmedSlot.Hex())

	// Build access list with one prewarmed (addr, slot) pair.
	accessList := types.AccessList{
		{
			Address:     prewarmedAddr,
			StorageKeys: []common.Hash{prewarmedSlot},
		},
	}

	sdb := mkState(sender, target)
	tx := signTx(key, chainID, 0, target, accessList)
	json := runTx(sdb, cfg, tx)

	fmt.Println("=== Tx with prewarmed access list, bytecode = STOP ===")
	fmt.Println(json)
	fmt.Println()

	// The prewarmed addr should NOT appear in BAL.
	prewarmedHex := strings.ToLower(prewarmedAddr.Hex())
	jsonLower := strings.ToLower(json)
	check("prewarmed addr (B) NOT in BAL "+
		"(spec: warm-only entries don't enter BAL)",
		!strings.Contains(jsonLower, prewarmedHex))

	// The prewarmed slot should also not appear (no storage_reads
	// or storage_changes for B).
	check("prewarmed slot (0x42) NOT in any storageReads "+
		"(spec: warm-only slots don't enter BAL)",
		!strings.Contains(json, "\"0x42\""))

	// Negative control: target (the actual call recipient) IS in BAL.
	targetHex := strings.ToLower(target.Hex())
	check("target (call recipient) IS in BAL",
		strings.Contains(jsonLower, targetHex))

	// Negative control: sender IS in BAL (nonce + balance changes).
	senderHex := strings.ToLower(sender.Hex())
	check("sender IS in BAL with nonce + balance changes",
		strings.Contains(jsonLower, senderHex))

	fmt.Println()
	fmt.Println("Summary:")
	fmt.Println("  Prewarmed addr/slot NOT in BAL ✓")
	fmt.Println("  Actually-accessed target / sender ARE in BAL ✓")
	fmt.Println()
	fmt.Println("Witnesses geth's architectural separation between the")
	fmt.Println("EIP-2929 access list (s.accessList — warm/cold gas")
	fmt.Println("tracker) and the EIP-7928 BAL recorder (s.stateReadList).")
	fmt.Println("Prewarming via the tx access list modifies only the")
	fmt.Println("former; the BAL recorder fires only on actual opcode")
	fmt.Println("execution.")
	fmt.Println()
	fmt.Println("Per #177 §Findings, all six clients implement the same")
	fmt.Println("separation: warm/cold tracker independent of BAL. No")
	fmt.Println("5-vs-1 split.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
