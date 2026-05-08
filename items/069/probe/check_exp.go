// check_exp.go — empirical anchor for item #69's EXP (0x0A)
// six-client byte-count formula equivalence and modular-exponentiation
// identities at Prague/Osaka.
//
// Covers H1 (constants), H2 (algebraic equivalence of the three
// byte-count formulations: geth/besu/erigon/ethrex `(BitLen+7)/8`,
// revm `log2floor/8 + 1`, nethermind `32 - (CountLeadingZeros/8)`),
// H3 (modular exponentiation `base^exp mod 2^256`), and E1/E5/E16/E17
// EVM identities.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/069/probe/check_exp.go
package main

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"os"

	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

// byteLenGeth: geth/besu/erigon/ethrex formulation: (BitLen + 7) / 8.
func byteLenGeth(e *uint256.Int) int {
	bitLen := e.BitLen() // 0 for zero
	return (bitLen + 7) / 8
}

// byteLenRevm: revm formulation: log2floor(e) / 8 + 1 for e > 0; 0 for e == 0.
// log2floor(e) = BitLen(e) - 1 for e > 0.
func byteLenRevm(e *uint256.Int) int {
	if e.IsZero() {
		return 0
	}
	log2 := e.BitLen() - 1
	return log2/8 + 1
}

// byteLenNethermind: nethermind formulation: 32 - (CountLeadingZeros / 8);
// short-circuit at leadingZeros == 256 (full-zero) returns 0.
// CountLeadingZeros for a 256-bit value = 256 - BitLen.
func byteLenNethermind(e *uint256.Int) int {
	bitLen := e.BitLen()
	leadingZeros := 256 - bitLen
	if leadingZeros == 256 { // full zero
		return 0
	}
	return 32 - leadingZeros/8
}

// expGas: full EXP gas formula = base + perByte × byteLen.
func expGas(e *uint256.Int) uint64 {
	return params.ExpGas + params.ExpByteEIP158*uint64(byteLenGeth(e))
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

	// ── H1: constants ────────────────────────────────────────────
	fmt.Println("[H1] EXP gas constants")
	check(fmt.Sprintf("params.ExpGas = 10 (got %d)", params.ExpGas),
		params.ExpGas == 10)
	check(fmt.Sprintf("params.ExpByteEIP158 = 50 (got %d)", params.ExpByteEIP158),
		params.ExpByteEIP158 == 50)

	// ── H2: byte-count formula equivalence across boundary cases ──
	fmt.Println("\n[H2] byte-count formula equivalence: geth ≡ revm ≡ nethermind")
	type byteLenCase struct {
		name string
		e    *uint256.Int
		want int
	}
	one := func(v uint64) *uint256.Int { return uint256.NewInt(v) }
	maxU256 := new(uint256.Int).Sub(uint256.NewInt(0), uint256.NewInt(1)) // 2^256 - 1
	cases := []byteLenCase{
		{"e = 0", one(0), 0},
		{"e = 1", one(1), 1},
		{"e = 0xff", one(0xff), 1},
		{"e = 0x100 (=256)", one(0x100), 2},
		{"e = 0xffff", one(0xffff), 2},
		{"e = 0x010000 (=2^16)", one(0x010000), 3},
		{"e = 2^64 - 1", one(^uint64(0)), 8},
		{"e = 2^64", new(uint256.Int).Lsh(one(1), 64), 9},
		{"e = 2^128", new(uint256.Int).Lsh(one(1), 128), 17},
		{"e = 2^192", new(uint256.Int).Lsh(one(1), 192), 25},
		{"e = 2^248 (top byte 0x01)", new(uint256.Int).Lsh(one(1), 248), 32},
		{"e = MAX_U256 (2^256 - 1)", maxU256, 32},
		// Exact-byte-boundary edges:
		{"e with bitLen 7 (0x7f)", one(0x7f), 1},
		{"e with bitLen 8 (0x80)", one(0x80), 1},
		{"e with bitLen 9 (0x100)", one(0x100), 2},
		{"e with bitLen 248 (just below top byte)",
			new(uint256.Int).Sub(new(uint256.Int).Lsh(one(1), 248), one(1)), 31},
		{"e with bitLen 249 (top byte's low bit set)",
			new(uint256.Int).Lsh(one(1), 248), 32},
	}
	for _, c := range cases {
		gG := byteLenGeth(c.e)
		gR := byteLenRevm(c.e)
		gN := byteLenNethermind(c.e)
		ok := gG == c.want && gR == c.want && gN == c.want
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		checks++
		fmt.Printf("  %s  %s: geth=%d revm=%d nethermind=%d (want %d)\n",
			mark, c.name, gG, gR, gN, c.want)
	}

	// ── H2 fuzz: 1000 random exponents — three formulations agree ──
	fmt.Println("\n[H2 fuzz] 1000 random exponents — geth ≡ revm ≡ nethermind")
	rng := rand.NewPCG(0xE7C0FFEE00000001, 0xC0DECAFEBEEFEEED)
	r := rand.New(rng)
	disagreements := 0
	for i := 0; i < 1000; i++ {
		// Pick a random bit length [0, 256] and a random value of that size.
		bitLen := r.IntN(257)
		var e uint256.Int
		if bitLen > 0 {
			// Build e in [2^(bitLen-1), 2^bitLen - 1] inclusive.
			lo := new(uint256.Int).Lsh(uint256.NewInt(1), uint(bitLen-1))
			rng2 := uint256.NewInt(0)
			rng2.Lsh(uint256.NewInt(1), uint(bitLen-1))
			rng2.Sub(rng2, uint256.NewInt(1)) // 2^(bitLen-1) - 1
			// add a random offset in [0, rng2]
			offsetBytes := make([]byte, 32)
			for j := range offsetBytes {
				offsetBytes[j] = byte(r.UintN(256))
			}
			var off uint256.Int
			off.SetBytes(offsetBytes)
			off.Mod(&off, new(uint256.Int).Add(rng2, uint256.NewInt(1)))
			e.Add(lo, &off)
		}
		gG := byteLenGeth(&e)
		gR := byteLenRevm(&e)
		gN := byteLenNethermind(&e)
		if !(gG == gR && gR == gN) {
			disagreements++
		}
	}
	checks++
	check(fmt.Sprintf("1000 random exponents: %d disagreements", disagreements),
		disagreements == 0)

	// ── H3 / E1 / E5 / E16 / E17: EVM exp identities ─────────────
	fmt.Println("\n[H3 / E*] EVM exp identities (uint256.Exp = base^exp mod 2^256)")
	type expCase struct {
		name       string
		base, exp  *uint256.Int
		expected   *uint256.Int
		gasWanted  uint64
	}
	zero := uint256.NewInt(0)
	twoTo128 := new(uint256.Int).Lsh(one(1), 128)
	cases2 := []expCase{
		{"E1: 0^0 = 1 (EVM convention)", zero, zero, one(1), 10},
		{"0^1 = 0", zero, one(1), zero, 10 + 50},
		{"1^N = 1 (any N)", one(1), one(42), one(1), 10 + 50},
		{"E5: 2^256 = 0 (mod 2^256, exponent 256 → bitLen 9, byteLen 2)",
			one(2), one(256), zero, 10 + 50*2},
		{"3^2 = 9", one(3), one(2), one(9), 10 + 50},
		{"2^10 = 1024", one(2), one(10), one(1024), 10 + 50},
		{"E16: (2^128)^2 = 2^256 = 0 mod 2^256", twoTo128, one(2), zero, 10 + 50},
		{"E17: 2^(0x100) = 0 mod 2^256 (exponent byteLen = 2)", one(2), one(0x100), zero, 10 + 50*2},
		{"max^max (max byteLen = 32)", maxU256, maxU256, nil /* unspecified result */, 10 + 50*32},
	}
	for _, c := range cases2 {
		var got uint256.Int
		got.Exp(c.base, c.exp)
		gas := expGas(c.exp)
		if c.expected != nil {
			ok := got.Eq(c.expected) && gas == c.gasWanted
			mark := "PASS"
			if !ok {
				failures++
				mark = "FAIL"
			}
			checks++
			fmt.Printf("  %s  %s: result=%s gas=%d (want gas=%d)\n",
				mark, c.name, got.Hex(), gas, c.gasWanted)
		} else {
			// Just verify gas for unspecified-result cases.
			ok := gas == c.gasWanted
			mark := "PASS"
			if !ok {
				failures++
				mark = "FAIL"
			}
			checks++
			fmt.Printf("  %s  %s: gas=%d (want %d)\n",
				mark, c.name, gas, c.gasWanted)
		}
	}

	// ── Cross-check uint256.Exp against math/big.Exp(_, _, 2^256) ─
	fmt.Println("\n[H3 cross] uint256.Exp == big.Int.Exp mod 2^256")
	mod256 := new(big.Int).Lsh(big.NewInt(1), 256)
	for _, pair := range []struct{ b, e uint64 }{
		{0, 0}, {0, 5}, {3, 7}, {2, 100}, {17, 31}, {0xff, 32},
	} {
		var u uint256.Int
		u.Exp(uint256.NewInt(pair.b), uint256.NewInt(pair.e))
		bigB := new(big.Int).SetUint64(pair.b)
		bigE := new(big.Int).SetUint64(pair.e)
		bigR := new(big.Int).Exp(bigB, bigE, mod256)
		uAsBig := u.ToBig()
		ok := uAsBig.Cmp(bigR) == 0
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		checks++
		fmt.Printf("  %s  %d^%d mod 2^256: u256=%s big=%s\n",
			mark, pair.b, pair.e, uAsBig.Text(16), bigR.Text(16))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
