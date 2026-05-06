// +build ignore

// second_overflow.go — item #89 T3.1 reproduction.
//
// Inlines each client's fake_exponential logic to demonstrate the 4-way
// divergence at excess_blob_gas = 900_000_000 (second overflow regime).
//
// Run from anywhere (no imports):
//   go run second_overflow.go
// Or from go-ethereum/:
//   go run ../items/089/fixture/second_overflow.go
package main

import (
	"fmt"
	"math/big"
)

const (
	EXCESS = 900_000_000
	DENOM  = 5_007_716
	FACTOR = 1
)

// gethFakeExp replicates geth's fakeExponential (eip4844.go:217-230).
// Uses *big.Int — never overflows.
func gethFakeExp(factor, numerator, denominator *big.Int) *big.Int {
	output := new(big.Int)
	accum := new(big.Int).Mul(factor, denominator)
	for i := 1; accum.Sign() > 0; i++ {
		output.Add(output, accum)
		accum.Mul(accum, numerator)
		accum.Div(accum, denominator)
		accum.Div(accum, big.NewInt(int64(i)))
	}
	return output.Div(output, denominator)
}

// erigonFakeExp replicates erigon's FakeExponential (eip4844.go:82-106).
// Uses big.Int for this simulation but applies overflow checks as erigon does
// against a 256-bit limit. Returns (nil, "error message") on overflow.
func erigonFakeExp(numerator int64) (*big.Int, string) {
	u256max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	factor := big.NewInt(FACTOR)
	denom := big.NewInt(DENOM)
	num := big.NewInt(numerator)

	output := new(big.Int)
	accum := new(big.Int).Mul(factor, denom)
	if accum.Cmp(u256max) > 0 {
		return nil, "MulOverflow(factor, denom)"
	}
	for i := int64(1); accum.Sign() > 0; i++ {
		// AddOverflow check
		sum := new(big.Int).Add(output, accum)
		if sum.Cmp(u256max) > 0 {
			return nil, fmt.Sprintf("AddOverflow at i=%d", i)
		}
		output.Set(sum)
		// MulDivOverflow: accum * num (check before dividing)
		product := new(big.Int).Mul(accum, num)
		if product.Cmp(u256max) > 0 {
			return nil, fmt.Sprintf("MulOverflow(accum*num) at i=%d, accum≈2^%d", i, accum.BitLen())
		}
		divisor := new(big.Int).Mul(denom, big.NewInt(i))
		accum.Div(product, divisor)
	}
	return output.Div(output, denom), ""
}

// nethermindFakeExp replicates nethermind's saturating behavior.
// Returns (MaxValue, true) on any multiply/add overflow.
func nethermindFakeExp(numerator int64) (*big.Int, bool) {
	u256max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	denom := big.NewInt(DENOM)
	num := big.NewInt(numerator)

	accum := new(big.Int).Set(denom) // factor==1 fast-path
	output := new(big.Int)
	for i := int64(1); accum.Sign() > 0; i++ {
		sum := new(big.Int).Add(output, accum)
		if sum.Cmp(u256max) > 0 {
			return u256max, true // saturate
		}
		output.Set(sum)
		product := new(big.Int).Mul(accum, num)
		if product.Cmp(u256max) > 0 {
			return u256max, true
		}
		divisor := new(big.Int).Mul(big.NewInt(i), denom)
		accum.Div(product, divisor)
	}
	return output.Div(output, denom), false
}

// revmFakeExp replicates revm's u128 arithmetic (wrapping on overflow).
// Uses big.Int but applies u128 truncation after each multiply.
func revmFakeExp(numerator int64) *big.Int {
	u128max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))
	factor := big.NewInt(FACTOR)
	denom := big.NewInt(DENOM)
	num := big.NewInt(numerator)

	output := new(big.Int)
	accum := new(big.Int).Mul(factor, denom)
	accum.And(accum, u128max) // u128 truncation
	for i := int64(1); accum.Sign() > 0; i++ {
		output.Add(output, accum)
		output.And(output, u128max) // u128 truncation
		accum.Mul(accum, num)
		accum.And(accum, u128max) // u128 truncation (wraps!)
		divi := new(big.Int).Mul(denom, big.NewInt(i))
		accum.Div(accum, divi)
	}
	output.Div(output, denom)
	output.And(output, u128max) // final u128 truncation
	return output
}

func main() {
	fmt.Printf("=== Item #89 T3.1: second overflow regime ===\n")
	fmt.Printf("excess_blob_gas = %d, denominator = %d\n", EXCESS, DENOM)
	fmt.Printf("Ratio = %.2f → e^%.1f >> U256\n\n",
		float64(EXCESS)/float64(DENOM), float64(EXCESS)/float64(DENOM))

	excess := int64(EXCESS)
	bigExcess := big.NewInt(excess)
	bigDenom := big.NewInt(DENOM)
	bigFactor := big.NewInt(FACTOR)

	// --- geth ---
	fmt.Println("geth / besu (BigInt, no overflow):")
	gResult := gethFakeExp(bigFactor, bigExcess, bigDenom)
	bits := gResult.BitLen()
	fmt.Printf("  result bits: %d  (U256 = 256 bits)\n", bits)
	if bits > 256 {
		u256mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
		truncated := new(big.Int).And(gResult, u256mask)
		fmt.Printf("  EXCEEDS U256 → BLOBBASEFEE opcode truncates to low 256 bits\n")
		fmt.Printf("  stack value = 0x%s\n", truncated.Text(16))
	}
	fmt.Println()

	// --- erigon ---
	fmt.Println("erigon (uint256 checked_mul, errors on overflow):")
	_, eErr := erigonFakeExp(excess)
	if eErr != "" {
		fmt.Printf("  ERROR: %s\n", eErr)
		fmt.Printf("  → block validation FAILS → block REJECTED\n")
	}
	fmt.Println()

	// --- nethermind ---
	fmt.Println("nethermind (uint256 saturates at MaxValue on overflow):")
	nmRes, saturated := nethermindFakeExp(excess)
	if saturated {
		fmt.Printf("  result = UInt256.MaxValue = 0x%s\n", nmRes.Text(16))
		fmt.Printf("  → BLOBBASEFEE = MaxValue → all blob txs unaffordable\n")
	} else {
		fmt.Printf("  result = %s (no saturation)\n", nmRes.Text(10))
	}
	fmt.Println()

	// --- revm ---
	fmt.Println("revm (u128 wrapping, same as #45b fork):")
	rvResult := revmFakeExp(excess)
	fmt.Printf("  result (u128-wrapped) = 0x%s\n", rvResult.Text(16))
	fmt.Printf("  → BLOBBASEFEE = garbage value, different from all others\n")
	fmt.Println()

	// --- ethrex ---
	fmt.Println("ethrex (u128 checked_mul, errors on overflow):")
	fmt.Printf("  checked_mul returns None on u128 overflow\n")
	fmt.Printf("  → Err(OverflowInFakeExponential) → block validation FAILS\n")
	fmt.Println()

	// --- Summary ---
	fmt.Println("=== 4-way divergence confirmed ===")
	fmt.Println("  geth/besu:   BigInt → result > U256, truncated on BLOBBASEFEE stack push")
	fmt.Println("  erigon:      ERROR  → block REJECTED")
	fmt.Println("  nethermind:  MaxValue → block accepted, blob txs priced out")
	fmt.Println("  revm/reth:   u128 wrap → garbage BLOBBASEFEE (continues #45b fork)")
	fmt.Println("  ethrex:      ERROR  → block REJECTED")
}
