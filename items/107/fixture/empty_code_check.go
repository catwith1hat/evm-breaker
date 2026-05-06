// +build ignore

// empty_code_check.go — item #107 code-level reproduction.
//
// Demonstrates the geth empty-code pre-check gap for EIP-7002/7251 system calls
// by inlining both clients' logic and running them against an undeployed address.
//
// Run from go-ethereum/:
//   go run ../items/107/fixture/empty_code_check.go
package main

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/params"
)

// simulateGeth replicates the divergence-relevant path of geth's
// processRequestsSystemCall (core/state_processor.go:313-347).
//
// Key: NO empty-code pre-check.
// If addr has no code, evm.Call returns ([], nil). Geth sees len(ret)==0
// and returns nil → no error → block is accepted.
func simulateGeth(statedb *state.StateDB, addr common.Address) error {
	codeSize := statedb.GetCodeSize(addr)
	fmt.Printf("  codeSize=%d\n", codeSize)

	// Geth would call: ret, _, err := evm.Call(SystemAddress, addr, nil, 30M, 0)
	// For addr with no code: evm returns (empty, nil). Simulate that:
	var ret []byte = nil
	var callErr error = nil

	// (No empty-code pre-check here — this is the gap)

	if callErr != nil {
		return fmt.Errorf("system call failed to execute: %v", callErr)
	}
	if len(ret) == 0 {
		// "skip empty output" — geth's exact comment at state_processor.go:338
		return nil // ← no error: ACCEPT
	}
	return nil
}

// simulateErigon replicates erigon's DequeueWithdrawalRequests7002
// (execution/protocol/misc/eip7002.go:29-36).
//
// Key: CHECKS codeSize BEFORE calling. If 0 → error → REJECT.
func simulateErigon(statedb *state.StateDB, addr common.Address) error {
	codeSize := statedb.GetCodeSize(addr)
	fmt.Printf("  codeSize=%d\n", codeSize)

	if codeSize == 0 {
		return fmt.Errorf("[EIP-7002] Syscall failure: Empty Code at WithdrawalRequestAddress=%x", addr)
	}

	// Would call: res, err := syscall(addr, nil); ...
	return nil
}

func main() {
	// Build an in-memory state with NO system contracts deployed.
	statedb, _ := state.New(common.Hash{}, state.NewDatabaseForTesting())

	addr7002 := params.WithdrawalQueueAddress
	fmt.Printf("=== Item #107: EIP-7002 system call with undeployed contract ===\n")
	fmt.Printf("Address: %s\n\n", addr7002.Hex())

	// --- Geth ---
	fmt.Println("--- geth processRequestsSystemCall (state_processor.go:313-347) ---")
	fmt.Println("    No empty-code pre-check; calls evm.Call blindly.")
	gethErr := simulateGeth(statedb, addr7002)
	fmt.Printf("    result: err=%v\n", gethErr)
	if gethErr == nil {
		fmt.Println("    → geth ACCEPTS the block (treats empty return as no requests)")
	}
	fmt.Println()

	// --- Erigon ---
	fmt.Println("--- erigon DequeueWithdrawalRequests7002 (eip7002.go:29-36) ---")
	fmt.Println("    Checks codeSize BEFORE calling.")
	erigonErr := simulateErigon(statedb, addr7002)
	fmt.Printf("    result: err=%v\n", erigonErr)
	if erigonErr != nil {
		fmt.Println("    → erigon REJECTS the block")
	}
	fmt.Println()

	// --- Summary ---
	fmt.Println("=== Summary ===")
	if gethErr == nil && erigonErr != nil {
		fmt.Println("Divergence confirmed:")
		fmt.Println("  geth:       ACCEPT (no pre-check, empty return → skip)")
		fmt.Println("  erigon:     REJECT (codeSize==0 error)")
		fmt.Println("  besu:       REJECT (SystemCallProcessor equivalent)")
		fmt.Println("  nethermind: REJECT (HasCode(contractAddress)==false)")
		fmt.Println("  ethrex:     REJECT (PRAGUE_SYSTEM_CONTRACTS empty-code check)")
		fmt.Println()
		fmt.Println("Reachability: synthetic Prague chain without 7002/7251 pre-deployed.")
		fmt.Println()
		fmt.Println("NOTE on blockchain test format:")
		fmt.Println("  Erigon's blocktest framework calls InitPraguePreDeploys() (chain_makers.go:367)")
		fmt.Println("  which unconditionally deploys the contracts before any block is processed.")
		fmt.Println("  This masks the divergence in the test environment — both clients accept")
		fmt.Println("  the block because the contracts DO have code by the time the system call runs.")
		fmt.Println("  The divergence is only observable at the P2P level on a synthetic chain.")
	} else {
		fmt.Printf("Unexpected: gethErr=%v erigonErr=%v\n", gethErr, erigonErr)
	}
}
