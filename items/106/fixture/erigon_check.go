// +build ignore

// erigon_check.go — item #106 T2.1: replicate erigon's strict offset validation inline.
//
// Run from anywhere (no imports needed):
//   go run ../items/106/fixture/erigon_check.go
// Or from this directory:
//   go run erigon_check.go
//
// Replicates execution/protocol/misc/eip6110.go:validateDepositLog (lines 64-96).
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var errInvalidDepositLog = errors.New("invalid deposit log: unsupported data layout")

// erigonValidate replicates erigon validateDepositLog exactly.
func erigonValidate(data []byte) error {
	if len(data) != 576 {
		return errInvalidDepositLog
	}
	// Read 5 ABI offset words (each 32 bytes)
	pubkeyOffset  := binary.BigEndian.Uint64(data[24:32])
	credsOffset   := binary.BigEndian.Uint64(data[56:64])
	amountOffset  := binary.BigEndian.Uint64(data[88:96])
	sigOffset     := binary.BigEndian.Uint64(data[120:128])
	indexOffset   := binary.BigEndian.Uint64(data[152:160])

	if pubkeyOffset != 160 || credsOffset != 256 ||
		amountOffset != 320 || sigOffset != 384 || indexOffset != 512 {
		return errInvalidDepositLog
	}
	// Read 5 field length words
	pubkeySize := binary.BigEndian.Uint64(data[184:192])
	credsSize  := binary.BigEndian.Uint64(data[280:288])
	amountSize := binary.BigEndian.Uint64(data[344:352])
	sigSize    := binary.BigEndian.Uint64(data[408:416])
	indexSize  := binary.BigEndian.Uint64(data[536:544])

	if pubkeySize != 48 || credsSize != 32 ||
		amountSize != 8 || sigSize != 96 || indexSize != 8 {
		return errInvalidDepositLog
	}
	return nil
}

// gethParse replicates geth DepositLogToRequest (core/types/deposit.go:28-64).
func gethParse(data []byte) ([]byte, error) {
	if len(data) != 576 {
		return nil, fmt.Errorf("deposit wrong length: want 576, have %d", len(data))
	}
	r := make([]byte, 192)
	b := 32*5 + 32 // skip 5 offset words + first length word = 192
	copy(r[0:], data[b:b+48])  // pubkey
	b += 48 + 16 + 32
	copy(r[48:], data[b:b+32]) // credentials
	b += 32 + 32
	copy(r[80:], data[b:b+8])  // amount (LE)
	b += 8 + 24 + 32
	copy(r[88:], data[b:b+96]) // signature
	b += 96 + 32
	copy(r[184:], data[b:b+8]) // index (LE)
	return r, nil
}

func u256(n uint64) []byte {
	b := make([]byte, 32)
	binary.BigEndian.PutUint64(b[24:], n)
	return b
}

func buildLog(pubkeyOffset uint64) []byte {
	pubkey := make([]byte, 48); for i := range pubkey { pubkey[i] = 0x01 }
	creds := make([]byte, 32);  for i := range creds { creds[i] = 0x02 }
	amountLE := []byte{0x00, 0x40, 0x59, 0x73, 0x07, 0x00, 0x00, 0x00}
	sig := make([]byte, 96);    for i := range sig { sig[i] = 0x03 }
	indexLE := []byte{0x07, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	var log []byte
	log = append(log, u256(pubkeyOffset)...)
	log = append(log, u256(256)...)
	log = append(log, u256(320)...)
	log = append(log, u256(384)...)
	log = append(log, u256(512)...)
	log = append(log, u256(48)...)
	log = append(log, pubkey...)
	log = append(log, make([]byte, 16)...)
	log = append(log, u256(32)...)
	log = append(log, creds...)
	log = append(log, u256(8)...)
	log = append(log, amountLE...)
	log = append(log, make([]byte, 24)...)
	log = append(log, u256(96)...)
	log = append(log, sig...)
	log = append(log, u256(8)...)
	log = append(log, indexLE...)
	log = append(log, make([]byte, 24)...)
	return log
}

func main() {
	canonical := buildLog(160)
	malformed := buildLog(192) // T2.1: pubkey offset 192 ≠ expected 160

	fmt.Println("=== Item #106 T2.1: non-canonical ABI offset divergence ===")
	fmt.Printf("canonical log (%d bytes): offset[0]=160 ✓\n", len(canonical))
	fmt.Printf("malformed log (%d bytes): offset[0]=192 ✗\n\n", len(malformed))

	fmt.Println("--- geth (core/types/deposit.go:28-64) ---")
	fmt.Println("Pattern: blind extraction at fixed positions, NO offset validation.")
	r1, e1 := gethParse(canonical)
	fmt.Printf("  canonical → %v (len=%d)\n", e1, len(r1))
	r2, e2 := gethParse(malformed)
	fmt.Printf("  malformed → %v (len=%d)\n", e2, len(r2))
	if e2 == nil {
		same := string(r1) == string(r2)
		fmt.Printf("  results identical: %v\n", same)
		fmt.Println("  → geth ACCEPTS malformed log.")
	}

	fmt.Println()
	fmt.Println("--- erigon (execution/protocol/misc/eip6110.go:64-96) ---")
	fmt.Println("Pattern: explicit offset + size check before extraction.")
	e3 := erigonValidate(canonical)
	fmt.Printf("  canonical → %v\n", e3)
	e4 := erigonValidate(malformed)
	fmt.Printf("  malformed → %v\n", e4)
	if e4 != nil {
		fmt.Println("  → erigon REJECTS malformed log.")
	}

	fmt.Println()
	fmt.Println("=== Divergence summary ===")
	fmt.Println("  geth:   accepts malformed log → includes deposit in requests hash")
	fmt.Println("  erigon: rejects malformed log → block rejected")
	fmt.Println("  besu:   rejects (same strict pattern as erigon)")
	fmt.Println("  ethrex: rejects (same strict pattern as erigon)")
	fmt.Println("  → consensus fork on blocks with non-canonical deposit ABI offsets")
}
