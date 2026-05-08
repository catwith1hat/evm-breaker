// check_control_flow.go — empirical anchor for item #74's
// JUMP / JUMPI / JUMPDEST / PC / GAS audit.
//
// Drives geth's runtime.Execute (a thin wrapper over
// vm.EVM.Call) on the J1/J2/J3/J4 / I1/I2 / P1/P2 / G1/G2 / D1/D2
// bytecodes from the README, asserts both the gas cost and the
// success/InvalidJump/STOP outcome, and validates the constants
// listed in the H1 hypothesis.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/074/probe/check_control_flow.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

// runWithGas runs the bytecode under runtime.Execute with a tracer
// that captures gas consumed via OnTxEnd. Returns (gasUsed, err).
func runWithGas(code []byte, gasLimit uint64) (uint64, error) {
	var (
		gasUsed uint64
		txErr   error
	)
	cfg := &runtime.Config{
		GasLimit: gasLimit,
		Origin:   common.HexToAddress("0xcafe"),
		EVMConfig: vm.Config{
			Tracer: &tracing.Hooks{
				OnTxEnd: func(r *types.Receipt, err error) {
					gasUsed = r.GasUsed
					txErr = err
				},
			},
		},
	}
	_, _, err := runtime.Execute(code, nil, cfg)
	if txErr != nil {
		return gasUsed, txErr
	}
	return gasUsed, err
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

	// ── H1: gas constants ────────────────────────────────────────
	fmt.Println("[H1] static gas constants")
	check(fmt.Sprintf("vm.GasMidStep = 8 (JUMP) — got %d", vm.GasMidStep),
		vm.GasMidStep == 8)
	check(fmt.Sprintf("vm.GasSlowStep = 10 (JUMPI) — got %d", vm.GasSlowStep),
		vm.GasSlowStep == 10)
	check(fmt.Sprintf("vm.GasQuickStep = 2 (PC, GAS) — got %d", vm.GasQuickStep),
		vm.GasQuickStep == 2)
	check(fmt.Sprintf("params.JumpdestGas = 1 — got %d", params.JumpdestGas),
		params.JumpdestGas == 1)

	// ── H2: u256 → code-index saturation idioms equivalent ──────
	fmt.Println("\n[H2] u256 → code-index: 5 idioms agree on out-of-bounds verdict")
	for _, c := range []struct {
		name string
		v    *uint256.Int
	}{
		{"v=0", uint256.NewInt(0)},
		{"v=3", uint256.NewInt(3)},
		{"v=2^32-1", uint256.NewInt(0xFFFFFFFF)},
		{"v=2^32", new(uint256.Int).Lsh(uint256.NewInt(1), 32)},
		{"v=2^64-1", new(uint256.Int).SetUint64(0xFFFFFFFFFFFFFFFF)},
		{"v=2^64", new(uint256.Int).Lsh(uint256.NewInt(1), 64)},
		{"v=2^256-1",
			new(uint256.Int).Sub(new(uint256.Int), uint256.NewInt(1)).Add(
				new(uint256.Int), new(uint256.Int).Lsh(uint256.NewInt(1), 255)).Mul(
				new(uint256.Int), uint256.NewInt(2)).Sub(
				new(uint256.Int), uint256.NewInt(1))},
	} {
		// geth idiom: Uint64WithOverflow.
		_, gethOverflow := c.v.Uint64WithOverflow()
		gethOOB := gethOverflow || c.v.Uint64() >= 5 // for 5-byte code
		// revm/ethrex idiom: as_usize_saturated.
		var revmSat uint64
		if c.v.BitLen() > 64 {
			revmSat = ^uint64(0) // usize::MAX (on 64-bit platforms)
		} else {
			revmSat = c.v.Uint64()
		}
		revmOOB := revmSat >= 5
		// nethermind idiom: > int.MaxValue.
		nethermindOOB := c.v.BitLen() > 31 || c.v.Uint64() >= 5
		// besu idiom: dest.toInt() catches if > 4 bytes (after trim).
		// Bytes32 trimmed: if length > 4, throws → invalid.
		beTrimmed := c.v.Bytes() // already trimmed of leading zeros
		besuOOB := len(beTrimmed) > 4 || c.v.Uint64() >= 5

		// All four should agree (modulo "bigger than code"-ness).
		ok := gethOOB == revmOOB && revmOOB == nethermindOOB && nethermindOOB == besuOOB
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		checks++
		fmt.Printf("  %s  %s → geth=%v revm=%v nethermind=%v besu=%v (oob for code.len=5)\n",
			mark, c.name, gethOOB, revmOOB, nethermindOOB, besuOOB)
	}

	// ── J1: simplest forward jump ───────────────────────────────
	fmt.Println("\n[J1] PUSH1 0x03, JUMP, JUMPDEST, STOP — should consume 12 gas")
	{
		// PUSH1 = 3 gas, JUMP = 8, JUMPDEST = 1, STOP = 0; total = 12.
		code := []byte{0x60, 0x03, 0x56, 0x5b, 0x00}
		gas, err := runWithGas(code, 100_000)
		check(fmt.Sprintf("J1: gas used = 12 (got %d), err = %v", gas, err),
			gas == 12 && err == nil)
	}

	// ── J2: JUMP to target beyond code length ───────────────────
	fmt.Println("\n[J2] PUSH1 0x5B, JUMP, STOP — invalid jump (target=91 > len=4)")
	{
		code := []byte{0x60, 0x5b, 0x56, 0x00}
		gas, err := runWithGas(code, 100_000)
		check(fmt.Sprintf("J2: ErrInvalidJump (gas=%d err=%v)", gas, err),
			err != nil && err.Error() == vm.ErrInvalidJump.Error())
		// On invalid jump, all gas is consumed.
		check(fmt.Sprintf("J2: all gas consumed (gas=%d, want %d)", gas, uint64(100_000)),
			gas == 100_000)
	}

	// ── J3: u256::MAX target ────────────────────────────────────
	fmt.Println("\n[J3] PUSH32 0xFF…FF, JUMP, STOP — invalid jump (target = 2^256-1)")
	{
		// PUSH32 (0x7f) + 32 bytes 0xff + JUMP (0x56) + STOP (0x00).
		code := make([]byte, 0, 35)
		code = append(code, 0x7f)
		for i := 0; i < 32; i++ {
			code = append(code, 0xff)
		}
		code = append(code, 0x56, 0x00)
		gas, err := runWithGas(code, 100_000)
		check(fmt.Sprintf("J3: ErrInvalidJump (gas=%d err=%v)", gas, err),
			err != nil && err.Error() == vm.ErrInvalidJump.Error())
		check(fmt.Sprintf("J3: all gas consumed (gas=%d)", gas),
			gas == 100_000)
	}

	// ── J4: JUMP to byte inside PUSH-immediate region ───────────
	fmt.Println("\n[J4] PUSH1 0x01, JUMP, … — target=1 lies inside PUSH-immediate of preceding PUSH1 0x01")
	{
		// Layout: PUSH1 0x01, JUMP, JUMPDEST, STOP.
		// target = 1 = the IMMEDIATE byte of PUSH1, not the JUMP opcode at 2.
		// Even though code[1] = 0x01 (NOT 0x5b), the validJumpdest check
		// fires on "code[1] == JUMPDEST"? — no, code[1] = 0x01 ≠ 0x5b →
		// invalid jump.
		// To exercise the PUSH-immediate masking specifically, we craft:
		//   PUSH1 0x5b, JUMP, JUMPDEST, STOP
		// where target = 0x5b is in-immediate of the preceding PUSH1 — but
		// target=0x5b > code.len()=5 → out-of-bounds anyway. So J4 reduces
		// to "in-immediate JUMPDEST byte" via the canonical test:
		//   PUSH2 0x005B, JUMP, JUMPDEST, STOP
		// target = 0x005b = 91 > len = 6 → out-of-bounds.
		// To actually hit the masking code path, use PUSH32 with 0x5b
		// inside the immediate at offset 5, then JUMP, JUMPDEST, STOP:
		//   bytecode at offset 5 = 0x5b (data!), bytecode at offset 35 =
		//   real JUMPDEST.
		// We then PUSH the in-immediate index (5) as the jump target — it
		// must be rejected even though code[5] == 0x5b.
		// Code:  PUSH1 5, JUMP, [33 bytes of PUSH32 with 0x5b at index 4], JUMPDEST, STOP
		code := []byte{0x60, 0x05, 0x56}        // PUSH1 5, JUMP — target = 5
		code = append(code, 0x7f)               // PUSH32 at offset 3 (immediate spans 4..35)
		for i := 0; i < 32; i++ {
			code = append(code, 0x5b)           // 32 × 0x5b in immediate
		}
		code = append(code, 0x5b, 0x00)         // real JUMPDEST at offset 36, STOP at 37
		// target = 5 → byte at offset 5 IS 0x5b (data!), but PUSH-immediate
		// masking must reject this. Expect ErrInvalidJump.
		gas, err := runWithGas(code, 100_000)
		check(fmt.Sprintf("J4: PUSH-immediate masking — target=5 (byte=0x5b but in-immediate) rejected (gas=%d err=%v)", gas, err),
			err != nil && err.Error() == vm.ErrInvalidJump.Error())
		check(fmt.Sprintf("J4: all gas consumed (gas=%d)", gas),
			gas == 100_000)
	}

	// ── J4b: jump to legitimate JUMPDEST after PUSH32 succeeds ──
	fmt.Println("\n[J4b] same code, target = 36 (real JUMPDEST) — must succeed")
	{
		code := []byte{0x60, 0x24, 0x56} // PUSH1 36, JUMP — target = 36
		code = append(code, 0x7f)
		for i := 0; i < 32; i++ {
			code = append(code, 0x5b)
		}
		code = append(code, 0x5b, 0x00) // real JUMPDEST + STOP
		gas, err := runWithGas(code, 100_000)
		// PUSH1 (3) + JUMP (8) + JUMPDEST (1) = 12 gas, then STOP.
		check(fmt.Sprintf("J4b: success, gas = 12 (got %d, err=%v)", gas, err),
			gas == 12 && err == nil)
	}

	// ── I1: JUMPI taken with non-zero condition ─────────────────
	fmt.Println("\n[I1] JUMPI taken: PUSH1 1, PUSH1 6, JUMPI, STOP, JUMPDEST, STOP — 17 gas")
	{
		code := []byte{0x60, 0x01, 0x60, 0x06, 0x57, 0x00, 0x5b, 0x00}
		gas, err := runWithGas(code, 100_000)
		// 3 + 3 + 10 + 1 = 17. The first STOP at offset 5 is skipped.
		check(fmt.Sprintf("I1: gas = 17 (got %d, err=%v)", gas, err),
			gas == 17 && err == nil)
	}

	// ── I2: JUMPI not taken with zero condition ─────────────────
	fmt.Println("\n[I2] JUMPI not-taken: PUSH1 0, PUSH1 6, JUMPI, STOP, … — 16 gas")
	{
		code := []byte{0x60, 0x00, 0x60, 0x06, 0x57, 0x00, 0x5b, 0x00}
		gas, err := runWithGas(code, 100_000)
		// 3 + 3 + 10 = 16.
		check(fmt.Sprintf("I2: gas = 16 (got %d, err=%v)", gas, err),
			gas == 16 && err == nil)
	}

	// ── P1: PC at code start ───────────────────────────────────
	fmt.Println("\n[P1] PC, STOP — pushes 0 (PC opcode at offset 0)")
	{
		// Wrap so we can observe via RETURN: PC, PUSH1 0, MSTORE, PUSH1 32, PUSH1 0, RETURN.
		code := []byte{
			0x58,             // PC (pushes 0)
			0x60, 0x00,       // PUSH1 0
			0x52,             // MSTORE
			0x60, 0x20,       // PUSH1 32
			0x60, 0x00,       // PUSH1 0
			0xf3,             // RETURN
		}
		ret, _, err := runtime.Execute(code, nil, &runtime.Config{
			GasLimit: 100_000,
			Origin:   common.HexToAddress("0xcafe"),
		})
		// Expect 32 bytes of zero (PC pushed 0).
		check(fmt.Sprintf("P1: RETURN(0…0) (err=%v)", err),
			err == nil && len(ret) == 32 && new(big.Int).SetBytes(ret).Sign() == 0)
	}

	// ── P2: PC after PUSH-POP setup ─────────────────────────────
	fmt.Println("\n[P2] PUSH1 0, POP, PC, … — pushes 3")
	{
		code := []byte{
			0x60, 0x00,       // PUSH1 0   @0,1
			0x50,             // POP       @2
			0x58,             // PC        @3 — pushes 3
			0x60, 0x00,       // PUSH1 0   @4,5
			0x52,             // MSTORE    @6
			0x60, 0x20,       // PUSH1 32  @7,8
			0x60, 0x00,       // PUSH1 0   @9,10
			0xf3,             // RETURN    @11
		}
		ret, _, err := runtime.Execute(code, nil, &runtime.Config{
			GasLimit: 100_000,
			Origin:   common.HexToAddress("0xcafe"),
		})
		val := new(big.Int).SetBytes(ret)
		check(fmt.Sprintf("P2: RETURN(3) — got %d (err=%v)", val.Int64(), err),
			err == nil && val.Int64() == 3)
	}

	// ── G1: GAS at code start with limit=100,000 ───────────────
	fmt.Println("\n[G1] GAS, STOP — pushes gasLimit-2 (i.e. 99998 for limit=100000)")
	{
		code := []byte{
			0x5a,             // GAS
			0x60, 0x00,       // PUSH1 0
			0x52,             // MSTORE
			0x60, 0x20,       // PUSH1 32
			0x60, 0x00,       // PUSH1 0
			0xf3,             // RETURN
		}
		ret, _, err := runtime.Execute(code, nil, &runtime.Config{
			GasLimit: 100_000,
			Origin:   common.HexToAddress("0xcafe"),
		})
		val := new(big.Int).SetBytes(ret)
		// Expected: 100000 - 2 = 99998 (after GAS opcode's own 2-gas charge).
		check(fmt.Sprintf("G1: RETURN(99998) — got %d (err=%v)", val.Int64(), err),
			err == nil && val.Int64() == 99998)
	}

	// ── G2: back-to-back GAS ───────────────────────────────────
	fmt.Println("\n[G2] GAS, GAS, … — second GAS pushes first-GAS-result minus 2")
	{
		// GAS, GAS, MSTORE (writes second GAS at offset of first GAS),
		// MSTORE wants offset on top, value below. Stack after two GAS:
		//   [gas1_pushed_first, gas2_pushed_second]  (top is gas2)
		// But MSTORE expects (offset, value) with offset on top. Let's
		// just store the second GAS push by rearranging: GAS, PUSH1 0, MSTORE.
		// Actually we want to verify gas2 = gas1 - 2. Easiest path:
		//   GAS — push X1
		//   GAS — push X2 (where X2 = X1 - 2)
		//   PUSH1 0
		//   MSTORE — stores X2 at offset 0
		//   PUSH1 32, PUSH1 0, RETURN
		code := []byte{
			0x5a,             // GAS — pushes gas1 = limit - 2
			0x5a,             // GAS — pushes gas2 = gas1 - 2 = limit - 4
			0x60, 0x00,       // PUSH1 0
			0x52,             // MSTORE — stores gas2 at offset 0 (the value just before offset on stack); pops [0, gas2]
			0x60, 0x20,       // PUSH1 32
			0x60, 0x00,       // PUSH1 0
			0xf3,             // RETURN
		}
		ret, _, err := runtime.Execute(code, nil, &runtime.Config{
			GasLimit: 100_000,
			Origin:   common.HexToAddress("0xcafe"),
		})
		val := new(big.Int).SetBytes(ret)
		// After two GAS: gas2 = 100000 - 4 = 99996.
		check(fmt.Sprintf("G2: RETURN(99996) — got %d (err=%v)", val.Int64(), err),
			err == nil && val.Int64() == 99996)
	}

	// ── D1: empty code ─────────────────────────────────────────
	fmt.Println("\n[D1] empty code — immediate STOP-equivalent, no gas consumed for ops")
	{
		gas, err := runWithGas([]byte{}, 100_000)
		check(fmt.Sprintf("D1: empty code → no error, gas=0 (got gas=%d, err=%v)", gas, err),
			err == nil && gas == 0)
	}

	// ── D2: code ending in truncated PUSH32 ────────────────────
	fmt.Println("\n[D2] PUSH32 0xFF 0xFF — truncated immediate, then implicit STOP")
	{
		code := []byte{0x7f, 0xff, 0xff}
		gas, err := runWithGas(code, 100_000)
		// PUSH32 reads its 32-byte immediate (zero-padded to 30 zero
		// bytes). Then PC advances past the end → implicit STOP. Cost:
		// just the PUSH32's 3 gas.
		check(fmt.Sprintf("D2: PUSH32-then-implicit-STOP, gas = 3 (got %d, err=%v)", gas, err),
			gas == 3 && err == nil)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
