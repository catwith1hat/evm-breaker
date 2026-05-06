// +build ignore

// block_hashes_v2.go — compute hashes for the REAL item96 divergence:
// pre-existing empty account + zero-amount withdrawal.
//
// Scenario:
//   Genesis pre-state: account A = {nonce:0, balance:0, code:0x} (empty)
//   Block 1: zero-amount withdrawal to A, no transactions.
//
//   geth/erigon/besu/nethermind: AddBalance(A,0) touches A; EIP-161 fires → A deleted.
//     Block 1 stateRoot = empty trie.
//   ethrex: filter(amount>0) skips A entirely; A never touched → A remains.
//     Block 1 stateRoot = genesis stateRoot (A still present).
//
//   Test uses stateRoot=empty (majority view).
//   ethrex computes genesis stateRoot → mismatch → REJECTS → test FAILS for ethrex.
//
// Run from go-ethereum/:
//   go run ../items/096/fixture/block_hashes_v2.go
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
	emptyAddr = common.HexToAddress("0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b")
)

// buildStateWithEmptyAccount builds a trie containing one empty account.
// Returns the state root and the genesis block hash.
func buildStateWithEmptyAccount() (stateRoot common.Hash, genesisHash common.Hash, err error) {
	diskDB := rawdb.NewMemoryDatabase()
	trDB := triedb.NewDatabase(diskDB, nil)

	id := trie.StateTrieID(types.EmptyRootHash)
	tr, errT := trie.New(id, trDB)
	if errT != nil {
		return common.Hash{}, common.Hash{}, errT
	}

	// Empty account: nonce=0, balance=0, storageRoot=emptyRoot, codeHash=keccak("")
	acc := types.StateAccount{
		Nonce:    0,
		Balance:  uint256.NewInt(0),
		Root:     types.EmptyRootHash,
		CodeHash: types.EmptyCodeHash.Bytes(), // keccak("")
	}
	enc, _ := rlp.EncodeToBytes(&acc)
	key := crypto.Keccak256(emptyAddr.Bytes())
	tr.Update(key, enc)

	root, nodes := tr.Commit(false)
	if nodes != nil {
		set := trienode.NewMergedNodeSet()
		set.Merge(nodes)
		trDB.Update(root, types.EmptyRootHash, 0, set, nil)
	}
	stateRoot = root

	// Shanghai genesis header
	zero32 := [32]byte{}
	emptyUncle := types.EmptyUncleHash
	coinbase := [20]byte{}
	emptyTrie := types.EmptyRootHash
	gasLimit := uint64(71_000_000)

	genesisFields := []interface{}{
		zero32,
		emptyUncle,
		coinbase,
		stateRoot,    // state with empty account A
		emptyTrie,
		emptyTrie,
		[256]byte{},
		big.NewInt(0),
		big.NewInt(0),
		gasLimit,
		uint64(0),
		uint64(0),
		[]byte{0x00},
		zero32,
		[8]byte{},
		big.NewInt(7),
		emptyTrie,    // withdrawalsRoot (empty withdrawals in genesis)
	}
	enc2, _ := rlp.EncodeToBytes(genesisFields)
	genesisHash = crypto.Keccak256Hash(enc2)

	return stateRoot, genesisHash, nil
}

func main() {
	stateRoot, genesisHash, err := buildStateWithEmptyAccount()
	if err != nil {
		fmt.Printf("error: %v\n", err)
		return
	}

	// Genesis RLP (same header fields as above, full block)
	zero32 := [32]byte{}
	emptyUncle := types.EmptyUncleHash
	coinbase := [20]byte{}
	emptyTrie := types.EmptyRootHash
	gasLimit := uint64(71_000_000)

	genesisFields := []interface{}{
		zero32, emptyUncle, coinbase, stateRoot, emptyTrie, emptyTrie,
		[256]byte{}, big.NewInt(0), big.NewInt(0), gasLimit, uint64(0), uint64(0),
		[]byte{0x00}, zero32, [8]byte{}, big.NewInt(7), emptyTrie,
	}
	genesisEnc, _ := rlp.EncodeToBytes([]interface{}{genesisFields, []interface{}{}, []interface{}{}, []interface{}{}})

	// Block 1: zero-amount withdrawal to emptyAddr
	withdrawals := []*types.Withdrawal{{Index: 0, Validator: 0, Address: emptyAddr, Amount: 0}}
	withdrawalsRoot := types.DeriveSha(types.Withdrawals(withdrawals), trie.NewStackTrie(nil))

	// Block 1 stateRoot = EMPTY (majority: A deleted by EIP-161 after being touched)
	block1Fields := []interface{}{
		genesisHash,
		emptyUncle,
		coinbase,
		emptyTrie,        // stateRoot = empty (A deleted) ← majority view
		emptyTrie,        // transactionsTrie
		emptyTrie,        // receiptTrie
		[256]byte{},
		big.NewInt(0),
		big.NewInt(1),
		gasLimit,
		uint64(0),
		uint64(1),
		[]byte{},
		zero32,
		[8]byte{},
		big.NewInt(7),
		withdrawalsRoot,
	}
	block1Enc, _ := rlp.EncodeToBytes(block1Fields)
	block1Hash := crypto.Keccak256Hash(block1Enc)
	block1RLP, _ := rlp.EncodeToBytes([]interface{}{block1Fields, []interface{}{}, []interface{}{}, withdrawals})

	fmt.Printf("GENESIS_STATE_ROOT=%s\n", stateRoot.Hex())
	fmt.Printf("GENESIS_HASH=%s\n", genesisHash.Hex())
	fmt.Printf("GENESIS_RLP=0x%x\n", genesisEnc)
	fmt.Printf("WITHDRAWALS_ROOT=%s\n", withdrawalsRoot.Hex())
	fmt.Printf("BLOCK1_HASH=%s\n", block1Hash.Hex())
	fmt.Printf("BLOCK1_RLP=0x%x\n", block1RLP)
	fmt.Printf("EMPTY_ADDR=%s\n", emptyAddr.Hex())
}
