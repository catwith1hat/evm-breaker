// gen_vectors.go — generate random BLAKE2F (rounds, h, m, t, f) → h_out
// vectors using go-ethereum's blake2b.F (golang.org/x/crypto/blake2b.F)
// as the reference. Output is a binary file `vectors.bin`:
//
//   record (277 bytes):
//     rounds   u32 LE      [4]
//     h_in     [8]u64 LE   [64]
//     m        [16]u64 LE  [128]
//     t        [2]u64 LE   [16]
//     f        u8          [1]
//     h_out    [8]u64 LE   [64]
//
// Run from the go-ethereum vendor dir so we pick up its module deps:
//
//   cd vendor/go-ethereum && go run ../../items/050/probe/gen_vectors.go ../../items/050/probe/vectors.bin
package main

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"os"

	"github.com/ethereum/go-ethereum/crypto/blake2b"
)

const NumVectors = 10000

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gen_vectors <output.bin>")
		os.Exit(2)
	}
	out, err := os.Create(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer out.Close()

	// Deterministic PRNG so reruns produce identical vectors.
	src := rand.NewPCG(0xB1A452F7E5710501, 0xBEEFC0FFEEDEC0DE)
	r := rand.New(src)

	buf := make([]byte, 4+64+128+16+1+64)
	for i := 0; i < NumVectors; i++ {
		// Bias rounds toward small values (which exercise the loop-unroll boundaries
		// in the SIMD variants) and occasionally large values.
		var rounds uint32
		switch i % 8 {
		case 0:
			rounds = 0
		case 1:
			rounds = 1
		case 2:
			rounds = 10
		case 3:
			rounds = 11 // exercises SIGMA wrap-around
		case 4:
			rounds = 12 // EIP-152 fixture rounds count
		case 5:
			rounds = uint32(r.IntN(64)) // small-rounds sweep
		case 6:
			rounds = uint32(r.IntN(1024))
		case 7:
			rounds = r.Uint32() // anything up to 2^32-1, but we cap it
			if rounds > 1_000_000 {
				rounds = rounds % 100_000 // keep test runtime reasonable
			}
		}

		var h [8]uint64
		for j := range h {
			h[j] = r.Uint64()
		}
		var m [16]uint64
		for j := range m {
			m[j] = r.Uint64()
		}
		t := [2]uint64{r.Uint64(), r.Uint64()}
		f := r.IntN(2) == 1

		hOut := h
		blake2b.F(&hOut, m, t, f, rounds)

		// Serialize.
		binary.LittleEndian.PutUint32(buf[0:4], rounds)
		off := 4
		for j := 0; j < 8; j++ {
			binary.LittleEndian.PutUint64(buf[off:off+8], h[j])
			off += 8
		}
		for j := 0; j < 16; j++ {
			binary.LittleEndian.PutUint64(buf[off:off+8], m[j])
			off += 8
		}
		for j := 0; j < 2; j++ {
			binary.LittleEndian.PutUint64(buf[off:off+8], t[j])
			off += 8
		}
		if f {
			buf[off] = 1
		} else {
			buf[off] = 0
		}
		off++
		for j := 0; j < 8; j++ {
			binary.LittleEndian.PutUint64(buf[off:off+8], hOut[j])
			off += 8
		}
		if off != len(buf) {
			panic(fmt.Sprintf("offset mismatch: %d != %d", off, len(buf)))
		}
		if _, err := out.Write(buf); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	fmt.Printf("wrote %d vectors to %s\n", NumVectors, os.Args[1])
}
