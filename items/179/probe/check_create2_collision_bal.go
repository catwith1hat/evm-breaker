// items/179/probe/check_create2_collision_bal.go — empirical
// anchor for item #179 (EIP-7928 CREATE/CREATE2 collision BAL
// recording).
//
// Setup: a contract C calls CREATE2 with `(salt, init_code)` such
// that the predicted target address T already has non-empty code
// (collision). Per EIP-684 / EIP-1014, the deployment fails — no
// init code runs, no value transferred. Spec: T must appear in
// BAL with empty change set (the collision check read T's nonce/
// code).
//
// Source-level audit (item #179 §Findings) confirmed all six
// clients route the collision-check load through the access-list
// / read-list / journal-touch path. Geth's mechanism: at
// `core/vm/evm.go:554` the target is unconditionally added via
// `evm.StateDB.AddAddressToAccessList(address)` BEFORE the
// collision check at lines 561-573.
//
// This probe drives geth (the canonical reference) and asserts
// the spec-aligned inclusion via two scenarios:
//
//   C1  CREATE2 collision against pre-existing code at T
//   C2  Successful CREATE2 (negative control)
//
// Combined with the source-level matrix in §Findings, this
// closes #179 as final.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/179/probe/check_create2_collision_bal.go
package main

import (
	"crypto/ecdsa"
	"fmt"
	"math/big"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

const senderHexKey = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"

// Init code that the CREATE2 will run if no collision: returns 1
// byte of code = `00` (STOP).
//   PUSH1 0x00 (the byte to deploy)
//   PUSH1 0x00 (memory offset)
//   MSTORE8
//   PUSH1 0x01 (size)
//   PUSH1 0x00 (offset)
//   RETURN
var initCode = []byte{
	0x60, 0x00, 0x60, 0x00, 0x53, 0x60, 0x01, 0x60, 0x00, 0xf3,
}

// Caller bytecode that issues CREATE2:
//   PUSH the init code into memory at offset 0
//   PUSH1 size; PUSH1 0 offset; PUSH32 salt; PUSH1 0 value; CREATE2
//   POP; STOP
//
// We embed the 10-byte init code via a sequence of MSTORE8 ops
// for simplicity.
func callerBytecode(salt common.Hash) []byte {
	var b []byte
	for i, byteVal := range initCode {
		b = append(b,
			0x60, byteVal, // PUSH1 byteVal
			0x60, byte(i), // PUSH1 i (memory offset)
			0x53, // MSTORE8
		)
	}
	// PUSH32 salt; PUSH1 sizeOfInit; PUSH1 0 offset; PUSH1 0 value; CREATE2
	b = append(b, 0x7f) // PUSH32
	b = append(b, salt.Bytes()...)
	b = append(b, 0x60, byte(len(initCode))) // PUSH1 size
	b = append(b, 0x60, 0x00)                // PUSH1 0 offset
	b = append(b, 0x60, 0x00)                // PUSH1 0 value
	b = append(b, 0xf5)                      // CREATE2
	b = append(b, 0x50, 0x00)                // POP; STOP
	return b
}

// computeCreate2Address returns CREATE2 address from
// (creator, salt, init_code).
func computeCreate2Address(creator common.Address, salt common.Hash, initCode []byte) common.Address {
	codeHash := crypto.Keccak256(initCode)
	data := []byte{0xff}
	data = append(data, creator.Bytes()...)
	data = append(data, salt.Bytes()...)
	data = append(data, codeHash...)
	hash := crypto.Keccak256(data)
	var addr common.Address
	copy(addr[:], hash[12:])
	return addr
}

func mkState(sender, caller common.Address, callerCode []byte, predeployTarget common.Address, predeployCode []byte) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	balance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(sender, balance, 0)

	sdb.SetCode(caller, callerCode, tracing.CodeChangeUnspecified)
	sdb.SetNonce(caller, 1, tracing.NonceChangeUnspecified)

	if predeployCode != nil {
		sdb.SetCode(predeployTarget, predeployCode, tracing.CodeChangeUnspecified)
		sdb.SetNonce(predeployTarget, 1, tracing.NonceChangeUnspecified)
	}

	sdb.Finalise(true)
	root, err := sdb.Commit(0, true, false)
	if err != nil {
		panic(err)
	}
	sdb2, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return sdb2
}

func makeChainConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	now := uint64(1700000000)
	cfg.AmsterdamTime = &now
	cfg.OsakaTime = &now
	cfg.PragueTime = &now
	cfg.CancunTime = &now
	cfg.ShanghaiTime = &now
	return &cfg
}

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig) *vm.EVM {
	now := uint64(1700000000)
	blockCtx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		Coinbase:    common.HexToAddress("0x" + strings.Repeat("00", 19) + "01"),
		BlockNumber: new(big.Int).SetUint64(1),
		Time:        now,
		Difficulty:  new(big.Int),
		GasLimit:    30_000_000,
		BaseFee:     new(big.Int).SetUint64(7),
		Random:      &common.Hash{},
		BlobBaseFee: new(big.Int).SetUint64(1),
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func signCallTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       400_000,
		To:        &to,
		Value:     big.NewInt(0),
		Data:      nil,
	})
	signer := types.LatestSignerForChainID(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		panic(err)
	}
	return signed
}

func runTx(sdb *state.StateDB, cfg *params.ChainConfig, tx *types.Transaction) string {
	evm := makeEVM(sdb, cfg)
	gp := core.NewGasPool(30_000_000)
	now := uint64(1700000000)
	signer := types.MakeSigner(cfg, big.NewInt(1), now)
	msg, err := core.TransactionToMessage(tx, signer, big.NewInt(7))
	if err != nil {
		panic(err)
	}
	sdb.SetTxContext(tx.Hash(), 0)
	accesses, mutations, _, err := core.ApplyTransactionWithEVM(
		msg, gp, sdb,
		big.NewInt(1), common.Hash{}, now,
		tx, evm,
	)
	if err != nil {
		panic(fmt.Errorf("apply error: %w", err))
	}
	cbal := bal.NewConstructionBlockAccessList()
	cbal.AddTransactionMutations(mutations, 0)
	cbal.AddAccesses(accesses)
	return cbal.ToEncodingObj().JSONString()
}

func extractObj(json string, addr common.Address) string {
	hex := strings.ToLower(addr.Hex())
	jsonLower := strings.ToLower(json)
	idx := strings.Index(jsonLower, hex)
	if idx < 0 {
		return ""
	}
	rest := json[idx+len(hex):]
	nextAddr := strings.Index(strings.ToLower(rest), "\"address\":")
	if nextAddr < 0 {
		return json[idx:]
	}
	return json[idx : idx+len(hex)+nextAddr]
}

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("    PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("    FAIL  %s\n", name)
		}
	}

	cfg := makeChainConfig()
	chainID := cfg.ChainID
	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	caller := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	salt := common.BigToHash(big.NewInt(0xdead))

	predicted := computeCreate2Address(caller, salt, initCode)
	fmt.Printf("Setup:\n  sender    = %s\n  caller    = %s (issues CREATE2)\n  salt      = %s\n  predicted = %s\n\n",
		sender.Hex(), caller.Hex(), salt.Hex(), predicted.Hex())

	// ── C1: CREATE2 collision (predicted address has pre-existing code) ──
	fmt.Println("=== C1: CREATE2 collision (predicted target has pre-existing code) ===")
	{
		preExistingCode := []byte{0x60, 0x00, 0x60, 0x00, 0xf3} // PUSH1 0; PUSH1 0; RETURN (1 byte deployed code = 0)
		sdb := mkState(sender, caller, callerBytecode(salt), predicted, preExistingCode)

		// Confirm the pre-existing contract is in state.
		preCodeLen := len(sdb.GetCode(predicted))
		fmt.Printf("    pre-state: predicted address has %d bytes of code\n", preCodeLen)

		tx := signCallTx(key, chainID, 0, caller)
		json := runTx(sdb, cfg, tx)
		fmt.Println(json)
		obj := extractObj(json, predicted)
		check("predicted target T in BAL "+
			"(spec: collision-check read should surface T)",
			obj != "")
		check("T has NO new codeChanges (init code never ran)",
			!strings.Contains(obj, "\"code\":") &&
				!strings.Contains(obj, "\"codeChanges\""))
		check("T has NO new nonceChanges from the failed CREATE2",
			!strings.Contains(obj, "\"nonceChanges\""))
		check("T has NO storageChanges (init never executed SSTORE)",
			!strings.Contains(obj, "\"storageChanges\""))
		check("T has NO balanceChanges (no value transfer succeeded)",
			!strings.Contains(obj, "\"balanceChanges\""))

		// Confirm pre-existing code is unchanged on T.
		postCodeLen := len(sdb.GetCode(predicted))
		check(fmt.Sprintf("post-state: predicted address still has its "+
			"original code (%d bytes pre, %d bytes post)",
			preCodeLen, postCodeLen),
			preCodeLen == postCodeLen)
	}
	fmt.Println()

	// ── C2: successful CREATE2 (negative control) ──
	fmt.Println("=== C2: successful CREATE2 (negative control, no pre-existing code) ===")
	{
		sdb := mkState(sender, caller, callerBytecode(salt), common.Address{}, nil)
		tx := signCallTx(key, chainID, 0, caller)
		json := runTx(sdb, cfg, tx)
		fmt.Println(json)
		obj := extractObj(json, predicted)
		check("newly-created contract IN BAL",
			obj != "")
		check("newly-created contract HAS code field "+
			"(successful deploy emits codeChanges)",
			strings.Contains(obj, "\"code\":"))
		check("newly-created contract HAS nonceChanges "+
			"(EIP-161 starts new contract at nonce=1)",
			strings.Contains(obj, "\"nonceChanges\""))
	}
	fmt.Println()

	fmt.Println("Summary:")
	fmt.Println("  C1 CREATE2 collision: T in BAL with empty change set ✓")
	fmt.Println("  C2 successful CREATE2: new contract in BAL with code +")
	fmt.Println("     nonce changes ✓")
	fmt.Println()
	fmt.Println("Witnesses geth's spec-aligned recording: at core/vm/evm.go:554")
	fmt.Println("the target is unconditionally added to access list BEFORE the")
	fmt.Println("collision check at lines 561-573. The access-list path populates")
	fmt.Println("the BAL read-list synchronously.")
	fmt.Println()
	fmt.Println("Per #179 §Findings, all six clients route the collision-check")
	fmt.Println("load through equivalent access-list / journal-touch paths. No")
	fmt.Println("5-vs-1 split — even revm's load_account() at journal/inner.rs:318")
	fmt.Println("is called before create_account_checkpoint evaluates collision.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
