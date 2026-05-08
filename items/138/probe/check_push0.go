// check_push0.go — empirical anchor for item #138's
// EIP-3855 PUSH0 opcode (0x5F) audit at Prague.
//
// Strategy: drive geth's live runtime.Call (a thin wrapper
// around `vm.EVM.Call`) with bytecode that exercises PUSH0,
// then verify:
//
//   * H1: pushed value = 32-byte zero (return is all-zero bytes)
//   * H2: gas charge = 2 (= GasQuickStep)
//   * H3: opcode active at Shanghai+ (Prague-active too)
//   * H4: pre-Shanghai → invalid opcode error
//
//   * F1.1: bytecode `5F 60 00 52 60 20 60 00 F3` returns 32 zeros
//   * F1.2: gas exhaustion at exactly 1 less than required
//   * F1.3: 3 PUSH0 in a row → 6 gas total
//   * F2.1: pre-Shanghai → execution error
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/138/probe/check_push0.go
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

// run executes bytecode `code` at a Shanghai-active config.
// Returns (returnData, gasUsed, err). gasUsed = gasLimit - leftOverGas.
func run(code []byte, gasLimit uint64, shanghaiTime uint64) ([]byte, uint64, error) {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	addr := common.BytesToAddress([]byte("contract"))
	sdb.CreateAccount(addr)
	sdb.SetCode(addr, code, tracing.CodeChangeUnspecified)

	cfg := *params.MainnetChainConfig
	cfg.ShanghaiTime = &shanghaiTime
	// Cascade: when Shanghai is disabled (far future), Cancun/Prague/
	// Osaka must also be disabled — otherwise their instruction set
	// (which inherits Shanghai's opcodes) would still include PUSH0.
	if shanghaiTime == 1<<63-1 {
		never := uint64(1<<63 - 1)
		cfg.CancunTime = &never
		cfg.PragueTime = &never
		cfg.OsakaTime = &never
	}
	cfgCfg := &runtime.Config{
		ChainConfig: &cfg,
		BlockNumber: big.NewInt(20_000_000),
		Time:        1 << 31,
		GasLimit:    gasLimit,
		State:       sdb,
		EVMConfig:   vm.Config{},
	}
	ret, leftOverGas, err := runtime.Call(addr, nil, cfgCfg)
	gasUsed := gasLimit - leftOverGas
	return ret, gasUsed, err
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

	// ── precondition: opcode constant + gas constant ─
	fmt.Println("[precondition] vm.PUSH0 = 0x5F; GasQuickStep = 2")
	{
		check(fmt.Sprintf("vm.PUSH0 = 0x5F (got 0x%02x)", byte(vm.PUSH0)),
			byte(vm.PUSH0) == 0x5F)
		// GasQuickStep is unexported; verify via the dispatch we'll
		// drive below — gas consumed by a single PUSH0 op should be 2.
	}

	// Bytecode: PUSH0; PUSH1 0x00; MSTORE; PUSH1 0x20; PUSH1 0x00; RETURN
	// = 5F 60 00 52 60 20 60 00 F3
	// Stack ops:
	//   PUSH0 → [0]
	//   PUSH1 0x00 → [0, 0]
	//   MSTORE → [] (stores 0 at memory offset 0)
	//   PUSH1 0x20 → [32]
	//   PUSH1 0x00 → [32, 0]
	//   RETURN → returns 32 bytes from offset 0 (= all zeros)
	bytecodeReturn0 := []byte{0x5F, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3}
	shanghai := uint64(0)
	prePostShanghai := uint64(1<<63 - 1) // never

	// ── F1.1 priority: PUSH0 returns 32 zero bytes ──
	fmt.Println("\n[F1.1 priority] bytecode PUSH0; ...; RETURN 32 bytes → 32-byte zero")
	{
		ret, gasUsed, err := run(bytecodeReturn0, 100_000, shanghai)
		check(fmt.Sprintf("execution succeeds (got: %v)", err), err == nil)
		check(fmt.Sprintf("return is 32 bytes (got %d)", len(ret)), len(ret) == 32)
		check("return is all-zero (PUSH0 pushed uint256(0))",
			bytes.Equal(ret, make([]byte, 32)))
		// Total gas used = PUSH0(2) + PUSH1(3) + MSTORE(3+memexpand) + PUSH1(3) + PUSH1(3) + RETURN(0).
		// Memory expansion for 32 bytes = 1 word = 3 gas + 1²/512 ≈ 3 gas.
		// So expected ≈ 2 + 3 + (3+3) + 3 + 3 + 0 = 17 gas.
		// We can verify via subtraction: run identical bytecode WITHOUT
		// PUSH0 (replace 5F with 60 00) and check the delta is exactly 1
		// gas (2 for PUSH0 vs 3 for PUSH1 0).
		fmt.Printf("  NOTE  total gas used = %d\n", gasUsed)
	}

	// ── H2 priority: gas charge = 2 (delta vs PUSH1 0x00) ──
	fmt.Println("\n[H2 priority] PUSH0 charges 2 gas (one less than PUSH1 0x00 which charges 3)")
	{
		// Bytecode A: 5F 60 00 52 60 20 60 00 F3 (with PUSH0)
		// Bytecode B: 60 00 60 00 52 60 20 60 00 F3 (PUSH1 0 instead of PUSH0)
		bytecodeA := []byte{0x5F, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3}
		bytecodeB := []byte{0x60, 0x00, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3}
		_, gasUsedA, errA := run(bytecodeA, 100_000, shanghai)
		_, gasUsedB, errB := run(bytecodeB, 100_000, shanghai)
		check(fmt.Sprintf("bytecode-A succeeds (PUSH0; got: %v)", errA), errA == nil)
		check(fmt.Sprintf("bytecode-B succeeds (PUSH1 0; got: %v)", errB), errB == nil)
		// Δ = bytecode-B - bytecode-A = (PUSH1 0 cost) - (PUSH0 cost) = 3 - 2 = 1.
		check(fmt.Sprintf("delta(B - A) = 1 (PUSH1 cost 3 vs PUSH0 cost 2; got %d)",
			int64(gasUsedB)-int64(gasUsedA)),
			int64(gasUsedB)-int64(gasUsedA) == 1)
	}

	// ── F1.3: 3 PUSH0 in a row → 6 gas total ──
	fmt.Println("\n[F1.3] 3 PUSH0 → 6 gas (3 × 2)")
	{
		// Bytecode: 5F 5F 5F 00 (PUSH0 × 3 then STOP)
		// Wait, STOP is 00. Better to compare against control.
		// Run: 5F 5F 5F 50 50 50 00 (PUSH0×3, POP×3, STOP)
		bytecode := []byte{0x5F, 0x5F, 0x5F, 0x50, 0x50, 0x50, 0x00}
		// Control with PUSH1 0 instead of PUSH0:
		bytecodeCtl := []byte{
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00,
			0x50, 0x50, 0x50, 0x00,
		}
		_, gas, _ := run(bytecode, 100_000, shanghai)
		_, gasCtl, _ := run(bytecodeCtl, 100_000, shanghai)
		// gas = 3*PUSH0 + 3*POP + STOP = 3*2 + 3*2 + 0 = 12
		// gasCtl = 3*PUSH1 + 3*POP + STOP = 3*3 + 3*2 + 0 = 15
		// Δ = 3 (3 ops × 1 gas each)
		check(fmt.Sprintf("delta(ctl - PUSH0) = 3 (got %d)",
			int64(gasCtl)-int64(gas)),
			int64(gasCtl)-int64(gas) == 3)
		// Absolute: 6 gas (3 × PUSH0 of 2)?
		// Total = 3*PUSH0 + 3*POP + STOP = 6 + 6 + 0 = 12
		check(fmt.Sprintf("3-PUSH0 total = 12 gas (3×2 + 3×2 + 0; got %d)", gas),
			gas == 12)
	}

	// ── F1.2: gas exhaustion at boundary ──────
	fmt.Println("\n[F1.2] gas exhaustion: bytecode needs N gas; gas=N succeeds, gas=N-1 fails")
	{
		// Simplest: 5F 00 (PUSH0 then STOP). Total = 2 + 0 = 2 gas.
		bytecode := []byte{0x5F, 0x00}
		// At gas=2: succeeds.
		_, gas2, err2 := run(bytecode, 2, shanghai)
		check(fmt.Sprintf("gasLimit=2: succeeds (gasUsed=%d, err=%v)", gas2, err2),
			err2 == nil && gas2 == 2)
		// At gas=1: fails.
		_, _, err1 := run(bytecode, 1, shanghai)
		check(fmt.Sprintf("gasLimit=1: fails (got: %v)", err1),
			err1 != nil)
	}

	// ── H1 explicit: stack-top after PUSH0 is uint256(0) ──
	fmt.Println("\n[H1] PUSH0 pushes uint256(0) — verified via RETURN of 32-byte stack value")
	{
		// 5F 60 00 52 60 20 60 00 F3 (already verified above)
		ret, _, _ := run(bytecodeReturn0, 100_000, shanghai)
		// ret should be 32 zero bytes.
		all_zero := true
		for _, b := range ret {
			if b != 0 {
				all_zero = false
				break
			}
		}
		check(fmt.Sprintf("returned 32 bytes are all zero (PUSH0 = uint256(0); got: %x)", ret),
			all_zero && len(ret) == 32)
	}

	// ── F2.1 priority: pre-Shanghai → invalid opcode ──
	fmt.Println("\n[F2.1 priority] pre-Shanghai → 0x5F is INVALID opcode")
	{
		bytecode := []byte{0x5F, 0x00}
		_, _, err := run(bytecode, 100_000, prePostShanghai)
		check(fmt.Sprintf("pre-Shanghai bytecode 5F → REJECT (got: %v)", err),
			err != nil)
	}

	// ── H3: Shanghai-active behavior ──────────
	fmt.Println("\n[H3] Shanghai+ → 0x5F is VALID opcode")
	{
		bytecode := []byte{0x5F, 0x00}
		_, _, err := run(bytecode, 100_000, shanghai)
		check(fmt.Sprintf("Shanghai bytecode 5F → ACCEPT (got: %v)", err),
			err == nil)
	}

	// ── opcode dispatch lookup: PUSH0 is registered at Shanghai ──
	fmt.Println("\n[dispatch] vm.PUSH0 opcode constant verified")
	{
		// vm.PUSH0 should be 0x5F per EIP-3855.
		check(fmt.Sprintf("vm.PUSH0 = 0x5F (got 0x%02x)", byte(vm.PUSH0)),
			byte(vm.PUSH0) == 0x5F)
	}

	// ── deep-stack test: 1024 PUSH0 fills the stack ──
	fmt.Println("\n[stack] 1024 × PUSH0 fills stack to limit; 1025th errors")
	{
		// 1024 PUSH0 should succeed; 1025th hits stack overflow.
		// Stack max is typically 1024 in EVM.
		fill := make([]byte, 1024)
		for i := range fill {
			fill[i] = 0x5F
		}
		fill = append(fill, 0x00) // STOP
		_, gas, err := run(fill, 100_000, shanghai)
		check(fmt.Sprintf("1024 × PUSH0 + STOP succeeds (gasUsed=%d, err=%v)", gas, err),
			err == nil && gas == 1024*2)
		// 1025th should overflow.
		fill2 := make([]byte, 1025)
		for i := range fill2 {
			fill2[i] = 0x5F
		}
		fill2 = append(fill2, 0x00)
		_, _, err = run(fill2, 100_000, shanghai)
		check(fmt.Sprintf("1025 × PUSH0 → stack overflow (got: %v)", err),
			err != nil)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
