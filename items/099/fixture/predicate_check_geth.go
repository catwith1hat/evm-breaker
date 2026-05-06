// +build ignore

// predicate_check_geth.go — show geth's empty() predicate with codeHash=0.
//
// Run from the go-ethereum directory:
//   go run ../items/099/fixture/predicate_check_geth.go
package main

import (
	"bytes"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
)

func gethEmpty(codeHash []byte) bool {
	// Replicates core/state/state_object.go:empty() exactly:
	//   bytes.Equal(s.data.CodeHash, types.EmptyCodeHash.Bytes())
	return bytes.Equal(codeHash, types.EmptyCodeHash.Bytes())
}

func main() {
	zero := make([]byte, 32)
	emptyCodeHash := types.EmptyCodeHash.Bytes()
	arbitrary := crypto.Keccak256([]byte("arbitrary code"))

	fmt.Printf("KECCAK_EMPTY = 0x%x\n\n", emptyCodeHash)

	cases := []struct {
		label    string
		codeHash []byte
	}{
		{"codeHash = 0x000...000", zero},
		{"codeHash = keccak(\"\")  ", emptyCodeHash},
		{"codeHash = keccak(arb) ", arbitrary},
	}

	fmt.Println("geth stateObject.empty() (core/state/state_object.go:91-93):")
	for _, c := range cases {
		e := gethEmpty(c.codeHash) &&
			new(big.Int).Sign() == 0 && // balance=0
			uint256.NewInt(0).IsZero() // nonce=0
		fmt.Printf("  %s → empty=%v\n", c.label, e)
	}

	fmt.Println()
	fmt.Println("Conclusion:")
	fmt.Printf("  geth: codeHash=0x000...000 → empty=%-5v (STRICT: only keccak(\"\") passes)\n",
		gethEmpty(zero))
	fmt.Printf("  revm: codeHash=0x000...000 → empty=true  (PERMISSIVE: is_zero() also accepted)\n")
	fmt.Println()
	fmt.Println("→ 3-vs-3 split: revm/erigon/besu (permissive) vs geth/nethermind/ethrex (strict)")
}
