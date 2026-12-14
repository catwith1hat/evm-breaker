//go:build ignore

// items/170/probe/check_system_contract_reads.go — live geth probe
// for item #170 (EIP-7928 post-execution system-contract storage reads:
// EIP-7002, EIP-7251, and EIP-8282).
//
// Updated 2026-12-13 for go-ethereum v1.17.11-40-gd8087aba2 (StateDB
// Finalise/Commit take params.Rules; ProcessWithdrawalQueue /
// ProcessConsolidationQueue / ProcessBuilderDepositQueue /
// ProcessBuilderExitQueue take (*[][]byte, params.Rules, *vm.EVM,
// uint32, *bal.ConstructionBlockAccessList) error).
//
// EIP-7928 §"Edge Cases (Normative)":
//
//   EIP-7002 (withdrawals): Storage slots 0–3 (4 slots) are recorded
//   after the dequeuing call under the standard storage read/write
//   rules. The dequeue also reads up to
//   3 × MAX_WITHDRAWAL_REQUESTS_PER_BLOCK queue data slots (from slot
//   4 onward), which appear as storage_reads.
//
//   EIP-7251 (consolidations): same, up to
//   4 × MAX_CONSOLIDATION_REQUESTS_PER_BLOCK queue data slots from
//   slot 4 onward.
//
//   EIP-8282 (builder deposits / exits, Amsterdam): same queue-template
//   layout (slots 0–3 control words, slots 4+ queue data).
//
// This probe drives geth's four post-execution request system calls
// directly with synthetic bytecode at each predeploy address that:
//
//   * SSTOREs slots 0, 1, 2, 3 (queue control words -> storage_changes).
//   * SLOADs slots 4, 5, 6 (queue data words -> storage_reads).
//
// Scenarios:
//   C1  core.ProcessWithdrawalQueue (EIP-7002)
//   C2  core.ProcessConsolidationQueue (EIP-7251)
//   C3  core.ProcessBuilderDepositQueue (EIP-8282)
//   C4  core.ProcessBuilderExitQueue (EIP-8282)
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/170/probe/check_system_contract_reads.go
package main

import (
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

// Synthetic queue-shaped bytecode:
//
//   SSTORE slot 0 = 1
//   SSTORE slot 1 = 2
//   SSTORE slot 2 = 3
//   SSTORE slot 3 = 4
//   SLOAD slot 4 (POP)
//   SLOAD slot 5 (POP)
//   SLOAD slot 6 (POP)
//   STOP
//
// 32 bytes total.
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

func mkState(cfg *params.ChainConfig, predeploy common.Address, slotSeed map[common.Hash]common.Hash) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	sdb.SetCode(predeploy, systemContractBytecode, tracing.CodeChangeUnspecified)
	sdb.SetNonce(predeploy, 1, tracing.NonceChangeUnspecified)
	for slot, value := range slotSeed {
		sdb.SetState(predeploy, slot, value)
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

type sysCallFn func(*[][]byte, params.Rules, *vm.EVM, uint32, *bal.ConstructionBlockAccessList) error

func runSystemCall(predeploy common.Address, slotSeed map[common.Hash]common.Hash, fn sysCallFn) (*bal.BlockAccessList, string) {
	cfg := makeChainConfig()
	sdb := mkState(cfg, predeploy, slotSeed)
	evm := makeEVM(sdb, cfg)
	rules := cfg.Rules(big.NewInt(1), true, 1700000000)

	var requests [][]byte
	cbal := bal.NewConstructionBlockAccessList()
	// With n=0 preceding transactions, post-execution block_access_index = n+1 = 1.
	if err := fn(&requests, rules, evm, 1, cbal); err != nil {
		panic(fmt.Errorf("system call failed: %w", err))
	}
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

func hasStorageChangeAt(acc *bal.AccountAccess, slot uint64, balIdx uint32, postVal uint64) bool {
	if acc == nil {
		return false
	}
	wantSlot := uint256.NewInt(slot)
	wantVal := uint256.NewInt(postVal)
	for _, sc := range acc.StorageChanges {
		if sc.Slot.Cmp(wantSlot) == 0 {
			for _, w := range sc.SlotChanges {
				if w.BlockAccessIndex == balIdx && w.PostValue.Cmp(wantVal) == 0 {
					return true
				}
			}
		}
	}
	return false
}

func hasStorageRead(acc *bal.AccountAccess, slot uint64) bool {
	if acc == nil {
		return false
	}
	wantSlot := uint256.NewInt(slot)
	for _, r := range acc.StorageReads {
		if r.Cmp(wantSlot) == 0 {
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

	slot := func(n int) common.Hash { return common.BigToHash(big.NewInt(int64(n))) }
	val := func(n int) common.Hash { return common.BigToHash(big.NewInt(int64(n))) }
	preState := map[common.Hash]common.Hash{
		slot(4): val(0xaa),
		slot(5): val(0xbb),
		slot(6): val(0xcc),
	}

	cases := []struct {
		id        string
		label     string
		predeploy common.Address
		fn        sysCallFn
	}{
		{"C1", "ProcessWithdrawalQueue (EIP-7002)", params.WithdrawalQueueAddress, core.ProcessWithdrawalQueue},
		{"C2", "ProcessConsolidationQueue (EIP-7251)", params.ConsolidationQueueAddress, core.ProcessConsolidationQueue},
		{"C3", "ProcessBuilderDepositQueue (EIP-8282)", params.BuilderDepositAddress, core.ProcessBuilderDepositQueue},
		{"C4", "ProcessBuilderExitQueue (EIP-8282)", params.BuilderExitAddress, core.ProcessBuilderExitQueue},
	}

	fmt.Printf("Setup:\n")
	for _, tc := range cases {
		fmt.Printf("  %s %s = %s\n", tc.id, tc.label, tc.predeploy.Hex())
	}
	fmt.Println()

	for _, tc := range cases {
		fmt.Printf("=== %s: %s ===\n", tc.id, tc.label)
		enc, raw := runSystemCall(tc.predeploy, preState, tc.fn)
		fmt.Println(raw)

		acc := findAccount(enc, tc.predeploy)
		check(tc.label+" predeploy in BAL", acc != nil)
		check("SYSTEM_ADDRESS absent from BAL", findAccount(enc, params.SystemAddress) == nil)
		check("BAL passes canonical validation", enc.Validate(30_000_000, 0) == nil)
		check("storageChanges has 4 slots (0-3)", acc != nil && len(acc.StorageChanges) == 4)
		check("storageChanges[0] = 1 at blockAccessIndex=1", hasStorageChangeAt(acc, 0, 1, 1))
		check("storageChanges[1] = 2 at blockAccessIndex=1", hasStorageChangeAt(acc, 1, 1, 2))
		check("storageChanges[2] = 3 at blockAccessIndex=1", hasStorageChangeAt(acc, 2, 1, 3))
		check("storageChanges[3] = 4 at blockAccessIndex=1", hasStorageChangeAt(acc, 3, 1, 4))
		check("storageReads has 3 slots (4-6)", acc != nil && len(acc.StorageReads) == 3)
		check("storageReads contains slot 4", hasStorageRead(acc, 4))
		check("storageReads contains slot 5", hasStorageRead(acc, 5))
		check("storageReads contains slot 6", hasStorageRead(acc, 6))
		fmt.Println()
	}

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
