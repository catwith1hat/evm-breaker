// +build ignore

// genesis_hashes.go — compute genesis block hashes for item108 fixtures.
//
// Outputs the keccak256 of two genesis header RLPs:
//   - Prague genesis (21 fields, including requestsHash)
//   - Cancun genesis (20 fields, no requestsHash)
//
// Run from go-ethereum/:
//   go run ../items/108/fixture/genesis_hashes.go
package main

import (
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/ethereum/go-ethereum/trie/trienode"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

func emptyStateRoot() common.Hash {
	// Empty state (no accounts) — state root = empty MPT root.
	// Using the well-known empty trie root directly.
	return types.EmptyRootHash
}

// suppress unused imports
var _ = rawdb.NewMemoryDatabase
var _ = triedb.NewDatabase
var _ = trie.StateTrieID
var _ = trienode.NewMergedNodeSet
var _ = rlp.EncodeToBytes
var _ = crypto.Keccak256
var _ = uint256.MustFromBig

func hashHeader(fields []interface{}) common.Hash {
	enc, _ := rlp.EncodeToBytes(fields)
	return crypto.Keccak256Hash(enc)
}

func u32(n uint64) []byte {
	b := make([]byte, 32)
	for i := 7; i >= 0; i-- {
		b[i+24] = byte(n)
		n >>= 8
	}
	return b
}

func main() {
	stateRoot := emptyStateRoot()

	zero32 := common.Hash{}
	emptyUncle := common.HexToHash("0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347")
	coinbase := common.HexToAddress("0x0000000000000000000000000000000000000000")
	emptyTrie := types.EmptyRootHash
	GAS_LIMIT := uint64(71000000) // 0x4393000 ~ 71M
	// requestsHash = sha256("") — empty request list
	requestsHash := common.HexToHash("0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")

	// Prague genesis (21 fields): includes requestsHash
	pragueFields := []interface{}{
		zero32,                    // parentHash
		emptyUncle,               // uncleHash
		coinbase,                  // coinbase
		stateRoot,                 // stateRoot
		emptyTrie,                 // transactionsTrie
		emptyTrie,                 // receiptTrie
		[256]byte{},               // logsBloom
		big.NewInt(0),             // difficulty
		big.NewInt(0),             // number
		GAS_LIMIT,                 // gasLimit
		uint64(0),                 // gasUsed
		uint64(0),                 // timestamp
		[]byte{0x00},              // extraData
		zero32,                    // mixHash
		[8]byte{},                 // nonce
		big.NewInt(7),             // baseFeePerGas (London)
		emptyTrie,                 // withdrawalsRoot (Shanghai)
		uint64(0),                 // blobGasUsed (Cancun)
		uint64(0),                 // excessBlobGas (Cancun)
		zero32,                    // parentBeaconBlockRoot (Cancun)
		requestsHash,              // requestsHash (Prague)
	}
	pragueHash := hashHeader(pragueFields)

	// Cancun genesis (20 fields): no requestsHash
	cancunFields := []interface{}{
		zero32,
		emptyUncle,
		coinbase,
		stateRoot,
		emptyTrie,
		emptyTrie,
		[256]byte{},
		big.NewInt(0),
		big.NewInt(0),
		GAS_LIMIT,
		uint64(0),
		uint64(0),
		[]byte{0x00},
		zero32,
		[8]byte{},
		big.NewInt(7),
		emptyTrie,
		uint64(0),
		uint64(0),
		zero32,
		// no requestsHash
	}
	cancunHash := hashHeader(cancunFields)

	fmt.Printf("STATE_ROOT=%s\n", stateRoot.Hex())
	fmt.Printf("PRAGUE_GENESIS_HASH=%s\n", pragueHash.Hex())
	fmt.Printf("CANCUN_GENESIS_HASH=%s\n", cancunHash.Hex())
	fmt.Printf("GAS_LIMIT=0x%x\n", GAS_LIMIT)

	// Also encode the genesis RLPs
	pragueEnc, _ := rlp.EncodeToBytes([]interface{}{pragueFields, []interface{}{}, []interface{}{}})
	cancunEnc, _ := rlp.EncodeToBytes([]interface{}{cancunFields, []interface{}{}, []interface{}{}})
	fmt.Printf("PRAGUE_GENESIS_RLP=0x%x\n", pragueEnc)
	fmt.Printf("CANCUN_GENESIS_RLP=0x%x\n", cancunEnc)
}
