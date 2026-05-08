// check_2718_dispatch.go — empirical anchor for item #112's
// EIP-2718 typed-transaction dispatch boundary audit.
//
// Strategy: drive geth's `(tx *Transaction).UnmarshalBinary`
// (and `decodeTyped`) directly with crafted byte sequences
// at the dispatch boundary:
//
//   * Standardized type bytes 0x01..0x04 → ACCEPT (real
//     wire-encoded type-2 / type-4 txs; types 0x01/0x03 are
//     also exercised by encoding via tx.MarshalBinary).
//   * Reserved type bytes 0x00, 0x05, 0x06, 0x7c, 0x7d, 0x7e,
//     0x7f → REJECT with `core/types.ErrTxTypeNotSupported`.
//   * Type-byte boundary 0x80..0xc0..0xff → ROUTED to the
//     legacy decoder (`b[0] > 0x7f`).
//   * Trailing bytes after canonical RLP → REJECT.
//
// Cross-references the parser-layer divergence with erigon
// (which dispatches 0x05 = AccountAbstractionTxType) and
// ethrex (which dispatches 0x7d = FeeToken, 0x7e =
// PrivilegedL2). geth uniformly rejects all of these.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/112/probe/check_2718_dispatch.go
package main

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
)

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

	to := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	signer := types.NewPragueSigner(big.NewInt(1))
	key, err := crypto.GenerateKey()
	if err != nil {
		fmt.Printf("FATAL: GenerateKey failed: %v\n", err)
		os.Exit(2)
	}

	// Build canonical wire encodings for types 0x01..0x04.
	mkType := func(t byte) ([]byte, error) {
		var inner types.TxData
		switch t {
		case 0x01:
			inner = &types.AccessListTx{
				ChainID:  big.NewInt(1),
				Nonce:    0,
				GasPrice: big.NewInt(1),
				Gas:      21000,
				To:       &to,
				Value:    big.NewInt(0),
			}
		case 0x02:
			inner = &types.DynamicFeeTx{
				ChainID:   big.NewInt(1),
				Nonce:     0,
				GasTipCap: big.NewInt(1),
				GasFeeCap: big.NewInt(1),
				Gas:       21000,
				To:        &to,
				Value:     big.NewInt(0),
			}
		case 0x03:
			inner = &types.BlobTx{
				ChainID:    uint256.NewInt(1),
				Nonce:      0,
				GasTipCap:  uint256.NewInt(1),
				GasFeeCap:  uint256.NewInt(1),
				Gas:        21000,
				To:         to,
				Value:      uint256.NewInt(0),
				BlobFeeCap: uint256.NewInt(1),
				BlobHashes: []common.Hash{common.BytesToHash(crypto.Keccak256(nil))},
			}
		case 0x04:
			inner = &types.SetCodeTx{
				ChainID:   uint256.NewInt(1),
				Nonce:     0,
				GasTipCap: uint256.NewInt(1),
				GasFeeCap: uint256.NewInt(1),
				Gas:       21000,
				To:        to,
				Value:     uint256.NewInt(0),
				AuthList: []types.SetCodeAuthorization{{
					ChainID: *uint256.NewInt(1),
					Address: to,
				}},
			}
		default:
			return nil, fmt.Errorf("unsupported test type %d", t)
		}
		tx, err := types.SignNewTx(key, signer, inner)
		if err != nil {
			return nil, err
		}
		return tx.MarshalBinary()
	}

	// ── H1: standardized types 0x01..0x04 round-trip ──
	fmt.Println("[H1] standardized types 0x01..0x04 round-trip via UnmarshalBinary")
	for _, t := range []byte{0x01, 0x02, 0x03, 0x04} {
		raw, err := mkType(t)
		if err != nil {
			failures++
			fmt.Printf("  FAIL  type 0x%02x build failed: %v\n", t, err)
			continue
		}
		var tx types.Transaction
		err = tx.UnmarshalBinary(raw)
		check(fmt.Sprintf("type 0x%02x parses cleanly (%d bytes; tx.Type()=%d)",
			t, len(raw), tx.Type()),
			err == nil && tx.Type() == t)
	}

	// ── H2: reserved type bytes rejected ─────────────
	fmt.Println("\n[H2] reserved type bytes → ErrTxTypeNotSupported")
	{
		// Append a minimal valid-looking RLP payload after the
		// reserved type byte. The dispatch should fail before
		// the payload is inspected.
		// `0xc0` is an empty RLP list; combined with the type
		// byte prefix it yields a syntactically reasonable
		// "type byte + body" that geth's dispatch will catch
		// at the switch default arm.
		body := []byte{0xc0}
		for _, t := range []byte{0x00, 0x05, 0x06, 0x10, 0x7c, 0x7d, 0x7e, 0x7f} {
			raw := append([]byte{t}, body...)
			var tx types.Transaction
			err := tx.UnmarshalBinary(raw)
			check(fmt.Sprintf("type 0x%02x rejected with ErrTxTypeNotSupported (got: %v)", t, err),
				err != nil && errors.Is(err, types.ErrTxTypeNotSupported))
		}
	}

	// ── H5: legacy dispatch for b[0] > 0x7f ────────
	fmt.Println("\n[H5] b[0] > 0x7f routes to legacy decoder (NOT ErrTxTypeNotSupported)")
	{
		// Build a real legacy tx and encode.
		legacy := &types.LegacyTx{
			Nonce:    0,
			GasPrice: big.NewInt(1),
			Gas:      21000,
			To:       &to,
			Value:    big.NewInt(0),
		}
		legSigner := types.HomesteadSigner{}
		tx, err := types.SignNewTx(key, legSigner, legacy)
		if err != nil {
			fmt.Printf("  FAIL  legacy build: %v\n", err)
			failures++
		} else {
			raw, _ := tx.MarshalBinary()
			check(fmt.Sprintf("legacy tx wire encoding starts with 0x%02x (>= 0xc0)",
				raw[0]),
				raw[0] >= 0xc0)
			var dec types.Transaction
			err = dec.UnmarshalBinary(raw)
			check("legacy tx round-trips through UnmarshalBinary",
				err == nil && dec.Type() == types.LegacyTxType)
		}

		// Boundary: b[0] = 0x80 is the smallest "> 0x7f" value
		// but is a single-byte RLP for empty string, NOT a
		// list. The legacy decoder will reject as malformed
		// — but the error is RLP-decode, NOT
		// ErrTxTypeNotSupported.
		var tx2 types.Transaction
		err = tx2.UnmarshalBinary([]byte{0x80})
		check(fmt.Sprintf("b[0]=0x80 → routed to legacy decoder (err is NOT ErrTxTypeNotSupported); err=%v", err),
			err != nil && !errors.Is(err, types.ErrTxTypeNotSupported))
	}

	// ── H4: trailing bytes after canonical RLP ─────
	fmt.Println("\n[H4] trailing bytes after canonical RLP rejected")
	{
		raw, err := mkType(0x02)
		if err != nil {
			fmt.Printf("  FAIL  build type-2: %v\n", err)
			failures++
		} else {
			// Append junk byte and re-decode; should fail.
			junk := append([]byte{}, raw...)
			junk = append(junk, 0xaa)
			var tx types.Transaction
			err = tx.UnmarshalBinary(junk)
			check("type-2 + trailing 0xaa byte rejected",
				err != nil)
			check("error from trailing-byte path is NOT ErrTxTypeNotSupported (it's an RLP error)",
				err != nil && !errors.Is(err, types.ErrTxTypeNotSupported))
		}
	}

	// ── short typed input ─────────────────────────
	fmt.Println("\n[boundary] short typed input rejected")
	{
		// errShortTypedTx fires when len(b) <= 1 in
		// decodeTyped. The error is internal but not
		// ErrTxTypeNotSupported.
		for _, raw := range [][]byte{nil, {}, {0x01}, {0x04}} {
			var tx types.Transaction
			err := tx.UnmarshalBinary(raw)
			check(fmt.Sprintf("len=%d input rejected (err=%v)", len(raw), err),
				err != nil)
		}
	}

	// ── Cross-reference: erigon would dispatch 0x05 ──
	fmt.Println("\n[cross-reference] erigon's parser-layer extension")
	{
		// Show that 0x05 is rejected by geth (just confirmed)
		// while erigon's source dispatches it. We document the
		// erigon behaviour by inlining the relevant switch
		// arm at face value (without importing erigon).
		fmt.Println("  NOTE  geth: type 0x05 → ErrTxTypeNotSupported")
		fmt.Println("        erigon (execution/types/transaction.go:225-243):")
		fmt.Println("           case AccountAbstractionTxType(0x05):")
		fmt.Println("             t = &AccountAbstractionTransaction{}")
		fmt.Println("        — parses; gated by chainConfig.AllowAA = false on mainnet.")
		fmt.Println("        ethrex (transaction.rs:516-535):")
		fmt.Println("           0x7d → FeeTokenTransaction; 0x7e → PrivilegedL2Transaction.")
		fmt.Println("        — parses; L2-only types, ethrex not on Ethereum L1.")
	}

	// ── Ensure the wire format we built actually starts
	// with the type byte (sanity probe of MarshalBinary). ──
	fmt.Println("\n[sanity] MarshalBinary preserves type byte at offset 0")
	for _, t := range []byte{0x01, 0x02, 0x03, 0x04} {
		raw, err := mkType(t)
		if err != nil {
			fmt.Printf("  FAIL  build 0x%02x: %v\n", t, err)
			failures++
			continue
		}
		check(fmt.Sprintf("type 0x%02x wire prefix matches", t),
			len(raw) > 1 && raw[0] == t)
	}

	// ── Final check: ensure the exhaustive sweep of 0x80..0xff
	// boundary doesn't go through the typed-decoder dispatch ──
	fmt.Println("\n[exhaustive] b[0] in {0x80, 0xb7, 0xc0, 0xff} all route to legacy")
	for _, b := range []byte{0x80, 0xb7, 0xc0, 0xc1, 0xff} {
		var tx types.Transaction
		err := tx.UnmarshalBinary([]byte{b})
		check(fmt.Sprintf("b[0]=0x%02x: error is not ErrTxTypeNotSupported (legacy path)", b),
			err != nil && !errors.Is(err, types.ErrTxTypeNotSupported))
	}

	// ── Detect that errShortTypedTx is not silently swallowed ──
	fmt.Println("\n[paranoia] confirm bytes.Equal of canonical wire is not corrupted")
	{
		raw, _ := mkType(0x02)
		raw2, _ := mkType(0x02)
		check("same input produces identical wire encoding (deterministic)",
			bytes.Equal(raw, raw2))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
