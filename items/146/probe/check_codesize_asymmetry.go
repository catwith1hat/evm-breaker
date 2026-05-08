// check_codesize_asymmetry.go — empirical anchor for item
// #146's CODESIZE/CODECOPY vs EXTCODESIZE/EXTCODECOPY asymmetry
// audit on EIP-7702 delegated EOAs.
//
// Strategy: build a state.StateDB with:
//   - target T deployed with a known program (returns 32 bytes
//     containing CODESIZE)
//   - EOA A delegated to T (code = 0xef0100 || T)
//   - caller contract C that does either:
//       * CALL A → invokes T's code with msg.address = A
//                  (test reads CODESIZE inside delegated frame)
//       * EXTCODESIZE(A) → reads stored code length = 23
//
// Run via runtime.Call with cfg.State pre-seeded.
//
// Verifies:
//   * H1: CALL A loads target's code (not designator) into frame
//   * H2: CODESIZE inside delegated frame = len(T.code)
//   * H3: EXTCODESIZE(A) = 23 (designator length)
//   * H4: same A reports two different code views simultaneously
//   * F2.3 cross-cut #82: cycle A→B→A (both delegations) — second
//          frame's first opcode is 0xef which trips InvalidOpcode
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/146/probe/check_codesize_asymmetry.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
)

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

	// Set up addresses.
	caller := common.BytesToAddress([]byte("caller"))
	A := common.HexToAddress("0x000000000000000000000000000000000000aaaa")
	T := common.HexToAddress("0x000000000000000000000000000000000000bbbb")

	// Build a target T whose code returns its CODESIZE as a 32-byte
	// value. Bytecode layout:
	//
	//   38         CODESIZE        // pushes len(T.code)
	//   60 00      PUSH1 0x00      //
	//   52         MSTORE          // store at memory[0..32]
	//   60 20      PUSH1 0x20      // length = 32
	//   60 00      PUSH1 0x00      // offset = 0
	//   F3         RETURN          // return memory[0..32]
	//
	// Total bytecode length = 9 bytes. We can pad to a known length
	// (e.g. 100 bytes) by appending no-op bytes (0x5B = JUMPDEST,
	// always valid and 1 gas).
	targetCore := []byte{0x38, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3}
	// Pad to a more interesting length — say 50 bytes.
	targetPadded := append([]byte{}, targetCore...)
	for len(targetPadded) < 50 {
		targetPadded = append(targetPadded, 0x5B) // JUMPDEST padding
	}
	expectedCodeSize := uint64(len(targetPadded))
	check(fmt.Sprintf("target code length = 50 (got %d)", expectedCodeSize),
		expectedCodeSize == 50)

	// Build the delegation designator for A → T.
	designator := types.AddressToDelegation(T)
	check(fmt.Sprintf("designator length = 23 (got %d)", len(designator)),
		len(designator) == 23)
	check(fmt.Sprintf("designator starts 0xef0100 (got %x)", designator[:3]),
		bytes.Equal(designator[:3], []byte{0xef, 0x01, 0x00}))

	// runWithState runs `code` from `caller` with a pre-populated
	// state DB at Prague.
	runWithState := func(callerCode []byte, gasLimit uint64) (state.StateDB, []byte, uint64, error) {
		mem := rawdb.NewMemoryDatabase()
		tdb := triedb.NewDatabase(mem, nil)
		codedb := state.NewCodeDB(mem)
		db := state.NewDatabase(tdb, codedb)
		sdb, err := state.New(types.EmptyRootHash, db)
		if err != nil {
			panic(err)
		}
		// Deploy T's code.
		sdb.CreateAccount(T)
		sdb.SetCode(T, targetPadded, tracing.CodeChangeUnspecified)
		// Deploy A's designator.
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		// Deploy caller.
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		pragueTime := uint64(0)
		cfg := *params.MainnetChainConfig
		cfg.PragueTime = &pragueTime

		cfgCfg := &runtime.Config{
			ChainConfig: &cfg,
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    gasLimit,
			State:       sdb,
			EVMConfig:   vm.Config{},
		}
		ret, leftOverGas, err := runtime.Call(caller, nil, cfgCfg)
		gasUsed := gasLimit - leftOverGas
		return *sdb, ret, gasUsed, err
	}

	// ── F1.1 priority: CALL A → CODESIZE inside delegated frame = 50 ──
	fmt.Println("\n[F1.1 priority] CALL A → CODESIZE inside delegated frame = len(T.code) = 50")
	{
		// Caller bytecode: CALL A with no calldata, return-buffer
		// 32 bytes; then RETURN that buffer.
		// CALL stack (bottom→top): retSize, retOffset, argsSize,
		//   argsOffset, value, address, gas.
		// Push reverse: gas, address (A), value=0, argsOffset=0,
		//   argsSize=0, retOffset=0, retSize=32.
		// 7 PUSHes + CALL (F1) + RETURNDATA → MSTORE → RETURN.
		callerCode := []byte{}
		// PUSH1 0x20 (retSize = 32)
		callerCode = append(callerCode, 0x60, 0x20)
		// PUSH1 0x00 (retOffset = 0)
		callerCode = append(callerCode, 0x60, 0x00)
		// PUSH1 0x00 (argsSize = 0)
		callerCode = append(callerCode, 0x60, 0x00)
		// PUSH1 0x00 (argsOffset = 0)
		callerCode = append(callerCode, 0x60, 0x00)
		// PUSH1 0x00 (value = 0)
		callerCode = append(callerCode, 0x60, 0x00)
		// PUSH20 A (address)
		callerCode = append(callerCode, 0x73)
		callerCode = append(callerCode, A.Bytes()...)
		// PUSH3 0x100000 (gas — large enough)
		callerCode = append(callerCode, 0x62, 0x10, 0x00, 0x00)
		// CALL
		callerCode = append(callerCode, 0xF1)
		// POP (discard CALL's success flag)
		callerCode = append(callerCode, 0x50)
		// RETURN memory[0..32]
		callerCode = append(callerCode, 0x60, 0x20, 0x60, 0x00, 0xF3)

		_, ret, gas, err := runWithState(callerCode, 1_000_000)
		check(fmt.Sprintf("execution succeeds (gas=%d, err=%v)", gas, err),
			err == nil)
		check(fmt.Sprintf("return is 32 bytes (got %d)", len(ret)), len(ret) == 32)
		// CODESIZE of T's code = 50. Encoded big-endian in low 32 bytes.
		var got uint64
		for i := 24; i < 32; i++ {
			got = got<<8 | uint64(ret[i])
		}
		check(fmt.Sprintf("CODESIZE inside delegated frame = 50 (= len(T.code); got %d)", got),
			got == expectedCodeSize)
	}

	// ── F1.2 priority: CODECOPY inside delegated frame = T's bytes ──
	fmt.Println("\n[F1.2 priority] CODECOPY inside delegated frame = T's bytes (verbatim)")
	{
		// Modify target's program to copy its own code into memory
		// then return it. Bytecode for "return my code":
		//   38 (CODESIZE), 60 00 (PUSH1 0), 80 (DUP1=size), 81 (DUP2=size),
		//   60 00 (PUSH1 0 offset), 39 (CODECOPY),
		//   60 00 (PUSH1 0), 53 (?) actually simpler:
		// Let me write it properly:
		//   PUSH1 size (CODESIZE = 50)... no CODESIZE returns the size dynamically.
		// Sequence:
		//   CODESIZE       (size on stack)
		//   PUSH1 0        (offset = 0)
		//   PUSH1 0        (mem dest = 0)
		//   CODECOPY       (copies code[0..size] to mem[0..size])
		//   CODESIZE
		//   PUSH1 0
		//   RETURN         (returns mem[0..size])
		copyTarget := []byte{
			0x38,             // CODESIZE       (push size)
			0x60, 0x00,       // PUSH1 0        (codeOffset)
			0x60, 0x00,       // PUSH1 0        (memOffset)
			0x39,             // CODECOPY       (mem[0..size] = code[0..size])
			0x38,             // CODESIZE       (push size)
			0x60, 0x00,       // PUSH1 0        (memOffset)
			0xF3,             // RETURN         mem[0..size]
		}

		// Replace target's code with copyTarget for this scenario.
		mem := rawdb.NewMemoryDatabase()
		tdb := triedb.NewDatabase(mem, nil)
		codedb := state.NewCodeDB(mem)
		db := state.NewDatabase(tdb, codedb)
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.CreateAccount(T)
		sdb.SetCode(T, copyTarget, tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		// Caller: CALL A with retSize = len(copyTarget); RETURN buf.
		ts := byte(len(copyTarget)) // 9
		callerCode := []byte{
			0x60, ts, // PUSH1 retSize
			0x60, 0x00, // PUSH1 retOffset
			0x60, 0x00, // PUSH1 argsSize
			0x60, 0x00, // PUSH1 argsOffset
			0x60, 0x00, // PUSH1 value
			0x73,
		}
		callerCode = append(callerCode, A.Bytes()...)
		callerCode = append(callerCode, 0x62, 0x10, 0x00, 0x00) // PUSH3 0x100000 (gas)
		callerCode = append(callerCode, 0xF1)                   // CALL
		callerCode = append(callerCode, 0x50)                   // POP
		callerCode = append(callerCode, 0x60, ts)               // PUSH1 retSize
		callerCode = append(callerCode, 0x60, 0x00)             // PUSH1 0
		callerCode = append(callerCode, 0xF3)                   // RETURN
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		pragueTime := uint64(0)
		cfg := *params.MainnetChainConfig
		cfg.PragueTime = &pragueTime
		cfgCfg := &runtime.Config{
			ChainConfig: &cfg,
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		}
		ret, _, err := runtime.Call(caller, nil, cfgCfg)
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("return matches copyTarget verbatim (got %x; want %x)",
			ret, copyTarget),
			bytes.Equal(ret, copyTarget))
	}

	// ── F1.3: EXTCODESIZE(A) = 23 ─────────────
	fmt.Println("\n[F1.3] EXTCODESIZE(A) = 23 (designator length, NOT target's code length)")
	{
		// Caller code: PUSH20 A; EXTCODESIZE; PUSH1 0; MSTORE; RETURN 32.
		callerCode := []byte{}
		callerCode = append(callerCode, 0x73)
		callerCode = append(callerCode, A.Bytes()...)
		callerCode = append(callerCode, 0x3B)             // EXTCODESIZE
		callerCode = append(callerCode, 0x60, 0x00, 0x52) // PUSH1 0; MSTORE
		callerCode = append(callerCode, 0x60, 0x20, 0x60, 0x00, 0xF3) // RETURN 32

		_, ret, _, err := runWithState(callerCode, 1_000_000)
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("return is 32 bytes (got %d)", len(ret)), len(ret) == 32)
		var got uint64
		for i := 24; i < 32; i++ {
			got = got<<8 | uint64(ret[i])
		}
		check(fmt.Sprintf("EXTCODESIZE(A) = 23 (designator length; got %d)", got),
			got == 23)
	}

	// ── F1.4 priority: dual-view asymmetry — CODESIZE != EXTCODESIZE(this) ──
	fmt.Println("\n[F1.4 priority] dual-view inside delegated frame: CODESIZE != EXTCODESIZE(this)")
	{
		// Target T's code does:
		//   ADDRESS         (push msg.sender's view of self = A)
		//   EXTCODESIZE     (= 23, since EXTCODE* sees designator)
		//   CODESIZE        (= len(T.code), executing-code view)
		//   SUB             (= len(T.code) - 23)
		//   PUSH1 0; MSTORE
		//   PUSH1 32; PUSH1 0; RETURN
		//
		// Bytecode:
		//   30 3B 38 03 60 00 52 60 20 60 00 F3
		//   ADDRESS (30) → push self
		//   EXTCODESIZE (3B) → pop addr, push extcodesize → 23
		//   CODESIZE (38) → push codesize → len(T.code) (will be at end of programming)
		//   SUB (03) → codesize - extcodesize → diff
		//   PUSH1 0; MSTORE → store at memory[0..32]
		//   PUSH1 32; PUSH1 0; RETURN → return mem[0..32]
		dualTarget := []byte{
			0x30, // ADDRESS
			0x3B, // EXTCODESIZE
			0x38, // CODESIZE
			0x03, // SUB (codesize - extcodesize)
			0x60, 0x00, 0x52, // PUSH1 0; MSTORE
			0x60, 0x20, 0x60, 0x00, 0xF3, // PUSH1 32; PUSH1 0; RETURN
		}

		mem := rawdb.NewMemoryDatabase()
		tdb := triedb.NewDatabase(mem, nil)
		codedb := state.NewCodeDB(mem)
		db := state.NewDatabase(tdb, codedb)
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.CreateAccount(T)
		sdb.SetCode(T, dualTarget, tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		// Caller: CALL A with 32-byte retbuf.
		callerCode := []byte{
			0x60, 0x20, 0x60, 0x00,
			0x60, 0x00, 0x60, 0x00,
			0x60, 0x00, 0x73,
		}
		callerCode = append(callerCode, A.Bytes()...)
		callerCode = append(callerCode, 0x62, 0x10, 0x00, 0x00, 0xF1, 0x50,
			0x60, 0x20, 0x60, 0x00, 0xF3)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		pragueTime := uint64(0)
		cfg := *params.MainnetChainConfig
		cfg.PragueTime = &pragueTime
		cfgCfg := &runtime.Config{
			ChainConfig: &cfg,
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		}
		ret, _, err := runtime.Call(caller, nil, cfgCfg)
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("return is 32 bytes (got %d)", len(ret)), len(ret) == 32)
		var diff uint64
		for i := 24; i < 32; i++ {
			diff = diff<<8 | uint64(ret[i])
		}
		// dualTarget length = 12.
		// Expected: CODESIZE - EXTCODESIZE(this) = 12 - 23.
		// But wait, this would underflow in unsigned. 12 - 23 wraps
		// around to a huge number (2^256 - 11). Let me reconsider.
		//
		// Actually, EVM SUB does unsigned modular arithmetic:
		// 12 - 23 mod 2^256 = 2^256 - 11 = a huge number.
		// To verify properly we'd need a target whose CODESIZE > 23.
		// Pad dualTarget out to 50 bytes.
		_ = diff
		// We need to re-test with padded code. Let me handle this:
		// the target ABOVE doesn't pad. Compute what the actual
		// SUB returned and check it makes sense for unsigned arithmetic.
		// 12 (codesize) - 23 (extcodesize) wraps in U256:
		//   2^256 - 11
		// In bytes (32-byte big-endian): 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF5
		// We can verify it equals 2^256 - 11 by checking ret == that.
		expected := bytes.Repeat([]byte{0xff}, 32)
		expected[31] = 0xf5 // 0x100 - 11 = 0xf5
		check(fmt.Sprintf("CODESIZE(=12) - EXTCODESIZE(=23) wraps to 2^256-11 (got: %x)", ret),
			bytes.Equal(ret, expected))
		// This empirically confirms: CODESIZE = 12 (T's code), EXTCODESIZE = 23
		// (designator), and they differ by 11 (= 23 - 12). The two views are
		// NOT the same.
	}

	// ── F2.3: cycle A→B→A (single-hop only) ──
	fmt.Println("\n[F2.3] cycle A→B→A: single-hop dispatch loads B's designator → 0xef trips InvalidOpcode")
	{
		// Set up: A delegates to B; B delegates to A (cycle).
		B := common.HexToAddress("0x000000000000000000000000000000000000bbb1")
		mem := rawdb.NewMemoryDatabase()
		tdb := triedb.NewDatabase(mem, nil)
		codedb := state.NewCodeDB(mem)
		db := state.NewDatabase(tdb, codedb)
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, types.AddressToDelegation(B), tracing.CodeChangeAuthorization)
		sdb.CreateAccount(B)
		sdb.SetNonce(B, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(B, types.AddressToDelegation(A), tracing.CodeChangeAuthorization)
		// Caller: CALL A with retSize=0; PUSH 1 if CALL succeeded
		// else 0 (push CALL's return value to memory and return).
		callerCode := []byte{
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00,
			0x73,
		}
		callerCode = append(callerCode, A.Bytes()...)
		callerCode = append(callerCode, 0x62, 0x10, 0x00, 0x00, 0xF1) // CALL
		// CALL pushes 0 on failure / 1 on success. Return that as 32 bytes.
		callerCode = append(callerCode, 0x60, 0x00, 0x52, // MSTORE
			0x60, 0x20, 0x60, 0x00, 0xF3)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		pragueTime := uint64(0)
		cfg := *params.MainnetChainConfig
		cfg.PragueTime = &pragueTime
		cfgCfg := &runtime.Config{
			ChainConfig: &cfg,
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		}
		ret, _, err := runtime.Call(caller, nil, cfgCfg)
		check(fmt.Sprintf("outer execution succeeds; CALL returns failure flag (err=%v)", err),
			err == nil)
		// CALL's success flag is 0 (frame aborted with InvalidOpcode).
		check(fmt.Sprintf("CALL return flag = 0 (frame aborted; got tail %x)", ret[28:32]),
			ret[31] == 0)
	}

	// ── F2.1: target = exactly 23 bytes (CODESIZE = EXTCODESIZE coincidence) ──
	fmt.Println("\n[F2.1] target with code length 23: CODESIZE = EXTCODESIZE = 23 (coincidence)")
	{
		// Target: 23-byte program that returns CODESIZE.
		// Pad targetCore (9 bytes) up to 23 with JUMPDEST.
		t23 := append([]byte{}, targetCore...)
		for len(t23) < 23 {
			t23 = append(t23, 0x5B)
		}
		check(fmt.Sprintf("target code length = 23 (got %d)", len(t23)),
			len(t23) == 23)

		mem := rawdb.NewMemoryDatabase()
		tdb := triedb.NewDatabase(mem, nil)
		codedb := state.NewCodeDB(mem)
		db := state.NewDatabase(tdb, codedb)
		sdb, _ := state.New(types.EmptyRootHash, db)
		sdb.CreateAccount(T)
		sdb.SetCode(T, t23, tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)
		callerCode := []byte{
			0x60, 0x20, 0x60, 0x00,
			0x60, 0x00, 0x60, 0x00,
			0x60, 0x00, 0x73,
		}
		callerCode = append(callerCode, A.Bytes()...)
		callerCode = append(callerCode, 0x62, 0x10, 0x00, 0x00, 0xF1, 0x50,
			0x60, 0x20, 0x60, 0x00, 0xF3)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		pragueTime := uint64(0)
		cfg := *params.MainnetChainConfig
		cfg.PragueTime = &pragueTime
		cfgCfg := &runtime.Config{
			ChainConfig: &cfg,
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		}
		ret, _, err := runtime.Call(caller, nil, cfgCfg)
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		var got uint64
		for i := 24; i < 32; i++ {
			got = got<<8 | uint64(ret[i])
		}
		check(fmt.Sprintf("CODESIZE inside delegated frame = 23 (= len(T.code) coincidence; got %d)",
			got),
			got == 23)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
