//go:build ignore

// items/176/probe/check_pre_exec_bal.go — live geth probe for item #176
// (EIP-7928 BAL recording for EIP-2935 and EIP-4788 pre-exec system calls).
//
// Updated 2026-12-13 for go-ethereum v1.17.11-40-gd8087aba2 (StateDB
// Finalise/Commit take params.Rules; ProcessBeaconBlockRoot and
// ProcessParentBlockHash merge directly into a passed
// *bal.ConstructionBlockAccessList; BlockAccessList.JSONString removed in
// favour of encoding/json).
//
// Scenarios:
//
//   C1  core.ProcessBeaconBlockRoot (EIP-4788) with synthetic SSTORE 0..3 +
//       SLOAD 4..6 bytecode: predeploy in BAL, SYSTEM_ADDRESS absent,
//       slots 0..3 in storageChanges at blockAccessIndex 0, slots 4..6 in
//       storageReads.
//   C2  core.ProcessParentBlockHash (EIP-2935) with the same synthetic
//       bytecode: same assertions for HISTORY_STORAGE_ADDRESS.
//   C3  core.PreExecution with canonical EIP-4788 and EIP-2935 runtime
//       bytecodes: EIP-4788 writes 2 slots (ts%8191, ts%8191+8191),
//       EIP-2935 writes 1 slot ((number-1)%8191), all at blockAccessIndex 0,
//       SYSTEM_ADDRESS absent.
//   C4  core.PreExecution with absent/no-code predeploys: both addresses
//       still appear in BAL with empty change/read lists; SYSTEM_ADDRESS
//       absent.
//   C5  core.ProcessParentBlockHash no-op SSTORE (slot already equals
//       parentHash): slot demoted to storageReads, storageChanges empty.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/176/probe/check_pre_exec_bal.go
package main

import (
	"context"
	"encoding/hex"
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
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

// Synthetic bytecode that SSTOREs slots 0-3 and SLOADs slots 4-6.
var systemContractBytecode = []byte{
	0x60, 0x01, 0x60, 0x00, 0x55, // PUSH1 1; PUSH1 0; SSTORE
	0x60, 0x02, 0x60, 0x01, 0x55, // PUSH1 2; PUSH1 1; SSTORE
	0x60, 0x03, 0x60, 0x02, 0x55, // PUSH1 3; PUSH1 2; SSTORE
	0x60, 0x04, 0x60, 0x03, 0x55, // PUSH1 4; PUSH1 3; SSTORE
	0x60, 0x04, 0x54, 0x50, // PUSH1 4; SLOAD; POP
	0x60, 0x05, 0x54, 0x50, // PUSH1 5; SLOAD; POP
	0x60, 0x06, 0x54, 0x50, // PUSH1 6; SLOAD; POP
	0x00, // STOP
}

// Canonical runtime bytecodes from EIP-4788 and EIP-2935.
const (
	eip4788RuntimeHex = "3373fffffffffffffffffffffffffffffffffffffffe14604d57602036146024575f5ffd5b5f35801560495762001fff810690815414603c575f5ffd5b62001fff01545f5260205ff35b5f5ffd5b62001fff42064281555f359062001fff015500"
	eip2935RuntimeHex = "3373fffffffffffffffffffffffffffffffffffffffe14604657602036036042575f35600143038111604257611fff81430311604257611fff9006545f5260205ff35b5f5ffd5b5f35611fff60014303065500"
)

func mustDecodeHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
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

func mkState(cfg *params.ChainConfig, contracts map[common.Address][]byte, storage map[common.Address]map[common.Hash]common.Hash) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	for addr, code := range contracts {
		sdb.SetCode(addr, code, tracing.CodeChangeUnspecified)
		sdb.SetNonce(addr, 1, tracing.NonceChangeUnspecified)
	}
	for addr, slots := range storage {
		for slot, value := range slots {
			sdb.SetState(addr, slot, value)
		}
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

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig, blockNum uint64, timestamp uint64) *vm.EVM {
	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		Coinbase:         common.HexToAddress("0x" + strings.Repeat("00", 19) + "01"),
		BlockNumber:      new(big.Int).SetUint64(blockNum),
		Time:             timestamp,
		Difficulty:       new(big.Int),
		GasLimit:         30_000_000,
		BaseFee:          new(big.Int).SetUint64(7),
		Random:           &common.Hash{},
		BlobBaseFee:      new(big.Int).SetUint64(1),
		CostPerStateByte: params.CostPerStateByte,
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func encodeBAL(cbal *bal.ConstructionBlockAccessList) (*bal.BlockAccessList, string) {
	enc := cbal.ToEncodingObj()
	raw, err := json.MarshalIndent(enc, "", "  ")
	if err != nil {
		panic(err)
	}
	return enc, string(raw)
}

func findAccount(enc *bal.BlockAccessList, addr common.Address) *bal.AccountAccess {
	for i := range *enc {
		if (*enc)[i].Address == addr {
			return &(*enc)[i]
		}
	}
	return nil
}

func hasWriteSlotAtIdx(acc *bal.AccountAccess, slot uint64, wantIdx uint32) bool {
	if acc == nil {
		return false
	}
	want := uint256.NewInt(slot)
	for _, sc := range acc.StorageChanges {
		if sc.Slot.Eq(want) {
			for _, w := range sc.SlotChanges {
				if w.BlockAccessIndex == wantIdx {
					return true
				}
			}
		}
	}
	return false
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
	now := uint64(1700000000)
	beaconRoots := params.BeaconRootsAddress
	historyStorage := params.HistoryStorageAddress
	systemAddr := params.SystemAddress

	fmt.Printf("Setup:\n  EIP-4788 (beacon roots) = %s\n  EIP-2935 (history)      = %s\n  SYSTEM_ADDRESS          = %s\n\n",
		beaconRoots.Hex(), historyStorage.Hex(), systemAddr.Hex())

	slot := func(n int) common.Hash { return common.BigToHash(big.NewInt(int64(n))) }
	val := func(n int) common.Hash { return common.BigToHash(big.NewInt(int64(n))) }
	preState := map[common.Hash]common.Hash{
		slot(4): val(0xaa),
		slot(5): val(0xbb),
		slot(6): val(0xcc),
	}

	// ── C1: ProcessBeaconBlockRoot (EIP-4788) synthetic bytecode ──
	fmt.Println("=== C1: ProcessBeaconBlockRoot (EIP-4788) ===")
	{
		sdb := mkState(cfg,
			map[common.Address][]byte{beaconRoots: systemContractBytecode},
			map[common.Address]map[common.Hash]common.Hash{beaconRoots: preState},
		)
		evm := makeEVM(sdb, cfg, 1, now)
		cbal := bal.NewConstructionBlockAccessList()
		root := common.BytesToHash([]byte{0xfe, 0xed, 0xfa, 0xce})
		core.ProcessBeaconBlockRoot(root, evm, cbal)
		enc, js := encodeBAL(cbal)
		fmt.Println(js)

		acc := findAccount(enc, beaconRoots)
		check("EIP-4788 predeploy in BAL", acc != nil)
		check("SYSTEM_ADDRESS absent from BAL", findAccount(enc, systemAddr) == nil)
		check("storageChanges contains slot 0 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 0, 0))
		check("storageChanges contains slot 1 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 1, 0))
		check("storageChanges contains slot 2 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 2, 0))
		check("storageChanges contains slot 3 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 3, 0))
		check("storageReads contains slot 4", hasReadSlot(acc, 4))
		check("storageReads contains slot 5", hasReadSlot(acc, 5))
		check("storageReads contains slot 6", hasReadSlot(acc, 6))
	}
	fmt.Println()

	// ── C2: ProcessParentBlockHash (EIP-2935) synthetic bytecode ──
	fmt.Println("=== C2: ProcessParentBlockHash (EIP-2935) ===")
	{
		sdb := mkState(cfg,
			map[common.Address][]byte{historyStorage: systemContractBytecode},
			map[common.Address]map[common.Hash]common.Hash{historyStorage: preState},
		)
		evm := makeEVM(sdb, cfg, 1, now)
		cbal := bal.NewConstructionBlockAccessList()
		parentHash := common.BytesToHash([]byte{0xc0, 0xff, 0xee})
		core.ProcessParentBlockHash(parentHash, evm, cbal)
		enc, js := encodeBAL(cbal)
		fmt.Println(js)

		acc := findAccount(enc, historyStorage)
		check("EIP-2935 predeploy in BAL", acc != nil)
		check("SYSTEM_ADDRESS absent from BAL", findAccount(enc, systemAddr) == nil)
		check("storageChanges contains slot 0 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 0, 0))
		check("storageChanges contains slot 1 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 1, 0))
		check("storageChanges contains slot 2 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 2, 0))
		check("storageChanges contains slot 3 at blockAccessIndex 0", hasWriteSlotAtIdx(acc, 3, 0))
		check("storageReads contains slot 4", hasReadSlot(acc, 4))
		check("storageReads contains slot 5", hasReadSlot(acc, 5))
		check("storageReads contains slot 6", hasReadSlot(acc, 6))
	}
	fmt.Println()

	// ── C3: PreExecution with canonical EIP-4788 + EIP-2935 bytecodes ──
	fmt.Println("=== C3: PreExecution with canonical EIP-4788 & EIP-2935 bytecodes ===")
	{
		blockNum := uint64(42)
		sdb := mkState(cfg,
			map[common.Address][]byte{
				beaconRoots:    mustDecodeHex(eip4788RuntimeHex),
				historyStorage: mustDecodeHex(eip2935RuntimeHex),
			},
			nil,
		)
		evm := makeEVM(sdb, cfg, blockNum, now)
		root := common.BytesToHash([]byte{0xfe, 0xed, 0xfa, 0xce})
		parent := &types.Header{Number: big.NewInt(int64(blockNum - 1)), Time: now - 12}
		cbal := core.PreExecution(context.Background(), &root, parent, cfg, evm, big.NewInt(int64(blockNum)), now)
		enc, js := encodeBAL(cbal)
		fmt.Println(js)

		tsSlot := now % 8191
		rootSlot := tsSlot + 8191
		histSlot := (blockNum - 1) % 8191

		acc4788 := findAccount(enc, beaconRoots)
		acc2935 := findAccount(enc, historyStorage)
		check("SYSTEM_ADDRESS absent from BAL", findAccount(enc, systemAddr) == nil)
		check("EIP-4788 predeploy in BAL with 2 storageChanges", acc4788 != nil && len(acc4788.StorageChanges) == 2)
		check("EIP-4788 writes timestamp slot at blockAccessIndex 0", hasWriteSlotAtIdx(acc4788, tsSlot, 0))
		check("EIP-4788 writes root slot at blockAccessIndex 0", hasWriteSlotAtIdx(acc4788, rootSlot, 0))
		check("EIP-4788 has 0 storageReads on fresh write", acc4788 != nil && len(acc4788.StorageReads) == 0)
		check("EIP-2935 predeploy in BAL with 1 storageChange", acc2935 != nil && len(acc2935.StorageChanges) == 1)
		check("EIP-2935 writes (number-1)%8191 slot at blockAccessIndex 0", hasWriteSlotAtIdx(acc2935, histSlot, 0))
		check("EIP-2935 has 0 storageReads on fresh write", acc2935 != nil && len(acc2935.StorageReads) == 0)
	}
	fmt.Println()

	// ── C4: PreExecution with absent/no-code predeploys ──
	fmt.Println("=== C4: PreExecution with absent/no-code predeploys ===")
	{
		sdb := mkState(cfg, nil, nil)
		evm := makeEVM(sdb, cfg, 1, now)
		root := common.BytesToHash([]byte{0xfe, 0xed, 0xfa, 0xce})
		parent := &types.Header{Number: big.NewInt(0), Time: now - 12}
		cbal := core.PreExecution(context.Background(), &root, parent, cfg, evm, big.NewInt(1), now)
		enc, js := encodeBAL(cbal)
		fmt.Println(js)

		acc4788 := findAccount(enc, beaconRoots)
		acc2935 := findAccount(enc, historyStorage)
		check("SYSTEM_ADDRESS absent from BAL", findAccount(enc, systemAddr) == nil)
		check("absent EIP-4788 predeploy still in BAL with empty lists", acc4788 != nil && len(acc4788.StorageChanges) == 0 && len(acc4788.StorageReads) == 0)
		check("absent EIP-2935 predeploy still in BAL with empty lists", acc2935 != nil && len(acc2935.StorageChanges) == 0 && len(acc2935.StorageReads) == 0)
	}
	fmt.Println()

	// ── C5: ProcessParentBlockHash no-op SSTORE demoted to storageReads ──
	fmt.Println("=== C5: ProcessParentBlockHash no-op SSTORE (same parentHash) ===")
	{
		parentHash := common.BytesToHash([]byte{0xc0, 0xff, 0xee})
		sdb := mkState(cfg,
			map[common.Address][]byte{historyStorage: mustDecodeHex(eip2935RuntimeHex)},
			map[common.Address]map[common.Hash]common.Hash{
				historyStorage: {slot(0): parentHash},
			},
		)
		evm := makeEVM(sdb, cfg, 1, now)
		cbal := bal.NewConstructionBlockAccessList()
		core.ProcessParentBlockHash(parentHash, evm, cbal)
		enc, js := encodeBAL(cbal)
		fmt.Println(js)

		acc := findAccount(enc, historyStorage)
		check("EIP-2935 predeploy in BAL", acc != nil)
		check("no-op SSTORE has 0 storageChanges", acc != nil && len(acc.StorageChanges) == 0)
		check("no-op SSTORE demoted to storageReads (slot 0)", hasReadSlot(acc, 0))
	}
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
