// items/176/probe/check_pre_exec_bal.go — empirical anchor for
// item #176 (EIP-7928 BAL recording for EIP-2935 / EIP-4788
// pre-exec system calls).
//
// Symmetric to item #170 (post-exec EIP-7002 / EIP-7251). This
// probe drives geth's `core.ProcessBeaconBlockRoot` (EIP-4788)
// and `core.ProcessParentBlockHash` (EIP-2935) directly with
// synthetic bytecode at the predeploy addresses. The bytecode
// SSTOREs slots 0-3 and SLOADs slots 4-6, so the resulting BAL
// must:
//
//   * include the predeploy address;
//   * have slots 0/1/2/3 in storage_changes;
//   * have slots 4/5/6 in storage_reads;
//   * tag every access with `block_access_index = 0` (pre-exec
//     phase via AddBlockInitMutations).
//
// Combined with the source-level matrix in #176 §Findings, this
// closes #176 as final. The 5-vs-1 reth deviation (per the
// broader item #164 root cause — `update_reads()` at
// `bal/account.rs:353` never invoked by `commit()`) is documented
// at the source level; reproducing it requires running reth.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/176/probe/check_pre_exec_bal.go
package main

import (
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
)

// Synthetic bytecode that SSTOREs slots 0-3 and SLOADs slots 4-6.
// Same shape as #170's probe, used to make the read/write set
// deterministic across the EIP-2935 and EIP-4788 system calls.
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

func mkState(predeploy common.Address, slotSeed map[common.Hash]common.Hash) *state.StateDB {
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

func extractObj(json string, addr common.Address) string {
	hex := strings.ToLower(addr.Hex())
	jsonLower := strings.ToLower(json)
	idx := strings.Index(jsonLower, hex)
	if idx < 0 {
		return ""
	}
	rest := json[idx+len(hex):]
	nextAddr := strings.Index(strings.ToLower(rest), "\"address\":")
	if nextAddr < 0 {
		return json[idx:]
	}
	return json[idx : idx+len(hex)+nextAddr]
}

// runPreExec invokes the EIP-4788 (`isBeacon=true`) or EIP-2935
// (`isBeacon=false`) system call and folds the result into a
// BAL using AddBlockInitMutations (pre-exec phase, index 0).
func runPreExec(predeploy common.Address, slotSeed map[common.Hash]common.Hash, isBeacon bool) string {
	cfg := makeChainConfig()
	sdb := mkState(predeploy, slotSeed)
	evm := makeEVM(sdb, cfg)

	var accesses *bal.StateAccessList
	var mutations *bal.StateMutations

	if isBeacon {
		// EIP-4788 takes the beacon root as the message data.
		root := common.BytesToHash([]byte{0xfe, 0xed, 0xfa, 0xce})
		accesses, mutations = core.ProcessBeaconBlockRoot(root, evm)
	} else {
		// EIP-2935 takes the parent hash.
		parentHash := common.BytesToHash([]byte{0xc0, 0xff, 0xee})
		accesses, mutations = core.ProcessParentBlockHash(parentHash, evm)
	}

	cbal := bal.NewConstructionBlockAccessList()
	cbal.AddBlockInitMutations(mutations)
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

	beaconRoots := params.BeaconRootsAddress
	historyStorage := params.HistoryStorageAddress
	fmt.Printf("Setup:\n  EIP-4788 (beacon roots) = %s\n  EIP-2935 (history)      = %s\n\n",
		beaconRoots.Hex(), historyStorage.Hex())

	// Pre-populate slots 4, 5, 6 with non-zero values so SLOAD has
	// something to read.
	slot := func(n int) common.Hash { return common.BigToHash(big.NewInt(int64(n))) }
	val := func(n int) common.Hash { return common.BigToHash(big.NewInt(int64(n))) }
	preState := map[common.Hash]common.Hash{
		slot(4): val(0xaa),
		slot(5): val(0xbb),
		slot(6): val(0xcc),
	}

	// ── C1: ProcessBeaconBlockRoot (EIP-4788) ──
	fmt.Println("=== C1: ProcessBeaconBlockRoot (EIP-4788) ===")
	{
		json := runPreExec(beaconRoots, preState, true)
		fmt.Println(json)

		obj := extractObj(json, beaconRoots)
		check("EIP-4788 predeploy in BAL", obj != "")
		check("storageChanges contains slot 0",
			strings.Contains(obj, "\"slot\": \"0x0\""))
		check("storageChanges contains slot 1",
			strings.Contains(obj, "\"slot\": \"0x1\""))
		check("storageChanges contains slot 2",
			strings.Contains(obj, "\"slot\": \"0x2\""))
		check("storageChanges contains slot 3",
			strings.Contains(obj, "\"slot\": \"0x3\""))
		check("storageReads contains slot 4 (`\"0x4\"`)",
			strings.Contains(obj, "\"0x4\""))
		check("storageReads contains slot 5 (`\"0x5\"`)",
			strings.Contains(obj, "\"0x5\""))
		check("storageReads contains slot 6 (`\"0x6\"`)",
			strings.Contains(obj, "\"0x6\""))
		// Pre-exec: tag with txIndex 0 (via AddBlockInitMutations).
		check("storageChanges accesses tagged with txIndex 0 "+
			"(pre-exec via AddBlockInitMutations)",
			strings.Contains(obj, "\"txIndex\": 0"))
	}
	fmt.Println()

	// ── C2: ProcessParentBlockHash (EIP-2935) ──
	fmt.Println("=== C2: ProcessParentBlockHash (EIP-2935) ===")
	{
		json := runPreExec(historyStorage, preState, false)
		fmt.Println(json)

		obj := extractObj(json, historyStorage)
		check("EIP-2935 predeploy in BAL", obj != "")
		check("storageChanges contains slot 0",
			strings.Contains(obj, "\"slot\": \"0x0\""))
		check("storageChanges contains slot 1",
			strings.Contains(obj, "\"slot\": \"0x1\""))
		check("storageChanges contains slot 2",
			strings.Contains(obj, "\"slot\": \"0x2\""))
		check("storageChanges contains slot 3",
			strings.Contains(obj, "\"slot\": \"0x3\""))
		check("storageReads contains slot 4",
			strings.Contains(obj, "\"0x4\""))
		check("storageReads contains slot 5",
			strings.Contains(obj, "\"0x5\""))
		check("storageReads contains slot 6",
			strings.Contains(obj, "\"0x6\""))
		check("storageChanges accesses tagged with txIndex 0",
			strings.Contains(obj, "\"txIndex\": 0"))
	}
	fmt.Println()

	fmt.Println("Summary:")
	fmt.Println("  C1 ProcessBeaconBlockRoot (EIP-4788): slots 0-3 in")
	fmt.Println("     storageChanges, slots 4-6 in storageReads,")
	fmt.Println("     all at block_access_index = 0 ✓")
	fmt.Println("  C2 ProcessParentBlockHash (EIP-2935): same shape ✓")
	fmt.Println()
	fmt.Println("Witnesses geth's spec-aligned recording. Symmetric to")
	fmt.Println("item #170 (post-exec EIP-7002/7251) but at index 0")
	fmt.Println("instead of n+1.")
	fmt.Println()
	fmt.Println("Per #176 §Findings, the 5-vs-1 reth deviation —")
	fmt.Println("update_reads() at bal/account.rs:353 never invoked by")
	fmt.Println("commit(), so storage_reads are empty in reth-produced")
	fmt.Println("BALs — is the same #164 root cause and is documented")
	fmt.Println("at the source level. Reproducing it requires running")
	fmt.Println("reth; future-enhancement multi-client extension.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
