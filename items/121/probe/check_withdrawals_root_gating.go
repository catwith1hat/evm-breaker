// check_withdrawals_root_gating.go — empirical anchor for
// item #121's `withdrawalsRoot` fork-gating audit (EIP-4895
// at Shanghai+, Prague-active).
//
// Strategy: drive geth's verbatim header-validator gate from
// `consensus/beacon/consensus.go:246-253` and the body
// validator from `core/block_validator.go:74-86` against the
// four corner cases:
//
//   * Shanghai + present + matches body → ACCEPT
//   * Shanghai + absent (header) → REJECT "missing withdrawalsHash"
//   * Shanghai + present + body absent → REJECT "missing withdrawals in block body"
//   * Shanghai + present + body mismatch → REJECT "withdrawals root hash mismatch"
//   * pre-Shanghai + absent → ACCEPT
//   * pre-Shanghai + present (header) → REJECT "invalid withdrawalsHash"
//   * pre-Shanghai + present (body) → REJECT "withdrawals present in block body"
//
// Drives geth's live `types.DeriveSha` over `Withdrawals` and
// verifies the root matches across body validation. Also
// computes the empty-withdrawals root and verifies it matches
// `types.EmptyRootHash`.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/121/probe/check_withdrawals_root_gating.go
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/trie"
)

// gethHeaderShanghaiGate is a verbatim re-statement of
// vendor/go-ethereum/consensus/beacon/consensus.go:246-253.
func gethHeaderShanghaiGate(shanghai bool, withdrawalsHash *common.Hash) error {
	if shanghai && withdrawalsHash == nil {
		return errors.New("missing withdrawalsHash")
	}
	if !shanghai && withdrawalsHash != nil {
		return fmt.Errorf("invalid withdrawalsHash: have %x, expected nil", withdrawalsHash)
	}
	return nil
}

// gethBodyValidator is a verbatim re-statement of the
// withdrawals-related branches of
// vendor/go-ethereum/core/block_validator.go:74-86.
func gethBodyValidator(withdrawalsHash *common.Hash, body types.Withdrawals) error {
	if withdrawalsHash != nil {
		if body == nil {
			return errors.New("missing withdrawals in block body")
		}
		if hash := types.DeriveSha(body, trie.NewStackTrie(nil)); hash != *withdrawalsHash {
			return fmt.Errorf("withdrawals root hash mismatch (header value %x, calculated %x)",
				*withdrawalsHash, hash)
		}
		return nil
	}
	if body != nil {
		return errors.New("withdrawals present in block body")
	}
	return nil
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

	// Build a real (non-empty) withdrawals body and compute its root.
	body := types.Withdrawals{
		{Index: 0, Validator: 1, Address: common.HexToAddress("0x01"), Amount: 32_000_000_000},
		{Index: 1, Validator: 2, Address: common.HexToAddress("0x02"), Amount: 16_000_000_000},
	}
	root := types.DeriveSha(body, trie.NewStackTrie(nil))

	// Empty body (zero withdrawals) — root should be EmptyRootHash.
	emptyRoot := types.DeriveSha(types.Withdrawals{}, trie.NewStackTrie(nil))

	// ── precondition: empty-list root matches EmptyRootHash ──
	fmt.Println("[precondition] empty Withdrawals list → EmptyRootHash")
	check(fmt.Sprintf("DeriveSha([]) = EmptyRootHash (got %s)", emptyRoot.Hex()),
		emptyRoot == types.EmptyRootHash)

	// ── Case A (Shanghai + present + body match): ACCEPT ──
	fmt.Println("\n[Case A / H1] Shanghai + WithdrawalsHash present + body matches")
	{
		err := gethHeaderShanghaiGate(true, &root)
		check("header gate ACCEPT (root present at Shanghai)", err == nil)
		err = gethBodyValidator(&root, body)
		check("body gate ACCEPT (root matches)", err == nil)
	}

	// ── Case B (Shanghai + absent header): REJECT ──
	fmt.Println("\n[Case B / H2] Shanghai + WithdrawalsHash absent in header")
	{
		err := gethHeaderShanghaiGate(true, nil)
		check(fmt.Sprintf("header gate REJECT \"missing withdrawalsHash\" (got: %v)", err),
			err != nil && err.Error() == "missing withdrawalsHash")
	}

	// ── Case C (Shanghai + header present + body absent): REJECT ──
	fmt.Println("\n[Case C] Shanghai + WithdrawalsHash present + body absent")
	{
		err := gethBodyValidator(&root, nil)
		check(fmt.Sprintf("body gate REJECT \"missing withdrawals in block body\" (got: %v)", err),
			err != nil && err.Error() == "missing withdrawals in block body")
	}

	// ── Case D (Shanghai + body mismatch): REJECT ──
	fmt.Println("\n[Case D] Shanghai + WithdrawalsHash present + body mismatch")
	{
		bogus := common.HexToHash("deadbeef00000000000000000000000000000000000000000000000000000000")
		err := gethBodyValidator(&bogus, body)
		check(fmt.Sprintf("body gate REJECT \"withdrawals root hash mismatch\" (got: %v)", err),
			err != nil)
	}

	// ── Case E (pre-Shanghai + both absent): ACCEPT ──
	fmt.Println("\n[Case E / N1.2] pre-Shanghai + WithdrawalsHash absent + body absent")
	{
		err := gethHeaderShanghaiGate(false, nil)
		check("header gate ACCEPT", err == nil)
		err = gethBodyValidator(nil, nil)
		check("body gate ACCEPT", err == nil)
	}

	// ── Case F / H3 (pre-Shanghai + header present): REJECT ──
	fmt.Println("\n[Case F / H3] pre-Shanghai + WithdrawalsHash present in header")
	{
		err := gethHeaderShanghaiGate(false, &root)
		check(fmt.Sprintf("header gate REJECT \"invalid withdrawalsHash\" (got: %v)", err),
			err != nil)
	}

	// ── Case G (pre-Shanghai + body present): REJECT via body validator ──
	fmt.Println("\n[Case G] pre-Shanghai + body present (header absent)")
	{
		err := gethBodyValidator(nil, body)
		check(fmt.Sprintf("body gate REJECT \"withdrawals present in block body\" (got: %v)", err),
			err != nil && err.Error() == "withdrawals present in block body")
	}

	// ── Case H: empty-body Shanghai+ block → root = EmptyRootHash ──
	fmt.Println("\n[Case H] Shanghai + empty body + EmptyRootHash header")
	{
		err := gethHeaderShanghaiGate(true, &emptyRoot)
		check("header gate ACCEPT (EmptyRootHash valid presence)", err == nil)
		err = gethBodyValidator(&emptyRoot, types.Withdrawals{})
		check("body gate ACCEPT (empty body matches EmptyRootHash)", err == nil)
	}

	// ── Sanity: types.EmptyRootHash is the well-known constant ──
	fmt.Println("\n[constant] types.EmptyRootHash byte-for-byte")
	{
		want := common.HexToHash("0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421")
		check(fmt.Sprintf("EmptyRootHash = 0x56e81f17…b421 (got %s)",
			types.EmptyRootHash.Hex()),
			types.EmptyRootHash == want)
	}

	// ── Source-absence cross-reference: ethrex's gap ──
	fmt.Println("\n[source absence] ethrex's validate_prague_header_fields lacks a withdrawals_root check")
	{
		// We can't easily import ethrex, but we document the
		// audit's source-absence finding: ethrex's
		// `crates/common/types/block.rs:738-758` has explicit
		// presence checks for excess_blob_gas, blob_gas_used,
		// parent_beacon_block_root, and requests_hash, but NOT
		// for withdrawals_root. The `(None, None)` arm of
		// `validate_block_body` at `block.rs:729` passes
		// without a Shanghai+ guard. This is the residual H2
		// gap.
		fmt.Println("  NOTE  geth's consensus/beacon/consensus.go:246-253 implements")
		fmt.Println("        the strict bidirectional gate (verbatim above).")
		fmt.Println("  NOTE  ethrex's validate_prague_header_fields at")
		fmt.Println("        crates/common/types/block.rs:738-758 checks 4 fields")
		fmt.Println("        (excess_blob_gas, blob_gas_used, parent_beacon_block_root,")
		fmt.Println("        requests_hash) but NOT withdrawals_root.")
		fmt.Println("  NOTE  ethrex's validate_block_body's `(None, None)` arm at")
		fmt.Println("        block.rs:729 passes without a fork-activation guard.")
		fmt.Println("  NOTE  These two gaps together form the 5-vs-1 H2 split.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
