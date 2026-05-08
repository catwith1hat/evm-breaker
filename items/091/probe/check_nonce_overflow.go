// check_nonce_overflow.go — empirical anchor for item #91's
// CREATE/CREATE2 at sender nonce == 2^64 - 1 audit.
//
// Strategy: pre-deploy a victim V whose runtime does
// CREATE (or CREATE2) with empty init code, then MSTOREs the
// returned address and RETURNs 32 bytes. The test scaffold
// CALLs V, captures the returned address, and asserts:
//   - At nonce = 2^64 - 1, CREATE returns 0 (soft fail), V's
//     nonce stays at 2^64 - 1.
//   - At nonce = 2^64 - 2, CREATE returns a non-zero address,
//     V's nonce bumps to 2^64 - 1.
//   - Sequential CREATEs at 2^64 - 2 → first succeeds, second
//     fails.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/091/probe/check_nonce_overflow.go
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
	"github.com/holiman/uint256"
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
		GasLimit:    10_000_000,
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

// createRuntime returns bytecode that does:
//   CREATE(value=0, offset=0, size=0)  → pushes new address (or 0)
//   MSTORE the address at memory[0]
//   RETURN(0, 32)
func createRuntime() []byte {
	return []byte{
		0x60, 0x00, // PUSH1 0 (size)
		0x60, 0x00, // PUSH1 0 (offset)
		0x60, 0x00, // PUSH1 0 (value)
		0xf0,       // CREATE
		0x60, 0x00, // PUSH1 0 (mstore offset)
		0x52,       // MSTORE
		0x60, 0x20, // PUSH1 32
		0x60, 0x00, // PUSH1 0
		0xf3,       // RETURN
	}
}

// create2Runtime returns bytecode that does:
//   CREATE2(value=0, offset=0, size=0, salt=0)
//   MSTORE + RETURN
func create2Runtime() []byte {
	return []byte{
		0x60, 0x00, // PUSH1 0 (salt)
		0x60, 0x00, // PUSH1 0 (size)
		0x60, 0x00, // PUSH1 0 (offset)
		0x60, 0x00, // PUSH1 0 (value)
		0xf5,       // CREATE2
		0x60, 0x00, // PUSH1 0
		0x52,
		0x60, 0x20, 0x60, 0x00, 0xf3,
	}
}

// callV builds a scaffold that CALLs V with retLen=32, retOff=0,
// then RETURNs memory[0..32]. The scaffold's RETURN data is V's
// returned (possibly-zero) new contract address.
func callV(target common.Address) []byte {
	out := []byte{}
	out = append(out, 0x60, 0x20) // retLen=32
	out = append(out, 0x60, 0x00) // retOff=0
	out = append(out, 0x60, 0x00) // argsLen=0
	out = append(out, 0x60, 0x00) // argsOff=0
	out = append(out, 0x60, 0x00) // value=0
	out = append(out, 0x73)
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a) // GAS
	out = append(out, 0xf1) // CALL → status
	out = append(out, 0x50) // POP
	out = append(out, 0x60, 0x20, 0x60, 0x00, 0xf3) // RETURN(0, 32)
	return out
}

const u64Max = uint64(0xFFFFFFFFFFFFFFFF)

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

	addrV := common.HexToAddress("0x0000000000000000000000000000000000005555")

	deployV := func(st *state.StateDB, runtime []byte, nonce uint64) {
		st.CreateAccount(addrV)
		st.SetCode(addrV, runtime, tracing.CodeChangeUnspecified)
		st.SetNonce(addrV, nonce, tracing.NonceChangeUnspecified)
		// Give V some balance so it can be the deployer.
		st.SetBalance(addrV, uint256.NewInt(1_000_000), tracing.BalanceChangeUnspecified)
	}

	// ── T1.1 (priority): CREATE at nonce = 2^64 - 1 → fails ────
	fmt.Println("[T1.1 priority] CREATE at V.nonce = 2^64 - 1 → returns 0 (soft fail), nonce unchanged")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		deployV(st, createRuntime(), u64Max)

		out, post, err := runFrame(callV(addrV), st)
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("T1.1: scaffold succeeded (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.1 (priority): CREATE returned 0 (soft fail; got %x)", gotAddr),
			gotAddr == (common.Address{}))
		check(fmt.Sprintf("T1.1 (priority): V.nonce unchanged at 2^64-1 (got %d)",
			post.GetNonce(addrV)),
			post.GetNonce(addrV) == u64Max)
	}

	// ── T1.2: CREATE at nonce = 2^64 - 2 → succeeds ─────────────
	fmt.Println("\n[T1.2] CREATE at V.nonce = 2^64 - 2 → returns non-zero address, nonce bumps to 2^64 - 1")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		deployV(st, createRuntime(), u64Max-1)

		out, post, err := runFrame(callV(addrV), st)
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("T1.2: scaffold succeeded (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.2: CREATE returned non-zero address (got %x)", gotAddr),
			gotAddr != (common.Address{}))
		check(fmt.Sprintf("T1.2: V.nonce bumped to 2^64-1 (got %d)",
			post.GetNonce(addrV)),
			post.GetNonce(addrV) == u64Max)
	}

	// ── T1.3 (priority): sequential CREATEs ────────────────────
	fmt.Println("\n[T1.3 priority] sequential 2× CREATE at V.nonce = 2^64 - 2 → first succeeds, second fails")
	{
		// V's runtime: do CREATE twice, then return both addresses
		// MSTOREd at memory[0..32] and memory[32..64].
		runtimeSeq := []byte{
			// First CREATE
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0xf0, // CREATE → addr1
			0x60, 0x00, 0x52,                         // MSTORE at offset 0
			// Second CREATE
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0xf0, // CREATE → addr2
			0x60, 0x20, 0x52,                         // MSTORE at offset 32
			// RETURN(0, 64)
			0x60, 0x40, 0x60, 0x00, 0xf3,
		}
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		deployV(st, runtimeSeq, u64Max-1)

		// Scaffold: CALL with retLen=64, retOff=0
		scaffold := []byte{
			0x60, 0x40, // retLen=64
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, // retOff, argsLen, argsOff, value
			0x73,
		}
		scaffold = append(scaffold, addrV.Bytes()...)
		scaffold = append(scaffold, 0x5a, 0xf1, 0x50)
		scaffold = append(scaffold, 0x60, 0x40, 0x60, 0x00, 0xf3)

		out, post, err := runFrame(scaffold, st)
		check(fmt.Sprintf("T1.3: scaffold succeeded (err=%v len=%d)", err, len(out)),
			err == nil && len(out) == 64)
		addr1 := common.BytesToAddress(out[12:32])
		addr2 := common.BytesToAddress(out[44:64])
		check(fmt.Sprintf("T1.3 (priority): first CREATE succeeded (addr1=%x ≠ 0)", addr1),
			addr1 != (common.Address{}))
		check(fmt.Sprintf("T1.3 (priority): second CREATE failed (addr2=0x0)"),
			addr2 == (common.Address{}))
		check(fmt.Sprintf("T1.3: V.nonce ended at 2^64-1 (got %d)", post.GetNonce(addrV)),
			post.GetNonce(addrV) == u64Max)
	}

	// ── T1.4: CREATE2 at nonce = 2^64 - 1 → fails ──────────────
	fmt.Println("\n[T1.4] CREATE2 at V.nonce = 2^64 - 1 → returns 0 (same boundary as CREATE)")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		deployV(st, create2Runtime(), u64Max)

		out, post, err := runFrame(callV(addrV), st)
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("T1.4: scaffold succeeded (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.4: CREATE2 returned 0 (soft fail; got %x)", gotAddr),
			gotAddr == (common.Address{}))
		check(fmt.Sprintf("T1.4: V.nonce unchanged at 2^64-1"),
			post.GetNonce(addrV) == u64Max)
	}

	// ── T1.4b: CREATE2 at nonce = 2^64 - 2 → succeeds ──────────
	fmt.Println("\n[T1.4b] CREATE2 at V.nonce = 2^64 - 2 → returns non-zero, nonce bumps to 2^64-1")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		deployV(st, create2Runtime(), u64Max-1)

		out, post, err := runFrame(callV(addrV), st)
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("T1.4b: scaffold succeeded (err=%v)", err), err == nil)
		check(fmt.Sprintf("T1.4b: CREATE2 returned non-zero (got %x)", gotAddr),
			gotAddr != (common.Address{}))
		check(fmt.Sprintf("T1.4b: V.nonce bumped to 2^64-1 (got %d)",
			post.GetNonce(addrV)),
			post.GetNonce(addrV) == u64Max)
	}

	// ── N1: CREATE at nonce 0 → succeeds, bumps to 1 ───────────
	fmt.Println("\n[N1 control] CREATE at V.nonce = 0 → succeeds, bumps to 1")
	{
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		deployV(st, createRuntime(), 0)

		out, post, err := runFrame(callV(addrV), st)
		gotAddr := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("N1: scaffold succeeded (err=%v)", err), err == nil)
		check(fmt.Sprintf("N1: CREATE returned non-zero (got %x)", gotAddr),
			gotAddr != (common.Address{}))
		// V's nonce was 0, now bumped to 1 by CREATE.
		check(fmt.Sprintf("N1: V.nonce = 1 (got %d)", post.GetNonce(addrV)),
			post.GetNonce(addrV) == 1)
	}

	// ── Boundary scan: nonces near 2^64 - 1 ─────────────────────
	fmt.Println("\n[boundary scan] nonces in {2^64 - 3, 2^64 - 2, 2^64 - 1}")
	for _, c := range []struct {
		startNonce uint64
		expectFail bool
	}{
		{u64Max - 2, false}, // succeeds, bumps to 2^64-2
		{u64Max - 1, false}, // succeeds, bumps to 2^64-1
		{u64Max, true},      // fails, no bump
	} {
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		deployV(st, createRuntime(), c.startNonce)

		out, post, err := runFrame(callV(addrV), st)
		gotAddr := common.BytesToAddress(out[12:32])
		gotZero := gotAddr == (common.Address{})
		newNonce := post.GetNonce(addrV)
		if c.expectFail {
			ok := err == nil && gotZero && newNonce == c.startNonce
			mark := "PASS"
			if !ok {
				failures++
				mark = "FAIL"
			}
			checks++
			fmt.Printf("  %s  nonce=2^64-%d (%d): CREATE returns 0, nonce unchanged at %d\n",
				mark, u64Max-c.startNonce+0, c.startNonce, newNonce)
		} else {
			ok := err == nil && !gotZero && newNonce == c.startNonce+1
			mark := "PASS"
			if !ok {
				failures++
				mark = "FAIL"
			}
			checks++
			fmt.Printf("  %s  nonce=2^64-%d (%d): CREATE returns %x, nonce bumped to %d\n",
				mark, u64Max-c.startNonce+0, c.startNonce, gotAddr.Bytes()[18:20], newNonce)
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
