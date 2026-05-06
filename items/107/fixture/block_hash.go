// +build ignore

// block_hash.go — compute block 1 hash for item107 fixture.
//
// Test: Prague block where 7002/7251 system contracts have no code.
//   geth: no empty-code pre-check → Call returns empty → requestsHash=sha256("") → ACCEPT
//   erigon/besu/nethermind/ethrex: empty-code check fires → REJECT
//
// Run from go-ethereum/:
//   go run ../items/107/fixture/block_hash.go
package main

import (
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
)

func hashHeader(fields []interface{}) string {
	enc, _ := rlp.EncodeToBytes(fields)
	return crypto.Keccak256Hash(enc).Hex()
}

func fullRLP(header []interface{}) string {
	// Prague block: [header, txns, uncles, withdrawals]
	enc, _ := rlp.EncodeToBytes([]interface{}{header, []interface{}{}, []interface{}{}, []interface{}{}})
	return fmt.Sprintf("0x%x", enc)
}

func main() {
	zero32 := [32]byte{}
	emptyUncle := types.EmptyUncleHash
	coinbase := [20]byte{}
	emptyTrie := types.EmptyRootHash
	GAS_LIMIT := uint64(71_000_000)
	// requestsHash = sha256("") = empty requests list
	requestsHash := "0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

	// Reuse item108 Prague genesis (empty state, all forks at genesis).
	pragueGenesisFields := []interface{}{
		zero32, emptyUncle, coinbase,
		emptyTrie, emptyTrie, emptyTrie,
		[256]byte{},
		big.NewInt(0), big.NewInt(0), GAS_LIMIT,
		uint64(0), uint64(0), []byte{0x00},
		zero32, [8]byte{},
		big.NewInt(7),   // baseFeePerGas
		emptyTrie,       // withdrawalsRoot
		uint64(0),       // blobGasUsed
		uint64(0),       // excessBlobGas
		zero32,          // parentBeaconBlockRoot
		types.EmptyRequestsHash, // requestsHash = sha256("")
	}
	_ = requestsHash
	genesisHash := hashHeader(pragueGenesisFields)
	genesisRLP := fullRLP(pragueGenesisFields)

	// Block 1: Prague block, no txs, no withdrawals.
	// 7002/7251 contracts not deployed (empty pre-state).
	// stateRoot = empty (no state changes; geth would run system calls
	//   and get empty return → stateRoot unchanged).
	// requestsHash = sha256("") = empty requests.
	// Withdrawals trie root = empty (no withdrawals).
	withdrawals := []*types.Withdrawal{}
	withdrawalsRoot := types.DeriveSha(types.Withdrawals(withdrawals), trie.NewStackTrie(nil))

	block1Fields := []interface{}{
		crypto.Keccak256Hash(func() []byte { enc, _ := rlp.EncodeToBytes(pragueGenesisFields); return enc }()),
		emptyUncle, coinbase,
		emptyTrie,       // stateRoot = empty (no state changes)
		emptyTrie,       // transactionsTrie
		emptyTrie,       // receiptTrie
		[256]byte{},
		big.NewInt(0), big.NewInt(1), GAS_LIMIT,
		uint64(0), uint64(1), []byte{},
		zero32, [8]byte{},
		big.NewInt(7),
		withdrawalsRoot,
		uint64(0), uint64(0),
		zero32,
		types.EmptyRequestsHash, // sha256("") — what geth computes (no requests)
	}
	block1Hash := hashHeader(block1Fields)
	block1RLP := fullRLP(block1Fields)

	fmt.Printf("GENESIS_HASH=%s\n", genesisHash)
	fmt.Printf("GENESIS_RLP=%s\n", genesisRLP)
	fmt.Printf("BLOCK1_HASH=%s\n", block1Hash)
	fmt.Printf("BLOCK1_RLP=%s\n", block1RLP)
	fmt.Printf("WITHDRAWALS_ROOT=%s\n", withdrawalsRoot.Hex())
}
