// check_blockhash.go — empirical anchor for item #71's BLOCKHASH
// (0x40) six-client number-decoding equivalence at Prague/Osaka.
//
// Covers H1 (gas 20 = GasExtStep), H2 (lookback 256 inclusive on
// both sides + lower-bound clamp), and H3 (all five u256-to-native
// squashing strategies are observably equivalent on the full
// {in-window, out-of-window, overflow} decision tree).
//
// The five strategies (per the audit's findings):
//   geth/erigon:  Uint64WithOverflow + window check
//   revm:         checked_sub(currentBlock, n) → diff in [1, 256]
//   ethrex:       u64::try_from(n).ok() + take_if(n < C && C-n <= 256)
//   nethermind:   clamp `n` to long.MaxValue, then n >= header.Number
//   besu:         trim leading zeros + size > 8 reject + signed long
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/071/probe/check_blockhash.go
package main

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"os"

	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
)

// Verdict is true if BLOCKHASH should return the actual hash, false
// if it should return zero.
type Verdict bool

const (
	HashV  Verdict = true
	ZeroV  Verdict = false
)

// strategyGeth: u256 -> u64 via overflow check, then window predicate.
//   if overflow → zero
//   else upper = C; lower = max(0, upper - 256)  (geth's clamp)
//   if num64 in [lower, upper) → hash
//   else → zero
func strategyGeth(n *uint256.Int, C uint64) Verdict {
	num64, overflow := n.Uint64WithOverflow()
	if overflow {
		return ZeroV
	}
	var lower uint64
	upper := C
	if upper < 257 {
		lower = 0
	} else {
		lower = upper - 256
	}
	if num64 >= lower && num64 < upper {
		return HashV
	}
	return ZeroV
}

// strategyRevm: checked_sub(C, n) → diff. None or 0 or > 256 → zero.
func strategyRevm(n *uint256.Int, C uint64) Verdict {
	currentU256 := uint256.NewInt(C)
	if n.Cmp(currentU256) > 0 {
		// requested > current → checked_sub returns None
		return ZeroV
	}
	diff := new(uint256.Int).Sub(currentU256, n)
	// diff is now in [0, C]. The lowest u64 limb is the value since
	// diff <= C <= 2^63 in our test grid.
	d := diff.Uint64()
	if d == 0 || d > 256 {
		return ZeroV
	}
	return HashV
}

// strategyEthrex: u64::try_from(n).ok() + take_if(n < C && C-n <= 256).
func strategyEthrex(n *uint256.Int, C uint64) Verdict {
	if n.BitLen() > 64 {
		return ZeroV
	}
	num64 := n.Uint64()
	if num64 >= C {
		return ZeroV
	}
	if C-num64 > 256 {
		return ZeroV
	}
	return HashV
}

// strategyNethermind: clamp n to long.MaxValue (2^63 - 1), then check
// against header.Number. If clamped >= C → null → zero. Then provider
// returns null for out-of-window → zero.
func strategyNethermind(n *uint256.Int, C uint64) Verdict {
	const longMax = uint64(1) << 63 - 1 // 2^63 - 1
	var clamped uint64
	if n.BitLen() > 64 || n.Uint64() > longMax {
		clamped = longMax
	} else {
		clamped = n.Uint64()
	}
	if clamped >= C {
		return ZeroV
	}
	// Provider check: in-window iff [C-256, C-1] inclusive.
	if C-clamped > 256 {
		return ZeroV
	}
	return HashV
}

// strategyBesu: trim leading zeros; reject if remaining > 8 bytes;
// otherwise toLong (signed). If signed result < 0 OR >= C OR < C-256
// → zero.
func strategyBesu(n *uint256.Int, C uint64) Verdict {
	bigN := n.ToBig()
	raw := bigN.Bytes() // already trimmed of leading zeros
	if len(raw) > 8 {
		return ZeroV
	}
	// Convert to signed long: if top bit of the (≤ 8) bytes is set →
	// negative when interpreted as int64.
	if len(raw) == 8 && raw[0]&0x80 != 0 {
		// signed-toLong: negative → < 0 → zero
		return ZeroV
	}
	num64 := bigN.Uint64() // safe since size ≤ 8
	num64Signed := int64(num64)
	if num64Signed < 0 {
		return ZeroV
	}
	if uint64(num64Signed) >= C {
		return ZeroV
	}
	if C-uint64(num64Signed) > 256 {
		return ZeroV
	}
	return HashV
}

// referenceVerdict: the canonical EIP-1344-and-friends rule — n in
// [max(0, C-256), C-1] inclusive AND n fits in u64.
func referenceVerdict(n *uint256.Int, C uint64) Verdict {
	if n.BitLen() > 64 {
		return ZeroV
	}
	num64 := n.Uint64()
	if C == 0 {
		return ZeroV
	}
	if num64 >= C {
		return ZeroV
	}
	if C-num64 > 256 {
		return ZeroV
	}
	return HashV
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

	// ── H1: gas constant ────────────────────────────────────────
	fmt.Println("[H1] BLOCKHASH static gas = 20 (GasExtStep)")
	check(fmt.Sprintf("vm.GasExtStep = 20 (got %d)", vm.GasExtStep),
		vm.GasExtStep == 20)

	// ── H3: dense boundary grid for all 5 strategies ─────────────
	fmt.Println("\n[H3] u256-squashing equivalence across 5 strategies — boundary grid")

	// We test (C, n) over ranges that cover every interesting boundary.
	type strategy struct {
		name string
		f    func(*uint256.Int, uint64) Verdict
	}
	strategies := []strategy{
		{"geth", strategyGeth},
		{"revm", strategyRevm},
		{"ethrex", strategyEthrex},
		{"nethermind", strategyNethermind},
		{"besu", strategyBesu},
	}

	// For each currentBlock, sweep n through the boundary region.
	currentBlocks := []uint64{0, 1, 256, 257, 1024, 1_000_000, 1<<48 - 1}
	totalGrid := 0
	disagreementsByPair := make(map[[2]string]int)
	for _, C := range currentBlocks {
		var nValues []*uint256.Int
		// Always include 0, 1, around C, around C-256, and at u64 max.
		nValues = append(nValues,
			uint256.NewInt(0),
			uint256.NewInt(1),
		)
		// Around C-256 boundary (inclusive): C-257 (out), C-256 (in),
		// C-255 (in), C-128 (in), C-1 (in), C (out, self), C+1 (out, future).
		add := func(v int64) {
			if int64(C)+v < 0 {
				return
			}
			nValues = append(nValues, uint256.NewInt(uint64(int64(C)+v)))
		}
		for _, off := range []int64{-258, -257, -256, -255, -128, -1, 0, 1, 100} {
			add(off)
		}
		// Plus oversized values:
		nValues = append(nValues,
			uint256.NewInt(^uint64(0)),                    // u64::MAX
			new(uint256.Int).Lsh(uint256.NewInt(1), 63),    // 2^63
			new(uint256.Int).Lsh(uint256.NewInt(1), 64),    // 2^64
			new(uint256.Int).Lsh(uint256.NewInt(1), 128),   // 2^128
			new(uint256.Int).Lsh(uint256.NewInt(1), 255),   // 2^255
			new(uint256.Int).Sub(uint256.NewInt(0), uint256.NewInt(1)), // MAX_U256
		)

		for _, n := range nValues {
			ref := referenceVerdict(n, C)
			results := make(map[string]Verdict)
			for _, st := range strategies {
				results[st.name] = st.f(n, C)
			}
			for _, st := range strategies {
				if results[st.name] != ref {
					key := [2]string{st.name, "reference"}
					disagreementsByPair[key]++
					if disagreementsByPair[key] <= 3 {
						fmt.Printf("  DISAGREE  %s @ C=%d, n=%s: got=%v want=%v\n",
							st.name, C, n.Hex(), results[st.name], ref)
					}
				}
			}
			totalGrid++
		}
	}
	totalDisagreements := 0
	for _, v := range disagreementsByPair {
		totalDisagreements += v
	}
	check(fmt.Sprintf("boundary grid (%d (C, n) tuples): all 5 strategies match reference (%d disagreements)",
		totalGrid, totalDisagreements),
		totalDisagreements == 0)

	// ── H3 fuzz: 5000 random (C, n) ─────────────────────────────
	fmt.Println("\n[H3 fuzz] 5000 random (C, n) — all 5 strategies match reference")
	rng := rand.NewPCG(0xb10c4a5400000001, 0xfeedface_beefc0de)
	r := rand.New(rng)
	mismatches := 0
	for i := 0; i < 5000; i++ {
		// Pick C in a range that exercises the lower-bound clamp.
		C := uint64(r.IntN(1 << 31))
		// Pick n with biased distribution: 50% in window range, 25%
		// near boundary, 25% truly random across u256.
		var n uint256.Int
		switch r.IntN(4) {
		case 0:
			// in window: C - x where x in [1, 256]
			if C > 256 {
				n.SetUint64(C - uint64(r.IntN(256)+1))
			} else if C > 0 {
				n.SetUint64(uint64(r.IntN(int(C))))
			}
		case 1:
			// boundary: C ± small offset
			off := int64(r.IntN(20)) - 10
			val := int64(C) + off
			if val < 0 {
				val = 0
			}
			n.SetUint64(uint64(val))
		case 2:
			// random u64
			n.SetUint64(r.Uint64())
		case 3:
			// random u256: random 32 bytes
			var buf [32]byte
			for j := range buf {
				buf[j] = byte(r.UintN(256))
			}
			n.SetBytes(buf[:])
		}
		ref := referenceVerdict(&n, C)
		for _, st := range strategies {
			if st.f(&n, C) != ref {
				mismatches++
				if mismatches <= 3 {
					fmt.Printf("  DISAGREE  %s @ C=%d, n=%s: got=%v want=%v\n",
						st.name, C, n.Hex(), st.f(&n, C), ref)
				}
			}
		}
	}
	check(fmt.Sprintf("5000 random tuples × 5 strategies = 25000 evaluations: %d mismatches",
		mismatches),
		mismatches == 0)

	// ── H2: lookback = 256 inclusive boundary ────────────────────
	fmt.Println("\n[H2] lookback = 256 inclusive on BOTH sides")
	{
		C := uint64(1024)
		// (C - 256) should be in window (oldest in-window block).
		nIn := uint256.NewInt(C - 256)
		check(fmt.Sprintf("BLOCKHASH(C-256=%d) at C=%d: in window", C-256, C),
			referenceVerdict(nIn, C) == HashV)
		// (C - 257) should be out of window.
		nOut := uint256.NewInt(C - 257)
		check(fmt.Sprintf("BLOCKHASH(C-257=%d) at C=%d: out of window", C-257, C),
			referenceVerdict(nOut, C) == ZeroV)
		// (C - 1) should be in window.
		nLast := uint256.NewInt(C - 1)
		check(fmt.Sprintf("BLOCKHASH(C-1=%d) at C=%d: in window", C-1, C),
			referenceVerdict(nLast, C) == HashV)
		// C itself should be out (self-reference).
		nSelf := uint256.NewInt(C)
		check(fmt.Sprintf("BLOCKHASH(C=%d) at C=%d: out (self-reference)", C, C),
			referenceVerdict(nSelf, C) == ZeroV)
	}

	// ── H2 lower-bound clamp: currentBlock < 256 ─────────────────
	fmt.Println("\n[H2] lower-bound clamp at currentBlock < 256")
	for _, C := range []uint64{0, 1, 100, 256} {
		// At C = 0: nothing in window.
		// At C ≥ 1: blocks [0, C-1] inclusive should be in window.
		if C == 0 {
			n := uint256.NewInt(0)
			check(fmt.Sprintf("at C=0: BLOCKHASH(0) = zero", ),
				referenceVerdict(n, C) == ZeroV)
		} else {
			n0 := uint256.NewInt(0)
			expected := HashV
			// At C=256, block 0 is at C-256, still in (inclusive).
			// At C=255, no clamping needed; block 0 is at C-255 in window.
			ok := referenceVerdict(n0, C) == expected
			check(fmt.Sprintf("at C=%d: BLOCKHASH(0) = hash (lower-bound clamp)", C), ok)
		}
	}

	// ── Cross-check vs math/big ──────────────────────────────────
	fmt.Println("\n[cross] u256/big.Int subtraction agreement")
	{
		C := uint64(1024)
		bigC := new(big.Int).SetUint64(C)
		for _, n := range []uint64{C - 256, C - 1, C, C + 1, 0} {
			bigN := new(big.Int).SetUint64(n)
			diff := new(big.Int).Sub(bigC, bigN)
			inWindow := diff.Sign() > 0 && diff.Cmp(big.NewInt(256)) <= 0
			expected := referenceVerdict(uint256.NewInt(n), C)
			got := HashV
			if !inWindow {
				got = ZeroV
			}
			check(fmt.Sprintf("C=%d, n=%d: big.Int diff=%s in-window=%v ref=%v",
				C, n, diff.String(), inWindow, expected),
				got == expected)
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
