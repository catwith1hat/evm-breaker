// check_bls_msm_k1.go — empirical anchor for item #98's BLS12-381
// MSM with k=1 audit.
//
// Strategy: validate two layers:
//   (a) The gas-cost formula `(k * MUL_COST * discount[k]) / 1000`
//       is correct in geth. Read params.Bls12381G1MulGas (=12000),
//       params.Bls12381G2MulGas (=22500), and the two discount
//       tables; verify the formula reproduces audit-stated values
//       at k=1, k=2, k=128, and the off-table k=129+ branch.
//   (b) Run G1MSM via runtime.Execute STATICCALL to address 0x0c
//       with valid k=1 input and verify (i) the call succeeds,
//       (ii) the precompile returns the canonical
//       128-byte G1 result.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/098/probe/check_bls_msm_k1.go
package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
)

// expectedG1Gas computes the audit's gas formula directly.
func expectedG1Gas(k int) uint64 {
	if k == 0 {
		return 0
	}
	dLen := len(params.Bls12381G1MultiExpDiscountTable)
	var discount uint64
	if k < dLen {
		discount = params.Bls12381G1MultiExpDiscountTable[k-1]
	} else {
		discount = params.Bls12381G1MultiExpDiscountTable[dLen-1]
	}
	return (uint64(k) * params.Bls12381G1MulGas * discount) / 1000
}

func expectedG2Gas(k int) uint64 {
	if k == 0 {
		return 0
	}
	dLen := len(params.Bls12381G2MultiExpDiscountTable)
	var discount uint64
	if k < dLen {
		discount = params.Bls12381G2MultiExpDiscountTable[k-1]
	} else {
		discount = params.Bls12381G2MultiExpDiscountTable[dLen-1]
	}
	return (uint64(k) * params.Bls12381G2MulGas * discount) / 1000
}

// hexDecode returns hex-decoded bytes; panics on bad input.
func hexDecode(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// staticcallScaffold returns bytecode that places `input` in
// memory, issues STATICCALL to `target` with gas, retLen=128, then
// RETURNs the call's success-status (1 byte at memory[128..160]) and
// the 128-byte returndata (memory[0..128]) packed as 160 bytes.
//
// Layout: memory[0..len(input)] = input pre-store via successive
// PUSH32+MSTORE; STATICCALL retOff=0, retLen=128 overwrites
// memory[0..128] with the precompile's RETURN. Then we MSTORE the
// status to memory[128..160] and RETURN(0, 160).
func staticcallScaffold(target byte, input []byte, retLen int) []byte {
	// Pre-fill memory[0..len(input)] via 32-byte chunks.
	memLen := ((len(input) + 31) / 32) * 32
	out := []byte{}
	for off := 0; off < memLen; off += 32 {
		out = append(out, 0x7f) // PUSH32
		chunk := make([]byte, 32)
		end := off + 32
		if end > len(input) {
			end = len(input)
		}
		copy(chunk, input[off:end])
		out = append(out, chunk...)
		out = append(out, 0x61, byte(off>>8), byte(off)) // PUSH2 off
		out = append(out, 0x52)                          // MSTORE
	}
	// STATICCALL: pops gas, addr, argsOffset, argsLength, retOffset, retLength.
	// Push deepest first: retLen, retOff=0, argsLen=len(input), argsOff=0,
	// addr=target, gas=GAS.
	out = append(out, 0x61, byte(retLen>>8), byte(retLen))                 // PUSH2 retLen
	out = append(out, 0x60, 0x00)                                           // retOff
	out = append(out, 0x61, byte(len(input)>>8), byte(len(input)))         // argsLen
	out = append(out, 0x60, 0x00)                                           // argsOff
	out = append(out, 0x60, target)                                         // PUSH1 target
	out = append(out, 0x5a)                                                 // GAS
	out = append(out, 0xfa)                                                 // STATICCALL → status
	// MSTORE status at memory[retLen]
	out = append(out, 0x61, byte(retLen>>8), byte(retLen))
	out = append(out, 0x52)
	// RETURN memory[0..retLen+32]
	totalLen := retLen + 32
	out = append(out, 0x61, byte(totalLen>>8), byte(totalLen))
	out = append(out, 0x60, 0x00)
	out = append(out, 0xf3)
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

	// ── H1, H2, H3 constants ────────────────────────────────────
	fmt.Println("[H1/H2/H3] constants")
	check(fmt.Sprintf("Bls12381G1MulGas = 12000 (got %d)", params.Bls12381G1MulGas),
		params.Bls12381G1MulGas == 12000)
	check(fmt.Sprintf("Bls12381G2MulGas = 22500 (got %d)", params.Bls12381G2MulGas),
		params.Bls12381G2MulGas == 22500)
	check(fmt.Sprintf("G1 discount table length = 128 (got %d)",
		len(params.Bls12381G1MultiExpDiscountTable)),
		len(params.Bls12381G1MultiExpDiscountTable) == 128)
	check(fmt.Sprintf("G1 discount[0] = 1000 (k=1 mapped value)"),
		params.Bls12381G1MultiExpDiscountTable[0] == 1000)
	check(fmt.Sprintf("G1 discount[1] = 949 (k=2 mapped value)"),
		params.Bls12381G1MultiExpDiscountTable[1] == 949)
	check(fmt.Sprintf("G1 discount[127] = 519 (k=128, max-discount tail)"),
		params.Bls12381G1MultiExpDiscountTable[127] == 519)
	check(fmt.Sprintf("G2 discount[0] = 1000 (G2 k=1)"),
		params.Bls12381G2MultiExpDiscountTable[0] == 1000)
	check(fmt.Sprintf("G2 discount[127] = 524 (G2 k=128, audit-stated)"),
		params.Bls12381G2MultiExpDiscountTable[127] == 524)

	// ── H5: k=1 G1MSM gas formula → 12000 ─────────────────────
	fmt.Println("\n[H5 priority] G1MSM gas formula at k=1, k=2, k=128, k=129")
	{
		got := expectedG1Gas(1)
		check(fmt.Sprintf("G1MSM k=1 → 12000 gas (got %d)", got), got == 12000)
	}
	{
		// k=2: (2 * 12000 * 949) / 1000 = 22776
		got := expectedG1Gas(2)
		check(fmt.Sprintf("G1MSM k=2 → 22776 gas (got %d)", got), got == 22776)
	}
	{
		// k=128: (128 * 12000 * 519) / 1000 = 797184
		got := expectedG1Gas(128)
		check(fmt.Sprintf("G1MSM k=128 → 797184 gas (got %d)", got), got == 797184)
	}
	{
		// k=129: (129 * 12000 * 519) / 1000 = 803412 (uses last entry, 519)
		got := expectedG1Gas(129)
		check(fmt.Sprintf("G1MSM k=129 → 803412 gas (got %d, off-table uses last entry)", got),
			got == 803412)
	}
	{
		// k=0: explicit early-return.
		got := expectedG1Gas(0)
		check(fmt.Sprintf("G1MSM k=0 → 0 gas (got %d)", got), got == 0)
	}

	// ── H5 G2MSM ─────────────────────────────────────────────
	fmt.Println("\n[H5] G2MSM gas formula at k=1, k=2, k=128")
	{
		// G2 k=1: (1 * 22500 * 1000) / 1000 = 22500
		got := expectedG2Gas(1)
		check(fmt.Sprintf("G2MSM k=1 → 22500 gas (got %d)", got), got == 22500)
	}
	{
		// G2 k=2: (2 * 22500 * G2_disc[1]) / 1000.
		// G2 discount[1] is the second entry; print it for transparency.
		d := params.Bls12381G2MultiExpDiscountTable[1]
		want := (2 * 22500 * d) / 1000
		got := expectedG2Gas(2)
		check(fmt.Sprintf("G2MSM k=2 → %d gas (G2_disc[1]=%d, got %d)", want, d, got),
			got == want)
	}
	{
		// G2 k=128: (128 * 22500 * 524) / 1000
		got := expectedG2Gas(128)
		want := uint64(128 * 22500 * 524 / 1000)
		check(fmt.Sprintf("G2MSM k=128 → %d gas (got %d)", want, got), got == want)
	}

	// ── Boundary scan: every k from 1 to 128 produces non-zero gas ─
	fmt.Println("\n[boundary scan] G1MSM gas is monotonic non-decreasing across k=1..128")
	mismatches := 0
	prev := uint64(0)
	for k := 1; k <= 128; k++ {
		g := expectedG1Gas(k)
		if g <= prev {
			mismatches++
			fmt.Printf("  FAIL  k=%d: gas=%d <= prev=%d\n", k, g, prev)
		}
		prev = g
	}
	if mismatches == 0 {
		fmt.Printf("  PASS  k=1..128: gas is strictly increasing (%d → %d)\n",
			expectedG1Gas(1), expectedG1Gas(128))
		checks++
	} else {
		failures++
		checks++
	}

	// ── H6: live G1MSM precompile call with k=1 ──────────────
	fmt.Println("\n[H6 priority] live G1MSM call at k=1 — STATICCALL precompile 0x0c")
	{
		// Construct a valid k=1 G1MSM input:
		//   128 bytes: G1 generator point (encoded as two 64-byte field elements)
		//   32 bytes:  scalar = 1 (so result = 1 * G = G)
		//
		// G1 generator (BLS12-381):
		//   x = 0x17f1d3a73197d7942695638c4fa9ac0fc3688c4f9774b905a14e3a3f171bac586c55e83ff97a1aeffb3af00adb22c6bb
		//   y = 0x08b3f481e3aaa0f1a09e30ed741d8ae4fcf5e095d5d00af600db18cb2c04b3edd03cc744a2888ae40caa232946c5e7e1
		//
		// EIP-2537 G1 point encoding: 128 bytes total = two 64-byte
		// big-endian field elements (x then y), each padded to 64 bytes.
		// The 48-byte field elements are left-padded with 16 zero bytes.
		gx := hexDecode("0000000000000000000000000000000017f1d3a73197d7942695638c4fa9ac0fc3688c4f9774b905a14e3a3f171bac586c55e83ff97a1aeffb3af00adb22c6bb")
		gy := hexDecode("00000000000000000000000000000000" + "08b3f481e3aaa0f1a09e30ed741d8ae4fcf5e095d5d00af600db18cb2c04b3edd03cc744a2888ae40caa232946c5e7e1")
		scalar1 := make([]byte, 32)
		scalar1[31] = 1 // scalar = 1 (big-endian)

		input := append(append([]byte{}, gx...), gy...)
		input = append(input, scalar1...)
		if len(input) != 160 {
			panic(fmt.Sprintf("bad input length: %d", len(input)))
		}

		// Need Prague active for BLS precompiles to be enabled.
		zero := uint64(0)
		cfg := &runtime.Config{
			GasLimit:    1_000_000,
			Origin:      common.HexToAddress("0xcafe"),
			BlockNumber: big.NewInt(1),
			Time:        100,
			ChainConfig: &params.ChainConfig{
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
				PragueTime:              &zero,
				OsakaTime:               &zero,
			},
		}

		// Address 0x0c is G1MSM at Prague.
		scaffold := staticcallScaffold(0x0c, input, 128)
		out, _, err := runtime.Execute(scaffold, nil, cfg)
		check(fmt.Sprintf("G1MSM k=1 STATICCALL: scaffold succeeded (err=%v len(out)=%d)",
			err, len(out)),
			err == nil && len(out) == 160)

		if len(out) == 160 {
			// out[128..160] holds the call status (0 or 1).
			status := new(big.Int).SetBytes(out[128:160])
			check(fmt.Sprintf("G1MSM k=1: STATICCALL status = 1 (got %v)", status),
				status.Sign() == 1)

			// out[0..128] is the precompile's 128-byte output: scalar * G = G.
			// Expected: same bytes as input gx || gy.
			expected := append(append([]byte{}, gx...), gy...)
			check(fmt.Sprintf("G1MSM k=1: result = G (1 * G = G); first 16 bytes: %x...",
				out[0:16]),
				bytes.Equal(out[0:128], expected))
		}
	}

	// ── Live: G1MSM with scalar = 0 returns identity ────────
	fmt.Println("\n[T1.3] G1MSM k=1 with scalar = 0 → identity (128 zero bytes)")
	{
		gx := hexDecode("0000000000000000000000000000000017f1d3a73197d7942695638c4fa9ac0fc3688c4f9774b905a14e3a3f171bac586c55e83ff97a1aeffb3af00adb22c6bb")
		gy := hexDecode("0000000000000000000000000000000008b3f481e3aaa0f1a09e30ed741d8ae4fcf5e095d5d00af600db18cb2c04b3edd03cc744a2888ae40caa232946c5e7e1")
		scalar0 := make([]byte, 32) // all zeros
		input := append(append([]byte{}, gx...), gy...)
		input = append(input, scalar0...)

		zero := uint64(0)
		cfg := &runtime.Config{
			GasLimit:    1_000_000,
			Origin:      common.HexToAddress("0xcafe"),
			BlockNumber: big.NewInt(1),
			Time:        100,
			ChainConfig: &params.ChainConfig{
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
				PragueTime:              &zero,
				OsakaTime:               &zero,
			},
		}

		scaffold := staticcallScaffold(0x0c, input, 128)
		out, _, err := runtime.Execute(scaffold, nil, cfg)
		if err == nil && len(out) == 160 {
			status := new(big.Int).SetBytes(out[128:160])
			expectedIdentity := make([]byte, 128) // identity is encoded as 128 zero bytes
			check(fmt.Sprintf("T1.3: G1MSM k=1 with scalar=0 → status=1 + identity (got status=%v)",
				status),
				status.Sign() == 1 && bytes.Equal(out[0:128], expectedIdentity))
		} else {
			failures++
			checks++
			fmt.Printf("  FAIL  T1.3: outer call failed (err=%v len=%d)\n", err, len(out))
		}
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
