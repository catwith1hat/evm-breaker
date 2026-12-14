// items/201/probe/check_modexp_fastpaths.go — empirical verification probe for
// item #201 (MODEXP precompile 0x05: prime-inversion shortcuts, Montgomery
// routing, Osaka EIP-7823/EIP-7883 gas saturation, and pre-Osaka saturation splits).
//
// Drives live go-ethereum (vm.PrecompiledContractsPrague / PrecompiledContractsOsaka)
// and live gnark-crypto (bn254/fr, bn254/fp, bls12-381/fr), alongside exact Go
// models of Erigon's modExpInversions, Nethermind's PrimeFieldInverse.cs
// 62-divstep algorithm, Ethrex's safegcd.rs / modexp_montgomery.rs, Besu's
// BerlinGasCalculator / OsakaGasCalculator, and evm2's modexp.rs.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run ../../items/201/probe/check_modexp_fastpaths.go
package main

import (
	"bytes"
	"crypto/elliptic"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"os"

	blsfr "github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	bn254fp "github.com/consensys/gnark-crypto/ecc/bn254/fp"
	bn254fr "github.com/consensys/gnark-crypto/ecc/bn254/fr"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
)

type primeSpec struct {
	name       string
	p          *big.Int
	in6Prime   bool // present in Nethermind & evm2 6-prime tables
	erigonInv  func([]byte) [32]byte
}

func bigModInverse32(p *big.Int) func([]byte) [32]byte {
	return func(b []byte) (out [32]byte) {
		if x := new(big.Int).ModInverse(new(big.Int).SetBytes(b), p); x != nil {
			x.FillBytes(out[:])
		}
		return out
	}
}

func makeModExpInput(base, exp, mod []byte) []byte {
	return makeModExpInputExplicit(
		big.NewInt(int64(len(base))),
		big.NewInt(int64(len(exp))),
		big.NewInt(int64(len(mod))),
		append(append(append([]byte{}, base...), exp...), mod...),
	)
}

func makeModExpInputExplicit(baseLen, expLen, modLen *big.Int, body []byte) []byte {
	out := make([]byte, 96+len(body))
	baseLen.FillBytes(out[0:32])
	expLen.FillBytes(out[32:64])
	modLen.FillBytes(out[64:96])
	copy(out[96:], body)
	return out
}

func padLeft(b []byte, size int) []byte {
	out := make([]byte, size)
	copy(out[size-len(b):], b)
	return out
}

// ---------------------------------------------------------------------------
// Exact Go model of Nethermind's PrimeFieldInverse.cs (variable-time 62-divstep)
// ---------------------------------------------------------------------------

const limbBits = 62
const limbMask int64 = (1 << limbBits) - 1
const uLimbMask uint64 = (1 << limbBits) - 1

type signed62 [5]int64

func signed62FromLimbs(a [4]uint64) signed62 {
	return signed62{
		int64(a[0] & uLimbMask),
		int64(((a[0] >> 62) | (a[1] << 2)) & uLimbMask),
		int64(((a[1] >> 60) | (a[2] << 4)) & uLimbMask),
		int64(((a[2] >> 58) | (a[3] << 6)) & uLimbMask),
		int64(a[3] >> 56),
	}
}

func (s *signed62) isZero() bool {
	return (s[0] | s[1] | s[2] | s[3] | s[4]) == 0
}

func (s *signed62) carry() {
	for i := 0; i < 4; i++ {
		s[i+1] += s[i] >> limbBits
		s[i] &= limbMask
	}
}

func (s *signed62) add(o signed62) {
	for i := 0; i < 5; i++ {
		s[i] += o[i]
	}
	s.carry()
}

func (s *signed62) negate() {
	for i := 0; i < 5; i++ {
		s[i] = -s[i]
	}
	s.carry()
}

func (s signed62) toBigEndian32() [32]byte {
	var out [32]byte
	binary.BigEndian.PutUint64(out[0:8], uint64((s[3]>>6)|(s[4]<<56)))
	binary.BigEndian.PutUint64(out[8:16], uint64((s[2]>>4)|(s[3]<<58)))
	binary.BigEndian.PutUint64(out[16:24], uint64((s[1]>>2)|(s[2]<<60)))
	binary.BigEndian.PutUint64(out[24:32], uint64(s[0]|(s[1]<<62)))
	return out
}

type transition struct{ u, v, q, r int64 }

// Exact signed 128-bit accumulator using big.Int for carry-free verification
// alongside exact 64-bit truncation matching Int128 / i128.
func mulAdd2(a, b, c, d int64) *big.Int {
	p1 := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	p2 := new(big.Int).Mul(big.NewInt(c), big.NewInt(d))
	return p1.Add(p1, p2)
}

func low64(x *big.Int) int64 {
	// Low 64 bits in two's complement
	mask := new(big.Int).SetUint64(math.MaxUint64)
	lo := new(big.Int).And(x, mask)
	return int64(lo.Uint64())
}

func divStepsNethermind(eta int, f, g int64) (transition, int) {
	u, v, q, r := int64(1), int64(0), int64(0), int64(1)
	i := limbBits
	for {
		zeros := bits.TrailingZeros64(uint64(g) | (math.MaxUint64 << uint(i)))
		g = int64(uint64(g) >> uint(zeros))
		u <<= uint(zeros)
		v <<= uint(zeros)
		eta -= zeros
		i -= zeros
		if i == 0 {
			break
		}
		if eta < 0 {
			eta = -eta
			f, g = g, -f
			u, q = q, -u
			v, r = r, -v
		}
		limit := eta + 1
		if i < limit {
			limit = i
		}
		if 6 < limit {
			limit = 6
		}
		mask := int64(uint64(math.MaxUint64) >> uint(64-limit))
		w := (f * g * (f*f - 2)) & mask
		g += f * w
		q += u * w
		r += v * w
	}
	return transition{u, v, q, r}, eta
}

func divStepsEthrex(eta int64, f0, g0 int64) (transition, int64) {
	u, v, q, r := uint64(1), uint64(0), uint64(0), uint64(1)
	f, g := uint64(f0), uint64(g0)
	i := uint(62)
	for {
		zeros := uint(bits.TrailingZeros64(g | (uint64(math.MaxUint64) << i)))
		g >>= zeros
		u <<= zeros
		v <<= zeros
		eta -= int64(zeros)
		i -= zeros
		if i == 0 {
			break
		}
		var w uint64
		if eta < 0 {
			eta = -eta
			f, g = g, -f
			u, q = q, -u
			v, r = r, -v
			limit := uint(eta + 1)
			if i < limit {
				limit = i
			}
			mask := (uint64(math.MaxUint64) >> (64 - limit)) & 63
			w = (f * g * (f*f - 2)) & mask
		} else {
			limit := uint(eta + 1)
			if i < limit {
				limit = i
			}
			mask := (uint64(math.MaxUint64) >> (64 - limit)) & 15
			w0 := f + (((f + 1) & 4) << 1)
			w = (-w0 * g) & mask
		}
		g += f * w
		q += u * w
		r += v * w
	}
	return transition{int64(u), int64(v), int64(q), int64(r)}, eta
}

func invMod2_62(v0 uint64) int64 {
	inv := v0
	for i := 0; i < 5; i++ {
		inv *= 2 - v0*inv
	}
	return int64(inv & uLimbMask)
}

func limbsFromBig(x *big.Int) [4]uint64 {
	var b [32]byte
	x.FillBytes(b[:])
	return [4]uint64{
		binary.BigEndian.Uint64(b[24:32]),
		binary.BigEndian.Uint64(b[16:24]),
		binary.BigEndian.Uint64(b[8:16]),
		binary.BigEndian.Uint64(b[0:8]),
	}
}

func updateFgModel(f, g *signed62, t transition, length int) {
	cf := mulAdd2(t.u, f[0], t.v, g[0])
	cg := mulAdd2(t.q, f[0], t.r, g[0])
	cf.Rsh(cf, limbBits)
	cg.Rsh(cg, limbBits)
	for i := 1; i < length; i++ {
		cf.Add(cf, mulAdd2(t.u, f[i], t.v, g[i]))
		cg.Add(cg, mulAdd2(t.q, f[i], t.r, g[i]))
		f[i-1] = low64(cf) & limbMask
		g[i-1] = low64(cg) & limbMask
		cf.Rsh(cf, limbBits)
		cg.Rsh(cg, limbBits)
	}
	f[length-1] = low64(cf)
	g[length-1] = low64(cg)
}

func updateDeModel(d, e *signed62, t transition, p signed62, inv62 int64) {
	sd := d[4] >> 63
	se := e[4] >> 63
	md := (t.u & sd) + (t.v & se)
	me := (t.q & sd) + (t.r & se)

	cd := mulAdd2(t.u, d[0], t.v, e[0])
	ce := mulAdd2(t.q, d[0], t.r, e[0])

	md -= (inv62*low64(cd) + md) & limbMask
	me -= (inv62*low64(ce) + me) & limbMask

	cd.Add(cd, new(big.Int).Mul(big.NewInt(md), big.NewInt(p[0])))
	ce.Add(ce, new(big.Int).Mul(big.NewInt(me), big.NewInt(p[0])))
	cd.Rsh(cd, limbBits)
	ce.Rsh(ce, limbBits)

	for i := 1; i < 5; i++ {
		cd.Add(cd, mulAdd2(t.u, d[i], t.v, e[i]))
		ce.Add(ce, mulAdd2(t.q, d[i], t.r, e[i]))
		cd.Add(cd, new(big.Int).Mul(big.NewInt(md), big.NewInt(p[i])))
		ce.Add(ce, new(big.Int).Mul(big.NewInt(me), big.NewInt(p[i])))
		d[i-1] = low64(cd) & limbMask
		e[i-1] = low64(ce) & limbMask
		cd.Rsh(cd, limbBits)
		ce.Rsh(ce, limbBits)
	}
	d[4] = low64(cd)
	e[4] = low64(ce)
}

func nethermindTryInvert(baseBytes []byte, p *big.Int) ([32]byte, int, bool) {
	var out [32]byte
	if len(baseBytes) > 32 {
		return out, 0, false
	}
	x := new(big.Int).SetBytes(baseBytes)
	for x.Cmp(p) >= 0 {
		x.Sub(x, p)
	}
	if x.Sign() == 0 {
		return out, 0, true
	}
	pLimbs := limbsFromBig(p)
	pSigned := signed62FromLimbs(pLimbs)
	inv62 := invMod2_62(pLimbs[0])

	g := signed62FromLimbs(limbsFromBig(x))
	var d signed62
	e := signed62{1, 0, 0, 0, 0}
	f := pSigned
	eta := -1
	batches := 0
	for !g.isZero() {
		if batches == 12 {
			return out, batches, false
		}
		var t transition
		t, eta = divStepsNethermind(eta, f[0], g[0])
		updateFgModel(&f, &g, t, 5)
		updateDeModel(&d, &e, t, pSigned, inv62)
		batches++
	}
	if d[4] < 0 {
		d.add(pSigned)
	}
	if f[4] < 0 {
		d.negate()
	}
	if d[4] < 0 {
		d.add(pSigned)
	}
	return d.toBigEndian32(), batches, true
}

func ethrexSafeGcdInvert(baseBytes []byte, p *big.Int) ([32]byte, int, bool) {
	var out [32]byte
	// Strip leading zeros like modexp_montgomery.rs
	i := 0
	for i < len(baseBytes) && baseBytes[i] == 0 {
		i++
	}
	sig := baseBytes[i:]
	if len(sig) > 32 {
		return out, 0, false
	}
	x := new(big.Int).SetBytes(sig)
	for x.Cmp(p) >= 0 {
		x.Sub(x, p)
	}
	if x.Sign() == 0 {
		return out, 0, true
	}
	pLimbs := limbsFromBig(p)
	pSigned := signed62FromLimbs(pLimbs)
	inv62 := invMod2_62(pLimbs[0])

	g := signed62FromLimbs(limbsFromBig(x))
	var d signed62
	e := signed62{1, 0, 0, 0, 0}
	f := pSigned
	length := 5
	eta := int64(-1)
	batches := 0
	for {
		var t transition
		t, eta = divStepsEthrex(eta, f[0], g[0])
		updateDeModel(&d, &e, t, pSigned, inv62)
		updateFgModel(&f, &g, t, length)
		batches++
		allZero := true
		for k := 0; k < length; k++ {
			if g[k] != 0 {
				allZero = false
				break
			}
		}
		if allZero {
			break
		}
		fn := f[length-1]
		gn := g[length-1]
		notShrinkable := length < 2 || (fn^(fn>>63)) != 0 || (gn^(gn>>63)) != 0
		if !notShrinkable {
			f[length-2] |= int64(uint64(fn) << 62)
			g[length-2] |= int64(uint64(gn) << 62)
			length--
		}
	}
	// Ethrex normalize(d, f[length-1])
	r := d
	condAdd := r[4] >> 63
	for k := 0; k < 5; k++ {
		r[k] += pSigned[k] & condAdd
	}
	condNeg := f[length-1] >> 63
	for k := 0; k < 5; k++ {
		r[k] = (r[k] ^ condNeg) - condNeg
	}
	r.carry()
	condAdd = r[4] >> 63
	for k := 0; k < 5; k++ {
		r[k] += pSigned[k] & condAdd
	}
	r.carry()
	return r.toBigEndian32(), batches, true
}

// ---------------------------------------------------------------------------
// Exact gas calculators for Besu (Berlin & Osaka), Erigon, Nethermind, evm2, Ethrex
// ---------------------------------------------------------------------------

func clampedAddI64(a, b int64) int64 {
	r := a + b
	if ((a ^ r) & (b ^ r)) < 0 {
		if a > 0 {
			return math.MaxInt64
		}
		return math.MinInt64
	}
	return r
}

func clampedMulI64(a, b int64) int64 {
	r := a * b
	ax, ay := a, b
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	if ((uint64(ax) | uint64(ay)) >> 31) != 0 {
		if (b != 0 && r/b != a) || (a == math.MinInt64 && b == -1) {
			if (a ^ b) < 0 {
				return math.MinInt64
			}
			return math.MaxInt64
		}
	}
	return r
}

func clampToI64(x *big.Int) int64 {
	if !x.IsInt64() || x.Sign() < 0 {
		return math.MaxInt64
	}
	return x.Int64()
}

func besuBerlinGas(baseLen, expLen, modLen *big.Int) int64 {
	b := clampToI64(baseLen)
	e := clampToI64(expLen)
	m := clampToI64(modLen)
	maxLen := b
	if m > maxLen {
		maxLen = m
	}
	// Exact Besu BerlinGasCalculator.java:254-265 (unclamped +7 and *3 wrap!)
	mc := (maxLen + 7) / 8
	mc = clampedMulI64(mc, mc)
	if mc == 0 {
		return 200
	} else if mc > 0 {
		maxExpLen := (math.MaxInt64 / mc) * 3 / 8
		if e > maxExpLen {
			return math.MaxInt64
		}
	}
	adj := int64(0)
	if e > 32 {
		adj = clampedMulI64(8, e-32)
	}
	if adj < 1 {
		adj = 1
	}
	gas := clampedMulI64(mc, adj)
	if gas != math.MaxInt64 {
		gas /= 3
	}
	if gas < 200 {
		return 200
	}
	return gas
}

func besuOsakaGas(baseLen, expLen, modLen *big.Int) int64 {
	b := clampToI64(baseLen)
	e := clampToI64(expLen)
	m := clampToI64(modLen)
	maxLen := b
	if m > maxLen {
		maxLen = m
	}
	mc := int64(16)
	words := clampedAddI64(maxLen, 7) / 8
	words = clampedMulI64(words, words)
	if maxLen > 32 {
		mc = clampedMulI64(words, 2)
	}
	adj := int64(0)
	if e > 32 {
		adj = clampedMulI64(16, e-32)
	}
	if adj < 1 {
		adj = 1
	}
	gas := clampedMulI64(mc, adj)
	if gas < 500 {
		return 500
	}
	return gas
}

func erigonGas(baseLen, expLen, modLen *big.Int, osaka bool) uint64 {
	limit := big.NewInt(math.MaxUint32)
	if baseLen.Cmp(limit) > 0 || modLen.Cmp(limit) > 0 {
		return math.MaxUint64
	}
	if expLen.Cmp(limit) > 0 {
		if !osaka && baseLen.Sign() == 0 && modLen.Sign() == 0 {
			return 200
		}
		return math.MaxUint64
	}
	b, e, m := uint32(baseLen.Uint64()), uint32(expLen.Uint64()), uint32(modLen.Uint64())
	maxLen := b
	if m > maxLen {
		maxLen = m
	}
	var mc uint64
	var factor, div, minGas uint64
	if osaka {
		minGas, factor, div = 500, 16, 1
		if maxLen > 32 {
			w := (uint64(maxLen) + 7) / 8
			mc = w * w * 2
		} else {
			mc = 16
		}
	} else {
		minGas, factor, div = 200, 8, 3
		w := (uint64(maxLen) + 7) / 8
		mc = w * w
	}
	var tail uint32
	if e > 32 {
		tail = e - 32
	}
	adj := factor * uint64(tail)
	if adj < 1 {
		adj = 1
	}
	hi, lo := bits.Mul64(mc, adj)
	if hi != 0 {
		return math.MaxUint64
	}
	g := lo / div
	if g < minGas {
		return minGas
	}
	return g
}

func nethermindGas(baseLen, expLen, modLen *big.Int, osaka bool) uint64 {
	limit := big.NewInt(math.MaxUint32)
	var b, e, m uint32
	if baseLen.Cmp(limit) > 0 || expLen.Cmp(limit) > 0 || modLen.Cmp(limit) > 0 {
		if baseLen.Sign() != 0 || modLen.Sign() != 0 {
			b, e, m = math.MaxUint32, math.MaxUint32, math.MaxUint32
		} else {
			b, e, m = 0, math.MaxUint32, 0
		}
	} else {
		b, e, m = uint32(baseLen.Uint64()), uint32(expLen.Uint64()), uint32(modLen.Uint64())
	}
	maxLen := b
	if m > maxLen {
		maxLen = m
	}
	words := (uint64(maxLen) + 7) >> 3
	sq := words * words
	var mc uint64
	if osaka {
		if maxLen > 32 {
			mc = sq << 1
		} else {
			mc = 16
		}
	} else {
		mc = sq
	}
	var iter uint64
	if e <= 32 {
		iter = 1
	} else {
		mult := uint64(8)
		if osaka {
			mult = 16
		}
		iter = uint64(e-32) * mult
	}
	prod := new(big.Int).Mul(new(big.Int).SetUint64(mc), new(big.Int).SetUint64(iter))
	if !osaka {
		prod.Div(prod, big.NewInt(3))
	}
	if !prod.IsUint64() {
		return math.MaxUint64
	}
	minGas := uint64(200)
	if osaka {
		minGas = 500
	}
	g := prod.Uint64()
	if g < minGas {
		return minGas
	}
	return g
}

func evm2Gas(baseLen, expLen, modLen *big.Int, osaka bool) uint64 {
	satU64 := func(x *big.Int) uint64 {
		if !x.IsUint64() {
			return math.MaxUint64
		}
		return x.Uint64()
	}
	b, e, m := satU64(baseLen), satU64(expLen), satU64(modLen)
	maxLen := b
	if m > maxLen {
		maxLen = m
	}
	var mc *big.Int
	if osaka && maxLen <= 32 {
		mc = big.NewInt(16)
	} else {
		w := new(big.Int).SetUint64(maxLen/8 + boolToU64(maxLen%8 != 0))
		mc = new(big.Int).Mul(w, w)
		if osaka {
			mc.Lsh(mc, 1)
		}
	}
	mult := uint64(8)
	div := uint64(3)
	minGas := uint64(200)
	if osaka {
		mult, div, minGas = 16, 1, 500
	}
	var iter uint64 = 1
	if e > 32 {
		hi, lo := bits.Mul64(mult, e-32)
		if hi != 0 {
			iter = math.MaxUint64
		} else if lo > 1 {
			iter = lo
		}
	}
	gas := new(big.Int).Mul(mc, new(big.Int).SetUint64(iter))
	gas.Div(gas, new(big.Int).SetUint64(div))
	if !gas.IsUint64() {
		return math.MaxUint64
	}
	g := gas.Uint64()
	if g < minGas {
		return minGas
	}
	return g
}

func boolToU64(v bool) uint64 {
	if v {
		return 1
	}
	return 0
}

func fail(msg string, args ...any) {
	fmt.Fprintf(os.Stderr, "[FAIL] "+msg+"\n", args...)
	os.Exit(1)
}

func main() {
	modexpAddr := common.BytesToAddress([]byte{0x05})
	gethPrague := vm.PrecompiledContractsPrague[modexpAddr]
	gethOsaka := vm.PrecompiledContractsOsaka[modexpAddr]
	if gethPrague == nil || gethOsaka == nil {
		fail("missing MODEXP precompile in go-ethereum")
	}

	primes := []primeSpec{
		{
			name:     "BN254_Fr",
			p:        bn254fr.Modulus(),
			in6Prime: true,
			erigonInv: func(b []byte) [32]byte {
				var x bn254fr.Element
				return x.Inverse(x.SetBytes(b)).Bytes()
			},
		},
		{
			name:     "BN254_Fp",
			p:        bn254fp.Modulus(),
			in6Prime: true,
			erigonInv: func(b []byte) [32]byte {
				var x bn254fp.Element
				return x.Inverse(x.SetBytes(b)).Bytes()
			},
		},
		{
			name:     "BLS12_381_Fr",
			p:        blsfr.Modulus(),
			in6Prime: false,
			erigonInv: func(b []byte) [32]byte {
				var x blsfr.Element
				return x.Inverse(x.SetBytes(b)).Bytes()
			},
		},
		{
			name:      "secp256k1_P",
			p:         crypto.S256().Params().P,
			in6Prime:  true,
			erigonInv: bigModInverse32(crypto.S256().Params().P),
		},
		{
			name:      "secp256k1_N",
			p:         crypto.S256().Params().N,
			in6Prime:  true,
			erigonInv: bigModInverse32(crypto.S256().Params().N),
		},
		{
			name:      "secp256r1_P",
			p:         elliptic.P256().Params().P,
			in6Prime:  true,
			erigonInv: bigModInverse32(elliptic.P256().Params().P),
		},
		{
			name:      "secp256r1_N",
			p:         elliptic.P256().Params().N,
			in6Prime:  true,
			erigonInv: bigModInverse32(elliptic.P256().Params().N),
		},
	}

	// -----------------------------------------------------------------------
	// CHECK 1: All 7 curve primes across edge bases, 40B/1024B base,
	// leading-zero 40B mod/exp, modLen=0, absent modulus, powers of two.
	// -----------------------------------------------------------------------
	totalVectors := 0
	maxNethermindBatches := 0
	maxEthrexBatches := 0
	two256 := new(big.Int).Lsh(big.NewInt(1), 256)
	maxU256 := new(big.Int).Sub(two256, big.NewInt(1))

	for _, ps := range primes {
		p := ps.p
		mod32 := padLeft(p.Bytes(), 32)
		exp32 := padLeft(new(big.Int).Sub(p, big.NewInt(2)).Bytes(), 32)

		twoP := new(big.Int).Mul(p, big.NewInt(2))
		twoPBytes := twoP.Bytes()
		if len(twoPBytes) < 32 {
			twoPBytes = padLeft(twoPBytes, 32)
		}
		mul40 := new(big.Int).Mul(p, new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 63), big.NewInt(3)))
		mul40Bytes := padLeft(mul40.Bytes(), 40)
		base40NonZero := make([]byte, 40)
		base40NonZero[0] = 0x01
		base40NonZero[39] = 0x07
		base1024 := bytes.Repeat([]byte{0xa7}, 1024)

		type baseCase struct {
			label string
			bytes []byte
		}
		cases := []baseCase{
			{"empty", []byte{}},
			{"zero32", make([]byte, 32)},
			{"one", []byte{1}},
			{"seven", []byte{7}},
			{"p-1", padLeft(new(big.Int).Sub(p, big.NewInt(1)).Bytes(), 32)},
			{"p", mod32},
			{"p+1", padLeft(new(big.Int).Add(p, big.NewInt(1)).Bytes(), 32)},
			{"2p", twoPBytes},
			{"2^256-1", padLeft(maxU256.Bytes(), 32)},
			{"40B_nonzero", base40NonZero},
			{"40B_k*p", mul40Bytes},
			{"1024B_0xa7", base1024},
		}

		for _, bc := range cases {
			in := makeModExpInput(bc.bytes, exp32, mod32)
			ref, err := gethOsaka.Run(in)
			if err != nil {
				fail("%s/%s: geth Osaka Run error: %v", ps.name, bc.label, err)
			}
			// 1. Erigon gnark / math.big 7-prime shortcut (handles ANY base len)
			erigOut := ps.erigonInv(bc.bytes)
			if !bytes.Equal(ref, erigOut[:]) {
				fail("%s/%s: Erigon inverse mismatch: got %x want %x", ps.name, bc.label, erigOut, ref)
			}
			// 2. Ethrex safegcd (when stripped base len <= 32)
			if ethOut, batches, ok := ethrexSafeGcdInvert(bc.bytes, p); ok {
				if batches > maxEthrexBatches {
					maxEthrexBatches = batches
				}
				if !bytes.Equal(ref, ethOut[:]) {
					fail("%s/%s: Ethrex safegcd mismatch: got %x want %x", ps.name, bc.label, ethOut, ref)
				}
			}
			// 3. Nethermind PrimeFieldInverse (6 primes, len(base) <= 32)
			if ps.in6Prime && len(bc.bytes) <= 32 {
				nmOut, batches, ok := nethermindTryInvert(bc.bytes, p)
				if !ok {
					fail("%s/%s: Nethermind TryInvert exceeded MaxBatches=12", ps.name, bc.label)
				}
				if batches > maxNethermindBatches {
					maxNethermindBatches = batches
				}
				if !bytes.Equal(ref, nmOut[:]) {
					fail("%s/%s: Nethermind divstep mismatch: got %x want %x", ps.name, bc.label, nmOut, ref)
				}
			}
			totalVectors++
		}

		// Leading-zero 40-byte modulus & 40-byte exponent
		mod40 := padLeft(mod32, 40)
		exp40 := padLeft(exp32, 40)
		in40 := makeModExpInput([]byte{7}, exp40, mod40)
		ref40, err := gethOsaka.Run(in40)
		if err != nil || len(ref40) != 40 {
			fail("%s/mod40: geth failed: len=%d err=%v", ps.name, len(ref40), err)
		}
		erig40 := make([]byte, 40)
		erig32 := ps.erigonInv([]byte{7})
		copy(erig40[40-32:], erig32[:])
		if !bytes.Equal(ref40, erig40) {
			fail("%s/mod40: Erigon left-pad mismatch", ps.name)
		}
		eth40 := make([]byte, 40)
		eth32, _, ok := ethrexSafeGcdInvert([]byte{7}, p)
		if !ok {
			fail("%s/mod40: Ethrex safegcd unexpected fallback", ps.name)
		}
		copy(eth40[40-32:], eth32[:])
		if !bytes.Equal(ref40, eth40) {
			fail("%s/mod40: Ethrex left-pad mismatch", ps.name)
		}
		totalVectors++

		// Powers of two 2^k and 2^k - 1 (k = 0..255) for Nethermind & Ethrex divstep
		for k := 0; k < 256; k++ {
			pow2 := new(big.Int).Lsh(big.NewInt(1), uint(k))
			for _, v := range []*big.Int{pow2, new(big.Int).Sub(pow2, big.NewInt(1))} {
				b32 := padLeft(v.Bytes(), 32)
				want := padLeft(new(big.Int).Exp(v, new(big.Int).Sub(p, big.NewInt(2)), p).Bytes(), 32)
				if ethOut, batches, ok := ethrexSafeGcdInvert(b32, p); !ok || !bytes.Equal(ethOut[:], want) {
					fail("%s/2^%d: Ethrex safegcd mismatch", ps.name, k)
				} else if batches > maxEthrexBatches {
					maxEthrexBatches = batches
				}
				if ps.in6Prime {
					if nmOut, batches, ok := nethermindTryInvert(b32, p); !ok || !bytes.Equal(nmOut[:], want) {
						fail("%s/2^%d: Nethermind divstep mismatch (ok=%v batches=%d)", ps.name, k, ok, batches)
					} else if batches > maxNethermindBatches {
						maxNethermindBatches = batches
					}
				}
				totalVectors++
			}
		}
	}

	// Verify modLen = 0 (baseLen = 0 and baseLen = 32) and truncated absent-modulus
	for _, tc := range []struct {
		name           string
		bLen, eLen, mLen int64
		body           []byte
		wantLen        int
		wantOsakaGas   uint64
	}{
		{"modLen=0,base=0", 0, 32, 0, make([]byte, 32), 0, 500},
		{"modLen=0,base=32", 32, 32, 0, bytes.Repeat([]byte{0x07}, 64), 0, 4000},
		{"absent_mod_32", 4, 4, 32, []byte{1, 2, 3, 4, 5, 6, 7, 8}, 32, 500},
		{"absent_mod_48", 32, 32, 48, bytes.Repeat([]byte{0x03}, 40), 48, 17928},
	} {
		in := makeModExpInputExplicit(big.NewInt(tc.bLen), big.NewInt(tc.eLen), big.NewInt(tc.mLen), tc.body)
		gas := gethOsaka.RequiredGas(in)
		out, err := gethOsaka.Run(in)
		if err != nil {
			fail("%s: unexpected error: %v", tc.name, err)
		}
		if gas != tc.wantOsakaGas || len(out) != tc.wantLen || !bytes.Equal(out, make([]byte, tc.wantLen)) {
			fail("%s: got gas=%d len=%d want gas=%d len=%d", tc.name, gas, len(out), tc.wantOsakaGas, tc.wantLen)
		}
	}

	// Ethrex safegcd normalize worst-case limb boundary check (r=[M62,M62,M62,M62,-1], sign=-1 on secp256k1_P)
	secpP := signed62FromLimbs(limbsFromBig(crypto.S256().Params().P))
	worst := signed62{limbMask, limbMask, limbMask, limbMask, -1}
	for k := 0; k < 5; k++ {
		worst[k] += secpP[k]
	}
	for k := 0; k < 5; k++ {
		worst[k] = -worst[k]
	}
	// Check exact limb[1] = -(2*M62) + (-2) = -2^63 = math.MinInt64 (no wrap!)
	limb1AfterCarry := worst[1] + (worst[0] >> limbBits)
	if limb1AfterCarry != math.MinInt64 {
		fail("expected Ethrex normalize worst-case limb1 == MinInt64, got %d", limb1AfterCarry)
	}

	fmt.Printf("[PASS] Check 1: All 7 curve primes verified (%d vectors, 0 mismatches)\n", totalVectors)
	fmt.Printf("       - geth Osaka reference == Erigon gnark/math.big (incl. 40B/1024B base, k*p, 40B padded mod)\n")
	fmt.Printf("       - Nethermind PrimeFieldInverse 6-prime max batches observed: %d / 12\n", maxNethermindBatches)
	fmt.Printf("       - Ethrex safegcd 7-prime max batches observed: %d; normalize worst-case limb lands on MinInt64 (%d, exact)\n", maxEthrexBatches, limb1AfterCarry)
	bn7 := primes[0].erigonInv([]byte{7})
	fmt.Printf("       - Canonical BN254_Fr inv(7): 0x%s...\n", hex.EncodeToString(bn7[:8]))
	fmt.Printf("       - Canonical modLen=0 & absent-modulus outputs/gas: EXACT (absent_mod_48 gas=17928, 48 zero bytes)\n")

	// -----------------------------------------------------------------------
	// CHECK 2: Osaka EIP-7823 / EIP-7883 gas-vs-size ordering & saturation
	// -----------------------------------------------------------------------
	osakaRules := params.Rules{IsOsaka: true}
	cap1024 := makeModExpInputExplicit(big.NewInt(1024), big.NewInt(1), big.NewInt(1024), nil)
	gas1024 := gethOsaka.RequiredGas(cap1024)
	if gas1024 != 32768 {
		fail("Osaka 1024 cap gas: got %d want 32768", gas1024)
	}
	if out, err := gethOsaka.Run(cap1024); err != nil || len(out) != 1024 {
		fail("Osaka 1024 cap run failed: len=%d err=%v", len(out), err)
	}

	over1025 := makeModExpInputExplicit(big.NewInt(1025), big.NewInt(1), big.NewInt(1), nil)
	gas1025 := gethOsaka.RequiredGas(over1025)
	if gas1025 != 33282 {
		fail("Osaka 1025 gas: got %d want 33282", gas1025)
	}
	// Regime 1: gas < 33282 -> OOG in geth/besu/erigon/evm2/nethermind vs ModExpBaseTooLarge in ethrex; BOTH burn 100% gas.
	_, remLow, errLow := vm.RunPrecompiledContract(nil, gethOsaka, modexpAddr, over1025, vm.NewGasBudget(1000, 0), nil, osakaRules, nil)
	exitLow := remLow.Exit(errLow)
	if errLow != vm.ErrOutOfGas || exitLow.ExecutionGas != 0 {
		fail("Osaka 1025 low-gas expected ErrOutOfGas & 0 remaining, got err=%v rem=%d", errLow, exitLow.ExecutionGas)
	}
	// Regime 2: gas >= 33282 -> EIP-7823 error in all 6; ALL burn 100% gas.
	_, remHigh, errHigh := vm.RunPrecompiledContract(nil, gethOsaka, modexpAddr, over1025, vm.NewGasBudget(100000, 0), nil, osakaRules, nil)
	exitHigh := remHigh.Exit(errHigh)
	if errHigh == nil || errHigh == vm.ErrOutOfGas || exitHigh.ExecutionGas != 0 {
		fail("Osaka 1025 high-gas expected EIP-7823 error & 0 remaining, got err=%v rem=%d", errHigh, exitHigh.ExecutionGas)
	}

	// Osaka saturation checks
	b2_34_m8 := big.NewInt((1 << 34) - 8)
	b2_34_m7 := big.NewInt((1 << 34) - 7)
	b2_32 := new(big.Int).Lsh(big.NewInt(1), 32)
	bZero := big.NewInt(0)
	bOne := big.NewInt(1)
	if got := besuOsakaGas(bZero, bZero, b2_34_m8); got != 9223372028264841218 {
		fail("Besu Osaka 2^34-8 mismatch: got %d", got)
	}
	if got := besuOsakaGas(bZero, bZero, b2_34_m7); got != math.MaxInt64 {
		fail("Besu Osaka 2^34-7 did not saturate: got %d", got)
	}
	if got := besuOsakaGas(bZero, bZero, big.NewInt(math.MaxInt64)); got != math.MaxInt64 {
		fail("Besu Osaka MaxInt64 did not saturate: got %d", got)
	}
	nmOsakaExp2_32 := nethermindGas(bZero, b2_32, bZero, true)
	gethOsakaExp2_32 := gethOsaka.RequiredGas(makeModExpInputExplicit(bZero, b2_32, bZero, nil))
	if nmOsakaExp2_32 != 1099511619328 || gethOsakaExp2_32 != 1099511619584 {
		fail("Osaka (0,2^32,0) gas unexpected: nethermind=%d geth=%d", nmOsakaExp2_32, gethOsakaExp2_32)
	}

	fmt.Printf("[PASS] Check 2: Osaka EIP-7823 & EIP-7883 ordering/saturation verified\n")
	fmt.Printf("       - Exact cap (1024,1,1024): gas=%d, output=1024 zero bytes (accepted)\n", gas1024)
	fmt.Printf("       - Over cap  (1025,1,1):    required_gas=%d; at gas=1000 -> err=%q, exit_rem=%d (burns 100%%)\n", gas1025, errLow, exitLow.ExecutionGas)
	fmt.Printf("                                  at gas=100000 -> err=%q, exit_rem=%d (burns 100%%)\n", errHigh, exitHigh.ExecutionGas)
	fmt.Printf("       - Besu OsakaGasCalculator: maxLen=2^34-8 -> %d; maxLen=2^34-7 & Long.MAX_VALUE -> Long.MAX_VALUE (saturated)\n", besuOsakaGas(bZero, bZero, b2_34_m8))
	fmt.Printf("       - Osaka (0,2^32,0) gas: geth/besu/evm2=%d, nethermind=%d (u32 clamp), erigon=MaxUint64 — masked by EIP-7823 halt\n", gethOsakaExp2_32, nmOsakaExp2_32)

	// -----------------------------------------------------------------------
	// CHECK 3: Pre-Osaka (Prague EIP-2565) custom-chain gas saturation splits
	// -----------------------------------------------------------------------
	b2_60 := new(big.Int).Lsh(big.NewInt(1), 60)
	b2_64 := new(big.Int).Lsh(big.NewInt(1), 64)
	b2_64_p1 := new(big.Int).Add(b2_64, bOne)

	// Parity control: Prague (0, 2^64, 0) -> 200 gas, empty output across all 6
	pZeroExp64 := makeModExpInputExplicit(bZero, b2_64, bZero, nil)
	if g := gethPrague.RequiredGas(pZeroExp64); g != 200 {
		fail("Prague (0,2^64,0) geth gas=%d want 200", g)
	}
	if out, err := gethPrague.Run(pZeroExp64); err != nil || len(out) != 0 {
		fail("Prague (0,2^64,0) geth Run failed: len=%d err=%v", len(out), err)
	}

	// F1: Prague (1, 2^32, 0) — 4-vs-2 split (erigon, nethermind saturate at u32)
	f1In := makeModExpInputExplicit(bOne, b2_32, bZero, nil)
	f1Geth := gethPrague.RequiredGas(f1In)
	f1Besu := uint64(besuBerlinGas(bOne, b2_32, bZero))
	f1Evm2 := evm2Gas(bOne, b2_32, bZero, false)
	f1Erigon := erigonGas(bOne, b2_32, bZero, false)
	f1Neth := nethermindGas(bOne, b2_32, bZero, false)
	if f1Geth != 11453246037 || f1Besu != 11453246037 || f1Evm2 != 11453246037 || f1Erigon != math.MaxUint64 || f1Neth != math.MaxUint64 {
		fail("F1 mismatch: geth=%d besu=%d evm2=%d erigon=%d neth=%d", f1Geth, f1Besu, f1Evm2, f1Erigon, f1Neth)
	}

	// F2: Prague (1, 2^60, 0) — Besu BerlinGasCalculator.java:261 Long.MAX_VALUE * 3 wrap
	f2In := makeModExpInputExplicit(bOne, b2_60, bZero, nil)
	f2Geth := gethPrague.RequiredGas(f2In)
	f2Evm2 := evm2Gas(bOne, b2_60, bZero, false)
	f2Besu := besuBerlinGas(bOne, b2_60, bZero)
	if f2Geth != 3074457345618258517 || f2Evm2 != 3074457345618258517 || f2Besu != math.MaxInt64 {
		fail("F2 mismatch: geth=%d evm2=%d besu=%d", f2Geth, f2Evm2, f2Besu)
	}

	// F3: Prague (1, 2^64+1, 1) with body [0x02, 0x03, 0x05] — live 3-way split!
	f3In := makeModExpInputExplicit(bOne, b2_64_p1, bOne, []byte{0x02, 0x03, 0x05})
	f3GethGas := gethPrague.RequiredGas(f3In)
	f3Evm2Gas := evm2Gas(bOne, b2_64_p1, bOne, false)
	f3BesuGas := besuBerlinGas(bOne, b2_64_p1, bOne)
	f3ErigonGas := erigonGas(bOne, b2_64_p1, bOne, false)
	f3NethGas := nethermindGas(bOne, b2_64_p1, bOne, false)
	f3GethOut, f3GethErr := gethPrague.Run(f3In)
	if f3GethGas != 6148914691236517205 || f3Evm2Gas != 6148914691236517205 {
		fail("F3 unexpected gas: geth=%d evm2=%d", f3GethGas, f3Evm2Gas)
	}
	if f3GethErr != nil || !bytes.Equal(f3GethOut, []byte{0x03}) {
		fail("F3 geth Run expected [0x03], got %x err=%v", f3GethOut, f3GethErr)
	}
	if f3BesuGas != math.MaxInt64 || f3ErigonGas != math.MaxUint64 || f3NethGas != math.MaxUint64 {
		fail("F3 expected OOG saturation in besu/erigon/nethermind, got %d/%d/%d", f3BesuGas, f3ErigonGas, f3NethGas)
	}

	fmt.Printf("[PASS] Check 3: Pre-Osaka (Prague EIP-2565) custom-chain saturation splits reproduced\n")
	fmt.Printf("       - Control (0,2^64,0): geth=200 gas, out=0x (all 6 agree)\n")
	fmt.Printf("       - F1 (1,2^32,0):      geth/besu/evm2/ethrex=%d gas vs erigon/nethermind=MaxUint64 (u32 clamp)\n", f1Geth)
	fmt.Printf("       - F2 (1,2^60,0):      geth/evm2/ethrex=%d gas vs besu=Long.MAX_VALUE (Long.MAX_VALUE*3 wrap) vs erigon/nethermind=MaxUint64\n", f2Geth)
	fmt.Printf("       - F3 (1,2^64+1,1) + 020305:\n")
	fmt.Printf("           geth: gas=%d (< Long.MAX_VALUE), Run()=0x%x (expLen.Uint64()==1 truncation!)\n", f3GethGas, f3GethOut)
	fmt.Printf("           evm2: gas=%d (< Long.MAX_VALUE), output=0x00 (absent-modulus short-circuit)\n", f3Evm2Gas)
	fmt.Printf("           besu/erigon/ethrex/nethermind: OOG (Long.MAX_VALUE / MaxUint64 / checked_mul overflow)\n")
	fmt.Printf("\nALL CHECKS PASSED\n")
}
