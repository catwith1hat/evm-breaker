// check_value_transfer_destination.go — empirical anchor for
// item #152's CALL value-transfer destination audit (EIP-7702
// delegated EOAs).
//
// Strategy: build a delegated EOA `A → T` whose target T's code
// reads BALANCE(A), BALANCE(T), and CALLVALUE and returns them
// in 96 bytes. Caller C does `CALL A` with a non-zero value;
// after the call, verify the post-state via direct StateDB
// reads and the inner-frame view via T's return data.
//
// Verifies (per items/152/README.md):
//   * H1: V transfers from C to A (the called address), not T.
//   * H2: transfer happens BEFORE designator resolution — T's
//          code sees the post-transfer A.balance.
//   * H3: V is exposed as CALLVALUE inside T's code.
//   * H4: BALANCE(A) inside T = post-transfer A.balance;
//          BALANCE(T) unchanged at 0.
//
// Plus four edge cases:
//   * F1.2: V = 0
//   * F1.3: V > C.balance → ErrInsufficientBalance
//   * F2.2: T's body REVERTs → snapshot rollback restores balances
//   * F2.4: delegation cycle A→B→A — transfer to A, then 0xef
//          aborts the frame, rollback restores balances.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/152/probe/check_value_transfer_destination.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

var (
	caller = common.BytesToAddress([]byte("caller"))
	A      = common.HexToAddress("0x000000000000000000000000000000000000aaaa")
	T      = common.HexToAddress("0x000000000000000000000000000000000000bbbb")
)

func freshState() *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	return sdb
}

func pragueConfig() *params.ChainConfig {
	pragueTime := uint64(0)
	cfg := *params.MainnetChainConfig
	cfg.PragueTime = &pragueTime
	return &cfg
}

// tCodeReportBalances: T's runtime that records (BALANCE(A),
// BALANCE(T), CALLVALUE) in a 96-byte return buffer.
//
//	ADDRESS                 ; self = A (per #83)
//	BALANCE                 ; BALANCE(A)
//	PUSH1 0 ; MSTORE        ; mem[0..32] = BALANCE(A)
//	PUSH20 T ; BALANCE      ; BALANCE(T)
//	PUSH1 32 ; MSTORE       ; mem[32..64] = BALANCE(T)
//	CALLVALUE               ; CALLVALUE
//	PUSH1 64 ; MSTORE       ; mem[64..96] = CALLVALUE
//	PUSH1 96 ; PUSH1 0
//	RETURN
func tCodeReportBalances() []byte {
	out := []byte{
		0x30,             // ADDRESS
		0x31,             // BALANCE (of self/A)
		0x60, 0x00, 0x52, // PUSH1 0; MSTORE
		0x73, // PUSH20 T
	}
	out = append(out, T.Bytes()...)
	out = append(out, 0x31)             // BALANCE
	out = append(out, 0x60, 0x20, 0x52) // PUSH1 32; MSTORE
	out = append(out, 0x34)             // CALLVALUE
	out = append(out, 0x60, 0x40, 0x52) // PUSH1 64; MSTORE
	out = append(out, 0x60, 0x60)       // PUSH1 96
	out = append(out, 0x60, 0x00)       // PUSH1 0
	out = append(out, 0xF3)             // RETURN
	return out
}

// tCodeRevert: T's runtime that REVERTs unconditionally.
//
//	PUSH1 0 ; PUSH1 0 ; REVERT
func tCodeRevert() []byte {
	return []byte{0x60, 0x00, 0x60, 0x00, 0xFD}
}

// callerWithValue: caller code that does
// `CALL gas, A, value, 0, 0, 0, 96` and RETURNs the 96-byte
// buffer (the inner CALL's return data, when present).
func callerWithValue(addr common.Address, value uint64) []byte {
	c := []byte{
		0x60, 0x60, // PUSH1 96 retSize
		0x60, 0x00, // PUSH1 0  retOffset
		0x60, 0x00, // PUSH1 0  argsSize
		0x60, 0x00, // PUSH1 0  argsOffset
	}
	if value <= 0xFF {
		c = append(c, 0x60, byte(value)) // PUSH1 value
	} else {
		// PUSH4 (4-byte big-endian)
		c = append(c,
			0x63,
			byte(value>>24),
			byte(value>>16),
			byte(value>>8),
			byte(value))
	}
	c = append(c, 0x73)
	c = append(c, addr.Bytes()...)
	c = append(c, 0x62, 0x10, 0x00, 0x00) // PUSH3 gas
	c = append(c, 0xF1)                   // CALL
	c = append(c, 0x50)                   // POP success
	c = append(c, 0x60, 0x60, 0x60, 0x00, 0xF3) // RETURN 96 bytes from mem[0..96]
	return c
}

// readU64 extracts the low 64 bits of a 32-byte big-endian
// value at ret[offset:offset+32].
func readU64(ret []byte, offset int) uint64 {
	if len(ret) < offset+32 {
		return 0
	}
	var v uint64
	for i := offset + 24; i < offset+32; i++ {
		v = v<<8 | uint64(ret[i])
	}
	return v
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

	designator := types.AddressToDelegation(T)

	// ───────────────────────────────────────────────────────────────
	// F1.1 priority: CALL A with V=100. C → A; T receives nothing.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("[F1.1] CALL A with V=100: caller → A, T unchanged")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeReportBalances(), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		// A.balance = 0 explicitly. T.balance = 0.
		sdb.CreateAccount(caller)
		sdb.AddBalance(caller, uint256.NewInt(1000), tracing.BalanceChangeUnspecified)
		sdb.SetCode(caller, callerWithValue(A, 100), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("return is 96 bytes (got %d)", len(ret)), len(ret) == 96)

		// Inner-frame view: BALANCE(A) = 100 (post-transfer),
		// BALANCE(T) = 0 (unchanged), CALLVALUE = 100.
		balanceA := readU64(ret, 0)
		balanceT := readU64(ret, 32)
		callValue := readU64(ret, 64)
		check(fmt.Sprintf("inner BALANCE(A) = 100 (got %d) — H4", balanceA),
			balanceA == 100)
		check(fmt.Sprintf("inner BALANCE(T) = 0 (got %d) — H1 (T never receives V)", balanceT),
			balanceT == 0)
		check(fmt.Sprintf("inner CALLVALUE = 100 (got %d) — H3", callValue),
			callValue == 100)

		// Post-state via StateDB.
		check(fmt.Sprintf("caller.balance = 900 (got %s)", sdb.GetBalance(caller).Dec()),
			sdb.GetBalance(caller).Uint64() == 900)
		check(fmt.Sprintf("A.balance = 100 (got %s) — H1", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 100)
		check(fmt.Sprintf("T.balance = 0 (got %s) — H1", sdb.GetBalance(T).Dec()),
			sdb.GetBalance(T).Uint64() == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F1.2: V=0 — no balance change; T's code still runs.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.2] CALL A with V=0: no balance change; T still runs")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeReportBalances(), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.AddBalance(caller, uint256.NewInt(500), tracing.BalanceChangeUnspecified)
		sdb.SetCode(caller, callerWithValue(A, 0), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check("inner BALANCE(A) = 0", readU64(ret, 0) == 0)
		check("inner CALLVALUE = 0", readU64(ret, 64) == 0)
		check(fmt.Sprintf("caller.balance unchanged at 500 (got %s)",
			sdb.GetBalance(caller).Dec()), sdb.GetBalance(caller).Uint64() == 500)
		check("A.balance unchanged at 0", sdb.GetBalance(A).Uint64() == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F1.3: V > caller.balance → CALL pushes 0 (insufficient
	// balance error in the inner frame; outer frame succeeds).
	// State must be unchanged.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.3] CALL A with V=2000 > caller.balance=10 — CALL fails; state unchanged")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeReportBalances(), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.AddBalance(caller, uint256.NewInt(10), tracing.BalanceChangeUnspecified)
		sdb.SetCode(caller, callerWithValue(A, 2000), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("outer execution succeeds (err=%v)", err), err == nil)
		// Return buffer is 96 bytes of zeros — T's code never ran
		// (CALL aborted on insufficient balance before designator
		// resolution).
		zero := make([]byte, 96)
		check(fmt.Sprintf("return buffer is all zeros (T did not run; got tail %x)", ret[len(ret)-8:]),
			bytes.Equal(ret, zero))
		check(fmt.Sprintf("caller.balance unchanged at 10 (got %s)",
			sdb.GetBalance(caller).Dec()), sdb.GetBalance(caller).Uint64() == 10)
		check("A.balance unchanged at 0", sdb.GetBalance(A).Uint64() == 0)
		check("T.balance unchanged at 0", sdb.GetBalance(T).Uint64() == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F2.2: T's body REVERTs after the transfer. Snapshot rollback
	// restores caller.balance and A.balance — net unchanged.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.2] T body REVERTs — snapshot rollback restores balances")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeRevert(), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.AddBalance(caller, uint256.NewInt(1000), tracing.BalanceChangeUnspecified)
		sdb.SetCode(caller, callerWithValue(A, 200), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("outer execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("caller.balance unchanged at 1000 (got %s)",
			sdb.GetBalance(caller).Dec()), sdb.GetBalance(caller).Uint64() == 1000)
		check(fmt.Sprintf("A.balance restored to 0 (got %s)", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F2.4 priority: delegation cycle A→B→A. Transfer to A
	// happens; B's raw code (= 0xef0100||A) runs first byte 0xef
	// → InvalidOpcode → snapshot rollback.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.4] delegation cycle A→B→A: transfer to A, then 0xef aborts; rollback restores")
	{
		B := common.HexToAddress("0x000000000000000000000000000000000000bbb1")
		sdb := freshState()
		// A delegated to B; B delegated to A.
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, types.AddressToDelegation(B), tracing.CodeChangeAuthorization)
		sdb.CreateAccount(B)
		sdb.SetNonce(B, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(B, types.AddressToDelegation(A), tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.AddBalance(caller, uint256.NewInt(500), tracing.BalanceChangeUnspecified)
		sdb.SetCode(caller, callerWithValue(A, 100), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("outer execution succeeds (err=%v)", err), err == nil)
		// All balances restored to pre-CALL state.
		check(fmt.Sprintf("caller.balance unchanged at 500 (got %s)",
			sdb.GetBalance(caller).Dec()), sdb.GetBalance(caller).Uint64() == 500)
		check(fmt.Sprintf("A.balance restored to 0 (got %s)", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 0)
		check(fmt.Sprintf("B.balance unchanged at 0 (got %s)", sdb.GetBalance(B).Dec()),
			sdb.GetBalance(B).Uint64() == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// Sanity (non-delegated control): direct CALL to a regular
	// contract C transfers V to C. Establishes that the H1 result
	// for delegated CALL (V → A, not T) is meaningful — the
	// transfer always goes to the *called* address, which happens
	// to be C in this control case.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[Sanity] non-delegated CALL: V transfers to the called address (no delegation involved)")
	{
		C := common.HexToAddress("0x000000000000000000000000000000000000dddd")
		sdb := freshState()
		sdb.CreateAccount(C)
		sdb.SetCode(C, []byte{0x00}, tracing.CodeChangeUnspecified) // STOP
		sdb.CreateAccount(caller)
		sdb.AddBalance(caller, uint256.NewInt(1000), tracing.BalanceChangeUnspecified)
		sdb.SetCode(caller, callerWithValue(C, 50), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("caller.balance = 950 (got %s)", sdb.GetBalance(caller).Dec()),
			sdb.GetBalance(caller).Uint64() == 950)
		check(fmt.Sprintf("C.balance = 50 (got %s)", sdb.GetBalance(C).Dec()),
			sdb.GetBalance(C).Uint64() == 50)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
