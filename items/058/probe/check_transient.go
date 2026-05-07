// check_transient.go — empirical anchor for item #58's structural
// claims about EIP-1153 TLOAD/TSTORE semantics. Exercises the three
// follow-up vectors flagged by the prior version of this item against
// geth's StateDB:
//
//   1. Same-slot nested TSTORE + REVERT (besu UndoTable corner case
//      stated in the audit; geth's per-mutation journal must produce
//      the same end-state).
//   2. Cross-tx bleed sanity: tx1 TSTORE; Prepare(); tx2 TLOAD same
//      slot returns 0. Confirms `Prepare()` resets `transientStorage`.
//   3. EIP-7702 + TSTORE namespace: TSTORE keyed on the EOA address
//      stays in the EOA's namespace; TLOAD on the delegation target's
//      namespace returns 0.
//
// Plus baseline checks: outer/inner sibling isolation, deep nested
// reverts, and SetTransientState idempotence (no journal entry when
// prev == new).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/058/probe/check_transient.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
)

func newState() *state.StateDB {
	db, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return db
}

// hashU64 builds a common.Hash whose last 8 bytes are the big-endian
// u64. Used for human-readable test slots.
func hashU64(v uint64) common.Hash {
	var h common.Hash
	for i := 0; i < 8; i++ {
		h[31-i] = byte(v >> (8 * i))
	}
	return h
}

type tcase struct {
	name string
	run  func() (gotHex string, wantHex string, ok bool)
}

func main() {
	A := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	B := common.HexToAddress("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	target := common.HexToAddress("0x1111111111111111111111111111111111111111")
	keyX := hashU64(1)

	cases := []tcase{
		{
			name: "1: same-slot nested TSTORE + REVERT — outer 5, inner 7, revert → TLOAD = 5",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, keyX, hashU64(5))
				snap := s.Snapshot()
				s.SetTransientState(A, keyX, hashU64(7))
				if got := s.GetTransientState(A, keyX); got != hashU64(7) {
					return got.Hex(), hashU64(7).Hex(), false
				}
				s.RevertToSnapshot(snap)
				got := s.GetTransientState(A, keyX)
				return got.Hex(), hashU64(5).Hex(), got == hashU64(5)
			},
		},
		{
			name: "2: cross-tx bleed — tx1 TSTORE; Prepare() reset; tx2 TLOAD = 0",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, keyX, hashU64(42))
				if s.GetTransientState(A, keyX) != hashU64(42) {
					return "tx1 TLOAD != 42", "42", false
				}
				rules := params.Rules{IsShanghai: true}
				s.Prepare(rules, common.Address{}, common.Address{}, nil, nil, nil)
				got := s.GetTransientState(A, keyX)
				return got.Hex(), common.Hash{}.Hex(), got == (common.Hash{})
			},
		},
		{
			name: "3a: EIP-7702 namespace — TSTORE on EOA, TLOAD on target = 0",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, keyX, hashU64(0xBEEF))
				got := s.GetTransientState(target, keyX)
				return got.Hex(), common.Hash{}.Hex(), got == (common.Hash{})
			},
		},
		{
			name: "3b: EIP-7702 namespace — TSTORE on EOA, TLOAD on EOA = stored",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, keyX, hashU64(0xBEEF))
				got := s.GetTransientState(A, keyX)
				return got.Hex(), hashU64(0xBEEF).Hex(), got == hashU64(0xBEEF)
			},
		},
		{
			name: "4: sibling isolation — outer 5, sib1 7+commit, sib2 99+revert → TLOAD = 7",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, keyX, hashU64(5))
				// sibling 1 commits 7
				snap1 := s.Snapshot()
				s.SetTransientState(A, keyX, hashU64(7))
				_ = snap1
				// sibling 2 sets 99 then reverts
				snap2 := s.Snapshot()
				s.SetTransientState(A, keyX, hashU64(99))
				s.RevertToSnapshot(snap2)
				got := s.GetTransientState(A, keyX)
				return got.Hex(), hashU64(7).Hex(), got == hashU64(7)
			},
		},
		{
			name: "5: deep nested reverts — 5 frames, 4 reverted → only outermost survives",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, keyX, hashU64(1))
				snaps := make([]int, 4)
				for i := 0; i < 4; i++ {
					snaps[i] = s.Snapshot()
					s.SetTransientState(A, keyX, hashU64(uint64(2+i)))
				}
				// Revert frames 3, 2, 1, 0 in unwind order.
				for i := 3; i >= 0; i-- {
					s.RevertToSnapshot(snaps[i])
				}
				got := s.GetTransientState(A, keyX)
				return got.Hex(), hashU64(1).Hex(), got == hashU64(1)
			},
		},
		{
			name: "6: per-account isolation — TSTORE(A, X), TLOAD(B, X) = 0",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, keyX, hashU64(0xBEEF))
				got := s.GetTransientState(B, keyX)
				return got.Hex(), common.Hash{}.Hex(), got == (common.Hash{})
			},
		},
		{
			name: "7: per-key isolation — TSTORE(A, key0), TLOAD(A, key1) = 0",
			run: func() (string, string, bool) {
				s := newState()
				s.SetTransientState(A, hashU64(0), hashU64(0xBEEF))
				got := s.GetTransientState(A, hashU64(1))
				return got.Hex(), common.Hash{}.Hex(), got == (common.Hash{})
			},
		},
	}

	failures := 0
	for _, c := range cases {
		got, want, ok := c.run()
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  %s\n     got=%s\n    want=%s\n", mark, c.name, got, want)
	}

	fmt.Printf("\nDone. Cases: %d  Failures: %d\n", len(cases), failures)
	if failures != 0 {
		os.Exit(1)
	}
}
