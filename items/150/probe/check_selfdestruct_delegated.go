// check_selfdestruct_delegated.go — empirical anchor for item
// #150's SELFDESTRUCT inside EIP-7702 delegated execution.
//
// The composition verified here:
//
//   * EIP-6780: SELFDESTRUCT only fully destroys an account
//     created in the SAME tx via CREATE / CREATE2 / CREATE-tx.
//   * EIP-7702: A's designator is written via auth processing
//     (state.SetCode), which does NOT flag A as same-tx-created.
//   * Item #83: during CALL A → T-code, the executing account is
//     A. SELFDESTRUCT targets A.
//
// Composing: SELFDESTRUCT(beneficiary) inside T's code sweeps
// A's balance to beneficiary; A's code (designator), nonce, and
// storage are preserved.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/150/probe/check_selfdestruct_delegated.go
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
	caller      = common.BytesToAddress([]byte("caller"))
	A           = common.HexToAddress("0x000000000000000000000000000000000000aaaa")
	T           = common.HexToAddress("0x000000000000000000000000000000000000bbbb")
	beneficiary = common.HexToAddress("0x000000000000000000000000000000000000cccc")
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

// buildCallerWithCallOp produces caller code that issues a single
// `callOp` (CALL=0xF1 or STATICCALL=0xFA) into A and STOPs.
func buildCallerWithCallOp(addr common.Address, callOp byte) []byte {
	c := []byte{
		0x60, 0x00, // PUSH1 0 retSize
		0x60, 0x00, // PUSH1 0 retOffset
		0x60, 0x00, // PUSH1 0 argsSize
		0x60, 0x00, // PUSH1 0 argsOffset
	}
	if callOp == 0xF1 {
		c = append(c, 0x60, 0x00) // PUSH1 0 value
	}
	c = append(c, 0x73)
	c = append(c, addr.Bytes()...)
	c = append(c, 0x62, 0x10, 0x00, 0x00) // PUSH3 gas
	c = append(c, callOp)
	c = append(c, 0x00) // STOP
	return c
}

// tCodeSelfdestruct: PUSH20 beneficiary; SELFDESTRUCT.
func tCodeSelfdestruct(b common.Address) []byte {
	out := []byte{0x73}
	out = append(out, b.Bytes()...)
	out = append(out, 0xFF)
	return out
}

// tCodeSelfdestructSelf: ADDRESS; SELFDESTRUCT — beneficiary is
// the executing account.
func tCodeSelfdestructSelf() []byte {
	return []byte{0x30, 0xFF}
}

// tCodeSstoreThenSelfdestruct: SSTORE k=v then SELFDESTRUCT(b).
func tCodeSstoreThenSelfdestruct(k, v byte, b common.Address) []byte {
	out := []byte{
		0x60, v, // PUSH1 v
		0x60, k, // PUSH1 k
		0x55, // SSTORE
		0x73,
	}
	out = append(out, b.Bytes()...)
	out = append(out, 0xFF) // SELFDESTRUCT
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

	designator := types.AddressToDelegation(T)

	// ───────────────────────────────────────────────────────────────
	// F1.1 priority: CALL A → T → SELFDESTRUCT(beneficiary)
	// ───────────────────────────────────────────────────────────────
	fmt.Println("[F1.1] CALL A → T → SELFDESTRUCT(beneficiary): balance swept, designator preserved")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeSelfdestruct(beneficiary), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.AddBalance(A, uint256.NewInt(1000), tracing.BalanceChangeUnspecified)
		// Pre-existing storage at A.slot[0x42] = 0xCAFEBABE.
		var slot common.Hash
		slot[31] = 0x42
		var val common.Hash
		val[28], val[29], val[30], val[31] = 0xca, 0xfe, 0xba, 0xbe
		sdb.SetState(A, slot, val)
		sdb.CreateAccount(beneficiary)

		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallerWithCallOp(A, 0xF1), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		// Balance flow: A → beneficiary.
		check(fmt.Sprintf("A.balance = 0 (got %s)", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 0)
		check(fmt.Sprintf("beneficiary.balance = 1000 (got %s)", sdb.GetBalance(beneficiary).Dec()),
			sdb.GetBalance(beneficiary).Uint64() == 1000)
		// A's code, nonce, storage preserved.
		check(fmt.Sprintf("A.code preserved (got len=%d, want 23)", len(sdb.GetCode(A))),
			bytes.Equal(sdb.GetCode(A), designator))
		check(fmt.Sprintf("A.nonce preserved at 1 (got %d)", sdb.GetNonce(A)),
			sdb.GetNonce(A) == 1)
		check(fmt.Sprintf("A.storage[0x42] preserved (got %x)", sdb.GetState(A, slot)),
			sdb.GetState(A, slot) == val)
		// T's balance NOT touched (executing account = A, not T).
		check(fmt.Sprintf("T.balance unchanged at 0 (got %s)", sdb.GetBalance(T).Dec()),
			sdb.GetBalance(T).Uint64() == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F1.2: SSTORE then SELFDESTRUCT — storage persists.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.2] CALL A → T → SSTORE then SELFDESTRUCT — storage persists post-sweep")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeSstoreThenSelfdestruct(0x07, 0x99, beneficiary),
			tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.AddBalance(A, uint256.NewInt(500), tracing.BalanceChangeUnspecified)
		sdb.CreateAccount(beneficiary)

		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallerWithCallOp(A, 0xF1), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		check(fmt.Sprintf("A.balance swept to 0 (got %s)", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 0)
		check(fmt.Sprintf("beneficiary.balance = 500 (got %s)", sdb.GetBalance(beneficiary).Dec()),
			sdb.GetBalance(beneficiary).Uint64() == 500)
		// Storage written by SSTORE in the same frame as SELFDESTRUCT
		// is committed (SELFDESTRUCT does not undo prior writes for
		// the EOA-with-delegation case).
		var slot common.Hash
		slot[31] = 0x07
		var want common.Hash
		want[31] = 0x99
		check(fmt.Sprintf("A.storage[0x07] = 0x99 (committed; got %x)", sdb.GetState(A, slot)),
			sdb.GetState(A, slot) == want)
		check("A.code (designator) preserved",
			bytes.Equal(sdb.GetCode(A), designator))
	}

	// ───────────────────────────────────────────────────────────────
	// F1.3: SELFDESTRUCT(self) — no-op (balance and state unchanged).
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.3] CALL A → T → SELFDESTRUCT(self): no-op self-target")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeSelfdestructSelf(), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.AddBalance(A, uint256.NewInt(777), tracing.BalanceChangeUnspecified)

		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallerWithCallOp(A, 0xF1), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		// Self-target with !newContract: no balance change, no
		// destruction. Designator preserved.
		check(fmt.Sprintf("A.balance unchanged at 777 (got %s)", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 777)
		check("A.code (designator) preserved",
			bytes.Equal(sdb.GetCode(A), designator))
		check(fmt.Sprintf("A.nonce unchanged at 1 (got %d)", sdb.GetNonce(A)),
			sdb.GetNonce(A) == 1)
	}

	// ───────────────────────────────────────────────────────────────
	// F1.4: After SELFDESTRUCT in CALL #1, CALL #2 still resolves
	// the delegation and runs T's code.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.4] First CALL drains via SELFDESTRUCT; second CALL re-enters T's code")
	{
		sdb := freshState()
		// T's code: increment counter at A.storage[0xAB], then
		// SELFDESTRUCT(beneficiary). Each invocation runs both —
		// the counter detects re-entry, the SELFDESTRUCT exercises
		// the sweep on each call.
		//   PUSH1 0xAB; SLOAD; PUSH1 1; ADD; PUSH1 0xAB; SSTORE;
		//   PUSH20 beneficiary; SELFDESTRUCT
		body := []byte{
			0x60, 0xAB, // PUSH1 0xAB
			0x54,       // SLOAD
			0x60, 0x01, // PUSH1 1
			0x01,       // ADD
			0x60, 0xAB, // PUSH1 0xAB
			0x55, // SSTORE
			0x73, // PUSH20
		}
		body = append(body, beneficiary.Bytes()...)
		body = append(body, 0xFF) // SELFDESTRUCT
		sdb.CreateAccount(T)
		sdb.SetCode(T, body, tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.AddBalance(A, uint256.NewInt(100), tracing.BalanceChangeUnspecified)
		sdb.CreateAccount(beneficiary)

		// Caller does: CALL A; CALL A; STOP.
		c := []byte{}
		for i := 0; i < 2; i++ {
			c = append(c, 0x60, 0x00) // PUSH1 0 retSize
			c = append(c, 0x60, 0x00) // PUSH1 0 retOffset
			c = append(c, 0x60, 0x00) // PUSH1 0 argsSize
			c = append(c, 0x60, 0x00) // PUSH1 0 argsOffset
			c = append(c, 0x60, 0x00) // PUSH1 0 value
			c = append(c, 0x73)
			c = append(c, A.Bytes()...)
			c = append(c, 0x62, 0x10, 0x00, 0x00) // PUSH3 gas
			c = append(c, 0xF1)                   // CALL
			c = append(c, 0x50)                   // POP
		}
		c = append(c, 0x00) // STOP

		sdb.CreateAccount(caller)
		sdb.SetCode(caller, c, tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    2_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		// A.storage[0xAB] = 2 → both SSTOREs ran → designator
		// resolved on both calls.
		var slot common.Hash
		slot[31] = 0xAB
		var want common.Hash
		want[31] = 0x02
		check(fmt.Sprintf("A.storage[0xAB] = 2 (re-entry confirmed; got %x)",
			sdb.GetState(A, slot)), sdb.GetState(A, slot) == want)
		// First SELFDESTRUCT swept 100 → beneficiary; second
		// SELFDESTRUCT swept 0 (A already drained). Net: 100.
		check(fmt.Sprintf("A.balance = 0 after both calls (got %s)",
			sdb.GetBalance(A).Dec()), sdb.GetBalance(A).Uint64() == 0)
		check(fmt.Sprintf("beneficiary.balance = 100 (got %s)",
			sdb.GetBalance(beneficiary).Dec()),
			sdb.GetBalance(beneficiary).Uint64() == 100)
		check("A.code (designator) still resolves on call #2",
			bytes.Equal(sdb.GetCode(A), designator))
	}

	// ───────────────────────────────────────────────────────────────
	// F2.2: STATICCALL → A → T → SELFDESTRUCT — write protection.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.2] STATICCALL → A → T → SELFDESTRUCT — write protection; no state change")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCodeSelfdestruct(beneficiary), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.AddBalance(A, uint256.NewInt(2000), tracing.BalanceChangeUnspecified)
		sdb.CreateAccount(beneficiary)

		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallerWithCallOp(A, 0xFA), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		// Outer STOP makes the outer caller execution succeed
		// regardless; the INNER STATICCALL fails (writeprotection)
		// and would push 0 to the stack.
		check(fmt.Sprintf("outer execution succeeds (err=%v)", err), err == nil)

		// State must be unchanged: STATICCALL forbids
		// state-modifying operations, including SELFDESTRUCT.
		check(fmt.Sprintf("A.balance unchanged at 2000 (got %s)", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 2000)
		check(fmt.Sprintf("beneficiary.balance unchanged at 0 (got %s)", sdb.GetBalance(beneficiary).Dec()),
			sdb.GetBalance(beneficiary).Uint64() == 0)
		check("A.code (designator) preserved",
			bytes.Equal(sdb.GetCode(A), designator))
	}

	// ───────────────────────────────────────────────────────────────
	// EIP-6780 sanity probe: SELFDESTRUCT in a pre-existing
	// contract (NOT same-tx-created) sweeps balance but preserves
	// code. Establishes that the !newContract branch is what's
	// being hit in the delegated cases above.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[Sanity-6780] SELFDESTRUCT in pre-existing contract: balance swept, code preserved")
	{
		sdb := freshState()
		// Pre-existing contract C with its own SELFDESTRUCT body.
		// Direct CALL (no delegation) — executing account = C.
		C := common.HexToAddress("0x000000000000000000000000000000000000dddd")
		sdb.CreateAccount(C)
		sdb.SetCode(C, tCodeSelfdestruct(beneficiary), tracing.CodeChangeUnspecified)
		sdb.AddBalance(C, uint256.NewInt(333), tracing.BalanceChangeUnspecified)
		sdb.CreateAccount(beneficiary)

		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallerWithCallOp(C, 0xF1), tracing.CodeChangeUnspecified)

		_, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("C.balance swept to 0 (got %s)", sdb.GetBalance(C).Dec()),
			sdb.GetBalance(C).Uint64() == 0)
		check(fmt.Sprintf("beneficiary.balance += 333 (got %s)", sdb.GetBalance(beneficiary).Dec()),
			sdb.GetBalance(beneficiary).Uint64() == 333)
		// C's code preserved per EIP-6780 (not same-tx-created).
		check(fmt.Sprintf("C.code preserved (len=%d, want 22)",
			len(sdb.GetCode(C))), len(sdb.GetCode(C)) == 22)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
