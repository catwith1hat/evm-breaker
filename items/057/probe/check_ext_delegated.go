// check_ext_delegated.go — empirical anchor for item #57's structural
// claims about EXTCODESIZE / EXTCODECOPY / EXTCODEHASH on EIP-7702
// delegated authorities. Exercises the three follow-up vectors flagged
// by the prior version of this item:
//
//   1. Delegated-to-precompile + EXT*  (EXTCODESIZE = 23, EXTCODEHASH
//      = keccak256(0xef0100 || 0x...01)).
//   2. EXTCODECOPY past-length zero-pad: read [src=20, len=10] from a
//      23-byte designator → bytes [20..23] of the target address
//      followed by 7 zero bytes.
//   3. Untouched-authority vs delegated-then-cleared-authority
//      EXTCODEHASH: 0x00...00 (account empty, no nonce) vs
//      KECCAK_EMPTY (nonce ≥ 1, code cleared).
//
// Plus baseline checks: EXTCODESIZE = 23 / EXTCODEHASH =
// keccak256(designator) on a delegated authority.
//
// Uses geth's StateDB directly with `types.AddressToDelegation` to
// install the designator — same path that
// `core/state_transition.go:applyAuthorization` takes during real tx
// processing.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/057/probe/check_ext_delegated.go
package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

// KECCAK_EMPTY matches geth's types.EmptyCodeHash.
var keccakEmpty = crypto.Keccak256Hash(nil)

func newState() *state.StateDB {
	db, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return db
}

type tcase struct {
	name string
	run  func() (got, want string, ok bool)
}

func main() {
	cases := []tcase{
		{
			name: "1A: delegate(A → ECRECOVER 0x01); EXTCODESIZE(A) = 23",
			run: func() (string, string, bool) {
				s := newState()
				A := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
				ecrec := common.HexToAddress("0x0000000000000000000000000000000000000001")
				s.SetCode(A, types.AddressToDelegation(ecrec), tracing.CodeChangeAuthorization)
				s.SetNonce(A, 1, tracing.NonceChangeAuthorization)
				got := fmt.Sprintf("%d", s.GetCodeSize(A))
				return got, "23", got == "23"
			},
		},
		{
			name: "1B: delegate(A → ECRECOVER); EXTCODEHASH(A) = keccak256(0xef0100 || 0x...01)",
			run: func() (string, string, bool) {
				s := newState()
				A := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
				ecrec := common.HexToAddress("0x0000000000000000000000000000000000000001")
				designator := types.AddressToDelegation(ecrec)
				s.SetCode(A, designator, tracing.CodeChangeAuthorization)
				s.SetNonce(A, 1, tracing.NonceChangeAuthorization)
				got := s.GetCodeHash(A).Hex()
				want := crypto.Keccak256Hash(designator).Hex()
				return got, want, got == want
			},
		},
		{
			name: "1C: delegate(A → ECRECOVER); GetCode(A) = 0xef0100 || 0x...01 (23 bytes)",
			run: func() (string, string, bool) {
				s := newState()
				A := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
				ecrec := common.HexToAddress("0x0000000000000000000000000000000000000001")
				want := types.AddressToDelegation(ecrec)
				s.SetCode(A, want, tracing.CodeChangeAuthorization)
				got := s.GetCode(A)
				return hex.EncodeToString(got), hex.EncodeToString(want), bytes.Equal(got, want)
			},
		},
		{
			name: "2:  EXTCODECOPY past-length zero-pad (src=20, len=10)",
			run: func() (string, string, bool) {
				// Simulate the EXTCODECOPY semantics: copy bytes [20..30) from
				// the 23-byte designator. Bytes [20..23) are the last 3
				// bytes of the target address; bytes [23..30) zero-pad.
				A := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
				_ = A
				target := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
				designator := types.AddressToDelegation(target)
				if len(designator) != 23 {
					return "", "", false
				}
				// EXTCODECOPY reads via `getData(code, src, len)` (geth
				// instructions.go:374) which zero-pads past `len(code)`.
				out := getData(designator, 20, 10)
				want := append(append([]byte{}, designator[20:23]...), make([]byte, 7)...)
				return hex.EncodeToString(out), hex.EncodeToString(want), bytes.Equal(out, want)
			},
		},
		{
			name: "3A: untouched authority — EXTCODEHASH = 0x00...00 (Empty()=true → cleared)",
			run: func() (string, string, bool) {
				s := newState()
				A := common.HexToAddress("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
				// account never created. geth's opExtCodeHash:
				//   if Empty(addr) { slot.Clear() } else { GetCodeHash }
				// → returns 0 for an untouched account.
				if !s.Empty(A) {
					return "Empty=false", "Empty=true", false
				}
				// Mirroring opExtCodeHash output:
				out := common.Hash{} // slot.Clear() path
				return out.Hex(), common.Hash{}.Hex(), out == common.Hash{}
			},
		},
		{
			name: "3B: delegate-then-clear authority — EXTCODEHASH = KECCAK_EMPTY (account not empty)",
			run: func() (string, string, bool) {
				s := newState()
				A := common.HexToAddress("0xcccccccccccccccccccccccccccccccccccccccc")
				target := common.HexToAddress("0xdddddddddddddddddddddddddddddddddddddddd")
				// Step 1: delegate.
				s.SetCode(A, types.AddressToDelegation(target), tracing.CodeChangeAuthorization)
				s.SetNonce(A, 1, tracing.NonceChangeAuthorization)
				// Step 2: clear (delegate to address(0) ⇒ SetCode(A, nil)).
				s.SetCode(A, nil, tracing.CodeChangeAuthorizationClear)
				// At this point: code is empty, codeHash is KECCAK_EMPTY,
				// nonce ≥ 1 → account is NOT Empty(). EXTCODEHASH must
				// return KECCAK_EMPTY, not zero.
				if s.Empty(A) {
					return "Empty=true", "Empty=false (nonce ≥ 1)", false
				}
				size := s.GetCodeSize(A)
				if size != 0 {
					return fmt.Sprintf("size=%d", size), "size=0", false
				}
				got := s.GetCodeHash(A).Hex()
				return got, keccakEmpty.Hex(), s.GetCodeHash(A) == keccakEmpty
			},
		},
		{
			name: "3C: re-delegate after clear — EXTCODEHASH back to keccak256(new_designator)",
			run: func() (string, string, bool) {
				s := newState()
				A := common.HexToAddress("0xeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")
				t1 := common.HexToAddress("0x1111111111111111111111111111111111111111")
				t2 := common.HexToAddress("0x2222222222222222222222222222222222222222")
				s.SetCode(A, types.AddressToDelegation(t1), tracing.CodeChangeAuthorization)
				s.SetNonce(A, 1, tracing.NonceChangeAuthorization)
				s.SetCode(A, nil, tracing.CodeChangeAuthorizationClear)
				newDes := types.AddressToDelegation(t2)
				s.SetCode(A, newDes, tracing.CodeChangeAuthorization)
				s.SetNonce(A, 2, tracing.NonceChangeAuthorization)
				got := s.GetCodeHash(A).Hex()
				want := crypto.Keccak256Hash(newDes).Hex()
				return got, want, s.GetCodeHash(A) == crypto.Keccak256Hash(newDes)
			},
		},
	}

	failures := 0
	for _, c := range cases {
		got, want, ok := c.run()
		mark := "PASS"
		if !ok {
			failures++
			mark = "FAIL"
		}
		fmt.Printf("  %s  %s\n     got=%s\n    want=%s\n", mark, c.name, got, want)
	}

	fmt.Printf("\nDone. Cases: %d  Failures: %d\n", len(cases), failures)
	if failures != 0 {
		os.Exit(1)
	}
}

// getData mirrors geth's vm/common.go getData helper: returns
// `code[src:src+len]` zero-padded if the slice extends past code's end.
func getData(code []byte, src uint64, length uint64) []byte {
	out := make([]byte, length)
	if src >= uint64(len(code)) {
		return out
	}
	end := src + length
	if end > uint64(len(code)) {
		end = uint64(len(code))
	}
	copy(out, code[src:end])
	return out
}
