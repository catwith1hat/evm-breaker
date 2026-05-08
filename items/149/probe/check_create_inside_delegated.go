// check_create_inside_delegated.go — empirical anchor for item
// #149's CREATE/CREATE2 inside EIP-7702 delegated execution.
//
// Strategy: build a delegated EOA `A → T` whose target T's code
// invokes CREATE or CREATE2 on a trivial empty-runtime initcode.
// Caller bytecode does `CALL A`; T's body does the deployment
// and RETURNs the new contract's address. Verify across H1–H4:
//
//   * address derives from A (not T, not caller, not tx.from)
//   * A's nonce is bumped (T's nonce is unchanged)
//   * A's balance is debited by the endowment value
//
// Plus three edge cases:
//   * F2.1: A.nonce == u64::MAX → CREATE returns 0 address
//   * F2.4: nested delegation A1→T1, A2→T2 — deployer = inner A2
//   * F2.5: STATICCALL → A → CREATE → write protection error
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/149/probe/check_create_inside_delegated.go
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
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

// emptyInitcodeStop is a 1-byte initcode (STOP) that produces an
// empty runtime — the simplest deployable contract.
var emptyInitcodeStop = []byte{0x00}

// buildTCreateBody emits T's runtime code that:
//   - copies a 1-byte STOP initcode from its own code into memory
//   - calls CREATE(value=0, offset=0, size=1)
//   - MSTOREs the resulting address at mem[0..32]
//   - RETURNs mem[0..32]
//
// The STOP byte is appended at the end of the program.
func buildTCreateBody() []byte {
	body := []byte{
		0x60, 0x01, // PUSH1 1     (size)
		0x60, 0x16, // PUSH1 0x16  (codeOffset; STOP is the 23rd byte = offset 22)
		0x60, 0x00, // PUSH1 0     (memOffset)
		0x39,                                     // CODECOPY
		0x60, 0x01,                               // PUSH1 1 size
		0x60, 0x00,                               // PUSH1 0 offset
		0x60, 0x00,                               // PUSH1 0 value
		0xF0,                                     // CREATE
		0x60, 0x00, 0x52,                         // PUSH1 0 ; MSTORE
		0x60, 0x20, 0x60, 0x00, 0xF3,             // RETURN 32 bytes
		0x00,                                     // STOP (initcode at offset 0x16)
	}
	if len(body) != 0x17 || body[0x16] != 0x00 {
		panic("layout drift")
	}
	return body
}

// buildTCreate2Body — same as buildTCreateBody but emits CREATE2
// with a fixed salt = 0x00...DEADBEEF.
//
//	salt is pushed via PUSH32 (33-byte sequence).
func buildTCreate2Body() []byte {
	salt := make([]byte, 32)
	salt[28], salt[29], salt[30], salt[31] = 0xde, 0xad, 0xbe, 0xef
	body := []byte{
		0x60, 0x01, // PUSH1 1     (size)
	}
	// We need to know the codeOffset of the STOP byte at the end.
	// We'll patch it in after assembling the body.
	body = append(body, 0x60, 0x00) // placeholder for PUSH1 codeOffset
	body = append(body,
		0x60, 0x00, // PUSH1 0 (memOffset)
		0x39, // CODECOPY
	)
	// CREATE2 stack input (top→bottom): value, offset, length, salt.
	// Pop order: value first, then offset, length, salt last.
	// Push order (bottom→top, the order we emit them): salt, length, offset, value.
	body = append(body, 0x7f)       // PUSH32 salt (at bottom)
	body = append(body, salt...)    // 32-byte salt
	body = append(body, 0x60, 0x01) // PUSH1 1 length
	body = append(body, 0x60, 0x00) // PUSH1 0 offset
	body = append(body, 0x60, 0x00) // PUSH1 0 value (top)
	body = append(body, 0xF5)       // CREATE2
	body = append(body, 0x60, 0x00, 0x52)
	body = append(body, 0x60, 0x20, 0x60, 0x00, 0xF3)
	stopOffset := len(body)
	if stopOffset > 0xFF {
		panic("body too long")
	}
	body[3] = byte(stopOffset) // patch in the correct codeOffset
	body = append(body, 0x00)  // STOP (initcode)
	return body
}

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

func pragueConfig() *params.ChainConfig {
	pragueTime := uint64(0)
	cfg := *params.MainnetChainConfig
	cfg.PragueTime = &pragueTime
	return &cfg
}

// buildCallACaller produces a caller contract that does
// CALL(addr=A, value=0, args=empty, retSize=32) and RETURNs the
// 32-byte buffer (the inner CALL's return data — i.e. the
// deployed address from T's body).
func buildCallACaller(A common.Address, callOp byte) []byte {
	c := []byte{
		0x60, 0x20, // PUSH1 32 retSize
		0x60, 0x00, // PUSH1 0  retOffset
		0x60, 0x00, // PUSH1 0  argsSize
		0x60, 0x00, // PUSH1 0  argsOffset
	}
	if callOp == 0xF1 || callOp == 0xF2 {
		c = append(c, 0x60, 0x00) // PUSH1 0 value
	}
	c = append(c, 0x73)
	c = append(c, A.Bytes()...)
	c = append(c, 0x62, 0x10, 0x00, 0x00) // PUSH3 0x100000 gas
	c = append(c, callOp)                 // CALL or STATICCALL
	c = append(c, 0x50)                   // POP success
	c = append(c, 0x60, 0x20, 0x60, 0x00, 0xF3)
	return c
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

	caller := common.BytesToAddress([]byte("caller"))
	A := common.HexToAddress("0x000000000000000000000000000000000000aaaa")
	T := common.HexToAddress("0x000000000000000000000000000000000000bbbb")

	// ───────────────────────────────────────────────────────────────
	// F1.1: CALL A → T → CREATE — verify A is the deployer.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("[F1.1] CALL A → T-code → CREATE — A is the deployer")
	{
		sdb := freshState()
		// T contains the CREATE body.
		sdb.CreateAccount(T)
		sdb.SetCode(T, buildTCreateBody(), tracing.CodeChangeUnspecified)
		// A is delegated to T with nonce=1.
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, types.AddressToDelegation(T), tracing.CodeChangeAuthorization)
		// Caller invokes CALL A.
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallACaller(A, 0xF1), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    2_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		// Expected new contract address per H2: CreateAddress(A, 1).
		want := crypto.CreateAddress(A, 1)
		gotAddr := common.BytesToAddress(ret[12:32])
		check(fmt.Sprintf("address derives from A (got %s; want %s)",
			gotAddr.Hex(), want.Hex()), gotAddr == want)

		// H3: A's nonce bumped 1 → 2.
		check(fmt.Sprintf("A.nonce bumped 1 → 2 (got %d)", sdb.GetNonce(A)),
			sdb.GetNonce(A) == 2)

		// H1: T's nonce unchanged (T is not the deployer).
		check(fmt.Sprintf("T.nonce unchanged (got %d, want 0)", sdb.GetNonce(T)),
			sdb.GetNonce(T) == 0)

		// New contract should exist with empty code.
		check(fmt.Sprintf("new contract exists at %s (got code len=%d)",
			want.Hex(), len(sdb.GetCode(want))),
			len(sdb.GetCode(want)) == 0 && sdb.GetNonce(want) == 1)
	}

	// ───────────────────────────────────────────────────────────────
	// F1.2: CALL A → T → CREATE2 — verify address derivation.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.2] CALL A → T-code → CREATE2 — address derives from A, salt, initcode")
	{
		sdb := freshState()
		tCode := buildTCreate2Body()
		sdb.CreateAccount(T)
		sdb.SetCode(T, tCode, tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, types.AddressToDelegation(T), tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallACaller(A, 0xF1), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    2_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		// Expected: CreateAddress2(A, salt, keccak256(initcode))
		// initcode = single STOP byte; salt = 0x00..DEADBEEF.
		var salt [32]byte
		salt[28], salt[29], salt[30], salt[31] = 0xde, 0xad, 0xbe, 0xef
		inithash := crypto.Keccak256(emptyInitcodeStop)
		want := crypto.CreateAddress2(A, salt, inithash)
		gotAddr := common.BytesToAddress(ret[12:32])
		check(fmt.Sprintf("CREATE2 address from A (got %s; want %s)",
			gotAddr.Hex(), want.Hex()), gotAddr == want)
		// CREATE2 also bumps A's nonce.
		check(fmt.Sprintf("A.nonce bumped 1 → 2 (got %d)", sdb.GetNonce(A)),
			sdb.GetNonce(A) == 2)
	}

	// ───────────────────────────────────────────────────────────────
	// F2.1: A.nonce = u64::MAX → CREATE returns 0 address.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.1] A.nonce = u64::MAX → CREATE returns 0 address (no overflow into bumped nonce)")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, buildTCreateBody(), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		// Set A.nonce to u64::MAX so the bump would overflow.
		sdb.SetNonce(A, ^uint64(0), tracing.NonceChangeAuthorization)
		sdb.SetCode(A, types.AddressToDelegation(T), tracing.CodeChangeAuthorization)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallACaller(A, 0xF1), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    2_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("outer execution still succeeds (err=%v)", err), err == nil)
		// CREATE pushes 0 on overflow / failure. ret = 32 bytes of zero.
		zero := make([]byte, 32)
		check(fmt.Sprintf("CREATE returned 0 address (got %x)", ret),
			bytes.Equal(ret, zero))
		// Per geth, the nonce-overflow path returns ErrNonceUintOverflow
		// inside .create() *before* bumping, so A.nonce stays at u64::MAX.
		check(fmt.Sprintf("A.nonce unchanged at u64::MAX (got %d, want %d)",
			sdb.GetNonce(A), ^uint64(0)), sdb.GetNonce(A) == ^uint64(0))
	}

	// ───────────────────────────────────────────────────────────────
	// F2.4: nested delegation A1→T1, A2→T2.
	// CALL A1 → T1's code does CALL A2 → T2's code does CREATE.
	// Deployer = A2 (the inner executing account), not A1.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.4] nested delegation A1→T1→CALL A2→T2→CREATE — deployer = inner A2")
	{
		sdb := freshState()
		A1 := common.HexToAddress("0x000000000000000000000000000000000000a111")
		T1 := common.HexToAddress("0x000000000000000000000000000000000000b111")
		A2 := common.HexToAddress("0x000000000000000000000000000000000000a222")
		T2 := common.HexToAddress("0x000000000000000000000000000000000000b222")

		// T2 = the CREATE body (same as F1.1).
		sdb.CreateAccount(T2)
		sdb.SetCode(T2, buildTCreateBody(), tracing.CodeChangeUnspecified)
		// A2 → T2.
		sdb.CreateAccount(A2)
		sdb.SetNonce(A2, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A2, types.AddressToDelegation(T2), tracing.CodeChangeAuthorization)

		// T1 = code that CALLs A2 with retSize=32 and forwards
		// the inner return data verbatim.
		t1Code := buildCallACaller(A2, 0xF1)
		sdb.CreateAccount(T1)
		sdb.SetCode(T1, t1Code, tracing.CodeChangeUnspecified)

		// A1 → T1.
		sdb.CreateAccount(A1)
		sdb.SetNonce(A1, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A1, types.AddressToDelegation(T1), tracing.CodeChangeAuthorization)

		// Outer caller calls A1.
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallACaller(A1, 0xF1), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    3_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		// Expected deployer = A2, so address = CreateAddress(A2, 1).
		want := crypto.CreateAddress(A2, 1)
		gotAddr := common.BytesToAddress(ret[12:32])
		check(fmt.Sprintf("deployer = inner A2, addr derived from A2 (got %s; want %s)",
			gotAddr.Hex(), want.Hex()), gotAddr == want)
		// Verify A1's nonce was NOT bumped by the inner CREATE.
		check(fmt.Sprintf("A1.nonce unchanged at 1 (got %d)", sdb.GetNonce(A1)),
			sdb.GetNonce(A1) == 1)
		// A2's nonce was bumped 1 → 2.
		check(fmt.Sprintf("A2.nonce bumped 1 → 2 (got %d)", sdb.GetNonce(A2)),
			sdb.GetNonce(A2) == 2)
		// T1, T2 unchanged.
		check(fmt.Sprintf("T1.nonce unchanged (got %d)", sdb.GetNonce(T1)),
			sdb.GetNonce(T1) == 0)
		check(fmt.Sprintf("T2.nonce unchanged (got %d)", sdb.GetNonce(T2)),
			sdb.GetNonce(T2) == 0)
	}

	// ───────────────────────────────────────────────────────────────
	// F2.5: STATICCALL → A → CREATE → write protection error.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F2.5] STATICCALL → A → CREATE → write protection (no state change)")
	{
		sdb := freshState()
		sdb.CreateAccount(T)
		sdb.SetCode(T, buildTCreateBody(), tracing.CodeChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, types.AddressToDelegation(T), tracing.CodeChangeAuthorization)
		// Caller does STATICCALL into A.
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallACaller(A, 0xFA), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    2_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("outer execution still succeeds (err=%v)", err), err == nil)
		// Inner STATICCALL fails (CREATE under write protection);
		// our caller POPs the success flag and RETURNs mem[0..32]
		// — which is unwritten (the inner T body never reached
		// MSTORE), so all zeros.
		zero := make([]byte, 32)
		check(fmt.Sprintf("inner STATICCALL returned no contract (got %x)", ret),
			bytes.Equal(ret, zero))
		// A.nonce must NOT have been bumped (write protection fired
		// before any state change).
		check(fmt.Sprintf("A.nonce unchanged at 1 (got %d)", sdb.GetNonce(A)),
			sdb.GetNonce(A) == 1)
	}

	// ───────────────────────────────────────────────────────────────
	// F1.4 (extra): CREATE with non-zero endowment value debits
	// from A's balance, not T's.
	// ───────────────────────────────────────────────────────────────
	fmt.Println("\n[F1.4 extra] CREATE with non-zero value debits A's balance, not T's")
	{
		sdb := freshState()
		// T body = CREATE with value=7 (from the stack).
		// We'll customise the value PUSH inside the body.
		body := []byte{
			0x60, 0x01, // PUSH1 1 size
			0x60, 0x16, // PUSH1 0x16 codeOffset
			0x60, 0x00, // PUSH1 0
			0x39, // CODECOPY
			0x60, 0x01, // PUSH1 1 size
			0x60, 0x00, // PUSH1 0 offset
			0x60, 0x07, // PUSH1 7 value
			0xF0,                                     // CREATE
			0x60, 0x00, 0x52,                         // store
			0x60, 0x20, 0x60, 0x00, 0xF3,             // RETURN 32
			0x00,                                     // STOP (initcode)
		}
		sdb.CreateAccount(T)
		sdb.SetCode(T, body, tracing.CodeChangeUnspecified)
		sdb.AddBalance(T, uint256.NewInt(100), tracing.BalanceChangeUnspecified)
		sdb.CreateAccount(A)
		sdb.SetNonce(A, 1, tracing.NonceChangeAuthorization)
		sdb.SetCode(A, types.AddressToDelegation(T), tracing.CodeChangeAuthorization)
		sdb.AddBalance(A, uint256.NewInt(100), tracing.BalanceChangeUnspecified)
		sdb.CreateAccount(caller)
		sdb.SetCode(caller, buildCallACaller(A, 0xF1), tracing.CodeChangeUnspecified)

		ret, _, err := runtime.Call(caller, nil, &runtime.Config{
			ChainConfig: pragueConfig(),
			BlockNumber: big.NewInt(20_000_000),
			Time:        1 << 31,
			GasLimit:    2_000_000,
			State:       sdb,
		})
		check(fmt.Sprintf("execution succeeds (err=%v)", err), err == nil)

		want := crypto.CreateAddress(A, 1)
		gotAddr := common.BytesToAddress(ret[12:32])
		check(fmt.Sprintf("contract address = CreateAddress(A,1) (got %s)", gotAddr.Hex()),
			gotAddr == want)
		// A's balance debited 7. T's balance unchanged.
		check(fmt.Sprintf("A.balance = 93 (got %s)", sdb.GetBalance(A).Dec()),
			sdb.GetBalance(A).Uint64() == 93)
		check(fmt.Sprintf("T.balance unchanged at 100 (got %s)", sdb.GetBalance(T).Dec()),
			sdb.GetBalance(T).Uint64() == 100)
		// New contract has the endowment value = 7.
		check(fmt.Sprintf("new contract balance = 7 (got %s)", sdb.GetBalance(want).Dec()),
			sdb.GetBalance(want).Uint64() == 7)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
