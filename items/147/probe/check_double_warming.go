// check_double_warming.go — empirical anchor for item #147's
// EIP-7702 designator-target warming on CALL into delegated EOAs.
//
// Strategy: build state with a delegated EOA (A → T) and a
// non-delegated control (B). Caller bytecode brackets each CALL
// with GAS opcodes so the per-CALL cost can be derived from the
// difference of the two GAS readings. Compare cold vs warm
// scenarios across all four call opcodes and confirm the delta
// includes the EIP-7702 designator-target warming charge in
// addition to the EIP-2929 target-account charge.
//
// Verifies (per items/147/README.md):
//   * H1: CALL A warms T (the delegation target)
//   * H2: cold T charges 2600, warm T charges 100
//   * H3: same warming + same charge for CALL/CALLCODE/DELEGATECALL/STATICCALL
//   * H4: EIP-7702 charge is ADDITIVE (not a replacement) — the
//          standard EIP-2929 cold/warm charge on A is paid as well
//   * F1.1: cold-cold delegated CALL costs 5100 above warm-warm
//   * F1.3: warm-warm delegated CALL has 100 (T-warm) overhead
//   * F2.1: EXTCODESIZE A warms only A (per item #79); subsequent
//          CALL A still pays 2600 for cold T
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/147/probe/check_double_warming.go
package main

import (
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

// Addresses for the test scenario.
var (
	caller = common.BytesToAddress([]byte("caller"))
	A      = common.HexToAddress("0x000000000000000000000000000000000000aaaa") // delegated EOA
	T      = common.HexToAddress("0x000000000000000000000000000000000000bbbb") // delegation target
	B      = common.HexToAddress("0x000000000000000000000000000000000000cccc") // non-delegated control
)

// Trivial target code: STOP. Costs 0 gas inside callee (the call
// frame still has the entry overhead).
var stopCode = []byte{0x00}

// Build a CALL-args sequence (no value, no args, no return data):
//   PUSH1 0 ; PUSH1 0 ; PUSH1 0 ; PUSH1 0 ; PUSH1 0 ; PUSH20 addr ; PUSH3 gas
// Stack after (top→bottom): gas, addr, value=0, argsOffset=0, argsSize=0,
// retOffset=0, retSize=0.
func pushCallArgs(out []byte, addr common.Address) []byte {
	out = append(out, 0x60, 0x00) // PUSH1 retSize=0
	out = append(out, 0x60, 0x00) // PUSH1 retOffset=0
	out = append(out, 0x60, 0x00) // PUSH1 argsSize=0
	out = append(out, 0x60, 0x00) // PUSH1 argsOffset=0
	out = append(out, 0x60, 0x00) // PUSH1 value=0
	out = append(out, 0x73)
	out = append(out, addr.Bytes()...)
	out = append(out, 0x62, 0x10, 0x00, 0x00) // PUSH3 0x100000 gas
	return out
}

// DELEGATECALL/STATICCALL take 6 args (no value):
//   PUSH1 0 ; PUSH1 0 ; PUSH1 0 ; PUSH1 0 ; PUSH20 addr ; PUSH3 gas
func pushDelegateOrStaticCallArgs(out []byte, addr common.Address) []byte {
	out = append(out, 0x60, 0x00) // PUSH1 retSize=0
	out = append(out, 0x60, 0x00) // PUSH1 retOffset=0
	out = append(out, 0x60, 0x00) // PUSH1 argsSize=0
	out = append(out, 0x60, 0x00) // PUSH1 argsOffset=0
	out = append(out, 0x73)
	out = append(out, addr.Bytes()...)
	out = append(out, 0x62, 0x10, 0x00, 0x00) // PUSH3 0x100000 gas
	return out
}

// emitMeasureCall: append bytecode that brackets a CALL of
// callOp opcode (0xF1 CALL, 0xF2 CALLCODE, 0xF4 DELEGATECALL,
// 0xFA STATICCALL) with two GAS reads. Stores G_pre at memOffset
// and G_post at memOffset+32. Pops the success flag CALL pushes
// onto the stack.
//
// Layout produced:
//   GAS               ; push G_pre
//   PUSH1 memOffset
//   MSTORE            ; mem[memOffset] = G_pre
//   <push call args>  ; (7 or 6 PUSHes depending on call op)
//   <call op>         ; pops args, pushes success flag
//   GAS               ; push G_post (now stack: success_flag, G_post)
//   PUSH1 memOffset+32
//   MSTORE            ; mem[memOffset+32] = G_post; stack: success_flag
//   POP               ; discard success_flag
func emitMeasureCall(out []byte, addr common.Address, callOp byte, memOffset byte) []byte {
	// G_pre.
	out = append(out, 0x5A) // GAS
	out = append(out, 0x60, memOffset)
	out = append(out, 0x52) // MSTORE

	// Push args (variant depends on opcode).
	if callOp == 0xF1 || callOp == 0xF2 {
		out = pushCallArgs(out, addr)
	} else {
		out = pushDelegateOrStaticCallArgs(out, addr)
	}

	// The actual call.
	out = append(out, callOp)

	// G_post — but stack now holds the success flag at top. We
	// want to MSTORE G_post at memOffset+32. After GAS:
	//   stack = [success_flag, G_post]   (top = G_post)
	// We need to push the offset on top, then MSTORE pops
	// (offset, G_post). So:
	out = append(out, 0x5A) // GAS → [success_flag, G_post]
	out = append(out, 0x60, memOffset+32)
	out = append(out, 0x52) // MSTORE → [success_flag]
	out = append(out, 0x50) // POP → []
	return out
}

// emitMeasureExtcodesize: append bytecode that brackets an
// EXTCODESIZE call with two GAS reads. Discards EXTCODESIZE's
// result (the code length).
//
//	GAS               ; G_pre
//	PUSH1 memOffset
//	MSTORE
//	PUSH20 addr
//	EXTCODESIZE       ; pops addr, pushes codesize
//	POP               ; discard codesize
//	GAS               ; G_post
//	PUSH1 memOffset+32
//	MSTORE
func emitMeasureExtcodesize(out []byte, addr common.Address, memOffset byte) []byte {
	out = append(out, 0x5A) // GAS
	out = append(out, 0x60, memOffset)
	out = append(out, 0x52) // MSTORE

	out = append(out, 0x73)
	out = append(out, addr.Bytes()...)
	out = append(out, 0x3B) // EXTCODESIZE
	out = append(out, 0x50) // POP

	out = append(out, 0x5A) // GAS
	out = append(out, 0x60, memOffset+32)
	out = append(out, 0x52) // MSTORE
	return out
}

// emitReturnMem: append RETURN of memory[0..size].
func emitReturnMem(out []byte, size uint64) []byte {
	if size <= 0xFF {
		out = append(out, 0x60, byte(size)) // PUSH1 size
	} else {
		out = append(out, 0x61, byte(size>>8), byte(size&0xFF)) // PUSH2 size
	}
	out = append(out, 0x60, 0x00) // PUSH1 0
	out = append(out, 0xF3)       // RETURN
	return out
}

// runScenario sets up state with A → T delegation and B as a
// non-delegated peer, then runs callerCode and returns the raw
// return bytes.
func runScenario(callerCode []byte, gasLimit uint64) ([]byte, error) {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		return nil, err
	}
	// Delegation target T.
	sdb.CreateAccount(T)
	sdb.SetCode(T, stopCode, tracing.CodeChangeUnspecified)
	// Delegated EOA A.
	sdb.CreateAccount(A)
	sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
	sdb.SetCode(A, types.AddressToDelegation(T), tracing.CodeChangeAuthorization)
	// Non-delegated control B.
	sdb.CreateAccount(B)
	sdb.SetCode(B, stopCode, tracing.CodeChangeUnspecified)
	// Caller.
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
	ret, _, err := runtime.Call(caller, nil, cfgCfg)
	return ret, err
}

// readU64 extracts the low 64 bits of a 32-byte big-endian value
// at ret[offset:offset+32]. The G_pre/G_post values fit in 64 bits
// for any reasonable gas budget.
func readU64(ret []byte, offset int) uint64 {
	var v uint64
	for i := offset + 24; i < offset+32; i++ {
		v = v<<8 | uint64(ret[i])
	}
	return v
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

	// ───────────────────────────────────────────────────────────────
	// Test 1: cold-cold vs warm-warm CALL A (delegated EOA).
	// ───────────────────────────────────────────────────────────────
	//
	// Caller does two consecutive CALL A measurements. After the
	// first CALL, both A and T are warm (per H1). The second CALL
	// should therefore charge: 0 (A warm) + 100 (T warm) = 100
	// above the warm-warm baseline.
	//
	// Cold-cold charges: 2500 (A cold→warm) + 2600 (T cold→warm).
	//
	// Expected delta (cold-cold − warm-warm) = 2500 + 2500 = 5000.
	//
	//   Note: T cold→warm is a 2500 swing (charge drops from 2600
	//   to 100), and A's swing is also 2500 (2600 to 100, of which
	//   100 is in the base call). So total swing = 5000.
	fmt.Println("[Test 1] cold-cold vs warm-warm CALL A (delegated)")
	{
		var code []byte
		code = emitMeasureCall(code, A, 0xF1, 0)  // CALL A (cold, cold)
		code = emitMeasureCall(code, A, 0xF1, 64) // CALL A (warm, warm)
		code = emitReturnMem(code, 128)

		ret, err := runScenario(code, 2_000_000)
		check(fmt.Sprintf("scenario runs (err=%v, retLen=%d)", err, len(ret)),
			err == nil && len(ret) == 128)

		gPre1, gPost1 := readU64(ret, 0), readU64(ret, 32)
		gPre2, gPost2 := readU64(ret, 64), readU64(ret, 96)
		coldCost := gPre1 - gPost1
		warmCost := gPre2 - gPost2
		delta := coldCost - warmCost

		fmt.Printf("    cold-cold CALL spans %d gas, warm-warm spans %d gas\n",
			coldCost, warmCost)
		fmt.Printf("    delta (cold − warm) = %d (expected 5000 = 2500 A + 2500 T)\n",
			delta)
		check("delta == 5000 (2500 A + 2500 T cold→warm swings)", delta == 5000)
	}

	// ───────────────────────────────────────────────────────────────
	// Test 2: cold-cold vs warm-warm CALL B (non-delegated control).
	// ───────────────────────────────────────────────────────────────
	//
	// Same shape as Test 1 but the target is non-delegated. There
	// is no EIP-7702 charge — only the standard EIP-2929 cold/warm
	// charge on B. Expected delta = 2500.
	fmt.Println("\n[Test 2] cold-cold vs warm-warm CALL B (non-delegated control)")
	{
		var code []byte
		code = emitMeasureCall(code, B, 0xF1, 0)
		code = emitMeasureCall(code, B, 0xF1, 64)
		code = emitReturnMem(code, 128)

		ret, err := runScenario(code, 2_000_000)
		check(fmt.Sprintf("scenario runs (err=%v)", err), err == nil)

		gPre1, gPost1 := readU64(ret, 0), readU64(ret, 32)
		gPre2, gPost2 := readU64(ret, 64), readU64(ret, 96)
		coldCost := gPre1 - gPost1
		warmCost := gPre2 - gPost2
		delta := coldCost - warmCost

		fmt.Printf("    cold-cold CALL spans %d gas, warm-warm spans %d gas\n",
			coldCost, warmCost)
		fmt.Printf("    delta (cold − warm) = %d (expected 2500 — no delegation premium)\n",
			delta)
		check("delta == 2500 (B cold→warm only)", delta == 2500)
	}

	// ───────────────────────────────────────────────────────────────
	// Test 3: H4 — delegation premium is the absolute EIP-7702 charge.
	// ───────────────────────────────────────────────────────────────
	//
	// Combine results: the cold-cold cost of CALL A minus the
	// cold-cold cost of CALL B should equal exactly 2600 (the
	// absolute EIP-7702 cold-target charge, paid in addition to
	// EIP-2929 cold A). And the warm-warm cost of CALL A minus
	// CALL B should equal 100 (the absolute EIP-7702 warm-target
	// charge, paid in addition to EIP-2929 warm A).
	//
	// Note: the EIP-7702 charge is an *absolute* per-call cost on
	// T (2600 cold / 100 warm), not a swing. The cold→warm diff is
	// a swing of 2500, but the premium over a non-delegated call
	// is the full absolute charge.
	fmt.Println("\n[Test 3] H4 — delegation premium is absolute EIP-7702 charge (cold +2600, warm +100)")
	{
		var codeA, codeB []byte
		codeA = emitMeasureCall(codeA, A, 0xF1, 0)
		codeA = emitMeasureCall(codeA, A, 0xF1, 64)
		codeA = emitReturnMem(codeA, 128)

		codeB = emitMeasureCall(codeB, B, 0xF1, 0)
		codeB = emitMeasureCall(codeB, B, 0xF1, 64)
		codeB = emitReturnMem(codeB, 128)

		retA, _ := runScenario(codeA, 2_000_000)
		retB, _ := runScenario(codeB, 2_000_000)

		coldA := readU64(retA, 0) - readU64(retA, 32)
		warmA := readU64(retA, 64) - readU64(retA, 96)
		coldB := readU64(retB, 0) - readU64(retB, 32)
		warmB := readU64(retB, 64) - readU64(retB, 96)

		fmt.Printf("    delegated:    cold=%d  warm=%d\n", coldA, warmA)
		fmt.Printf("    non-delegated: cold=%d  warm=%d\n", coldB, warmB)
		fmt.Printf("    cold premium  = coldA − coldB = %d (expected 2600 = absolute EIP-7702 cold T)\n",
			coldA-coldB)
		fmt.Printf("    warm premium  = warmA − warmB = %d (expected 100 = absolute EIP-7702 warm T)\n",
			warmA-warmB)

		check("cold premium = 2600 (absolute EIP-7702 cold target charge)", coldA-coldB == 2600)
		check("warm premium = 100 (absolute EIP-7702 warm target charge)", warmA-warmB == 100)
	}

	// ───────────────────────────────────────────────────────────────
	// Test 4: F2.1 — EXTCODESIZE warms only A, not T.
	// ───────────────────────────────────────────────────────────────
	//
	// Sequence: EXTCODESIZE A, then CALL A. Per item #79,
	// EXTCODESIZE on a delegated EOA reads the designator without
	// resolving — so it warms A but not T. The CALL that follows
	// pays 0 (A warm) + 2600 (T cold) above the base.
	//
	// Compared to the cold-cold CALL A from Test 1, the EXTCODESIZE
	// path saves exactly 2500 on the CALL (the A cold→warm swing).
	fmt.Println("\n[Test 4] F2.1 — EXTCODESIZE A warms only A; CALL A still pays cold T")
	{
		// Reference scenario: cold-cold CALL A in isolation.
		var refCode []byte
		refCode = emitMeasureCall(refCode, A, 0xF1, 0)
		refCode = emitReturnMem(refCode, 64)
		refRet, _ := runScenario(refCode, 1_000_000)
		refColdCost := readU64(refRet, 0) - readU64(refRet, 32)

		// Probe scenario: EXTCODESIZE A (warms A), then CALL A.
		var probeCode []byte
		probeCode = emitMeasureExtcodesize(probeCode, A, 0)
		probeCode = emitMeasureCall(probeCode, A, 0xF1, 64)
		probeCode = emitReturnMem(probeCode, 128)
		probeRet, err := runScenario(probeCode, 2_000_000)
		check(fmt.Sprintf("scenario runs (err=%v)", err), err == nil)

		extcodesizeCost := readU64(probeRet, 0) - readU64(probeRet, 32)
		callCostAfterExtcode := readU64(probeRet, 64) - readU64(probeRet, 96)

		// EXTCODESIZE itself charges 2600 cold; our measurement
		// window adds 16 gas of bracket overhead (PUSH20 + POP +
		// the second GAS read + PUSH1 + MSTORE bookkeeping).
		fmt.Printf("    EXTCODESIZE A (cold) bracketed cost = %d (= 2600 charge + 16 overhead)\n",
			extcodesizeCost)
		fmt.Printf("    cold-cold CALL A cost = %d\n", refColdCost)
		fmt.Printf("    CALL A after EXTCODESIZE A cost = %d\n",
			callCostAfterExtcode)
		fmt.Printf("    saving from EXTCODESIZE pre-warming = %d (expected 2500 = A swing only)\n",
			refColdCost-callCostAfterExtcode)

		check("EXTCODESIZE A bracketed charge == 2616 (= 2600 EXTCODESIZE + 16 bracket)",
			extcodesizeCost == 2616)
		check("post-EXTCODESIZE CALL A is exactly 2500 cheaper than cold-cold CALL A (T still cold)",
			refColdCost-callCostAfterExtcode == 2500)
	}

	// ───────────────────────────────────────────────────────────────
	// Test 5: H3 — same cold→warm delta across all four call ops.
	// ───────────────────────────────────────────────────────────────
	//
	// For each of CALL (0xF1), CALLCODE (0xF2), DELEGATECALL (0xF4),
	// STATICCALL (0xFA), measure cold-cold then warm-warm in a
	// fresh scenario. The cold→warm delta must equal 5000 for all
	// four (= 2500 A + 2500 T cold/warm swings, regardless of opcode).
	fmt.Println("\n[Test 5] H3 — same cold→warm delta across all four call opcodes")
	type opEntry struct {
		name   string
		opcode byte
	}
	for _, op := range []opEntry{
		{"CALL", 0xF1},
		{"CALLCODE", 0xF2},
		{"DELEGATECALL", 0xF4},
		{"STATICCALL", 0xFA},
	} {
		var code []byte
		code = emitMeasureCall(code, A, op.opcode, 0)
		code = emitMeasureCall(code, A, op.opcode, 64)
		code = emitReturnMem(code, 128)

		ret, err := runScenario(code, 2_000_000)
		if err != nil || len(ret) != 128 {
			check(fmt.Sprintf("%s: scenario runs (err=%v)", op.name, err), false)
			continue
		}
		coldCost := readU64(ret, 0) - readU64(ret, 32)
		warmCost := readU64(ret, 64) - readU64(ret, 96)
		delta := coldCost - warmCost
		fmt.Printf("    %-12s  cold=%d  warm=%d  delta=%d\n",
			op.name, coldCost, warmCost, delta)
		check(fmt.Sprintf("%s cold→warm delta == 5000", op.name),
			delta == 5000)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
