// +build ignore

// genesis_hash.go — compute genesis hash for item86 fixture.
//
// Genesis: Cancun network, 4788 contract (0x000F3df...) has REVERT (0xFD)
// bytecode instead of canonical code. Any Cancun+ block triggers the 4788
// system call → contract REVERTS → besu throws RuntimeException and FAILS
// the block; geth/erigon/nethermind/ethrex silently ignore and ACCEPT.
//
// Run from go-ethereum/:
//   go run ../items/086/fixture/genesis_hash.go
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

var (
	// 4788 beacon root contract address.
	BEACON_ROOTS = common.HexToAddress("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02")
)

func buildStateTrie() common.Hash {
	diskDB := rawdb.NewMemoryDatabase()
	trDB := triedb.NewDatabase(diskDB, nil)
	id := trie.StateTrieID(types.EmptyRootHash)
	tr, _ := trie.New(id, trDB)

	// 4788 contract with REVERT (0xFD) bytecode instead of canonical code.
	// Any Cancun+ block will call this contract for the system call,
	// which will immediately revert.
	revertCodeHash := crypto.Keccak256Hash([]byte{0xFD})
	acc4788 := types.StateAccount{
		Nonce:    1,                         // deployed contract nonce
		Balance:  uint256.NewInt(0),
		Root:     types.EmptyRootHash,
		CodeHash: revertCodeHash.Bytes(),
	}
	enc, _ := rlp.EncodeToBytes(&acc4788)
	tr.Update(crypto.Keccak256(BEACON_ROOTS.Bytes()), enc)

	root, nodes := tr.Commit(false)
	if nodes != nil {
		set := trienode.NewMergedNodeSet()
		set.Merge(nodes)
		trDB.Update(root, types.EmptyRootHash, 0, set, nil)
	}
	return root
}

func hashHeader(fields []interface{}) string {
	enc, _ := rlp.EncodeToBytes(fields)
	return crypto.Keccak256Hash(enc).Hex()
}

func fullRLP(fields []interface{}) string {
	enc, _ := rlp.EncodeToBytes([]interface{}{fields, []interface{}{}, []interface{}{}, []interface{}{}})
	return fmt.Sprintf("0x%x", enc)
}

func main() {
	stateRoot := buildStateTrie()
	revertCodeHash := crypto.Keccak256Hash([]byte{0xFD})

	zero32 := [32]byte{}
	emptyUncle := types.EmptyUncleHash
	coinbase := [20]byte{}
	emptyTrie := types.EmptyRootHash
	gasLimit := uint64(71_000_000)

	// Cancun genesis (20 fields)
	genesisFields := []interface{}{
		zero32, emptyUncle, coinbase,
		stateRoot,  // contains 4788-REVERT contract
		emptyTrie, emptyTrie,
		[256]byte{},
		big.NewInt(0), big.NewInt(0), gasLimit,
		uint64(0), uint64(0), []byte{0x00},
		zero32, [8]byte{},
		big.NewInt(7),   // baseFeePerGas
		emptyTrie,       // withdrawalsRoot
		uint64(0),       // blobGasUsed
		uint64(0),       // excessBlobGas
		zero32,          // parentBeaconBlockRoot (zero for genesis)
	}
	genesisHash := hashHeader(genesisFields)
	genesisRLP := fullRLP(genesisFields)

	// Block 1: minimal Cancun block, no txs.
	// stateRoot = same as genesis (tolerant clients don't write beacon root since call reverted).
	withdrawalsRoot := types.DeriveSha(types.Withdrawals{}, trie.NewStackTrie(nil))
	block1Fields := []interface{}{
		crypto.Keccak256Hash(func() []byte { e, _ := rlp.EncodeToBytes(genesisFields); return e }()),
		emptyUncle, coinbase,
		stateRoot, // unchanged: tolerant clients ignore 4788 revert
		emptyTrie, emptyTrie,
		[256]byte{},
		big.NewInt(0), big.NewInt(1), gasLimit,
		uint64(0), uint64(1), []byte{},
		zero32, [8]byte{},
		big.NewInt(7),
		withdrawalsRoot,
		uint64(0), uint64(0),
		zero32, // parentBeaconBlockRoot for block 1 (can be zero for test)
	}
	block1Hash := hashHeader(block1Fields)
	block1RLP := fullRLP(block1Fields)

	fmt.Printf("STATE_ROOT=%s\n", stateRoot.Hex())
	fmt.Printf("REVERT_CODE_HASH=%s\n", revertCodeHash.Hex())
	fmt.Printf("GENESIS_HASH=%s\n", genesisHash)
	fmt.Printf("GENESIS_RLP=%s\n", genesisRLP)
	fmt.Printf("BLOCK1_HASH=%s\n", block1Hash)
	fmt.Printf("BLOCK1_RLP=%s\n", block1RLP)
	fmt.Printf("WITHDRAWALS_ROOT=%s\n", withdrawalsRoot.Hex())
	fmt.Printf("BEACON_ROOTS_ADDR=%s\n", BEACON_ROOTS.Hex())
}
