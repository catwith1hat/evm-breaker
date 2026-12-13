package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

var (
	slot0   = common.BigToHash(big.NewInt(0))
	slot1   = common.BigToHash(big.NewInt(1))
	preVal  = common.HexToHash("0x00000000000000000000000000000000000000000000000000000000deadbeef")
	overVal = common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000001234")
	origin  = common.HexToAddress("0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b")
	factory = common.HexToAddress("0x1000000000000000000000000000000000000001")
	salt    = uint256.NewInt(0)
)

// buildFactoryCode builds a tiny contract that places initcode in memory[0..len]
// and executes CREATE2(value=0, offset=0, size=len, salt=0), returning the
// 32-byte result address (or 0 on failure) followed by returndata.
func buildFactoryCode(initcode []byte) []byte {
	if len(initcode) > 32 {
		panic("initcode > 32 bytes not supported by helper")
	}
	// PUSH32 (right-padded initcode) -> PUSH0 -> MSTORE
	padded := make([]byte, 32)
	copy(padded, initcode)
	var code []byte
	code = append(code, 0x7f) // PUSH32
	code = append(code, padded...)
	code = append(code, 0x5f, 0x52) // PUSH0, MSTORE

	// CREATE2(value=0, offset=0, size=len(initcode), salt=0)
	// Stack order top->bottom: value, offset, size, salt
	code = append(code,
		0x5f,                  // PUSH0 (salt)
		0x60, byte(len(initcode)), // PUSH1 size
		0x5f,                  // PUSH0 (offset)
		0x5f,                  // PUSH0 (value)
		0xf5,                  // CREATE2
		0x5f, 0x52,            // PUSH0, MSTORE (store returned addr at mem[0..32])
		0x3d, 0x5f, 0x60, 0x20, 0x3e, // RETURNDATASIZE, PUSH0, PUSH1 0x20, RETURNDATACOPY
		0x3d, 0x60, 0x20, 0x01, // RETURNDATASIZE + 32
		0x5f, 0xf3,             // PUSH0, RETURN
	)
	return code
}

func setupPrestate(target common.Address, targetBal uint64, targetNonce uint64, targetCode []byte, withStorage bool, factoryCode []byte) (state.Database, common.Hash) {
	memdb := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(memdb, nil)
	sdb := state.NewDatabase(tdb, nil)

	st, err := state.New(types.EmptyRootHash, sdb)
	if err != nil {
		panic(err)
	}
	st.CreateAccount(origin)
	st.SetBalance(origin, uint256.NewInt(1_000_000_000_000), tracing.BalanceChangeUnspecified)

	st.CreateAccount(factory)
	st.SetNonce(factory, 1, tracing.NonceChangeUnspecified)
	st.SetCode(factory, factoryCode, tracing.CodeChangeUnspecified)

	st.CreateAccount(target)
	if targetBal > 0 {
		st.SetBalance(target, uint256.NewInt(targetBal), tracing.BalanceChangeUnspecified)
	}
	if targetNonce > 0 {
		st.SetNonce(target, targetNonce, tracing.NonceChangeUnspecified)
	}
	if len(targetCode) > 0 {
		st.SetCode(target, targetCode, tracing.CodeChangeUnspecified)
	}
	if withStorage {
		st.SetState(target, slot0, preVal)
	}

	// Commit with empty rules (pre-EIP-158) so a zero-balance, zero-nonce,
	// empty-code, non-empty-storage account is persisted faithfully in the trie.
	root, err := st.Commit(params.Rules{}, 0)
	if err != nil {
		panic(err)
	}
	if err := tdb.Commit(root, false); err != nil {
		panic(err)
	}
	return sdb, root
}

func newEVM(st *state.StateDB, cfg *params.ChainConfig) *vm.EVM {
	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		Coinbase:         common.HexToAddress("0x2adc25665018aa1fe0e6bc666dac8fc2697ff9ba"),
		BlockNumber:      big.NewInt(1),
		Time:             1000,
		Difficulty:       big.NewInt(0),
		GasLimit:         10_000_000,
		BaseFee:          big.NewInt(10),
		BlobBaseFee:      big.NewInt(1),
		Random:           &common.Hash{},
		CostPerStateByte: params.CostPerStateByte,
	}
	txCtx := vm.TxContext{
		Origin:   origin,
		GasPrice: uint256.NewInt(10),
	}
	evm := vm.NewEVM(blockCtx, st, cfg, vm.Config{})
	evm.SetTxContext(txCtx)
	return evm
}

func runCreate2Case(name string, initcode []byte, targetBal uint64, targetNonce uint64, targetCode []byte, withStorage bool) {
	cfg := params.MergedTestChainConfig // ChainID=1, Prague+Osaka active
	rules := cfg.Rules(big.NewInt(1), true, 1000)

	factoryCode := buildFactoryCode(initcode)
	target := crypto.CreateAddress2(factory, salt.Bytes32(), crypto.Keccak256(initcode))
	sdb, preRoot := setupPrestate(target, targetBal, targetNonce, targetCode, withStorage, factoryCode)

	st, err := state.New(preRoot, sdb)
	if err != nil {
		panic(err)
	}
	preStorageRoot := st.GetStorageRoot(target)
	preSlot0 := st.GetState(target, slot0)

	st.Prepare(rules, origin, common.HexToAddress("0x2adc25665018aa1fe0e6bc666dac8fc2697ff9ba"), &factory, vm.ActivePrecompiles(rules), nil)
	evm := newEVM(st, cfg)

	ret, _, callErr := evm.Call(origin, factory, nil, vm.NewGasBudget(1_000_000, 0), uint256.NewInt(0))
	if callErr != nil {
		fmt.Printf("[%s] UNEXPECTED outer call error: %v\n", name, callErr)
		os.Exit(1)
	}
	postRoot, err := st.Commit(rules, 1)
	if err != nil {
		panic(err)
	}
	// Re-open committed post-state from DB to inspect true persisted state.
	stPost, err := state.New(postRoot, sdb)
	if err != nil {
		panic(err)
	}

	createdAddr := common.BytesToAddress(ret[12:32])
	revertData := ret[32:]
	postSlot0 := stPost.GetState(target, slot0)
	postSlot1 := stPost.GetState(target, slot1)
	postNonce := stPost.GetNonce(target)
	postCode := stPost.GetCode(target)
	postExists := stPost.Exist(target)
	postStorageRoot := stPost.GetStorageRoot(target)

	fmt.Printf("=== %s ===\n", name)
	fmt.Printf("  target:            %s (preBal=%d, preNonce=%d, preStorageRoot=%s, preSlot0=%s)\n",
		target.Hex(), targetBal, targetNonce, preStorageRoot.Hex(), preSlot0.Hex())
	fmt.Printf("  CREATE2 returned:  %s (succeeded=%v)\n", createdAddr.Hex(), createdAddr == target)
	if len(revertData) > 0 {
		fmt.Printf("  child revert data: 0x%s\n", hex.EncodeToString(revertData))
	}
	fmt.Printf("  post-commit state: exists=%v nonce=%d code=0x%s\n", postExists, postNonce, hex.EncodeToString(postCode))
	fmt.Printf("  post-commit slots: slot0=%s slot1=%s storageRoot=%s\n",
		postSlot0.Hex(), postSlot1.Hex(), postStorageRoot.Hex())
	fmt.Printf("  state root:        pre=%s -> post=%s\n", preRoot.Hex(), postRoot.Hex())
}

func main() {
	fmt.Println("go-ethereum (geth) EIP-7610 retirement & storage-preservation live probe (Prague/Osaka, ChainID=1)")
	fmt.Println()

	// Initcode A (succeeds):
	//   PUSH0 SLOAD        ; read slot 0
	//   DUP1 PUSH1 1 SSTORE; record observed slot 0 value into slot 1
	//   PUSH0 MSTORE       ; mem[0..32] = observed slot 0 value
	//   PUSH1 32 PUSH0 RETURN ; deploy those 32 bytes as runtime code (byte[0]=0x00, valid under EIP-3541)
	initSuccess := []byte{
		0x5f, 0x54, // PUSH0, SLOAD
		0x80, 0x60, 0x01, 0x55, // DUP1, PUSH1 1, SSTORE
		0x5f, 0x52, // PUSH0, MSTORE
		0x60, 0x20, 0x5f, 0xf3, // PUSH1 32, PUSH0, RETURN
	}

	// Initcode B (mutates slot 0 then reverts, returning the SLOAD(0) value in revert data):
	//   PUSH0 SLOAD        ; read slot 0
	//   PUSH0 MSTORE       ; mem[0..32] = observed slot 0 value
	//   PUSH2 0x1234 PUSH0 SSTORE ; overwrite slot 0 with 0x1234
	//   PUSH1 32 PUSH0 REVERT
	initRevert := []byte{
		0x5f, 0x54, // PUSH0, SLOAD
		0x5f, 0x52, // PUSH0, MSTORE
		0x61, 0x12, 0x34, 0x5f, 0x55, // PUSH2 0x1234, PUSH0, SSTORE
		0x60, 0x20, 0x5f, 0xfd, // PUSH1 32, PUSH0, REVERT
	}

	// (a1) CREATE2 onto storage-only account (balance=10, nonce=0, code=empty, slot0=0xdeadbeef) -> succeeds
	runCreate2Case("Case A1: CREATE2 onto storage-only account (bal=10) - initcode succeeds", initSuccess, 10, 0, nil, true)
	fmt.Println()

	// (a2) CREATE2 onto storage-only account (balance=0, nonce=0, code=empty, slot0=0xdeadbeef) -> succeeds
	runCreate2Case("Case A2: CREATE2 onto storage-only account (bal=0) - initcode succeeds", initSuccess, 0, 0, nil, true)
	fmt.Println()

	// (b1) CREATE2 onto storage-only account (balance=10) - initcode SSTOREs then REVERTs
	runCreate2Case("Case B1: CREATE2 onto storage-only account (bal=10) - initcode reverts", initRevert, 10, 0, nil, true)
	fmt.Println()

	// (b2) CREATE2 onto storage-only account (balance=0) - initcode SSTOREs then REVERTs
	runCreate2Case("Case B2: CREATE2 onto storage-only account (bal=0) - initcode reverts", initRevert, 0, 0, nil, true)
	fmt.Println()

	// (c) Control: EIP-684 still rejects nonce!=0 and code!=empty
	runCreate2Case("Control C1: CREATE2 onto nonce=1 account (EIP-684)", initSuccess, 0, 1, nil, false)
	fmt.Println()
	runCreate2Case("Control C2: CREATE2 onto code=0x00 account (EIP-684)", initSuccess, 0, 0, []byte{0x00}, false)
	fmt.Println()

	// (d) Direct tx-to-nil CREATE (evm.Create) onto storage-only account (bal=10)
	cfg := params.MergedTestChainConfig
	rules := cfg.Rules(big.NewInt(1), true, 1000)
	txTarget := crypto.CreateAddress(origin, 0)
	sdb, preRoot := setupPrestate(txTarget, 10, 0, nil, true, []byte{0x00})
	st, err := state.New(preRoot, sdb)
	if err != nil {
		panic(err)
	}
	st.Prepare(rules, origin, common.HexToAddress("0x2adc25665018aa1fe0e6bc666dac8fc2697ff9ba"), nil, vm.ActivePrecompiles(rules), nil)
	evm := newEVM(st, cfg)
	deployedCode, createdAddr, _, createErr := evm.Create(origin, initSuccess, vm.NewGasBudget(1_000_000, 0), uint256.NewInt(0))
	postRoot, err := st.Commit(rules, 1)
	if err != nil {
		panic(err)
	}
	stPost, _ := state.New(postRoot, sdb)
	fmt.Println("=== Case D: Top-level tx-to-nil evm.Create onto storage-only account (bal=10) ===")
	fmt.Printf("  target:            %s\n", txTarget.Hex())
	fmt.Printf("  evm.Create:        addr=%s err=%v deployedCode=0x%s\n", createdAddr.Hex(), createErr, hex.EncodeToString(deployedCode))
	fmt.Printf("  post-commit slots: slot0=%s slot1=%s nonce=%d\n",
		stPost.GetState(txTarget, slot0).Hex(), stPost.GetState(txTarget, slot1).Hex(), stPost.GetNonce(txTarget))
	fmt.Printf("  initcode saw pre-existing slot0? %v\n", bytes.Equal(deployedCode, preVal.Bytes()))

	fmt.Println()
	fmt.Println("=== Cross-client source verification notes ===")
	fmt.Println("  1. Collision predicate (EIP-7610 retirement flip):")
	fmt.Println("     - geth/besu/erigon/evm2(reth)/nethermind: check only nonce!=0 || code!=empty (ALLOW storage-only creation)")
	fmt.Println("     - ethrex: STILL checks self.has_code() || self.has_nonce() || self.has_storage in")
	fmt.Println("       vendor/ethrex/crates/vm/levm/src/account.rs:528-530 (called at execution_handlers.rs:152")
	fmt.Println("       and opcode_handlers/system.rs:1385) -> REJECTS with AddressAlreadyOccupied / push 0.")
	fmt.Println("  2. Pre-existing storage handling among the 5 allowing clients:")
	fmt.Println("     - geth: DOES NOT clear storage on CreateContract (core/vm/evm.go:612-619, core/state/statedb.go:731-737);")
	fmt.Println("       initcode SLOAD sees pre-existing 0xdeadbeef and committed storage retains it.")
	fmt.Println("     - besu: calls contract.clearStorage() (ContractCreationProcessor.java:169); initcode SLOAD sees 0,")
	fmt.Println("       revert restores via JournaledAccount/TransactionJournalV2, commit clears Bonsai trie.")
	fmt.Println("     - erigon: calls CreateAccount(addr, true) -> ownCreateContract hides storage (read_paths.go:31-33),")
	fmt.Println("       revert restores via resetObjectChange, commit wipes via Writer.CreateContract (rw_v3.go:874-883).")
	fmt.Println("     - nethermind: calls state.ClearStorage(addr) (EvmInstructions.Create.cs:357, TransactionProcessor.cs:2036);")
	fmt.Println("       initcode SLOAD sees 0, revert restores via RestoreStorageClear, commit clears storageWriteBatch.")
	fmt.Println("     - evm2/reth: calls mark_created_discarding_storage() (state/mod.rs:834); initcode & same-block SLOAD")
	fmt.Println("       see 0 (storage.rs:226, db/cache.rs:167), BUT BlockState/BundleState sets AccountStatus::InMemoryChange")
	fmt.Println("       (was_destroyed()==false -> wipe_storage=false at bundle_state.rs:621), leaving pre-existing DB slots unwiped!")
}
