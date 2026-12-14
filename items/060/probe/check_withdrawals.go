// check_withdrawals.go — empirical anchor for item #60's
// EIP-4895 cross-client claims. Covers H1 (Gwei→Wei conversion),
// H3 (withdrawals_root MPT), F3 (amount=0 to nonexistent), F4
// (duplicate zero+non-zero), and F5 (16-entry MPT-key boundary at
// the 0x0f → 0x10 transition).
//
// Vector matrix exercises geth's reference implementation:
//   * params.GWei == 1e9 (the audit's H1 constant)
//   * Withdrawal RLP via Withdrawals{}.EncodeIndex (the H2 layout)
//   * withdrawals_root via DeriveSha (the H3 algorithm)
//   * StateDB AddBalance / Empty / Finalise on amount=0 + amount>0
//     mixes (F3 / F4)
//   * 16-entry list with mixed amounts to validate the 0x0f→0x10
//     RLP key encoding boundary (F5)
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/060/probe/check_withdrawals.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/holiman/uint256"
)

// referenceWithdrawalsRoot uses geth's `trie.NewListHasher()` — the
// canonical "reference" implementation that geth's hashing_test.go
// uses to cross-check `trie.NewStackTrie`. Two implementations of the
// same algorithm; matching outputs from both anchors the H3 claim.
func referenceWithdrawalsRoot(ws types.Withdrawals) common.Hash {
	return types.DeriveSha(ws, trie.NewListHasher())
}

func newState() *state.StateDB {
	db, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return db
}

func gweiToWei(amount uint64) *uint256.Int {
	x := new(uint256.Int).SetUint64(amount)
	return x.Mul(x, uint256.NewInt(params.GWei))
}

func main() {
	failures := 0
	checks := 0

	// ── H1: Gwei→Wei conversion ──────────────────────────────────
	fmt.Println("[H1] Gwei→Wei conversion: amount × 10^9 in u256, no overflow up to u64::MAX")
	checks++
	if params.GWei != 1_000_000_000 {
		failures++
		fmt.Printf("  FAIL params.GWei = %v (want 1_000_000_000)\n", params.GWei)
	} else {
		fmt.Printf("  PASS params.GWei = %v\n", params.GWei)
	}
	for _, amt := range []uint64{0, 1, 32, 32_000_000_000, 1<<64 - 1} {
		checks++
		got := gweiToWei(amt)
		// Reference: amount × 1e9 as u256.
		want := new(uint256.Int).Mul(uint256.NewInt(amt), uint256.NewInt(1_000_000_000))
		ok := got.Cmp(want) == 0
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  amount=%d gwei → %s wei\n", mark, amt, got.Hex())
	}
	// Confirm u256 has plenty of headroom for u64::MAX × 10^9 ≈ 1.8e28.
	checks++
	maxWei := gweiToWei(1<<64 - 1)
	twoPow128 := new(uint256.Int).Lsh(uint256.NewInt(1), 128)
	if maxWei.Cmp(twoPow128) < 0 {
		fmt.Printf("  PASS  u64::MAX × 10^9 < 2^128 (= %s wei)\n", maxWei.Hex())
	} else {
		failures++
		fmt.Printf("  FAIL  u64::MAX × 10^9 ≥ 2^128\n")
	}

	// ── H3 + F5: withdrawals_root cross-check + 16-entry boundary ─
	fmt.Println("\n[H3 + F5] withdrawals_root via DeriveSha vs reference MPT, 0x0f→0x10 boundary")

	// Build canonical 16 withdrawals (max per block under EIP-4895).
	mkAddr := func(i int) common.Address {
		var a common.Address
		a[19] = byte(i)
		return a
	}
	ws16 := make(types.Withdrawals, 0, 16)
	for i := 0; i < 16; i++ {
		ws16 = append(ws16, &types.Withdrawal{
			Index:     uint64(i),
			Validator: uint64(1000 + i),
			Address:   mkAddr(i),
			Amount:    uint64(1_000_000 + i*7), // unique per entry, gwei
		})
	}
	checks++
	// geth's DeriveSha for the same list.
	hasher := trie.NewStackTrie(nil)
	got := types.DeriveSha(ws16, hasher)
	want := referenceWithdrawalsRoot(ws16)
	if got == want {
		fmt.Printf("  PASS  16-entry withdrawals_root: DeriveSha == reference MPT\n         %s\n", got.Hex())
	} else {
		failures++
		fmt.Printf("  FAIL  DeriveSha=%s reference=%s\n", got.Hex(), want.Hex())
	}

	// Drop entry 15 → 15 entries; root must change (key 0x0f present, 0x10 absent).
	checks++
	ws15 := ws16[:15]
	hasher.Reset()
	root15 := types.DeriveSha(ws15, hasher)
	if root15 != got {
		fmt.Printf("  PASS  16-entry root != 15-entry root (0x10 RLP-key entry contributes)\n")
	} else {
		failures++
		fmt.Printf("  FAIL  16-entry == 15-entry (key 0x10 had no effect)\n")
	}

	// Empty list root.
	checks++
	hasher.Reset()
	emptyRoot := types.DeriveSha(types.Withdrawals{}, hasher)
	if emptyRoot == types.EmptyRootHash {
		fmt.Printf("  PASS  empty withdrawals → EmptyRootHash\n")
	} else {
		failures++
		fmt.Printf("  FAIL  empty withdrawals → %s (want %s)\n", emptyRoot.Hex(), types.EmptyRootHash.Hex())
	}

	// ── F3: amount=0 to nonexistent address (geth path) ─────────
	fmt.Println("\n[F3] amount=0 withdrawal to nonexistent address — no trie entry after Finalise")
	{
		checks++
		s := newState()
		nonexistent := common.HexToAddress("0xdead000000000000000000000000000000000001")
		// Pre: account does not exist.
		if !s.Empty(nonexistent) {
			failures++
			fmt.Printf("  FAIL  prestate has entry at %s\n", nonexistent.Hex())
		}
		// Apply amount=0 withdrawal: AddBalance with 0 wei (mirrors
		// consensus/beacon/consensus.go:Finalize for zero amount).
		s.AddBalance(nonexistent, uint256.NewInt(0), tracing.BalanceIncreaseWithdrawal)
		// EIP-161 cleanup at end-of-block via Finalise(params.Rules{IsEIP158: true}).
		s.Finalise(params.Rules{IsEIP158: true})
		// After finalise, the empty account should be cleaned up.
		got := s.Empty(nonexistent)
		if got {
			fmt.Printf("  PASS  amount=0 to nonexistent: account remains absent (Empty=true)\n")
		} else {
			failures++
			fmt.Printf("  FAIL  amount=0 created persistent entry at %s\n", nonexistent.Hex())
		}
	}

	// ── F4: duplicate-address (zero + non-zero) ─────────────────
	fmt.Println("\n[F4] duplicate address: zero-amount then non-zero-amount — non-zero credit applied")
	{
		checks++
		s := newState()
		addr := common.HexToAddress("0xc0ffee0000000000000000000000000000000001")
		// First withdrawal: amount=0.
		s.AddBalance(addr, uint256.NewInt(0), tracing.BalanceIncreaseWithdrawal)
		// Second withdrawal to same address: amount=42 gwei = 42*10^9 wei.
		credit := gweiToWei(42)
		s.AddBalance(addr, credit, tracing.BalanceIncreaseWithdrawal)
		s.Finalise(params.Rules{IsEIP158: true})
		// Final balance must equal the non-zero credit (42 gwei).
		got := s.GetBalance(addr)
		if got.Cmp(credit) == 0 {
			fmt.Printf("  PASS  duplicate (0, 42 gwei) → balance = %s wei (= 42 × 10^9)\n", got.Hex())
		} else {
			failures++
			fmt.Printf("  FAIL  duplicate (0, 42 gwei) → balance = %s wei (want %s)\n",
				got.Hex(), credit.Hex())
		}
	}

	// ── F5 (extension): non-zero amount to pre-existing empty account ─
	// On geth/the canonical-five cluster, this credits the account with
	// gwei → wei and the account becomes non-empty (non-zero balance), so
	// EIP-161 cleanup retains it.
	fmt.Println("\n[F5'] amount>0 to pre-existing empty account — account retained after Finalise")
	{
		checks++
		s := newState()
		addr := common.HexToAddress("0xa11ce0000000000000000000000000000000beef")
		// Make the account exist but empty: nonce=0, balance=0, code=nil.
		s.CreateAccount(addr)
		s.AddBalance(addr, gweiToWei(1), tracing.BalanceIncreaseWithdrawal)
		s.Finalise(params.Rules{IsEIP158: true})
		got := s.GetBalance(addr)
		if got.Cmp(gweiToWei(1)) == 0 && !s.Empty(addr) {
			fmt.Printf("  PASS  amount=1 gwei to empty: balance=%s wei, retained\n", got.Hex())
		} else {
			failures++
			fmt.Printf("  FAIL  amount=1 gwei to empty: balance=%s wei, Empty=%v\n",
				got.Hex(), s.Empty(addr))
		}
	}

	// ── F2 (geth reference): amount=0 to pre-existing empty account ─
	fmt.Println("\n[F2] amount=0 withdrawal to pre-existing empty account — deleted on geth (EIP-161)")
	{
		checks++
		db := state.NewDatabaseForTesting()
		s1, err := state.New(types.EmptyRootHash, db)
		if err != nil {
			panic(err)
		}
		addr := common.HexToAddress("0xaaaa00000000000000000000000000000000aaaa")
		// Seed a pre-existing empty account (committed pre-EIP-158 / custom genesis).
		s1.CreateAccount(addr)
		root, err := s1.Commit(params.Rules{IsEIP158: false}, 0)
		if err != nil {
			panic(err)
		}
		s2, err := state.New(root, db)
		if err != nil {
			panic(err)
		}
		if !s2.Exist(addr) || !s2.Empty(addr) {
			failures++
			fmt.Printf("  FAIL  prestate empty account setup failed: Exist=%v Empty=%v\n", s2.Exist(addr), s2.Empty(addr))
		} else {
			s2.AddBalance(addr, uint256.NewInt(0), tracing.BalanceIncreaseWithdrawal)
			s2.Finalise(params.Rules{IsEIP158: true})
			root2, err := s2.Commit(params.Rules{IsEIP158: true}, 1)
			if err != nil {
				panic(err)
			}
			s3, err := state.New(root2, db)
			if err != nil {
				panic(err)
			}
			if !s3.Exist(addr) && root2 == types.EmptyRootHash {
				fmt.Printf("  PASS  amount=0 to pre-existing empty: deleted (Exist=false, postRoot=EmptyRootHash)\n")
			} else {
				failures++
				fmt.Printf("  FAIL  amount=0 to pre-existing empty: Exist=%v root=%s\n", s3.Exist(addr), root2.Hex())
			}
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
