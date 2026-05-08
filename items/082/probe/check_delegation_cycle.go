// check_delegation_cycle.go — empirical anchor for item #82's
// EIP-7702 one-hop delegation-resolution audit.
//
// Builds StateDB scenarios with cyclic and chained designators
// and verifies that:
//   1. CALL A returns status=0 (the inner frame halted INVALID
//      on the leading 0xef byte of the resolved-but-still-marker
//      bytecode).
//   2. The inner frame's returndata is empty (the chain's tail
//      contract C is never executed — its 42-returning code is
//      ignored).
//   3. EXTCODESIZE(A) still returns 23 (raw designator length;
//      EXTCODE* uses the non-resolving accessor).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/082/probe/check_delegation_cycle.go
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

func runFrame(code []byte, st *state.StateDB) ([]byte, uint64, error, *state.StateDB) {
	var gasUsed uint64
	cfg := &runtime.Config{
		GasLimit:    1_000_000,
		Origin:      common.HexToAddress("0xcafe"),
		ChainConfig: pragueChainConfig(),
		State:       st,
		Time:        100,
		BlockNumber: big.NewInt(1),
		EVMConfig: vm.Config{
			Tracer: &tracing.Hooks{
				OnTxEnd: func(r *gtypes.Receipt, _ error) {
					gasUsed = r.GasUsed
				},
			},
		},
	}
	out, postState, err := runtime.Execute(code, nil, cfg)
	return out, gasUsed, err, postState
}

// callAndReport returns bytecode that does CALL(target) with
// 32-byte return buffer, then MSTOREs (status, retdata) into
// memory[0..64] and RETURNs 64 bytes.
//   memory[0..32]  = retdata (32 bytes from the inner frame's
//                    return — zeros if the call failed or no data)
//   memory[32..64] = status (1 if call succeeded, 0 if failed)
func callAndReport(target common.Address) []byte {
	out := []byte{}
	// CALL signature: gas, to, value, argsOffset, argsLen, retOffset, retLen.
	// Push retLen (32), retOffset (0), argsLen (0), argsOffset (0), value (0).
	out = append(out, 0x60, 0x20) // PUSH1 32 (retLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (retOffset)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsOffset)
	out = append(out, 0x60, 0x00) // PUSH1 0 (value)
	// PUSH20 target
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	// GAS
	out = append(out, 0x5a)
	// CALL — pushes status onto stack
	out = append(out, 0xf1)
	// MSTORE status at memory[32]
	out = append(out, 0x60, 0x20) // PUSH1 32 (offset)
	out = append(out, 0x52)       // MSTORE — pops (offset, value); offset is top, but stack
	// Wait — stack after CALL is [status]. We need stack [status, offset] with offset on top.
	// Actually MSTORE pops offset (top) and value (next). So stack must be (top→) offset, value.
	// After CALL: stack = [status]. We need to PUSH offset on top: [status, offset].
	// Then MSTORE pops offset (top) and value (status) — good.
	// But the "PUSH1 32" above came BEFORE MSTORE — let me redo.
	// Actually the above is fine: after CALL the stack has [status, ...].
	// We then PUSH1 32 → [status, ..., 32]. MSTORE pops 32 (offset) and status (value). ✓
	// Note: the stack also retains the "..." from before — but those PUSHes were consumed by CALL.
	// CALL pops 7 args (gas, to, value, argsOff, argsLen, retOff, retLen) and pushes 1 (status).
	// So stack after CALL has only [status] from CALL plus whatever was below. Since this is
	// the test contract's outer frame, nothing is below.

	// Return memory[0..64]
	out = append(out, 0x60, 0x40) // PUSH1 64 (length)
	out = append(out, 0x60, 0x00) // PUSH1 0 (offset)
	out = append(out, 0xf3)       // RETURN
	return out
}

// returnFortyTwoCode produces bytecode that returns 42 as a
// 32-byte big-endian word. This is the "C" tail of the chain.
func returnFortyTwoCode() []byte {
	return []byte{
		0x60, 0x2a, // PUSH1 0x2A (= 42)
		0x60, 0x00, // PUSH1 0
		0x52,       // MSTORE
		0x60, 0x20, // PUSH1 32
		0x60, 0x00, // PUSH1 0
		0xf3,       // RETURN
	}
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

	// ── C1 (priority): two-address cycle A → B → A ─────────────
	fmt.Println("[C1 priority] cycle A→B→A — CALL A halts INVALID on byte 0xef")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrB)
		st.SetCode(addrB, gtypes.AddressToDelegation(addrA), tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		out, _, err, _ := runFrame(callAndReport(addrA), st)
		check(fmt.Sprintf("C1: outer frame succeeds (err=%v)", err),
			err == nil && len(out) == 64)
		// memory[32..64] holds the inner CALL's status. status = 0 (failed)
		// means the inner frame halted (INVALID-opcode in our case).
		status := new(big.Int).SetBytes(out[32:64])
		check(fmt.Sprintf("C1: inner CALL status = 0 (INVALID halt expected; got %v)", status),
			status.Sign() == 0)
		// memory[0..32] is the inner frame's return data — should be all zeros
		// because the inner frame halted before any RETURN.
		check(fmt.Sprintf("C1: inner returndata empty (memory[0..32] = 32 zeros)"),
			bytes.Equal(out[0:32], make([]byte, 32)))
	}

	// ── C2: self-delegation A → A ───────────────────────────────
	fmt.Println("\n[C2] self-delegation A→A — same INVALID-halt behavior")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrA), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		out, _, err, _ := runFrame(callAndReport(addrA), st)
		check(fmt.Sprintf("C2: outer frame succeeds (err=%v)", err), err == nil && len(out) == 64)
		status := new(big.Int).SetBytes(out[32:64])
		check(fmt.Sprintf("C2: inner CALL status = 0 (got %v)", status), status.Sign() == 0)
		check(fmt.Sprintf("C2: inner returndata empty"),
			bytes.Equal(out[0:32], make([]byte, 32)))
	}

	// ── C3 (priority): chain A → B → C, C returns 42 ───────────
	fmt.Println("\n[C3 priority] chain A→B→C with C returning 42 — must NOT return 42")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		// C: real contract that returns 42.
		st.CreateAccount(addrC)
		st.SetCode(addrC, returnFortyTwoCode(), tracing.CodeChangeUnspecified)
		st.SetNonce(addrC, 1, tracing.NonceChangeUnspecified)
		// B: delegated to C.
		st.CreateAccount(addrB)
		st.SetCode(addrB, gtypes.AddressToDelegation(addrC), tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)
		// A: delegated to B.
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		out, _, err, _ := runFrame(callAndReport(addrA), st)
		check(fmt.Sprintf("C3: outer frame succeeds (err=%v)", err), err == nil && len(out) == 64)
		// Critical: status MUST be 0. A multi-hop client would chase A→B→C
		// and return status=1 with retdata=42.
		status := new(big.Int).SetBytes(out[32:64])
		check(fmt.Sprintf("C3 (priority): inner CALL status = 0 (one-hop only; got %v)", status),
			status.Sign() == 0)
		// Critical: returndata MUST be empty (NOT 42).
		retdata := new(big.Int).SetBytes(out[0:32])
		check(fmt.Sprintf("C3 (priority): inner returndata = 0 (NOT 42 — C's code never executed; got %v)",
			retdata),
			retdata.Sign() == 0)
		// Cross-check: just sanity-verify that C's code does return 42 if
		// CALLed directly (proves our bytecode is right).
		out2, _, err2, _ := runFrame(callAndReport(addrC), st.Copy())
		check(fmt.Sprintf("C3 sanity: direct CALL C returns status=1, retdata=42 (err=%v)", err2),
			err2 == nil && len(out2) == 64)
		statusC := new(big.Int).SetBytes(out2[32:64])
		retdataC := new(big.Int).SetBytes(out2[0:32])
		check(fmt.Sprintf("C3 sanity: direct CALL C status=1 (got %v)", statusC),
			statusC.Sign() == 1)
		check(fmt.Sprintf("C3 sanity: direct CALL C retdata=42 (got %v)", retdataC),
			retdataC.Cmp(big.NewInt(42)) == 0)
	}

	// ── C4: EXTCODE* on cycle ───────────────────────────────────
	fmt.Println("\n[C4] EXTCODESIZE/EXTCODEHASH on cycle A→B→A — return designator (raw) bytes")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrB)
		st.SetCode(addrB, gtypes.AddressToDelegation(addrA), tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		// Test contract: PUSH20 A, EXTCODESIZE, MSTORE, RETURN(0, 32).
		code := []byte{0x73}
		code = append(code, addrA.Bytes()...)
		code = append(code, 0x3b) // EXTCODESIZE
		code = append(code, 0x60, 0x00, 0x52)
		code = append(code, 0x60, 0x20, 0x60, 0x00, 0xf3)
		out, _, err, _ := runFrame(code, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("C4: EXTCODESIZE(A) = 23 (raw designator length, NOT B's len; got %d, err=%v)",
			got, err),
			err == nil && got.Cmp(big.NewInt(23)) == 0)
	}

	// ── Confirm A→B→C: EXTCODESIZE on A returns 23 ─────────────
	fmt.Println("\n[C4b] in chain A→B→C: EXTCODESIZE(A) = 23, EXTCODESIZE(B) = 23, EXTCODESIZE(C) = real")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrC)
		st.SetCode(addrC, returnFortyTwoCode(), tracing.CodeChangeUnspecified)
		cLen := len(returnFortyTwoCode())
		st.SetNonce(addrC, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrB)
		st.SetCode(addrB, gtypes.AddressToDelegation(addrC), tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		// EXTCODESIZE on each.
		extCode := func(target common.Address) []byte {
			c := []byte{0x73}
			c = append(c, target.Bytes()...)
			c = append(c, 0x3b, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3)
			return c
		}
		outA, _, _, _ := runFrame(extCode(addrA), st.Copy())
		outB, _, _, _ := runFrame(extCode(addrB), st.Copy())
		outC, _, _, _ := runFrame(extCode(addrC), st.Copy())
		check(fmt.Sprintf("EXTCODESIZE(A) = 23 (got %d)", new(big.Int).SetBytes(outA)),
			new(big.Int).SetBytes(outA).Cmp(big.NewInt(23)) == 0)
		check(fmt.Sprintf("EXTCODESIZE(B) = 23 (got %d)", new(big.Int).SetBytes(outB)),
			new(big.Int).SetBytes(outB).Cmp(big.NewInt(23)) == 0)
		check(fmt.Sprintf("EXTCODESIZE(C) = %d (got %d)",
			cLen, new(big.Int).SetBytes(outC)),
			new(big.Int).SetBytes(outC).Cmp(big.NewInt(int64(cLen))) == 0)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
