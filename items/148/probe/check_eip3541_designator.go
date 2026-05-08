// check_eip3541_designator.go — empirical anchor for item
// #148's EIP-3541 (London) vs EIP-7702 (Prague) designator
// coexistence audit.
//
// Strategy:
//   - F1.1/F1.3/F2.4: deploy initcode that returns various
//     0xEF-prefixed runtime payloads. All must fail with
//     ErrInvalidCode at Prague.
//   - F1.4/F2.3: deploy initcode that returns benign payloads.
//     All must succeed.
//   - F2.1: after a failed designator-spoof deployment, the
//     target address has empty code; CALL to it returns success
//     with empty return data (no delegation resolution).
//   - H3: directly state.SetCode the designator (simulating the
//     auth-processing path) — must succeed and yield delegated
//     EOA semantics on subsequent CALL.
//   - F3.1: pre-London config (LondonBlock far in the future)
//     accepts 0xEF-prefixed deployments (legacy behaviour).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/148/probe/check_eip3541_designator.go
package main

import (
	"bytes"
	"errors"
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
	"github.com/holiman/uint256"
)

// makeInitcode wraps `runtime` in a constructor that copies
// bytes [12 .. 12+n) to memory and RETURNs them as the new
// contract's runtime code. Only valid for len(runtime) <= 255.
//
//	60 n          PUSH1 n    (size, for the final RETURN)
//	60 0c         PUSH1 12   (codeOffset; runtime starts at byte 12)
//	60 00         PUSH1 0    (memOffset)
//	39            CODECOPY
//	60 n          PUSH1 n    (size, for RETURN)
//	60 00         PUSH1 0    (memOffset)
//	F3            RETURN
//	... runtime bytes ...
func makeInitcode(runtime []byte) []byte {
	n := len(runtime)
	if n == 0 {
		// Special case: return nothing.
		return []byte{0x60, 0x00, 0x60, 0x00, 0xF3}
	}
	if n > 255 {
		panic("runtime > 255 not supported")
	}
	prefix := []byte{
		0x60, byte(n), // PUSH1 n
		0x60, 0x0c, // PUSH1 12
		0x60, 0x00, // PUSH1 0
		0x39,          // CODECOPY
		0x60, byte(n), // PUSH1 n
		0x60, 0x00, // PUSH1 0
		0xF3, // RETURN
	}
	return append(prefix, runtime...)
}

// freshState returns a fresh in-memory StateDB with `from`
// pre-funded so it can pay gas for tx-style entry.
func freshState(from common.Address) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	sdb.CreateAccount(from)
	sdb.AddBalance(from, uint256.NewInt(1_000_000_000_000_000_000), tracing.BalanceChangeUnspecified)
	return sdb
}

func pragueConfig() *params.ChainConfig {
	pragueTime := uint64(0)
	cfg := *params.MainnetChainConfig
	cfg.PragueTime = &pragueTime
	return &cfg
}

func preLondonConfig() *params.ChainConfig {
	// Berlin active, London not yet (LondonBlock = max). All
	// post-London EIPs (incl. 3541) are gated off.
	cfg := *params.MainnetChainConfig
	cfg.LondonBlock = new(big.Int).SetUint64(1_000_000_000_000)
	cfg.ArrowGlacierBlock = nil
	cfg.GrayGlacierBlock = nil
	cfg.MergeNetsplitBlock = nil
	cfg.ShanghaiTime = nil
	cfg.CancunTime = nil
	cfg.PragueTime = nil
	cfg.OsakaTime = nil
	return &cfg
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

	from := common.BytesToAddress([]byte("deployer"))
	target := common.HexToAddress("0x000000000000000000000000000000000000bbbb")
	designator := types.AddressToDelegation(target) // 23 bytes 0xef0100||target

	// ───────────────────────────────────────────────────────────────
	// F1.1: CREATE returning 0xef0100-prefixed (designator-shaped)
	// runtime — must fail.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("[F1.1] CREATE returning 0xef0100||target (designator-shaped) — must fail")
	{
		sdb := freshState(from)
		initcode := makeInitcode(designator)
		_, addr, _, err := runtime.Create(initcode, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			Origin:      from,
			State:       sdb,
			EVMConfig:   vm.Config{},
		})
		fmt.Printf("    err = %v (expected ErrInvalidCode)\n", err)
		check("err == ErrInvalidCode", errors.Is(err, vm.ErrInvalidCode))
		// Address should have empty code (deployment failed).
		check(fmt.Sprintf("contract address has empty code (got len=%d)",
			len(sdb.GetCode(addr))),
			len(sdb.GetCode(addr)) == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F1.3: CREATE returning 0xef00-prefixed (EOF magic) — must fail.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.3] CREATE returning 0xef00..-prefixed (EOF magic) runtime — must fail")
	{
		sdb := freshState(from)
		eof := []byte{0xef, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05}
		_, _, _, err := runtime.Create(makeInitcode(eof), &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			Origin:      from,
			State:       sdb,
		})
		fmt.Printf("    err = %v\n", err)
		check("err == ErrInvalidCode (any 0xEF prefix rejected)",
			errors.Is(err, vm.ErrInvalidCode))
	}

	// ───────────────────────────────────────────────────────────────
	// F2.4: CREATE returning a single 0xEF byte — must fail.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.4] CREATE returning single byte 0xEF — must fail")
	{
		sdb := freshState(from)
		_, _, _, err := runtime.Create(makeInitcode([]byte{0xef}), &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			Origin:      from,
			State:       sdb,
		})
		check("err == ErrInvalidCode (single 0xEF rejected)",
			errors.Is(err, vm.ErrInvalidCode))
	}

	// ───────────────────────────────────────────────────────────────
	// F1.4: CREATE returning ordinary 0x60-prefixed code — succeeds.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.4] CREATE returning normal 0x60..-prefixed code — must succeed")
	{
		sdb := freshState(from)
		normal := []byte{0x60, 0x00, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3}
		code, addr, _, err := runtime.Create(makeInitcode(normal), &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			Origin:      from,
			State:       sdb,
		})
		check(fmt.Sprintf("err == nil (got %v)", err), err == nil)
		check(fmt.Sprintf("returned code matches input (got %x; want %x)",
			code, normal), bytes.Equal(code, normal))
		check(fmt.Sprintf("contract address has expected code (got len=%d)",
			len(sdb.GetCode(addr))), bytes.Equal(sdb.GetCode(addr), normal))
	}

	// ───────────────────────────────────────────────────────────────
	// F2.3: CREATE returning empty runtime — succeeds.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.3] CREATE returning empty bytecode — must succeed (no first byte)")
	{
		sdb := freshState(from)
		_, _, _, err := runtime.Create(makeInitcode(nil), &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			Origin:      from,
			State:       sdb,
		})
		check(fmt.Sprintf("err == nil (got %v)", err), err == nil)
	}

	// ───────────────────────────────────────────────────────────────
	// F2.1: designator-spoof attack neutralised.
	// ───────────────────────────────────────────────────────────────
	//
	// After the failed F1.1 deployment, CALL on the would-be
	// contract address must return success=true with empty return
	// data — there is no delegation to resolve because the address
	// has no code. This proves the EXTCODE* surface (item #79) +
	// EIP-3541 deployment block + EIP-7702 dispatcher compose
	// without leaving a spoof window.
	fmt.Println("\n[F2.1] designator-spoof attack neutralised end-to-end")
	{
		sdb := freshState(from)
		// 1) Attempt to deploy `0xef0100||target` runtime.
		_, addr, _, err := runtime.Create(makeInitcode(designator),
			&runtime.Config{
				ChainConfig: pragueConfig(),
				BlockNumber: big.NewInt(20_000_000),
				Time:        1 << 31,
				GasLimit:    1_000_000,
				Origin:      from,
				State:       sdb,
			})
		check("deploy failed with ErrInvalidCode",
			errors.Is(err, vm.ErrInvalidCode))
		check(fmt.Sprintf("address has no code (len=%d)", len(sdb.GetCode(addr))),
			len(sdb.GetCode(addr)) == 0)

		// 2) Plant a victim contract at `target` so the dispatcher
		//    *could* execute something if a delegation were forged.
		//    The contract returns 0xDEADBEEF if invoked — its
		//    presence in the return-buffer would prove the spoof
		//    succeeded.
		victim := []byte{
			0x7f, 0xde, 0xad, 0xbe, 0xef,
			0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
			0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3,
		}
		sdb.CreateAccount(target)
		sdb.SetCode(target, victim, tracing.CodeChangeUnspecified)

		// 3) Caller bytecode: CALL `addr` with 32-byte retbuf;
		//    return mem[0..32].
		callerCode := []byte{
			0x60, 0x20, 0x60, 0x00, // PUSH1 32; PUSH1 0   retSize, retOffset
			0x60, 0x00, 0x60, 0x00, // PUSH1 0; PUSH1 0    argsSize, argsOffset
			0x60, 0x00, // PUSH1 0             value
			0x73,
		}
		callerCode = append(callerCode, addr.Bytes()...)
		callerCode = append(callerCode, 0x62, 0x10, 0x00, 0x00) // PUSH3 gas
		callerCode = append(callerCode, 0xF1)                   // CALL
		callerCode = append(callerCode, 0x50)                   // POP
		callerCode = append(callerCode, 0x60, 0x20, 0x60, 0x00, 0xF3) // RETURN 32

		caller := common.BytesToAddress([]byte("spoofcaller"))
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		ret, _, callErr := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("outer CALL succeeds (err=%v)", callErr), callErr == nil)
		// The CALL to `addr` (empty code) returns success with no
		// data; mem[0..32] is unwritten = all zeroes.
		zero := make([]byte, 32)
		check(fmt.Sprintf("return buffer is all zeroes (no spoofed delegation; got %x)", ret),
			bytes.Equal(ret, zero))
	}

	// ───────────────────────────────────────────────────────────────
	// H3: state.SetCode with designator bypasses EIP-3541.
	// ───────────────────────────────────────────────────────────────
	//
	// Auth-processing in geth uses sdb.SetCode directly — it does
	// not invoke the deployment validator. Verify that:
	//   * SetCode(A, designator) succeeds (no error path involved).
	//   * GetCode(A) == designator (23-byte 0xef0100||target).
	//   * CALL A actually performs delegation resolution: the
	//     victim's code at `target` runs and returns 0xDEADBEEF.
	//
	// This contrasts F2.1: same designator bytes, written via
	// the auth-processing path (here: directly), produce the
	// EIP-7702 semantics. Going through CREATE was blocked.
	fmt.Println("\n[H3] state.SetCode(A, designator) bypasses EIP-3541 — delegation resolves")
	{
		sdb := freshState(from)
		A := common.HexToAddress("0x000000000000000000000000000000000000aaaa")
		// Plant the victim/target.
		victim := []byte{
			0x7f, 0xde, 0xad, 0xbe, 0xef,
			0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
			0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3,
		}
		sdb.CreateAccount(target)
		sdb.SetCode(target, victim, tracing.CodeChangeUnspecified)
		// Auth-processing path: write designator directly.
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, designator, tracing.CodeChangeAuthorization)

		check(fmt.Sprintf("GetCode(A) is the 23-byte designator (got len=%d)",
			len(sdb.GetCode(A))), bytes.Equal(sdb.GetCode(A), designator))

		// Caller: CALL A with 32-byte retbuf; RETURN it.
		callerCode := []byte{
			0x60, 0x20, 0x60, 0x00,
			0x60, 0x00, 0x60, 0x00,
			0x60, 0x00, 0x73,
		}
		callerCode = append(callerCode, A.Bytes()...)
		callerCode = append(callerCode, 0x62, 0x10, 0x00, 0x00, 0xF1, 0x50,
			0x60, 0x20, 0x60, 0x00, 0xF3)

		caller := common.BytesToAddress([]byte("authcaller"))
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("outer CALL succeeds (err=%v)", err), err == nil)
		// Expect the high-32-byte return = 0xDEADBEEF padded.
		want := make([]byte, 32)
		want[0], want[1], want[2], want[3] = 0xde, 0xad, 0xbe, 0xef
		check(fmt.Sprintf("victim's 0xDEADBEEF surfaced via delegation (got %x)", ret),
			bytes.Equal(ret, want))
	}

	// ───────────────────────────────────────────────────────────────
	// F3.1: pre-London (LondonBlock far in the future) — 0xEF
	// runtime accepted (legacy behaviour).
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F3.1] pre-London config: 0xEF-prefixed CREATE accepted (legacy)")
	{
		sdb := freshState(from)
		code, _, _, err := runtime.Create(makeInitcode(designator),
			&runtime.Config{
				ChainConfig: preLondonConfig(),
				BlockNumber: big.NewInt(11_000_000), // pre-London
				Time:        1_000_000_000,
				GasLimit:    1_000_000,
				Origin:      from,
				State:       sdb,
			})
		check(fmt.Sprintf("err == nil (got %v)", err), err == nil)
		check(fmt.Sprintf("returned code matches designator (got %x; want %x)",
			code, designator), bytes.Equal(code, designator))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
