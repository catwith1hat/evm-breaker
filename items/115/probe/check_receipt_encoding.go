// check_receipt_encoding.go — empirical anchor for item
// #115's typed-receipt RLP encoding audit.
//
// Strategy: drive geth's `Receipts.EncodeIndex` directly
// against constructed receipts of all 5 receipt types
// (legacy, 0x01..0x04). For each:
//
//   * Verify the wire bytes match the spec form:
//     typed:  type_byte || RLP([status, cumGas, bloom, logs])
//     legacy: RLP([status, cumGas, bloom, logs])
//   * Re-encode independently via canonical RLP and assert
//     byte-for-byte equality with EncodeIndex output.
//   * Verify status encoding: 0x01 success, RLP-empty (0x80)
//     failure.
//   * Verify trie-leaf bytes for the canonical
//     "minimum-size set-code success receipt".
//   * Drive `DeriveSha(receipts, ...)` for a synthetic block
//     of 5 mixed receipts; cross-check the trie root against
//     a hand-computed canonical re-implementation.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/115/probe/check_receipt_encoding.go
package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
)

// canonReceiptBytes re-implements the spec-mandated leaf
// encoding from scratch, independent of geth's
// `Receipts.EncodeIndex`. Used as ground truth.
func canonReceiptBytes(r *types.Receipt) []byte {
	// Status field: 0x01 byte for success, RLP-empty bytes
	// for failure (i.e., the byte slice []byte{}).
	var status []byte
	if r.Status == types.ReceiptStatusSuccessful {
		status = []byte{0x01}
	} else {
		status = []byte{}
	}
	// receiptRLP-equivalent inner struct.
	inner := struct {
		PostStateOrStatus []byte
		CumulativeGasUsed uint64
		Bloom             types.Bloom
		Logs              []*types.Log
	}{
		PostStateOrStatus: status,
		CumulativeGasUsed: r.CumulativeGasUsed,
		Bloom:             r.Bloom,
		Logs:              r.Logs,
	}
	encoded, err := rlp.EncodeToBytes(inner)
	if err != nil {
		panic(err)
	}
	if r.Type == types.LegacyTxType {
		return encoded
	}
	// Typed: prepend type byte.
	return append([]byte{r.Type}, encoded...)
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

	addr1 := common.HexToAddress("0x0000000000000000000000000000000000000a01")
	topic1 := common.HexToHash("0x" + "11"+"00000000000000000000000000000000000000000000000000000000000000"[:62])

	mkLog := func() *types.Log {
		return &types.Log{
			Address: addr1,
			Topics:  []common.Hash{topic1},
			Data:    []byte{0xde, 0xad, 0xbe, 0xef},
		}
	}

	mkReceipt := func(typ uint8, status uint64, cumGas uint64, withLogs bool) *types.Receipt {
		var logs []*types.Log
		if withLogs {
			logs = []*types.Log{mkLog()}
		}
		r := &types.Receipt{
			Type:              typ,
			Status:            status,
			CumulativeGasUsed: cumGas,
			Logs:              logs,
		}
		// Compute the bloom from the logs (mirrors what
		// production block-processing does).
		r.Bloom = types.CreateBloom(r)
		return r
	}

	// ── H1, H4: byte-equality vs canonical re-impl ──
	fmt.Println("[H1, H4] EncodeIndex bytes match canonical re-impl across types and status")
	for _, typ := range []uint8{types.LegacyTxType, types.AccessListTxType,
		types.DynamicFeeTxType, types.BlobTxType, types.SetCodeTxType} {
		for _, status := range []uint64{1, 0} {
			r := mkReceipt(typ, status, 100_000, true)
			rs := types.Receipts{r}
			var buf bytes.Buffer
			rs.EncodeIndex(0, &buf)
			got := buf.Bytes()
			want := canonReceiptBytes(r)
			label := "success"
			if status == 0 {
				label = "failure"
			}
			check(fmt.Sprintf("type=0x%02x status=%s: %d bytes match canonical re-impl",
				typ, label, len(got)),
				bytes.Equal(got, want))
		}
	}

	// ── H2: type byte for set-code at offset 0 ────
	fmt.Println("\n[H2] type byte for set-code (0x04) at offset 0")
	{
		r := mkReceipt(types.SetCodeTxType, 1, 21000, false)
		rs := types.Receipts{r}
		var buf bytes.Buffer
		rs.EncodeIndex(0, &buf)
		got := buf.Bytes()
		check("first byte = 0x04 (SetCodeTxType)",
			len(got) > 0 && got[0] == 0x04)
		// Type-1, type-2, type-3 likewise.
		for _, typ := range []uint8{0x01, 0x02, 0x03} {
			r := mkReceipt(typ, 1, 21000, false)
			rs := types.Receipts{r}
			buf.Reset()
			rs.EncodeIndex(0, &buf)
			got := buf.Bytes()
			check(fmt.Sprintf("first byte for type 0x%02x = 0x%02x", typ, typ),
				len(got) > 0 && got[0] == typ)
		}
		// Legacy: NO type byte. First byte is RLP list prefix.
		r2 := mkReceipt(types.LegacyTxType, 1, 21000, false)
		rs2 := types.Receipts{r2}
		buf.Reset()
		rs2.EncodeIndex(0, &buf)
		got2 := buf.Bytes()
		check(fmt.Sprintf("legacy first byte = RLP list prefix (>= 0xc0; got 0x%02x)", got2[0]),
			got2[0] >= 0xc0)
	}

	// ── H3: field order (status, cumGas, bloom, logs) ──
	fmt.Println("\n[H3] field order: status, cumulativeGasUsed, bloom, logs")
	{
		// Inspect the canonical bytes for type-4 with empty logs
		// and known cumGas. Decode the RLP list payload and
		// check fields.
		r := mkReceipt(types.SetCodeTxType, 1, 0xdead, false)
		rs := types.Receipts{r}
		var buf bytes.Buffer
		rs.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// Skip the type byte at offset 0; decode RLP list.
		var inner struct {
			PostStateOrStatus []byte
			CumulativeGasUsed uint64
			Bloom             types.Bloom
			Logs              []*types.Log
		}
		err := rlp.DecodeBytes(got[1:], &inner)
		check(fmt.Sprintf("RLP-decode succeeds (got: %v)", err), err == nil)
		check(fmt.Sprintf("field 0 = status (got %v)", inner.PostStateOrStatus),
			bytes.Equal(inner.PostStateOrStatus, []byte{0x01}))
		check(fmt.Sprintf("field 1 = cumGas = 0xdead (got %d)", inner.CumulativeGasUsed),
			inner.CumulativeGasUsed == 0xdead)
		check("field 2 = bloom (zero bloom for empty-log receipt)",
			inner.Bloom == types.Bloom{})
		check("field 3 = logs (empty list)",
			len(inner.Logs) == 0)
	}

	// ── H5: status encoding 0x01 / RLP-empty ────
	fmt.Println("\n[H5] status encoding: 0x01 success / RLP-empty (0x80) failure")
	{
		// Success: status field = 0x01 (single byte).
		rOK := mkReceipt(types.SetCodeTxType, 1, 100, false)
		var buf bytes.Buffer
		types.Receipts{rOK}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// After type byte and RLP-list-prefix, the first byte of
		// the list payload is the status. For our receipt with
		// status=success, this byte is 0x01 (a one-byte RLP
		// integer).
		// We can decode and inspect.
		var inner struct {
			Status []byte
			Cum    uint64
			Bloom  types.Bloom
			Logs   []*types.Log
		}
		_ = rlp.DecodeBytes(got[1:], &inner)
		check("success: status field = []byte{0x01}",
			bytes.Equal(inner.Status, []byte{0x01}))

		// Failure: status field = []byte{} (which encodes as
		// RLP 0x80).
		rFail := mkReceipt(types.SetCodeTxType, 0, 100, false)
		buf.Reset()
		types.Receipts{rFail}.EncodeIndex(0, &buf)
		got = buf.Bytes()
		_ = rlp.DecodeBytes(got[1:], &inner)
		check("failure: status field = []byte{} (RLP-empty)",
			len(inner.Status) == 0)
		// Sanity: the raw RLP byte for empty bytes is 0x80.
		emptyRLP, _ := rlp.EncodeToBytes([]byte{})
		check("RLP encoding of []byte{} = [0x80]",
			bytes.Equal(emptyRLP, []byte{0x80}))
	}

	// ── T2.1 priority: minimum-size type-4 success receipt ──
	fmt.Println("\n[T2.1 priority] canonical minimum-size type-4 success receipt bytes")
	{
		r := mkReceipt(types.SetCodeTxType, 1, 0, false)
		var buf bytes.Buffer
		types.Receipts{r}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// Build expected by hand:
		//   0x04  (type byte)
		//   RLP(list of [
		//     0x01,       (status)
		//     0x80,       (cumGas = 0 → RLP empty)
		//     bloom (256 zero bytes → RLP-byte-string b8 40 ...wait, 256 bytes → b9 01 00 || 256-byte payload
		//     0xc0,       (empty logs list)
		//   ])
		// Bloom is 256 bytes of zeros: RLP encodes as
		// `b9 01 00 || 256 zero bytes` (length prefix b9 +
		// big-endian 0x0100 = 256).
		// List inner: 1 + 1 + 259 + 1 = 262 bytes payload.
		// List prefix: f9 01 06.
		expectedInner := bytes.Buffer{}
		expectedInner.WriteByte(0x01)                    // status = 1
		expectedInner.WriteByte(0x80)                    // cumGas = 0
		expectedInner.WriteByte(0xb9)                    // long-string prefix
		expectedInner.WriteByte(0x01)
		expectedInner.WriteByte(0x00) // length 256
		expectedInner.Write(make([]byte, 256))           // bloom
		expectedInner.WriteByte(0xc0)                    // empty logs list
		// Wrap in RLP list (262-byte payload).
		expected := bytes.Buffer{}
		expected.WriteByte(0x04) // type byte
		expected.WriteByte(0xf9) // long-list prefix
		expected.WriteByte(0x01)
		expected.WriteByte(0x06) // length 0x0106 = 262
		expected.Write(expectedInner.Bytes())
		check(fmt.Sprintf("canonical minimum type-4 success receipt: %d bytes match expected %d bytes",
			len(got), expected.Len()),
			bytes.Equal(got, expected.Bytes()))
	}

	// ── T1.1: receipts root for mixed-type block ────
	fmt.Println("\n[T1.1] DeriveSha receipts root for mixed-type block")
	{
		// Block of 5 receipts: legacy + 4 typed (each type).
		receipts := types.Receipts{
			mkReceipt(types.LegacyTxType, 1, 21_000, true),
			mkReceipt(types.AccessListTxType, 1, 50_000, false),
			mkReceipt(types.DynamicFeeTxType, 0, 80_000, true),  // failed
			mkReceipt(types.BlobTxType, 1, 105_000, false),
			mkReceipt(types.SetCodeTxType, 1, 167_000, true),
		}
		hasher := trie.NewStackTrie(nil)
		root := types.DeriveSha(receipts, hasher)
		// Cross-check via canonReceiptBytes + a fresh stack trie.
		hasher2 := trie.NewStackTrie(nil)
		var indexBuf []byte
		// Match DeriveSha's insertion order (1..0x7f, 0, 0x80..).
		insertAt := func(idx int) {
			indexBuf = rlp.AppendUint64(indexBuf[:0], uint64(idx))
			canon := canonReceiptBytes(receipts[idx])
			hasher2.Update(indexBuf, canon)
		}
		for i := 1; i < len(receipts) && i <= 0x7f; i++ {
			insertAt(i)
		}
		if len(receipts) > 0 {
			insertAt(0)
		}
		root2 := hasher2.Hash()
		check(fmt.Sprintf("DeriveSha root = %s; canon root = %s; equal", root.Hex(), root2.Hex()),
			root == root2)
	}

	// ── T2.5 priority: failed type-4 receipt ──
	fmt.Println("\n[T2.5 priority] failed type-4 receipt has status = RLP-empty bytes")
	{
		r := mkReceipt(types.SetCodeTxType, 0, 50_000, false)
		var buf bytes.Buffer
		types.Receipts{r}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// First byte after type prefix (and after list-prefix
		// bytes) should be 0x80 (RLP empty bytes for status).
		// Decode to check.
		var inner struct {
			Status []byte
			Cum    uint64
			Bloom  types.Bloom
			Logs   []*types.Log
		}
		err := rlp.DecodeBytes(got[1:], &inner)
		check(fmt.Sprintf("RLP-decode succeeds (got: %v)", err), err == nil)
		check("status field is []byte{} (RLP empty, encoded as 0x80)",
			len(inner.Status) == 0)
		// And the cumGas comes through.
		check(fmt.Sprintf("cumGas = 50_000 (got %d)", inner.Cum),
			inner.Cum == 50_000)
	}

	// ── T3.3: single type-4 receipt block, trie key = 0x80 ──
	fmt.Println("\n[T3.3] single type-4 receipt: trie key for index 0 = 0x80 (RLP of 0)")
	{
		r := mkReceipt(types.SetCodeTxType, 1, 100, false)
		// Verify rlp.AppendUint64 of 0 yields 0x80.
		var indexBuf []byte
		indexBuf = rlp.AppendUint64(indexBuf[:0], 0)
		check(fmt.Sprintf("rlp(0) = [0x80] (got %x)", indexBuf),
			bytes.Equal(indexBuf, []byte{0x80}))
		// Index 1: rlp(1) = 0x01.
		indexBuf = rlp.AppendUint64(indexBuf[:0], 1)
		check(fmt.Sprintf("rlp(1) = [0x01] (got %x)", indexBuf),
			bytes.Equal(indexBuf, []byte{0x01}))
		// Index 0x7f: rlp(127) = 0x7f.
		indexBuf = rlp.AppendUint64(indexBuf[:0], 127)
		check(fmt.Sprintf("rlp(127) = [0x7f] (got %x)", indexBuf),
			bytes.Equal(indexBuf, []byte{0x7f}))
		// Index 128: rlp(128) = 0x81 0x80.
		indexBuf = rlp.AppendUint64(indexBuf[:0], 128)
		check(fmt.Sprintf("rlp(128) = [0x81 0x80] (got %x)", indexBuf),
			bytes.Equal(indexBuf, []byte{0x81, 0x80}))
		// Compute single-receipt root.
		hasher := trie.NewStackTrie(nil)
		root := types.DeriveSha(types.Receipts{r}, hasher)
		check(fmt.Sprintf("single-receipt block root computed (= %s)", root.Hex()),
			root != common.Hash{})
	}

	// ── T2.3: bloom is exactly 256 bytes ─────
	fmt.Println("\n[T2.3] bloom is exactly 256 bytes; RLP prefix b9 01 00 || 256 bytes")
	{
		var b types.Bloom
		check(fmt.Sprintf("len(types.Bloom) = 256 (got %d)", len(b)), len(b) == 256)
		// RLP encoding of 256-byte string: b9 01 00 || ...
		encoded, _ := rlp.EncodeToBytes(b)
		check(fmt.Sprintf("RLP(zero bloom) starts with b9 01 00 (%d bytes total)", len(encoded)),
			len(encoded) == 259 && encoded[0] == 0xb9 && encoded[1] == 0x01 && encoded[2] == 0x00)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
