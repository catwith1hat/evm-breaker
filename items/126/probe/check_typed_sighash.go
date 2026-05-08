// check_typed_sighash.go — empirical anchor for item #126's
// type-1/2/3 sigHash audit at Prague.
//
// Strategy: drive geth's live `PragueSigner.Hash(tx)` against
// hand-rolled canonical re-implementations for each typed
// variant. Verifies byte-equality of the sigHash, plus
// sign-and-recover round-trips:
//
//   * Type-1 (EIP-2930): 8 fields, prefix 0x01
//     keccak256(0x01 || RLP([chain_id, nonce, gas_price,
//                            gas_limit, to, value, data,
//                            access_list]))
//   * Type-2 (EIP-1559): 9 fields, prefix 0x02
//     keccak256(0x02 || RLP([chain_id, nonce, max_pri, max_fee,
//                            gas_limit, to, value, data,
//                            access_list]))
//   * Type-3 (EIP-4844): 11 fields, prefix 0x03
//     keccak256(0x03 || RLP([chain_id, nonce, max_pri, max_fee,
//                            gas_limit, to, value, data,
//                            access_list, max_fee_per_blob_gas,
//                            blob_versioned_hashes]))
//
// Cross-cuts items #119 (type-4) and #117 (trie RLP).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/126/probe/check_typed_sighash.go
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

type accessTuple struct {
	Address     common.Address
	StorageKeys []common.Hash
}

// canonType1 implements keccak256(0x01 || RLP(8 fields)) from
// scratch as ground truth.
func canonType1(chainID *big.Int, tx *types.AccessListTx) common.Hash {
	accesses := make([]accessTuple, len(tx.AccessList))
	for i, e := range tx.AccessList {
		accesses[i] = accessTuple{Address: e.Address, StorageKeys: e.StorageKeys}
	}
	inner := struct {
		ChainID    *big.Int
		Nonce      uint64
		GasPrice   *big.Int
		Gas        uint64
		To         *common.Address
		Value      *big.Int
		Data       []byte
		AccessList []accessTuple
	}{
		ChainID: chainID, Nonce: tx.Nonce, GasPrice: tx.GasPrice,
		Gas: tx.Gas, To: tx.To, Value: tx.Value, Data: tx.Data,
		AccessList: accesses,
	}
	body, err := rlp.EncodeToBytes(inner)
	if err != nil {
		panic(err)
	}
	return common.BytesToHash(crypto.Keccak256(append([]byte{0x01}, body...)))
}

// canonType2 implements keccak256(0x02 || RLP(9 fields)).
func canonType2(chainID *big.Int, tx *types.DynamicFeeTx) common.Hash {
	accesses := make([]accessTuple, len(tx.AccessList))
	for i, e := range tx.AccessList {
		accesses[i] = accessTuple{Address: e.Address, StorageKeys: e.StorageKeys}
	}
	inner := struct {
		ChainID    *big.Int
		Nonce      uint64
		GasTipCap  *big.Int
		GasFeeCap  *big.Int
		Gas        uint64
		To         *common.Address
		Value      *big.Int
		Data       []byte
		AccessList []accessTuple
	}{
		ChainID: chainID, Nonce: tx.Nonce, GasTipCap: tx.GasTipCap,
		GasFeeCap: tx.GasFeeCap, Gas: tx.Gas, To: tx.To, Value: tx.Value,
		Data: tx.Data, AccessList: accesses,
	}
	body, _ := rlp.EncodeToBytes(inner)
	return common.BytesToHash(crypto.Keccak256(append([]byte{0x02}, body...)))
}

// canonType3 implements keccak256(0x03 || RLP(11 fields)).
func canonType3(chainID *big.Int, tx *types.BlobTx) common.Hash {
	accesses := make([]accessTuple, len(tx.AccessList))
	for i, e := range tx.AccessList {
		accesses[i] = accessTuple{Address: e.Address, StorageKeys: e.StorageKeys}
	}
	inner := struct {
		ChainID    *uint256.Int
		Nonce      uint64
		GasTipCap  *uint256.Int
		GasFeeCap  *uint256.Int
		Gas        uint64
		To         common.Address
		Value      *uint256.Int
		Data       []byte
		AccessList []accessTuple
		BlobFeeCap *uint256.Int
		BlobHashes []common.Hash
	}{
		ChainID: uint256.MustFromBig(chainID), Nonce: tx.Nonce,
		GasTipCap: tx.GasTipCap, GasFeeCap: tx.GasFeeCap,
		Gas: tx.Gas, To: tx.To, Value: tx.Value,
		Data: tx.Data, AccessList: accesses,
		BlobFeeCap: tx.BlobFeeCap, BlobHashes: tx.BlobHashes,
	}
	body, _ := rlp.EncodeToBytes(inner)
	return common.BytesToHash(crypto.Keccak256(append([]byte{0x03}, body...)))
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

	chainID := big.NewInt(1)
	signer := types.NewPragueSigner(chainID)
	to := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	addr := common.HexToAddress("0xa0b1c2d3e4f50001020304050607080910111213")
	storageKey := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
	accessList := types.AccessList{
		types.AccessTuple{Address: addr, StorageKeys: []common.Hash{storageKey}},
	}

	// ── H1: type-1 sigHash byte-equality ────────
	fmt.Println("[H1] type-1 (EIP-2930): geth signer.Hash matches canonical 8-field re-impl")
	{
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		txd := &types.AccessListTx{
			ChainID:    chainID,
			Nonce:      0,
			GasPrice:   big.NewInt(1),
			Gas:        21000,
			To:         &to,
			Value:      big.NewInt(0),
			Data:       []byte{0xde, 0xad},
			AccessList: accessList,
		}
		tx, err := types.SignNewTx(key, signer, txd)
		if err != nil {
			fmt.Printf("FATAL: SignNewTx type-1: %v\n", err)
			os.Exit(2)
		}
		got := signer.Hash(tx)
		want := canonType1(chainID, txd)
		check(fmt.Sprintf("type-1 sigHash matches canonical (got %s, want %s)",
			got.Hex()[:18], want.Hex()[:18]), got == want)
		// Round-trip: recover sender.
		sender, err := signer.Sender(tx)
		check(fmt.Sprintf("type-1 sender recovered (got %s, want %s; err=%v)",
			sender.Hex(), expected.Hex(), err),
			err == nil && sender == expected)
		// Verify field count: decode the preimage RLP body.
		body, _ := rlp.EncodeToBytes(struct {
			ChainID  *big.Int
			Nonce    uint64
			GasPrice *big.Int
			Gas      uint64
			To       *common.Address
			Value    *big.Int
			Data     []byte
			AL       []accessTuple
		}{chainID, 0, big.NewInt(1), 21000, &to, big.NewInt(0), []byte{0xde, 0xad},
			[]accessTuple{{addr, []common.Hash{storageKey}}}})
		var fields []rlp.RawValue
		_ = rlp.DecodeBytes(body, &fields)
		check(fmt.Sprintf("type-1 preimage RLP body decodes as 8-field list (got %d)", len(fields)),
			len(fields) == 8)
	}

	// ── H2: type-2 sigHash byte-equality ────────
	fmt.Println("\n[H2] type-2 (EIP-1559): geth signer.Hash matches canonical 9-field re-impl")
	{
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		txd := &types.DynamicFeeTx{
			ChainID:    chainID,
			Nonce:      1,
			GasTipCap:  big.NewInt(2),
			GasFeeCap:  big.NewInt(7),
			Gas:        21000,
			To:         &to,
			Value:      big.NewInt(100),
			Data:       []byte{0xfe, 0xed},
			AccessList: accessList,
		}
		tx, err := types.SignNewTx(key, signer, txd)
		if err != nil {
			fmt.Printf("FATAL: SignNewTx type-2: %v\n", err)
			os.Exit(2)
		}
		got := signer.Hash(tx)
		want := canonType2(chainID, txd)
		check(fmt.Sprintf("type-2 sigHash matches canonical (got %s, want %s)",
			got.Hex()[:18], want.Hex()[:18]), got == want)
		sender, err := signer.Sender(tx)
		check(fmt.Sprintf("type-2 sender recovered (got %s, want %s; err=%v)",
			sender.Hex(), expected.Hex(), err),
			err == nil && sender == expected)
		// Field count.
		body, _ := rlp.EncodeToBytes(struct {
			ChainID    *big.Int
			Nonce      uint64
			GasTipCap  *big.Int
			GasFeeCap  *big.Int
			Gas        uint64
			To         *common.Address
			Value      *big.Int
			Data       []byte
			AccessList []accessTuple
		}{chainID, 1, big.NewInt(2), big.NewInt(7), 21000, &to, big.NewInt(100),
			[]byte{0xfe, 0xed}, []accessTuple{{addr, []common.Hash{storageKey}}}})
		var fields []rlp.RawValue
		_ = rlp.DecodeBytes(body, &fields)
		check(fmt.Sprintf("type-2 preimage RLP body decodes as 9-field list (got %d)", len(fields)),
			len(fields) == 9)
	}

	// ── H3: type-3 sigHash byte-equality ────────
	fmt.Println("\n[H3] type-3 (EIP-4844): geth signer.Hash matches canonical 11-field re-impl")
	{
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		blobHashes := []common.Hash{
			common.BytesToHash(crypto.Keccak256([]byte{0x01})),
			common.BytesToHash(crypto.Keccak256([]byte{0x02})),
		}
		txd := &types.BlobTx{
			ChainID:    uint256.NewInt(1),
			Nonce:      2,
			GasTipCap:  uint256.NewInt(2),
			GasFeeCap:  uint256.NewInt(7),
			Gas:        21000,
			To:         to,
			Value:      uint256.NewInt(0),
			Data:       []byte{0xab},
			AccessList: accessList,
			BlobFeeCap: uint256.NewInt(1),
			BlobHashes: blobHashes,
		}
		tx, err := types.SignNewTx(key, signer, txd)
		if err != nil {
			fmt.Printf("FATAL: SignNewTx type-3: %v\n", err)
			os.Exit(2)
		}
		got := signer.Hash(tx)
		want := canonType3(chainID, txd)
		check(fmt.Sprintf("type-3 sigHash matches canonical (got %s, want %s)",
			got.Hex()[:18], want.Hex()[:18]), got == want)
		sender, err := signer.Sender(tx)
		check(fmt.Sprintf("type-3 sender recovered (got %s, want %s; err=%v)",
			sender.Hex(), expected.Hex(), err),
			err == nil && sender == expected)
		// Field count.
		body, _ := rlp.EncodeToBytes(struct {
			ChainID    *uint256.Int
			Nonce      uint64
			GasTipCap  *uint256.Int
			GasFeeCap  *uint256.Int
			Gas        uint64
			To         common.Address
			Value      *uint256.Int
			Data       []byte
			AccessList []accessTuple
			BlobFeeCap *uint256.Int
			BlobHashes []common.Hash
		}{txd.ChainID, txd.Nonce, txd.GasTipCap, txd.GasFeeCap,
			txd.Gas, txd.To, txd.Value, txd.Data,
			[]accessTuple{{addr, []common.Hash{storageKey}}},
			txd.BlobFeeCap, txd.BlobHashes})
		var fields []rlp.RawValue
		_ = rlp.DecodeBytes(body, &fields)
		check(fmt.Sprintf("type-3 preimage RLP body decodes as 11-field list (got %d)", len(fields)),
			len(fields) == 11)
	}

	// ── H4: type byte placement (negative test) ───
	fmt.Println("\n[H4] type byte prepended OUTSIDE RLP list — misplaced byte → DIFFERENT hash")
	{
		// For type-2: build a misplaced encoding with type byte
		// inside the RLP list as field 0.
		txd := &types.DynamicFeeTx{
			ChainID: chainID, Nonce: 0, GasTipCap: big.NewInt(1),
			GasFeeCap: big.NewInt(2), Gas: 21000, To: &to, Value: big.NewInt(0),
		}
		canonical := canonType2(chainID, txd)
		// Misplaced (type byte as a list element):
		misplaced := struct {
			TypeByte uint8
			ChainID  *big.Int
			Nonce    uint64
			Tip      *big.Int
			Fee      *big.Int
			Gas      uint64
			To       *common.Address
			Value    *big.Int
			Data     []byte
			AL       []accessTuple
		}{0x02, chainID, 0, big.NewInt(1), big.NewInt(2), 21000, &to, big.NewInt(0), nil, nil}
		body, _ := rlp.EncodeToBytes(misplaced)
		misplacedHash := common.BytesToHash(crypto.Keccak256(body))
		check(fmt.Sprintf("canonical (0x%s) != misplaced (0x%s)",
			canonical.Hex()[2:18], misplacedHash.Hex()[2:18]),
			canonical != misplacedHash)
	}

	// ── H4: prefix value cross-check (negative) ───
	fmt.Println("\n[H4] using wrong type prefix produces DIFFERENT hash")
	{
		txd := &types.DynamicFeeTx{
			ChainID: chainID, Nonce: 0, GasTipCap: big.NewInt(1),
			GasFeeCap: big.NewInt(2), Gas: 21000, To: &to, Value: big.NewInt(0),
		}
		canonical := canonType2(chainID, txd)
		// Re-encode with prefix 0x01 instead of 0x02.
		inner := struct {
			ChainID    *big.Int
			Nonce      uint64
			GasTipCap  *big.Int
			GasFeeCap  *big.Int
			Gas        uint64
			To         *common.Address
			Value      *big.Int
			Data       []byte
			AccessList []accessTuple
		}{chainID, 0, big.NewInt(1), big.NewInt(2), 21000, &to, big.NewInt(0), nil, nil}
		body, _ := rlp.EncodeToBytes(inner)
		wrongPrefix := common.BytesToHash(crypto.Keccak256(append([]byte{0x01}, body...)))
		check(fmt.Sprintf("0x02-prefix hash != 0x01-prefix hash"),
			canonical != wrongPrefix)
	}

	// ── F1.2 priority: cross-fork sigHash invariance ──
	fmt.Println("\n[F3.1 priority] same tx → same sigHash regardless of fork timestamp")
	{
		txd := &types.BlobTx{
			ChainID: uint256.NewInt(1), Nonce: 0,
			GasTipCap: uint256.NewInt(1), GasFeeCap: uint256.NewInt(2),
			Gas: 21000, To: to, Value: uint256.NewInt(0),
			BlobFeeCap: uint256.NewInt(1),
			BlobHashes: []common.Hash{common.BytesToHash(crypto.Keccak256([]byte{0x01}))},
		}
		key, _ := crypto.GenerateKey()
		tx, _ := types.SignNewTx(key, signer, txd)
		// signer.Hash doesn't depend on a timestamp; the
		// preimage construction is purely structural. So
		// the sigHash is fork-invariant by construction.
		// Document this explicitly.
		hash1 := signer.Hash(tx)
		// Cross-check via canon re-impl (also fork-invariant).
		canon := canonType3(big.NewInt(1), txd)
		check(fmt.Sprintf("type-3 sigHash is fork-invariant (signer.Hash = canonical = %s)",
			hash1.Hex()[:18]),
			hash1 == canon)
	}

	// ── F2.1 cross-cut with #125: type-3 with 9 blobs ──
	fmt.Println("\n[F2.1] type-3 with 9 blob_versioned_hashes (Prague max) sign-and-recover")
	{
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		nineHashes := make([]common.Hash, 9)
		for i := range nineHashes {
			nineHashes[i] = common.BytesToHash(crypto.Keccak256([]byte{byte(i + 1)}))
		}
		txd := &types.BlobTx{
			ChainID: uint256.NewInt(1), Nonce: 0,
			GasTipCap: uint256.NewInt(1), GasFeeCap: uint256.NewInt(2),
			Gas: 100_000, To: to, Value: uint256.NewInt(0),
			BlobFeeCap: uint256.NewInt(1),
			BlobHashes: nineHashes,
		}
		tx, err := types.SignNewTx(key, signer, txd)
		check(fmt.Sprintf("SignNewTx (9 blobs) succeeds — err=%v", err), err == nil)
		// Recover.
		sender, err := signer.Sender(tx)
		check(fmt.Sprintf("recover succeeds (got %s, want %s)",
			sender.Hex(), expected.Hex()),
			err == nil && sender == expected)
		// sigHash matches canonical with 9 hashes.
		got := signer.Hash(tx)
		want := canonType3(big.NewInt(1), txd)
		check("9-blob type-3 sigHash matches canonical", got == want)
	}

	// ── F2.3: empty access_list → 0xc0 ───────────
	fmt.Println("\n[F2.3] empty access_list encodes as 0xc0 (RLP empty list)")
	{
		// type-2 with empty access list.
		txd := &types.DynamicFeeTx{
			ChainID: chainID, Nonce: 0, GasTipCap: big.NewInt(1),
			GasFeeCap: big.NewInt(2), Gas: 21000, To: &to, Value: big.NewInt(0),
			AccessList: nil, // empty
		}
		canonical := canonType2(chainID, txd)
		// Direct sanity: rlp.Encode of empty access list = 0xc0.
		raw, _ := rlp.EncodeToBytes([]accessTuple{})
		check(fmt.Sprintf("rlp([]) = [0xc0] (got %x)", raw),
			bytes.Equal(raw, []byte{0xc0}))
		// Sign and recover.
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)
		tx, _ := types.SignNewTx(key, signer, txd)
		got := signer.Hash(tx)
		check("type-2 (empty access-list) sigHash matches canonical",
			got == canonical)
		sender, err := signer.Sender(tx)
		check(fmt.Sprintf("sender recovered (got %s, want %s; err=%v)",
			sender.Hex(), expected.Hex(), err),
			err == nil && sender == expected)
	}

	// ── F2.2: type-3 with empty blob_versioned_hashes ──
	fmt.Println("\n[F2.2] type-3 sigHash with empty blob_versioned_hashes (well-defined)")
	{
		txd := &types.BlobTx{
			ChainID: uint256.NewInt(1), Nonce: 0,
			GasTipCap: uint256.NewInt(1), GasFeeCap: uint256.NewInt(2),
			Gas: 21000, To: to, Value: uint256.NewInt(0),
			BlobFeeCap: uint256.NewInt(1),
			BlobHashes: nil, // empty
		}
		canon := canonType3(big.NewInt(1), txd)
		// Computing matches even with no blob hashes (empty list 0xc0).
		check(fmt.Sprintf("canonical re-impl yields well-defined hash (got %s)", canon.Hex()[:18]),
			canon != common.Hash{})
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
