// check_delegatecall_7702.go — empirical anchor for item #102's
// DELEGATECALL-into-7702-delegated-account audit.
//
// Pre-state structure (per-test):
//   * X (executing contract): runtime DELEGATECALLs A.
//   * A (EOA): code = 7702 designator pointing at B.
//   * B (target): runtime varies per test (SSTORE/ADDRESS/LOG/CALLER).
//
// The scaffold (runtime.Execute "contract" address) calls X. Inside X,
// DELEGATECALL(A) resolves the 7702 designator, loads B's code, and
// runs B's code in X's context (DELEGATECALL preserves caller-as-self).
//
// Priority cases:
//   T1.1: B does SSTORE → write lands at X's storage.
//   T1.2: B's ADDRESS = X (not A, not B).
//   T1.3: B does LOG0 → log.address = X.
//   T2.2 (priority): A delegates to another 7702-EOA → INVALID halt
//                     on 0xef byte (one-hop rule).
//   T2.4 (priority): A delegates to precompile 0x04 (IDENTITY) → echoes input.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/102/probe/check_delegatecall_7702.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	gtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

func newU64(v uint64) *uint64 { return &v }

func pragueChainConfig() *params.ChainConfig {
	zero := uint64(0)
	return &params.ChainConfig{
		ChainID:                 big.NewInt(1),
		HomesteadBlock:          new(big.Int),
		DAOForkBlock:            new(big.Int),
		EIP150Block:             new(big.Int),
		EIP155Block:             new(big.Int),
		EIP158Block:             new(big.Int),
		ByzantiumBlock:          new(big.Int),
		ConstantinopleBlock:     new(big.Int),
		PetersburgBlock:         new(big.Int),
		IstanbulBlock:           new(big.Int),
		MuirGlacierBlock:        new(big.Int),
		BerlinBlock:             new(big.Int),
		LondonBlock:             new(big.Int),
		TerminalTotalDifficulty: big.NewInt(0),
		ShanghaiTime:            &zero,
		CancunTime:              &zero,
		PragueTime:              newU64(0),
		OsakaTime:               newU64(0),
	}
}

func runFrame(code []byte, st *state.StateDB) ([]byte, *state.StateDB, error) {
	cfg := &runtime.Config{
		GasLimit:    5_000_000,
		Origin:      common.HexToAddress("0xcafe"),
		ChainConfig: pragueChainConfig(),
		State:       st,
		Time:        100,
		BlockNumber: big.NewInt(1),
		EVMConfig:   vm.Config{},
	}
	out, postState, err := runtime.Execute(code, nil, cfg)
	return out, postState, err
}

// callX: scaffold that CALLs X with no value, captures status,
// and returns memory[0..32] (status word).
func callX(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x00) // retLen
	out = append(out, 0x60, 0x00) // retOff
	out = append(out, 0x60, 0x00) // argsLen
	out = append(out, 0x60, 0x00) // argsOff
	out = append(out, 0x60, 0x00) // value
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a)       // GAS
	out = append(out, 0xf1)       // CALL → status
	out = append(out, 0x60, 0x00) // PUSH1 0
	out = append(out, 0x52)       // MSTORE
	out = append(out, 0x60, 0x20) // PUSH1 32
	out = append(out, 0x60, 0x00) // PUSH1 0
	out = append(out, 0xf3)       // RETURN
	return out
}

// xRuntimeDelegateCallA: X's runtime that DELEGATECALLs A with
// no args, no return buffer, then STOPs.
func xRuntimeDelegateCallA(addrA common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x00) // retLen
	out = append(out, 0x60, 0x00) // retOff
	out = append(out, 0x60, 0x00) // argsLen
	out = append(out, 0x60, 0x00) // argsOff
	out = append(out, 0x73)
	out = append(out, addrA.Bytes()...)
	out = append(out, 0x5a)       // GAS
	out = append(out, 0xf4)       // DELEGATECALL → status
	out = append(out, 0x50)       // POP
	out = append(out, 0x00)       // STOP
	return out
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

	addrX := common.HexToAddress("0x0000000000000000000000000000000000005555")
	addrA := common.HexToAddress("0x0000000000000000000000000000000000007777")
	addrA2 := common.HexToAddress("0x0000000000000000000000000000000000007778")
	addrB := common.HexToAddress("0x0000000000000000000000000000000000008888")

	// ── T1.1 (priority): SSTORE through DELEGATECALL + 7702 ──
	fmt.Println("[T1.1 priority] B does SSTORE — write lands at X's storage (not A's, not B's)")
	{
		// B's runtime: PUSH1 0x42 PUSH1 0 SSTORE STOP
		bRuntime := []byte{0x60, 0x42, 0x60, 0x00, 0x55, 0x00}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrX)
		st.SetCode(addrX, xRuntimeDelegateCallA(addrA), tracing.CodeChangeUnspecified)
		st.SetNonce(addrX, 1, tracing.NonceChangeUnspecified)

		_, post, err := runFrame(callX(addrX), st)
		check(fmt.Sprintf("T1.1: outer succeeds (err=%v)", err), err == nil)
		slot0 := common.Hash{}
		check(fmt.Sprintf("T1.1 (priority): X.storage[0] = 0x42 (DELEGATECALL+7702 preserved storage context)"),
			post.GetState(addrX, slot0)[31] == 0x42)
		check(fmt.Sprintf("T1.1: A.storage[0] = 0 (delegated EOA's storage untouched)"),
			post.GetState(addrA, slot0) == (common.Hash{}))
		check(fmt.Sprintf("T1.1: B.storage[0] = 0 (target code-source's storage untouched)"),
			post.GetState(addrB, slot0) == (common.Hash{}))
	}

	// ── T1.2: ADDRESS opcode returns X ───────────────────────
	fmt.Println("\n[T1.2] B's ADDRESS = X (the DELEGATECALL caller; not A, not B)")
	{
		// B's runtime: ADDRESS PUSH1 0 SSTORE STOP — writes ADDRESS to slot 0.
		bRuntime := []byte{0x30, 0x60, 0x00, 0x55, 0x00}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrX)
		st.SetCode(addrX, xRuntimeDelegateCallA(addrA), tracing.CodeChangeUnspecified)
		st.SetNonce(addrX, 1, tracing.NonceChangeUnspecified)

		_, post, err := runFrame(callX(addrX), st)
		check(fmt.Sprintf("T1.2: outer succeeds (err=%v)", err), err == nil)
		// X.storage[0] should be X's address (left-padded into the 32-byte slot).
		stored := post.GetState(addrX, common.Hash{})
		expected := common.BytesToHash(addrX.Bytes())
		check(fmt.Sprintf("T1.2: X.storage[0] = X (got %x, want %x)", stored, expected),
			stored == expected)
		// Cross-check: not A or B.
		check(fmt.Sprintf("T1.2: ADDRESS != A"), stored != common.BytesToHash(addrA.Bytes()))
		check(fmt.Sprintf("T1.2: ADDRESS != B"), stored != common.BytesToHash(addrB.Bytes()))
	}

	// ── T1.3 (priority): LOG.address = X ─────────────────────
	fmt.Println("\n[T1.3 priority] B does LOG0 — log.address = X (the executing account through DELEGATECALL)")
	{
		// B's runtime: PUSH1 0 PUSH1 0 LOG0 STOP — emit a single LOG0 with no data.
		bRuntime := []byte{0x60, 0x00, 0x60, 0x00, 0xa0, 0x00}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrX)
		st.SetCode(addrX, xRuntimeDelegateCallA(addrA), tracing.CodeChangeUnspecified)
		st.SetNonce(addrX, 1, tracing.NonceChangeUnspecified)

		_, post, err := runFrame(callX(addrX), st)
		check(fmt.Sprintf("T1.3: outer succeeds (err=%v)", err), err == nil)
		logs := post.Logs()
		check(fmt.Sprintf("T1.3: 1 log emitted (got %d)", len(logs)), len(logs) == 1)
		if len(logs) == 1 {
			check(fmt.Sprintf("T1.3 (priority): log.address = X (got %x, want %x)",
				logs[0].Address, addrX),
				logs[0].Address == addrX)
			check(fmt.Sprintf("T1.3: log.address != A and != B (sanity)"),
				logs[0].Address != addrA && logs[0].Address != addrB)
		}
	}

	// ── T2.2 (priority): chained 7702 → INVALID halt ──────────
	fmt.Println("\n[T2.2 priority] A delegates to another 7702-EOA A2 → INVALID halt (one-hop rule)")
	{
		// A2 is itself 7702-delegated (to B, but the 7702-A2 delegation
		// is invisible after the one-hop A→A2 resolution; A2's "code"
		// is treated as raw bytecode = its designator).
		bRuntime := []byte{0x00} // STOP — but won't be reached.
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrA2)
		st.SetCode(addrA2, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA2, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrA2), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		// X's runtime: DELEGATECALL A; capture status; STORE status; STOP.
		xRuntime := []byte{}
		xRuntime = append(xRuntime, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x73)
		xRuntime = append(xRuntime, addrA.Bytes()...)
		xRuntime = append(xRuntime, 0x5a, 0xf4) // GAS DELEGATECALL → status
		xRuntime = append(xRuntime, 0x60, 0x00) // PUSH1 0
		xRuntime = append(xRuntime, 0x55)       // SSTORE — slot 0 = status
		xRuntime = append(xRuntime, 0x00)       // STOP
		st.CreateAccount(addrX)
		st.SetCode(addrX, xRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrX, 1, tracing.NonceChangeUnspecified)

		_, post, err := runFrame(callX(addrX), st)
		check(fmt.Sprintf("T2.2: outer succeeds (err=%v)", err), err == nil)
		// Slot 0 should hold status = 0 (DELEGATECALL failed because the
		// resolved code starts with 0xef → INVALID opcode halt).
		status := post.GetState(addrX, common.Hash{})
		check(fmt.Sprintf("T2.2 (priority): inner DELEGATECALL status = 0 (INVALID halt on 0xef byte; got %x)",
			status),
			status == (common.Hash{}))
	}

	// ── T2.4 (priority): A delegates to precompile 0x04 (IDENTITY) ──
	fmt.Println("\n[T2.4 priority] A delegates to precompile 0x04 (IDENTITY) — DELEGATECALL works")
	{
		// IDENTITY echoes input. We DELEGATECALL A with some input
		// and verify the call succeeds (status = 1).
		identity := common.HexToAddress("0x0000000000000000000000000000000000000004")
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(identity), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		// X's runtime: DELEGATECALL A; SSTORE status to slot 0; STOP.
		xRuntime := []byte{}
		xRuntime = append(xRuntime, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x73)
		xRuntime = append(xRuntime, addrA.Bytes()...)
		xRuntime = append(xRuntime, 0x5a, 0xf4)
		xRuntime = append(xRuntime, 0x60, 0x00)
		xRuntime = append(xRuntime, 0x55)
		xRuntime = append(xRuntime, 0x00)
		st.CreateAccount(addrX)
		st.SetCode(addrX, xRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrX, 1, tracing.NonceChangeUnspecified)

		_, post, err := runFrame(callX(addrX), st)
		check(fmt.Sprintf("T2.4: outer succeeds (err=%v)", err), err == nil)
		status := post.GetState(addrX, common.Hash{})
		check(fmt.Sprintf("T2.4 (priority): DELEGATECALL to 7702-precompile A succeeds (status=1; got %x)",
			status),
			status[31] == 1)
	}

	// ── N1.2 control: DELEGATECALL into non-delegated contract ─
	fmt.Println("\n[N1.2 control] DELEGATECALL into non-delegated contract — H7 path doesn't fire")
	{
		// B's runtime: PUSH1 0x99 PUSH1 0 SSTORE STOP
		bRuntime := []byte{0x60, 0x99, 0x60, 0x00, 0x55, 0x00}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		// X DELEGATECALLs B directly (no 7702).
		xRuntime := xRuntimeDelegateCallA(addrB)
		st.CreateAccount(addrX)
		st.SetCode(addrX, xRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrX, 1, tracing.NonceChangeUnspecified)

		_, post, err := runFrame(callX(addrX), st)
		check(fmt.Sprintf("N1.2: outer succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("N1.2: X.storage[0] = 0x99 (no 7702; standard DELEGATECALL preserves storage)"),
			post.GetState(addrX, common.Hash{})[31] == 0x99)
		check(fmt.Sprintf("N1.2: B.storage[0] = 0 (target's own storage untouched)"),
			post.GetState(addrB, common.Hash{}) == (common.Hash{}))
	}

	// ── Sanity: pre-state designator length ──────────────────
	fmt.Println("\n[sanity] designator pre-state for A is 23 bytes")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		check(fmt.Sprintf("A.code length = 23 (got %d)", len(st.GetCode(addrA))),
			len(st.GetCode(addrA)) == 23)
		check(fmt.Sprintf("A.code[0..3] = 0xef0100"),
			bytes.Equal(st.GetCode(addrA)[0:3], []byte{0xef, 0x01, 0x00}))
	}

	// Need to fund test addresses with non-zero balance for some test
	// scenarios (so balance-handling code paths are exercised).
	_ = uint256.NewInt

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
