// check_tstore_static_7702.go — empirical anchor for item #92's
// TSTORE-under-STATICCALL-through-7702 audit.
//
// Strategy: pre-deploy a target contract T whose runtime is
// `TSTORE(0, 0x42); STOP`. Pre-set EOA E with a 7702 delegation
// designator pointing at T. The test scaffold issues
// STATICCALL(E, ...). The 7702 resolver loads T's code; T's code
// runs in E's context with is_static=true; TSTORE's static check
// fires → returns to STATICCALL with status=0.
//
// The probe distinguishes:
//   * STATICCALL → 7702 → TSTORE → status = 0 (priority).
//   * STATICCALL → 7702 → TLOAD → status = 1 (TLOAD has no
//     static check; reads succeed).
//   * STATICCALL → 7702 → CALL → 7702 → TSTORE → still status = 0
//     (static flag inherited through nested CALL).
//   * CALL → 7702 → TSTORE → status = 1 (no static, write OK,
//     value lands in E's transient storage).
//   * STATICCALL → non-7702 → TSTORE → status = 0 (baseline).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/092/probe/check_tstore_static_7702.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	gtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
)

func newU64(v uint64) *uint64 { return &v }

func pragueChainConfig() *params.ChainConfig {
	zero := uint64(0)
	return &params.ChainConfig{
		ChainID:                 big.NewInt(1),
		HomesteadBlock:          new(big.Int),
		DAOForkBlock:            new(big.Int),
		EIP150Block:             new(big.Int),
		EIP155Block:             new(big.Int),
		EIP158Block:             new(big.Int),
		ByzantiumBlock:          new(big.Int),
		ConstantinopleBlock:     new(big.Int),
		PetersburgBlock:         new(big.Int),
		IstanbulBlock:           new(big.Int),
		MuirGlacierBlock:        new(big.Int),
		BerlinBlock:             new(big.Int),
		LondonBlock:             new(big.Int),
		TerminalTotalDifficulty: big.NewInt(0),
		ShanghaiTime:            &zero,
		CancunTime:              &zero,
		PragueTime:              newU64(0),
		OsakaTime:               newU64(0),
	}
}

func runFrame(code []byte, st *state.StateDB) ([]byte, *state.StateDB, error) {
	cfg := &runtime.Config{
		GasLimit:    1_000_000,
		Origin:      common.HexToAddress("0xcafe"),
		ChainConfig: pragueChainConfig(),
		State:       st,
		Time:        100,
		BlockNumber: big.NewInt(1),
		EVMConfig:   vm.Config{},
	}
	out, postState, err := runtime.Execute(code, nil, cfg)
	return out, postState, err
}

// staticCallScaffold builds bytecode that issues STATICCALL(target),
// then MSTOREs the call status at memory[0] and RETURNs 32 bytes.
// The returned word is 0 (failure) or 1 (success).
func staticCallScaffold(target common.Address) []byte {
	// STATICCALL pops: gas, to, argsOffset, argsLength, retOffset, retLength.
	// Push deepest first: retLen=0, retOff=0, argsLen=0, argsOff=0, to, gas.
	out := []byte{}
	out = append(out, 0x60, 0x00) // PUSH1 0 (retLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (retOff)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsLen)
	out = append(out, 0x60, 0x00) // PUSH1 0 (argsOff)
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a)       // GAS
	out = append(out, 0xfa)       // STATICCALL → status
	out = append(out, 0x60, 0x00) // PUSH1 0 (mstore offset)
	out = append(out, 0x52)       // MSTORE
	out = append(out, 0x60, 0x20) // PUSH1 32
	out = append(out, 0x60, 0x00)
	out = append(out, 0xf3) // RETURN
	return out
}

// callScaffold builds bytecode for CALL(target) (non-static).
func callScaffold(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x00) // retLen
	out = append(out, 0x60, 0x00) // retOff
	out = append(out, 0x60, 0x00) // argsLen
	out = append(out, 0x60, 0x00) // argsOff
	out = append(out, 0x60, 0x00) // value
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a, 0xf1) // GAS, CALL → status
	out = append(out, 0x60, 0x00, 0x52)
	out = append(out, 0x60, 0x20, 0x60, 0x00, 0xf3)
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

	addrE := common.HexToAddress("0x0000000000000000000000000000000000007777")
	addrE2 := common.HexToAddress("0x0000000000000000000000000000000000007778")
	addrT := common.HexToAddress("0x0000000000000000000000000000000000008888")
	addrT2 := common.HexToAddress("0x0000000000000000000000000000000000008889")
	addrR := common.HexToAddress("0x0000000000000000000000000000000000009999") // non-7702 contract

	// T's runtime: TSTORE(0, 0x42); STOP
	tCode := []byte{
		0x60, 0x42, // PUSH1 0x42
		0x60, 0x00, // PUSH1 0
		0x5d,       // TSTORE
		0x00,       // STOP
	}
	// T2's runtime: TLOAD(0); MSTORE(0); RETURN(0, 32)
	t2Code := []byte{
		0x60, 0x00, // PUSH1 0
		0x5c,       // TLOAD
		0x60, 0x00, // PUSH1 0
		0x52,       // MSTORE
		0x60, 0x20, 0x60, 0x00, 0xf3,
	}
	// R's runtime: same as T (TSTORE; STOP) — NOT delegated.
	rCode := tCode

	// ── T1.1 (priority): STATICCALL → 7702-E → TSTORE → status = 0 ─
	fmt.Println("[T1.1 priority] STATICCALL(E) where E delegates to T (TSTORE; STOP) → status = 0")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrT)
		st.SetCode(addrT, tCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrE)
		st.SetCode(addrE, gtypes.AddressToDelegation(addrT), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE, 1, tracing.NonceChangeUnspecified)

		out, post, err := runFrame(staticCallScaffold(addrE), st)
		status := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T1.1: outer succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.1 (priority): STATICCALL status = 0 (TSTORE WriteProtection-halted; got %v)",
			status),
			status.Sign() == 0)
		// Verify the TSTORE didn't actually write anything.
		key := common.BigToHash(big.NewInt(0))
		valE := post.GetTransientState(addrE, key)
		check(fmt.Sprintf("T1.1: E's transient[0] = 0 (write rolled back; got %x)", valE),
			valE == (common.Hash{}))
	}

	// ── N1 control: CALL → 7702-E → TSTORE → status = 1, write lands in E ─
	fmt.Println("\n[N1 control] CALL(E) (non-static) where E delegates to T → status = 1, transient[E, 0] = 0x42")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrT)
		st.SetCode(addrT, tCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrE)
		st.SetCode(addrE, gtypes.AddressToDelegation(addrT), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE, 1, tracing.NonceChangeUnspecified)

		out, post, err := runFrame(callScaffold(addrE), st)
		status := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("N1: outer succeeds (err=%v)", err), err == nil)
		check(fmt.Sprintf("N1: CALL status = 1 (got %v)", status), status.Sign() == 1)
		key := common.BigToHash(big.NewInt(0))
		valE := post.GetTransientState(addrE, key)
		valT := post.GetTransientState(addrT, key)
		check(fmt.Sprintf("N1: transient[E, 0] = 0x42 (TSTORE keys on executing-account E)"),
			valE[31] == 0x42 && valE[30] == 0x00)
		check(fmt.Sprintf("N1: transient[T, 0] = 0 (T's namespace untouched)"),
			valT == (common.Hash{}))
	}

	// ── T3.1: STATICCALL → 7702 → TLOAD → status = 1 ──────────
	fmt.Println("\n[T3.1] STATICCALL(E) → 7702 → TLOAD (no static check) → status = 1")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrT2)
		st.SetCode(addrT2, t2Code, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT2, 1, tracing.NonceChangeUnspecified)

		st.CreateAccount(addrE)
		st.SetCode(addrE, gtypes.AddressToDelegation(addrT2), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE, 1, tracing.NonceChangeUnspecified)

		out, _, err := runFrame(staticCallScaffold(addrE), st)
		status := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T3.1: STATICCALL status = 1 (TLOAD allowed in static; got %v)", status),
			err == nil && status.Sign() == 1)
	}

	// ── N4 baseline: STATICCALL → non-7702 contract → TSTORE → status = 0 ─
	fmt.Println("\n[N4 baseline] STATICCALL(R) where R is a plain contract with TSTORE → status = 0")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrR)
		st.SetCode(addrR, rCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrR, 1, tracing.NonceChangeUnspecified)

		out, _, err := runFrame(staticCallScaffold(addrR), st)
		status := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("N4: STATICCALL status = 0 (baseline TSTORE static check; got %v)", status),
			err == nil && status.Sign() == 0)
	}

	// ── T1.2 (priority): STATICCALL → 7702 → CALL → 7702 → TSTORE → status = 0 ─
	// Two-level chain: scaffold STATICCALLs E1 (delegated to T1).
	// T1's runtime issues CALL(E2) where E2 is delegated to T (TSTORE). The
	// inner CALL must inherit static; T's TSTORE must revert.
	fmt.Println("\n[T1.2 priority] STATICCALL(E1) → 7702→T1 (calls E2) → 7702→T (TSTORE) → static preserved")
	{
		// T1's runtime: CALL(E2) with retLen=0; if inner CALL fails (status=0),
		// T1 must propagate failure by triggering an INVALID/REVERT — otherwise
		// T1 returns success and we can't tell.
		// Strategy: T1 calls E2; T1 then ASSERTs status==1 by JUMPing to a
		// REVERT branch when status=0.
		// Simpler: T1 does CALL(E2); checks status; if status=0, REVERTs;
		// otherwise STOPs.
		// Bytecode (E2 is the on-stack arg):
		//   PUSH1 0 (retLen)    [16:0]
		//   PUSH1 0 (retOff)
		//   PUSH1 0 (argsLen)
		//   PUSH1 0 (argsOff)
		//   PUSH1 0 (value)
		//   PUSH20 E2
		//   GAS
		//   CALL                  → pushes status
		//   PUSH1 <jumpdestPC>    → conditional jump
		//   JUMPI                 → if status != 0, JUMP to STOP
		//   PUSH1 0 PUSH1 0 REVERT
		//   <jumpdestPC>: JUMPDEST STOP

		// Layout T1 bytecode bytes:
		// 0x60 0x00 (PUSH1 0 retLen)         [0..2]
		// 0x60 0x00 (PUSH1 0 retOff)         [2..4]
		// 0x60 0x00 (PUSH1 0 argsLen)        [4..6]
		// 0x60 0x00 (PUSH1 0 argsOff)        [6..8]
		// 0x60 0x00 (PUSH1 0 value)          [8..10]
		// 0x73 <E2 20 bytes>                 [10..31]
		// 0x5a (GAS)                          [31]
		// 0xf1 (CALL)                         [32]
		// 0x60 <jdest>                        [33..35]
		// 0x57 (JUMPI)                        [35]
		// 0x60 0x00                           [36..38]
		// 0x60 0x00                           [38..40]
		// 0xfd (REVERT)                       [40]
		// 0x5b (JUMPDEST) at [41]
		// 0x00 (STOP)                          [42]
		// Total: 43 bytes; JUMPDEST is at offset 41.
		t1Code := []byte{}
		t1Code = append(t1Code, 0x60, 0x00) // retLen
		t1Code = append(t1Code, 0x60, 0x00) // retOff
		t1Code = append(t1Code, 0x60, 0x00) // argsLen
		t1Code = append(t1Code, 0x60, 0x00) // argsOff
		t1Code = append(t1Code, 0x60, 0x00) // value
		t1Code = append(t1Code, 0x73)
		t1Code = append(t1Code, addrE2.Bytes()...)
		t1Code = append(t1Code, 0x5a)       // GAS
		t1Code = append(t1Code, 0xf1)       // CALL → status
		// The JUMPDEST will be placed; first compute the offset.
		// Calculating: header is 31 bytes (5×PUSH1 + PUSH20 = 5×2 + 21 = 31).
		// + GAS (1) = 32; CALL (1) = 33. Now at PC 33.
		// PUSH1 jdest (2 bytes) + JUMPI (1) = at PC 36.
		// PUSH1 0 (2) + PUSH1 0 (2) + REVERT (1) = at PC 41.
		// JUMPDEST at PC 41.
		// Hmm wait: 0x60 0x00 is bytes 36, 37 (PUSH1 0).
		// So: 33: PUSH1 ?dest (0x60 X), 35: JUMPI, 36: PUSH1 0 (0x60 0x00),
		// 38: PUSH1 0, 40: REVERT, 41: JUMPDEST, 42: STOP.
		t1Code = append(t1Code, 0x60, 41) // PUSH1 41 (jumpdest target)
		t1Code = append(t1Code, 0x57)     // JUMPI
		t1Code = append(t1Code, 0x60, 0x00, 0x60, 0x00, 0xfd) // PUSH1 0, PUSH1 0, REVERT
		t1Code = append(t1Code, 0x5b)     // JUMPDEST (at PC 41)
		t1Code = append(t1Code, 0x00)     // STOP

		// Verify offsets:
		if t1Code[41] != 0x5b {
			panic(fmt.Sprintf("expected JUMPDEST at offset 41, got 0x%02x; len=%d", t1Code[41], len(t1Code)))
		}

		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		// T (TSTORE)
		st.CreateAccount(addrT)
		st.SetCode(addrT, tCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT, 1, tracing.NonceChangeUnspecified)
		// T1 (delegates calls)
		// We use T2's address slot here for T1.
		st.CreateAccount(addrT2)
		st.SetCode(addrT2, t1Code, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT2, 1, tracing.NonceChangeUnspecified)
		// E1 → T1
		st.CreateAccount(addrE)
		st.SetCode(addrE, gtypes.AddressToDelegation(addrT2), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE, 1, tracing.NonceChangeUnspecified)
		// E2 → T (TSTORE)
		st.CreateAccount(addrE2)
		st.SetCode(addrE2, gtypes.AddressToDelegation(addrT), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE2, 1, tracing.NonceChangeUnspecified)

		// Scaffold: STATICCALL(E1).
		// If T1's CALL(E2) succeeds, T1 STOPs (STATICCALL returns 1).
		// If T1's CALL(E2) fails (= TSTORE blocked), T1 REVERTs (STATICCALL
		// returns 0).
		// Either way, we expect the inner TSTORE to FAIL → T1's CALL gets
		// status=0 → T1 REVERTs → outer STATICCALL returns 0.
		out, _, err := runFrame(staticCallScaffold(addrE), st)
		status := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T1.2 (priority): outer STATICCALL status = 0 (static preserved through 2-level CALL chain via 7702; got %v, err=%v)",
			status, err),
			err == nil && status.Sign() == 0)
	}

	// ── T1.3: STATICCALL → 7702 → DELEGATECALL → 7702 → TSTORE → status = 0 ─
	// Same as T1.2 but T1 uses DELEGATECALL instead of CALL. DELEGATECALL
	// inherits static. The inner TSTORE (executing in original E1's context
	// via two layers of identity preservation) should still fail.
	fmt.Println("\n[T1.3] STATICCALL(E1) → 7702→T1 (DELEGATECALL E2) → 7702→T (TSTORE) → static preserved")
	{
		// T1 with DELEGATECALL: same layout as T1.2 but with 0xf4 (DELEGATECALL)
		// instead of 0xf1 (CALL), and one less PUSH1 (no value arg for
		// DELEGATECALL).
		// DELEGATECALL pops: gas, addr, argsOffset, argsLength, retOffset, retLength.
		// Push: retLen, retOff, argsLen, argsOff, addr, gas. (No value.)
		t1Code := []byte{}
		t1Code = append(t1Code, 0x60, 0x00) // retLen
		t1Code = append(t1Code, 0x60, 0x00) // retOff
		t1Code = append(t1Code, 0x60, 0x00) // argsLen
		t1Code = append(t1Code, 0x60, 0x00) // argsOff
		t1Code = append(t1Code, 0x73)
		t1Code = append(t1Code, addrE2.Bytes()...)
		t1Code = append(t1Code, 0x5a) // GAS
		t1Code = append(t1Code, 0xf4) // DELEGATECALL → status
		// PC: 4×2(PUSH1 0) + 21(PUSH20+addr) + 1(GAS) + 1(DELEGATECALL) = 31.
		// PUSH1 ?dest (2), JUMPI (1) = at PC 34.
		// PUSH1 0 (2) + PUSH1 0 (2) + REVERT (1) = at PC 39.
		// JUMPDEST at PC 39, STOP at 40.
		t1Code = append(t1Code, 0x60, 39) // PUSH1 39
		t1Code = append(t1Code, 0x57)     // JUMPI
		t1Code = append(t1Code, 0x60, 0x00, 0x60, 0x00, 0xfd)
		t1Code = append(t1Code, 0x5b, 0x00)
		if t1Code[39] != 0x5b {
			panic(fmt.Sprintf("DELEGATECALL T1: expected JUMPDEST at 39, got 0x%02x; len=%d", t1Code[39], len(t1Code)))
		}

		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrT)
		st.SetCode(addrT, tCode, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrT2)
		st.SetCode(addrT2, t1Code, tracing.CodeChangeUnspecified)
		st.SetNonce(addrT2, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrE)
		st.SetCode(addrE, gtypes.AddressToDelegation(addrT2), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE, 1, tracing.NonceChangeUnspecified)
		st.CreateAccount(addrE2)
		st.SetCode(addrE2, gtypes.AddressToDelegation(addrT), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE2, 1, tracing.NonceChangeUnspecified)

		out, _, err := runFrame(staticCallScaffold(addrE), st)
		status := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T1.3: outer STATICCALL status = 0 (DELEGATECALL inherits static; got %v, err=%v)",
			status, err),
			err == nil && status.Sign() == 0)
	}

	// ── T2.5: STATICCALL → 7702-E pointing to itself (E→E) → INVALID halt ─
	fmt.Println("\n[T2.5] STATICCALL(E) where E delegates to itself → INVALID on 0xef byte → status = 0")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		st.CreateAccount(addrE)
		st.SetCode(addrE, gtypes.AddressToDelegation(addrE), tracing.CodeChangeUnspecified)
		st.SetNonce(addrE, 1, tracing.NonceChangeUnspecified)

		out, _, err := runFrame(staticCallScaffold(addrE), st)
		status := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("T2.5: STATICCALL status = 0 (one-hop, then INVALID on 0xef; got %v, err=%v)",
			status, err),
			err == nil && status.Sign() == 0)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
