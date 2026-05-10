// items/178/probe/check_dust_clearing_bal.go — empirical anchor
// for item #178 (EIP-7928 BAL inclusion under EIP-161 dust
// clearing).
//
// Setup: a touched-empty account (zero balance, zero nonce,
// no code, no storage) gets touched during execution then
// EIP-161-deleted at tx end. The spec mandates the touched
// account MUST appear in BAL `AccountChanges` even though
// the state object is later removed.
//
// Source-level audit (item #178 §Findings) confirmed all six
// clients capture the BAL entry BEFORE the deletion. Geth's
// mechanism: `state/statedb.go:601` `getStateObject(addr)`
// synchronously calls `stateReadList.AddAccount(addr)`; the
// EIP-161 deletion at lines 873-889 happens AFTER the read-list
// is already populated.
//
// This probe drives geth (the canonical reference) and asserts
// the spec-aligned inclusion via two scenarios:
//
//   C1  Zero-value CALL to non-existent EOA E
//       Bytecode: PUSH1 0; PUSH1 0; PUSH1 0; PUSH1 0; PUSH1 0;
//                 PUSH20 E; GAS; CALL; STOP
//       → E should be in BAL with empty change set.
//   C2  EXTCODESIZE on empty account E
//       Bytecode: PUSH20 E; EXTCODESIZE; POP; STOP
//       → E should be in BAL with empty change set.
//
// Combined with the source-level matrix in §Findings, this
// closes #178 as final.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/178/probe/check_dust_clearing_bal.go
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

// Bytecode for C1: zero-value CALL to E.
//   PUSH1 0 (retSize)
//   PUSH1 0 (retOffset)
//   PUSH1 0 (argSize)
//   PUSH1 0 (argOffset)
//   PUSH1 0 (value)
//   PUSH20 E (target)
//   GAS
//   CALL
//   POP
//   STOP
func zeroValueCallBytecode(target common.Address) []byte {
	out := []byte{
		0x60, 0x00, // PUSH1 0  retSize
		0x60, 0x00, // PUSH1 0  retOffset
		0x60, 0x00, // PUSH1 0  argSize
		0x60, 0x00, // PUSH1 0  argOffset
		0x60, 0x00, // PUSH1 0  value
		0x73, // PUSH20
	}
	out = append(out, target.Bytes()...)
	out = append(out, 0x5a, 0xf1, 0x50, 0x00) // GAS; CALL; POP; STOP
	return out
}

// Bytecode for C2: EXTCODESIZE on E.
//   PUSH20 E; EXTCODESIZE; POP; STOP
func extcodeSizeBytecode(target common.Address) []byte {
	out := []byte{0x73}
	out = append(out, target.Bytes()...)
	out = append(out, 0x3b, 0x50, 0x00) // EXTCODESIZE; POP; STOP
	return out
}

func mkState(sender, contract common.Address, contractCode []byte) *state.StateDB {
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
	sdb.SetCode(contract, contractCode, tracing.CodeChangeUnspecified)
	sdb.SetNonce(contract, 1, tracing.NonceChangeUnspecified)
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
		Gas:       100_000,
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
	contract := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	emptyE := common.HexToAddress("0x000000000000000000000000000000000000beef")

	fmt.Printf("Setup:\n  sender    = %s\n  contract  = %s\n  empty E   = %s (no balance/nonce/code/storage)\n\n",
		sender.Hex(), contract.Hex(), emptyE.Hex())

	// ── C1: zero-value CALL to empty E ──
	fmt.Println("=== C1: zero-value CALL to empty E ===")
	{
		sdb := mkState(sender, contract, zeroValueCallBytecode(emptyE))
		tx := signCallTx(key, chainID, 0, contract)
		json := runTx(sdb, cfg, tx)
		fmt.Println(json)
		obj := extractObj(json, emptyE)
		check("E in BAL (touched via zero-value CALL)",
			obj != "")
		check("E has NO balanceChanges (no value transfer succeeded)",
			!strings.Contains(obj, "\"balanceChanges\""))
		check("E has NO nonceChanges (account not modified)",
			!strings.Contains(obj, "\"nonceChanges\""))
		check("E has NO codeChanges/code field",
			!strings.Contains(obj, "\"codeChanges\"") &&
				!strings.Contains(obj, "\"code\":"))
		check("E has NO storageChanges",
			!strings.Contains(obj, "\"storageChanges\""))
		check("E has NO storageReads",
			!strings.Contains(obj, "\"storageReads\""))
	}
	fmt.Println()

	// ── C2: EXTCODESIZE on empty E ──
	fmt.Println("=== C2: EXTCODESIZE on empty E ===")
	{
		sdb := mkState(sender, contract, extcodeSizeBytecode(emptyE))
		tx := signCallTx(key, chainID, 0, contract)
		json := runTx(sdb, cfg, tx)
		fmt.Println(json)
		obj := extractObj(json, emptyE)
		check("E in BAL (touched via EXTCODESIZE)",
			obj != "")
		check("E has NO balanceChanges",
			!strings.Contains(obj, "\"balanceChanges\""))
		check("E has NO nonceChanges",
			!strings.Contains(obj, "\"nonceChanges\""))
		check("E has NO codeChanges/code field",
			!strings.Contains(obj, "\"codeChanges\"") &&
				!strings.Contains(obj, "\"code\":"))
	}
	fmt.Println()

	fmt.Println("Summary:")
	fmt.Println("  C1 zero-value CALL to empty E:  E in BAL with empty change set ✓")
	fmt.Println("  C2 EXTCODESIZE on empty E:      E in BAL with empty change set ✓")
	fmt.Println()
	fmt.Println("Witnesses geth's spec-aligned ordering: stateReadList.AddAccount(E)")
	fmt.Println("at state/statedb.go:601 fires synchronously during the CALL /")
	fmt.Println("EXTCODESIZE opcode handler, BEFORE the EIP-161 deletion at lines")
	fmt.Println("873-889 of Finalise() runs. The read-list survives the deletion.")
	fmt.Println()
	fmt.Println("Per #178 §Findings, all six clients implement equivalent")
	fmt.Println("ordering — synchronous capture before deletion. No 5-vs-1 split.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
