// +build ignore

// gen_fixture.go — compute the genesis state root for the item99 fixture.
//
// The state has three accounts:
//   SENDER_ADDR: 1 ETH, nonce=0, codeHash=keccak("")
//   CALLER_ADDR: 0 ETH, nonce=1, codeHash=keccak(CALLER_CODE)
//   TARGET_ADDR: 0 ETH, nonce=0, codeHash=0x000...000  ← the anomaly
//
// Run from the go-ethereum directory:
//   go run ../items/099/fixture/gen_fixture.go
package main

import (
	"fmt"
	"math/big"
	"os"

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
	SENDER_ADDR = common.HexToAddress("0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b")
	CALLER_ADDR = common.HexToAddress("0x1000000000000000000000000000000000001000")
	TARGET_ADDR = common.HexToAddress("0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b")

	// Caller bytecode: zero-value CALL to TARGET_ADDR.
	// Stack for CALL: (gas, addr, value, argsOff, argsLen, retOff, retLen) top→bottom
	// Push order (bottom first): retLen, retOff, argsLen, argsOff, value, addr, gas
	CALLER_CODE = buildCallerCode()
)

func buildCallerCode() []byte {
	code := []byte{
		0x60, 0x00, // PUSH1 0 (retLen)
		0x60, 0x00, // PUSH1 0 (retOff)
		0x60, 0x00, // PUSH1 0 (argsLen)
		0x60, 0x00, // PUSH1 0 (argsOff)
		0x60, 0x00, // PUSH1 0 (value = 0 wei)
		0x73,       // PUSH20
	}
	code = append(code, TARGET_ADDR.Bytes()...)
	code = append(code,
		0x62, 0x0F, 0xFF, 0xFF, // PUSH3 0x0FFFFF (gas)
		0xF1, // CALL
		0x00, // STOP
	)
	return code
}

func main() {
	stateRoot, err := buildStateTrie()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	callerCodeHash := crypto.Keccak256Hash(CALLER_CODE)

	fmt.Printf("STATE_ROOT=%s\n", stateRoot.Hex())
	fmt.Printf("CALLER_CODE=0x%x\n", CALLER_CODE)
	fmt.Printf("CALLER_CODE_HASH=%s\n", callerCodeHash.Hex())
	fmt.Printf("SENDER=%s\n", SENDER_ADDR.Hex())
	fmt.Printf("CALLER=%s\n", CALLER_ADDR.Hex())
	fmt.Printf("TARGET=%s\n", TARGET_ADDR.Hex())

	// Also compute the signed transaction RLP
	senderKey, err := crypto.HexToECDSA("45a915e4d060149eb4365960e6a7a45f334393093061116b197e3240065ff2d8")
	if err != nil {
		fmt.Fprintf(os.Stderr, "key: %v\n", err)
		os.Exit(1)
	}
	signer := types.NewEIP155Signer(big.NewInt(1))
	tx := types.NewTransaction(0, CALLER_ADDR, big.NewInt(0), 100000, big.NewInt(1), nil)
	signedTx, err := types.SignTx(tx, signer, senderKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sign: %v\n", err)
		os.Exit(1)
	}
	txBytes, _ := signedTx.MarshalBinary()
	fmt.Printf("SIGNED_TX=0x%x\n", txBytes)
	fmt.Printf("TX_HASH=%s\n", signedTx.Hash().Hex())
}

func buildStateTrie() (common.Hash, error) {
	diskDB := rawdb.NewMemoryDatabase()
	trDB := triedb.NewDatabase(diskDB, nil)

	id := trie.StateTrieID(types.EmptyRootHash)
	tr, err := trie.New(id, trDB)
	if err != nil {
		return common.Hash{}, err
	}

	callerCodeHash := crypto.Keccak256Hash(CALLER_CODE)

	type entry struct {
		addr common.Address
		acc  types.StateAccount
	}

	entries := []entry{
		{
			SENDER_ADDR,
			types.StateAccount{
				Nonce:    0,
				Balance:  uint256.MustFromBig(new(big.Int).Mul(big.NewInt(1e18), big.NewInt(1))),
				Root:     types.EmptyRootHash,
				CodeHash: types.EmptyCodeHash.Bytes(),
			},
		},
		{
			CALLER_ADDR,
			types.StateAccount{
				Nonce:    1,
				Balance:  uint256.NewInt(0),
				Root:     types.EmptyRootHash,
				CodeHash: callerCodeHash.Bytes(),
			},
		},
		{
			TARGET_ADDR,
			types.StateAccount{
				Nonce:    0,
				Balance:  uint256.NewInt(0),
				Root:     types.EmptyRootHash,
				CodeHash: make([]byte, 32), // 0x000...000
			},
		},
	}

	for _, e := range entries {
		enc, err := rlp.EncodeToBytes(&e.acc)
		if err != nil {
			return common.Hash{}, fmt.Errorf("rlp %s: %w", e.addr, err)
		}
		key := crypto.Keccak256(e.addr.Bytes())
		if err := tr.Update(key, enc); err != nil {
			return common.Hash{}, fmt.Errorf("update %s: %w", e.addr, err)
		}
	}

	root, nodes := tr.Commit(false)
	if nodes != nil {
		set := trienode.NewMergedNodeSet()
		if err := set.Merge(nodes); err != nil {
			return common.Hash{}, err
		}
		if err := trDB.Update(root, types.EmptyRootHash, 0, set, nil); err != nil {
			return common.Hash{}, err
		}
	}
	return root, nil
}
