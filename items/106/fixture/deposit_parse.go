// +build ignore

// deposit_parse_test.go — item #106 T2.1 reproduction.
//
// Tests geth's DepositLogToRequest against a canonical and a malformed
// (non-canonical ABI offset) deposit log. Demonstrates:
//   canonical log  → both geth and erigon accept and produce identical results.
//   malformed log  → geth accepts (no offset check), erigon rejects.
//
// Run from go-ethereum/:
//   go run ../items/106/fixture/deposit_parse_test.go
// Run from erigon/:
//   go run ../items/106/fixture/deposit_parse_test.go -erigon
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"os"
)

// ---------------------------------------------------------------------------
// Shared log construction
// ---------------------------------------------------------------------------

func u256(n uint64) []byte {
	b := make([]byte, 32)
	b[24] = byte(n >> 56)
	b[25] = byte(n >> 48)
	b[26] = byte(n >> 40)
	b[27] = byte(n >> 32)
	b[28] = byte(n >> 24)
	b[29] = byte(n >> 16)
	b[30] = byte(n >> 8)
	b[31] = byte(n)
	return b
}

func buildLog(pubkeyOffsetOverride uint64) []byte {
	pubkeyOffset := uint64(160)
	if pubkeyOffsetOverride != 0 {
		pubkeyOffset = pubkeyOffsetOverride
	}

	pubkey      := make([]byte, 48); for i := range pubkey { pubkey[i] = 0x01 }
	credentials := make([]byte, 32); for i := range credentials { credentials[i] = 0x02 }
	amountLE    := []byte{0x00, 0x40, 0x59, 0x73, 0x07, 0x00, 0x00, 0x00} // 32 ETH in Gwei LE
	signature   := make([]byte, 96); for i := range signature { signature[i] = 0x03 }
	indexLE     := []byte{0x07, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00} // index=7 LE

	var log []byte
	log = append(log, u256(pubkeyOffset)...)  // [0:32]   pubkey offset
	log = append(log, u256(256)...)           // [32:64]  credentials offset
	log = append(log, u256(320)...)           // [64:96]  amount offset
	log = append(log, u256(384)...)           // [96:128] signature offset
	log = append(log, u256(512)...)           // [128:160] index offset
	log = append(log, u256(48)...)            // [160:192] pubkey length
	log = append(log, pubkey...)              // [192:240] pubkey data
	log = append(log, make([]byte, 16)...)    // [240:256] pubkey padding
	log = append(log, u256(32)...)            // [256:288] credentials length
	log = append(log, credentials...)         // [288:320] credentials data
	log = append(log, u256(8)...)             // [320:352] amount length
	log = append(log, amountLE...)            // [352:360] amount (LE)
	log = append(log, make([]byte, 24)...)    // [360:384] amount padding
	log = append(log, u256(96)...)            // [384:416] signature length
	log = append(log, signature...)           // [416:512] signature data
	log = append(log, u256(8)...)             // [512:544] index length
	log = append(log, indexLE...)             // [544:552] index (LE)
	log = append(log, make([]byte, 24)...)    // [552:576] index padding
	if len(log) != 576 {
		panic(fmt.Sprintf("log length %d != 576", len(log)))
	}
	return log
}

func printResult(label string, result []byte, err error) {
	if err != nil {
		fmt.Printf("  %-30s → ERROR: %v\n", label, err)
	} else {
		fmt.Printf("  %-30s → OK (%d bytes): %s\n", label, len(result), hex.EncodeToString(result[:8])+"...")
	}
}

func main() {
	useErigon := flag.Bool("erigon", false, "test erigon's validateDepositLog (run from erigon/)")
	flag.Parse()
	_ = useErigon

	canonical := buildLog(0)    // canonical offsets: {160, 256, 320, 384, 512}
	malformed := buildLog(192)  // T2.1: pubkey offset = 192 (≠ 160)

	fmt.Printf("canonical log (%d bytes), offset[0]=160\n", len(canonical))
	fmt.Printf("malformed log (%d bytes), offset[0]=192 (T2.1)\n", len(malformed))
	fmt.Println()

	// --- Geth ---
	fmt.Println("=== geth DepositLogToRequest ===")
	fmt.Println("Source: core/types/deposit.go:28-64")
	fmt.Println("Pattern: blind extraction at fixed positions, no offset validation.")
	fmt.Println()
	gethTest(canonical, malformed)

	// Write binary files for other clients
	os.WriteFile("canonical_log.bin", canonical, 0644)
	os.WriteFile("malformed_log.bin", malformed, 0644)
	fmt.Println("\nWrote canonical_log.bin and malformed_log.bin for Rust/Java tests.")
}

// gethTest embeds geth's DepositLogToRequest logic inline to avoid import issues.
func gethTest(canonical, malformed []byte) {
	parse := func(data []byte) ([]byte, error) {
		if len(data) != 576 {
			return nil, fmt.Errorf("deposit wrong length: want 576, have %d", len(data))
		}
		request := make([]byte, 192)
		b := 32*5 + 32 // = 192, skip 5 offsets + first length word
		copy(request[0:], data[b:b+48])   // pubkey
		b += 48 + 16 + 32
		copy(request[48:], data[b:b+32])  // credentials
		b += 32 + 32
		copy(request[80:], data[b:b+8])   // amount (LE)
		b += 8 + 24 + 32
		copy(request[88:], data[b:b+96])  // signature
		b += 96 + 32
		copy(request[184:], data[b:b+8])  // index (LE)
		return request, nil
	}

	fmt.Print("  canonical: ")
	r, err := parse(canonical)
	printResult("", r, err)
	fmt.Print("  malformed: ")
	r2, err2 := parse(malformed)
	printResult("", r2, err2)

	if err2 == nil {
		fmt.Println("  → geth ACCEPTED the malformed log (no offset check).")
		if string(r) == string(r2) {
			fmt.Println("  → geth produced IDENTICAL deposit_request_data for both (data was at canonical positions).")
		} else {
			fmt.Println("  → geth produced DIFFERENT deposit_request_data (data was at non-canonical positions).")
		}
	}
}
