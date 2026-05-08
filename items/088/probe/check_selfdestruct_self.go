// check_selfdestruct_self.go — empirical anchor for item #88's
// SELFDESTRUCT(self) under EIP-6780 audit.
//
// Strategy: pre-deploy a victim V at a non-precompile address
// whose runtime is `SELFDESTRUCT(self)`. Toggle the
// `created_in_tx` predicate via StateDB.CreateContract(V) to
// distinguish the two regimes, then CALL V from the test scaffold
// and inspect the post-state via state.HasSelfDestructed,
// state.GetBalance, and state.GetCode.
//
// The audit's two regimes:
//   * Same-tx + self → balance BURNED, account marked for
//     deletion (HasSelfDestructed = true).
//   * Non-same-tx + self → NO-OP (balance preserved,
//     HasSelfDestructed = false).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/088/probe/check_selfdestruct_self.go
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

func runFrame(code []byte, st *state.StateDB) (*state.StateDB, error) {
	cfg := &runtime.Config{
		GasLimit:    1_000_000,
		Origin:      common.HexToAddress("0xcafe"),
		ChainConfig: pragueChainConfig(),
		State:       st,
		Time:        100,
		BlockNumber: big.NewInt(1),
		EVMConfig:   vm.Config{},
	}
	_, postState, err := runtime.Execute(code, nil, cfg)
	return postState, err
}

// selfDestructSelfRuntime returns 22 bytes: PUSH20 self_addr SELFDESTRUCT.
func selfDestructSelfRuntime(self common.Address) []byte {
	out := []byte{0x73}
	out = append(out, self.Bytes()...)
	out = append(out, 0xff) // SELFDESTRUCT
	return out
}

// callTarget builds a scaffold that CALLs the target with no value/data,
// then STOPs. The scaffold pops the call status and discards it.
func callTarget(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x00) // PUSH1 0 retLen
	out = append(out, 0x60, 0x00) // PUSH1 0 retOff
	out = append(out, 0x60, 0x00) // PUSH1 0 argsLen
	out = append(out, 0x60, 0x00) // PUSH1 0 argsOff
	out = append(out, 0x60, 0x00) // PUSH1 0 value
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a) // GAS
	out = append(out, 0xf1) // CALL
	out = append(out, 0x50) // POP status
	out = append(out, 0x00) // STOP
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

	// Use addresses safely outside the precompile range.
	addrV := common.HexToAddress("0x0000000000000000000000000000000000005555")
	addrA := common.HexToAddress("0x0000000000000000000000000000000000007777")
	addrB := common.HexToAddress("0x0000000000000000000000000000000000008888")

	// ── T1.2 (priority): non-same-tx + self → NO-OP ───────────
	fmt.Println("[T1.2 priority] non-same-tx + SELFDESTRUCT(self) → balance unchanged, NOT marked for deletion")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		runtime := selfDestructSelfRuntime(addrV)
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(9), tracing.BalanceChangeUnspecified)
		// CRUCIALLY: no CreateContract(V) — V is NOT created-in-tx.

		post, err := runFrame(callTarget(addrV), st)
		check(fmt.Sprintf("T1.2: scaffold succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.2: V.HasSelfDestructed = false (no-op path)"),
			!post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("T1.2 (priority): V.balance = 9 (unchanged — non-same-tx + self is no-op; got %v)",
			post.GetBalance(addrV)),
			post.GetBalance(addrV).Eq(uint256.NewInt(9)))
		check(fmt.Sprintf("T1.2: V.code preserved (22 bytes)"),
			bytes.Equal(post.GetCode(addrV), runtime))
	}

	// ── T1.1 (priority): same-tx + self + non-zero balance → BURN ─
	fmt.Println("\n[T1.1 priority] same-tx + SELFDESTRUCT(self) + balance>0 → balance BURNED, marked for deletion")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		runtime := selfDestructSelfRuntime(addrV)
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(13), tracing.BalanceChangeUnspecified)
		// THE KEY: manually flag V as created-in-tx.
		st.CreateContract(addrV)

		post, err := runFrame(callTarget(addrV), st)
		check(fmt.Sprintf("T1.1: scaffold succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.1 (priority): V.HasSelfDestructed = true (full-delete path)"),
			post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("T1.1 (priority): V.balance = 0 (BURNED, NOT transferred to anyone; got %v)",
			post.GetBalance(addrV)),
			post.GetBalance(addrV).IsZero())
	}

	// ── T1.3 (priority, H8): zero-balance same-tx + self ──────
	fmt.Println("\n[T1.3 priority H8] zero-balance same-tx + SELFDESTRUCT(self) → still destroyed, no log")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		runtime := selfDestructSelfRuntime(addrV)
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(0), tracing.BalanceChangeUnspecified)
		st.CreateContract(addrV)

		post, err := runFrame(callTarget(addrV), st)
		check(fmt.Sprintf("T1.3: scaffold succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.3 H8: V.HasSelfDestructed = true (zero-balance still destroys)"),
			post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("T1.3 H8: V.balance = 0 (was already; still 0)"),
			post.GetBalance(addrV).IsZero())
		// Note: no log emission for zero-balance burn (gated on `!balance.IsZero` in opSelfdestruct6780).
		// We can verify by counting logs.
		check(fmt.Sprintf("T1.3 H8: no logs emitted (zero-balance gates EIP-7708 log)"),
			len(post.Logs()) == 0)
	}

	// ── T2.3 (priority): 7702-delegated EOA + SELFDESTRUCT(self) ──
	fmt.Println("\n[T2.3 priority] EIP-7702-delegated A; B has SELFDESTRUCT(self); CALL A → no-op")
	{
		// B's runtime: SELFDESTRUCT(self). When run in A's context (via 7702),
		// SELFDESTRUCT acts on A. A is NOT created-in-tx (auth ≠ CREATE).
		// Expected: A's balance preserved, NOT marked for deletion.
		// But: the SELFDESTRUCT(self) inside B's code reads the executing
		// account A from `scope.Contract.Address()` — so the SELFDESTRUCT
		// pop will produce A's address.
		// Critical: B's runtime must push A as the beneficiary. Since
		// the executing account inside B's code (when run via 7702) is A,
		// `PUSH20 A SELFDESTRUCT` works regardless of what address pops
		// to. But if B's runtime hard-codes a literal target T, that's
		// not "self".
		// To make it truly "self", use ADDRESS opcode then SELFDESTRUCT:
		//   ADDRESS SELFDESTRUCT  → 2 bytes (0x30, 0xff)
		bRuntime := []byte{0x30, 0xff}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())

		st.CreateAccount(addrB)
		st.SetCode(addrB, bRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		designator := gtypes.AddressToDelegation(addrB)
		st.CreateAccount(addrA)
		st.SetCode(addrA, designator, tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrA, uint256.NewInt(17), tracing.BalanceChangeUnspecified)
		// NO CreateContract(A) — A is 7702-delegated, not created-in-tx.

		post, err := runFrame(callTarget(addrA), st)
		check(fmt.Sprintf("T2.3: scaffold succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("T2.3 (priority): A.HasSelfDestructed = false (7702 ≠ CREATE)"),
			!post.HasSelfDestructed(addrA))
		check(fmt.Sprintf("T2.3 (priority): A.balance = 17 (preserved — non-same-tx + self is no-op; got %v)",
			post.GetBalance(addrA)),
			post.GetBalance(addrA).Eq(uint256.NewInt(17)))
		check(fmt.Sprintf("T2.3: A.code unchanged (still 23-byte designator)"),
			bytes.Equal(post.GetCode(addrA), designator))
		check(fmt.Sprintf("T2.3: T (delegation target B) unaffected"),
			!post.HasSelfDestructed(addrB) && len(post.GetCode(addrB)) == 2)
	}

	// ── T2.3b: 7702-delegated AND manually flagged A as created-in-tx ─
	// This corner is unreachable in practice (auth never marks created-in-tx)
	// but verifies the SELFDESTRUCT semantic if it WERE flagged: the
	// EIP-6780 path would burn even though it's a 7702-delegated EOA.
	// Test for completeness — the actual practical scenario is T2.3 above.
	fmt.Println("\n[T2.3b corner] 7702-delegated A + manually-flagged created-in-tx → BURN (unreachable in practice)")
	{
		bRuntime := []byte{0x30, 0xff}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrB)
		st.SetCode(addrB, bRuntime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		designator := gtypes.AddressToDelegation(addrB)
		st.CreateAccount(addrA)
		st.SetCode(addrA, designator, tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrA, uint256.NewInt(23), tracing.BalanceChangeUnspecified)
		st.CreateContract(addrA) // counterfactual flagging

		post, err := runFrame(callTarget(addrA), st)
		check(fmt.Sprintf("T2.3b: scaffold succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("T2.3b: A.HasSelfDestructed = true (forced by manual flag)"),
			post.HasSelfDestructed(addrA))
		check(fmt.Sprintf("T2.3b: A.balance = 0 (burned)"),
			post.GetBalance(addrA).IsZero())
	}

	// ── N1: SELFDESTRUCT(other) - non-self target, non-same-tx → balance transfer ─
	fmt.Println("\n[N1 control] SELFDESTRUCT(non-self-other), non-same-tx → balance transferred to other, V not deleted")
	{
		// V's runtime: PUSH20 OTHER SELFDESTRUCT.
		other := common.HexToAddress("0x000000000000000000000000000000000000aaaa")
		runtime := []byte{0x73}
		runtime = append(runtime, other.Bytes()...)
		runtime = append(runtime, 0xff)

		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(31), tracing.BalanceChangeUnspecified)
		st.CreateAccount(other)

		post, err := runFrame(callTarget(addrV), st)
		check(fmt.Sprintf("N1: scaffold succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("N1: V.HasSelfDestructed = false (non-same-tx)"),
			!post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("N1: V.balance = 0 (transferred away)"),
			post.GetBalance(addrV).IsZero())
		check(fmt.Sprintf("N1: OTHER.balance = 31 (received the transfer)"),
			post.GetBalance(other).Eq(uint256.NewInt(31)))
	}

	// ── N1b: SELFDESTRUCT(non-self-other), same-tx + balance > 0 → full delete + transfer ─
	fmt.Println("\n[N1b control] SELFDESTRUCT(non-self-other), same-tx → balance transferred + V destroyed")
	{
		other := common.HexToAddress("0x000000000000000000000000000000000000bbbb")
		runtime := []byte{0x73}
		runtime = append(runtime, other.Bytes()...)
		runtime = append(runtime, 0xff)

		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(41), tracing.BalanceChangeUnspecified)
		st.CreateContract(addrV) // same-tx flag
		st.CreateAccount(other)

		post, err := runFrame(callTarget(addrV), st)
		check(fmt.Sprintf("N1b: scaffold succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("N1b: V.HasSelfDestructed = true"), post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("N1b: V.balance = 0"), post.GetBalance(addrV).IsZero())
		check(fmt.Sprintf("N1b: OTHER.balance = 41 (transferred, not burned)"),
			post.GetBalance(other).Eq(uint256.NewInt(41)))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
