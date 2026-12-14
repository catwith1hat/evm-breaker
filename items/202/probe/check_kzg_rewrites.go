package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto/kzg4844"
)

const (
	// Canonical Ethereum mainnet [tau]G2 hardcoded in ethrex (bls_blst.rs:672),
	// evm2 (bls12_381_const.rs:191), and nethermind (KzgPolynomialCommitments.std.cs:66).
	hardcodedTauG2Hex = "b5bfd7dd8cdeb128843bc287230af38926187075cbfbefa81009a2ce615ac53d" +
		"2914e5870cb452d2afaaab24f3499f72185cbfee53492714734429b7b38608e2" +
		"3926c911cceceac9a36851477ba4c60b087041de621000edc98edada20c1def2"

	// Ceremony-binding [tau]G1 hardcoded in nethermind (KzgPolynomialCommitments.std.cs:47).
	hardcodedTauG1Hex = "ad3eb50121139aa34db1d545093ac9374ab7bca2c0f3bf28e27c8dcd8fc7cb42d25926fc0c97b336e9f0fb35e5a04c81"

	// Expected 64-byte EIP-4844 precompile output: U256(4096) || U256(BLS_MODULUS).
	expectedReturnHex = "0000000000000000000000000000000000000000000000000000000000001000" +
		"73eda753299d7d483339d80809a1d80553bda402fffe5bfeffffffff00000001"
)

var (
	blsModulusBytes = mustHex("73eda753299d7d483339d80809a1d80553bda402fffe5bfeffffffff00000001")
	rMinusOneBytes  = mustHex("73eda753299d7d483339d80809a1d80553bda402fffe5bfeffffffff00000000")
	rPlusOneBytes   = mustHex("73eda753299d7d483339d80809a1d80553bda402fffe5bfeffffffff00000002")
)

type trustedSetupJSON struct {
	SetupG1Monomial []string `json:"g1_monomial"`
	SetupG2         []string `json:"g2_monomial"`
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func mustBytes32(b []byte) [32]byte {
	if len(b) != 32 {
		panic(fmt.Sprintf("expected 32 bytes, got %d", len(b)))
	}
	var out [32]byte
	copy(out[:], b)
	return out
}

func mustBytes48(b []byte) [48]byte {
	if len(b) != 48 {
		panic(fmt.Sprintf("expected 48 bytes, got %d", len(b)))
	}
	var out [48]byte
	copy(out[:], b)
	return out
}

func u64Scalar(v uint64) [32]byte {
	var out [32]byte
	for i := 0; i < 8; i++ {
		out[31-i] = byte(v >> (8 * i))
	}
	return out
}

func versionedHash(commitment [48]byte) [32]byte {
	h := sha256.Sum256(commitment[:])
	h[0] = 0x01
	return h
}

func encodePrecompileInput(vh [32]byte, z, y [32]byte, commitment, proof [48]byte) []byte {
	out := make([]byte, 192)
	copy(out[0:32], vh[:])
	copy(out[32:64], z[:])
	copy(out[64:96], y[:])
	copy(out[96:144], commitment[:])
	copy(out[144:192], proof[:])
	return out
}

// verifyFixedG2Model mirrors the rearranged fixed-G2 equation used by Nethermind
// (KzgPolynomialCommitments.std.cs) and evm2 (kzg_point_evaluation/{blst.rs,arkworks.rs}):
//
//	e(C - [y]G1 + [z]proof, -G2) * e(proof, [tau]G2) == 1
//
// with explicit infinity-skipping before Miller-loop line evaluation.
func verifyFixedG2Model(commitment, proof [48]byte, z, y [32]byte, g1Gen bls12381.G1Affine, negG2, tauG2 bls12381.G2Affine) bool {
	var zFr, yFr fr.Element
	if err := zFr.SetBytesCanonical(z[:]); err != nil {
		return false
	}
	if err := yFr.SetBytesCanonical(y[:]); err != nil {
		return false
	}
	var cAff, piAff bls12381.G1Affine
	if _, err := cAff.SetBytes(commitment[:]); err != nil {
		return false
	}
	if _, err := piAff.SetBytes(proof[:]); err != nil {
		return false
	}

	var yBig, zBig big.Int
	yFr.BigInt(&yBig)
	zFr.BigInt(&zBig)

	var yG1, zPi, lhs bls12381.G1Affine
	yG1.ScalarMultiplication(&g1Gen, &yBig)
	zPi.ScalarMultiplication(&piAff, &zBig)
	lhs.Sub(&cAff, &yG1)
	lhs.Add(&lhs, &zPi)

	// Skip infinity terms exactly like Nethermind MillerLoop and evm2 multi_pairing_is_one.
	var pList []bls12381.G1Affine
	var qList []bls12381.G2Affine
	if !lhs.IsInfinity() {
		pList = append(pList, lhs)
		qList = append(qList, negG2)
	}
	if !piAff.IsInfinity() {
		pList = append(pList, piAff)
		qList = append(qList, tauG2)
	}
	if len(pList) == 0 {
		return true
	}
	ok, err := bls12381.PairingCheck(pList, qList)
	return err == nil && ok
}

// verifyEthrexBlstModel mirrors ethrex's direct blst path (bls_blst.rs:714-829):
// e(P, -G2) * e(pi, Q) == 1 with P = C - [y]G1, Q = [tau]G2 - [z]G2, and explicit
// (p_inf, pi_inf, q_inf) short-circuiting prior to blst_miller_loop_n.
func verifyEthrexBlstModel(commitment, proof [48]byte, z, y [32]byte, g1Gen bls12381.G1Affine, g2Gen, negG2, tauG2 bls12381.G2Affine) bool {
	if bytes.Compare(z[:], blsModulusBytes) >= 0 || bytes.Compare(y[:], blsModulusBytes) >= 0 {
		return false
	}
	var cAff, piAff bls12381.G1Affine
	if _, err := cAff.SetBytes(commitment[:]); err != nil {
		return false
	}
	if _, err := piAff.SetBytes(proof[:]); err != nil {
		return false
	}

	var pAff bls12381.G1Affine
	if y == ([32]byte{}) {
		pAff = cAff
	} else {
		var yBig big.Int
		yBig.SetBytes(y[:])
		var yG1 bls12381.G1Affine
		yG1.ScalarMultiplication(&g1Gen, &yBig)
		pAff.Sub(&cAff, &yG1)
	}

	var qAff bls12381.G2Affine
	if z == ([32]byte{}) {
		qAff = tauG2
	} else {
		var zBig big.Int
		zBig.SetBytes(z[:])
		var zG2 bls12381.G2Affine
		zG2.ScalarMultiplication(&g2Gen, &zBig)
		qAff.Sub(&tauG2, &zG2)
	}

	pInf := pAff.IsInfinity()
	piInf := piAff.IsInfinity()
	qInf := qAff.IsInfinity()
	if pInf {
		return piInf || qInf
	}
	if piInf || qInf {
		return false
	}
	ok, err := bls12381.PairingCheck(
		[]bls12381.G1Affine{pAff, piAff},
		[]bls12381.G2Affine{negG2, qAff},
	)
	return err == nil && ok
}

// verifyEvm2MillerSchedule checks that evm2's hardcoded 68-step non-squaring line indices
// {0, 1, 4, 8, 18, 51} (blst.rs:167) match BLS12-381 |x| = 0xd201000000010000 exactly.
func verifyEvm2MillerSchedule() error {
	const xAbs uint64 = 0xd201000000010000
	var noSquare []int
	step := 0
	for bit := 62; bit >= 0; bit-- {
		if step == 0 {
			noSquare = append(noSquare, step) // initial doubling starts from f = 1
		}
		step++ // doubling line
		if (xAbs>>uint(bit))&1 == 1 {
			noSquare = append(noSquare, step) // addition line (no squaring before addition)
			step++
		}
	}
	want := []int{0, 1, 4, 8, 18, 51}
	if step != 68 {
		return fmt.Errorf("expected 68 Miller-loop lines, got %d", step)
	}
	if len(noSquare) != len(want) {
		return fmt.Errorf("non-squaring indices mismatch: got %v, want %v", noSquare, want)
	}
	for i := range want {
		if noSquare[i] != want[i] {
			return fmt.Errorf("non-squaring index[%d]: got %d, want %d", i, noSquare[i], want[i])
		}
	}
	return nil
}

// verifyEvm2ChunkDecomposition checks that evm2's 8x32-bit little-endian chunk split
// (G1_CHUNKS=8, G1_CHUNK_BITS=32 in blst.rs:21-24,80-94) reconstructs [y]G1 identically
// across boundary scalars including y=0, y=r-1, and maximal-chunk 0x73eda752ffff...ffff.
func verifyEvm2ChunkDecomposition(g1Gen bls12381.G1Affine) error {
	scalars := [][32]byte{
		{},
		u64Scalar(1),
		u64Scalar(5),
		mustBytes32(rMinusOneBytes),
		mustBytes32(mustHex("73eda752ffffffffffffffffffffffffffffffffffffffffffffffffffffffff")),
	}
	var bases [8]bls12381.G1Affine
	var cur bls12381.G1Jac
	cur.FromAffine(&g1Gen)
	for i := 0; i < 8; i++ {
		bases[i].FromJacobian(&cur)
		for b := 0; b < 32; b++ {
			cur.DoubleAssign()
		}
	}
	for idx, s := range scalars {
		// Direct [y]G1
		var direct bls12381.G1Affine
		var yBig big.Int
		yBig.SetBytes(s[:])
		direct.ScalarMultiplication(&g1Gen, &yBig)

		// Chunked sum_{i=0..7} [y_i][2^(32i)]G1 (little-endian 32-bit chunks)
		var le [32]byte
		for i := 0; i < 32; i++ {
			le[i] = s[31-i]
		}
		var acc bls12381.G1Affine
		for i := 0; i < 8; i++ {
			chunk := uint64(le[4*i]) | uint64(le[4*i+1])<<8 | uint64(le[4*i+2])<<16 | uint64(le[4*i+3])<<24
			var term bls12381.G1Affine
			term.ScalarMultiplication(&bases[i], new(big.Int).SetUint64(chunk))
			acc.Add(&acc, &term)
		}
		if !direct.Equal(&acc) {
			return fmt.Errorf("chunk decomposition mismatch on scalar[%d]=%x", idx, s)
		}
	}
	return nil
}

func main() {
	// 1. Verify hardcoded [tau]G2 and [tau]G1 constants against geth's trusted_setup.json.
	setupBytes, err := os.ReadFile(filepath.Join("crypto", "kzg4844", "trusted_setup.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "FAIL reading trusted_setup.json (run from vendor/go-ethereum): %v\n", err)
		os.Exit(1)
	}
	var ts trustedSetupJSON
	if err := json.Unmarshal(setupBytes, &ts); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL parsing trusted_setup.json: %v\n", err)
		os.Exit(1)
	}
	gotTauG1 := ts.SetupG1Monomial[1][2:] // strip 0x
	gotTauG2 := ts.SetupG2[1][2:]
	if gotTauG1 != hardcodedTauG1Hex {
		fmt.Fprintf(os.Stderr, "FAIL [tau]G1 mismatch: trusted_setup=%s hardcoded=%s\n", gotTauG1, hardcodedTauG1Hex)
		os.Exit(1)
	}
	if gotTauG2 != hardcodedTauG2Hex {
		fmt.Fprintf(os.Stderr, "FAIL [tau]G2 mismatch: trusted_setup=%s hardcoded=%s\n", gotTauG2, hardcodedTauG2Hex)
		os.Exit(1)
	}
	fmt.Printf("CHECK trusted_setup constants: [tau]G1 (48B) & [tau]G2 (96B) MATCH byte-for-byte\n")

	// 2. Verify evm2 Miller-loop squaring schedule and 8x32-bit G1 fixed-base chunking.
	_, _, g1Gen, g2Gen := bls12381.Generators()
	var negG2, tauG2 bls12381.G2Affine
	negG2.Neg(&g2Gen)
	if _, err := tauG2.SetBytes(mustHex(hardcodedTauG2Hex)); err != nil {
		panic(err)
	}
	if err := verifyEvm2MillerSchedule(); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL evm2 Miller schedule: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("CHECK evm2 Miller-loop schedule: 68 lines, non-squaring indices={0,1,4,8,18,51} MATCH\n")
	if err := verifyEvm2ChunkDecomposition(g1Gen); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL evm2 G1 chunk decomposition: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("CHECK evm2 G1 8x32-bit fixed-base chunking: 5 boundary scalars MATCH\n")

	// Prepare curve points for vectors.
	var infG1, infBadSort, infNonZeroTail, infNonZeroLowBits, uncompFin, uncompInf, flag001, flag011 [48]byte
	infG1[0] = 0xc0
	infBadSort[0] = 0xe0
	infNonZeroTail[0], infNonZeroTail[47] = 0xc0, 0x01
	infNonZeroLowBits[0] = 0xd0
	uncompFin[0], uncompFin[47] = 0x00, 0x01
	uncompInf[0] = 0x40
	flag001[0], flag001[47] = 0x20, 0x01
	flag011[0] = 0x60

	xEqP := mustBytes48(mustHex("9a0111ea397fe69a4b1ba7b6434bacd764774b84f38512bf6730d2a0f6b0f6241eabfffeb153ffffb9feffffffffaaab"))
	offCurve := mustBytes48(mustHex("800000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000001"))
	// x = 0 compressed -> (0, 2) on E(Fp) with exact order 3 (cofactor torsion, not in G1)
	order3Torsion := mustBytes48(mustHex("800000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000"))
	// x = 4 compressed -> on-curve point outside prime-order G1 subgroup
	offSubgroupX4 := mustBytes48(mustHex("800000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000004"))

	g1Bytes := g1Gen.Bytes()
	tauG1Bytes := mustBytes48(mustHex(hardcodedTauG1Hex))
	var tauG1Aff bls12381.G1Affine
	if _, err := tauG1Aff.SetBytes(tauG1Bytes[:]); err != nil {
		panic(err)
	}
	var tauPlusG1Aff bls12381.G1Affine
	tauPlusG1Aff.Add(&tauG1Aff, &g1Gen)
	tauPlusG1Bytes := tauPlusG1Aff.Bytes()

	var fiveG1Aff, rMinusOneG1Aff, sevenG1Aff, cancelAff, tmpAff bls12381.G1Affine
	fiveG1Aff.ScalarMultiplication(&g1Gen, big.NewInt(5))
	fiveG1Bytes := fiveG1Aff.Bytes()

	rMinusOneBig := new(big.Int).SetBytes(rMinusOneBytes)
	rMinusOneG1Aff.ScalarMultiplication(&g1Gen, rMinusOneBig)
	rMinusOneG1Bytes := rMinusOneG1Aff.Bytes()

	// Cancelling commitment C = [99]G1 - [42]([7]G1) so C - [99]G1 + [42]([7]G1) == O while proof != O
	sevenG1Aff.ScalarMultiplication(&g1Gen, big.NewInt(7))
	sevenG1Bytes := sevenG1Aff.Bytes()
	cancelAff.ScalarMultiplication(&g1Gen, big.NewInt(99))
	tmpAff.ScalarMultiplication(&sevenG1Aff, big.NewInt(42))
	cancelAff.Sub(&cancelAff, &tmpAff)
	cancelBytes := cancelAff.Bytes()

	// Maximal-chunk y vector from evm2 (mod.rs:257-266)
	maxChunkC := mustBytes48(mustHex("af9fa6ab68e8bf95421568b59f6fada4aac1f754efdaf173f5aafc8747feeb6ad373ab7967fd5807806fc301df995597"))
	maxChunkZ := mustBytes32(mustHex("4dd733910cc8eedc40e2dcdaf04ba70e8d3af425c7cd10cdbe08bae5e9183864"))
	maxChunkY := mustBytes32(mustHex("73eda752ffffffffffffffffffffffffffffffffffffffffffffffffffffffff"))
	maxChunkPi := mustBytes48(mustHex("aeef75c83def587786d1f97cd044edd51396403cb00bd107d88086e184216e5a6b2c397140fd1615f33a987a48f57a6b"))

	zero32 := [32]byte{}
	one32 := u64Scalar(1)
	three32 := u64Scalar(3)
	five32 := u64Scalar(5)
	fortyTwo32 := u64Scalar(42)
	ninetyNine32 := u64Scalar(99)
	rMod32 := mustBytes32(blsModulusBytes)
	rMinus132 := mustBytes32(rMinusOneBytes)
	rPlus132 := mustBytes32(rPlusOneBytes)
	allFF32 := mustBytes32(bytes.Repeat([]byte{0xff}, 32))

	type vector struct {
		name       string
		commitment [48]byte
		z          [32]byte
		y          [32]byte
		proof      [48]byte
		want       bool
	}

	vectors := []vector{
		// Group 1: Point-at-infinity & compression flag encodings
		{"G1.01 valid_compressed_inf_zero_poly", infG1, zero32, zero32, infG1, true},
		{"G1.02 inf_sort_flag_0xe0_commitment", infBadSort, zero32, zero32, infG1, false},
		{"G1.03 inf_sort_flag_0xe0_proof", infG1, zero32, zero32, infBadSort, false},
		{"G1.04 inf_nonzero_tail_0xc0..01_commitment", infNonZeroTail, zero32, zero32, infG1, false},
		{"G1.05 inf_nonzero_tail_0xc0..01_proof", infG1, zero32, zero32, infNonZeroTail, false},
		{"G1.06 inf_nonzero_lowbits_0xd0_commitment", infNonZeroLowBits, zero32, zero32, infG1, false},
		{"G1.07 uncompressed_flag_0x00_commitment", uncompFin, zero32, zero32, infG1, false},
		{"G1.08 uncompressed_inf_0x40_commitment", uncompInf, zero32, zero32, infG1, false},
		{"G1.09 invalid_flag_0x20_commitment", flag001, zero32, zero32, infG1, false},
		{"G1.10 invalid_flag_0x60_commitment", flag011, zero32, zero32, infG1, false},
		{"G1.11 x_eq_fp_modulus_commitment", xEqP, zero32, zero32, infG1, false},
		{"G1.12 off_curve_x1_commitment", offCurve, zero32, zero32, infG1, false},
		{"G1.13 torsion_x0_0x80_00..00_commitment", order3Torsion, zero32, zero32, infG1, false},
		{"G1.14 torsion_x0_0x80_00..00_proof", infG1, zero32, zero32, order3Torsion, false},
		{"G1.15 off_subgroup_x4_commitment", offSubgroupX4, one32, zero32, infG1, false},
		{"G1.16 off_subgroup_x4_proof_with_P_inf", fiveG1Bytes, three32, five32, offSubgroupX4, false},

		// Group 2: C == [y]G1 (P = C - [y]G1 == O)
		{"G2.01 zero_poly_at_r_minus_1", infG1, rMinus132, zero32, infG1, true},
		{"G2.02 const_poly_5_inf_proof", fiveG1Bytes, three32, five32, infG1, true},
		{"G2.03 const_poly_r_minus_1_inf_proof", rMinusOneG1Bytes, rMinus132, rMinus132, infG1, true},
		{"G2.04 const_poly_wrong_y_inf_proof", fiveG1Bytes, one32, zero32, infG1, false},
		{"G2.05 C_eq_yG1_noninf_proof_z0", fiveG1Bytes, zero32, five32, g1Bytes, false},
		{"G2.06 C_eq_yG1_noninf_proof_z3", fiveG1Bytes, three32, five32, g1Bytes, false},
		{"G2.07 inf_C_zero_y_generator_proof", infG1, zero32, zero32, g1Bytes, false},

		// Group 3: Intermediate lhs = C - [y]G1 + [z]proof == O (Nethermind/evm2 fixed-G2 cancellation)
		{"G3.01 cancel_lhs_O_C_inf_z1_y1_pi_G1", infG1, one32, one32, g1Bytes, false},
		{"G3.02 cancel_lhs_O_noninf_C_z42_y99_pi_7G1", cancelBytes, fortyTwo32, ninetyNine32, sevenG1Bytes, false},
		{"G3.03 cancel_lhs_O_C_inf_z_rm1_y_rm1_pi_G1", infG1, rMinus132, rMinus132, g1Bytes, false},

		// Group 4: Scalar modulus boundaries & valid algebraic openings
		{"G4.01 poly_X_at_z0_y0", tauG1Bytes, zero32, zero32, g1Bytes, true},
		{"G4.02 poly_X_at_z_rm1_y_rm1", tauG1Bytes, rMinus132, rMinus132, g1Bytes, true},
		{"G4.03 poly_X_plus_1_at_z_rm1_y0", tauPlusG1Bytes, rMinus132, zero32, g1Bytes, true},
		{"G4.04 evm2_maximal_chunk_y_valid", maxChunkC, maxChunkZ, maxChunkY, maxChunkPi, true},
		{"G4.05 z_eq_r_inf_poly", infG1, rMod32, zero32, infG1, false},
		{"G4.06 y_eq_r_inf_poly", infG1, zero32, rMod32, infG1, false},
		{"G4.07 z_eq_r_plus_1_inf_poly", infG1, rPlus132, zero32, infG1, false},
		{"G4.08 y_all_ff_inf_poly", infG1, zero32, allFF32, infG1, false},
	}

	precompile := vm.PrecompiledContractsOsaka[common.BytesToAddress([]byte{0x0a})]
	expectedOut := mustHex(expectedReturnHex)

	passCount := 0
	for _, v := range vectors {
		// 1. Direct geth precompile 0x0a execution
		vh := versionedHash(v.commitment)
		input := encodePrecompileInput(vh, v.z, v.y, v.commitment, v.proof)
		if gas := precompile.RequiredGas(input); gas != 50000 {
			fmt.Fprintf(os.Stderr, "FAIL %s: RequiredGas=%d want 50000\n", v.name, gas)
			os.Exit(1)
		}
		out, err := precompile.Run(input)
		gethPrecompileOK := err == nil
		if gethPrecompileOK && !bytes.Equal(out, expectedOut) {
			fmt.Fprintf(os.Stderr, "FAIL %s: unexpected return bytes %x\n", v.name, out)
			os.Exit(1)
		}

		// 2. Direct kzg4844.VerifyProof (go-eth-kzg)
		goKzgOK := kzg4844.VerifyProof(
			kzg4844.Commitment(v.commitment),
			kzg4844.Point(v.z),
			kzg4844.Claim(v.y),
			kzg4844.Proof(v.proof),
		) == nil

		// 3. Fixed-G2 model (Nethermind / evm2)
		fixedG2OK := verifyFixedG2Model(v.commitment, v.proof, v.z, v.y, g1Gen, negG2, tauG2)

		// 4. Direct blst short-circuit model (ethrex bls_blst.rs)
		ethrexOK := verifyEthrexBlstModel(v.commitment, v.proof, v.z, v.y, g1Gen, g2Gen, negG2, tauG2)

		if gethPrecompileOK != v.want || goKzgOK != v.want || fixedG2OK != v.want || ethrexOK != v.want {
			fmt.Fprintf(os.Stderr, "MISMATCH %s: want=%v precompile=%v gokzg=%v fixedG2=%v ethrexModel=%v err=%v\n",
				v.name, v.want, gethPrecompileOK, goKzgOK, fixedG2OK, ethrexOK, err)
			os.Exit(1)
		}
		passCount++
		fmt.Printf("PASS %-42s want=%-5v precompile=%-5v fixedG2=%-5v ethrexModel=%-5v\n",
			v.name, v.want, gethPrecompileOK, fixedG2OK, ethrexOK)
	}

	// Group 5: Precompile framing & versioned-hash ordering
	validVH := versionedHash(infG1)
	validInput := encodePrecompileInput(validVH, zero32, zero32, infG1, infG1)
	framingTests := []struct {
		name  string
		input []byte
		want  bool
	}{
		{"G5.01 input_len_0", []byte{}, false},
		{"G5.02 input_len_191", validInput[:191], false},
		{"G5.03 input_len_193", append(append([]byte{}, validInput...), 0x00), false},
		{"G5.04 versioned_hash_prefix_0x00", func() []byte { b := append([]byte{}, validInput...); b[0] = 0x00; return b }(), false},
		{"G5.05 versioned_hash_prefix_0x02", func() []byte { b := append([]byte{}, validInput...); b[0] = 0x02; return b }(), false},
		{"G5.06 versioned_hash_digest_bitflip", func() []byte { b := append([]byte{}, validInput...); b[31] ^= 0x01; return b }(), false},
		{"G5.07 valid_baseline_192B", validInput, true},
	}
	for _, ft := range framingTests {
		out, err := precompile.Run(ft.input)
		ok := err == nil
		if ok != ft.want || (ok && !bytes.Equal(out, expectedOut)) {
			fmt.Fprintf(os.Stderr, "FAIL %s: ok=%v want=%v err=%v\n", ft.name, ok, ft.want, err)
			os.Exit(1)
		}
		passCount++
		fmt.Printf("PASS %-42s want=%-5v precompile=%-5v\n", ft.name, ft.want, ok)
	}

	fmt.Printf("\nSUMMARY: %d/%d vectors passed across geth precompile 0x0a, go-eth-kzg, fixed-G2 model (Nethermind/evm2), and ethrex blst model (0 mismatches)\n",
		passCount, passCount)
}
