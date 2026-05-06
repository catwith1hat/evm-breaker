// +build ignore

// block_hashes.go — compute block 1 RLP and hashes for the item96 fixture.
//
// Test: a Shanghai block with a single zero-amount withdrawal to a fresh address.
//   Withdrawal: {validator_index=0, withdrawal_index=0, address=0xb94f..., amount=0}
//   Expected post-state: empty (no account created) — geth/erigon/besu/ethrex agree.
//   Nethermind: creates empty account → different stateRoot → rejects block.
//
// Run from go-ethereum/:
//   go run ../items/096/fixture/block_hashes.go
package main

import (
	"encoding/json"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
)

func hashHeader(fields []interface{}) common.Hash {
	enc, _ := rlp.EncodeToBytes(fields)
	return crypto.Keccak256Hash(enc)
}

func fullRLP(header []interface{}, txs interface{}, uncles interface{}, withdrawals interface{}) string {
	enc, _ := rlp.EncodeToBytes([]interface{}{header, txs, uncles, withdrawals})
	return fmt.Sprintf("0x%x", enc)
}

func main() {
	zero32 := [32]byte{}
	emptyUncle := types.EmptyUncleHash
	coinbase := [20]byte{}
	emptyTrie := types.EmptyRootHash
	GAS_LIMIT := uint64(71_000_000)

	// Reuse the Shanghai genesis from item121 (same empty-state genesis).
	shanghaiGenesisFields := []interface{}{
		zero32,
		emptyUncle,
		coinbase,
		emptyTrie,    // stateRoot (empty)
		emptyTrie,    // transactionsTrie
		emptyTrie,    // receiptTrie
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
		emptyTrie,    // withdrawalsRoot
	}
	shanghaiGenesisHash := hashHeader(shanghaiGenesisFields)

	// The withdrawal address.
	withdrawalAddr := common.HexToAddress("0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b")

	// Compute withdrawalsRoot for a single zero-amount withdrawal.
	withdrawals := []*types.Withdrawal{
		{
			Index:          0,
			Validator:      0,
			Address:        withdrawalAddr,
			Amount:         0, // zero amount — the divergence trigger
		},
	}
	withdrawalsRoot := types.DeriveSha(types.Withdrawals(withdrawals), trie.NewStackTrie(nil))

	// Block 1: Shanghai block, no txs, one zero-amount withdrawal.
	// stateRoot = emptyTrie because:
	//   - geth/erigon: AddBalance(A,0) creates obj, Finalise(true) deletes it → empty
	//   - besu: getOrCreate(A) → clearAccountsThatAreEmpty() → empty
	//   - ethrex: filter(amount > 0) skips → empty
	//   - nethermind: AddToBalanceAndCreateIfNotExists(A,0) → persists → NOT empty
	//
	// nethermind will compute a DIFFERENT stateRoot → rejects this block (state root mismatch).
	block1Fields := []interface{}{
		shanghaiGenesisHash,  // parentHash
		emptyUncle,           // uncleHash
		coinbase,              // coinbase
		emptyTrie,             // stateRoot = empty (majority)
		emptyTrie,             // transactionsTrie (no txs)
		emptyTrie,             // receiptTrie (no txs)
		[256]byte{},           // logsBloom
		big.NewInt(0),         // difficulty (PoS)
		big.NewInt(1),         // number
		GAS_LIMIT,             // gasLimit
		uint64(0),             // gasUsed
		uint64(1),             // timestamp
		[]byte{},              // extraData
		zero32,                // mixHash
		[8]byte{},             // nonce
		big.NewInt(7),         // baseFeePerGas
		withdrawalsRoot,       // withdrawalsRoot
	}
	block1Hash := hashHeader(block1Fields)
	block1RLP := fullRLP(block1Fields, []interface{}{}, []interface{}{}, withdrawals)

	// Withdrawal RLP for rlp_decoded
	wEnc, _ := rlp.EncodeToBytes(withdrawals[0])

	fmt.Printf("SHANGHAI_GENESIS_HASH=%s\n", shanghaiGenesisHash.Hex())
	fmt.Printf("WITHDRAWALS_ROOT=%s\n", withdrawalsRoot.Hex())
	fmt.Printf("BLOCK1_HASH=%s\n", block1Hash.Hex())
	fmt.Printf("BLOCK1_RLP=%s\n", block1RLP)
	fmt.Printf("WITHDRAWAL_ADDR=%s\n", withdrawalAddr.Hex())
	fmt.Printf("WITHDRAWAL_RLP=0x%x\n", wEnc)

	// Also dump withdrawal as JSON for rlp_decoded
	wJSON, _ := json.Marshal(map[string]string{
		"index":          "0x0",
		"validatorIndex": "0x0",
		"address":        withdrawalAddr.Hex(),
		"amount":         "0x0",
	})
	fmt.Printf("WITHDRAWAL_JSON=%s\n", string(wJSON))
}
