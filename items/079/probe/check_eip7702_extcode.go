// check_eip7702_extcode.go — empirical anchor for item #79's
// EXTCODESIZE / EXTCODEHASH / EXTCODECOPY audit on EIP-7702
// delegated accounts at Prague/Osaka.
//
// Builds a fresh StateDB with:
//   - A (authority): nonce = 1, code = AddressToDelegation(B) (23-byte
//     0xef0100 || B designator), codeHash = keccak256(designator).
//   - B (target):    nonce = 1, code = 100 deterministic non-0xEF
//     bytes starting with 0x60 (PUSH1).
//   - Z (zero-delegated authority): nonce = 1, code = empty,
//     codeHash = keccak256("").
// Then runs three probe contracts under runtime.Execute with a
// Prague-enabled ChainConfig and asserts:
//   D1: EXTCODESIZE(A) == 23
//   D2: EXTCODEHASH(A) == keccak256(0xef0100 || B)
//   D3: EXTCODECOPY(A, ...) reads designator bytes (memory[0] == 0xEF)
//   D4: EXTCODESIZE(B) == 100 (target unaffected)
//   D5: EXTCODECOPY past 23-byte boundary zero-fills
//   Z1: EXTCODESIZE(Z) == 0
//   Z2: EXTCODEHASH(Z) == keccak256("") (because nonce >= 1)
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/079/probe/check_eip7702_extcode.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	gtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

func newU64(v uint64) *uint64 { return &v }

// pragueChainConfig produces a ChainConfig with all forks through
// Osaka active at time = 0.
func pragueChainConfig() *params.ChainConfig {
	zero := uint64(0)
	return &params.ChainConfig{
		ChainID:                 big.NewInt(1),
		HomesteadBlock:          new(big.Int),
		DAOForkBlock:            new(big.Int),
		DAOForkSupport:          false,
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
		ArrowGlacierBlock:       nil,
		GrayGlacierBlock:        nil,
		TerminalTotalDifficulty: big.NewInt(0),
		ShanghaiTime:            &zero,
		CancunTime:              &zero,
		PragueTime:              newU64(0),
		OsakaTime:               newU64(0),
	}
}

// runFrame runs `code` under runtime.Execute with the given State
// pre-populated. Returns the RETURN bytes and gas used.
func runFrame(code []byte, st *state.StateDB) ([]byte, uint64, error) {
	var gasUsed uint64
	cfg := &runtime.Config{
		GasLimit:    1_000_000,
		Origin:      common.HexToAddress("0xcafe"),
		ChainConfig: pragueChainConfig(),
		State:       st,
		Time:        100,
		BlockNumber: big.NewInt(1),
		EVMConfig: vm.Config{
			Tracer: &tracing.Hooks{
				OnTxEnd: func(r *gtypes.Receipt, _ error) {
					gasUsed = r.GasUsed
				},
			},
		},
	}
	out, _, err := runtime.Execute(code, nil, cfg)
	return out, gasUsed, err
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

	// Pre-populate state.
	st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())

	// B (target): 100 bytes of deterministic non-0xEF code starting
	// with 0x60 (PUSH1) — chosen so the first byte distinguishes
	// from the designator's 0xEF.
	addrB := common.HexToAddress("0xb0000000000000000000000000000000000000bb")
	codeB := make([]byte, 100)
	for i := range codeB {
		codeB[i] = byte((i + 0x60) & 0x7f) // start at 0x60, never produce 0xEF in this range
	}
	st.CreateAccount(addrB)
	st.SetCode(addrB, codeB, tracing.CodeChangeUnspecified)
	st.SetNonce(addrB, 1, tracing.NonceChangeUnspecified)

	// A (authority): code = AddressToDelegation(B).
	addrA := common.HexToAddress("0xa0000000000000000000000000000000000000aa")
	delegation := gtypes.AddressToDelegation(addrB)
	if len(delegation) != 23 {
		panic(fmt.Sprintf("unexpected delegation length %d", len(delegation)))
	}
	st.CreateAccount(addrA)
	st.SetCode(addrA, delegation, tracing.CodeChangeUnspecified)
	st.SetNonce(addrA, 1, tracing.NonceChangeUnspecified)
	st.SetBalance(addrA, uint256.NewInt(1), tracing.BalanceChangeUnspecified)

	// Z (zero-delegated authority): code = empty, nonce = 1.
	addrZ := common.HexToAddress("0xc0000000000000000000000000000000000000cc")
	st.CreateAccount(addrZ)
	// Don't SetCode (leave empty), but bump nonce.
	st.SetNonce(addrZ, 1, tracing.NonceChangeUnspecified)

	// U (unknown / non-existent): never touched.
	addrU := common.HexToAddress("0xd0000000000000000000000000000000000000dd")

	// Sanity probes on the state itself.
	fmt.Println("[setup] state pre-population sanity")
	check("A.code length = 23", len(st.GetCode(addrA)) == 23)
	check("A.code[0] = 0xEF", st.GetCode(addrA)[0] == 0xef)
	check("A.code[1] = 0x01", st.GetCode(addrA)[1] == 0x01)
	check("A.code[2] = 0x00", st.GetCode(addrA)[2] == 0x00)
	check("A.codeHash = keccak256(designator)",
		st.GetCodeHash(addrA) == crypto.Keccak256Hash(delegation))
	check("B.code length = 100", len(st.GetCode(addrB)) == 100)
	check("B.codeHash = keccak256(B.code)",
		st.GetCodeHash(addrB) == crypto.Keccak256Hash(codeB))
	check("Z.code length = 0", len(st.GetCode(addrZ)) == 0)
	// Empty code produces keccak256("") canonical hash.
	check("Z.codeHash = keccak256(\"\")",
		st.GetCodeHash(addrZ) == crypto.Keccak256Hash(nil))

	// ── Helper: build probe bytecode that runs OPCODE on `target`,
	// MSTOREs to memory[0], RETURNs 32 bytes.
	probe2 := func(target common.Address, op byte) []byte {
		// PUSH20 target
		code := []byte{0x73}
		code = append(code, target.Bytes()...)
		code = append(code, op)
		code = append(code, 0x60, 0x00, 0x52)       // PUSH1 0, MSTORE
		code = append(code, 0x60, 0x20, 0x60, 0x00) // PUSH1 32, PUSH1 0
		code = append(code, 0xf3)                   // RETURN
		return code
	}

	// ── D1 (priority): EXTCODESIZE(A) = 23 ──────────────────────
	fmt.Println("\n[D1 priority] EXTCODESIZE(A) = 23 (raw designator length, NOT len(B.code))")
	{
		out, _, err := runFrame(probe2(addrA, 0x3b), st.Copy())
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("EXTCODESIZE(A) = 23 (got %d, err=%v)", got, err),
			err == nil && got.Cmp(big.NewInt(23)) == 0)
	}

	// ── D4: EXTCODESIZE(B) = 100 (target unaffected) ────────────
	fmt.Println("\n[D4] EXTCODESIZE(B) = 100 (target's own code, unaffected by A's delegation)")
	{
		out, _, err := runFrame(probe2(addrB, 0x3b), st.Copy())
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("EXTCODESIZE(B) = 100 (got %d, err=%v)", got, err),
			err == nil && got.Cmp(big.NewInt(100)) == 0)
	}

	// ── D2 (priority): EXTCODEHASH(A) = keccak(designator) ──────
	fmt.Println("\n[D2 priority] EXTCODEHASH(A) = keccak256(0xef0100 || B), NOT keccak256(B.code)")
	{
		out, _, err := runFrame(probe2(addrA, 0x3f), st.Copy())
		gotHash := common.BytesToHash(out)
		wantHash := crypto.Keccak256Hash(delegation)
		notHash := crypto.Keccak256Hash(codeB)
		check(fmt.Sprintf("EXTCODEHASH(A) = keccak(designator) (got %x, want %x, err=%v)",
			gotHash, wantHash, err),
			err == nil && gotHash == wantHash && gotHash != notHash)
	}

	// ── D3 (priority): EXTCODECOPY(A, 0, 0, 23) — first byte 0xEF ─
	fmt.Println("\n[D3 priority] EXTCODECOPY(A, 0, 0, 23) — memory[0..3] = 0xef 0x01 0x00; bytes 3..23 = B")
	{
		// Build: PUSH1 23 (length), PUSH1 0 (codeOffset), PUSH1 0 (memOffset),
		// PUSH20 A, EXTCODECOPY, PUSH1 32, PUSH1 0, RETURN.
		code := []byte{
			0x60, 0x17, // PUSH1 23 (length)  — top of stack
			0x60, 0x00, // PUSH1 0  (codeOffset)
			0x60, 0x00, // PUSH1 0  (memOffset)
			0x73,       // PUSH20 A (top of stack)
		}
		code = append(code, addrA.Bytes()...)
		// EXTCODECOPY pops (addr, memOffset, codeOffset, length) — addr top.
		// But we pushed in reverse: length, codeOffset, memOffset, addr.
		// EXTCODECOPY: pop addr (top), pop memOffset, pop codeOffset, pop length.
		// So stack now (top): addr, memOffset=0, codeOffset=0, length=23. ✓
		code = append(code, 0x3c) // EXTCODECOPY
		// RETURN memory[0..32]
		code = append(code, 0x60, 0x20, 0x60, 0x00, 0xf3)
		out, _, err := runFrame(code, st.Copy())
		// out is 32 bytes; first 23 = designator, last 9 = zeros (or untouched).
		check(fmt.Sprintf("EXTCODECOPY out[0]=0xEF (got 0x%02x)", out[0]),
			err == nil && len(out) == 32 && out[0] == 0xef)
		check(fmt.Sprintf("EXTCODECOPY out[1]=0x01 (got 0x%02x)", out[1]),
			out[1] == 0x01)
		check(fmt.Sprintf("EXTCODECOPY out[2]=0x00 (got 0x%02x)", out[2]),
			out[2] == 0x00)
		check("EXTCODECOPY out[3..23] = B address (20 bytes)",
			bytes.Equal(out[3:23], addrB.Bytes()))
		// out[23..32] is whatever was in memory there — we asked to copy
		// only 23 bytes, and the MLOAD/RETURN reads 32. Past index 23,
		// memory[23..32] is zero-fill from the auto-allocated word.
		check("EXTCODECOPY out[23..32] = 9 zeros (memory auto-zero-fill)",
			bytes.Equal(out[23:32], make([]byte, 9)))
	}

	// ── D5: EXTCODECOPY past 23-byte boundary zero-fills ───────
	fmt.Println("\n[D5] EXTCODECOPY(A, 0, 0, 48) — bytes 0..23 = designator, 23..48 = 25 zeros")
	{
		code := []byte{
			0x60, 0x30, // PUSH1 48 (length)
			0x60, 0x00, // PUSH1 0  (codeOffset)
			0x60, 0x00, // PUSH1 0  (memOffset)
			0x73,
		}
		code = append(code, addrA.Bytes()...)
		code = append(code, 0x3c)
		// RETURN memory[0..64]
		code = append(code, 0x60, 0x40, 0x60, 0x00, 0xf3)
		out, _, err := runFrame(code, st.Copy())
		check(fmt.Sprintf("D5: 64-byte RETURN succeeded (err=%v len=%d)", err, len(out)),
			err == nil && len(out) == 64)
		check("D5: bytes 0..23 = designator", bytes.Equal(out[0:23], delegation))
		check("D5: bytes 23..48 = 25 zeros (zero-fill past designator)",
			bytes.Equal(out[23:48], make([]byte, 25)))
	}

	// ── D6: EXTCODECOPY(B, 0, 0, 32) returns B's first 32 bytes ─
	fmt.Println("\n[D6] EXTCODECOPY(B, 0, 0, 32) returns B's first 32 bytes (sanity: target's own code)")
	{
		code := []byte{
			0x60, 0x20, // PUSH1 32 (length)
			0x60, 0x00, // PUSH1 0  (codeOffset)
			0x60, 0x00, // PUSH1 0  (memOffset)
			0x73,
		}
		code = append(code, addrB.Bytes()...)
		code = append(code, 0x3c)
		code = append(code, 0x60, 0x20, 0x60, 0x00, 0xf3)
		out, _, err := runFrame(code, st.Copy())
		check(fmt.Sprintf("D6: B's first 32 bytes match codeB[0..32] (err=%v)", err),
			err == nil && bytes.Equal(out, codeB[:32]))
		check(fmt.Sprintf("D6: B[0] = 0x60 (PUSH1 — explicitly NOT 0xEF) (got 0x%02x)", out[0]),
			out[0] == 0x60)
	}

	// ── Z1: zero-delegated authority — EXTCODESIZE = 0 ──────────
	fmt.Println("\n[Z1] EXTCODESIZE(Z) = 0 (Z is zero-delegated, code cleared)")
	{
		out, _, err := runFrame(probe2(addrZ, 0x3b), st.Copy())
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("EXTCODESIZE(Z) = 0 (got %d, err=%v)", got, err),
			err == nil && got.Sign() == 0)
	}

	// ── Z2 (priority): EXTCODEHASH(Z) = keccak256("") ───────────
	fmt.Println("\n[Z2 priority] EXTCODEHASH(Z) = keccak256(\"\") (because Z.nonce >= 1, Z is non-empty)")
	{
		out, _, err := runFrame(probe2(addrZ, 0x3f), st.Copy())
		gotHash := common.BytesToHash(out)
		wantHash := crypto.Keccak256Hash(nil) // keccak256("") = 0xc5d2…0470
		check(fmt.Sprintf("EXTCODEHASH(Z) = keccak256(\"\") (got %x, want %x, err=%v)",
			gotHash, wantHash, err),
			err == nil && gotHash == wantHash)
	}

	// ── Empty/non-existent account: EXTCODEHASH = 0 ────────────
	fmt.Println("\n[U] EXTCODEHASH(U) = 0 (U is non-existent, EIP-1052 empty-account → 0)")
	{
		out, _, err := runFrame(probe2(addrU, 0x3f), st.Copy())
		got := new(big.Int).SetBytes(out)
		check(fmt.Sprintf("EXTCODEHASH(U) = 0 (got %d, err=%v)", got, err),
			err == nil && got.Sign() == 0)
	}

	// ── G1/G2: EIP-2929 cold/warm gas accounting ────────────────
	fmt.Println("\n[G1/G2] EIP-2929 cold/warm: 1st EXTCODESIZE(A)=2600, 2nd=100")
	{
		// PUSH20 A, EXTCODESIZE, POP, PUSH20 A, EXTCODESIZE, MSTORE..., RETURN
		code := []byte{0x73}
		code = append(code, addrA.Bytes()...)
		code = append(code, 0x3b, 0x50) // EXTCODESIZE, POP (cold access charged)
		code = append(code, 0x73)
		code = append(code, addrA.Bytes()...)
		code = append(code, 0x3b) // EXTCODESIZE again (warm)
		code = append(code, 0x60, 0x00, 0x52)       // MSTORE
		code = append(code, 0x60, 0x20, 0x60, 0x00) // RETURN(0, 32)
		code = append(code, 0xf3)
		_, gas, err := runFrame(code, st.Copy())
		// PUSH20 (3) + EXTCODESIZE cold (2600) + POP (2)
		// + PUSH20 (3) + EXTCODESIZE warm (100) + PUSH1 0 (3) + MSTORE (3 + 3 mem-expand)
		// + PUSH1 32 (3) + PUSH1 0 (3) + RETURN (0)
		// = 3 + 2600 + 2 + 3 + 100 + 3 + 6 + 3 + 3 + 0 = 2723
		check(fmt.Sprintf("EIP-2929 cold/warm pattern: gas = 2723 (got %d, err=%v)", gas, err),
			err == nil && gas == 2723)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
