// check_transient.go — empirical anchor for item #84's
// EIP-1153 transient storage nested-revert audit.
//
// Strategy: pre-deploy a set of "victim" contracts, each performing
// a small TSTORE-then-(REVERT|STOP) sequence. The test scaffold
// uses DELEGATECALL into each victim so the victim's TSTORE writes
// land in the SCAFFOLD's transient-storage namespace. Then the
// scaffold reads back the slot and RETURNs the value for assertion.
//
// Footgun: addresses 0x01..0x11 are reserved precompiles at
// Prague/Osaka (ECRECOVER, SHA256, RIPEMD160, IDENTITY, MODEXP,
// BN254/BLS12-381, P256VERIFY, etc.). Pre-populating code at one
// of these addresses doesn't make CALL/DELEGATECALL hit your
// bytecode — the precompile is dispatched first. We use 0x101+
// for victim contracts.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/084/probe/check_transient.go
package main

import (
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

// tstoreThenRevert returns code that does TSTORE(slot, value); REVERT.
func tstoreThenRevert(slot, value byte) []byte {
	return []byte{
		0x60, value, // PUSH1 value
		0x60, slot,  // PUSH1 slot
		0x5d,        // TSTORE
		0x60, 0x00,  // PUSH1 0 (revert offset)
		0x60, 0x00,  // PUSH1 0 (revert length)
		0xfd,        // REVERT
	}
}

// tstoreThenStop returns code that does TSTORE(slot, value); STOP.
func tstoreThenStop(slot, value byte) []byte {
	return []byte{
		0x60, value,
		0x60, slot,
		0x5d,
		0x00, // STOP
	}
}

// delegateCallVictim emits bytecode that DELEGATECALLs the given target with
// no args, no return buffer; pops the status; and falls through.
func delegateCallVictim(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x00) // PUSH1 0 (retLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (retOff)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsOff)
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a)       // GAS
	out = append(out, 0xf4)       // DELEGATECALL → pushes status
	out = append(out, 0x50)       // POP status
	return out
}

// callVictim emits CALL (not DELEGATECALL) — needed for T7 since we
// want the victim to execute in its OWN executing-account context
// (not the scaffold's). Pops the status.
func callVictim(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x00) // PUSH1 0 (retLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (retOff)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsOff)
	out = append(out, 0x60, 0x00) // PUSH1 0 (value)
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a)
	out = append(out, 0xf1) // CALL → pushes status
	out = append(out, 0x50) // POP status
	return out
}

// tloadAndReturn32 emits TLOAD(slot); PUSH0 MSTORE; PUSH1 32 PUSH0 RETURN.
func tloadAndReturn32(slot byte) []byte {
	return []byte{
		0x60, slot,
		0x5c, // TLOAD
		0x5f, 0x52, 0x60, 0x20, 0x5f, 0xf3,
	}
}

// tstoreLiteral emits PUSH1 value; PUSH1 slot; TSTORE.
func tstoreLiteral(slot, value byte) []byte {
	return []byte{0x60, value, 0x60, slot, 0x5d}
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

	// Pre-deploy the victim contracts in a shared helper.
	deployVictim := func(st *state.StateDB, addr common.Address, code []byte) {
		st.CreateAccount(addr)
		st.SetCode(addr, code, tracing.CodeChangeUnspecified)
		st.SetNonce(addr, 1, tracing.NonceChangeUnspecified)
	}

	// ── T1.1 (priority): canonical sibling-revert replay ───────
	fmt.Println("[T1.1 priority] DELEGATECALL X (TSTORE(5,1)+REVERT); TLOAD(5) — must return 0")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		x := common.HexToAddress("0x0000000000000000000000000000000000000101")
		deployVictim(st, x, tstoreThenRevert(5, 1))

		scaffold := append([]byte{}, delegateCallVictim(x)...)
		scaffold = append(scaffold, tloadAndReturn32(5)...)

		out, _, err := runFrame(scaffold, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T1.1: TLOAD(5) = 0 (X's TSTORE rolled back; got %v, err=%v)", got, err),
			err == nil && got.Sign() == 0)
	}

	// ── T2.1: parent-write survives reverted child ─────────────
	fmt.Println("\n[T2.1] parent TSTORE(5, 0x11); DELEGATECALL X (TSTORE(5,0x22)+REVERT); TLOAD(5) — must return 0x11")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		x := common.HexToAddress("0x0000000000000000000000000000000000000102")
		deployVictim(st, x, tstoreThenRevert(5, 0x22))

		scaffold := append([]byte{}, tstoreLiteral(5, 0x11)...)
		scaffold = append(scaffold, delegateCallVictim(x)...)
		scaffold = append(scaffold, tloadAndReturn32(5)...)

		out, _, err := runFrame(scaffold, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T2.1: TLOAD(5) = 0x11 (parent's write survived; got 0x%x, err=%v)", got, err),
			err == nil && got.Cmp(big.NewInt(0x11)) == 0)
	}

	// ── T3.1 (H5): successful child writes reach parent ────────
	fmt.Println("\n[T3.1 H5] DELEGATECALL Z (TSTORE(5,0x77)+STOP); TLOAD(5) — must return 0x77")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		z := common.HexToAddress("0x0000000000000000000000000000000000000103")
		deployVictim(st, z, tstoreThenStop(5, 0x77))

		scaffold := append([]byte{}, delegateCallVictim(z)...)
		scaffold = append(scaffold, tloadAndReturn32(5)...)

		out, _, err := runFrame(scaffold, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T3.1: TLOAD(5) = 0x77 (Z's commit flowed up; got 0x%x, err=%v)", got, err),
			err == nil && got.Cmp(big.NewInt(0x77)) == 0)
	}

	// ── T4.1 (priority, H8): zero-write displaces prior, must restore ─
	fmt.Println("\n[T4.1 priority H8] parent TSTORE(5,0x55); DELEGATECALL W (TSTORE(5,0)+REVERT); TLOAD(5) — must return 0x55")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		w := common.HexToAddress("0x0000000000000000000000000000000000000104")
		deployVictim(st, w, tstoreThenRevert(5, 0))

		scaffold := append([]byte{}, tstoreLiteral(5, 0x55)...)
		scaffold = append(scaffold, delegateCallVictim(w)...)
		scaffold = append(scaffold, tloadAndReturn32(5)...)

		out, _, err := runFrame(scaffold, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T4.1: TLOAD(5) = 0x55 (zero-write rolled back; got 0x%x, err=%v)", got, err),
			err == nil && got.Cmp(big.NewInt(0x55)) == 0)
	}

	// ── T6.2 (priority): interleaved write/call/revert ─────────
	fmt.Println("\n[T6.2 priority] interleaved: TSTORE(1,0xAA); DELEGATECALL Z2; TSTORE(1,0xCC); DELEGATECALL X3 (revert); TLOAD")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		z2 := common.HexToAddress("0x0000000000000000000000000000000000000105")
		x3 := common.HexToAddress("0x0000000000000000000000000000000000000106")
		deployVictim(st, z2, tstoreThenStop(2, 0xBB))      // commits 0xBB to slot 2
		deployVictim(st, x3, tstoreThenRevert(2, 0xDD))    // tries 0xDD, reverts

		// Scaffold:
		scaffold := append([]byte{}, tstoreLiteral(1, 0xAA)...)         // slot 1 = 0xAA
		scaffold = append(scaffold, delegateCallVictim(z2)...)          // commit 0xBB to slot 2
		scaffold = append(scaffold, tstoreLiteral(1, 0xCC)...)          // slot 1 = 0xCC
		scaffold = append(scaffold, delegateCallVictim(x3)...)          // try 0xDD, revert
		// TLOAD slot 1 → 0xCC; MSTORE at memory[0..32].
		scaffold = append(scaffold, 0x60, 0x01, 0x5c, 0x5f, 0x52)       // PUSH1 1, TLOAD, PUSH0, MSTORE
		// TLOAD slot 2 → 0xBB; MSTORE at memory[32..64].
		scaffold = append(scaffold, 0x60, 0x02, 0x5c, 0x60, 0x20, 0x52) // PUSH1 2, TLOAD, PUSH1 32, MSTORE
		// RETURN memory[0..64]
		scaffold = append(scaffold, 0x60, 0x40, 0x60, 0x00, 0xf3)

		out, _, err := runFrame(scaffold, st)
		check(fmt.Sprintf("T6.2: returned 64 bytes (err=%v len=%d)", err, len(out)),
			err == nil && len(out) == 64)
		slot1 := new(big.Int).SetBytes(out[0:32])
		slot2 := new(big.Int).SetBytes(out[32:64])
		check(fmt.Sprintf("T6.2: slot 1 = 0xCC (got 0x%x)", slot1),
			slot1.Cmp(big.NewInt(0xcc)) == 0)
		check(fmt.Sprintf("T6.2: slot 2 = 0xBB (Z2's commit survived; X3's revert undid 0xDD; got 0x%x)", slot2),
			slot2.Cmp(big.NewInt(0xbb)) == 0)
	}

	// ── T6.5: exceptional halt (INVALID) during nested write ───
	fmt.Println("\n[T6.5] INVALID-halt in child still rolls back its TSTORE")
	{
		// Child (W2) does TSTORE(5, 0xEE), then 0xFE (INVALID) — exceptional
		// halt that consumes all gas. The frame's state journal must
		// roll back the TSTORE.
		invCode := []byte{
			0x60, 0xee, 0x60, 0x05, 0x5d, // TSTORE(5, 0xEE)
			0xfe,                          // INVALID
		}

		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		w2 := common.HexToAddress("0x0000000000000000000000000000000000000107")
		deployVictim(st, w2, invCode)

		scaffold := append([]byte{}, tstoreLiteral(5, 0x66)...)
		scaffold = append(scaffold, delegateCallVictim(w2)...)
		scaffold = append(scaffold, tloadAndReturn32(5)...)

		out, _, err := runFrame(scaffold, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T6.5: TLOAD(5) = 0x66 (INVALID-halt rolled back 0xEE; got 0x%x, err=%v)",
			got, err),
			err == nil && got.Cmp(big.NewInt(0x66)) == 0)
	}

	// ── T5.1: cross-contract namespace isolation ───────────────
	fmt.Println("\n[T5.1] CALL (not DELEGATECALL) Z3 (TSTORE(5,0x99)+STOP); TLOAD(5) in scaffold — must return 0")
	{
		// CALL means Z3 executes in Z3's namespace, NOT scaffold's.
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		z3 := common.HexToAddress("0x0000000000000000000000000000000000000108")
		deployVictim(st, z3, tstoreThenStop(5, 0x99))

		scaffold := append([]byte{}, callVictim(z3)...)
		scaffold = append(scaffold, tloadAndReturn32(5)...)

		out, _, err := runFrame(scaffold, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T5.1: TLOAD(5) in scaffold = 0 (Z3's TSTORE landed in Z3's namespace; got 0x%x, err=%v)",
			got, err),
			err == nil && got.Sign() == 0)
	}

	// ── T7 (priority, item #83 cross-check): TSTORE in 7702-delegated context ─
	fmt.Println("\n[T7 priority] TSTORE(5, 0x99) inside B's code, executed in A's context (7702)")
	{
		// B's code: TSTORE(5, 0x99); STOP.
		bCode := tstoreThenStop(5, 0x99)

		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		addrB := common.HexToAddress("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
		st.CreateAccount(addrB)
		st.SetCode(addrB, bCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

		addrA := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		st.CreateAccount(addrA)
		st.SetCode(addrA, gtypes.AddressToDelegation(addrB), tracing.CodeChangeUnspecified)
		st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)

		// Scaffold: CALL A.
		scaffold := append([]byte{}, callVictim(addrA)...)
		scaffold = append(scaffold, 0x00) // STOP

		_, post, err := runFrame(scaffold, st)
		check(fmt.Sprintf("T7: outer frame succeeded (err=%v)", err), err == nil)
		// Verify directly via the StateDB: A's transient[5] = 0x99.
		slot5 := common.BigToHash(big.NewInt(5))
		valA := post.GetTransientState(addrA, slot5)
		valB := post.GetTransientState(addrB, slot5)
		check(fmt.Sprintf("T7 (priority): transient[A, 5] = 0x99 (got %x)", valA),
			valA[31] == 0x99)
		check(fmt.Sprintf("T7: transient[B, 5] = 0 (B's namespace untouched; got %x)", valB),
			valB == (common.Hash{}))
	}

	// ── E0 control: TSTORE+TLOAD same frame round-trip ─────────
	fmt.Println("\n[E0 control] TSTORE(5, 0xab); TLOAD(5) round-trip in same frame")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		scaffold := append([]byte{}, tstoreLiteral(5, 0xab)...)
		scaffold = append(scaffold, tloadAndReturn32(5)...)

		out, _, err := runFrame(scaffold, st)
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("E0: TLOAD(5) = 0xAB (got 0x%x, err=%v)", got, err),
			err == nil && got.Cmp(big.NewInt(0xab)) == 0)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
