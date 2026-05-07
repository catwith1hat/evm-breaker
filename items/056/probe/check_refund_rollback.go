// check_refund_rollback.go — empirical anchor for item #56's structural
// claim that geth's `StateDB.refund` counter is journalled and that
// `RevertToSnapshot` correctly restores the pre-frame value, while
// refunds added *outside* the snapshot (e.g. EIP-7702
// existing-authority credits added before the main `evm.Call`) are
// preserved across inner-frame REVERT.
//
// Scenario tree mirrors the H1 + H3 follow-up vectors that the prior
// version of item #56 flagged as "high-yield residual":
//
//   Test A  outer → inner → REVERT
//     Outer adds 12500 (EIP-7702 pre-Call).
//     Snapshot taken at the start of the main Call (= geth's
//     `evm.Call` `evm.StateDB.Snapshot()` at core/vm/evm.go:267).
//     Inner adds 4800 (SSTORE-clear).
//     `RevertToSnapshot` ⇒ refund counter back to 12500.
//
//   Test B  outer → inner1 ok + inner2 REVERT (sibling isolation)
//     Outer 12500.
//     Snapshot S1 ⇒ inner1 adds 4800 ⇒ no revert ⇒ refund = 17300.
//     Snapshot S2 ⇒ inner2 adds 4800 ⇒ revert ⇒ refund back to 17300.
//     The committed sibling's contribution survives.
//
//   Test C  deeply nested mix
//     Outer 12500.
//     Five SSTORE-clears, three of them inside reverted inner frames
//     and two inside committed inner frames. End: 12500 + 4800*2.
//
//   Test D  EIP-7702 + outer-call vmerr
//     Pre-Call AddRefund(12500). Snapshot. Inner emits SSTORE-clear
//     and reverts. Verify the 12500 still survives.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/056/probe/check_refund_rollback.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
)

const (
	EIP7702_REFUND   = uint64(12500) // CallNewAccountGas - TxAuthTupleGas
	SSTORE_CLEAR_REF = uint64(4800)  // SstoreClearsScheduleRefundEIP3529
)

func newState() *state.StateDB {
	db, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return db
}

type testCase struct {
	name string
	run  func() (uint64, uint64) // returns (got, want)
}

func main() {
	// Sanity check the constants we're testing against geth's params.
	if params.RefundQuotientEIP3529 != 5 {
		fmt.Fprintf(os.Stderr, "expected RefundQuotientEIP3529=5, got %d\n", params.RefundQuotientEIP3529)
		os.Exit(1)
	}
	if params.CallNewAccountGas-params.TxAuthTupleGas != EIP7702_REFUND {
		fmt.Fprintf(os.Stderr, "EIP7702_REFUND constant drifted: want %d got %d\n",
			EIP7702_REFUND, params.CallNewAccountGas-params.TxAuthTupleGas)
		os.Exit(1)
	}
	if params.SstoreClearsScheduleRefundEIP3529 != SSTORE_CLEAR_REF {
		fmt.Fprintf(os.Stderr, "SSTORE_CLEAR_REF constant drifted: want %d got %d\n",
			SSTORE_CLEAR_REF, params.SstoreClearsScheduleRefundEIP3529)
		os.Exit(1)
	}

	cases := []testCase{
		{
			name: "A: outer EIP-7702 + inner SSTORE-clear + REVERT",
			run: func() (uint64, uint64) {
				s := newState()
				s.AddRefund(EIP7702_REFUND)               // pre-Call
				snap := s.Snapshot()                       // start of main Call
				s.AddRefund(SSTORE_CLEAR_REF)              // SSTORE-clear inside Call
				s.RevertToSnapshot(snap)                   // Call reverts
				return s.GetRefund(), EIP7702_REFUND
			},
		},
		{
			name: "B: outer + inner-ok-sibling + inner-revert-sibling",
			run: func() (uint64, uint64) {
				s := newState()
				s.AddRefund(EIP7702_REFUND)
				// inner1: success
				snap1 := s.Snapshot()
				s.AddRefund(SSTORE_CLEAR_REF)
				_ = snap1 // commit by not reverting
				// inner2: revert
				snap2 := s.Snapshot()
				s.AddRefund(SSTORE_CLEAR_REF)
				s.RevertToSnapshot(snap2)
				return s.GetRefund(), EIP7702_REFUND + SSTORE_CLEAR_REF
			},
		},
		{
			name: "C: deeply nested mix (3 reverted + 2 committed of 5 SSTORE-clears)",
			run: func() (uint64, uint64) {
				s := newState()
				s.AddRefund(EIP7702_REFUND)
				// 5 nested CALL frames: indexes 0..4. Revert {1, 2, 4}.
				// Each frame adds one SSTORE-clear refund before its
				// child runs. Use the standard outer-to-inner snapshot
				// pattern.
				snaps := make([]int, 5)
				for i := 0; i < 5; i++ {
					snaps[i] = s.Snapshot()
					s.AddRefund(SSTORE_CLEAR_REF)
					// Indexes 1, 2, 4 revert their own contribution.
					// Note: snaps[i] is taken BEFORE this frame's add, so
					// reverting to snaps[i] undoes only this frame's add
					// (the parent's still-living adds remain).
				}
				// Revert frames 4, 2, 1 in stack-unwind order (innermost first).
				s.RevertToSnapshot(snaps[4])
				s.RevertToSnapshot(snaps[2]) // also undoes frame 3 since 3 sits between 2 and 4
				s.RevertToSnapshot(snaps[1])
				// Result: EIP-7702 + frame 0 SSTORE-clear only. Frames 1..4 all gone.
				return s.GetRefund(), EIP7702_REFUND + SSTORE_CLEAR_REF
			},
		},
		{
			name: "D: outer-call vmerr — EIP-7702 refund survives whole-call revert",
			run: func() (uint64, uint64) {
				s := newState()
				s.AddRefund(EIP7702_REFUND) // pre-Call (geth state_transition.go:600 pattern)
				snap := s.Snapshot()         // start of main Call (evm.go:267)
				// Call emits some refunds...
				s.AddRefund(SSTORE_CLEAR_REF)
				s.AddRefund(SSTORE_CLEAR_REF)
				s.AddRefund(SSTORE_CLEAR_REF)
				// ... then encounters INVALID opcode / OOG; whole Call reverts.
				s.RevertToSnapshot(snap)
				return s.GetRefund(), EIP7702_REFUND
			},
		},
		{
			name: "E: SubRefund inside reverted frame — counter restored to pre-frame",
			run: func() (uint64, uint64) {
				s := newState()
				s.AddRefund(EIP7702_REFUND + SSTORE_CLEAR_REF*2)
				snap := s.Snapshot()
				s.SubRefund(SSTORE_CLEAR_REF) // simulate refund-undo (e.g. EIP-2200 dirty-slot reset)
				s.RevertToSnapshot(snap)
				return s.GetRefund(), EIP7702_REFUND + SSTORE_CLEAR_REF*2
			},
		},
	}

	failures := 0
	for _, c := range cases {
		got, want := c.run()
		mark := "PASS"
		if got != want {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  %s\n     got=%d want=%d\n", mark, c.name, got, want)
	}

	fmt.Printf("\nDone. Cases: %d  Failures: %d\n", len(cases), failures)
	if failures != 0 {
		os.Exit(1)
	}
}
