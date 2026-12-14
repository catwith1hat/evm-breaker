// items/203/probe/check_bn254_rewrites.go — empirical verification probe for
// item #203 (BN254 precompiles 0x06/0x07/0x08 — custom G2 psi-endomorphism
// subgroup checks, affine AddG1, GLV, and ADX assembly).
//
// Exercises go-ethereum's canonical Prague BN254 precompiles (0x06 ECADD,
// 0x07 ECMUL, 0x08 ECPAIRING) and gnark-crypto primitives alongside exact
// reproductions of the H2-2026 rewrite algorithms across four checks:
//
//   Check 1  G2 Dai-Lin-Zhao-Zhou psi-endomorphism subgroup check soundness:
//            algebraic degree proof, PSI_X/PSI_Y constants, absence of x=0
//            and y=0 points on E(Fp) and E'(Fp2), P == O, and explicit twist
//            cofactor torsion points of order 10069 and 5864401.
//   Check 2  Affine AddG1 (Erigon gnark_bn254.go / Ethrex add_affine) vs 0x06:
//            non-existence of (0, sqrt(3)), IsInfinity() definition, O+O, O+P,
//            P+O, P+(-P), P+P, P+Q (including boundary x = p-1), padding, and
//            coordinate >= p rejection.
//   Check 3  ECPAIRING (0x08) 1-pair non-degeneracy short-circuit, multi-chunk
//            accumulation (k=2, 32, 33, 34), and infinity-plus-invalid-pair
//            validation ordering.
//   Check 4  ECMUL (0x07) GLV boundary scalars (0, 1, 2^16-1, 2^16, 2^127,
//            2^128-1, 2^128, lambda, r-1, r, r+1, p-1, p, 2^256-1), Ethrex
//            Babai GLV + width-5 wNAF reconstruction, and Ethrex ADX limb-
//            boundary Montgomery reduction (0, p-1, 2p-1 intermediate bounds).
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/203/probe/check_bn254_rewrites.go
package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"math/bits"
	"os"

	"github.com/consensys/gnark-crypto/ecc/bn254"
	"github.com/consensys/gnark-crypto/ecc/bn254/fp"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
)

var (
	pMod, _ = new(big.Int).SetString("21888242871839275222246405745257275088696311157297823662689037894645226208583", 10)
	rOrd, _ = new(big.Int).SetString("21888242871839275222246405745257275088548364400416034343698204186575808495617", 10)
	x0      = uint64(4965661367192848881)

	addrAdd  = common.BytesToAddress([]byte{0x06})
	addrMul  = common.BytesToAddress([]byte{0x07})
	addrPair = common.BytesToAddress([]byte{0x08})

	true32  = append(make([]byte, 31), 1)
	false32 = make([]byte, 32)
	zero64  = make([]byte, 64)
	zero128 = make([]byte, 128)
)

func must(cond bool, msg string, args ...any) {
	if !cond {
		fmt.Fprintf(os.Stderr, "[FAIL] "+msg+"\n", args...)
		os.Exit(1)
	}
}

func runPrecompile(addr common.Address, input []byte) ([]byte, error) {
	p, ok := vm.PrecompiledContractsPrague[addr]
	must(ok, "missing Prague precompile %s", addr.Hex())
	return p.Run(input)
}

func encG1(p *bn254.G1Affine) []byte {
	out := make([]byte, 64)
	xb := p.X.Bytes()
	yb := p.Y.Bytes()
	copy(out[:32], xb[:])
	copy(out[32:64], yb[:])
	return out
}

func encG2(q *bn254.G2Affine) []byte {
	out := make([]byte, 128)
	x1 := q.X.A1.Bytes()
	x0b := q.X.A0.Bytes()
	y1 := q.Y.A1.Bytes()
	y0 := q.Y.A0.Bytes()
	copy(out[0:32], x1[:])
	copy(out[32:64], x0b[:])
	copy(out[64:96], y1[:])
	copy(out[96:128], y0[:])
	return out
}

func encScalar(k *big.Int) []byte {
	out := make([]byte, 32)
	b := k.Bytes()
	must(len(b) <= 32, "scalar exceeds 32 bytes")
	copy(out[32-len(b):], b)
	return out
}

// Replicates Erigon's hand-rolled affine AddG1 (vendor/erigon/common/crypto/bn254/gnark_bn254.go:61-73).
func erigonAddG1(a, b *bn254.G1Affine) (sum bn254.G1Affine) {
	if a.X.Equal(&b.X) || a.IsInfinity() || b.IsInfinity() {
		sum.Add(a, b)
		return sum
	}
	var slope, dx fp.Element
	dx.Sub(&b.X, &a.X)
	slope.Sub(&b.Y, &a.Y)
	slope.Mul(&slope, dx.Inverse(&dx))
	sum.X.Square(&slope).Sub(&sum.X, &a.X).Sub(&sum.X, &b.X)
	sum.Y.Sub(&a.X, &sum.X).Mul(&sum.Y, &slope).Sub(&sum.Y, &a.Y)
	return sum
}

// Fp2 helpers for exact algebraic checks.
type fp2 struct{ c0, c1 *big.Int }

func fp2Mul(a, b fp2) fp2 {
	t0 := new(big.Int).Sub(new(big.Int).Mul(a.c0, b.c0), new(big.Int).Mul(a.c1, b.c1))
	t1 := new(big.Int).Add(new(big.Int).Mul(a.c0, b.c1), new(big.Int).Mul(a.c1, b.c0))
	return fp2{t0.Mod(t0, pMod), t1.Mod(t1, pMod)}
}

func fp2Pow(base fp2, exp *big.Int) fp2 {
	res := fp2{big.NewInt(1), big.NewInt(0)}
	b := base
	for i := 0; i < exp.BitLen(); i++ {
		if exp.Bit(i) == 1 {
			res = fp2Mul(res, b)
		}
		b = fp2Mul(b, b)
	}
	return res
}

func fp2Inv(a fp2) fp2 {
	n := new(big.Int).Add(new(big.Int).Mul(a.c0, a.c0), new(big.Int).Mul(a.c1, a.c1))
	n.Mod(n, pMod)
	inv := new(big.Int).ModInverse(n, pMod)
	c0 := new(big.Int).Mul(a.c0, inv)
	c1 := new(big.Int).Mul(new(big.Int).Neg(a.c1), inv)
	return fp2{c0.Mod(c0, pMod), c1.Mod(c1, pMod)}
}

// Finds an on-twist G2 point of exact prime cofactor order qDiv (e.g. 10069 or 5864401).
func findTwistTorsion(qDiv uint64) bn254.G2Affine {
	h := new(big.Int).Sub(new(big.Int).Lsh(pMod, 1), rOrd)
	must(new(big.Int).Mod(h, big.NewInt(int64(qDiv))).Sign() == 0, "qDiv does not divide h")
	twistOrder := new(big.Int).Mul(rOrd, h)
	scalar := new(big.Int).Div(twistOrder, big.NewInt(int64(qDiv)))

	// Twist equation: y^2 = x^3 + 3/(9+u)
	var xi, bTwist bn254.E2
	xi.A0.SetUint64(9)
	xi.A1.SetUint64(1)
	bTwist.Inverse(&xi)
	var three fp.Element
	three.SetUint64(3)
	bTwist.MulByElement(&bTwist, &three)

	for seed := uint64(1); seed < 10000; seed++ {
		var pt bn254.G2Affine
		pt.X.A0.SetUint64(seed)
		pt.X.A1.SetUint64(seed * 7)
		var rhs bn254.E2
		rhs.Square(&pt.X).Mul(&rhs, &pt.X).Add(&rhs, &bTwist)
		if rhs.Legendre() != 1 {
			continue
		}
		pt.Y.Sqrt(&rhs)
		must(pt.IsOnCurve(), "constructed twist point must be on curve")

		// Multiply using plain Jacobian double-and-add (not GLV, which assumes subgroup).
		var base, acc bn254.G2Jac
		base.FromAffine(&pt)
		for i := scalar.BitLen() - 1; i >= 0; i-- {
			acc.DoubleAssign()
			if scalar.Bit(i) == 1 {
				acc.AddAssign(&base)
			}
		}
		var cand bn254.G2Affine
		cand.FromJacobian(&acc)
		if cand.IsInfinity() {
			continue
		}
		// Verify exact order qDiv via plain double-and-add.
		var checkBase, checkAcc bn254.G2Jac
		checkBase.FromAffine(&cand)
		qBig := new(big.Int).SetUint64(qDiv)
		for i := qBig.BitLen() - 1; i >= 0; i-- {
			checkAcc.DoubleAssign()
			if qBig.Bit(i) == 1 {
				checkAcc.AddAssign(&checkBase)
			}
		}
		var checkAff bn254.G2Affine
		checkAff.FromJacobian(&checkAcc)
		must(checkAff.IsInfinity(), "torsion point must have order %d", qDiv)
		must(cand.IsOnCurve() && !cand.IsInSubGroup(), "torsion point must be on twist and outside G2")
		return cand
	}
	panic("failed to find twist torsion point")
}

func check1G2Subgroup() (bn254.G2Affine, bn254.G2Affine, bn254.G2Affine, bn254.G2Affine) {
	xBig := new(big.Int).SetUint64(x0)
	tBig := new(big.Int).Add(new(big.Int).Mul(big.NewInt(6), new(big.Int).Mul(xBig, xBig)), big.NewInt(1))
	hBig := new(big.Int).Sub(new(big.Int).Lsh(pMod, 1), rOrd)

	// Degree of Dai-Lin-Zhao-Zhou endomorphism phi = (x0+1) + x0*psi + x0*psi^2 - 2*x0*psi^3
	// Reduced via psi^2 = t*psi - p, psi^3 = (t^2 - p)*psi - t*p to a + b*psi:
	// a = x0 + 1 - x0*p + 2*x0*t*p
	// b = x0 + x0*t - 2*x0*(t^2 - p)
	a := new(big.Int).Add(xBig, big.NewInt(1))
	a.Sub(a, new(big.Int).Mul(xBig, pMod))
	a.Add(a, new(big.Int).Mul(big.NewInt(2), new(big.Int).Mul(xBig, new(big.Int).Mul(tBig, pMod))))

	t2MinusP := new(big.Int).Sub(new(big.Int).Mul(tBig, tBig), pMod)
	b := new(big.Int).Add(xBig, new(big.Int).Mul(xBig, tBig))
	b.Sub(b, new(big.Int).Mul(big.NewInt(2), new(big.Int).Mul(xBig, t2MinusP)))

	deg := new(big.Int).Add(
		new(big.Int).Mul(a, a),
		new(big.Int).Add(
			new(big.Int).Mul(new(big.Int).Mul(a, b), tBig),
			new(big.Int).Mul(new(big.Int).Mul(b, b), pMod),
		),
	)
	must(new(big.Int).Mod(deg, rOrd).Sign() == 0, "r must divide deg(phi)")
	must(new(big.Int).GCD(nil, nil, deg, hBig).Cmp(big.NewInt(1)) == 0, "gcd(deg(phi), h) must be 1")

	// Verify PSI_X and PSI_Y match ethrex/nethermind/evm2-mcl constants.
	xi := fp2{big.NewInt(9), big.NewInt(1)}
	pMinus1 := new(big.Int).Sub(pMod, big.NewInt(1))
	psiX := fp2Pow(xi, new(big.Int).Div(pMinus1, big.NewInt(3)))
	psiY := fp2Pow(xi, new(big.Int).Div(pMinus1, big.NewInt(2)))
	wantPsiX0, _ := new(big.Int).SetString("21575463638280843010398324269430826099269044274347216827212613867836435027261", 10)
	wantPsiX1, _ := new(big.Int).SetString("10307601595873709700152284273816112264069230130616436755625194854815875713954", 10)
	wantPsiY0, _ := new(big.Int).SetString("2821565182194536844548159561693502659359617185244120367078079554186484126554", 10)
	wantPsiY1, _ := new(big.Int).SetString("3505843767911556378687030309984248845540243509899259641013678093033130930403", 10)
	must(psiX.c0.Cmp(wantPsiX0) == 0 && psiX.c1.Cmp(wantPsiX1) == 0, "PSI_X mismatch")
	must(psiY.c0.Cmp(wantPsiY0) == 0 && psiY.c1.Cmp(wantPsiY1) == 0, "PSI_Y mismatch")

	// Prove absence of x=0 (3-torsion) and y=0 (2-torsion) on both G1 and G2.
	p2Minus1 := new(big.Int).Sub(new(big.Int).Mul(pMod, pMod), big.NewInt(1))
	b2 := fp2Mul(fp2{big.NewInt(3), big.NewInt(0)}, fp2Inv(xi))
	negB2 := fp2{new(big.Int).Mod(new(big.Int).Neg(b2.c0), pMod), new(big.Int).Mod(new(big.Int).Neg(b2.c1), pMod)}
	g1HasX0 := new(big.Int).Exp(big.NewInt(3), new(big.Int).Div(pMinus1, big.NewInt(2)), pMod).Cmp(big.NewInt(1)) == 0
	g1HasY0 := new(big.Int).Exp(new(big.Int).Sub(pMod, big.NewInt(3)), new(big.Int).Div(pMinus1, big.NewInt(3)), pMod).Cmp(big.NewInt(1)) == 0
	g2HasX0 := fp2Pow(b2, new(big.Int).Div(p2Minus1, big.NewInt(2))) == (fp2{big.NewInt(1), big.NewInt(0)})
	g2HasY0 := fp2Pow(negB2, new(big.Int).Div(p2Minus1, big.NewInt(3))) == (fp2{big.NewInt(1), big.NewInt(0)})
	must(!g1HasX0 && !g1HasY0 && !g2HasX0 && !g2HasY0, "BN254 must have no x=0 or y=0 rational points on G1 or G2")

	// Construct order-10069 and order-5864401 twist torsion points and shifted G2_gen + T points.
	_, _, g1Gen, g2Gen := bn254.Generators()
	t10069 := findTwistTorsion(10069)
	t5864401 := findTwistTorsion(5864401)
	var shifted10069, shifted5864401 bn254.G2Affine
	shifted10069.Add(&g2Gen, &t10069)
	shifted5864401.Add(&g2Gen, &t5864401)
	must(shifted10069.IsOnCurve() && !shifted10069.IsInSubGroup(), "G2_gen + T_10069 must be outside G2")
	must(shifted5864401.IsOnCurve() && !shifted5864401.IsInSubGroup(), "G2_gen + T_5864401 must be outside G2")

	// Verify 0x08 rejects every torsion / shifted point (with G1=G1_gen AND with G1=O) and accepts O.
	g1Bytes := encG1(&g1Gen)
	for _, tc := range []struct {
		name string
		pt   bn254.G2Affine
	}{
		{"T_10069", t10069},
		{"T_5864401", t5864401},
		{"G2+T_10069", shifted10069},
		{"G2+T_5864401", shifted5864401},
	} {
		qBytes := encG2(&tc.pt)
		_, err1 := runPrecompile(addrPair, append(append([]byte{}, g1Bytes...), qBytes...))
		must(err1 != nil, "0x08 must reject (G1, %s)", tc.name)
		_, err2 := runPrecompile(addrPair, append(append([]byte{}, zero64...), qBytes...))
		must(err2 != nil, "0x08 must reject (O, %s)", tc.name)
	}
	// P == O (both G1=O and G2=O, and (G1_gen, O)) must succeed and return 1.
	outOO, err := runPrecompile(addrPair, append(append([]byte{}, zero64...), zero128...))
	must(err == nil && bytes.Equal(outOO, true32), "0x08(O, O) must return 1")
	outGO, err := runPrecompile(addrPair, append(append([]byte{}, g1Bytes...), zero128...))
	must(err == nil && bytes.Equal(outGO, true32), "0x08(G1, O) must return 1")

	fmt.Println("[PASS] Check 1: G2 Dai-Lin-Zhao-Zhou psi-endomorphism subgroup check soundness verified")
	fmt.Printf("       - deg(phi) mod r == 0, gcd(deg(phi), 2p-r) == 1, PSI_X/PSI_Y exact\n")
	fmt.Printf("       - No x=0 or y=0 points on G1 or G2 (2 and 3 do not divide r or 2p-r)\n")
	fmt.Printf("       - T_10069   = %s\n", hex.EncodeToString(encG2(&t10069)))
	fmt.Printf("       - T_5864401 = %s\n", hex.EncodeToString(encG2(&t5864401)))
	return t10069, t5864401, shifted10069, shifted5864401
}

func check2AffineAddG1() {
	// Verify IsInfinity() checks BOTH X == 0 && Y == 0 (never X == 0 alone).
	var synth bn254.G1Affine
	synth.X.SetZero()
	synth.Y.SetOne()
	must(!synth.IsInfinity(), "gnark G1Affine.IsInfinity() must be false for (0, 1)")
	var inf bn254.G1Affine
	must(inf.IsInfinity(), "gnark G1Affine.IsInfinity() must be true for (0, 0)")

	_, _, g1, _ := bn254.Generators()
	var negG1, twoG1, threeG1 bn254.G1Affine
	negG1.Neg(&g1)
	twoG1.Double(&g1)
	threeG1.Add(&twoG1, &g1)

	// Boundary G1 point with largest canonical x = p - 1: y = sqrt((p-1)^3 + 3) = sqrt(2).
	var pMinus1Pt bn254.G1Affine
	pMinus1Bytes, _ := hex.DecodeString("30644e72e131a029b85045b68181585d97816a916871ca8d3c208c16d87cfd46")
	sqrt2Bytes, _ := hex.DecodeString("279d7bc4e184e3a57f5fa684690c6df6b484a7f1daa1de608d266a2a4be6593f")
	must(pMinus1Pt.X.SetBytesCanonical(pMinus1Bytes) == nil, "set p-1")
	must(pMinus1Pt.Y.SetBytesCanonical(sqrt2Bytes) == nil, "set sqrt(2)")
	must(pMinus1Pt.IsOnCurve(), "(p-1, sqrt(2)) must be on G1")

	pts := []bn254.G1Affine{inf, g1, negG1, twoG1, threeG1, pMinus1Pt}
	pairsTested := 0
	for i := range pts {
		for j := range pts {
			gotErigon := erigonAddG1(&pts[i], &pts[j])
			in := append(encG1(&pts[i]), encG1(&pts[j])...)
			gotGeth, err := runPrecompile(addrAdd, in)
			must(err == nil, "0x06 failed on valid pair (%d, %d): %v", i, j, err)
			must(bytes.Equal(encG1(&gotErigon), gotGeth), "Erigon AddG1 != geth 0x06 on (%d, %d)", i, j)
			pairsTested++
		}
	}
	// Empty input (0 bytes) -> O; oversized input (>128 bytes) ignores trailing bytes; coord == p rejected.
	outEmpty, err := runPrecompile(addrAdd, nil)
	must(err == nil && bytes.Equal(outEmpty, zero64), "0x06 empty input must return O")
	overIn := append(append(encG1(&g1), encG1(&g1)...), 0xff, 0xff)
	outOver, err := runPrecompile(addrAdd, overIn)
	must(err == nil && bytes.Equal(outOver, encG1(&twoG1)), "0x06 oversized input must ignore tail")
	badCoord := make([]byte, 128)
	copy(badCoord[:32], pMod.Bytes())
	_, errBad := runPrecompile(addrAdd, badCoord)
	must(errBad != nil, "0x06 must reject coordinate == p")

	fmt.Printf("[PASS] Check 2: Affine AddG1 (Erigon/Ethrex formula) matches geth 0x06 on %d/%d pairs + padding/bounds\n", pairsTested, pairsTested)
	fmt.Printf("       - (0, sqrt(3)) non-existent on E(Fp); IsInfinity((0,1))=false, IsInfinity((0,0))=true\n")
	fmt.Printf("       - Verified O+O, O+P, P+O, P+(-P)=O, P+P, P+Q, and x=p-1 boundary point\n")
}

func check3PairingShortCircuitAndOrdering(t10069, t5864401 bn254.G2Affine) {
	_, _, g1, g2 := bn254.Generators()
	var negG1 bn254.G1Affine
	negG1.Neg(&g1)

	g1B := encG1(&g1)
	negG1B := encG1(&negG1)
	g2B := encG2(&g2)
	pairPos := append(append([]byte{}, g1B...), g2B...)
	pairNeg := append(append([]byte{}, negG1B...), g2B...)
	pairInfG1 := append(append([]byte{}, zero64...), g2B...)
	pairInfG2 := append(append([]byte{}, g1B...), zero128...)
	pairInfBoth := append(append([]byte{}, zero64...), zero128...)

	// Empty input -> 1
	out, err := runPrecompile(addrPair, nil)
	must(err == nil && bytes.Equal(out, true32), "0x08 empty must return 1")

	// 1-pair non-degeneracy: e(G1, G2) != 1 -> 0 (alone and padded with infinity pairs)
	out, err = runPrecompile(addrPair, pairPos)
	must(err == nil && bytes.Equal(out, false32), "0x08 single valid pair must return 0")
	mixed := append(append(append([]byte{}, pairInfG1...), pairPos...), pairInfG2...)
	out, err = runPrecompile(addrPair, mixed)
	must(err == nil && bytes.Equal(out, false32), "0x08 single valid pair + infinities must return 0")

	// Multi-pair spanning Nethermind's 32-pair chunk boundary (k = 2, 32, 33, 34).
	for _, reps := range []int{1, 16, 17} {
		var buf []byte
		for i := 0; i < reps; i++ {
			buf = append(buf, pairPos...)
			buf = append(buf, pairNeg...)
		}
		out, err = runPrecompile(addrPair, buf)
		must(err == nil && bytes.Equal(out, true32), "0x08 balanced %d pairs must return 1", reps*2)
		if reps == 16 {
			// 33 pairs: 32 balanced + 1 infinity -> 1; 32 balanced + 1 non-zero -> 0
			out, err = runPrecompile(addrPair, append(append([]byte{}, buf...), pairInfBoth...))
			must(err == nil && bytes.Equal(out, true32), "0x08 32 balanced + 1 infinity must return 1")
			out, err = runPrecompile(addrPair, append(append([]byte{}, buf...), pairPos...))
			must(err == nil && bytes.Equal(out, false32), "0x08 32 balanced + 1 extra must return 0")
		}
	}

	// Ordering: valid non-zero pair (would trigger 1-pair short-circuit if unvalidated!) followed by invalid/torsion pair with G1=O MUST fail!
	badT10069 := append(append([]byte{}, zero64...), encG2(&t10069)...)
	badT5864401 := append(append([]byte{}, zero64...), encG2(&t5864401)...)
	badG1Off := make([]byte, 64)
	badG1Off[31] = 1
	badG1Off[63] = 3 // (1, 3) not on y^2 = x^3 + 3
	badG1Pair := append(badG1Off, zero128...)
	badG2Off := append([]byte{}, g2B...)
	badG2Off[127] ^= 1

	for _, tc := range []struct {
		name  string
		input []byte
	}{
		{"[(G1,G2), (O,T_10069)]", append(append([]byte{}, pairPos...), badT10069...)},
		{"[(G1,G2), (O,T_5864401)]", append(append([]byte{}, pairPos...), badT5864401...)},
		{"[(O,G2), (G1_off,O)]", append(append([]byte{}, pairInfG1...), badG1Pair...)},
		{"[(G1,G2), (-G1,G2), (O,G2_off)]", append(append(append([]byte{}, pairPos...), pairNeg...), append(append([]byte{}, zero64...), badG2Off...)...)},
		{"len=191", pairPos[:191]},
		{"len=193", append(append([]byte{}, pairPos...), 0)},
	} {
		_, err = runPrecompile(addrPair, tc.input)
		must(err != nil, "0x08 must reject %s", tc.name)
	}

	fmt.Println("[PASS] Check 3: ECPAIRING 1-pair short-circuit, chunk boundaries (k=2,32,33,34), and validation ordering verified")
}

// Replicates Ethrex CIOS Montgomery mul & sum_of_products bounds on boundary limbs.
func montMulRef(a, b [4]uint64, mod [4]uint64, inv uint64) ([4]uint64, bool) {
	aBig := limbsToBig(a)
	bBig := limbsToBig(b)
	pBig := limbsToBig(mod)
	rInv := new(big.Int).ModInverse(new(big.Int).Lsh(big.NewInt(1), 256), pBig)
	want := new(big.Int).Mul(new(big.Int).Mul(aBig, bBig), rInv)
	want.Mod(want, pBig)

	// Simulate exact 4-round CIOS without 5th carry word (Ethrex fields.rs:131-285).
	var t [5]uint64
	for i := 0; i < 4; i++ {
		var carry uint64
		for j := 0; j < 4; j++ {
			hi, lo := bits.Mul64(a[j], b[i])
			s1, c1 := bits.Add64(t[j], lo, 0)
			s2, c2 := bits.Add64(s1, carry, 0)
			t[j] = s2
			carry = hi + c1 + c2
		}
		var ov uint64
		t[4], ov = bits.Add64(t[4], carry, 0)
		must(ov == 0, "CIOS mul carry overflow")

		m := t[0] * inv
		hi0, lo0 := bits.Mul64(m, mod[0])
		_, c0 := bits.Add64(t[0], lo0, 0)
		carry = hi0 + c0
		for j := 1; j < 4; j++ {
			hi, lo := bits.Mul64(m, mod[j])
			s1, c1 := bits.Add64(t[j], lo, 0)
			s2, c2 := bits.Add64(s1, carry, 0)
			t[j-1] = s2
			carry = hi + c1 + c2
		}
		s, c := bits.Add64(t[4], carry, 0)
		must(c == 0, "CIOS red carry overflow")
		t[3] = s
		t[4] = 0
	}
	resBig := limbsToBig([4]uint64{t[0], t[1], t[2], t[3]})
	must(resBig.Cmp(new(big.Int).Lsh(pBig, 1)) < 0, "CIOS unreduced must be < 2p")
	reduced := false
	if resBig.Cmp(pBig) >= 0 {
		resBig.Sub(resBig, pBig)
		reduced = true
	}
	must(resBig.Cmp(want) == 0, "CIOS mul mismatch")
	return bigToLimbs(resBig), reduced
}

func limbsToBig(l [4]uint64) *big.Int {
	res := new(big.Int)
	for i := 3; i >= 0; i-- {
		res.Lsh(res, 64)
		res.Or(res, new(big.Int).SetUint64(l[i]))
	}
	return res
}

func bigToLimbs(x *big.Int) [4]uint64 {
	var out [4]uint64
	b := x.Bytes()
	var buf [32]byte
	copy(buf[32-len(b):], b)
	for i := 0; i < 4; i++ {
		off := 24 - 8*i
		for j := 0; j < 8; j++ {
			out[i] = (out[i] << 8) | uint64(buf[off+j])
		}
	}
	return out
}

func check4EcmulGLVAndADX() {
	_, _, g1, _ := bn254.Generators()
	g1B := encG1(&g1)

	// Ethrex Babai GLV lattice constants (vendor/ethrex/crates/common/crypto/bn254.rs:593-604).
	glvG1, _ := new(big.Int).SetString("24ccef014a773d2d25398fd0300ff6565", 16)
	glvG2, _ := new(big.Int).SetString("2d91d232ec7e0b3d7", 16)
	glvN11, _ := new(big.Int).SetString("6f4d8248eeb859fc8211bbeb7d4f1128", 16)
	glvN12, _ := new(big.Int).SetString("89d3256894d213e3", 16)
	glvN22, _ := new(big.Int).SetString("6f4d8248eeb859fd0be4e1541221250b", 16)
	glvBeta, _ := new(big.Int).SetString("21888242871839275220042445260109153167277707414472061641714758635765020556616", 10)
	lam := new(big.Int).Mul(glvN11, new(big.Int).ModInverse(glvN12, rOrd))
	lam.Mod(lam, rOrd)

	// Check phi(G1) = (GLV_BETA * G1.X, G1.Y) == [lambda]G1.
	var phiG1 bn254.G1Affine
	phiG1.X.SetBigInt(glvBeta)
	phiG1.X.Mul(&phiG1.X, &g1.X)
	phiG1.Y = g1.Y
	outLam, err := runPrecompile(addrMul, append(append([]byte{}, g1B...), encScalar(lam)...))
	must(err == nil && bytes.Equal(outLam, encG1(&phiG1)), "0x07(G1, lambda) must equal (GLV_BETA*x, y)")

	two128 := new(big.Int).Lsh(big.NewInt(1), 128)
	two256 := new(big.Int).Lsh(big.NewInt(1), 256)
	u256Max := new(big.Int).Sub(two256, big.NewInt(1))

	scalars := []*big.Int{
		big.NewInt(0),
		big.NewInt(1),
		big.NewInt(2),
		big.NewInt(65535), // 2^16 - 1 (SMALL_SCALAR_BITS)
		big.NewInt(65536), // 2^16 (first GLV scalar)
		new(big.Int).Lsh(big.NewInt(1), 127),
		new(big.Int).Sub(two128, big.NewInt(1)),
		two128,
		new(big.Int).Sub(lam, big.NewInt(1)),
		lam,
		new(big.Int).Add(lam, big.NewInt(1)),
		new(big.Int).Sub(rOrd, big.NewInt(1)),
		rOrd,
		new(big.Int).Add(rOrd, big.NewInt(1)),
		new(big.Int).Sub(pMod, big.NewInt(1)),
		pMod,
		new(big.Int).Add(pMod, big.NewInt(1)),
		u256Max,
	}

	for _, s := range scalars {
		// 1. Run geth 0x07 precompile on (G1, s).
		gotGeth, err := runPrecompile(addrMul, append(append([]byte{}, g1B...), encScalar(s)...))
		must(err == nil, "0x07 failed on scalar %s: %v", s.String(), err)

		// 2. Compute Babai GLV split on k = s mod r, reconstruct k1*G1 + k2*phi(G1) and compare.
		k := new(big.Int).Mod(s, rOrd)
		c1 := new(big.Int).Rsh(new(big.Int).Mul(k, glvG1), 256)
		c2 := new(big.Int).Rsh(new(big.Int).Mul(k, glvG2), 256)
		must(c1.Cmp(two128) < 0 && c2.Cmp(two128) < 0, "Babai c1/c2 >= 2^128")

		k1 := new(big.Int).Sub(new(big.Int).Sub(k, new(big.Int).Mul(c1, glvN11)), new(big.Int).Mul(c2, glvN12))
		k2 := new(big.Int).Sub(new(big.Int).Mul(c1, glvN12), new(big.Int).Mul(c2, glvN22))
		must(new(big.Int).Abs(k1).Cmp(two128) < 0 && new(big.Int).Abs(k2).Cmp(two128) < 0, "GLV halves >= 2^128")

		recon := new(big.Int).Add(k1, new(big.Int).Mul(lam, k2))
		recon.Mod(recon, rOrd)
		must(recon.Cmp(k) == 0, "GLV decomposition k1 + lambda*k2 != k mod r")

		var p1, p2, sum bn254.G1Affine
		p1.ScalarMultiplication(&g1, new(big.Int).Abs(k1))
		if k1.Sign() < 0 {
			p1.Neg(&p1)
		}
		p2.ScalarMultiplication(&phiG1, new(big.Int).Abs(k2))
		if k2.Sign() < 0 {
			p2.Neg(&p2)
		}
		sum.Add(&p1, &p2)
		must(bytes.Equal(encG1(&sum), gotGeth), "GLV result != geth 0x07 on scalar %s", s.String())
	}

	// Verify (O, u256::MAX) -> O and (invalid_G1, 0) -> error.
	outInf, err := runPrecompile(addrMul, append(append([]byte{}, zero64...), encScalar(u256Max)...))
	must(err == nil && bytes.Equal(outInf, zero64), "0x07(O, u256::MAX) must return O")
	badPt := make([]byte, 64)
	badPt[31] = 1
	badPt[63] = 3
	_, errBad := runPrecompile(addrMul, append(badPt, make([]byte, 32)...))
	must(errBad != nil, "0x07(invalid_G1, 0) must fail")

	// Ethrex ADX CIOS limb-boundary checks (0, 1, p-1, 2p-1 intermediate, [MaxUint64,MaxUint64,MaxUint64,0], etc.).
	modLimbs := [4]uint64{0x3c208c16d87cfd47, 0x97816a916871ca8d, 0xb85045b68181585d, 0x30644e72e131a029}
	inv64 := uint64(0x87d20782e4866389)
	must(modLimbs[0]*inv64 == ^uint64(0), "MODULUS_AND_INV[4] must equal -p^-1 mod 2^64")

	// Verify x86::add / x86::sub limb boundaries: 0+0, (p-1)+1=p, (p-1)+(p-1)=2p-2 (< 2p-1 < 2^255), 0-(p-1).
	pm1Big := new(big.Int).Sub(pMod, big.NewInt(1))
	twoPMinus1 := new(big.Int).Sub(new(big.Int).Lsh(pMod, 1), big.NewInt(1))
	must(twoPMinus1.BitLen() == 255, "2p - 1 must fit in 255 bits (no 5th carry word)")
	for _, pair := range [][2]*big.Int{
		{big.NewInt(0), big.NewInt(0)},
		{pm1Big, big.NewInt(1)},
		{pm1Big, pm1Big},
		{big.NewInt(0), pm1Big},
		{pm1Big, big.NewInt(0)},
	} {
		sum := new(big.Int).Add(pair[0], pair[1])
		must(sum.Cmp(twoPMinus1) < 0, "a+b for a,b<p must be <= 2p-2 < 2p-1")
		if sum.Cmp(pMod) >= 0 {
			sum.Sub(sum, pMod)
		}
		wantAdd := new(big.Int).Mod(new(big.Int).Add(pair[0], pair[1]), pMod)
		must(sum.Cmp(wantAdd) == 0, "x86::add boundary mismatch")

		diff := new(big.Int).Sub(pair[0], pair[1])
		if diff.Sign() < 0 {
			diff.Add(diff, pMod)
		}
		wantSub := new(big.Int).Mod(new(big.Int).Sub(pair[0], pair[1]), pMod)
		must(diff.Cmp(wantSub) == 0, "x86::sub boundary mismatch")
	}

	// Verify width-5 wNAF reconstruction on GLV boundary magnitudes including 2^128 - 1 (u128::MAX).
	wnafCheck := func(val *big.Int) int {
		k := new(big.Int).Set(val)
		var digits []int
		for k.Sign() > 0 {
			if k.Bit(0) == 1 {
				win := int(k.Uint64() & 31)
				if win >= 16 {
					d := win - 32
					k.Add(k, big.NewInt(int64(-d)))
					digits = append(digits, d)
				} else {
					k.Sub(k, big.NewInt(int64(win)))
					digits = append(digits, win)
				}
			} else {
				digits = append(digits, 0)
			}
			k.Rsh(k, 1)
		}
		must(len(digits) <= 130, "wNAF length %d exceeds MAX_WNAF_DIGITS=130", len(digits))
		acc := big.NewInt(0)
		for i := len(digits) - 1; i >= 0; i-- {
			acc.Lsh(acc, 1)
			acc.Add(acc, big.NewInt(int64(digits[i])))
		}
		must(acc.Cmp(val) == 0, "wNAF reconstruction mismatch for %s", val.String())
		return len(digits)
	}
	maxWnafLen := wnafCheck(new(big.Int).Sub(two128, big.NewInt(1)))
	must(maxWnafLen == 129, "wNAF(2^128-1) expected len 129, got %d", maxWnafLen)
	wnafCheck(big.NewInt(0))
	wnafCheck(big.NewInt(1))
	wnafCheck(new(big.Int).Lsh(big.NewInt(1), 127))

	edgeLimbs := [][4]uint64{
		{0, 0, 0, 0},
		{1, 0, 0, 0},
		{modLimbs[0] - 1, modLimbs[1], modLimbs[2], modLimbs[3]}, // p - 1
		{modLimbs[0] - 2, modLimbs[1], modLimbs[2], modLimbs[3]}, // p - 2
		{^uint64(0), ^uint64(0), ^uint64(0), 0},
		{0, 0, 0, modLimbs[3]},
	}
	// Add deterministic pseudo-random near-p elements so final conditional subtraction (>= p) is exercised.
	cur := new(big.Int).Sub(pMod, big.NewInt(17))
	for i := 0; i < 16; i++ {
		edgeLimbs = append(edgeLimbs, bigToLimbs(cur))
		cur = new(big.Int).Mod(new(big.Int).Mul(cur, big.NewInt(6364136223846793005)), pMod)
	}
	redHits := 0
	for _, a := range edgeLimbs {
		for _, b := range edgeLimbs {
			_, red := montMulRef(a, b, modLimbs, inv64)
			if red {
				redHits++
			}
			// Verify sum_of_products bound: (a*b + (p-1)^2 + (2^256-1)*p) / 2^256 < 2*p.
			aB, bB := limbsToBig(a), limbsToBig(b)
			num := new(big.Int).Add(
				new(big.Int).Mul(aB, bB),
				new(big.Int).Mul(pm1Big, pm1Big),
			)
			num.Add(num, new(big.Int).Mul(u256Max, pMod))
			num.Rsh(num, 256)
			must(num.Cmp(new(big.Int).Lsh(pMod, 1)) < 0, "sum_of_products unreduced bound >= 2p")
		}
	}
	must(redHits > 0, "expected at least one CIOS final-sub >= p hit")

	fmt.Printf("[PASS] Check 4: ECMUL GLV boundary scalars (%d vectors), width-5 wNAF (maxLen=%d<=130), & ADX CIOS (%d pairs, final-sub=%d) verified\n",
		len(scalars), maxWnafLen, len(edgeLimbs)*len(edgeLimbs), redHits)
}

func main() {
	t10069, t5864401, _, _ := check1G2Subgroup()
	check2AffineAddG1()
	check3PairingShortCircuitAndOrdering(t10069, t5864401)
	check4EcmulGLVAndADX()
	fmt.Println("\nALL CHECKS PASSED")
}
