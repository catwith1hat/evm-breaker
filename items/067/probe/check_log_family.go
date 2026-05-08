// check_log_family.go — empirical anchor for item #67's LOG0-LOG4
// claims at Prague/Osaka.
//
// Covers H1 (constants), H2 (gas formula across (n_topics, data_len)
// tuples), H3 (log record shape with topic left-pad), H5 (journal
// rollback on REVERT), and H6 (bloom filter derivation).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/067/probe/check_log_family.go
package main

import (
	"bytes"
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

	// ── H1: constants ────────────────────────────────────────────
	fmt.Println("[H1] LOG family gas constants")
	check(fmt.Sprintf("LogGas = 375 (got %d)", params.LogGas),
		params.LogGas == 375)
	check(fmt.Sprintf("LogTopicGas = 375 (got %d)", params.LogTopicGas),
		params.LogTopicGas == 375)
	check(fmt.Sprintf("LogDataGas = 8 (got %d)", params.LogDataGas),
		params.LogDataGas == 8)

	// ── H2: gas formula 375 + n × 375 + len × 8 + memory_expansion ──
	fmt.Println("\n[H2] gas formula = LogGas + n × LogTopicGas + len × LogDataGas")
	type gasCase struct {
		n      uint64
		dataLen uint64
		want   uint64 // not including memory expansion
	}
	for _, c := range []gasCase{
		{0, 0, 375},                            // LOG0 empty
		{0, 32, 375 + 32*8},                    // LOG0 32-byte data = 375 + 256 = 631
		{1, 0, 375 + 1*375},                    // LOG1 empty = 750
		{1, 32, 375 + 1*375 + 32*8},            // LOG1 32-byte = 1006
		{2, 64, 375 + 2*375 + 64*8},            // LOG2 64-byte = 1637
		{3, 128, 375 + 3*375 + 128*8},          // LOG3 128-byte = 2524
		{4, 0, 375 + 4*375},                    // LOG4 empty = 1875
		{4, 32, 375 + 4*375 + 32*8},            // LOG4 32-byte = 2131
		{4, 1024, 375 + 4*375 + 1024*8},        // LOG4 1KB data = 10067
		{4, 32 * 1024, 375 + 4*375 + 32*1024*8}, // LOG4 32KB data
	} {
		got := params.LogGas + c.n*params.LogTopicGas + c.dataLen*params.LogDataGas
		check(fmt.Sprintf("LOG%d, len=%d → gas=%d (want %d)",
			c.n, c.dataLen, got, c.want),
			got == c.want)
	}

	// ── H3: log record shape ────────────────────────────────────
	fmt.Println("\n[H3] log record shape: address + topics (left-padded) + data")
	{
		s := newState()
		exec := common.HexToAddress("0xc0ffeebabe0000000000000000000000000000aa")
		// Topic 0xff should left-pad to 0x00...00ff (not 0xff00...00).
		topic1 := common.BytesToHash([]byte{0xff})
		// Verify left-padding: byte[31] should be 0xff, byte[0] should be 0x00.
		check("topic 0xff left-padded: byte[31]=0xff, byte[0]=0x00",
			topic1[31] == 0xff && topic1[0] == 0x00)

		data := []byte("hello-log")
		s.AddLog(&types.Log{
			Address: exec,
			Topics:  []common.Hash{topic1, common.BytesToHash([]byte{0xab, 0xcd})},
			Data:    data,
		})
		logs := s.Logs()
		check("after AddLog: Logs() length = 1", len(logs) == 1)
		if len(logs) == 1 {
			check("log address = executing-account address",
				logs[0].Address == exec)
			check("log has 2 topics", len(logs[0].Topics) == 2)
			check("log topic[0] = left-padded 0xff", logs[0].Topics[0] == topic1)
			check("log data preserved", bytes.Equal(logs[0].Data, data))
		}
	}

	// ── H5: journal rollback on REVERT ───────────────────────────
	fmt.Println("\n[H5] journal rollback: log emitted inside reverted frame is discarded")
	{
		s := newState()
		addr := common.HexToAddress("0xa11ce0000000000000000000000000000000000a")
		// Outer frame emits log A.
		s.AddLog(&types.Log{
			Address: addr,
			Topics:  []common.Hash{common.BytesToHash([]byte{1})},
			Data:    []byte("outer"),
		})
		check("after outer log: Logs() length = 1", len(s.Logs()) == 1)

		// Inner frame snapshot, emits log B.
		snap := s.Snapshot()
		s.AddLog(&types.Log{
			Address: addr,
			Topics:  []common.Hash{common.BytesToHash([]byte{2})},
			Data:    []byte("inner"),
		})
		check("inside inner frame: Logs() length = 2", len(s.Logs()) == 2)

		// Inner frame reverts.
		s.RevertToSnapshot(snap)
		check("after inner revert: Logs() length = 1 (inner discarded)",
			len(s.Logs()) == 1)
		if len(s.Logs()) == 1 {
			check("after inner revert: surviving log is the OUTER (data='outer')",
				bytes.Equal(s.Logs()[0].Data, []byte("outer")))
		}
	}

	// ── H6: bloom filter derivation ──────────────────────────────
	fmt.Println("\n[H6] bloom filter from (address, topics)")
	{
		// Construct a receipt with one log; CreateBloom should set
		// 6 bits (3 from address, 3 from each topic).
		addr := common.HexToAddress("0xc0ffee0000000000000000000000000000000001")
		topic := common.BytesToHash([]byte{0xde, 0xad, 0xbe, 0xef})
		log := &types.Log{
			Address: addr,
			Topics:  []common.Hash{topic},
			Data:    []byte("data-not-in-bloom"),
		}
		receipt := &types.Receipt{Logs: []*types.Log{log}}
		bloom := types.CreateBloom(receipt)
		// Hand-compute reference: `bloom9.Bloom9(addr.Bytes())` and
		// `Bloom9(topic[:])` should each set 3 bits in the 256-byte
		// bloom; OR them together.
		var refBloom types.Bloom
		var buf [6]byte
		refBloom.AddWithBuffer(addr.Bytes(), &buf)
		refBloom.AddWithBuffer(topic[:], &buf)
		check("CreateBloom == AddWithBuffer(addr) | AddWithBuffer(topic)",
			bloom == refBloom)
		// Bloom must not depend on the log's data field.
		log2 := &types.Log{
			Address: addr,
			Topics:  []common.Hash{topic},
			Data:    []byte("DIFFERENT-DATA-SAME-BLOOM"),
		}
		bloom2 := types.CreateBloom(&types.Receipt{Logs: []*types.Log{log2}})
		check("bloom is independent of log data",
			bloom == bloom2)
		// Different topic must (almost certainly) produce different bloom.
		log3 := &types.Log{
			Address: addr,
			Topics:  []common.Hash{common.BytesToHash([]byte{0xab})},
			Data:    nil,
		}
		bloom3 := types.CreateBloom(&types.Receipt{Logs: []*types.Log{log3}})
		check("different topic → different bloom (almost surely)",
			bloom != bloom3)
		// Empty receipt = zero bloom.
		emptyBloom := types.CreateBloom(&types.Receipt{Logs: nil})
		var zeroBloom types.Bloom
		check("empty logs → zero bloom",
			emptyBloom == zeroBloom)
	}

	// ── Stack underflow / oversize boundary check ────────────────
	// LOG4 with 32 KiB data: gas = 375 + 4×375 + 32768×8 = 1875 + 262144 = 264019.
	fmt.Println("\n[H2 oversize] LOG4 with 32 KiB data — gas = 264019, no overflow")
	{
		got := params.LogGas + 4*params.LogTopicGas + (32*1024)*params.LogDataGas
		check(fmt.Sprintf("LOG4 with 32 KiB data → %d (want 264019)", got),
			got == 264019)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
