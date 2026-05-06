// +build ignore

// check_fp2_zero.go — compute MAP_FP2_TO_G2(0,0) using geth's gnark-crypto
// and compare against ethrex's hardcoded FP2_ZERO_MAPPED_TO_G2 constant.
//
// Run from go-ethereum/:
//   go run ../items/131/check_fp2_zero.go
package main

import (
	"encoding/binary"
	"fmt"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"github.com/consensys/gnark-crypto/ecc/bls12-381/fp"
)

// encodePointG2 replicates geth's encodePointG2 (contracts.go:~1296-1330).
func encodePointG2(p *bls12381.G2Affine) []byte {
	// Each coordinate is 48 bytes; with 16-byte zero prefix each = 64 bytes.
	// Total = 4 × 64 = 256 bytes: [X.A0, X.A1, Y.A0, Y.A1].
	enc := make([]byte, 256)
	fp.BigEndian.PutElement((*[fp.Bytes]byte)(enc[16:64]), p.X.A0)
	fp.BigEndian.PutElement((*[fp.Bytes]byte)(enc[80:128]), p.X.A1)
	fp.BigEndian.PutElement((*[fp.Bytes]byte)(enc[144:192]), p.Y.A0)
	fp.BigEndian.PutElement((*[fp.Bytes]byte)(enc[208:256]), p.Y.A1)
	return enc
}

func main() {
	// Input: Fp2 = (A0=0, A1=0)
	var e bls12381.E2
	e.A0.SetZero()
	e.A1.SetZero()

	p := bls12381.MapToG2(e)
	canonical := encodePointG2(&p)

	// ethrex FP2_ZERO_MAPPED_TO_G2 (precompiles.rs:47-60)
	ethrex := []byte{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 131, 32, 137, 110, 201, 238, 249, 213, 230,
		25, 132, 141, 194, 156, 226, 102, 244, 19, 208, 45, 211, 29, 155, 157, 68, 236, 12, 121, 205,
		97, 241, 139, 7, 93, 219, 166, 215, 189, 32, 183, 255, 39, 164, 179, 36, 191, 206, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 10, 103, 209, 33, 24, 181, 163, 91, 176, 45, 46, 134, 179,
		235, 250, 126, 35, 65, 13, 185, 61, 227, 159, 176, 109, 112, 37, 250, 149, 233, 111, 250, 66,
		138, 122, 39, 195, 174, 77, 212, 180, 11, 210, 81, 172, 101, 136, 146, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 2, 96, 224, 54, 68, 209, 162, 195, 33, 37, 107, 50, 70, 186, 210, 184,
		149, 202, 209, 56, 144, 203, 230, 248, 93, 245, 81, 6, 160, 211, 52, 96, 79, 177, 67, 199, 160,
		66, 216, 120, 0, 98, 113, 134, 91, 195, 89, 65, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		4, 198, 151, 119, 164, 63, 11, 218, 7, 103, 157, 88, 5, 230, 63, 24, 207, 78, 14, 124, 97, 18,
		172, 127, 112, 38, 109, 25, 155, 79, 118, 174, 39, 198, 38, 154, 60, 238, 189, 174, 48, 128,
		110, 154, 118, 170, 223, 92,
	}

	fmt.Printf("canonical (%d bytes): %x\n", len(canonical), canonical)
	fmt.Printf("ethrex    (%d bytes): %x\n", len(ethrex), ethrex)
	fmt.Println()

	if len(canonical) != 256 {
		fmt.Printf("canonical length %d ≠ 256\n", len(canonical))
		return
	}
	if len(ethrex) != 256 {
		fmt.Printf("ethrex length %d ≠ 256\n", len(ethrex))
		return
	}

	mismatches := 0
	for i := range canonical {
		if canonical[i] != ethrex[i] {
			fmt.Printf("  MISMATCH byte %3d: canonical=0x%02x ethrex=0x%02x\n", i, canonical[i], ethrex[i])
			mismatches++
		}
	}
	if mismatches == 0 {
		fmt.Println("MATCH — ethrex FP2_ZERO_MAPPED_TO_G2 is correct. No consensus risk.")
	} else {
		fmt.Printf("MISMATCH (%d bytes differ) — ethrex constant is WRONG.\n", mismatches)
	}

	_ = binary.BigEndian // suppress import warning
}
