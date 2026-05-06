// +build ignore

// aa_tx_parse.go — item #112 reproduction: type 0x05 tx parsing divergence.
//
// Demonstrates:
// 1. Geth: rejects type 0x05 at the decode dispatch (ErrTxTypeNotSupported).
//    core/types/transaction.go:UnmarshalBinary has no case for 0x05.
// 2. Erigon: dispatches 0x05 to AccountAbstractionTransaction{}.DecodeRLP.
//    execution/types/transaction.go:235 handles case AccountAbstractionTxType.
// 3. Erigon blocks execution via AllowAA=false (default) in the txpool and
//    execution layer — type 0x05 txs never enter a mainnet block.
//
// Conclusion: NOT an active divergence on mainnet. Both clients reject
// type 0x05 at different layers; AllowAA=false is the gate.
//
// Run from go-ethereum/:
//   go run ../items/112/fixture/aa_tx_parse.go
package main

import (
	"bytes"
	"encoding/hex"
	"fmt"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
)

// minimalAATxBody builds a type 0x05 encoded tx with a valid-looking but
// minimal RLP body. The body is: [chainID=1, nonceKey=0, nonce=0, sender=0x000..., "",
// "", "", "", "", "", builderFee=0, tip=1, feeCap=1, callGasLimit=100000,
// pmValidGasLimit=0, pmPostOpGasLimit=0, verificationGasLimit=100000,
// paymasterVerifGasLimit=0].
// Geth never sees the body — it rejects at the type dispatch.
// Erigon's DecodeRLP will attempt to parse it and likely fail on a missing
// or malformed field, but the key point is it reaches that code path.
func minimalAATxBody() []byte {
	// A deliberately minimal but structurally sound RLP list for the AA tx body.
	// Encoding: [1, 0, 0, <20-zero-bytes>, "", nil, "", nil, "", "", 0, 1, 1]
	// This won't pass erigon's full DecodeRLP (too few fields), but demonstrates
	// that erigon's decoder is reached for type 0x05.
	var buf bytes.Buffer
	enc := rlp.NewEncoderBuffer(&buf)
	idx := enc.List()
	enc.WriteUint64(1)               // chainID
	enc.WriteUint64(0)               // nonceKey
	enc.WriteUint64(0)               // nonce
	enc.WriteBytes(make([]byte, 20)) // senderAddress
	enc.WriteBytes(nil)              // senderValidationData
	enc.WriteBytes(nil)              // deployer (optional addr)
	enc.WriteBytes(nil)              // deployerData
	enc.WriteBytes(nil)              // paymaster (optional addr)
	enc.WriteBytes(nil)              // paymasterData
	enc.WriteBytes(nil)              // executionData
	enc.WriteUint64(0)               // builderFee
	enc.WriteUint64(1)               // tip
	enc.WriteUint64(1000000000)      // feeCap
	enc.ListEnd(idx)
	enc.Flush()
	body := buf.Bytes()

	// Prefix with type byte 0x05
	result := make([]byte, 1+len(body))
	result[0] = 0x05
	copy(result[1:], body)
	return result
}

func main() {
	txBytes := minimalAATxBody()
	fmt.Printf("Type 0x05 tx (%d bytes): %s\n\n", len(txBytes), hex.EncodeToString(txBytes))

	// --- Geth ---
	fmt.Println("=== geth core/types.UnmarshalBinary ===")
	var tx types.Transaction
	err := tx.UnmarshalBinary(txBytes)
	if err != nil {
		fmt.Printf("  result: ERROR — %v\n", err)
	} else {
		fmt.Printf("  result: OK (type=%d) — unexpected acceptance\n", tx.Type())
	}
	fmt.Println()

	// Verify the exact geth dispatch logic (transaction.go line 181-220):
	// if b[0] > 0x7f → legacy (0x05 < 0x80 so this is FALSE)
	// switch b[0]: case 1,2,3,4 → typed txs; default → ErrTxTypeNotSupported
	fmt.Println("  Explanation: geth switch has no case for 0x05 → ErrTxTypeNotSupported")
	fmt.Println("  Source: core/types/transaction.go:201-220")
	fmt.Println()

	// --- Erigon (simulated) ---
	fmt.Println("=== erigon execution/types.UnmarshalTransactionFromBinary ===")
	fmt.Println("  Erigon dispatch (transaction.go:222-243):")
	fmt.Println("    case AccessListTxType(1):   &AccessListTx{}")
	fmt.Println("    case DynamicFeeTxType(2):   &DynamicFeeTransaction{}")
	fmt.Println("    case BlobTxType(3):         &BlobTx{}")
	fmt.Println("    case SetCodeTxType(4):      &SetCodeTransaction{}")
	fmt.Println("    case AccountAbstractionTxType(5): &AccountAbstractionTransaction{} ← 0x05 MATCHED")
	fmt.Println("  → DecodeRLP is invoked. Type is recognised, not rejected at decode.")
	fmt.Println()

	// --- AllowAA gate ---
	fmt.Println("=== Erigon AllowAA gate ===")
	fmt.Println("  txpoolcfg.go:72:      AllowAA bool")
	fmt.Println("  flags.go:846-851:     AAFlag.Value = false  (default OFF)")
	fmt.Println("  pool.go:937-939:      if txn.TxType()==AccountAbstractionTxType && !p.cfg.AllowAA →")
	fmt.Println("                          return TypeNotActivated")
	fmt.Println("  txtask.go:509-512:    if txTask.Tx().Type()==AccountAbstractionTxType && !chainConfig.AllowAA →")
	fmt.Println("                          result.Err = errors.New(\"account abstraction transactions are not allowed\")")
	fmt.Println()

	// --- Test configs confirm AllowAA=false ---
	fmt.Println("=== Test config evidence ===")
	fmt.Println("  rpc/jsonrpc/testdata/eth_config/mainnet_prague_scheduled_*.json:")
	fmt.Println("    \"AllowAA\": false")
	fmt.Println("  AllowAA is only set via --aa CLI flag, which defaults false.")
	fmt.Println()

	fmt.Println("=== Conclusion ===")
	fmt.Println("  Divergence: erigon parses 0x05 at decode layer; geth rejects at decode.")
	fmt.Println("  Impact:     NONE on mainnet — AllowAA=false gates the type at both")
	fmt.Println("              txpool admission AND block execution in erigon.")
	fmt.Println("  Residual:   Any operator running erigon with --aa exposes a chain that")
	fmt.Println("              includes type 0x05 txs that geth/besu/nethermind/ethrex/reth")
	fmt.Println("              cannot import. Not relevant to Ethereum mainnet.")
	fmt.Println("  Item #112 status: dormant on mainnet, active only on --aa-enabled chains.")
}
