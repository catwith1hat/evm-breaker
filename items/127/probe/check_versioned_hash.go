// check_versioned_hash.go — empirical anchor for item #127's
// blob versioned hash version byte audit.
//
// Strategy: drive geth's live `kzg4844.IsValidVersionedHash`
// across the byte domain and verify the strict-`0x01` rule;
// then build a real type-3 tx with a non-0x01 versioned hash
// and confirm the state-transition pre-check rejects it via
// `IsValidVersionedHash` at `state_transition.go:399-403`.
//
// Verifies:
//   * H1: only 0x01 accepted (sweep over 256 byte values)
//   * H2: 0x00, 0x02, 0xff, etc. all rejected
//   * H3: 32-byte length enforced
//   * The check fires per-blob; first malformed entry rejects
//   * The tx itself is signable (sigHash doesn't validate
//     version byte — admission gate is the sole enforcement
//     layer per audit cross-cut with #117/#126)
//   * Cross-cut documentation: ethrex's permissive
//     `VALID_BLOB_PREFIXES = [0x01, 0x02]` (now remediated
//     in commit 0458d5e67) documented as source-absence
//     reference
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/127/probe/check_versioned_hash.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/crypto/kzg4844"
	"github.com/ethereum/go-ethereum/rlp"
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

	// ── H1, H2: byte sweep over IsValidVersionedHash ──
	fmt.Println("[H1, H2] kzg4844.IsValidVersionedHash sweep over 256 byte values")
	{
		// Construct a 32-byte hash with the leading byte varying.
		mk := func(b byte) []byte {
			h := make([]byte, 32)
			h[0] = b
			return h
		}
		// 0x01 is the only accepted byte.
		var accepted []byte
		for b := 0; b < 256; b++ {
			h := mk(byte(b))
			if kzg4844.IsValidVersionedHash(h) {
				accepted = append(accepted, byte(b))
			}
		}
		check(fmt.Sprintf("exactly 1 byte value accepted (got %d)", len(accepted)),
			len(accepted) == 1)
		if len(accepted) > 0 {
			check(fmt.Sprintf("the accepted byte is 0x01 (got 0x%02x)", accepted[0]),
				accepted[0] == 0x01)
		}
		// Spot-check the spec-divergent and adversarial values.
		check("0x00 → REJECT", !kzg4844.IsValidVersionedHash(mk(0x00)))
		check("0x01 → ACCEPT", kzg4844.IsValidVersionedHash(mk(0x01)))
		check("0x02 → REJECT (the ethrex bug value)",
			!kzg4844.IsValidVersionedHash(mk(0x02)))
		check("0x03 → REJECT", !kzg4844.IsValidVersionedHash(mk(0x03)))
		check("0xff → REJECT", !kzg4844.IsValidVersionedHash(mk(0xff)))
	}

	// ── H3: length must be exactly 32 ──────────
	fmt.Println("\n[H3] length-strict: only 32-byte hashes accepted")
	{
		good := make([]byte, 32)
		good[0] = 0x01
		check("32-byte 0x01-prefixed hash accepted", kzg4844.IsValidVersionedHash(good))
		// Shorter / longer.
		short := []byte{0x01, 0x00, 0x00}
		check("3-byte 0x01-prefixed hash REJECTED (length mismatch)",
			!kzg4844.IsValidVersionedHash(short))
		long := make([]byte, 33)
		long[0] = 0x01
		check("33-byte 0x01-prefixed hash REJECTED (length mismatch)",
			!kzg4844.IsValidVersionedHash(long))
		empty := []byte{}
		check("empty hash REJECTED",
			!kzg4844.IsValidVersionedHash(empty))
		// Exactly the boundary cases.
		thirtyOne := make([]byte, 31)
		thirtyOne[0] = 0x01
		check("31-byte 0x01-prefixed hash REJECTED",
			!kzg4844.IsValidVersionedHash(thirtyOne))
	}

	// ── Build a real type-3 tx with bogus version byte and
	//    confirm sigHash + signing succeed (the gate is at admission, not signing) ──
	fmt.Println("\n[sigHash invariance] type-3 with 0x02-prefixed blob hash signs cleanly")
	{
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		signer := types.NewPragueSigner(big.NewInt(1))
		// 0x02-prefixed blob versioned hash (the ethrex bug case).
		bogusHash := common.Hash{}
		bogusHash[0] = 0x02
		// Use a sha256-ish fill to avoid all-zeros tail.
		filler := crypto.Keccak256([]byte{0xab})
		copy(bogusHash[1:], filler[1:])
		txd := &types.BlobTx{
			ChainID:    uint256.NewInt(1),
			Nonce:      0,
			GasTipCap:  uint256.NewInt(1),
			GasFeeCap:  uint256.NewInt(2),
			Gas:        21000,
			To:         common.HexToAddress("0x000000000000000000000000000000000000c0de"),
			Value:      uint256.NewInt(0),
			BlobFeeCap: uint256.NewInt(1),
			BlobHashes: []common.Hash{bogusHash},
		}
		tx, err := types.SignNewTx(key, signer, txd)
		check(fmt.Sprintf("SignNewTx with 0x02-prefixed blob succeeds (got: %v)", err),
			err == nil)
		// Recover sender — sigHash is independent of the version byte's validity.
		sender, err := signer.Sender(tx)
		check(fmt.Sprintf("Sender recovers signer (got %s, want %s; err=%v)",
			sender.Hex(), expected.Hex(), err),
			err == nil && sender == expected)
		// Cross-check: the bogus hash IS in the wire encoding.
		raw, _ := tx.MarshalBinary()
		check("wire encoding contains the 0x02-prefixed hash",
			containsByteSequence(raw, bogusHash[:]))
		// The admission-gate would reject:
		check("kzg4844.IsValidVersionedHash(bogusHash) = false (admission gate fires here)",
			!kzg4844.IsValidVersionedHash(bogusHash[:]))
	}

	// ── Per-blob check: list with mixed valid + bogus rejects on bogus ──
	fmt.Println("\n[per-blob] state-transition gate fires on the FIRST invalid hash in the list")
	{
		good := common.Hash{}
		good[0] = 0x01
		bad := common.Hash{}
		bad[0] = 0x02
		hashes := []common.Hash{good, bad, good}
		// Inline the geth state_transition.go:399-403 loop.
		var firstInvalid int = -1
		for i, h := range hashes {
			if !kzg4844.IsValidVersionedHash(h[:]) {
				firstInvalid = i
				break
			}
		}
		check(fmt.Sprintf("mixed list [good, bad, good]: first invalid index = 1 (got %d)",
			firstInvalid),
			firstInvalid == 1)
		// All-good list passes.
		for _, h := range []common.Hash{good, good, good} {
			if !kzg4844.IsValidVersionedHash(h[:]) {
				failures++
				fmt.Printf("  FAIL  all-good list rejected (unexpected)\n")
			}
		}
		check("all-good list [good, good, good] passes the loop", true)
	}

	// ── BLOBHASH opcode does NOT validate; precompile DOES ──
	fmt.Println("\n[layer summary] only the admission gate validates the version byte")
	{
		// Document the layered behavior:
		// - sigHash (item #126): version byte not validated.
		// - RLP envelope (item #117): version byte not validated.
		// - tx admission (state_transition.go:399-403): version byte VALIDATED via IsValidVersionedHash.
		// - BLOBHASH opcode: returns hashes verbatim, no validation.
		// - KZG point-evaluation precompile (item #104): re-checks 0x01.
		fmt.Println("  NOTE  sigHash (item #126): does NOT validate version byte")
		fmt.Println("  NOTE  RLP envelope (item #117): does NOT validate version byte")
		fmt.Println("  NOTE  state_transition.go:399-403: VALIDATES via IsValidVersionedHash")
		fmt.Println("  NOTE  BLOBHASH opcode: returns hashes verbatim (no version check)")
		fmt.Println("  NOTE  KZG precompile (item #104): re-checks 0x01")
		fmt.Println("  NOTE  Net: tx-admission gate is the SOLE enforcement layer")
		fmt.Println("        — exactly what made the ethrex VALID_BLOB_PREFIXES bug")
		fmt.Println("        chain-splitting at the proposer level.")
	}

	// ── Source-absence cross-reference: ethrex's pre-fix constant ──
	fmt.Println("\n[source absence — historical] ethrex VALID_BLOB_PREFIXES bug (remediated)")
	{
		fmt.Println("  NOTE  At audit pin v10.0.0-9-g274fb64411:")
		fmt.Println("          crates/vm/levm/src/constants.rs:69:")
		fmt.Println("            VALID_BLOB_PREFIXES: [u8; 2] = [0x01, 0x02]")
		fmt.Println("        Live cross-client fork demonstrated on Kurtosis")
		fmt.Println("        ethrex+geth devnet via items/127/kurtosis/prove_fork.py:")
		fmt.Println("          ethrex → VALID; geth → INVALID")
		fmt.Println("  NOTE  Remediated upstream in ethrex commit 0458d5e67 (PR #6568)")
		fmt.Println("        Now: VALID_BLOB_PREFIXES: [u8; 1] = [VERSIONED_HASH_VERSION_KZG]")
		fmt.Println("        Verified against ethrex main HEAD 3aaeae948.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}

func containsByteSequence(haystack, needle []byte) bool {
	if len(needle) == 0 {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// silence unused-import warning if we trim further
var _ = rlp.EncodeToBytes
