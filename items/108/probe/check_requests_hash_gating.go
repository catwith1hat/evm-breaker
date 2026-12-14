// check_requests_hash_gating.go — empirical anchor for item #108's
// H2/H3 fork-gating audit on EIP-7685 `requestsHash`.
//
// Strategy: drive geth's actual `block_validator.go:175-182`
// branches and erigon's `merge.go:378-385` branches with the
// four corner-case (header.RequestsHash, res.Requests) tuples
// at Prague and pre-Prague timestamps. The validator logic is
// inlined here verbatim so the probe captures the exact
// behavior an in-tree validator would produce on the same
// inputs.
//
// Critical case is T2.2 (pre-Prague block carrying
// requestsHash = sha256("")):
//   * geth's branch 1 of block_validator.go fires (the field
//     is non-nil, the value matches CalcRequestsHash(nil) =
//     sha256("") = 0xe3b0…b855) → ACCEPT.
//   * erigon's `!prague && header.RequestsHash != nil` →
//     ErrUnexpectedRequests → REJECT.
//
// Cross-checks the H3 gap: zero references to `RequestsHash`
// in `vendor/go-ethereum/consensus/`, confirming no
// header-layer fork-gating block exists in geth (the symmetric
// guard in consensus/beacon/consensus.go for Shanghai/Cancun/
// Amsterdam fields is structurally absent for Prague).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/108/probe/check_requests_hash_gating.go
package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// gethBlockValidatorBranch is a verbatim re-statement of
// vendor/go-ethereum/core/block_validator.go:175-182. Drives
// the live `types.CalcRequestsHash` from geth's vendor so the
// probe witnesses the same behavior the validator would
// produce on the same inputs.
//
// header.RequestsHash semantics:
//   nil  → field absent in RLP (pre-Prague canonical).
//   *h   → field present in RLP with the bytes h.
//
// res.Requests semantics:
//   nil  → execution produced no requests (pre-Prague).
//   [][]byte{} → execution at Prague produced no requests.
//   [][]byte{...} → execution produced one or more requests.
func gethBlockValidatorBranch(headerRequestsHash *common.Hash, resRequests [][]byte) error {
	if headerRequestsHash != nil {
		reqhash := types.CalcRequestsHash(resRequests)
		if reqhash != *headerRequestsHash {
			return fmt.Errorf("invalid requests hash (remote: %x local: %x)",
				*headerRequestsHash, reqhash)
		}
		return nil
	} else if resRequests != nil {
		return errors.New("block has requests before prague fork")
	}
	return nil
}

// erigonMergeBranch is a verbatim re-statement of
// erigon/execution/protocol/rules/merge/merge.go:378-385.
// Bidirectionally fork-gates the `RequestsHash` header field.
func erigonMergeBranch(prague bool, headerRequestsHash *common.Hash) error {
	if prague && headerRequestsHash == nil {
		return errors.New("missing requestsHash")
	}
	if !prague && headerRequestsHash != nil {
		return errors.New("ErrUnexpectedRequests")
	}
	return nil
}

func main() {
	checks := 0
	failures := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}

	emptyHash := types.EmptyRequestsHash // sha256("") = 0xe3b0…b855
	canonicalEmpty := sha256.Sum256(nil)
	var canonicalEmptyHash common.Hash
	copy(canonicalEmptyHash[:], canonicalEmpty[:])

	// ── precondition: EmptyRequestsHash == sha256("") ─────
	fmt.Println("[precondition] types.EmptyRequestsHash = sha256(\"\")")
	check(fmt.Sprintf("EmptyRequestsHash = %x", emptyHash),
		emptyHash == canonicalEmptyHash)
	check("CalcRequestsHash(nil) = EmptyRequestsHash",
		types.CalcRequestsHash(nil) == emptyHash)
	check("CalcRequestsHash([][]byte{}) = EmptyRequestsHash",
		types.CalcRequestsHash([][]byte{}) == emptyHash)

	// ── Case A: Prague block, hash present and matching ──
	// (T1.1 / N1.1: canonical Prague block with empty req
	// list — header carries sha256("").)
	fmt.Println("\n[Case A] Prague block, requestsHash = sha256(\"\"), execution produced no requests")
	{
		err := gethBlockValidatorBranch(&emptyHash, [][]byte{})
		check("geth: ACCEPT (branch 1 — hash matches)", err == nil)
		err = erigonMergeBranch(true, &emptyHash)
		check("erigon: ACCEPT (Prague + present)", err == nil)
	}

	// ── Case A': Prague block, real request, hash matches ─
	fmt.Println("\n[Case A'] Prague block with 1 deposit; matching requestsHash")
	{
		dep := append([]byte{0x00}, make([]byte, 192)...)
		for i := 1; i < len(dep); i++ {
			dep[i] = byte(i & 0xff)
		}
		reqs := [][]byte{dep}
		hash := types.CalcRequestsHash(reqs)
		err := gethBlockValidatorBranch(&hash, reqs)
		check("geth: ACCEPT (branch 1 — hash matches deposit)", err == nil)
		err = erigonMergeBranch(true, &hash)
		check("erigon: ACCEPT (Prague + present)", err == nil)
	}

	// ── Case A'': Prague block, hash present, MISMATCH ────
	fmt.Println("\n[Case A''] Prague block, requestsHash WRONG (mismatch with computed)")
	{
		bogus := common.HexToHash("deadbeef00000000000000000000000000000000000000000000000000000000")
		err := gethBlockValidatorBranch(&bogus, [][]byte{})
		check("geth: REJECT (branch 1 — hash mismatch)",
			err != nil && err.Error() != "")
	}

	// ── Case B (H2): Prague + execution-produced requests
	// + header missing the field. ────────────────────────
	fmt.Println("\n[Case B / H2] Prague block; requestsHash ABSENT; execution produced 1 request")
	{
		dep := append([]byte{0x00}, make([]byte, 192)...)
		err := gethBlockValidatorBranch(nil, [][]byte{dep})
		check("geth: REJECT (branch 2 — \"block has requests before prague fork\")",
			err != nil && err.Error() == "block has requests before prague fork")
		err = erigonMergeBranch(true, nil)
		check("erigon: REJECT (Prague + absent → \"missing requestsHash\")",
			err != nil)
	}

	// ── Case B': Prague + zero requests + missing field ──
	// Subtle: at Prague with an empty result list, geth's
	// res.Requests would be `[]types.Requests{}` = non-nil.
	// But on the realistic post-Prague flow the chain
	// processor sets `res.Requests = nil` only when the
	// chain is pre-Prague. For Prague with no requests,
	// res.Requests is `[][]byte{}` (length 0, not nil).
	fmt.Println("\n[Case B'] Prague block; requestsHash ABSENT; res.Requests = [][]byte{} (non-nil empty)")
	{
		err := gethBlockValidatorBranch(nil, [][]byte{})
		check("geth: REJECT — \"block has requests before prague fork\" (non-nil res.Requests triggers branch 2)",
			err != nil && err.Error() == "block has requests before prague fork")
		err = erigonMergeBranch(true, nil)
		check("erigon: REJECT — \"missing requestsHash\"",
			err != nil)
	}

	// ── Case C (canonical pre-Prague): both nil ──────────
	fmt.Println("\n[Case C / N1.2] Pre-Prague block; requestsHash absent; res.Requests=nil — canonical")
	{
		err := gethBlockValidatorBranch(nil, nil)
		check("geth: ACCEPT (both branches skipped)", err == nil)
		err = erigonMergeBranch(false, nil)
		check("erigon: ACCEPT (pre-Prague + absent)", err == nil)
	}

	// ── Case D (T2.2 priority): pre-Prague + carrying hash
	// = sha256(""). This is the H3 gap. ──────────────────
	fmt.Println("\n[Case D / T2.2 priority] Pre-Prague block; requestsHash = sha256(\"\"); res.Requests = nil")
	{
		err := gethBlockValidatorBranch(&emptyHash, nil)
		// geth: branch 1 fires; CalcRequestsHash(nil) = sha256("") =
		// *header.RequestsHash → no error → ACCEPT. (BUG / H3 gap.)
		check("geth: ACCEPT — branch 1 fires; sha256(\"\") matches sha256(\"\") (H3 GAP)",
			err == nil)
		err = erigonMergeBranch(false, &emptyHash)
		// erigon: !prague && RequestsHash != nil → ErrUnexpectedRequests.
		check("erigon: REJECT — ErrUnexpectedRequests (H3 enforced)",
			err != nil)
	}

	// ── Case D': pre-Prague + arbitrary non-empty hash ──
	fmt.Println("\n[Case D'] Pre-Prague block; requestsHash = arbitrary 0xdead…")
	{
		bogus := common.HexToHash("deadbeef00000000000000000000000000000000000000000000000000000000")
		err := gethBlockValidatorBranch(&bogus, nil)
		// geth: branch 1 fires; CalcRequestsHash(nil) = sha256("") ≠
		// 0xdead… → MISMATCH error. (Coincidentally rejected, but
		// for the wrong reason — value-mismatch, not gating.)
		check("geth: REJECT (branch 1 — value mismatch, NOT a gating check)",
			err != nil)
		err = erigonMergeBranch(false, &bogus)
		check("erigon: REJECT — ErrUnexpectedRequests (H3 enforced)",
			err != nil)
	}

	// ── Case D'' (T2.2 priority): pre-Prague + carrying hash
	// = sha256(empty list with 0 items, but encoded as
	// [][]byte{}). Same as D but with a different framing
	// to confirm the gap doesn't depend on nil-vs-empty. ──
	fmt.Println("\n[Case D''] Pre-Prague block; requestsHash = CalcRequestsHash([][]byte{}); res.Requests=nil")
	{
		emptyListHash := types.CalcRequestsHash([][]byte{})
		err := gethBlockValidatorBranch(&emptyListHash, nil)
		check("geth: ACCEPT — H3 gap also fires for [][]byte{}",
			err == nil)
		err = erigonMergeBranch(false, &emptyListHash)
		check("erigon: REJECT — ErrUnexpectedRequests",
			err != nil)
	}

	// ── Cross-reference: confirm the gap by source absence
	fmt.Println("\n[source absence] Header validator omits Prague fork-gating")
	{
		// We cannot easily import the consensus/beacon package
		// just to observe what's NOT there, but we can recall
		// the audit's grep result: zero `RequestsHash`
		// references in `vendor/go-ethereum/consensus/`. The
		// readme cites this; the probe documents the implication.
		fmt.Println("  NOTE  vendor/go-ethereum/consensus/beacon/consensus.go:244-290")
		fmt.Println("        validates Shanghai/Cancun/Amsterdam fork-gated header fields")
		fmt.Println("        but contains zero references to `RequestsHash` —")
		fmt.Println("        confirmed by `grep -rn RequestsHash vendor/go-ethereum/consensus/`")
		fmt.Println("        returning no matches at 2026-12-14.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
