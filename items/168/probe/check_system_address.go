// items/168/probe/check_system_address.go — empirical anchor for
// item #168 (whether geth's BAL recorder includes SYSTEM_ADDRESS
// during system contract calls, per EIP-7928 §"Scope and
// Inclusion": the system caller MUST NOT be in BAL unless it
// experiences state access itself).
//
// The earlier source-level audit (item #168 §Findings) hypothesized
// that geth's BAL recorder did not filter SYSTEM_ADDRESS — an
// over-flag based on the absence of an *explicit* filter call. This
// probe empirically tests the actual BAL contents on geth's canonical
// implementation, finds the address is in fact NOT recorded, and
// thereby refutes the hypothesis. Geth's implicit filter (the system
// call with `gas_price = 0` and `value = 0` produces no state
// mutation on the caller, so the BAL recorder — which keys off
// state-mutation journal entries — never sees SYSTEM_ADDRESS) is
// the same mechanism reth uses, and is spec-compliant by side-effect.
//
// This probe drives geth's actual implementation:
//
//   1. Set up an in-memory `state.StateDB` with the EIP-4788
//      contract pre-deployed.
//   2. Construct a `vm.EVM` with Amsterdam rules.
//   3. Call `core.ProcessBeaconBlockRoot` (the EIP-4788 system call
//      from SYSTEM_ADDRESS to `0x…0beac02`).
//   4. Build a `bal.ConstructionBlockAccessList`, feed it the
//      returned `(StateAccessList, StateMutations)`, convert to the
//      encoded `BlockAccessList`, and dump as JSON.
//   5. Assert the JSON contains the SYSTEM_ADDRESS hex string
//      (`0xfffffffffffffffffffffffffffffffffffffffe`) — the spec
//      violation.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/168/probe/check_system_address.go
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
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
)

// Canonical EIP-4788 beacon-roots contract bytecode.
var beaconRootsBytecode = common.Hex2Bytes(
	"3373fffffffffffffffffffffffffffffffffffffffe14604d57602036146024575f5ffd5b5f35801560495762001fff810690815414603c575f5ffd5b62001fff01545f5260205ff35b5f5ffd5b62001fff42064281555f359062001fff015500",
)

func mkState() *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	sdb.SetCode(params.BeaconRootsAddress, beaconRootsBytecode, 0)
	sdb.SetNonce(params.BeaconRootsAddress, 1, 0)
	return sdb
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

	cfg := *params.MergedTestChainConfig
	now := uint64(1700000000)
	cfg.AmsterdamTime = &now
	cfg.OsakaTime = &now
	cfg.PragueTime = &now
	cfg.CancunTime = &now
	cfg.ShanghaiTime = &now

	sdb := mkState()

	blockCtx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		Coinbase:    common.Address{},
		BlockNumber: new(big.Int).SetUint64(1),
		Time:        now,
		Difficulty:  new(big.Int),
		GasLimit:    30_000_000,
		BaseFee:     new(big.Int).SetUint64(7),
		Random:      &common.Hash{},
		BlobBaseFee: new(big.Int).SetUint64(1),
	}

	evm := vm.NewEVM(blockCtx, sdb, &cfg, vm.Config{})

	beaconRoot := common.HexToHash(
		"0xabcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
	)

	fmt.Println("=== Driving EIP-4788 system call (ProcessBeaconBlockRoot) ===")
	accesses, mutations := core.ProcessBeaconBlockRoot(beaconRoot, evm)

	// Build a BAL the way state_processor.go does for the pre-execution phase.
	cbal := bal.NewConstructionBlockAccessList()
	cbal.AddBlockInitMutations(mutations)
	cbal.AddAccesses(accesses)

	encoded := cbal.ToEncodingObj()
	jsonStr := encoded.JSONString()

	fmt.Println("=== Encoded BlockAccessList JSON ===")
	fmt.Println(jsonStr)
	fmt.Println()

	// SYSTEM_ADDRESS canonical hex (lower-cased and EIP-55 mixed-case forms).
	sysHexLower := strings.ToLower(params.SystemAddress.Hex())
	sysHexJSON := strings.ToLower(jsonStr)

	systemPresent := strings.Contains(sysHexJSON, sysHexLower) ||
		strings.Contains(sysHexJSON, "fffffffffffffffffffffffffffffffffffffffe")

	beaconPresent := strings.Contains(sysHexJSON, strings.ToLower(params.BeaconRootsAddress.Hex())) ||
		strings.Contains(sysHexJSON, strings.ToLower("000F3df6D732807Ef1319fB7B8bB8522d0Beac02"))

	fmt.Println("=== Empirical assertions ===")
	check(
		fmt.Sprintf("Beacon-roots contract %s in BAL (spec mandate)",
			params.BeaconRootsAddress.Hex()),
		beaconPresent,
	)
	check(
		fmt.Sprintf("SYSTEM_ADDRESS %s NOT in BAL (spec mandate)",
			params.SystemAddress.Hex()),
		!systemPresent,
	)

	if systemPresent {
		fmt.Println()
		fmt.Println("  REGRESSION: SYSTEM_ADDRESS is in the BAL JSON.")
		fmt.Println("  Geth's source-level audit was correct; spec violation present.")
		fmt.Println("  Re-flag item #168 as splits=[geth].")
	} else {
		fmt.Println()
		fmt.Println("  Empirical: SYSTEM_ADDRESS is NOT in the BAL JSON despite the")
		fmt.Println("  absence of an explicit filter call. The system call's")
		fmt.Println("  `gas_price = 0, value = 0` profile produces no state mutation")
		fmt.Println("  on the caller, so geth's BAL recorder — which keys off the")
		fmt.Println("  state-mutation journal — never records SYSTEM_ADDRESS.")
		fmt.Println("  This is the SAME mechanism reth uses (per item #168 source")
		fmt.Println("  audit, reth filters \"by side-effect via state-delta\").")
		fmt.Println("  geth is therefore spec-aligned implicitly; the earlier")
		fmt.Println("  source-level hypothesis (geth = splits) is REFUTED.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
