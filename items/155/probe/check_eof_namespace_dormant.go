// check_eof_namespace_dormant.go — empirical anchor for item
// #155's "EOF activation versus EIP-7702 designator namespace"
// audit. The headline finding is that EOF is *not* activated at
// any audited fork (Prague through Amsterdam) in any of the six
// clients, so the hypothesised namespace conflict is dormant.
// What remains in the active scope is:
//
//   * EIP-3541 still rejects all `0xef`-prefixed runtime at
//     deployment (geth's `evm.go:599-602`).
//   * Only the canonical 23-byte `0xef0100 || addr` designator
//     is treated as an EIP-7702 delegation by `ParseDelegation`
//     (geth's `tx_setcode.go:37-42`); all other `0xef`-prefixed
//     stored code is plain bytecode whose first opcode `0xef` is
//     INVALID at the audited forks.
//
// This probe exercises the active scope: at Amsterdam, deploy
// `0xef`-prefixed runtime via CREATE (must fail with EIP-3541),
// auth-set canonical designator (must resolve to delegation),
// and auth-set various malformed `0xef`-prefixes (must NOT
// resolve as designation, instead aborting on the 0xef INVALID
// opcode).
//
// Plus a structural check: confirm geth's `params.ChainConfig`
// has no EOF-related public method (no `IsEof*`, no `Eip7692*`).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/155/probe/check_eof_namespace_dormant.go
package main

import (
	"errors"
	"fmt"
	"math/big"
	"os"
	"reflect"
	"strings"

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

var (
	caller = common.BytesToAddress([]byte("caller"))
	A      = common.HexToAddress("0x000000000000000000000000000000000000aaaa")
	target = common.HexToAddress("0x000000000000000000000000000000000000bbbb")
)

func freshState() *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	return sdb
}

func amsterdamConfig() *params.ChainConfig {
	zero := uint64(0)
	cfg := *params.MainnetChainConfig
	cfg.PragueTime = &zero
	cfg.AmsterdamTime = &zero
	return &cfg
}

// makeInitcode wraps `runtime` in a constructor that returns
// it as the contract's runtime code (only valid for len ≤ 255).
func makeInitcode(runtime []byte) []byte {
	n := len(runtime)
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

// callerSavingFlag: caller code that does CALL gas, A, 0, 0, 0, 0, 0
// then MSTOREs the success flag at mem[0] and RETURNs 32 bytes.
// Used to detect whether the inner CALL succeeded (1) or the inner
// frame aborted (0).
func callerSavingFlag(addr common.Address) []byte {
	c := []byte{
		0x60, 0x00, // PUSH1 0 retSize
		0x60, 0x00, // PUSH1 0 retOffset
		0x60, 0x00, // PUSH1 0 argsSize
		0x60, 0x00, // PUSH1 0 argsOffset
		0x60, 0x00, // PUSH1 0 value
		0x73,
	}
	c = append(c, addr.Bytes()...)
	c = append(c, 0x62, 0x10, 0x00, 0x00) // PUSH3 gas
	c = append(c, 0xF1)                   // CALL → pushes success flag
	c = append(c, 0x60, 0x00, 0x52)       // PUSH1 0; MSTORE (mem[0..32] = flag)
	c = append(c, 0x60, 0x20, 0x60, 0x00, 0xF3) // RETURN 32 bytes
	return c
}

// freshAddr returns a 20-byte address with the low-byte set to b
// for a recognisable trailer, used as the delegation target byte
// pattern in malformed designators.
func freshAddr(low byte) common.Address {
	var a common.Address
	a[19] = low
	return a
}

// readU64 extracts the low 64 bits of a 32-byte big-endian value
// at ret[offset..offset+32].
func readU64(ret []byte, offset int) uint64 {
	if len(ret) < offset+32 {
		return 0
	}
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
	// Structural: geth's params.ChainConfig has no EOF predicate.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("[Structural] params.ChainConfig has no Eof*/Eip7692* methods")
	{
		cfgType := reflect.TypeOf(params.MainnetChainConfig)
		eofMethods := []string{}
		for i := 0; i < cfgType.NumMethod(); i++ {
			name := cfgType.Method(i).Name
			lo := strings.ToLower(name)
			if strings.Contains(lo, "eof") || strings.Contains(lo, "eip7692") {
				eofMethods = append(eofMethods, name)
			}
		}
		check(fmt.Sprintf("no EOF/EIP-7692 method on ChainConfig (got: %v)", eofMethods),
			len(eofMethods) == 0)

		// Also: scan the field names for an EofTime / Eip7692Time
		// equivalent in case it's a field-only configuration.
		cfgVal := reflect.ValueOf(*params.MainnetChainConfig)
		for i := 0; i < cfgVal.NumField(); i++ {
			name := cfgVal.Type().Field(i).Name
			lo := strings.ToLower(name)
			if strings.Contains(lo, "eof") || strings.Contains(lo, "eip7692") {
				eofMethods = append(eofMethods, name)
			}
		}
		check("no EOF/EIP-7692 field on ChainConfig",
			len(eofMethods) == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F1 (active) — EIP-3541 still bans 0xef-prefixed deployment
	// at Amsterdam.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1 active] CREATE returning 0xef00..-prefixed runtime at Amsterdam → ErrInvalidCode")
	{
		sdb := freshState()
		sdb.CreateAccount(caller)
		sdb.AddBalance(caller, uint256.NewInt(1_000_000_000_000_000_000), tracing.BalanceChangeUnspecified)

		// Try to deploy "0xef00 || ..." (would-be EOF magic).
		eofMagic := []byte{0xef, 0x00, 0x01, 0x02, 0x03}
		_, _, _, err := runtime.Create(makeInitcode(eofMagic), &runtime.Config{
			ChainConfig: amsterdamConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        2_000_000_000,
			GasLimit:    1_000_000,
			Origin:      caller,
			State:       sdb,
		})
		check(fmt.Sprintf("0xef00..-prefix CREATE: err == ErrInvalidCode (got %v)", err),
			errors.Is(err, vm.ErrInvalidCode))

		// Also: a canonical-designator-shaped CREATE return must
		// fail too (per item #148, but re-confirmed here at
		// Amsterdam — the rule didn't get relaxed by EOF).
		sdb2 := freshState()
		sdb2.CreateAccount(caller)
		sdb2.AddBalance(caller, uint256.NewInt(1_000_000_000_000_000_000), tracing.BalanceChangeUnspecified)
		_, _, _, err2 := runtime.Create(makeInitcode(types.AddressToDelegation(target)),
			&runtime.Config{
				ChainConfig: amsterdamConfig(),
				BlockNumber: big.NewInt(20_000_000),
				Time:        2_000_000_000,
				GasLimit:    1_000_000,
				Origin:      caller,
				State:       sdb2,
			})
		check(fmt.Sprintf("designator-shaped CREATE: err == ErrInvalidCode (got %v)", err2),
			errors.Is(err2, vm.ErrInvalidCode))
	}

	// ───────────────────────────────────────────────────────────────
	// F5 (active) — canonical 23-byte 0xef0100||addr designator,
	// auth-set on A, resolves to target's code on CALL.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F5 active] canonical designator (23 bytes) at Amsterdam → resolves to target")
	{
		// Sanity: ParseDelegation accepts the canonical form and
		// rejects malformed variants.
		canonical := types.AddressToDelegation(target)
		check(fmt.Sprintf("ParseDelegation(canonical) accepts (len=%d)", len(canonical)),
			func() bool {
				_, ok := types.ParseDelegation(canonical)
				return ok && len(canonical) == 23
			}())
		// Wrong length (22 bytes).
		shortened := append([]byte{0xef, 0x01, 0x00}, freshAddr(1).Bytes()[:19]...)
		_, ok := types.ParseDelegation(shortened)
		check(fmt.Sprintf("ParseDelegation(22-byte) rejects (len=%d)", len(shortened)),
			!ok)
		// Wrong version byte.
		wrongVer := append([]byte{0xef, 0x01, 0x02}, freshAddr(2).Bytes()...)
		_, ok = types.ParseDelegation(wrongVer)
		check("ParseDelegation(wrong version 0xef0102||addr) rejects", !ok)
		// EOF magic (0xef00 prefix).
		eofMagic := append([]byte{0xef, 0x00, 0x00}, freshAddr(3).Bytes()...)
		_, ok = types.ParseDelegation(eofMagic)
		check("ParseDelegation(0xef0000||addr) rejects (not 7702)", !ok)

		// Now run a full call: A → target via canonical designator.
		sdb := freshState()
		// target returns 1 from inside the delegated frame (so we
		// can detect via the inner frame's return data).
		// Bytecode: PUSH1 1; PUSH1 0; MSTORE; PUSH1 32; PUSH1 0; RETURN.
		sdb.CreateAccount(target)
		sdb.SetCode(target, []byte{
			0x60, 0x01, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xF3,
		}, tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, canonical, tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerSavingFlag(A), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: amsterdamConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        2_000_000_000,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)
		// Inner CALL pushed 1 (success).
		check(fmt.Sprintf("inner CALL success flag = 1 (got %d)", readU64(ret, 0)),
			readU64(ret, 0) == 1)
	}

	// ───────────────────────────────────────────────────────────────
	// Malformed designators at Amsterdam: A.code is 0xef-prefixed
	// but NOT the canonical 23-byte form. CALL A: ParseDelegation
	// fails → A.code runs raw → first opcode 0xef is INVALID
	// (EOF not activated) → frame aborts → success flag = 0.
	// ───────────────────────────────────────────────────────────────
	tryMalformed := func(label string, code []byte) {
		sdb := freshState()
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, code, tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, callerSavingFlag(A), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: amsterdamConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        2_000_000_000,
			GasLimit:    1_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("%s: outer execution succeeds (err=%v)", label, err),
			err == nil)
		check(fmt.Sprintf("%s: inner CALL success flag = 0 (got %d) — not a designator + 0xef INVALID",
			label, readU64(ret, 0)),
			readU64(ret, 0) == 0)
	}

	fmt.Println("\n[Malformed-1] A.code = 0xef0100 || 19-byte (22 bytes total): not a designator")
	{
		short := append([]byte{0xef, 0x01, 0x00}, target.Bytes()[:19]...)
		tryMalformed("22-byte short", short)
	}

	fmt.Println("\n[Malformed-2] A.code = 0xef0102 || 20-byte (wrong version byte): not a designator")
	{
		wrong := append([]byte{0xef, 0x01, 0x02}, target.Bytes()...)
		tryMalformed("wrong-version", wrong)
	}

	fmt.Println("\n[Malformed-3] A.code = 0xef00..-prefixed (EOF magic shape): not a designator")
	{
		eof := append([]byte{0xef, 0x00, 0x00, 0x01, 0x02, 0x03}, target.Bytes()...)
		tryMalformed("EOF-magic", eof)
	}

	fmt.Println("\n[Malformed-4] A.code = single 0xef byte: not a designator")
	{
		tryMalformed("single-0xef", []byte{0xef})
	}

	fmt.Println("\n[Malformed-5] A.code = 0xef0100 || 21-byte (24 bytes total, too long): not a designator")
	{
		long := append([]byte{0xef, 0x01, 0x00}, target.Bytes()...)
		long = append(long, 0xAB)
		tryMalformed("24-byte long", long)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
