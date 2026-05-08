// check_tx_encoding.go — empirical anchor for item #117's
// transaction RLP canonical encoding audit.
//
// Strategy: drive geth's `Transactions.EncodeIndex` directly
// across all five tx types (legacy, 0x01..0x04). For each:
//
//   * Verify trie-leaf form: `type_byte || RLP(content)` for
//     typed; `RLP(content)` for legacy. No outer byte-string
//     wrap.
//   * Verify type-4 (SetCode) emits 13 RLP fields in spec
//     order via independent canonical re-encoding.
//   * Verify authorization tuple emits 6 fields.
//   * Verify field canonicalization:
//     - chain_id integer (leading-zero stripped)
//     - to as 20-byte string (NOT integer)
//     - y_parity integer 0 → 0x80, 1 → 0x01
//     - r/s integer (leading-zero stripped)
//   * Verify universal-chain_id (auth.chain_id == 0) per #100.
//   * Drive `DeriveSha(transactions)` for a synthetic block
//     of 5 mixed-type txs; cross-check against an independent
//     hand-computed root.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/117/probe/check_tx_encoding.go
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
	"github.com/ethereum/go-ethereum/trie"
	"github.com/holiman/uint256"
)

// canonSetCodeBytes re-implements the spec form of a type-4
// transaction's RLP body from scratch.
func canonSetCodeBytes(tx *types.SetCodeTx, v, r, s *uint256.Int) []byte {
	// Inner struct: 13 fields in spec order.
	type authTuple struct {
		ChainID uint256.Int
		Address common.Address
		Nonce   uint64
		V       uint8
		R       uint256.Int
		S       uint256.Int
	}
	type accessTuple struct {
		Address     common.Address
		StorageKeys []common.Hash
	}
	auths := make([]authTuple, len(tx.AuthList))
	for i, a := range tx.AuthList {
		auths[i] = authTuple{
			ChainID: a.ChainID,
			Address: a.Address,
			Nonce:   a.Nonce,
			V:       a.V,
			R:       a.R,
			S:       a.S,
		}
	}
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
		AuthList   []authTuple
		V          *uint256.Int
		R          *uint256.Int
		S          *uint256.Int
	}{
		ChainID:    tx.ChainID,
		Nonce:      tx.Nonce,
		GasTipCap:  tx.GasTipCap,
		GasFeeCap:  tx.GasFeeCap,
		Gas:        tx.Gas,
		To:         tx.To,
		Value:      tx.Value,
		Data:       tx.Data,
		AccessList: accesses,
		AuthList:   auths,
		V:          v,
		R:          r,
		S:          s,
	}
	body, err := rlp.EncodeToBytes(inner)
	if err != nil {
		panic(err)
	}
	return append([]byte{types.SetCodeTxType}, body...)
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

	to := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	signer := types.NewPragueSigner(big.NewInt(1))
	key, _ := crypto.GenerateKey()

	mkAuth := func(chainID uint64, addr common.Address, nonce uint64) types.SetCodeAuthorization {
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(chainID),
			Address: addr,
			Nonce:   nonce,
		}
		signed, err := types.SignSetCode(key, auth)
		if err != nil {
			panic(err)
		}
		return signed
	}

	// ── H1 + H5: trie-leaf form for typed and legacy ──
	fmt.Println("[H1, H5] Transactions.EncodeIndex emits canonical typed/legacy form")
	{
		// Build a real type-4 tx and a legacy tx; encode via
		// EncodeIndex; verify wire shape.
		setCode := &types.SetCodeTx{
			ChainID:   uint256.NewInt(1),
			Nonce:     0,
			GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2),
			Gas:       21000,
			To:        to,
			Value:     uint256.NewInt(0),
			AuthList: []types.SetCodeAuthorization{
				mkAuth(1, to, 0),
			},
		}
		tx, err := types.SignNewTx(key, signer, setCode)
		if err != nil {
			fmt.Printf("FATAL: SignNewTx: %v\n", err)
			os.Exit(2)
		}
		txs := types.Transactions{tx}
		var buf bytes.Buffer
		txs.EncodeIndex(0, &buf)
		got := buf.Bytes()
		check(fmt.Sprintf("type-4 wire: first byte = 0x04 (got 0x%02x; len=%d)", got[0], len(got)),
			len(got) > 1 && got[0] == 0x04)
		// MarshalBinary should produce identical bytes.
		mb, _ := tx.MarshalBinary()
		check("Transactions.EncodeIndex output == tx.MarshalBinary",
			bytes.Equal(got, mb))

		// Legacy.
		legacy := &types.LegacyTx{Nonce: 0, GasPrice: big.NewInt(1), Gas: 21000, To: &to}
		legSigner := types.HomesteadSigner{}
		ltx, _ := types.SignNewTx(key, legSigner, legacy)
		txs2 := types.Transactions{ltx}
		buf.Reset()
		txs2.EncodeIndex(0, &buf)
		got2 := buf.Bytes()
		check(fmt.Sprintf("legacy wire: first byte = RLP list prefix (>= 0xc0; got 0x%02x)", got2[0]),
			got2[0] >= 0xc0)
		// Confirm legacy doesn't carry a type-byte at 0.
		check("legacy first byte != any of 0x01..0x04",
			got2[0] != 0x01 && got2[0] != 0x02 && got2[0] != 0x03 && got2[0] != 0x04)
	}

	// ── H2: 13-field type-4 spec order ─────────────
	fmt.Println("\n[H2] type-4 emits 13 fields in spec order — vs canonical re-impl")
	{
		setCode := &types.SetCodeTx{
			ChainID:   uint256.NewInt(1),
			Nonce:     7,
			GasTipCap: uint256.NewInt(2),
			GasFeeCap: uint256.NewInt(5),
			Gas:       30000,
			To:        to,
			Value:     uint256.NewInt(100),
			Data:      []byte{0xde, 0xad},
			AuthList: []types.SetCodeAuthorization{
				mkAuth(1, to, 0),
				mkAuth(0, to, 1),
			},
		}
		tx, _ := types.SignNewTx(key, signer, setCode)
		// Get the post-signing auth-list (already signed) and
		// signature values.
		var buf bytes.Buffer
		types.Transactions{tx}.EncodeIndex(0, &buf)
		got := buf.Bytes()
		// Re-encode the same data canonically.
		v, r, s := tx.RawSignatureValues()
		// Sync the signed AuthList back into the SetCodeTx.
		setCode.AuthList = tx.SetCodeAuthorizations()
		want := canonSetCodeBytes(setCode,
			uint256.MustFromBig(v),
			uint256.MustFromBig(r),
			uint256.MustFromBig(s))
		check(fmt.Sprintf("type-4 with 2-auth list: %d wire bytes match canonical re-impl",
			len(got)), bytes.Equal(got, want))

		// Decode back and verify field count is 13.
		var inner []rlp.RawValue
		err := rlp.DecodeBytes(got[1:], &inner)
		check(fmt.Sprintf("type-4 RLP body decodes as a 13-field list (got %d fields, err=%v)",
			len(inner), err),
			err == nil && len(inner) == 13)
	}

	// ── H3: authorization tuple is 6 fields ─────────
	fmt.Println("\n[H3] authorization tuple is 6 fields in spec order")
	{
		auth := mkAuth(1, to, 42)
		raw, err := rlp.EncodeToBytes(&auth)
		check(fmt.Sprintf("auth-tuple encode err: %v", err), err == nil)
		var fields []rlp.RawValue
		err = rlp.DecodeBytes(raw, &fields)
		check(fmt.Sprintf("auth tuple decodes as 6-field list (got %d, err=%v)",
			len(fields), err),
			err == nil && len(fields) == 6)
	}

	// ── H4: field canonicalization ─────────────────
	fmt.Println("\n[H4] field encoding canonicalization rules")
	{
		// chain_id integer: 0x01 → wire `0x01`.
		raw, _ := rlp.EncodeToBytes(uint64(1))
		check(fmt.Sprintf("chain_id=1 RLP = [0x01] (got %x)", raw),
			bytes.Equal(raw, []byte{0x01}))
		// nonce 0 → 0x80 (RLP empty bytes).
		raw, _ = rlp.EncodeToBytes(uint64(0))
		check(fmt.Sprintf("nonce=0 RLP = [0x80] (got %x)", raw),
			bytes.Equal(raw, []byte{0x80}))
		// y_parity = 0 (uint8) → 0x80; y_parity = 1 → 0x01.
		raw, _ = rlp.EncodeToBytes(uint8(0))
		check(fmt.Sprintf("y_parity=0 RLP = [0x80] (got %x)", raw),
			bytes.Equal(raw, []byte{0x80}))
		raw, _ = rlp.EncodeToBytes(uint8(1))
		check(fmt.Sprintf("y_parity=1 RLP = [0x01] (got %x)", raw),
			bytes.Equal(raw, []byte{0x01}))
		// to as 20-byte string: address 0x00…01 → 0x94 + 19 zeros + 0x01.
		addrLow := common.HexToAddress("0x0000000000000000000000000000000000000001")
		raw, _ = rlp.EncodeToBytes(addrLow)
		want := append([]byte{0x94}, addrLow[:]...)
		check(fmt.Sprintf("to-address with leading zeros: 0x94 + 20 bytes (got %x)", raw),
			bytes.Equal(raw, want))
		// uint256 leading-zero stripping.
		raw, _ = rlp.EncodeToBytes(uint256.NewInt(0xff))
		check(fmt.Sprintf("uint256(0xff) RLP = [0x81 0xff] (got %x)", raw),
			bytes.Equal(raw, []byte{0x81, 0xff}))
		raw, _ = rlp.EncodeToBytes(uint256.NewInt(0))
		check(fmt.Sprintf("uint256(0) RLP = [0x80] (got %x)", raw),
			bytes.Equal(raw, []byte{0x80}))
	}

	// ── T2.4 (universal chain_id == 0 in auth) ─────
	fmt.Println("\n[T2.4] auth.chain_id == 0 (universal sentinel) encoded as 0x80")
	{
		auth := mkAuth(0, to, 0) // chain_id = 0
		raw, _ := rlp.EncodeToBytes(&auth)
		// First field of the 6-field list is chain_id; should be 0x80.
		// Decode to inspect.
		var fields []rlp.RawValue
		err := rlp.DecodeBytes(raw, &fields)
		check(fmt.Sprintf("auth decodes (err=%v)", err), err == nil)
		check(fmt.Sprintf("first field (chain_id) = [0x80] for chain_id=0 (got %x)", fields[0]),
			bytes.Equal(fields[0], []byte{0x80}))
	}

	// ── H5: type-1, type-2, type-3 envelopes ─────
	fmt.Println("\n[H5] type-1/2/3 envelopes also emit canonical type_byte || RLP(content)")
	{
		mkAndEncode := func(typ byte, td types.TxData) []byte {
			tx, err := types.SignNewTx(key, signer, td)
			if err != nil {
				panic(err)
			}
			var buf bytes.Buffer
			types.Transactions{tx}.EncodeIndex(0, &buf)
			return buf.Bytes()
		}
		t1 := mkAndEncode(0x01, &types.AccessListTx{
			ChainID: big.NewInt(1), Nonce: 0, GasPrice: big.NewInt(1), Gas: 21000, To: &to,
		})
		check(fmt.Sprintf("type-1 first byte = 0x01 (got 0x%02x)", t1[0]), t1[0] == 0x01)

		t2 := mkAndEncode(0x02, &types.DynamicFeeTx{
			ChainID: big.NewInt(1), Nonce: 0, GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(2),
			Gas: 21000, To: &to,
		})
		check(fmt.Sprintf("type-2 first byte = 0x02 (got 0x%02x)", t2[0]), t2[0] == 0x02)

		t3 := mkAndEncode(0x03, &types.BlobTx{
			ChainID: uint256.NewInt(1), Nonce: 0, GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2), Gas: 21000, To: to, Value: uint256.NewInt(0),
			BlobFeeCap: uint256.NewInt(1),
			BlobHashes: []common.Hash{common.BytesToHash(crypto.Keccak256([]byte{0x01}))},
		})
		check(fmt.Sprintf("type-3 first byte = 0x03 (got 0x%02x)", t3[0]), t3[0] == 0x03)

		// Verify type-1 has 11 fields, type-2 has 12, type-3 has 14.
		check11Fields := func(name string, raw []byte, expected int) {
			var fields []rlp.RawValue
			err := rlp.DecodeBytes(raw[1:], &fields)
			check(fmt.Sprintf("%s decodes as %d-field list (got %d, err=%v)",
				name, expected, len(fields), err),
				err == nil && len(fields) == expected)
		}
		check11Fields("type-1", t1, 11)
		check11Fields("type-2", t2, 12)
		check11Fields("type-3", t3, 14)
	}

	// ── T1.1: transactions root for mixed-type block ──
	fmt.Println("\n[T1.1] DeriveSha transactions root for mixed-type block")
	{
		// Build 5-tx block: legacy + type-1 + type-2 + type-3 + type-4.
		legSigner := types.HomesteadSigner{}
		legacy, _ := types.SignNewTx(key, legSigner, &types.LegacyTx{
			Nonce: 0, GasPrice: big.NewInt(1), Gas: 21000, To: &to,
		})
		t1, _ := types.SignNewTx(key, signer, &types.AccessListTx{
			ChainID: big.NewInt(1), Nonce: 1, GasPrice: big.NewInt(1), Gas: 21000, To: &to,
		})
		t2, _ := types.SignNewTx(key, signer, &types.DynamicFeeTx{
			ChainID: big.NewInt(1), Nonce: 2, GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(2),
			Gas: 21000, To: &to,
		})
		t3, _ := types.SignNewTx(key, signer, &types.BlobTx{
			ChainID: uint256.NewInt(1), Nonce: 3, GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2), Gas: 21000, To: to, Value: uint256.NewInt(0),
			BlobFeeCap: uint256.NewInt(1),
			BlobHashes: []common.Hash{common.BytesToHash(crypto.Keccak256([]byte{0x01}))},
		})
		t4, _ := types.SignNewTx(key, signer, &types.SetCodeTx{
			ChainID: uint256.NewInt(1), Nonce: 4, GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2), Gas: 21000, To: to, Value: uint256.NewInt(0),
			AuthList: []types.SetCodeAuthorization{mkAuth(1, to, 0)},
		})
		txs := types.Transactions{legacy, t1, t2, t3, t4}
		hasher := trie.NewStackTrie(nil)
		root := types.DeriveSha(txs, hasher)

		// Cross-check via independent stack trie populated with
		// MarshalBinary outputs.
		hasher2 := trie.NewStackTrie(nil)
		var indexBuf []byte
		insertAt := func(idx int) {
			indexBuf = rlp.AppendUint64(indexBuf[:0], uint64(idx))
			raw, _ := txs[idx].MarshalBinary()
			hasher2.Update(indexBuf, raw)
		}
		// Match DeriveSha insertion order: 1..0x7f, then 0, then 0x80..
		for i := 1; i < len(txs) && i <= 0x7f; i++ {
			insertAt(i)
		}
		if len(txs) > 0 {
			insertAt(0)
		}
		root2 := hasher2.Hash()
		check(fmt.Sprintf("transactionsRoot via DeriveSha = %s; via MarshalBinary = %s; equal",
			root.Hex(), root2.Hex()),
			root == root2)
	}

	// ── round-trip: type-4 tx encodes and decodes ──
	fmt.Println("\n[round-trip] type-4 tx encoded via EncodeIndex round-trips through UnmarshalBinary")
	{
		setCode := &types.SetCodeTx{
			ChainID: uint256.NewInt(1), Nonce: 0, GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2), Gas: 21000, To: to, Value: uint256.NewInt(0),
			AuthList: []types.SetCodeAuthorization{mkAuth(1, to, 0), mkAuth(0, to, 1)},
		}
		tx, _ := types.SignNewTx(key, signer, setCode)
		var buf bytes.Buffer
		types.Transactions{tx}.EncodeIndex(0, &buf)
		raw := buf.Bytes()
		var dec types.Transaction
		err := dec.UnmarshalBinary(raw)
		check(fmt.Sprintf("decode succeeds (got: %v)", err), err == nil)
		check(fmt.Sprintf("decoded type = 0x04 (got 0x%02x)", dec.Type()),
			dec.Type() == 0x04)
		check(fmt.Sprintf("decoded auth list len = 2 (got %d)",
			len(dec.SetCodeAuthorizations())),
			len(dec.SetCodeAuthorizations()) == 2)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
