// items/173/probe/check_noop_sstore.go — empirical anchor for
// item #173 (EIP-7928 net-zero filtering: a no-op SSTORE — write
// of the same value already in the slot — must demote to
// `storage_reads`, not `storage_changes`).
//
// Source-level audit (item #173 §Findings) found geth, besu,
// erigon, ethrex spec-aligned (demote to storage_reads); nethermind
// keeps the slot in storage_changes (per-index dedup ignores pre-tx
// baseline at `BlockAccessList.cs:478-517`); reth/revm omits the
// slot entirely (no `EvmState` entry for unchanged value, then
// `update_reads()` is never called by `commit()`).
//
// This probe drives geth (the canonical reference implementation)
// to witness the spec-aligned behaviour:
//
//   1. Deploy a contract C at `0xC0DE` with bytecode `PUSH1 5; PUSH1 0;
//      SSTORE; STOP` — a one-shot SSTORE 0 ← 5.
//   2. Seed the contract's slot 0 with the pre-tx value 5.
//      → The SSTORE will write 5 over an existing 5, which is a
//      "no-op write" per EIP-7928 §"Recording Semantics by Change
//      Type / Storage".
//   3. Submit a value=0 tx to C and run via `ApplyTransactionWithEVM`.
//   4. Inspect the resulting BAL JSON:
//        * C must be present.
//        * Slot 0 of C must be in `storageReads`, NOT
//          `storageChanges`.
//
// Combined with the source-level matrix in §Findings, this probe
// closes #173 as a spec-aligned-on-geth empirical (the divergent
// nethermind/reth observable is documented at the source level;
// reproducing it would require running each of those clients,
// which is the future-enhancement multi-client extension).
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/173/probe/check_noop_sstore.go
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
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

const senderHexKey = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"

// Contract bytecode: PUSH1 5, PUSH1 0, SSTORE, STOP.
// Stack order for SSTORE pops [loc, value], so we push value first
// then loc: `60 05` (PUSH1 5) `60 00` (PUSH1 0) `55` (SSTORE) `00` (STOP).
var contractBytecode = common.Hex2Bytes("6005600055" + "00")

func mkState(sender common.Address, contract common.Address, slot common.Hash, slotValue common.Hash) *state.StateDB {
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

	// Deploy the contract and seed its slot with the pre-tx value.
	sdb.SetCode(contract, contractBytecode, 0)
	sdb.SetNonce(contract, 1, 0)
	sdb.SetState(contract, slot, slotValue)
	// Commit the seeded slot so it becomes part of the "pre-tx" state
	// the BAL recorder reads from.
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

func signTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       100_000,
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
	chainID := cfg.ChainID
	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	contract := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	slot := common.BigToHash(big.NewInt(0))
	preValue := common.BigToHash(big.NewInt(5))

	// ── C1: SSTORE 5 to a slot already storing 5 (no-op) ──
	sdb := mkState(sender, contract, slot, preValue)
	evm := makeEVM(sdb, cfg)

	tx := signTx(key, chainID, 0, contract)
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
	json := cbal.ToEncodingObj().JSONString()

	fmt.Println("=== C1: SSTORE 5 to slot already 5 (no-op write) ===")
	fmt.Println(json)
	fmt.Println()

	// Locate the contract's JSON object.
	addrLower := strings.ToLower(contract.Hex())
	idx := strings.Index(strings.ToLower(json), addrLower)
	if idx < 0 {
		fmt.Printf("  FAIL  Contract %s not found in BAL — unexpected\n",
			contract.Hex())
		os.Exit(1)
	}

	// Find the JSON object boundaries for this account.
	// JSON object format:
	//   {"address": "0x...", ...storageChanges|storageReads|... }
	// We scan from idx forward to the closing brace `}`.
	end := strings.Index(json[idx:], "\n        }")
	if end < 0 {
		end = len(json) - idx
	}
	contractObj := json[idx : idx+end]

	hasStorageChanges := strings.Contains(contractObj, "\"storageChanges\"") ||
		strings.Contains(contractObj, "\"storage_changes\"")
	hasStorageReads := strings.Contains(contractObj, "\"storageReads\"") ||
		strings.Contains(contractObj, "\"storage_reads\"")

	check(fmt.Sprintf("C1: contract %s present in BAL", contract.Hex()),
		idx >= 0)
	check("C1: no-op SSTORE slot in storageReads (spec-aligned demote)",
		hasStorageReads)
	check("C1: no-op SSTORE slot NOT in storageChanges (spec-violation if true)",
		!hasStorageChanges)

	if !hasStorageReads || hasStorageChanges {
		fmt.Println()
		fmt.Println("  REGRESSION: geth's BAL does not match the spec.")
		fmt.Println("  Per EIP-7928 §\"Recording Semantics by Change Type / Storage\":")
		fmt.Println("    \"Reads include … slots written with unchanged values (i.e.,")
		fmt.Println("    `SSTORE` where post-value equals pre-value, also known as")
		fmt.Println("    'no-op writes').\"")
	} else {
		fmt.Println()
		fmt.Println("  Empirical: geth correctly demotes the no-op SSTORE to")
		fmt.Println("  storageReads, not storageChanges. Source: state_object.go's")
		fmt.Println("  finalise() compares pre-tx value against post-tx and only")
		fmt.Println("  emits a write entry when they differ.")
		fmt.Println()
		fmt.Println("  Other clients per the source-level audit:")
		fmt.Println("    * besu, erigon, ethrex — same demote semantics ✓")
		fmt.Println("    * nethermind — keeps slot in storageChanges (BlockAccessList.cs:478-517)")
		fmt.Println("    * reth/revm — omits slot entirely (no EvmState entry for unchanged value;")
		fmt.Println("      update_reads never called by commit())")
		fmt.Println()
		fmt.Println("  This probe witnesses the canonical reference. The divergent")
		fmt.Println("  observables on nethermind/reth are documented at the source")
		fmt.Println("  level; a multi-client cross-check fixture would witness the")
		fmt.Println("  resulting block_access_list_hash divergence on every block")
		fmt.Println("  with any no-op SSTORE.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
