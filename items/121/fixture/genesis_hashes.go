// +build ignore

// genesis_hashes.go — compute genesis hashes for item121 fixtures.
// Shanghai genesis (17 fields) and Merge/Paris genesis (15 fields).
//
// Run from go-ethereum/:
//   go run ../items/121/fixture/genesis_hashes.go
package main

import (
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
)

func hashHeader(fields []interface{}) string {
	enc, _ := rlp.EncodeToBytes(fields)
	return crypto.Keccak256Hash(enc).Hex()
}

func fullRLP(fields []interface{}) string {
	enc, _ := rlp.EncodeToBytes([]interface{}{fields, []interface{}{}, []interface{}{}})
	return fmt.Sprintf("0x%x", enc)
}

func main() {
	zero32 := [32]byte{}
	emptyUncle := types.EmptyUncleHash
	coinbase := [20]byte{}
	emptyTrie := types.EmptyRootHash
	GAS_LIMIT := uint64(71_000_000)

	// Shanghai genesis (17 fields): baseFeePerGas + withdrawalsRoot
	shanghaiFields := []interface{}{
		zero32,            // parentHash
		emptyUncle,       // uncleHash
		coinbase,          // coinbase
		emptyTrie,         // stateRoot (empty MPT)
		emptyTrie,         // transactionsTrie
		emptyTrie,         // receiptTrie
		[256]byte{},       // logsBloom
		big.NewInt(0),     // difficulty
		big.NewInt(0),     // number
		GAS_LIMIT,         // gasLimit
		uint64(0),         // gasUsed
		uint64(0),         // timestamp
		[]byte{0x00},      // extraData
		zero32,            // mixHash
		[8]byte{},         // nonce
		big.NewInt(7),     // baseFeePerGas (London)
		emptyTrie,         // withdrawalsRoot (Shanghai)
	}

	// Merge/Paris genesis (15 fields — no London, no Shanghai fields)
	// For T2.2: pre-Shanghai block WITH withdrawalsRoot present.
	// Use a "Merge" network where withdrawalsRoot should not exist.
	// But to test this, we need a pre-Shanghai fork that still accepts
	// the block (permissive clients pass, strict reject).
	// Network "Merge" = Paris (no baseFeePerGas in header, but actually
	// London already has baseFeePerGas, so let's use pre-Shanghai Cancun-era
	// field subset). Actually use "Istanbul" or "Berlin" for clear pre-Shanghai.
	// For simplicity: use London genesis (16 fields) to test T2.2.
	londonFields := []interface{}{
		zero32,
		emptyUncle,
		coinbase,
		emptyTrie,  // stateRoot
		emptyTrie,
		emptyTrie,
		[256]byte{},
		big.NewInt(0x20000), // difficulty (non-zero pre-Merge)
		big.NewInt(0),
		GAS_LIMIT,
		uint64(0),
		uint64(0),
		[]byte{0x00},
		zero32,
		[8]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x42}, // PoW nonce
		big.NewInt(7), // baseFeePerGas
		// NO withdrawalsRoot — pre-Shanghai
	}

	fmt.Printf("SHANGHAI_GEN_HASH=%s\n", hashHeader(shanghaiFields))
	fmt.Printf("LONDON_GEN_HASH=%s\n", hashHeader(londonFields))
	fmt.Printf("SHANGHAI_GEN_RLP=%s\n", fullRLP(shanghaiFields))
	fmt.Printf("LONDON_GEN_RLP=%s\n", fullRLP(londonFields))
	fmt.Printf("EMPTY_TRIE=%s\n", emptyTrie.Hex())
	fmt.Printf("GAS_LIMIT=0x%x\n", GAS_LIMIT)
}
