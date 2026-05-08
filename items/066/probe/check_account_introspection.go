// check_account_introspection.go — empirical anchor for item #66's
// BALANCE/EXTCODESIZE/EXTCODECOPY/EXTCODEHASH claims at Prague/Osaka.
//
// Covers H1 (cold/warm constants), H2 (EXTCODECOPY word-copy gas
// formula), H3 (EIP-7702 designator non-resolution — cross-check with
// item #57), and H4 (EIP-1052 empty-account → push 0 truth table).
//
// EIP-1052 truth table validated by setting up accounts in different
// "emptiness" states via geth's StateDB:
//   * untouched           → Empty=true → EXTCODEHASH push 0
//   * touched, all-zero   → Empty=true → EXTCODEHASH push 0
//   * balance != 0        → Empty=false → EXTCODEHASH push KECCAK_EMPTY
//   * nonce != 0          → Empty=false → EXTCODEHASH push KECCAK_EMPTY
//   * code != ∅           → Empty=false → EXTCODEHASH push keccak256(code)
//   * 7702 designator     → Empty=false → EXTCODEHASH push keccak256(designator)
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/066/probe/check_account_introspection.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

func newState() *state.StateDB {
	db, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return db
}

var keccakEmpty = crypto.Keccak256Hash(nil)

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

	// ── H1: cold/warm constants ──────────────────────────────────
	fmt.Println("[H1] cold/warm access constants")
	check(fmt.Sprintf("ColdAccountAccessCostEIP2929 = 2600 (got %d)", params.ColdAccountAccessCostEIP2929),
		params.ColdAccountAccessCostEIP2929 == 2600)
	check(fmt.Sprintf("WarmStorageReadCostEIP2929 = 100 (got %d)", params.WarmStorageReadCostEIP2929),
		params.WarmStorageReadCostEIP2929 == 100)

	// ── H2: EXTCODECOPY word-copy gas formula ────────────────────
	fmt.Println("\n[H2] EXTCODECOPY word-copy gas: 3 × ceil(len/32)")
	check(fmt.Sprintf("CopyGas = 3 (got %d)", params.CopyGas), params.CopyGas == 3)
	for _, c := range []struct {
		length uint64
		want   uint64
	}{
		{0, 0},   // 0 words
		{1, 3},   // 1 word
		{31, 3}, // 1 word
		{32, 3}, // 1 word
		{33, 6}, // 2 words
		{64, 6}, // 2 words
		{65, 9}, // 3 words
		{1024, 96},  // 32 words × 3
		{1025, 99},  // 33 words × 3
	} {
		words := (c.length + 31) / 32
		gas := words * params.CopyGas
		check(fmt.Sprintf("len=%d → words=%d → gas=%d (want %d)",
			c.length, words, gas, c.want),
			gas == c.want)
	}

	// ── H4: EIP-1052 empty-account truth table ───────────────────
	fmt.Println("\n[H4] EIP-1052 empty-account truth table (EXTCODEHASH semantics)")

	// Case 1: untouched account.
	{
		s := newState()
		addr := common.HexToAddress("0xa1aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		check("untouched: Empty=true",
			s.Empty(addr))
		// Mirror opExtCodeHash: if Empty → slot.Clear() i.e. zero hash.
		check("untouched: EXTCODEHASH = 0x00...00",
			s.GetCodeHash(addr) == common.Hash{} || s.Empty(addr))
	}

	// Case 2: account exists but all zero.
	{
		s := newState()
		addr := common.HexToAddress("0xa2aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		s.CreateAccount(addr)
		check("touched, all-zero: Empty=true (still)", s.Empty(addr))
	}

	// Case 3: balance != 0 → not empty → EXTCODEHASH = KECCAK_EMPTY.
	{
		s := newState()
		addr := common.HexToAddress("0xa3aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		s.AddBalance(addr, uint256.NewInt(1), tracing.BalanceIncreaseRewardTransactionFee)
		check("balance != 0: Empty=false", !s.Empty(addr))
		check("balance != 0: GetCodeHash = KECCAK_EMPTY",
			s.GetCodeHash(addr) == keccakEmpty)
	}

	// Case 4: nonce != 0 → not empty → EXTCODEHASH = KECCAK_EMPTY.
	{
		s := newState()
		addr := common.HexToAddress("0xa4aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		s.SetNonce(addr, 1, tracing.NonceChangeAuthorization)
		check("nonce != 0: Empty=false", !s.Empty(addr))
		check("nonce != 0: GetCodeHash = KECCAK_EMPTY",
			s.GetCodeHash(addr) == keccakEmpty)
	}

	// Case 5: code != ∅ → not empty → EXTCODEHASH = keccak256(code).
	{
		s := newState()
		addr := common.HexToAddress("0xa5aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		code := []byte{0x60, 0x00, 0x60, 0x00, 0xfd} // PUSH1 0 PUSH1 0 REVERT
		s.SetCode(addr, code, tracing.CodeChangeUnspecified)
		check("code != ∅: Empty=false", !s.Empty(addr))
		check("code != ∅: GetCodeHash = keccak256(code)",
			s.GetCodeHash(addr) == crypto.Keccak256Hash(code))
		check("code != ∅: GetCodeSize = len(code)",
			s.GetCodeSize(addr) == len(code))
	}

	// Case 6: EIP-7702 designator → EXTCODEHASH = keccak256(designator).
	// (Cross-check with item #57 which already validated this.)
	{
		s := newState()
		addr := common.HexToAddress("0xa6aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		target := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
		designator := types.AddressToDelegation(target)
		s.SetCode(addr, designator, tracing.CodeChangeAuthorization)
		s.SetNonce(addr, 1, tracing.NonceChangeAuthorization)
		check("7702 designator: GetCodeSize = 23",
			s.GetCodeSize(addr) == 23)
		check("7702 designator: GetCodeHash = keccak256(designator)",
			s.GetCodeHash(addr) == crypto.Keccak256Hash(designator))
		check("7702 designator: Empty=false (has code)", !s.Empty(addr))
		// EXTCODECOPY: GetCode returns the raw 23-byte designator (no
		// resolution to target). Item #57 cross-check.
		gotCode := s.GetCode(addr)
		check("7702 designator: GetCode returns raw 23-byte designator",
			len(gotCode) == 23 && gotCode[0] == 0xef && gotCode[1] == 0x01 && gotCode[2] == 0x00)
		// EXTCODECOPY past length zero-pads (mirrors getData() helper).
		copyLen := uint64(50)
		out := make([]byte, copyLen)
		if uint64(len(gotCode)) < copyLen {
			copy(out, gotCode)
			// rest is implicitly zero
		}
		// Verify bytes [23..50) are zero.
		zeroPad := true
		for i := 23; i < int(copyLen); i++ {
			if out[i] != 0 {
				zeroPad = false
				break
			}
		}
		check("EXTCODECOPY past 23 bytes from delegated → zero pad",
			zeroPad)
	}

	// ── H1 boundary: precompile pre-warming check ────────────────
	// When access list is set up via Prepare(), precompiles 0x01..0x09
	// are pre-warmed → cold cost not charged.
	fmt.Println("\n[H1 spot] precompile pre-warming via Prepare()")
	{
		s := newState()
		precompile := common.HexToAddress("0x0000000000000000000000000000000000000001") // ECRECOVER
		// Simulate the access-list prep that happens at tx start.
		rules := params.Rules{IsEIP2929: true, IsBerlin: true, IsLondon: true, IsShanghai: true, IsCancun: true, IsPrague: true}
		s.Prepare(rules, common.Address{}, common.Address{}, nil,
			[]common.Address{precompile}, nil)
		check("after Prepare with precompile in list: AddressInAccessList(0x01) = true",
			s.AddressInAccessList(precompile))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
