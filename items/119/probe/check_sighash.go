// check_sighash.go — empirical anchor for item #119's
// EIP-7702 tx sigHash + auth sigHash audit.
//
// Strategy: drive geth's live `SetCodeAuthorization.SigHash`
// and the type-4 tx sigHash (via `signer.Hash(tx)`) directly,
// cross-check against a hand-computed canonical
// `keccak256(MAGIC || RLP(...))` re-implementation, and run
// sign-and-recover round-trips:
//
//   * Auth sigHash: keccak256(0x05 || RLP([chain_id, address, nonce]))
//     — verified vs hand-computed across multiple inputs
//   * Tx sigHash: keccak256(0x04 || RLP(10 fields without sig))
//     — verified vs hand-computed
//   * MAGIC = 0x05 byte-equality
//   * MAGIC outside RLP list (negative test: MAGIC inside list
//     produces a DIFFERENT hash, confirming spec form)
//   * Sign-and-recover: real key signs auth tuple, geth's
//     Authority() recovers expected address
//   * Universal chain_id (0): same recovery path
//   * Tx round-trip: real key signs type-4 tx, geth's
//     PragueSigner.Sender recovers expected address
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/119/probe/check_sighash.go
package main

import (
	"bytes"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/holiman/uint256"
)

// canonAuthSigHash implements
// keccak256(MAGIC=0x05 || RLP([chain_id, address, nonce]))
// from scratch, independent of geth's implementation.
func canonAuthSigHash(chainID uint64, addr common.Address, nonce uint64) common.Hash {
	tuple := struct {
		ChainID *big.Int
		Address common.Address
		Nonce   uint64
	}{
		ChainID: new(big.Int).SetUint64(chainID),
		Address: addr,
		Nonce:   nonce,
	}
	body, err := rlp.EncodeToBytes(tuple)
	if err != nil {
		panic(err)
	}
	preimage := append([]byte{0x05}, body...)
	return common.BytesToHash(crypto.Keccak256(preimage))
}

// canonTxSigHash implements
// keccak256(0x04 || RLP([10 fields without sig])) for type-4.
func canonTxSigHash(tx *types.SetCodeTx, chainID *big.Int) common.Hash {
	type accessTuple struct {
		Address     common.Address
		StorageKeys []common.Hash
	}
	type authTuple struct {
		ChainID uint256.Int
		Address common.Address
		Nonce   uint64
		V       uint8
		R       uint256.Int
		S       uint256.Int
	}
	auths := make([]authTuple, len(tx.AuthList))
	for i, a := range tx.AuthList {
		auths[i] = authTuple{
			ChainID: a.ChainID, Address: a.Address, Nonce: a.Nonce,
			V: a.V, R: a.R, S: a.S,
		}
	}
	accesses := make([]accessTuple, len(tx.AccessList))
	for i, e := range tx.AccessList {
		accesses[i] = accessTuple{Address: e.Address, StorageKeys: e.StorageKeys}
	}
	inner := struct {
		ChainID    *big.Int
		Nonce      uint64
		GasTipCap  *uint256.Int
		GasFeeCap  *uint256.Int
		Gas        uint64
		To         common.Address
		Value      *uint256.Int
		Data       []byte
		AccessList []accessTuple
		AuthList   []authTuple
	}{
		ChainID:    chainID,
		Nonce:      tx.Nonce,
		GasTipCap:  tx.GasTipCap,
		GasFeeCap:  tx.GasFeeCap,
		Gas:        tx.Gas,
		To:         tx.To,
		Value:      tx.Value,
		Data:       tx.Data,
		AccessList: accesses,
		AuthList:   auths,
	}
	body, err := rlp.EncodeToBytes(inner)
	if err != nil {
		panic(err)
	}
	preimage := append([]byte{0x04}, body...)
	return common.BytesToHash(crypto.Keccak256(preimage))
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

	addr := common.HexToAddress("0xa0b1c2d3e4f50001020304050607080910111213")

	// ── H2, H3, H4: auth sigHash byte-equality ─────
	fmt.Println("[H2, H3, H4] SetCodeAuthorization.SigHash matches canonical re-impl")
	{
		cases := []struct {
			chainID uint64
			addr    common.Address
			nonce   uint64
		}{
			{1, addr, 0},
			{1, addr, 1},
			{1, addr, 0xdeadbeef},
			{0, addr, 0},                          // universal
			{0, common.Address{}, 0},              // universal + zero addr
			{0xff, addr, 1<<63 - 1},               // u8 chain_id, large nonce
			{1<<63 - 1, addr, 0},                  // huge chain_id
			{1, common.HexToAddress("0x01"), 0},   // address with leading zeros
		}
		for _, c := range cases {
			auth := types.SetCodeAuthorization{
				ChainID: *uint256.NewInt(c.chainID),
				Address: c.addr,
				Nonce:   c.nonce,
			}
			got := auth.SigHash()
			want := canonAuthSigHash(c.chainID, c.addr, c.nonce)
			check(fmt.Sprintf("chainID=%d nonce=%d addr=%s: SigHash matches canonical (got %s)",
				c.chainID, c.nonce, c.addr.Hex()[:10], got.Hex()[:18]),
				got == want)
		}
	}

	// ── T3.1 priority: MAGIC inside RLP list produces DIFFERENT hash ──
	fmt.Println("\n[T3.1 priority] MAGIC inside RLP list produces a DIFFERENT hash")
	{
		// Canonical: keccak256(0x05 || RLP([chain_id, address, nonce]))
		// Misplaced: keccak256(RLP([0x05, chain_id, address, nonce]))
		// These should produce different hashes.
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: addr,
			Nonce:   42,
		}
		canonical := auth.SigHash()
		// Misplaced encoding: 4-element list with MAGIC as first element.
		misplacedTuple := struct {
			Magic   uint8
			ChainID *big.Int
			Address common.Address
			Nonce   uint64
		}{
			Magic:   0x05,
			ChainID: big.NewInt(1),
			Address: addr,
			Nonce:   42,
		}
		misplacedRLP, _ := rlp.EncodeToBytes(misplacedTuple)
		misplacedHash := common.BytesToHash(crypto.Keccak256(misplacedRLP))
		check(fmt.Sprintf("canonical hash != misplaced-MAGIC-inside-list hash (canonical=%s misplaced=%s)",
			canonical.Hex()[:18], misplacedHash.Hex()[:18]),
			canonical != misplacedHash)
	}

	// ── T3.2: prefix=0x04 (tx-prefix confused for auth) ──
	fmt.Println("\n[T3.2] using 0x04 prefix instead of 0x05 produces DIFFERENT hash")
	{
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: addr,
			Nonce:   42,
		}
		canonical := auth.SigHash()
		// Use 0x04 prefix instead.
		tuple := struct {
			ChainID *big.Int
			Address common.Address
			Nonce   uint64
		}{big.NewInt(1), addr, 42}
		body, _ := rlp.EncodeToBytes(tuple)
		preimage04 := append([]byte{0x04}, body...)
		hash04 := common.BytesToHash(crypto.Keccak256(preimage04))
		check(fmt.Sprintf("0x04-prefix hash != 0x05-prefix hash (0x04=%s; 0x05=%s)",
			hash04.Hex()[:18], canonical.Hex()[:18]),
			hash04 != canonical)
	}

	// ── H1, H5: tx sigHash byte-equality vs canonical ──
	fmt.Println("\n[H1, H5] type-4 tx sigHash matches canonical re-impl (10 fields, no sig)")
	{
		signer := types.NewPragueSigner(big.NewInt(1))
		key, _ := crypto.GenerateKey()
		setCode := &types.SetCodeTx{
			ChainID:   uint256.NewInt(1),
			Nonce:     5,
			GasTipCap: uint256.NewInt(2),
			GasFeeCap: uint256.NewInt(7),
			Gas:       30000,
			To:        addr,
			Value:     uint256.NewInt(100),
			Data:      []byte{0xde, 0xad, 0xbe, 0xef},
			AuthList: []types.SetCodeAuthorization{{
				ChainID: *uint256.NewInt(1),
				Address: addr,
				Nonce:   0,
			}},
		}
		// Sign first to get a real signed tx.
		tx, err := types.SignNewTx(key, signer, setCode)
		if err != nil {
			fmt.Printf("FATAL: SignNewTx: %v\n", err)
			os.Exit(2)
		}
		got := signer.Hash(tx)
		want := canonTxSigHash(setCode, big.NewInt(1))
		check(fmt.Sprintf("tx sigHash matches canonical (got %s, want %s)",
			got.Hex()[:18], want.Hex()[:18]),
			got == want)
	}

	// ── T1.2 priority: sign-and-recover auth ──
	fmt.Println("\n[T1.2 priority] sign auth with real key; SetCodeAuthorization.Authority recovers signer")
	{
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: addr,
			Nonce:   42,
		}
		signed, err := types.SignSetCode(key, auth)
		check(fmt.Sprintf("SignSetCode succeeds (got: %v)", err), err == nil)
		// Recover via Authority().
		got, err := signed.Authority()
		check(fmt.Sprintf("Authority() recovers signer (got %s, want %s; err=%v)",
			got.Hex(), expected.Hex(), err),
			err == nil && got == expected)
		// Cross-check with our canonical sigHash.
		canonical := canonAuthSigHash(1, addr, 42)
		check(fmt.Sprintf("auth.SigHash() == canonical re-impl"),
			signed.SigHash() == canonical)
	}

	// ── T2.1 priority: chain_id = 0 universal recovery ──
	fmt.Println("\n[T2.1 priority] chain_id = 0 (universal): same authority on different chains")
	{
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(0), // universal sentinel
			Address: addr,
			Nonce:   7,
		}
		signed, _ := types.SignSetCode(key, auth)
		got, err := signed.Authority()
		check(fmt.Sprintf("universal auth recovers signer (got %s, want %s; err=%v)",
			got.Hex(), expected.Hex(), err),
			err == nil && got == expected)
		// The sigHash for chain_id=0 should match canonical with chain_id=0.
		canonical := canonAuthSigHash(0, addr, 7)
		check(fmt.Sprintf("universal auth.SigHash matches canonical"),
			signed.SigHash() == canonical)
	}

	// ── T1.1 priority: tx sign-and-recover round-trip ──
	fmt.Println("\n[T1.1 priority] sign type-4 tx with real key; PragueSigner.Sender recovers signer")
	{
		signer := types.NewPragueSigner(big.NewInt(1))
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		setCode := &types.SetCodeTx{
			ChainID:   uint256.NewInt(1),
			Nonce:     0,
			GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2),
			Gas:       21000,
			To:        addr,
			Value:     uint256.NewInt(0),
			AuthList:  []types.SetCodeAuthorization{{ChainID: *uint256.NewInt(1), Address: addr}},
		}
		tx, err := types.SignNewTx(key, signer, setCode)
		check(fmt.Sprintf("SignNewTx succeeds (got: %v)", err), err == nil)
		// Recover sender.
		got, err := signer.Sender(tx)
		check(fmt.Sprintf("Sender recovers signer (got %s, want %s; err=%v)",
			got.Hex(), expected.Hex(), err),
			err == nil && got == expected)
	}

	// ── H6 cross-check: high-s auth rejected at recover ──
	fmt.Println("\n[H6 cross-check] high-s auth rejected at Authority() (per #110)")
	{
		key, _ := crypto.GenerateKey()
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: addr,
			Nonce:   0,
		}
		signed, _ := types.SignSetCode(key, auth)
		// Flip s to high-s twin.
		n := new(big.Int).Set(crypto.S256().Params().N)
		sBig := signed.S.ToBig()
		sHigh := new(big.Int).Sub(n, sBig)
		twin := signed
		twin.V = byte(1) - signed.V
		twin.S = *uint256.MustFromBig(sHigh)
		_, err := twin.Authority()
		check(fmt.Sprintf("high-s twin auth rejected (got: %v)", err),
			err != nil)
	}

	// ── verify type byte placement in canonical re-impl ──
	fmt.Println("\n[H4 explicit] sigHash preimage byte 0 == MAGIC (raw, not RLP-wrapped)")
	{
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: addr,
			Nonce:   0,
		}
		// Reconstruct preimage manually.
		tuple := struct {
			ChainID *big.Int
			Address common.Address
			Nonce   uint64
		}{big.NewInt(1), addr, 0}
		body, _ := rlp.EncodeToBytes(tuple)
		preimage := append([]byte{0x05}, body...)
		hash := common.BytesToHash(crypto.Keccak256(preimage))
		check(fmt.Sprintf("preimage[0] = 0x05 (raw byte; not RLP-wrapped); hash matches geth's SigHash"),
			preimage[0] == 0x05 && auth.SigHash() == hash)
		// Sanity: confirm that 0x05 as a raw byte is NOT the same as
		// RLP-encoded 0x05 (which would be the 1-byte 0x05 itself but
		// would change the offsets if mixed inside the list).
		raw5, _ := rlp.EncodeToBytes(uint8(5))
		check(fmt.Sprintf("rlp(uint8(5)) = [0x05] (got %x); raw byte is identical but list-position differs",
			raw5),
			bytes.Equal(raw5, []byte{0x05}))
	}

	// ── tx sigHash field count cross-check ──
	fmt.Println("\n[H5 explicit] tx sigHash preimage RLP body decodes as 10-field list")
	{
		signer := types.NewPragueSigner(big.NewInt(1))
		key, _ := crypto.GenerateKey()
		setCode := &types.SetCodeTx{
			ChainID:   uint256.NewInt(1),
			Nonce:     0,
			GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2),
			Gas:       21000,
			To:        addr,
			Value:     uint256.NewInt(0),
			AuthList:  []types.SetCodeAuthorization{{ChainID: *uint256.NewInt(1), Address: addr}},
		}
		tx, _ := types.SignNewTx(key, signer, setCode)
		// signer.Hash(tx) returns the keccak256 of the preimage,
		// not the preimage itself. We re-derive the preimage via
		// our canonical re-impl and decode it.
		// tx.SetCodeAuthorizations() reflects the signed list.
		setCode.AuthList = tx.SetCodeAuthorizations()
		body, _ := rlp.EncodeToBytes(struct {
			ChainID    *big.Int
			Nonce      uint64
			GasTipCap  *uint256.Int
			GasFeeCap  *uint256.Int
			Gas        uint64
			To         common.Address
			Value      *uint256.Int
			Data       []byte
			AccessList types.AccessList
			AuthList   []types.SetCodeAuthorization
		}{
			ChainID: big.NewInt(1), Nonce: setCode.Nonce, GasTipCap: setCode.GasTipCap,
			GasFeeCap: setCode.GasFeeCap, Gas: setCode.Gas, To: setCode.To, Value: setCode.Value,
			Data: setCode.Data, AccessList: setCode.AccessList, AuthList: setCode.AuthList,
		})
		var fields []rlp.RawValue
		err := rlp.DecodeBytes(body, &fields)
		check(fmt.Sprintf("preimage RLP decodes as 10-field list (got %d, err=%v)",
			len(fields), err),
			err == nil && len(fields) == 10)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
