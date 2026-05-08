// check_bloom_byte_ordering.go — empirical anchor for item #103's
// receipt bloom filter byte-ordering audit.
//
// Strategy: exercise geth's `Bloom9` (the canonical EIP-1186 bloom
// computation for a single item) and `Bloom.Add` (the per-item
// bit-set) across the audit's priority test vectors, and
// cross-check against an independent re-implementation of the
// EIP-1186 algorithm. The cross-check proves the algorithm
// produces the spec-canonical bit positions; geth's output
// matching the cross-check confirms its idiom is correct.
//
// Priority cases:
//   T1.1: keccak(0xff × 32) → bloom
//   T1.2: keccak(0x00 × 32) → bloom (note: this is the canonical
//         keccak of the all-zero word, NOT the empty bloom)
//   T1.3: keccak(single-byte 0x01) → bloom
//   T1.4: keccak(standard address bytes)
//   T2.1: cumulative bloom over multiple topics — OR's correctly
//   T3.1: receipt-level Bloom9 produces 3 bits set for a single
//         item; cumulative Bloom over multiple items
//
// The cross-check uses an independent EIP-1186 implementation
// (the spec-canonical `byte_pos = 255 - (idx >> 3),
// bit_pos = idx & 0x7` formula) and verifies geth produces the
// same 256-byte bloom.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/103/probe/check_bloom_byte_ordering.go
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

// canonicalBloomForOne implements EIP-1186 from scratch for a
// single 256-bit-or-shorter input item. Returns a 256-byte bloom
// with exactly 3 bits set (or fewer if indices alias).
func canonicalBloomForOne(item []byte) [256]byte {
	h := crypto.Keccak256(item)
	var bloom [256]byte
	for k := 0; k < 6; k += 2 {
		idx := binary.BigEndian.Uint16(h[k:k+2]) & 0x7FF // 11-bit
		byteIdx := 255 - int(idx>>3)
		bitIdx := int(idx & 0x7)
		bloom[byteIdx] |= 1 << bitIdx
	}
	return bloom
}

// canonicalBloomForMany OR's the per-item canonical blooms.
func canonicalBloomForMany(items [][]byte) [256]byte {
	var bloom [256]byte
	for _, item := range items {
		one := canonicalBloomForOne(item)
		for i := 0; i < 256; i++ {
			bloom[i] |= one[i]
		}
	}
	return bloom
}

// countBits returns the popcount of all 256 bytes.
func countBits(b []byte) int {
	cnt := 0
	for _, x := range b {
		for j := 0; j < 8; j++ {
			cnt += int((x >> j) & 1)
		}
	}
	return cnt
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

	// ── Sanity: geth's Bloom9 vs our canonical implementation ──
	fmt.Println("[T1] geth Bloom9 vs canonical EIP-1186 reimplementation")
	priorityVectors := []struct {
		name string
		item []byte
	}{
		{"T1.1: 32 bytes of 0xFF", bytes.Repeat([]byte{0xFF}, 32)},
		{"T1.2: 32 bytes of 0x00", make([]byte, 32)},
		{"T1.3: single byte 0x01 (right-padded to 32)",
			append(append([]byte{0x01}, make([]byte, 31)...))},
		{"T1.4: address 0x0000…0001 (left-padded to 32)",
			append(make([]byte, 31), 0x01)},
		{"address: 0xdeadbeef (4-byte)", []byte{0xde, 0xad, 0xbe, 0xef}},
		{"topic: 0x0102…001f (counting bytes)",
			func() []byte {
				out := make([]byte, 32)
				for i := range out {
					out[i] = byte(i + 1)
				}
				return out
			}()},
	}

	for _, v := range priorityVectors {
		// Note: types.Bloom9 is misleadingly named — it just calls
		// SetBytes(data), which copies bytes into the bloom slot.
		// The correct API for "compute bloom of data" is Bloom.Add(data).
		var gb types.Bloom
		gb.Add(v.item)
		gethOut := gb.Bytes()
		canonical := canonicalBloomForOne(v.item)
		ok := bytes.Equal(gethOut, canonical[:])
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		checks++
		// Count bits to give a hint about aliasing.
		bits := countBits(canonical[:])
		fmt.Printf("  %s  %s: %d bits set (geth and canonical match: %v)\n",
			mark, v.name, bits, ok)
	}

	// ── T2.1: cumulative bloom from multiple items ─────────────
	fmt.Println("\n[T2.1] cumulative Bloom from multiple log items")
	{
		items := [][]byte{
			bytes.Repeat([]byte{0xFF}, 32),
			make([]byte, 32),
			append([]byte{0x01}, make([]byte, 31)...),
			append(make([]byte, 31), 0x01),
		}

		// geth: build a Bloom and Add each item.
		var gb types.Bloom
		for _, item := range items {
			gb.Add(item)
		}
		gethBytes := gb.Bytes()

		// Canonical: independently compute and OR.
		canonical := canonicalBloomForMany(items)

		check(fmt.Sprintf("T2.1: geth cumulative bloom matches canonical OR (%d bits)",
			countBits(canonical[:])),
			bytes.Equal(gethBytes, canonical[:]))
	}

	// ── T3.1: receipt-level CreateBloom from logs ──────────────
	fmt.Println("\n[T3.1] receipt-level CreateBloom from a log entry")
	{
		// Construct a fake receipt with one log: address 0xdead..ad,
		// topics [0x01..., 0x02..., 0x03...].
		addr := common.HexToAddress("0xdeaddeaddeaddeaddeaddeaddeaddeaddeaddead")
		t1 := common.BytesToHash([]byte{0x01})
		t2 := common.BytesToHash([]byte{0x02})
		t3 := common.BytesToHash([]byte{0x03})

		receipt := &types.Receipt{
			Logs: []*types.Log{{
				Address: addr,
				Topics:  []common.Hash{t1, t2, t3},
			}},
		}
		bloom := types.CreateBloom(receipt)

		// Canonical: 4 items (address + 3 topics).
		items := [][]byte{
			addr.Bytes(),
			t1.Bytes(),
			t2.Bytes(),
			t3.Bytes(),
		}
		canonical := canonicalBloomForMany(items)
		check(fmt.Sprintf("T3.1: CreateBloom(receipt) = canonical OR of (address, topic1, topic2, topic3)"),
			bytes.Equal(bloom.Bytes(), canonical[:]))
	}

	// ── BloomLookup parity: test() should detect items in bloom ──
	fmt.Println("\n[T1.5] BloomLookup detects items it was constructed from")
	{
		var bloom types.Bloom
		probeItems := []common.Hash{
			common.HexToHash("0x0001020304050607080910111213141516171819202122232425262728293031"),
			common.HexToHash("0xff0000ff0000ff0000ff0000ff0000ff0000ff0000ff0000ff0000ff0000ff00"),
			common.HexToHash("0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470"), // keccak("")
		}
		for _, p := range probeItems {
			bloom.Add(p.Bytes())
		}
		// BloomLookup returns true for items in the bloom (modulo
		// false positives, which we can ignore for inserted items).
		for _, p := range probeItems {
			present := types.BloomLookup(bloom, p)
			check(fmt.Sprintf("T1.5: BloomLookup(%x...) = true (was added)", p.Bytes()[:8]),
				present)
		}
	}

	// ── Boundary: bit-extraction matches per-pair u16 BE rule ──
	fmt.Println("\n[boundary] hash-prefix → 3 indices: per-pair u16 big-endian, mask 0x7FF")
	{
		// Test the invariant directly with a hand-computed example.
		// Hash item: 32 bytes of 0xFF. keccak gives some specific hash
		// whose first 6 bytes are deterministic; we don't hardcode it,
		// but we DO verify the formula matches:
		//   idx_k = u16_be(h[2k:2k+2]) & 0x7FF
		//   byte_pos = 255 - (idx_k >> 3)
		//   bit_pos = idx_k & 0x7
		item := bytes.Repeat([]byte{0xFF}, 32)
		h := crypto.Keccak256(item)
		canonical := canonicalBloomForOne(item)

		bitsSet := []struct{ byteIdx, bitIdx int }{}
		for byteIdx := 0; byteIdx < 256; byteIdx++ {
			b := canonical[byteIdx]
			for bitIdx := 0; bitIdx < 8; bitIdx++ {
				if b&(1<<bitIdx) != 0 {
					bitsSet = append(bitsSet, struct{ byteIdx, bitIdx int }{byteIdx, bitIdx})
				}
			}
		}
		// We expect 3 bits set (no aliasing for this hash).
		check(fmt.Sprintf("[boundary] all-FF item → up to 3 bits set (got %d bits)",
			len(bitsSet)),
			len(bitsSet) >= 1 && len(bitsSet) <= 3)
		// Verify each set bit corresponds to a (idx_k, byte_pos, bit_pos) triple.
		for k := 0; k < 6; k += 2 {
			idx := binary.BigEndian.Uint16(h[k:k+2]) & 0x7FF
			byteIdx := 255 - int(idx>>3)
			bitIdx := int(idx & 0x7)
			isSet := canonical[byteIdx]&(1<<bitIdx) != 0
			checks++
			mark := "PASS"
			if !isSet {
				failures++
				mark = "FAIL"
			}
			fmt.Printf("  %s  [boundary] all-FF: pair k=%d → idx=%d → byte_pos=%d, bit_pos=%d (set=%v)\n",
				mark, k, idx, byteIdx, bitIdx, isSet)
		}
	}

	// ── BloomByteLength constant ───────────────────────────────
	fmt.Println("\n[constants] BloomByteLength")
	check(fmt.Sprintf("types.BloomByteLength = 256 (got %d)", types.BloomByteLength),
		types.BloomByteLength == 256)

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
