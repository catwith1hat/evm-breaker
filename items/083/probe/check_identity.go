// check_identity.go — empirical anchor for item #83's
// EIP-7702 executing-account-identity-preservation audit.
//
// Builds StateDB scenarios with A → B (and L2.1's nested A → B,
// C → D) delegation patterns, runs scaffolds that CALL or
// DELEGATECALL the delegated authority, and asserts that
// identity-reading opcodes (ADDRESS, CALLER, SLOAD/SSTORE,
// TLOAD/TSTORE, SELFBALANCE, LOG_N) resolve against the
// executing account, not the bytecode source.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/083/probe/check_identity.go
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
		GasLimit:    1_000_000,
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

// callTarget returns bytecode that does CALL(target) with all gas,
// 32-byte return buffer at memory[0..32], status saved at memory[32..64],
// then RETURNs 64 bytes.
func callTarget(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x20) // PUSH1 32 (retLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (retOff)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsOff)
	out = append(out, 0x60, 0x00) // PUSH1 0 (value)
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a) // GAS
	out = append(out, 0xf1) // CALL → pushes status
	out = append(out, 0x60, 0x20, 0x52)
	// RETURN memory[0..64]
	out = append(out, 0x60, 0x40, 0x60, 0x00, 0xf3)
	return out
}

// delegateCallTarget — like callTarget, but DELEGATECALL.
func delegateCallTarget(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x20) // PUSH1 32 (retLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (retOff)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsOff)
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a) // GAS
	out = append(out, 0xf4) // DELEGATECALL → pushes status (no value arg)
	out = append(out, 0x60, 0x20, 0x52)
	out = append(out, 0x60, 0x40, 0x60, 0x00, 0xf3)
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

	addrA := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	addrB := common.HexToAddress("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	addrC := common.HexToAddress("0xcccccccccccccccccccccccccccccccccccccccc")
	addrD := common.HexToAddress("0xdddddddddddddddddddddddddddddddddddddddd")

	// "contract" address used by runtime.Execute for our scaffold:
	scaffoldAddr := common.BytesToAddress([]byte("contract"))

	// Helper: pre-populate A → B 7702 delegation with given B code.
	setupAB := func(bCode []byte, balanceA, balanceB uint64) *state.StateDB {
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrB, uint256.NewInt(balanceB), tracing.BalanceChangeUnspecified)

		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrA, uint256.NewInt(balanceA), tracing.BalanceChangeUnspecified)
		return st
	}

	// ── A1.1 (priority): ADDRESS == A under direct CALL into A ──
	fmt.Println("[A1.1 priority] ADDRESS opcode pushes A (NOT B) inside delegated frame")
	{
		// B's code: ADDRESS PUSH0 MSTORE PUSH1 32 PUSH0 RETURN
		bCode := []byte{
			0x30,       // ADDRESS
			0x5f,       // PUSH0
			0x52,       // MSTORE
			0x60, 0x20, // PUSH1 32
			0x5f,       // PUSH0
			0xf3,       // RETURN
		}
		st := setupAB(bCode, 0, 0)
		out, _, err := runFrame(callTarget(addrA), st)
		check(fmt.Sprintf("A1.1: outer frame succeeded, got 64 bytes (err=%v)", err),
			err == nil && len(out) == 64)
		status := new(big.Int).SetBytes(out[32:64])
		check(fmt.Sprintf("A1.1: inner CALL status = 1 (got %v)", status),
			status.Sign() == 1)
		// memory[0..32] is the 32-byte address pushed by ADDRESS, left-padded.
		// The address we're checking is A.
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("A1.1 (priority): ADDRESS = A (got %x, want %x)", gotAddr, addrA),
			gotAddr == addrA)
		// Cross-check: address is NOT B.
		check(fmt.Sprintf("A1.1: ADDRESS != B (sanity)"), gotAddr != addrB)
	}

	// ── R1.1: CALLER == scaffold address ──
	fmt.Println("\n[R1.1] CALLER opcode pushes the parent frame's executing account")
	{
		// B's code: CALLER PUSH0 MSTORE RETURN(32, 0)
		bCode := []byte{
			0x33, 0x5f, 0x52, 0x60, 0x20, 0x5f, 0xf3,
		}
		st := setupAB(bCode, 0, 0)
		out, _, err := runFrame(callTarget(addrA), st)
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("R1.1: CALLER = scaffold (got %x, want %x, err=%v)",
			gotAddr, scaffoldAddr, err),
			err == nil && gotAddr == scaffoldAddr)
	}

	// ── S1.1 (priority): SSTORE lands in A's storage ────────────
	fmt.Println("\n[S1.1 priority] SSTORE inside delegated frame namespaces on A's storage")
	{
		// B's code: PUSH1 0x42 PUSH0 SSTORE STOP
		bCode := []byte{
			0x60, 0x42, // PUSH1 0x42
			0x5f,       // PUSH0
			0x55,       // SSTORE
			0x00,       // STOP
		}
		st := setupAB(bCode, 0, 0)
		_, post, err := runFrame(callTarget(addrA), st)
		check(fmt.Sprintf("S1.1: outer frame succeeded (err=%v)", err), err == nil)
		// A's slot 0 should now hold 0x42.
		valA := post.GetState(addrA, common.Hash{})
		check(fmt.Sprintf("S1.1 (priority): storage(A, 0) = 0x42 (got %x)", valA),
			valA[31] == 0x42 && valA[30] == 0x00)
		// B's slot 0 should still be 0 (untouched).
		valB := post.GetState(addrB, common.Hash{})
		check(fmt.Sprintf("S1.1: storage(B, 0) = 0 (got %x)", valB),
			valB == (common.Hash{}))
	}

	// ── T1.1: TSTORE/TLOAD namespace on A ────────────────────────
	fmt.Println("\n[T1.1] TSTORE/TLOAD operate on A's transient storage; round-trip returns the stored value")
	{
		// B's code:
		//   PUSH1 0x77 PUSH0 TSTORE   (set transient[A][0] = 0x77)
		//   PUSH0 TLOAD               (load it back)
		//   PUSH0 MSTORE              (store result at memory[0..32])
		//   PUSH1 32 PUSH0 RETURN
		bCode := []byte{
			0x60, 0x77, // PUSH1 0x77
			0x5f,       // PUSH0
			0x5d,       // TSTORE
			0x5f,       // PUSH0
			0x5c,       // TLOAD
			0x5f,       // PUSH0
			0x52,       // MSTORE
			0x60, 0x20, // PUSH1 32
			0x5f,       // PUSH0
			0xf3,       // RETURN
		}
		st := setupAB(bCode, 0, 0)
		out, _, err := runFrame(callTarget(addrA), st)
		got := new(big.Int).SetBytes(out[0:32])
		check(fmt.Sprintf("T1.1: TLOAD round-trip = 0x77 (got %x, err=%v)", got, err),
			err == nil && got.Cmp(big.NewInt(0x77)) == 0)
	}

	// ── SB1.1 (priority): SELFBALANCE == A's balance ────────────
	fmt.Println("\n[SB1.1 priority] SELFBALANCE pushes A's balance (NOT B's)")
	{
		// B's code: SELFBALANCE PUSH0 MSTORE RETURN(32, 0)
		bCode := []byte{
			0x47,       // SELFBALANCE
			0x5f, 0x52,
			0x60, 0x20, 0x5f, 0xf3,
		}
		st := setupAB(bCode, 7, 99)
		out, _, err := runFrame(callTarget(addrA), st)
		got := new(big.Int).SetBytes(out[0:32])
		check(fmt.Sprintf("SB1.1 (priority): SELFBALANCE = 7 (A's balance, NOT 99 = B's; got %v, err=%v)",
			got, err),
			err == nil && got.Cmp(big.NewInt(7)) == 0)
	}

	// ── L1.1 (priority): LOG.address == A under direct CALL ─────
	fmt.Println("\n[L1.1 priority] LOG_N emitted from B's code uses address = A (the executing account)")
	{
		// B's code: PUSH0 PUSH0 LOG0 STOP
		bCode := []byte{0x5f, 0x5f, 0xa0, 0x00}
		st := setupAB(bCode, 0, 0)
		_, post, err := runFrame(callTarget(addrA), st)
		check(fmt.Sprintf("L1.1: outer frame succeeded (err=%v)", err), err == nil)
		logs := post.Logs()
		check(fmt.Sprintf("L1.1: exactly 1 log emitted (got %d)", len(logs)),
			len(logs) == 1)
		if len(logs) == 1 {
			check(fmt.Sprintf("L1.1 (priority): log.address = A (got %x, want %x)",
				logs[0].Address, addrA),
				logs[0].Address == addrA)
			check(fmt.Sprintf("L1.1: log.address != B (sanity)"),
				logs[0].Address != addrB)
		}
	}

	// ── L1.2 (priority): LOG.address under DELEGATECALL through 7702 ─
	fmt.Println("\n[L1.2 priority] DELEGATECALL through A → B preserves outer frame's identity")
	{
		// B's code: PUSH0 PUSH0 LOG0 STOP
		bCode := []byte{0x5f, 0x5f, 0xa0, 0x00}
		st := setupAB(bCode, 0, 0)

		// Scaffold: DELEGATECALL into A.
		// Inside DELEGATECALL: 7702 resolves A → B's code; the executing
		// account is preserved as the scaffold's address (DELEGATECALL
		// preserves identity from parent frame).
		// So LOG should be attributed to scaffoldAddr.
		_, post, err := runFrame(delegateCallTarget(addrA), st)
		check(fmt.Sprintf("L1.2: outer frame succeeded (err=%v)", err), err == nil)
		logs := post.Logs()
		check(fmt.Sprintf("L1.2: exactly 1 log emitted (got %d)", len(logs)),
			len(logs) == 1)
		if len(logs) == 1 {
			check(fmt.Sprintf("L1.2 (priority): log.address = scaffold (got %x, want %x — DELEGATECALL preserves identity)",
				logs[0].Address, scaffoldAddr),
				logs[0].Address == scaffoldAddr)
			check(fmt.Sprintf("L1.2: log.address != A and != B (sanity)"),
				logs[0].Address != addrA && logs[0].Address != addrB)
		}
	}

	// ── L2.1 (priority): 4-layer composition ────────────────────
	// scaffold → CALL C → 7702 resolves C to D's code → D DELEGATECALL A
	//          → 7702 resolves A to B's code → B emits LOG.
	// LOG.address should be C (DELEGATECALL preserves D-frame identity = C).
	fmt.Println("\n[L2.1 priority] 4-layer: CALL C → 7702→D → DELEGATECALL A → 7702→B → LOG")
	fmt.Println("   Expected: LOG.address = C (D's frame inherits C's identity per 7702;")
	fmt.Println("   DELEGATECALL preserves it; the inner 7702→B overwrites only bytecode)")
	{
		// B's code: PUSH0 PUSH0 LOG0 STOP — emit a log with no data, no topics.
		bCode := []byte{0x5f, 0x5f, 0xa0, 0x00}

		// D's code: DELEGATECALL into A.
		// Bytecode: PUSH1 0 (retLen=0), PUSH1 0 (retOff), PUSH1 0 (argsLen),
		//           PUSH1 0 (argsOff), PUSH20 A, GAS, DELEGATECALL, STOP.
		dCode := []byte{
			0x60, 0x00, // PUSH1 0 retLen
			0x60, 0x00, // PUSH1 0 retOff
			0x60, 0x00, // PUSH1 0 argsLen
			0x60, 0x00, // PUSH1 0 argsOff
			0x73,       // PUSH20 A
		}
		dCode = append(dCode, addrA.Bytes()...)
		dCode = append(dCode, 0x5a, 0xf4, 0x00) // GAS, DELEGATECALL, STOP

		// Build state: A delegated to B, C delegated to D.
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())

		st.CreateAccount(addrB)
		st.SetCode(addrB, bCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrD)
		st.SetCode(addrD, dCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrD, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrC)
		st.SetCode(addrC, gtypes.AddressToDelegation(addrD), tracing.CodeChangeUnspecified)
		st.SetNonce(addrC, 1, tracing.NonceChangeUnspecified)

		// Scaffold: CALL into C.
		_, post, err := runFrame(callTarget(addrC), st)
		check(fmt.Sprintf("L2.1: outer frame succeeded (err=%v)", err), err == nil)
		logs := post.Logs()
		check(fmt.Sprintf("L2.1: exactly 1 log emitted (got %d)", len(logs)),
			len(logs) == 1)
		if len(logs) == 1 {
			// CALL into C: inside C's frame, executing_account = C (the on-stack target).
			// 7702 resolves C → D's code; bytecode is now D's, but executing_account = C.
			// D executes DELEGATECALL A: child's executing_account = parent's = C.
			// 7702 resolves A → B's code; bytecode is now B's, but executing_account = C.
			// B emits LOG → log.address = C.
			check(fmt.Sprintf("L2.1 (priority): log.address = C (got %x, want %x)",
				logs[0].Address, addrC),
				logs[0].Address == addrC)
			check(fmt.Sprintf("L2.1: log.address != D, A, B, scaffold (sanity)"),
				logs[0].Address != addrD &&
					logs[0].Address != addrA &&
					logs[0].Address != addrB &&
					logs[0].Address != scaffoldAddr)
		}
	}

	// ── BAL1: BALANCE(ADDRESS) returns A's balance ──────────────
	fmt.Println("\n[BAL1] BALANCE(ADDRESS) inside delegated frame returns A's balance")
	{
		// B's code: ADDRESS BALANCE PUSH0 MSTORE RETURN(32, 0)
		bCode := []byte{
			0x30,       // ADDRESS
			0x31,       // BALANCE
			0x5f, 0x52,
			0x60, 0x20, 0x5f, 0xf3,
		}
		st := setupAB(bCode, 7, 99)
		out, _, err := runFrame(callTarget(addrA), st)
		got := new(big.Int).SetBytes(out[0:32])
		check(fmt.Sprintf("BAL1: BALANCE(ADDRESS) = 7 (A's balance, NOT 99 = B's; got %v, err=%v)",
			got, err),
			err == nil && got.Cmp(big.NewInt(7)) == 0)
	}

	// ── E1: identity opcodes also work without 7702 (control) ──
	fmt.Println("\n[E1 control] without 7702: ADDRESS in B returns B (when B is CALLed directly)")
	{
		// B's code: ADDRESS PUSH0 MSTORE RETURN(32, 0)
		bCode := []byte{0x30, 0x5f, 0x52, 0x60, 0x20, 0x5f, 0xf3}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		out, _, err := runFrame(callTarget(addrB), st)
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("E1: ADDRESS in direct B-call = B (got %x, want %x, err=%v)",
			gotAddr, addrB, err),
			err == nil && gotAddr == addrB)
		check(fmt.Sprintf("E1: ADDRESS != A (sanity — no delegation here)"),
			gotAddr != addrA)
	}

	// ── Verify sanity of pre-state in setupAB ──
	fmt.Println("\n[sanity] designator pre-state for A is correct")
	{
		bCode := []byte{0x00} // STOP
		st := setupAB(bCode, 0, 0)
		check(fmt.Sprintf("A.code length = 23"), len(st.GetCode(addrA)) == 23)
		check(fmt.Sprintf("A.code[0..3] = 0xef0100"),
			bytes.Equal(st.GetCode(addrA)[0:3], []byte{0xef, 0x01, 0x00}))
		check(fmt.Sprintf("A.code[3..23] = B"),
			bytes.Equal(st.GetCode(addrA)[3:23], addrB.Bytes()))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
