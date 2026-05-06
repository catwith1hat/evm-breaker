// +build ignore

// genesis_hash.go — compute hashes for item90 fixture.
//
// Tests two scenarios:
//
// Scenario A: block1.stateRoot = genesis stateRoot (no writes).
//   - geth:   PANIC (ProcessParentBlockHash panics on revert)
//   - erigon: FAIL (stateRoot mismatch — erigon writes to storage directly)
//   - besu:   PASS (RuntimeException → block rejected)
//   - ethrex: PASS or FAIL (need to check)
//
// Scenario B: block1.stateRoot = erigon's expected stateRoot (after direct write).
//   - geth:   PANIC (panics before stateRoot check)
//   - erigon: FAIL (accepts — direct write succeeds, stateRoot matches)
//   - besu:   PASS (RuntimeException → block rejected)
//   - ethrex: unclear
//
// Scenario B cleanly isolates the divergence:
//   erigon ACCEPTS (bypasses EVM, direct write → no error),
//   geth PANICS (calls EVM → REVERT → panic),
//   besu FAILS (calls EVM → RuntimeException).
//
// Run from go-ethereum/:
//   go run ../items/090/fixture/genesis_hash.go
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

var HISTORY_STORAGE = common.HexToAddress("0x0000F90827F1C53a10cb7A02335B175320002935")

func buildTrie(setStorage bool, genesisHash common.Hash) common.Hash {
	diskDB := rawdb.NewMemoryDatabase()
	trDB := triedb.NewDatabase(diskDB, nil)
	id := trie.StateTrieID(types.EmptyRootHash)
	tr, _ := trie.New(id, trDB)

	revertCodeHash := crypto.Keccak256Hash([]byte{0xFD})

	if setStorage {
		// After erigon's direct write: contract has code + storage slot 0 = genesisHash.
		// Erigon writes: slotNum = (headerNum-1) % 8191 = 0 % 8191 = 0
		// So slot 0 = genesisHash (the parent hash of block 1 = genesis block hash).
		storageTrie := buildStorageTrie(genesisHash)
		acc := types.StateAccount{
			Nonce:    1,
			Balance:  uint256.NewInt(0),
			Root:     storageTrie,
			CodeHash: revertCodeHash.Bytes(),
		}
		enc, _ := rlp.EncodeToBytes(&acc)
		tr.Update(crypto.Keccak256(HISTORY_STORAGE.Bytes()), enc)
	} else {
		// Genesis state: contract has code but no storage.
		acc := types.StateAccount{
			Nonce:    1,
			Balance:  uint256.NewInt(0),
			Root:     types.EmptyRootHash,
			CodeHash: revertCodeHash.Bytes(),
		}
		enc, _ := rlp.EncodeToBytes(&acc)
		tr.Update(crypto.Keccak256(HISTORY_STORAGE.Bytes()), enc)
	}

	root, nodes := tr.Commit(false)
	if nodes != nil {
		set := trienode.NewMergedNodeSet()
		set.Merge(nodes)
		trDB.Update(root, types.EmptyRootHash, 0, set, nil)
	}
	return root
}

func buildStorageTrie(val common.Hash) common.Hash {
	diskDB := rawdb.NewMemoryDatabase()
	trDB := triedb.NewDatabase(diskDB, nil)
	id := trie.StorageTrieID(types.EmptyRootHash, crypto.Keccak256Hash(HISTORY_STORAGE.Bytes()), types.EmptyRootHash)
	tr, _ := trie.New(id, trDB)

	// slot 0 = genesisHash
	slotKey := common.Hash{} // slot 0
	v := uint256.NewInt(0).SetBytes32(val.Bytes())
	enc, _ := rlp.EncodeToBytes(v.Bytes32())
	tr.Update(crypto.Keccak256(slotKey.Bytes()), enc)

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

func genesisFields(stateRoot common.Hash) []interface{} {
	zero32 := [32]byte{}
	emptyTrie := types.EmptyRootHash
	return []interface{}{
		zero32, types.EmptyUncleHash, [20]byte{},
		stateRoot,
		emptyTrie, emptyTrie,
		[256]byte{},
		big.NewInt(0), big.NewInt(0), uint64(71_000_000),
		uint64(0), uint64(0), []byte{0x00},
		zero32, [8]byte{},
		big.NewInt(7),
		emptyTrie,
		uint64(0), uint64(0),
		zero32,
		types.EmptyRequestsHash,
	}
}

func block1Fields(parentHash common.Hash, stateRoot common.Hash) []interface{} {
	emptyTrie := types.EmptyRootHash
	zero32 := [32]byte{}
	withdrawalsRoot := types.DeriveSha(types.Withdrawals{}, trie.NewStackTrie(nil))
	return []interface{}{
		parentHash, types.EmptyUncleHash, [20]byte{},
		stateRoot,
		emptyTrie, emptyTrie,
		[256]byte{},
		big.NewInt(0), big.NewInt(1), uint64(71_000_000),
		uint64(0), uint64(1), []byte{},
		zero32, [8]byte{},
		big.NewInt(7),
		withdrawalsRoot,
		uint64(0), uint64(0),
		zero32,
		types.EmptyRequestsHash,
	}
}

func main() {
	// Genesis state root (REVERT bytecode, no storage)
	genesisStateRoot := buildTrie(false, common.Hash{})
	gf := genesisFields(genesisStateRoot)
	genesisHash := common.HexToHash(hashHeader(gf))

	// Block 1 state root for erigon (after direct write: slot 0 = genesisHash)
	erigonStateRoot := buildTrie(true, genesisHash)

	// Scenario A: stateRoot = genesis (erigon rejects via stateRoot mismatch)
	b1a := block1Fields(genesisHash, genesisStateRoot)

	// Scenario B: stateRoot = erigon's expected (erigon accepts, geth panics)
	b1b := block1Fields(genesisHash, erigonStateRoot)

	fmt.Printf("GENESIS_STATE_ROOT=%s\n", genesisStateRoot.Hex())
	fmt.Printf("ERIGON_STATE_ROOT=%s\n", erigonStateRoot.Hex())
	fmt.Printf("GENESIS_HASH=%s\n", hashHeader(gf))
	fmt.Printf("GENESIS_RLP=%s\n", fullRLP(gf))
	fmt.Printf("BLOCK1A_HASH=%s (genesis stateRoot — erigon stateRoot mismatch)\n", hashHeader(b1a))
	fmt.Printf("BLOCK1A_RLP=%s\n", fullRLP(b1a))
	fmt.Printf("BLOCK1B_HASH=%s (erigon stateRoot — erigon accepts)\n", hashHeader(b1b))
	fmt.Printf("BLOCK1B_RLP=%s\n", fullRLP(b1b))
}
