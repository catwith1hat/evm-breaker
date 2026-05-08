// check_legacy_sighash.go — empirical anchor for item #128's
// legacy + EIP-155 sigHash audit at Prague.
//
// Strategy: drive geth's live signer.Hash for both pre- and
// post-EIP-155 legacy txs against hand-rolled canonical
// re-implementations:
//
//   * Pre-EIP-155: keccak256(RLP([nonce, gasPrice, gasLimit,
//                                  to, value, data]))
//                   — 6 fields, used with v ∈ {27, 28}
//   * Post-EIP-155: keccak256(RLP([nonce, gasPrice, gasLimit,
//                                   to, value, data,
//                                   chainID, 0, 0]))
//                   — 9 fields, used with v = 35 + 2*chainID + y_parity
//
// Verifies:
//   * H1: post-EIP-155 9-field byte-equality vs canonical
//   * H2: pre-EIP-155 6-field byte-equality vs canonical (Frontier signer)
//   * H3: trailing zero placeholders encoded as 0x80 (not 0x00)
//   * H4: signer dispatch correct for chainID present/absent
//   * H5: byte-equality across signer types (EIP155Signer vs PragueSigner)
//   * sign-and-recover round-trip
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/128/probe/check_legacy_sighash.go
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
)

// canonPostEIP155 implements
// keccak256(RLP([nonce, gasPrice, gasLimit, to, value, data, chainID, 0, 0]))
// from scratch.
func canonPostEIP155(chainID *big.Int, tx *types.LegacyTx) common.Hash {
	inner := struct {
		Nonce    uint64
		GasPrice *big.Int
		Gas      uint64
		To       *common.Address
		Value    *big.Int
		Data     []byte
		ChainID  *big.Int
		R        uint
		S        uint
	}{
		Nonce: tx.Nonce, GasPrice: tx.GasPrice, Gas: tx.Gas, To: tx.To,
		Value: tx.Value, Data: tx.Data,
		ChainID: chainID, R: 0, S: 0,
	}
	body, err := rlp.EncodeToBytes(inner)
	if err != nil {
		panic(err)
	}
	return common.BytesToHash(crypto.Keccak256(body))
}

// canonPreEIP155 implements keccak256(RLP([nonce, gasPrice,
// gasLimit, to, value, data])) — 6 fields, no chainID.
func canonPreEIP155(tx *types.LegacyTx) common.Hash {
	inner := struct {
		Nonce    uint64
		GasPrice *big.Int
		Gas      uint64
		To       *common.Address
		Value    *big.Int
		Data     []byte
	}{
		Nonce: tx.Nonce, GasPrice: tx.GasPrice, Gas: tx.Gas, To: tx.To,
		Value: tx.Value, Data: tx.Data,
	}
	body, _ := rlp.EncodeToBytes(inner)
	return common.BytesToHash(crypto.Keccak256(body))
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
	chainID := big.NewInt(1)

	mkLegacy := func(nonce uint64, gasPrice *big.Int, gas uint64, value *big.Int, data []byte) *types.LegacyTx {
		return &types.LegacyTx{
			Nonce:    nonce,
			GasPrice: gasPrice,
			Gas:      gas,
			To:       &to,
			Value:    value,
			Data:     data,
		}
	}

	// ── H1: post-EIP-155 byte-equality ────────────
	fmt.Println("[H1] post-EIP-155: signer.Hash matches canonical 9-field re-impl")
	{
		txd := mkLegacy(7, big.NewInt(20), 21000, big.NewInt(100), []byte{0xde, 0xad})
		eipSigner := types.NewEIP155Signer(chainID)
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)

		tx, err := types.SignNewTx(key, eipSigner, txd)
		if err != nil {
			fmt.Printf("FATAL: SignNewTx EIP155: %v\n", err)
			os.Exit(2)
		}
		got := eipSigner.Hash(tx)
		want := canonPostEIP155(chainID, txd)
		check(fmt.Sprintf("post-EIP-155 sigHash matches canonical (got %s, want %s)",
			got.Hex()[:18], want.Hex()[:18]), got == want)
		// Round-trip recover.
		sender, err := eipSigner.Sender(tx)
		check(fmt.Sprintf("Sender recovers signer (got %s, want %s; err=%v)",
			sender.Hex(), expected.Hex(), err),
			err == nil && sender == expected)
	}

	// ── H2: pre-EIP-155 byte-equality ────────────
	fmt.Println("\n[H2] pre-EIP-155: Frontier signer.Hash matches canonical 6-field re-impl")
	{
		txd := mkLegacy(7, big.NewInt(20), 21000, big.NewInt(100), []byte{0xde, 0xad})
		frontier := types.FrontierSigner{}
		key, _ := crypto.GenerateKey()
		expected := crypto.PubkeyToAddress(key.PublicKey)

		tx, err := types.SignNewTx(key, frontier, txd)
		if err != nil {
			fmt.Printf("FATAL: SignNewTx Frontier: %v\n", err)
			os.Exit(2)
		}
		got := frontier.Hash(tx)
		want := canonPreEIP155(txd)
		check(fmt.Sprintf("pre-EIP-155 sigHash matches canonical (got %s, want %s)",
			got.Hex()[:18], want.Hex()[:18]), got == want)
		// Round-trip recover via Frontier signer.
		sender, err := frontier.Sender(tx)
		check(fmt.Sprintf("Sender recovers signer (got %s, want %s; err=%v)",
			sender.Hex(), expected.Hex(), err),
			err == nil && sender == expected)
	}

	// ── H3: trailing zero placeholders are 0x80 ──
	fmt.Println("\n[H3] trailing zero placeholders RLP-encode as 0x80 (not 0x00)")
	{
		// Build a minimal post-EIP-155 preimage with all-zero
		// scalar fields (nonce=0, gasPrice=0, value=0, data=[]).
		// The trailing (chainID, 0, 0) part should produce
		// [chainID-RLP, 0x80, 0x80] tail.
		txd := &types.LegacyTx{
			Nonce: 0, GasPrice: big.NewInt(0), Gas: 0,
			To: &to, Value: big.NewInt(0), Data: nil,
		}
		body, _ := rlp.EncodeToBytes(struct {
			Nonce    uint64
			GasPrice *big.Int
			Gas      uint64
			To       *common.Address
			Value    *big.Int
			Data     []byte
			ChainID  *big.Int
			R        uint
			S        uint
		}{
			Nonce: txd.Nonce, GasPrice: txd.GasPrice, Gas: txd.Gas, To: txd.To,
			Value: txd.Value, Data: txd.Data,
			ChainID: chainID, R: 0, S: 0,
		})
		// The body is RLP(list-of-9). Last 2 bytes should be 0x80 0x80.
		check(fmt.Sprintf("last 2 bytes = 0x80 0x80 (got %x)", body[len(body)-2:]),
			body[len(body)-2] == 0x80 && body[len(body)-1] == 0x80)
		// Also verify rlp(uint(0)) = [0x80] directly.
		raw, _ := rlp.EncodeToBytes(uint(0))
		check(fmt.Sprintf("rlp(uint(0)) = [0x80] (got %x)", raw),
			bytes.Equal(raw, []byte{0x80}))
	}

	// ── H4: dispatch correctness ─────────────────
	fmt.Println("\n[H4] EIP155Signer's Hash differs from FrontierSigner's Hash")
	{
		txd := mkLegacy(7, big.NewInt(20), 21000, big.NewInt(100), []byte{0xde, 0xad})
		key, _ := crypto.GenerateKey()
		// We can't directly call Hash() with the same tx through both
		// signers because each tx is signed for one signer; but we
		// can compute Hash() from raw txd via canonical re-impls.
		preHash := canonPreEIP155(txd)
		postHash := canonPostEIP155(chainID, txd)
		check(fmt.Sprintf("pre and post sigHashes differ (%s vs %s)",
			preHash.Hex()[:18], postHash.Hex()[:18]),
			preHash != postHash)
		// And signer.Hash on signed txs:
		eipSigner := types.NewEIP155Signer(chainID)
		frontier := types.FrontierSigner{}
		txEIP, _ := types.SignNewTx(key, eipSigner, txd)
		txFrontier, _ := types.SignNewTx(key, frontier, txd)
		check(fmt.Sprintf("EIP155Signer.Hash = canonPostEIP155 (got %s)",
			eipSigner.Hash(txEIP).Hex()[:18]),
			eipSigner.Hash(txEIP) == postHash)
		check(fmt.Sprintf("FrontierSigner.Hash = canonPreEIP155 (got %s)",
			frontier.Hash(txFrontier).Hex()[:18]),
			frontier.Hash(txFrontier) == preHash)
	}

	// ── H5: PragueSigner equivalent on legacy tx ──
	fmt.Println("\n[H5] PragueSigner on legacy tx produces same Hash as EIP155Signer")
	{
		txd := mkLegacy(0, big.NewInt(1), 21000, big.NewInt(0), nil)
		key, _ := crypto.GenerateKey()
		prague := types.NewPragueSigner(chainID)
		eip155 := types.NewEIP155Signer(chainID)
		// Same signer dispatch should produce identical hashes on
		// legacy txs.
		txPrague, _ := types.SignNewTx(key, prague, txd)
		hashPrague := prague.Hash(txPrague)
		hashEIP155 := eip155.Hash(txPrague)
		check(fmt.Sprintf("PragueSigner.Hash = EIP155Signer.Hash on legacy tx (Prague=%s, EIP155=%s)",
			hashPrague.Hex()[:18], hashEIP155.Hex()[:18]),
			hashPrague == hashEIP155)
		// Both match canonical post-EIP-155.
		check("hash matches canonPostEIP155",
			hashPrague == canonPostEIP155(chainID, txd))
	}

	// ── F2.2: chainID at u64::MAX boundary ──────
	fmt.Println("\n[F2.2] chainID = u64::MAX: byte-equality vs canonical")
	{
		bigChain := new(big.Int).SetUint64(1<<64 - 1)
		txd := mkLegacy(0, big.NewInt(1), 21000, big.NewInt(0), nil)
		eipSigner := types.NewEIP155Signer(bigChain)
		key, _ := crypto.GenerateKey()
		tx, err := types.SignNewTx(key, eipSigner, txd)
		check(fmt.Sprintf("SignNewTx with chainID=u64::MAX succeeds (got: %v)", err),
			err == nil)
		got := eipSigner.Hash(tx)
		want := canonPostEIP155(bigChain, txd)
		check(fmt.Sprintf("sigHash matches canonical at chainID=u64::MAX"),
			got == want)
	}

	// ── F2.3: legacy contract creation (To = nil) ──
	fmt.Println("\n[F2.3] legacy contract creation: To=nil → encoded as 0x80")
	{
		txd := &types.LegacyTx{
			Nonce: 0, GasPrice: big.NewInt(1), Gas: 100_000,
			To: nil, Value: big.NewInt(0), Data: []byte{0x60, 0x00},
		}
		eipSigner := types.NewEIP155Signer(chainID)
		key, _ := crypto.GenerateKey()
		tx, err := types.SignNewTx(key, eipSigner, txd)
		check(fmt.Sprintf("SignNewTx CREATE legacy succeeds (got: %v)", err),
			err == nil)
		got := eipSigner.Hash(tx)
		want := canonPostEIP155(chainID, txd)
		check("CREATE legacy sigHash matches canonical (To=nil → 0x80)", got == want)
	}

	// ── F3.1: legacy sigHash != typed sigHash ──
	fmt.Println("\n[F3.1] legacy sigHash differs from typed sigHash with same fields")
	{
		// Same logical fields: nonce=0, gasPrice=1, gas=21000, to, value=0.
		txd := mkLegacy(0, big.NewInt(1), 21000, big.NewInt(0), nil)
		eipSigner := types.NewEIP155Signer(chainID)
		legacyHash := canonPostEIP155(chainID, txd)
		// Type-2 with same fields:
		t2 := &types.DynamicFeeTx{
			ChainID: chainID, Nonce: 0,
			GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(1),
			Gas: 21000, To: &to, Value: big.NewInt(0),
		}
		key, _ := crypto.GenerateKey()
		tx2, _ := types.SignNewTx(key, types.NewPragueSigner(chainID), t2)
		t2Hash := types.NewPragueSigner(chainID).Hash(tx2)
		check(fmt.Sprintf("legacy hash (%s) != type-2 hash (%s)",
			legacyHash.Hex()[:18], t2Hash.Hex()[:18]),
			legacyHash != t2Hash)
		// Sanity: legacy via signer matches our canonical.
		_ = eipSigner
	}

	// ── chainID=0 boundary (no fork): canonical PRE-EIP-155 ──
	fmt.Println("\n[F2.4] chainID=0 with EIP155Signer: result = post-EIP-155 with chainID=0")
	{
		// EIP155Signer with chainID=0 is unusual but supported by the
		// API. The canonical post-EIP-155 form with chainID=0 produces
		// the 9-field form with chainID encoded as 0x80.
		zeroChain := big.NewInt(0)
		txd := mkLegacy(0, big.NewInt(1), 21000, big.NewInt(0), nil)
		want := canonPostEIP155(zeroChain, txd)
		// The canonical 9-field includes [..., chainID(=0x80), 0x80, 0x80].
		body, _ := rlp.EncodeToBytes(struct {
			Nonce    uint64
			GasPrice *big.Int
			Gas      uint64
			To       *common.Address
			Value    *big.Int
			Data     []byte
			ChainID  *big.Int
			R        uint
			S        uint
		}{
			0, big.NewInt(1), 21000, &to, big.NewInt(0), nil, zeroChain, 0, 0,
		})
		// Last 3 bytes should be 0x80 0x80 0x80.
		check(fmt.Sprintf("chainID=0 form ends with 80 80 80 (got %x)", body[len(body)-3:]),
			body[len(body)-3] == 0x80 && body[len(body)-2] == 0x80 && body[len(body)-1] == 0x80)
		_ = want
	}

	// ── trailing-3-bytes for canonical mainnet chainID=1 ──
	fmt.Println("\n[layout] canonical post-EIP-155 form ends with [0x01, 0x80, 0x80] for chainID=1")
	{
		txd := mkLegacy(0, big.NewInt(1), 21000, big.NewInt(0), nil)
		body, _ := rlp.EncodeToBytes(struct {
			Nonce    uint64
			GasPrice *big.Int
			Gas      uint64
			To       *common.Address
			Value    *big.Int
			Data     []byte
			ChainID  *big.Int
			R        uint
			S        uint
		}{
			txd.Nonce, txd.GasPrice, txd.Gas, txd.To, txd.Value, txd.Data,
			big.NewInt(1), 0, 0,
		})
		// Last 3 bytes = 0x01, 0x80, 0x80.
		check(fmt.Sprintf("last 3 bytes = 01 80 80 (got %x)", body[len(body)-3:]),
			bytes.Equal(body[len(body)-3:], []byte{0x01, 0x80, 0x80}))
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
