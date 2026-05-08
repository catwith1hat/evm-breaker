// check_eip6780.go — empirical anchor for item #81's
// SELFDESTRUCT created-in-tx journal-replay audit.
//
// Strategy: pre-populate a StateDB with a victim contract V whose
// runtime is `PUSH20 BENEFICIARY SELFDESTRUCT`. Run a test
// scaffold that CALLs V. Distinguish EIP-6780 outcomes by querying
// the post-call StateDB:
//   - balance-only path: V.HasSelfDestructed = false, V's balance
//     transferred to BENEFICIARY, V's code preserved.
//   - full-delete path:  V.HasSelfDestructed = true, V's balance
//     transferred to BENEFICIARY, V's code preserved DURING tx
//     (cleared at finalisation, but we observe pre-finalisation
//     state).
//
// We toggle between the two paths by manually flipping the
// `newContract` bit via StateDB.CreateContract(V) before running
// the call.
//
// Plus the J7 EIP-7702 priority case: if V is replaced by an
// EIP-7702-delegated authority A (whose code is the 23-byte
// designator pointing at a separate target T whose runtime is the
// SELFDESTRUCT bytecode), then CALL A resolves to T but executes
// in A's context. SELFDESTRUCT acts on A. EIP-6780 sees
// IsNewContract(A) = false → balance-only.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/081/probe/check_eip6780.go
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

// runFrame runs `code` with the given pre-populated state and
// returns (output, gas used, err, finalState).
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

// selfDestructRuntime returns the 22-byte runtime: PUSH20 ben SELFDESTRUCT.
func selfDestructRuntime(ben common.Address) []byte {
	out := []byte{0x73}
	out = append(out, ben.Bytes()...)
	out = append(out, 0xff) // SELFDESTRUCT
	return out
}

// callVictim returns bytecode that calls V with all available gas
// and zero value, then RETURNs nothing.
func callVictim(v common.Address) []byte {
	// CALL pops (gas, to, value, argsOffset, argsLen, retOffset, retLen).
	// Stack push order (deepest first): retLen, retOffset, argsLen, argsOffset, value, to, gas.
	out := []byte{
		0x60, 0x00, // PUSH1 0 (retLen)
		0x60, 0x00, // PUSH1 0 (retOffset)
		0x60, 0x00, // PUSH1 0 (argsLen)
		0x60, 0x00, // PUSH1 0 (argsOffset)
		0x60, 0x00, // PUSH1 0 (value)
		0x73,       // PUSH20 V
	}
	out = append(out, v.Bytes()...)
	out = append(out, 0x5a) // GAS
	out = append(out, 0xf1) // CALL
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

	addrV := common.HexToAddress("0x0000000000000000000000000000000000005555")
	addrBen := common.HexToAddress("0x0000000000000000000000000000000000006666")
	addrA := common.HexToAddress("0x0000000000000000000000000000000000007777")
	addrT := common.HexToAddress("0x0000000000000000000000000000000000008888")

	runtimeBytes := selfDestructRuntime(addrBen)
	if len(runtimeBytes) != 22 {
		panic("unexpected runtime length")
	}

	// ── J5.1 (priority): pre-existing → balance-only ────────────
	fmt.Println("[J5.1 priority] V pre-existing (NOT created-in-tx) — SELFDESTRUCT → balance-only")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtimeBytes, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(7), tracing.BalanceChangeUnspecified)

		st.CreateAccount(addrBen)
		st.SetBalance(addrBen, uint256.NewInt(0), tracing.BalanceChangeUnspecified)

		_, _, err, post := runFrame(callVictim(addrV), st)
		// V should NOT be in the selfdestructed set (balance-only path).
		check(fmt.Sprintf("V.HasSelfDestructed = false (pre-existing → balance-only); err=%v", err),
			err == nil && !post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("V.balance = 0 (got %v)", post.GetBalance(addrV)),
			post.GetBalance(addrV).IsZero())
		check(fmt.Sprintf("BEN.balance = 7 (got %v)", post.GetBalance(addrBen)),
			post.GetBalance(addrBen).Eq(uint256.NewInt(7)))
		// V's code is preserved in the balance-only path (no SelfDestruct call).
		check(fmt.Sprintf("V.code preserved (= 22-byte SELFDESTRUCT runtime); len=%d",
			len(post.GetCode(addrV))),
			bytes.Equal(post.GetCode(addrV), runtimeBytes))
		// Also: V.IsNewContract = false — invariant.
		check(fmt.Sprintf("V.IsNewContract = false"),
			!post.IsNewContract(addrV))
	}

	// ── Positive control: created-in-tx → full-delete ──────────
	fmt.Println("\n[positive control] V manually flagged as created-in-tx — SELFDESTRUCT → full-delete")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtimeBytes, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(7), tracing.BalanceChangeUnspecified)
		// THE KEY: manually set newContract bit on V.
		st.CreateContract(addrV)

		st.CreateAccount(addrBen)
		st.SetBalance(addrBen, uint256.NewInt(0), tracing.BalanceChangeUnspecified)

		_, _, err, post := runFrame(callVictim(addrV), st)
		// V should now be in the selfdestructed set (full-delete path).
		check(fmt.Sprintf("V.HasSelfDestructed = true (created-in-tx → full-delete); err=%v", err),
			err == nil && post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("V.balance = 0 (got %v)", post.GetBalance(addrV)),
			post.GetBalance(addrV).IsZero())
		check(fmt.Sprintf("BEN.balance = 7 (got %v)", post.GetBalance(addrBen)),
			post.GetBalance(addrBen).Eq(uint256.NewInt(7)))
	}

	// ── J7 (priority): EIP-7702 delegated → balance-only ────────
	fmt.Println("\n[J7 priority] A is EIP-7702-delegated to T (SELFDESTRUCT runtime); CALL A → balance-only")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())

		// T (delegation target): code = PUSH20 BEN SELFDESTRUCT.
		st.CreateAccount(addrT)
		st.SetCode(addrT, runtimeBytes, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT, 1, tracing.NonceChangeUnspecified)

		// A (authority): code = AddressToDelegation(T), pre-funded with 11 wei.
		designator := gtypes.AddressToDelegation(addrT)
		st.CreateAccount(addrA)
		st.SetCode(addrA, designator, tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrA, uint256.NewInt(11), tracing.BalanceChangeUnspecified)
		// Note: NO CreateContract(A) call → A is NOT created-in-tx.

		st.CreateAccount(addrBen)
		st.SetBalance(addrBen, uint256.NewInt(0), tracing.BalanceChangeUnspecified)

		_, _, err, post := runFrame(callVictim(addrA), st)
		// A: balance-only (designator → T, T's SELFDESTRUCT acts on A,
		// IsNewContract(A) = false → balance-only).
		check(fmt.Sprintf("A.HasSelfDestructed = false (delegated → balance-only); err=%v", err),
			err == nil && !post.HasSelfDestructed(addrA))
		check(fmt.Sprintf("A.balance = 0 (got %v)", post.GetBalance(addrA)),
			post.GetBalance(addrA).IsZero())
		check(fmt.Sprintf("BEN.balance = 11 (got %v)", post.GetBalance(addrBen)),
			post.GetBalance(addrBen).Eq(uint256.NewInt(11)))
		// A's designator code is preserved.
		check(fmt.Sprintf("A.code preserved (still 23-byte designator)"),
			bytes.Equal(post.GetCode(addrA), designator))
		// T is unaffected (it was the resolved-to target but doesn't run as itself).
		check(fmt.Sprintf("T.HasSelfDestructed = false (T is not the executing account)"),
			!post.HasSelfDestructed(addrT))
		check(fmt.Sprintf("T.code preserved (NOT cleared) — len=%d", len(post.GetCode(addrT))),
			len(post.GetCode(addrT)) == 22)
	}

	// ── J6.1 (priority): cross-tx isolation — fresh predicate per tx ─
	fmt.Println("\n[J6.1 priority] cross-tx isolation: re-run with same V state, no carry-over")
	{
		// Tx1: V is fresh, NOT created-in-tx. Balance-only.
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtimeBytes, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(3), tracing.BalanceChangeUnspecified)
		st.CreateAccount(addrBen)
		st.SetBalance(addrBen, uint256.NewInt(0), tracing.BalanceChangeUnspecified)

		// First run.
		_, _, _, post1 := runFrame(callVictim(addrV), st)
		check(fmt.Sprintf("Tx1: V.HasSelfDestructed = false (balance-only)"),
			!post1.HasSelfDestructed(addrV))
		check(fmt.Sprintf("Tx1: BEN balance = 3"),
			post1.GetBalance(addrBen).Eq(uint256.NewInt(3)))

		// Tx2: simulate fresh tx by creating a NEW StateDB with same
		// pre-state (no carry-over of any predicate state).
		st2, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st2.CreateAccount(addrV)
		st2.SetCode(addrV, runtimeBytes, tracing.CodeChangeUnspecified)
		st2.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st2.SetBalance(addrV, uint256.NewInt(13), tracing.BalanceChangeUnspecified)
		st2.CreateAccount(addrBen)
		st2.SetBalance(addrBen, uint256.NewInt(0), tracing.BalanceChangeUnspecified)
		_, _, _, post2 := runFrame(callVictim(addrV), st2)
		check(fmt.Sprintf("Tx2: V.HasSelfDestructed = false (still balance-only — no leak)"),
			!post2.HasSelfDestructed(addrV))
		check(fmt.Sprintf("Tx2: BEN balance = 13 (fresh tx)"),
			post2.GetBalance(addrBen).Eq(uint256.NewInt(13)))
	}

	// ── J5.0: same-frame self → balance-only no-op ──────────────
	fmt.Println("\n[J5.0] SELFDESTRUCT-to-self on pre-existing V — balance-only is no-op")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		// V's runtime is `PUSH20 V SELFDESTRUCT` — selfdestruct to self.
		runtimeSelf := selfDestructRuntime(addrV)
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtimeSelf, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, 1, tracing.NonceChangeUnspecified)
		st.SetBalance(addrV, uint256.NewInt(9), tracing.BalanceChangeUnspecified)

		_, _, err, post := runFrame(callVictim(addrV), st)
		// SELFDESTRUCT(self) on a non-created-in-tx contract: balance-only.
		// Per opSelfdestruct6780: !newContract && this == beneficiary →
		// no balance transfer, no SelfDestruct call. State unchanged.
		check(fmt.Sprintf("J5.0: V.HasSelfDestructed = false (err=%v)", err),
			err == nil && !post.HasSelfDestructed(addrV))
		check(fmt.Sprintf("J5.0: V.balance = 9 (unchanged because SELFDESTRUCT-to-self is no-op for non-created-in-tx)"),
			post.GetBalance(addrV).Eq(uint256.NewInt(9)))
		check(fmt.Sprintf("J5.0: V.code preserved"),
			bytes.Equal(post.GetCode(addrV), runtimeSelf))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
