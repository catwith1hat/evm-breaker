// check_log_encoding.go — empirical anchor for item #116's
// log RLP canonical encoding audit
// (`RLP([address(20), topics[32 each], data])`).
//
// Strategy: drive geth's auto-generated `Log.EncodeRLP`
// (in `core/types/gen_log_rlp.go`) directly against
// crafted log entries spanning all canonicalization
// boundaries:
//
//   * LOG0..LOG4 with 0..4 topics
//   * Address with leading zeros (T2.1)
//   * Topic with leading zeros (T2.2)
//   * Empty data → 0x80, empty topics → 0xc0 (T2.3)
//   * Data with leading zeros → no trimming (T2.4)
//   * Long data > 55 bytes → long-string prefix (T2.5)
//   * Canonical minimum-size LOG0 hand-computed bytes
//   * Derived fields (BlockNumber, TxHash, …) excluded
//   * Round-trip: encoded bytes decode back to the original log
//
// Cross-checks the encoded bytes against an independent
// canonical re-implementation that mirrors the spec form.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/116/probe/check_log_encoding.go
package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
)

// canonLogBytes re-implements the spec-mandated log
// encoding from scratch using a dumb struct + rlp.Encode.
// Used as ground truth.
func canonLogBytes(l *types.Log) []byte {
	inner := struct {
		Address common.Address
		Topics  []common.Hash
		Data    []byte
	}{
		Address: l.Address,
		Topics:  l.Topics,
		Data:    l.Data,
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

	// ── precondition: 20-byte address, 32-byte topic ──
	fmt.Println("[precondition] Address is 20 bytes; Hash is 32 bytes")
	{
		var a common.Address
		var h common.Hash
		check(fmt.Sprintf("len(common.Address) = 20 (got %d)", len(a)), len(a) == 20)
		check(fmt.Sprintf("len(common.Hash) = 32 (got %d)", len(h)), len(h) == 32)
	}

	// ── H1, H2, H3, H4: byte-equality vs canonical re-impl ──
	fmt.Println("\n[H1-H4] Log.EncodeRLP bytes match canonical re-impl across LOG0..LOG4")
	{
		addr := common.HexToAddress("0xa0b1c2d3e4f50001020304050607080910111213")
		t1 := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
		t2 := common.HexToHash("0x2222222222222222222222222222222222222222222222222222222222222222")
		t3 := common.HexToHash("0x3333333333333333333333333333333333333333333333333333333333333333")
		t4 := common.HexToHash("0x4444444444444444444444444444444444444444444444444444444444444444")
		topicsList := [][]common.Hash{
			nil,
			{t1},
			{t1, t2},
			{t1, t2, t3},
			{t1, t2, t3, t4},
		}
		for _, dataLen := range []int{0, 1, 32, 100} {
			data := make([]byte, dataLen)
			for i := range data {
				data[i] = byte(i + 1)
			}
			for k, topics := range topicsList {
				log := &types.Log{Address: addr, Topics: topics, Data: data}
				got, err := rlp.EncodeToBytes(log)
				if err != nil {
					failures++
					fmt.Printf("  FAIL  LOG%d data=%d encode err: %v\n", k, dataLen, err)
					continue
				}
				want := canonLogBytes(log)
				check(fmt.Sprintf("LOG%d data=%d bytes (%d wire bytes) match canonical re-impl",
					k, dataLen, len(got)),
					bytes.Equal(got, want))
			}
		}
	}

	// ── T1.1 / T2.3: hand-computed minimum-size LOG0 ──
	fmt.Println("\n[T1.1, T2.3] hand-computed minimum-size LOG0: empty topics + empty data")
	{
		addr := common.HexToAddress("0xa0b1c2d3e4f50001020304050607080910111213")
		log := &types.Log{Address: addr, Topics: nil, Data: nil}
		got, _ := rlp.EncodeToBytes(log)
		// Spec form:
		//   list-payload bytes:
		//     0x94 + 20 bytes (address)         = 21
		//     0xc0                               = 1   (empty topics list)
		//     0x80                               = 1   (empty data)
		//   total payload                        = 23
		//   list prefix                          = 0xd7 (= 0xc0 + 23)
		// Total wire bytes                       = 24
		expected := bytes.Buffer{}
		expected.WriteByte(0xd7) // list prefix for 23-byte payload
		expected.WriteByte(0x94) // bytes-string prefix for 20 bytes
		expected.Write(addr[:])
		expected.WriteByte(0xc0) // empty topics list
		expected.WriteByte(0x80) // empty data
		check(fmt.Sprintf("LOG0 wire bytes = %d (expected 24): %x", len(got), got),
			bytes.Equal(got, expected.Bytes()))
	}

	// ── T2.1 priority: address with leading zeros ──
	fmt.Println("\n[T2.1 priority] address 0x00…01 emitted as 0x94 || 19 zeros || 0x01")
	{
		addr := common.HexToAddress("0x0000000000000000000000000000000000000001")
		log := &types.Log{Address: addr, Topics: nil, Data: nil}
		got, _ := rlp.EncodeToBytes(log)
		// Find the address bytes in the wire: after list prefix
		// + 0x94 prefix.
		check(fmt.Sprintf("wire encoding length = 24 (got %d)", len(got)),
			len(got) == 24)
		check(fmt.Sprintf("byte 1 = 0x94 (20-byte string prefix; got 0x%02x)", got[1]),
			got[1] == 0x94)
		// Bytes 2..21 should be 19 zeros + 0x01.
		expected := append(make([]byte, 19), 0x01)
		check(fmt.Sprintf("bytes 2..21 = 19 zeros + 0x01 (got %x)", got[2:22]),
			bytes.Equal(got[2:22], expected))
		// Critical: NOT integer-encoded.
		// Integer-encoded would be just 0x01 (1 byte), making the
		// total wire 5 bytes (list-prefix + 1 + topics + data).
		integerForm := []byte{0xc4, 0x01, 0xc0, 0x80} // hypothetical
		_ = integerForm
		check(fmt.Sprintf("encoding is NOT integer-form (24 bytes vs hypothetical 4)"),
			len(got) == 24 && len(got) != 4)
	}

	// ── T2.2 priority: topic with leading zeros ──
	fmt.Println("\n[T2.2 priority] topic 0x00…01 emitted as 0xa0 || 31 zeros || 0x01")
	{
		addr := common.HexToAddress("0x000000000000000000000000000000000000beef")
		topic := common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000001")
		log := &types.Log{Address: addr, Topics: []common.Hash{topic}, Data: nil}
		got, _ := rlp.EncodeToBytes(log)
		// Verify the topic appears as 0xa0 || 31 zeros || 0x01.
		// Search for the byte 0xa0 followed by 32 bytes ending with 0x01.
		// Parse: outer-list-prefix(2 bytes — payload 56 > 55 →
		// long-form 0xf8 0x38) + 0x94(1) + addr(20) +
		// topics-list-prefix(1) + 0xa0(1) + 32 bytes + 0x80(1).
		// Total: 2 + 21 + 1 + 33 + 1 = 58 bytes.
		check(fmt.Sprintf("wire encoding length = 58 (got %d)", len(got)),
			len(got) == 58)
		// Bytes 0..1 = outer list prefix `f8 38` (long-form, 56-byte payload).
		check(fmt.Sprintf("bytes 0..1 = f8 38 (outer long-list prefix; got %x)", got[0:2]),
			bytes.Equal(got[0:2], []byte{0xf8, 0x38}))
		// Layout (after outer prefix at bytes 0..1):
		//   byte 2: 0x94 (20-byte string prefix)
		//   bytes 3..22: 20-byte address
		//   byte 23: 0xe1 (topics list prefix for 33-byte payload)
		//   byte 24: 0xa0 (32-byte string prefix)
		//   bytes 25..56: 32-byte topic
		//   byte 57: 0x80 (empty data)
		check(fmt.Sprintf("byte 23 = 0xe1 (topics list prefix; got 0x%02x)", got[23]),
			got[23] == 0xe1)
		check(fmt.Sprintf("byte 24 = 0xa0 (32-byte string prefix; got 0x%02x)", got[24]),
			got[24] == 0xa0)
		want := append(make([]byte, 31), 0x01)
		check(fmt.Sprintf("bytes 25..56 = 31 zeros + 0x01 (got tail: %x)", got[25:57]),
			bytes.Equal(got[25:57], want))
		check(fmt.Sprintf("byte 57 = 0x80 (empty data; got 0x%02x)", got[57]),
			got[57] == 0x80)
	}

	// ── T2.4: data with leading zeros — no trimming ──
	fmt.Println("\n[T2.4] data with leading zeros: full-length emitted (no compaction)")
	{
		addr := common.HexToAddress("0x000000000000000000000000000000000000beef")
		// 32 bytes of data with 31 leading zeros + 0x01.
		data := append(make([]byte, 31), 0x01)
		log := &types.Log{Address: addr, Topics: nil, Data: data}
		got, _ := rlp.EncodeToBytes(log)
		// data is encoded as: 0xa0 (32-byte string) || 31 zeros || 0x01.
		// Verify the data section (after addr+empty-topics) is 0xa0 + 32 bytes.
		// Layout: list-prefix(1) + 0x94(1) + addr(20) + 0xc0(1) + 0xa0(1) + 32 bytes.
		check(fmt.Sprintf("wire encoding length = 56 (got %d)", len(got)),
			len(got) == 56)
		check(fmt.Sprintf("data prefix byte = 0xa0 (got 0x%02x)", got[23]),
			got[23] == 0xa0)
		want := append(make([]byte, 31), 0x01)
		check(fmt.Sprintf("data bytes preserve full 32-byte length (got tail: %x)", got[24:56]),
			bytes.Equal(got[24:56], want))
	}

	// ── T2.5: long data (> 55 bytes) → long-string prefix ──
	fmt.Println("\n[T2.5] long data (100 bytes): long-string prefix b8 64")
	{
		addr := common.HexToAddress("0x000000000000000000000000000000000000beef")
		data := make([]byte, 100)
		for i := range data {
			data[i] = byte(i + 1)
		}
		log := &types.Log{Address: addr, Topics: nil, Data: data}
		got, _ := rlp.EncodeToBytes(log)
		// Layout: list-prefix(2) [long list] + 0x94(1) + addr(20) +
		// 0xc0(1) + data-prefix(2) [b8 64] + 100 bytes.
		// Find data-prefix.
		// Total: 2 + 21 + 1 + 2 + 100 = 126 bytes.
		check(fmt.Sprintf("wire encoding length = 126 (got %d)", len(got)),
			len(got) == 126)
		// data prefix at offset 24 = 0xb8 0x64 (long string of 100 bytes).
		check(fmt.Sprintf("data prefix bytes 24..25 = b8 64 (got %x)", got[24:26]),
			bytes.Equal(got[24:26], []byte{0xb8, 0x64}))
	}

	// ── H4: empty topics → 0xc0; empty data → 0x80 ──
	fmt.Println("\n[H4] empty topics → 0xc0; empty data → 0x80; both → minimum-size leaf")
	{
		addr := common.HexToAddress("0x000000000000000000000000000000000000beef")
		log := &types.Log{Address: addr, Topics: nil, Data: nil}
		got, _ := rlp.EncodeToBytes(log)
		// Empty topics list = 0xc0. Empty data = 0x80.
		// Both should appear in wire.
		check("wire contains 0xc0 (empty topics list)",
			bytes.Contains(got, []byte{0xc0}))
		check("wire contains 0x80 (empty data)",
			bytes.Contains(got, []byte{0x80}))
	}

	// ── H5: derived fields excluded ───────────────
	fmt.Println("\n[H5] derived fields (BlockNumber, TxHash, …) excluded from RLP")
	{
		log := &types.Log{
			Address:        common.HexToAddress("0x000000000000000000000000000000000000beef"),
			Topics:         nil,
			Data:           []byte{0x01},
			BlockNumber:    99999, // derived; should NOT appear
			TxHash:         common.HexToHash("0xdeadbeef"+"0000000000000000000000000000000000000000000000000000000000"[:58]),
			TxIndex:        7, // derived
			BlockHash:      common.HexToHash("0xfeedface"+"0000000000000000000000000000000000000000000000000000000000"[:58]),
			BlockTimestamp: 1234567,
			Index:          3,
			Removed:        true,
		}
		got, _ := rlp.EncodeToBytes(log)
		// Must NOT contain 99999 (= 0x0186a0). Ensure the
		// raw bytes are just the canonical form.
		want := canonLogBytes(&types.Log{
			Address: log.Address,
			Topics:  log.Topics,
			Data:    log.Data,
		})
		check("derived-field-stuffed log encodes identically to bare consensus form",
			bytes.Equal(got, want))
		check(fmt.Sprintf("wire length = %d, no derived-field bloat", len(got)),
			len(got) == len(want))
	}

	// ── round-trip: decode back to original ─────
	fmt.Println("\n[round-trip] encoded log RLP-decodes back to original Log")
	{
		addr := common.HexToAddress("0xa0b1c2d3e4f50001020304050607080910111213")
		t1 := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
		t2 := common.HexToHash("0x2222222222222222222222222222222222222222222222222222222222222222")
		original := &types.Log{
			Address: addr,
			Topics:  []common.Hash{t1, t2},
			Data:    []byte{0xde, 0xad, 0xbe, 0xef},
		}
		raw, _ := rlp.EncodeToBytes(original)
		var decoded types.Log
		err := rlp.DecodeBytes(raw, &decoded)
		check(fmt.Sprintf("decode succeeds (got: %v)", err), err == nil)
		check(fmt.Sprintf("decoded Address = %s", decoded.Address.Hex()),
			decoded.Address == addr)
		check(fmt.Sprintf("decoded Topics len = 2 (got %d)", len(decoded.Topics)),
			len(decoded.Topics) == 2 && decoded.Topics[0] == t1 && decoded.Topics[1] == t2)
		check(fmt.Sprintf("decoded Data = 0xdeadbeef (got %x)", decoded.Data),
			bytes.Equal(decoded.Data, []byte{0xde, 0xad, 0xbe, 0xef}))
	}

	// ── exhaustive: each topic count emits the right list-prefix ──
	fmt.Println("\n[exhaustive] topics list prefix at each LOG-arity")
	{
		addr := common.HexToAddress("0x000000000000000000000000000000000000beef")
		// Topic prefix 0xa0 + 32-byte topic = 33 bytes per topic.
		// Topics list payload = N * 33 bytes.
		// For N ∈ {0,1,2,3,4}, list prefix is:
		//   0: 0xc0 (empty list short-form)
		//   1: 0xc0 + 33 = 0xe1
		//   2: 0xc0 + 66 = 0x102 → use long-list 0xf8 0x42
		//   3: 0xc0 + 99 = 0x123 → 0xf8 0x63
		//   4: 0xc0 + 132 = 0x144 → 0xf8 0x84
		t := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
		// Wire layout: <outer-list-prefix> + 0x94 + addr(20) +
		//   <topics-list-prefix> + N*(0xa0 + 32-byte topic) + 0x80(empty data)
		//
		// Topics list payload = N * 33 bytes.
		//   N=0: payload=0  → short-form prefix 0xc0           (1 byte)
		//   N=1: payload=33 → short-form prefix 0xe1 (=c0+33)   (1 byte)
		//   N=2: payload=66 → long-form  0xf8 0x42             (2 bytes)
		//   N=3: payload=99 → long-form  0xf8 0x63             (2 bytes)
		//   N=4: payload=132→ long-form  0xf8 0x84             (2 bytes)
		// Outer-list payload = 1 + 20 + topicsListLen + 1 = 22 + topicsListLen.
		//   N=0: 22+1   = 23 → short-form 0xd7                  (1 byte) → total 24
		//   N=1: 22+34  = 56 → long-form  0xf8 0x38             (2 bytes) → total 58
		//   N=2: 22+68  = 90 → long-form  0xf8 0x5a             (2 bytes) → total 92
		//   N=3: 22+101 = 123 → long-form 0xf8 0x7b             (2 bytes) → total 125
		//   N=4: 22+134 = 156 → long-form 0xf8 0x9c             (2 bytes) → total 158
		expectedLens := []int{24, 58, 92, 125, 158}
		for n := 0; n <= 4; n++ {
			topics := make([]common.Hash, n)
			for i := range topics {
				topics[i] = t
			}
			log := &types.Log{Address: addr, Topics: topics, Data: nil}
			raw, _ := rlp.EncodeToBytes(log)
			check(fmt.Sprintf("LOG%d wire length = %d (got %d)", n, expectedLens[n], len(raw)),
				len(raw) == expectedLens[n])
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
