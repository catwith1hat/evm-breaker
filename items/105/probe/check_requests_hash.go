// check_requests_hash.go — empirical anchor for item #105's
// EIP-7685 requests-hash composition audit.
//
// Strategy: drive geth's `types.CalcRequestsHash` across the
// audit's priority test cases and cross-check against an
// independent canonical re-implementation:
//
//   requestsHash = sha256(
//       sha256(0x00 || deposit_data)
//     ‖ sha256(0x01 || withdrawal_data)
//     ‖ sha256(0x02 || consolidation_data)
//   )
//
// with the skip rule: items with `len(item) <= 1` (= type byte
// only, no data) are excluded from the inner concatenation.
//
// Priority cases:
//   T1.1: empty-requests → sha256("") = 0xe3b0…b855.
//   T1.2: single-deposit block → sha256(sha256(0x00 || data)).
//   T1.3: one of each (deposit + withdrawal + consolidation).
//   T2.1: order swap probe — test that the outer hash differs
//         when ordering is permuted.
//   T2.2 (priority): empty-list inclusion bug — type-byte-only
//         entries (e.g., [0x01]) must be SKIPPED, not hashed.
//   N1.2: block with only deposits — outer = sha256(deposit_inner).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/105/probe/check_requests_hash.go
package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// canonicalRequestsHash implements EIP-7685 from scratch.
func canonicalRequestsHash(requests [][]byte) common.Hash {
	outer := sha256.New()
	for _, item := range requests {
		if len(item) > 1 { // skip type-byte-only entries
			inner := sha256.Sum256(item)
			outer.Write(inner[:])
		}
	}
	var h common.Hash
	copy(h[:], outer.Sum(nil))
	return h
}

// makeRequest constructs an EIP-7685 request item: [type_byte || data].
func makeRequest(typeByte byte, dataLen int) []byte {
	out := make([]byte, 1+dataLen)
	out[0] = typeByte
	for i := 0; i < dataLen; i++ {
		// Deterministic non-zero filler to make hashes stable.
		out[1+i] = byte((int(typeByte) << 4) | (i & 0xf))
	}
	return out
}

// makeEmpty returns a type-byte-only request (no data) — should be
// skipped per the EIP-7685 spec.
func makeEmpty(typeByte byte) []byte {
	return []byte{typeByte}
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

	// ── H5 priority: empty-requests canonical hash ────────────
	fmt.Println("[H5 priority] empty-requests hash = sha256(\"\") = 0xe3b0…b855")
	{
		got := types.CalcRequestsHash(nil)
		want := types.EmptyRequestsHash
		check(fmt.Sprintf("CalcRequestsHash(nil) = EmptyRequestsHash (got %x)", got),
			got == want)
		// Cross-check: also matches our canonical re-impl.
		canonical := canonicalRequestsHash(nil)
		check(fmt.Sprintf("CalcRequestsHash(nil) matches canonical re-impl"),
			got == canonical)
		// Cross-check: also matches sha256("").
		empty := sha256.Sum256(nil)
		check(fmt.Sprintf("EmptyRequestsHash = sha256(\"\") (got %x)", empty[:8]),
			bytes.Equal(got[:], empty[:]))
	}

	// ── H5: empty-requests via empty list ───────────────────
	fmt.Println("\n[H5] empty-requests via [][]byte{} (empty list)")
	{
		got := types.CalcRequestsHash([][]byte{})
		check(fmt.Sprintf("CalcRequestsHash([][]byte{}) = EmptyRequestsHash"),
			got == types.EmptyRequestsHash)
	}

	// ── T1.2: single-deposit block ──────────────────────────
	fmt.Println("\n[T1.2] single-deposit block — geth matches canonical")
	{
		dep := makeRequest(0x00, 192) // EIP-6110 deposit, 192 bytes
		gotGeth := types.CalcRequestsHash([][]byte{dep})
		gotCanon := canonicalRequestsHash([][]byte{dep})
		check(fmt.Sprintf("T1.2: geth == canonical (single deposit)"),
			gotGeth == gotCanon)
		// Also cross-check the math by hand:
		inner := sha256.Sum256(dep)
		outer := sha256.Sum256(inner[:])
		check(fmt.Sprintf("T1.2: result = sha256(sha256(0x00 ‖ data))"),
			bytes.Equal(gotGeth[:], outer[:]))
	}

	// ── T1.3: one of each (3 requests) ──────────────────────
	fmt.Println("\n[T1.3] one of each — geth matches canonical")
	{
		dep := makeRequest(0x00, 192)
		wd := makeRequest(0x01, 76)
		cons := makeRequest(0x02, 116)
		gotGeth := types.CalcRequestsHash([][]byte{dep, wd, cons})
		gotCanon := canonicalRequestsHash([][]byte{dep, wd, cons})
		check(fmt.Sprintf("T1.3: geth == canonical (1 deposit + 1 withdrawal + 1 consolidation)"),
			gotGeth == gotCanon)
		// Verify by hand: outer = sha256(inner1 ‖ inner2 ‖ inner3).
		i1 := sha256.Sum256(dep)
		i2 := sha256.Sum256(wd)
		i3 := sha256.Sum256(cons)
		concat := append(append(append([]byte{}, i1[:]...), i2[:]...), i3[:]...)
		want := sha256.Sum256(concat)
		check(fmt.Sprintf("T1.3: outer hash = sha256(concat of 3 inner hashes)"),
			bytes.Equal(gotGeth[:], want[:]))
	}

	// ── T2.1 (priority): order swap produces different hash ──
	fmt.Println("\n[T2.1 priority] order swap (consolidation, deposit, withdrawal) produces DIFFERENT hash")
	{
		dep := makeRequest(0x00, 192)
		wd := makeRequest(0x01, 76)
		cons := makeRequest(0x02, 116)

		canonical := types.CalcRequestsHash([][]byte{dep, wd, cons})
		swapped := types.CalcRequestsHash([][]byte{cons, dep, wd})
		check(fmt.Sprintf("T2.1: canonical (D, W, C) hash != swapped (C, D, W) hash"),
			canonical != swapped)
		// Sanity: also distinct from each individual ordering.
		check(fmt.Sprintf("T2.1: canonical (D, W, C) != (W, D, C)"),
			canonical != types.CalcRequestsHash([][]byte{wd, dep, cons}))
		check(fmt.Sprintf("T2.1: canonical (D, W, C) != (D, C, W)"),
			canonical != types.CalcRequestsHash([][]byte{dep, cons, wd}))
	}

	// ── T2.2 (priority): empty-list inclusion bug ──────────
	fmt.Println("\n[T2.2 priority] type-byte-only entries are SKIPPED (not hashed)")
	{
		dep := makeRequest(0x00, 192)

		// Two equivalent inputs:
		// (a) only deposit (no withdrawal/consolidation entries at all)
		// (b) deposit + type-byte-only withdrawal + type-byte-only consolidation
		// Both should produce the same hash per the skip rule.
		hashA := types.CalcRequestsHash([][]byte{dep})
		hashB := types.CalcRequestsHash([][]byte{
			dep,
			makeEmpty(0x01),
			makeEmpty(0x02),
		})
		check(fmt.Sprintf("T2.2 (priority): hash with 0-only-empty entries = hash with no entries (skip rule)"),
			hashA == hashB)
		// Cross-check: hash with [0x01] (type-byte only) by itself = empty-requests hash.
		hashC := types.CalcRequestsHash([][]byte{makeEmpty(0x01)})
		check(fmt.Sprintf("T2.2: [type-byte-only-0x01] alone produces EmptyRequestsHash"),
			hashC == types.EmptyRequestsHash)
		// And: a buggy implementation that DIDN'T skip would produce a
		// different hash here (since sha256(0x01) != sha256(empty)).
		buggyInner := sha256.Sum256([]byte{0x01})
		buggyOuter := sha256.Sum256(buggyInner[:])
		check(fmt.Sprintf("T2.2: would-be-buggy hash sha256(sha256(0x01)) != EmptyRequestsHash"),
			!bytes.Equal(buggyOuter[:], types.EmptyRequestsHash[:]))
	}

	// ── N1.2: block with only deposits (multiple) ──────────
	fmt.Println("\n[N1.2] block with only deposits (2 entries)")
	{
		dep1 := makeRequest(0x00, 192)
		dep2 := makeRequest(0x00, 192)
		dep2[10] = 0xab // perturb so the two deposits are distinct
		gotGeth := types.CalcRequestsHash([][]byte{dep1, dep2})
		gotCanon := canonicalRequestsHash([][]byte{dep1, dep2})
		check(fmt.Sprintf("N1.2: geth == canonical (2 deposits)"),
			gotGeth == gotCanon)
	}

	// ── Boundary: stress with 100 mixed requests ───────────
	fmt.Println("\n[boundary] 100 mixed requests (random types and lengths) match canonical")
	{
		mismatches := 0
		for trial := 0; trial < 10; trial++ {
			N := 5 + trial // 5..14 requests per trial
			items := make([][]byte, N)
			for i := 0; i < N; i++ {
				typeByte := byte(i % 3)
				var dataLen int
				switch typeByte {
				case 0x00:
					dataLen = 192
				case 0x01:
					dataLen = 76
				default:
					dataLen = 116
				}
				// 1/4 of the items are type-byte-only (should be skipped).
				if (i*7+trial)%4 == 0 {
					items[i] = makeEmpty(typeByte)
				} else {
					items[i] = makeRequest(typeByte, dataLen)
				}
			}
			gotGeth := types.CalcRequestsHash(items)
			gotCanon := canonicalRequestsHash(items)
			if gotGeth != gotCanon {
				mismatches++
				fmt.Printf("  FAIL  trial=%d N=%d: geth=%x canon=%x\n",
					trial, N, gotGeth, gotCanon)
			}
		}
		if mismatches == 0 {
			fmt.Printf("  PASS  10/10 random trials match canonical\n")
			checks++
		} else {
			failures++
			checks++
		}
	}

	// ── Constant: EmptyRequestsHash ─────────────────────────
	fmt.Println("\n[constant] EmptyRequestsHash byte-for-byte")
	{
		want := common.HexToHash("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
		check(fmt.Sprintf("types.EmptyRequestsHash = 0xe3b0…b855 (got %x)",
			types.EmptyRequestsHash),
			types.EmptyRequestsHash == want)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
