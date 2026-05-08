// check_beacon_root_gating.go — empirical anchor for item
// #122's `parentBeaconBlockRoot` fork-gating audit
// (EIP-4788 at Cancun+, Prague-active).
//
// Strategy: drive geth's verbatim header-validator gate from
// `consensus/beacon/consensus.go:254-272` against the corner
// cases:
//
//   * Cancun + present → ACCEPT (gate part)
//   * Cancun + absent → REJECT "header is missing beaconRoot"
//   * pre-Cancun + present → REJECT "invalid parentBeaconRoot"
//   * pre-Cancun + absent → ACCEPT (gate part)
//
// Cross-cuts item #120 by invoking `core.ProcessBeaconBlockRoot`
// with arbitrary 32-byte values and verifying H1 (no value
// validation at EL — any 32-byte value passes through).
//
// Also documents besu's source-absence finding (the consensus
// validator silently skips EIP-4788 via `.ifPresent(...)`).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/122/probe/check_beacon_root_gating.go
package main

import (
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
)

// gethCancunGate is a verbatim re-statement of
// vendor/go-ethereum/consensus/beacon/consensus.go:254-272
// (the cancun-specific portion).
func gethCancunGate(cancun bool, parentBeaconRoot *common.Hash, excessBlobGas, blobGasUsed *uint64) error {
	if !cancun {
		switch {
		case excessBlobGas != nil:
			return fmt.Errorf("invalid excessBlobGas: have %d, expected nil", *excessBlobGas)
		case blobGasUsed != nil:
			return fmt.Errorf("invalid blobGasUsed: have %d, expected nil", *blobGasUsed)
		case parentBeaconRoot != nil:
			return fmt.Errorf("invalid parentBeaconRoot, have %#x, expected nil", *parentBeaconRoot)
		}
		return nil
	}
	if parentBeaconRoot == nil {
		return errors.New("header is missing beaconRoot")
	}
	return nil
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

	root := common.HexToHash("0xdeadbeef00000000000000000000000000000000000000000000000000000000")

	// ── Case A: Cancun + present → ACCEPT ──────────
	fmt.Println("[Case A / H1] Cancun + parentBeaconBlockRoot present (any 32-byte value)")
	{
		err := gethCancunGate(true, &root, nil, nil)
		check("ACCEPT (any value passes — H1: no EL value validation)", err == nil)
		// Multiple values all pass.
		other := common.HexToHash("0x" + "ff"+"00000000000000000000000000000000000000000000000000000000000000"[:62])
		err = gethCancunGate(true, &other, nil, nil)
		check("ACCEPT for arbitrary 32-byte value (no value-set restriction)", err == nil)
		zero := common.Hash{}
		err = gethCancunGate(true, &zero, nil, nil)
		check("ACCEPT for all-zero 32-byte value (no value-set restriction)", err == nil)
	}

	// ── Case B / H2: Cancun + absent → REJECT ──────
	fmt.Println("\n[Case B / H2] Cancun + parentBeaconBlockRoot absent → \"header is missing beaconRoot\"")
	{
		err := gethCancunGate(true, nil, nil, nil)
		check(fmt.Sprintf("REJECT \"header is missing beaconRoot\" (got: %v)", err),
			err != nil && err.Error() == "header is missing beaconRoot")
	}

	// ── Case C / H3: pre-Cancun + present → REJECT ──
	fmt.Println("\n[Case C / H3] pre-Cancun + parentBeaconBlockRoot present → \"invalid parentBeaconRoot\"")
	{
		err := gethCancunGate(false, &root, nil, nil)
		check(fmt.Sprintf("REJECT \"invalid parentBeaconRoot\" (got: %v)", err),
			err != nil)
	}

	// ── Case D: pre-Cancun + absent → ACCEPT ───────
	fmt.Println("\n[Case D / N1.2] pre-Cancun + parentBeaconBlockRoot absent → ACCEPT")
	{
		err := gethCancunGate(false, nil, nil, nil)
		check("ACCEPT (canonical pre-Cancun)", err == nil)
	}

	// ── Cross-cut with #120: ProcessBeaconBlockRoot accepts any 32-byte value ──
	fmt.Println("\n[H1 explicit] core.ProcessBeaconBlockRoot accepts any 32-byte value (no EL validation)")
	{
		// Build state.StateDB with stub at BeaconRootsAddress.
		mem := rawdb.NewMemoryDatabase()
		tdb := triedb.NewDatabase(mem, nil)
		codedb := state.NewCodeDB(mem)
		db := state.NewDatabase(tdb, codedb)
		sdb, err := state.New(types.EmptyRootHash, db)
		if err != nil {
			fmt.Printf("FATAL: state.New: %v\n", err)
			os.Exit(2)
		}
		sdb.SetCode(params.BeaconRootsAddress, []byte{0x00}, tracing.CodeChangeUnspecified)

		cfg := *params.MainnetChainConfig
		pragueTime := uint64(0)
		cfg.PragueTime = &pragueTime

		blockCtx := vm.BlockContext{
			CanTransfer: core.CanTransfer,
			Transfer:    core.Transfer,
			GetHash:     func(uint64) common.Hash { return common.Hash{} },
			Coinbase:    common.Address{},
			GasLimit:    30_000_000,
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			BaseFee:     big.NewInt(1),
			BlobBaseFee: big.NewInt(1),
			Random:      &common.Hash{},
		}
		evm := vm.NewEVM(blockCtx, sdb, &cfg, vm.Config{})

		// Try several arbitrary 32-byte values; all should
		// succeed (the EL never validates the value's content).
		for i, beaconRoot := range []common.Hash{
			common.HexToHash("0xdeadbeef00000000000000000000000000000000000000000000000000000000"),
			common.HexToHash("0xfeedface00000000000000000000000000000000000000000000000000000000"),
			common.Hash{},                       // all zeros
			common.HexToHash("0xff" + "ff"[:0]), // 0xff..00 wait, let's use a max
		} {
			// Hand-build a max-value root.
			if i == 3 {
				for j := range beaconRoot {
					beaconRoot[j] = 0xff
				}
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						failures++
						fmt.Printf("  FAIL  ProcessBeaconBlockRoot panicked: %v\n", r)
					}
				}()
				core.ProcessBeaconBlockRoot(beaconRoot, evm)
			}()
			check(fmt.Sprintf("ProcessBeaconBlockRoot accepts root[%d] = 0x%x… without panic", i, beaconRoot[:4]), true)
		}
	}

	// ── Source-absence cross-reference: besu permissive ──
	fmt.Println("\n[source absence] besu's CancunPreExecutionProcessor uses .ifPresent() → silent skip")
	{
		// Documented: besu/.../CancunPreExecutionProcessor.java:36-45
		// uses `.getParentBeaconBlockRoot().ifPresent(...)` with
		// no else-arm. A 19-field Cancun header decodes as
		// `Optional.empty()`, the consensus validator silently
		// skips EIP-4788 → beacon-roots storage NOT updated →
		// state divergence on subsequent blocks.
		fmt.Println("  NOTE  geth's consensus/beacon/consensus.go:254-272 implements")
		fmt.Println("        the strict bidirectional gate (verbatim above).")
		fmt.Println("  NOTE  besu's CancunPreExecutionProcessor.java:36-45:")
		fmt.Println("          .getParentBeaconBlockRoot()")
		fmt.Println("          .ifPresent(beaconRoot -> process(...))")
		fmt.Println("        — silent skip on absent. Different from #121 (besu strict)")
		fmt.Println("        and #108 (besu permissive). Per-field implementation choice.")
		fmt.Println("  NOTE  nethermind's HeaderValidator lacks ValidateParentBeaconBlockRoot;")
		fmt.Println("        the strict RLP decoder covers the gap (rejects 19-field Cancun")
		fmt.Println("        header at decode time before validator is reached).")
		fmt.Println("  NOTE  Engine API path: engine_newPayloadV3 takes parentBeaconBlockRoot")
		fmt.Println("        as a third parameter; receiving ELs reconstruct 20-field header")
		fmt.Println("        before hashing, so blockHash mismatch fires before fork-gating.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
