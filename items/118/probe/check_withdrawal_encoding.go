// check_withdrawal_encoding.go — empirical anchor for item
// #118's EIP-4895 withdrawal RLP canonical encoding audit.
//
// Strategy: drive geth's auto-generated `Withdrawal.EncodeRLP`
// and `Withdrawals.EncodeIndex` directly against constructed
// withdrawals spanning all canonicalization boundaries:
//
//   * Field order [index, validator_index, address, amount]
//   * Amount as raw u64 (Gwei convention; no Wei conversion
//     at encoding time)
//   * Address as full 20-byte string (T2.1 leading-zero probe)
//   * Empty-amount → 0x80; max-amount → 0x88 || 8 bytes
//   * Hand-computed minimum-size withdrawal (zero amount, zero
//     index, zero validator, address 0x000…001)
//   * Withdrawals trie root via `DeriveSha`; cross-check
//     against an independent canonical re-implementation
//   * `params.GWei = 1_000_000_000` constant verification
//   * Empty-list withdrawalsRoot = empty-trie-root
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/118/probe/check_withdrawal_encoding.go
package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
)

// canonWithdrawalBytes re-implements the spec form of a
// withdrawal's RLP encoding from scratch.
func canonWithdrawalBytes(w *types.Withdrawal) []byte {
	inner := struct {
		Index     uint64
		Validator uint64
		Address   common.Address
		Amount    uint64
	}{
		Index:     w.Index,
		Validator: w.Validator,
		Address:   w.Address,
		Amount:    w.Amount,
	}
	out, err := rlp.EncodeToBytes(inner)
	if err != nil {
		panic(err)
	}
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

	// ── precondition: params.GWei = 1e9 ────────────
	fmt.Println("[precondition] params.GWei = 1_000_000_000")
	check(fmt.Sprintf("params.GWei = %d", params.GWei),
		params.GWei == 1_000_000_000)

	addr := common.HexToAddress("0xa0b1c2d3e4f50001020304050607080910111213")

	// ── H1, H3, H6: byte-equality vs canonical re-impl ──
	fmt.Println("\n[H1, H3, H6] EncodeIndex bytes match canonical re-impl across amount range")
	{
		amounts := []uint64{0, 1, 32, 1_000_000_000, 1<<32 - 1, 1<<63, 1<<64 - 1}
		for _, amt := range amounts {
			w := &types.Withdrawal{Index: 100, Validator: 200, Address: addr, Amount: amt}
			ws := types.Withdrawals{w}
			var buf bytes.Buffer
			ws.EncodeIndex(0, &buf)
			got := buf.Bytes()
			want := canonWithdrawalBytes(w)
			check(fmt.Sprintf("amount=%d: %d wire bytes match canonical re-impl", amt, len(got)),
				bytes.Equal(got, want))
		}
	}

	// ── T1.2: hand-computed minimum-size withdrawal ──
	fmt.Println("\n[T1.2] hand-computed minimum-size withdrawal: index=0, val=0, addr, amount=0")
	{
		// All u64 zeros encode as 0x80 (RLP empty-bytes).
		// addr is 20 bytes → 0x94 || addr.
		// Layout: list-prefix(1) + 0x80 + 0x80 + 0x94 + 20 + 0x80 = 1 + 1 + 1 + 21 + 1 = 25
		// Wait: list-prefix is 0xc0 + 23 = 0xd7 (1 byte). Inner payload =
		//   0x80 (index) + 0x80 (validator) + 0x94 + 20 bytes (address) + 0x80 (amount) = 24 bytes.
		// Total wire = 1 (list-prefix) + 24 = 25.
		w := &types.Withdrawal{Index: 0, Validator: 0, Address: addr, Amount: 0}
		var buf bytes.Buffer
		types.Withdrawals{w}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		expected := bytes.Buffer{}
		expected.WriteByte(0xd8) // list prefix for 24-byte payload
		expected.WriteByte(0x80) // index = 0
		expected.WriteByte(0x80) // validator = 0
		expected.WriteByte(0x94) // 20-byte string prefix
		expected.Write(addr[:])
		expected.WriteByte(0x80) // amount = 0
		check(fmt.Sprintf("min-withdrawal wire = %d bytes (got %d): expected %x; got %x",
			expected.Len(), len(got), expected.Bytes(), got),
			bytes.Equal(got, expected.Bytes()))
	}

	// ── T2.1 priority: address with leading zeros ──
	fmt.Println("\n[T2.1 priority] address 0x00…01 emitted as 0x94 || 19 zeros || 0x01")
	{
		addrLow := common.HexToAddress("0x0000000000000000000000000000000000000001")
		w := &types.Withdrawal{Index: 1, Validator: 2, Address: addrLow, Amount: 1}
		var buf bytes.Buffer
		types.Withdrawals{w}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// Search for the address bytes: should appear as
		// 0x94 || 19 zeros || 0x01.
		want := append([]byte{0x94}, addrLow[:]...)
		// The address bytes appear at offset 3 (after list-prefix
		// + index + validator → all 1-byte fields).
		// Layout: 0xd8 0x01 0x02 [addr] 0x01 = 25 bytes.
		check(fmt.Sprintf("wire encoding length = 25 (got %d)", len(got)),
			len(got) == 25)
		check(fmt.Sprintf("bytes 3..23 = 0x94 + addrLow (got %x)", got[3:24]),
			bytes.Equal(got[3:24], want))
	}

	// ── T2.2 priority: amount = 0 → 0x80 ──────────
	fmt.Println("\n[T2.2 priority] amount=0 encoded as 0x80 (RLP-empty)")
	{
		w := &types.Withdrawal{Index: 1, Validator: 2, Address: addr, Amount: 0}
		var buf bytes.Buffer
		types.Withdrawals{w}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// Last byte = 0x80 (amount = 0).
		check(fmt.Sprintf("last byte = 0x80 for amount=0 (got 0x%02x)", got[len(got)-1]),
			got[len(got)-1] == 0x80)
	}

	// ── T2.3: amount = 1 → 0x01 ────────────────
	fmt.Println("\n[T2.3] amount=1 encoded as 0x01")
	{
		w := &types.Withdrawal{Index: 1, Validator: 2, Address: addr, Amount: 1}
		var buf bytes.Buffer
		types.Withdrawals{w}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		check(fmt.Sprintf("last byte = 0x01 for amount=1 (got 0x%02x)", got[len(got)-1]),
			got[len(got)-1] == 0x01)
	}

	// ── T2.4: amount = u64::MAX ────────────────
	fmt.Println("\n[T2.4] amount=u64::MAX encoded as 0x88 || 8 bytes")
	{
		max := uint64(1<<64 - 1)
		w := &types.Withdrawal{Index: 1, Validator: 2, Address: addr, Amount: max}
		var buf bytes.Buffer
		types.Withdrawals{w}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// Last 9 bytes should be 0x88 || 0xff*8.
		want := append([]byte{0x88}, []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}...)
		check(fmt.Sprintf("last 9 bytes = 0x88 + 8*0xff (got %x)", got[len(got)-9:]),
			bytes.Equal(got[len(got)-9:], want))
	}

	// ── T2.5: large CL-side index ──────────────
	fmt.Println("\n[T2.5] Withdrawal.Index = 2^63-1 encoded as 0x88 || 8 bytes")
	{
		// 2^63-1 = 0x7fffffffffffffff. RLP scalar: 0x88 ||
		// 0x7f ff ff ff ff ff ff ff.
		w := &types.Withdrawal{Index: 1<<63 - 1, Validator: 2, Address: addr, Amount: 1}
		var buf bytes.Buffer
		types.Withdrawals{w}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// First field after list prefix is index. List prefix is
		// some 1-byte short list value (computed). Index field
		// starts at byte 1.
		check(fmt.Sprintf("index field at offset 1 = 0x88 (got 0x%02x)", got[1]),
			got[1] == 0x88)
		want := []byte{0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
		check(fmt.Sprintf("bytes 2..9 = index value (got %x)", got[2:10]),
			bytes.Equal(got[2:10], want))
	}

	// ── H2: amount commented as Gwei (not Wei conversion at encode) ──
	fmt.Println("\n[H2] amount field is raw u64 — no Wei conversion at encoding time")
	{
		// Verify the encoding of amount=1 (Gwei) is 0x01,
		// not 1e9-encoded-as-Wei.
		w := &types.Withdrawal{Amount: 1, Address: addr}
		raw := canonWithdrawalBytes(w)
		// The amount field appears at the end. For amount=1 it's
		// the literal byte 0x01.
		check(fmt.Sprintf("encoding ends with 0x01 (no x10^9 conversion at encode); raw=%x", raw),
			raw[len(raw)-1] == 0x01)
		// Confirm 1e9 (Wei value of 1 Gwei) would be encoded as
		// 0x84 + 4 bytes; this is NOT what the encoder produces.
		raw1e9, _ := rlp.EncodeToBytes(uint64(1_000_000_000))
		check(fmt.Sprintf("1_000_000_000 as u64 RLP = 0x84 + 4 bytes (got %x)", raw1e9),
			len(raw1e9) == 5 && raw1e9[0] == 0x84)
		// And the witnesses differ.
		check("amount=1 encoding differs from 1e9 encoding (no implicit Wei conversion)",
			!bytes.Equal(raw[len(raw)-5:], raw1e9))
	}

	// ── T1.1: 16-withdrawal block trie root ────
	fmt.Println("\n[T1.1] withdrawalsRoot for 16-withdrawal block via DeriveSha")
	{
		ws := make(types.Withdrawals, 16)
		for i := range ws {
			ws[i] = &types.Withdrawal{
				Index:     uint64(1000 + i),
				Validator: uint64(i + 1),
				Address:   common.BigToAddress(common.Big1.Add(common.Big1, common.Big1)),
				Amount:    uint64(32 * 1_000_000_000), // 32 ETH in Gwei
			}
		}
		hasher := trie.NewStackTrie(nil)
		root := types.DeriveSha(ws, hasher)
		// Cross-check via independent stack trie populated with
		// canonReceiptBytes.
		hasher2 := trie.NewStackTrie(nil)
		var indexBuf []byte
		insertAt := func(idx int) {
			indexBuf = rlp.AppendUint64(indexBuf[:0], uint64(idx))
			hasher2.Update(indexBuf, canonWithdrawalBytes(ws[idx]))
		}
		// DeriveSha order: 1..0x7f, then 0, then 0x80..
		for i := 1; i < len(ws) && i <= 0x7f; i++ {
			insertAt(i)
		}
		insertAt(0)
		root2 := hasher2.Hash()
		check(fmt.Sprintf("withdrawalsRoot = %s; canonical = %s; equal", root.Hex(), root2.Hex()),
			root == root2)
	}

	// ── T1.3: empty withdrawals → empty trie root ──
	fmt.Println("\n[T1.3] zero-withdrawals block → empty-trie-root")
	{
		hasher := trie.NewStackTrie(nil)
		root := types.DeriveSha(types.Withdrawals{}, hasher)
		// Empty trie root = keccak256(rlp(""))
		// = 0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421.
		emptyRoot := common.HexToHash("0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421")
		check(fmt.Sprintf("empty-list withdrawalsRoot = %s (well-known empty trie root)", root.Hex()),
			root == emptyRoot)
		check(fmt.Sprintf("matches types.EmptyRootHash (= %s)", types.EmptyRootHash.Hex()),
			root == types.EmptyRootHash)
	}

	// ── round-trip: encode → decode ────────────
	fmt.Println("\n[round-trip] encoded withdrawal RLP-decodes back to original")
	{
		original := &types.Withdrawal{
			Index:     0xdeadbeef,
			Validator: 0xfeed,
			Address:   addr,
			Amount:    32_000_000_000, // 32 ETH in Gwei
		}
		raw := canonWithdrawalBytes(original)
		var decoded types.Withdrawal
		err := rlp.DecodeBytes(raw, &decoded)
		check(fmt.Sprintf("decode succeeds (got: %v)", err), err == nil)
		check(fmt.Sprintf("decoded.Index = 0x%x", decoded.Index),
			decoded.Index == original.Index)
		check(fmt.Sprintf("decoded.Validator = 0x%x", decoded.Validator),
			decoded.Validator == original.Validator)
		check(fmt.Sprintf("decoded.Address = %s", decoded.Address.Hex()),
			decoded.Address == original.Address)
		check(fmt.Sprintf("decoded.Amount = %d", decoded.Amount),
			decoded.Amount == original.Amount)
	}

	// ── Field count verification ────────────────
	fmt.Println("\n[field count] canonical withdrawal RLP decodes as 4-field list")
	{
		w := &types.Withdrawal{Index: 1, Validator: 2, Address: addr, Amount: 3}
		raw := canonWithdrawalBytes(w)
		var fields []rlp.RawValue
		err := rlp.DecodeBytes(raw, &fields)
		check(fmt.Sprintf("decoded as %d-field list (expected 4, err=%v)", len(fields), err),
			err == nil && len(fields) == 4)
	}

	// ── H4 cross-check: Wei conversion at application ──
	fmt.Println("\n[H4] Gwei→Wei conversion: 1 Gwei × params.GWei = 10^9 Wei")
	{
		// Symbolic check: amount × params.GWei = correct Wei.
		amount := uint64(32) // 32 Gwei
		wei := uint64(amount) * params.GWei
		check(fmt.Sprintf("32 Gwei × params.GWei = %d Wei (= 32×10^9 = 32_000_000_000)", wei),
			wei == 32_000_000_000)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
