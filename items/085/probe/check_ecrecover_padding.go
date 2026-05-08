// check_ecrecover_padding.go — empirical anchor for item #85's
// ECRECOVER 127-byte padding and v-byte validation audit.
//
// Strategy: sign a known message with a known private key to
// produce a valid 128-byte ECRECOVER input. Verify full-128
// recovery of the signer address. Then truncate, append, and
// corrupt the input across the priority test cases (E1.1,
// E1.5, E1.7, E1.9, E1.10, E2.4, plus v=29 strict-rejection)
// and run each through geth's ECRECOVER precompile via
// STATICCALL (address 0x01).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/085/probe/check_ecrecover_padding.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	gtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/crypto"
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

// runFrame runs `code` and returns (return-data, err).
func runFrame(code []byte, st *state.StateDB) ([]byte, error) {
	cfg := &runtime.Config{
		GasLimit:    1_000_000,
		Origin:      common.HexToAddress("0xcafe"),
		ChainConfig: pragueChainConfig(),
		State:       st,
		Time:        100,
		BlockNumber: big.NewInt(1),
		EVMConfig:   vm.Config{},
	}
	out, _, err := runtime.Execute(code, nil, cfg)
	return out, err
}

// ecrecoverScaffold returns bytecode that pre-fills memory with the
// given input bytes (via successive PUSH32 + MSTORE), then STATICCALLs
// the ECRECOVER precompile (address 0x01) with retLen=32, retOff=memory[0].
// Returns memory[0..32] which holds the recovered address (or zeros).
func ecrecoverScaffold(input []byte) []byte {
	// We MSTORE 32 bytes at a time. Round up to a multiple of 32 for the
	// memory layout, but pass the EXACT input length to STATICCALL.
	memLen := ((len(input) + 31) / 32) * 32
	// Place input bytes at memory[0..len]; leave any tail bytes as zeros
	// (which is fine — STATICCALL only forwards the first len bytes).
	out := []byte{}
	for off := 0; off < memLen; off += 32 {
		// Push the 32 bytes for this chunk.
		out = append(out, 0x7f) // PUSH32
		chunk := make([]byte, 32)
		end := off + 32
		if end > len(input) {
			end = len(input)
		}
		copy(chunk, input[off:end])
		out = append(out, chunk...)
		// PUSH offset (off as a u256). Use PUSH2 for safety.
		out = append(out, 0x61, byte(off>>8), byte(off))
		out = append(out, 0x52) // MSTORE
	}

	// STATICCALL pops: gas, addr, argsOffset, argsLength, retOffset, retLength.
	// Push deepest first: retLength=32, retOffset=0x100 (somewhere safe past
	// the input region — we'll use a fixed offset 0x200 = 512), argsLength=len,
	// argsOffset=0, addr=0x01, gas=GAS.
	retOff := 0x200
	out = append(out, 0x60, 0x20)                  // PUSH1 32 (retLength)
	out = append(out, 0x61, byte(retOff>>8), byte(retOff)) // PUSH2 0x0200 (retOffset)
	out = append(out, 0x61, byte(len(input)>>8), byte(len(input))) // PUSH2 len (argsLen)
	out = append(out, 0x60, 0x00)                  // PUSH1 0 (argsOffset)
	out = append(out, 0x60, 0x01)                  // PUSH1 0x01 (precompile address)
	out = append(out, 0x5a)                        // GAS
	out = append(out, 0xfa)                        // STATICCALL → pushes status
	out = append(out, 0x50)                        // POP status

	// RETURN memory[retOff..retOff+32]
	out = append(out, 0x60, 0x20)                                  // PUSH1 32 (length)
	out = append(out, 0x61, byte(retOff>>8), byte(retOff))         // PUSH2 retOff
	out = append(out, 0xf3)                                        // RETURN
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

	// ── Step 1: pre-state setup. Empty state, with the precompile at 0x01.
	freshState := func() *state.StateDB {
		st, _ := state.New(gtypes.EmptyRootHash, state.NewDatabaseForTesting())
		return st
	}

	// ── Step 2: pick a deterministic key and message.
	// Key from a known hex seed for reproducibility.
	priv, err := crypto.HexToECDSA("ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")
	if err != nil {
		panic(err)
	}
	signerAddr := crypto.PubkeyToAddress(priv.PublicKey)

	// Derive the message hash. Pick a hash so that the resulting
	// signature has byte 127 non-zero (so the 127-byte truncation
	// produces a different-but-deterministic recovery).
	var msgHash [32]byte
	var sig []byte
	for i := byte(1); i < 100; i++ {
		msgHash = [32]byte{}
		msgHash[31] = i
		var sErr error
		sig, sErr = crypto.Sign(msgHash[:], priv)
		if sErr != nil {
			continue
		}
		// sig format: [r(32) | s(32) | v(1)]; v ∈ {0, 1}.
		if sig[63] != 0 {
			break
		}
	}
	if sig[63] == 0 {
		panic("could not produce signature with non-zero s[31] — re-roll")
	}

	r := sig[0:32]
	s := sig[32:64]
	vRaw := sig[64]
	vByte := vRaw + 27

	// Construct the canonical 128-byte ECRECOVER input:
	//   [msgHash(32) | pad(31) | v(1) | r(32) | s(32)]
	canonical := make([]byte, 128)
	copy(canonical[0:32], msgHash[:])
	// canonical[32..63] = 31 zero bytes already
	canonical[63] = vByte
	copy(canonical[64:96], r)
	copy(canonical[96:128], s)

	fmt.Printf("[setup] signer=%x; msg[31]=0x%02x; sig last byte (s[31])=0x%02x; v_raw=%d\n",
		signerAddr, msgHash[31], sig[63], vRaw)

	// ── Sanity test: full 128-byte input must recover signerAddr ──
	fmt.Println("\n[sanity] full 128-byte input recovers the signer address")
	{
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(canonical), st)
		got := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("sanity: full-128 recovery = signerAddr (got %x, want %x)",
			got, signerAddr),
			got == signerAddr)
		check(fmt.Sprintf("sanity: out[0..12] = 12 zeros (left-padded)"),
			bytes.Equal(out[0:12], make([]byte, 12)))
	}

	// ── E1.1 (priority): 127-byte truncation ───────────────────
	fmt.Println("\n[E1.1 priority] 127-byte input (truncate last byte of s)")
	{
		truncated := make([]byte, 127)
		copy(truncated, canonical[0:127])
		// Now the implicit s[31] = 0 after right-padding, replacing the
		// real s[31] = 0x?? we picked.
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(truncated), st)
		gotTrunc := common.BytesToAddress(out[12:32])

		// Cross-check: build a "full input but with s[31] = 0" and verify
		// that geth recovers the SAME address as the truncated case.
		patched := make([]byte, 128)
		copy(patched, canonical)
		patched[127] = 0
		st2 := freshState()
		out2, _ := runFrame(ecrecoverScaffold(patched), st2)
		gotPatched := common.BytesToAddress(out2[12:32])

		check(fmt.Sprintf("E1.1: 127-byte truncation = full-128-with-s[31]=0 (got %x, want %x)",
			gotTrunc, gotPatched),
			gotTrunc == gotPatched)
		check(fmt.Sprintf("E1.1: NOT equal to original signer (truncation changed s)"),
			gotTrunc != signerAddr)
	}

	// ── E1.5: 0-byte input → empty ────────────────────────────
	fmt.Println("\n[E1.5] 0-byte input — all zeros after padding → empty (v=0 fails)")
	{
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold([]byte{}), st)
		check(fmt.Sprintf("E1.5: empty result (32 zero bytes) for 0-byte input"),
			bytes.Equal(out, make([]byte, 32)))
	}

	// ── E1.9: 129-byte input (extra byte ignored) ──────────────
	fmt.Println("\n[E1.9] 129-byte input (extra trailing byte is ignored)")
	{
		extended := append([]byte{}, canonical...)
		extended = append(extended, 0xAB)
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(extended), st)
		got := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("E1.9: 129-byte recovery = signerAddr (extra byte ignored; got %x)",
			got),
			got == signerAddr)
	}

	// ── E1.10: 256-byte input ─────────────────────────────────
	fmt.Println("\n[E1.10] 256-byte input (extra 128 bytes ignored)")
	{
		extended := append([]byte{}, canonical...)
		junk := make([]byte, 128)
		for i := range junk {
			junk[i] = byte(0xCD ^ i)
		}
		extended = append(extended, junk...)
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(extended), st)
		got := common.BytesToAddress(out[12:32])
		check(fmt.Sprintf("E1.10: 256-byte recovery = signerAddr (got %x)", got),
			got == signerAddr)
	}

	// ── E2.4: non-zero [32..62] byte → empty ─────────────────
	fmt.Println("\n[E2.4] 128-byte input with corrupt v-prefix → empty")
	{
		corrupt := append([]byte{}, canonical...)
		corrupt[40] = 0x01 // any non-zero byte in [32..63)
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(corrupt), st)
		check(fmt.Sprintf("E2.4: empty result with corrupt v-prefix"),
			bytes.Equal(out, make([]byte, 32)))
	}

	// ── E2.1: v = 29 → empty ─────────────────────────────────
	fmt.Println("\n[E2.1] v = 29 (out of {27, 28}) → empty")
	{
		v29 := append([]byte{}, canonical...)
		v29[63] = 29
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(v29), st)
		check(fmt.Sprintf("E2.1: empty result for v=29"),
			bytes.Equal(out, make([]byte, 32)))
	}

	// ── E2.2: v = 26 → empty ─────────────────────────────────
	fmt.Println("\n[E2.2] v = 26 (just below {27, 28}) → empty")
	{
		v26 := append([]byte{}, canonical...)
		v26[63] = 26
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(v26), st)
		check(fmt.Sprintf("E2.2: empty result for v=26"),
			bytes.Equal(out, make([]byte, 32)))
	}

	// ── E1.7 (priority): 127-byte where original byte 127 was non-zero
	// (already covered by our setup — we explicitly chose i such that
	// sig[63] != 0). The test E1.1 already checks that the truncated
	// recovery differs from the original, but let's add an extra check
	// confirming the truncation IS observable: full vs truncated produce
	// different addresses.
	fmt.Println("\n[E1.7 priority] cross-check: full and 127-byte truncated recoveries differ")
	{
		// Already computed above:
		//   - signerAddr from canonical (full 128-byte)
		//   - gotTrunc from canonical[0..127]
		// We re-run to make the assertion explicit here.
		stFull := freshState()
		outFull, _ := runFrame(ecrecoverScaffold(canonical), stFull)
		gotFull := common.BytesToAddress(outFull[12:32])

		truncated := make([]byte, 127)
		copy(truncated, canonical[0:127])
		stTrunc := freshState()
		outTrunc, _ := runFrame(ecrecoverScaffold(truncated), stTrunc)
		gotTrunc := common.BytesToAddress(outTrunc[12:32])

		check(fmt.Sprintf("E1.7: full ≠ truncated (full=%x, trunc=%x)",
			gotFull, gotTrunc),
			gotFull != gotTrunc)
		check(fmt.Sprintf("E1.7: full = signerAddr"), gotFull == signerAddr)
	}

	// ── E1.4: 64-byte probe (only msg + v field) ─────────────
	fmt.Println("\n[E1.4] 64-byte input (only msg + v field) — r=s=0 → empty")
	{
		half := make([]byte, 64)
		copy(half, canonical[0:64])
		st := freshState()
		out, _ := runFrame(ecrecoverScaffold(half), st)
		check(fmt.Sprintf("E1.4: empty for 64-byte input (r=s=0 fails sig validation)"),
			bytes.Equal(out, make([]byte, 32)))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
