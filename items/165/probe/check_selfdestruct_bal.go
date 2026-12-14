// items/165/probe/check_selfdestruct_bal.go — empirical anchor for
// item #165 (EIP-7928 + EIP-8246 SELFDESTRUCT-in-tx BAL semantics).
//
// Updated 2026-12-13 for go-ethereum v1.17.11-40-gd8087aba2 (Amsterdam
// with EIP-7928 + EIP-8037 + EIP-8246). Preserves original C1–C3 checks
// from 2026-05-09 and adds C4–C6 covering EIP-8246 balance preservation
// and deployed-runtime-code same-tx destruction.
//
// EIP-7928 §"Edge Cases / SELFDESTRUCT (in-transaction)" (Dec 2026):
//
//   Accounts created within a transaction whose SELFDESTRUCT in that
//   same transaction is not reverted MUST be included in
//   `AccountChanges`. Their balance, nonce and code after transaction
//   finalization are compared with their pre-transaction values. Fields
//   that differ MUST be recorded, and unchanged fields MUST NOT be
//   recorded. Storage keys read or modified in those accounts count as
//   reads for the transaction and MUST be included in `storage_reads`,
//   unless the key has a recorded storage change at any index, in which
//   case it appears only in `storage_changes`.
//
// EIP-8246 (Amsterdam):
//
//   Same-tx SELFDESTRUCT no longer burns ETH: balance is preserved at
//   tx finalization while nonce is reset to 0, code is cleared, and
//   all storage is cleared. Accounts left with zero balance are still
//   deleted via EIP-161.
//
// Cases verified against geth:
//
//   C1  CREATE-then-SELFDESTRUCT (initcode), 0 value, no SSTORE
//        → C in BAL; no nonce/code/balance/storage changes.
//   C2  CREATE-then-SSTORE-then-SELFDESTRUCT (initcode), 0 value
//        → As C1 + slot 0 in storageReads (not storageChanges).
//   C3  Pre-existing contract calls SELFDESTRUCT (EIP-6780 control)
//        → No destruction; normal balance transfer (balanceChanges=[0]).
//   C4  EIP-8246: CREATE with value=100 + SELFDESTRUCT(self)
//        → Balance preserved (100 != pre-tx 0): balanceChanges=[100],
//          no nonceChanges, no codeChanges.
//   C5  EIP-8246: Pre-funded (77 wei) CREATE (value=0) + SELFDESTRUCT(self)
//        → Balance preserved (77 == pre-tx 77): C in BAL with NO
//          balanceChanges, NO nonceChanges, NO codeChanges.
//   C6  Factory CREATE deploys runtime code R, then same-tx CALLs C
//       which executes SSTORE(0,1) + SELFDESTRUCT(beneficiary)
//        → SetNonce + SetCode both ran, then cleared at finalization:
//          C in BAL, NO nonceChanges, NO codeChanges, NO storageChanges,
//          slot 0 in storageReads.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/165/probe/check_selfdestruct_bal.go
package main

import (
	"context"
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

// initCodeSelfdestruct: PUSH20 <beneficiary>; SELFDESTRUCT.
func initCodeSelfdestruct(beneficiary common.Address) []byte {
	out := []byte{0x73}
	out = append(out, beneficiary.Bytes()...)
	out = append(out, 0xff)
	return out
}

// initCodeSelfdestructToSelf: ADDRESS; SELFDESTRUCT.
func initCodeSelfdestructToSelf() []byte {
	return []byte{0x30, 0xff}
}

// initCodeSstoreThenSelfdestruct: PUSH1 1; PUSH1 0; SSTORE;
// PUSH20 <beneficiary>; SELFDESTRUCT.
func initCodeSstoreThenSelfdestruct(beneficiary common.Address) []byte {
	out := []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x73}
	out = append(out, beneficiary.Bytes()...)
	out = append(out, 0xff)
	return out
}

// initCodeDeployRuntime wraps runtimeCode (<= 32 bytes) in initcode that
// deploys runtimeCode as contract bytecode.
func initCodeDeployRuntime(runtimeCode []byte) []byte {
	n := len(runtimeCode)
	if n == 0 || n > 32 {
		panic("runtimeCode must be 1..32 bytes")
	}
	pushOp := byte(0x5f + n) // PUSH1..PUSH32
	offset := byte(32 - n)
	out := []byte{pushOp}
	out = append(out, runtimeCode...)
	out = append(out,
		0x60, 0x00, // PUSH1 0
		0x52,       // MSTORE
		0x60, byte(n), // PUSH1 len
		0x60, offset,  // PUSH1 offset
		0xf3,       // RETURN
	)
	return out
}

// factoryCreateAndCallCode copies calldata to memory, executes CREATE(0, 0, calldatasize),
// then CALLs the created address with 0 value and empty input.
func factoryCreateAndCallCode() []byte {
	return []byte{
		0x36,       // CALLDATASIZE
		0x60, 0x00, // PUSH1 0
		0x60, 0x00, // PUSH1 0
		0x37,       // CALLDATACOPY
		0x36,       // CALLDATASIZE
		0x60, 0x00, // PUSH1 0
		0x60, 0x00, // PUSH1 0 (value)
		0xf0,       // CREATE -> [addrC]
		0x60, 0x00, // retSize
		0x60, 0x00, // retOffset
		0x60, 0x00, // argsSize
		0x60, 0x00, // argsOffset
		0x60, 0x00, // value
		0x85,       // DUP6 (addrC)
		0x5a,       // GAS
		0xf1,       // CALL
		0x00,       // STOP
	}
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

func mkState(
	cfg *params.ChainConfig,
	sender, beneficiary common.Address,
	extraAddr common.Address,
	extraCode []byte,
	extraBalance *uint256.Int,
	extraNonce uint64,
) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	bigBalance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(sender, bigBalance, 0)
	sdb.AddBalance(beneficiary, uint256.NewInt(0), 0)

	if extraAddr != (common.Address{}) {
		if extraCode != nil {
			sdb.SetCode(extraAddr, extraCode, tracing.CodeChangeUnspecified)
		}
		if extraNonce != 0 {
			sdb.SetNonce(extraAddr, extraNonce, tracing.NonceChangeUnspecified)
		}
		if extraBalance != nil && !extraBalance.IsZero() {
			sdb.AddBalance(extraAddr, extraBalance, 0)
		}
	}

	rules := cfg.Rules(big.NewInt(0), true, 1700000000)
	sdb.Finalise(rules)
	root, err := sdb.Commit(rules, 0)
	if err != nil {
		panic(err)
	}
	sdb2, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return sdb2
}

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig) *vm.EVM {
	now := uint64(1700000000)
	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		Coinbase:         common.HexToAddress("0x" + strings.Repeat("00", 19) + "01"),
		BlockNumber:      new(big.Int).SetUint64(1),
		Time:             now,
		Difficulty:       new(big.Int),
		GasLimit:         30_000_000,
		BaseFee:          new(big.Int).SetUint64(7),
		Random:           &common.Hash{},
		BlobBaseFee:      new(big.Int).SetUint64(1),
		CostPerStateByte: params.CostPerStateByte,
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func signCreationTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, value *big.Int, initCode []byte) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       1_000_000,
		To:        nil,
		Value:     value,
		Data:      initCode,
	})
	signer := types.LatestSignerForChainID(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		panic(err)
	}
	return signed
}

func signCallTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address, data []byte) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       1_000_000,
		To:        &to,
		Value:     big.NewInt(0),
		Data:      data,
	})
	signer := types.LatestSignerForChainID(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		panic(err)
	}
	return signed
}

func runTx(sdb *state.StateDB, cfg *params.ChainConfig, tx *types.Transaction) (*bal.BlockAccessList, *types.Receipt) {
	evm := makeEVM(sdb, cfg)
	gp := core.NewGasPool(30_000_000)
	now := uint64(1700000000)
	signer := types.MakeSigner(cfg, big.NewInt(1), now)
	msg, err := core.TransactionToMessage(tx, signer, big.NewInt(7))
	if err != nil {
		panic(err)
	}
	sdb.SetTxContext(tx.Hash(), 0, 1)
	receipt, cbal, err := core.ApplyTransactionWithEVM(
		context.Background(),
		msg, gp, sdb,
		big.NewInt(1), common.Hash{}, now,
		tx, evm,
	)
	if err != nil {
		panic(fmt.Errorf("apply error: %w", err))
	}
	return cbal.ToEncodingObj(), receipt
}

func findAccount(b *bal.BlockAccessList, addr common.Address) *bal.AccountAccess {
	for i := range *b {
		if (*b)[i].Address == addr {
			return &(*b)[i]
		}
	}
	return nil
}

func hasReadSlot(aa *bal.AccountAccess, slot uint64) bool {
	target := uint256.NewInt(slot)
	for _, s := range aa.StorageReads {
		if s.Cmp(target) == 0 {
			return true
		}
	}
	return false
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
	beneficiary := common.HexToAddress("0x000000000000000000000000000000000000bEEF")
	createdC1 := crypto.CreateAddress(sender, 0)

	fmt.Printf("Setup:\n  sender             = %s\n  beneficiary        = %s\n  createC1 (nonce 0) = %s\n\n",
		sender.Hex(), beneficiary.Hex(), createdC1.Hex())

	// ── C1: same-tx CREATE-then-SELFDESTRUCT (initcode), no SSTORE, no value. ──
	fmt.Println("=== C1: CREATE-then-SELFDESTRUCT (no SSTORE, no value) ===")
	{
		sdb := mkState(cfg, sender, beneficiary, common.Address{}, nil, nil, 0)
		tx := signCreationTx(key, chainID, 0, big.NewInt(0), initCodeSelfdestruct(beneficiary))
		b, rcpt := runTx(sdb, cfg, tx)
		fmt.Print(b.PrettyPrint())
		aa := findAccount(b, createdC1)
		check("Tx succeeded", rcpt.Status == types.ReceiptStatusSuccessful)
		check("Created contract C in BAL", aa != nil)
		if aa != nil {
			check("C has NO nonceChanges (rule 2)", len(aa.NonceChanges) == 0)
			check("C has NO codeChanges (rule 3)", len(aa.CodeChanges) == 0)
			check("C has NO balanceChanges (rule 4: pre-tx 0 == post-tx 0)", len(aa.BalanceChanges) == 0)
		}
	}
	fmt.Println()

	// ── C2: same-tx CREATE-then-SSTORE-then-SELFDESTRUCT (initcode), no value. ──
	fmt.Println("=== C2: CREATE-then-SSTORE-then-SELFDESTRUCT ===")
	{
		sdb := mkState(cfg, sender, beneficiary, common.Address{}, nil, nil, 0)
		tx := signCreationTx(key, chainID, 0, big.NewInt(0), initCodeSstoreThenSelfdestruct(beneficiary))
		b, rcpt := runTx(sdb, cfg, tx)
		fmt.Print(b.PrettyPrint())
		aa := findAccount(b, createdC1)
		check("Tx succeeded", rcpt.Status == types.ReceiptStatusSuccessful)
		check("Created contract C in BAL", aa != nil)
		if aa != nil {
			check("C has NO nonceChanges (rule 2)", len(aa.NonceChanges) == 0)
			check("C has NO codeChanges (rule 3)", len(aa.CodeChanges) == 0)
			check("C has NO balanceChanges (rule 4)", len(aa.BalanceChanges) == 0)
			check("C has NO storageChanges (rule 5)", len(aa.StorageChanges) == 0)
			check("C has storageReads with slot 0 (rule 5)", hasReadSlot(aa, 0))
		}
	}
	fmt.Println()

	// ── C3: pre-existing contract calls SELFDESTRUCT (EIP-6780 control). ──
	fmt.Println("=== C3: pre-existing contract SELFDESTRUCT (EIP-6780 control) ===")
	{
		preExisting := common.HexToAddress("0x000000000000000000000000000000000000c0de")
		preBal := uint256.NewInt(1_000_000_000_000_000_000)
		sdb := mkState(cfg, sender, beneficiary, preExisting, initCodeSelfdestruct(beneficiary), preBal, 1)
		tx := signCallTx(key, chainID, 0, preExisting, nil)
		b, rcpt := runTx(sdb, cfg, tx)
		aa := findAccount(b, preExisting)
		check("Tx succeeded", rcpt.Status == types.ReceiptStatusSuccessful)
		check("Pre-existing contract in BAL", aa != nil)
		if aa != nil {
			check("EIP-6780: nonceChanges absent", len(aa.NonceChanges) == 0)
			check("EIP-6780: codeChanges absent", len(aa.CodeChanges) == 0)
			check("EIP-6780: balanceChanges PRESENT with postBalance=0",
				len(aa.BalanceChanges) == 1 && aa.BalanceChanges[0].PostBalance.IsZero())
		}
	}
	fmt.Println()

	// ── C4: EIP-8246 CREATE with value=100 + SELFDESTRUCT(self). ──
	fmt.Println("=== C4: EIP-8246 CREATE(value=100) + SELFDESTRUCT(self) ===")
	{
		sdb := mkState(cfg, sender, beneficiary, common.Address{}, nil, nil, 0)
		tx := signCreationTx(key, chainID, 0, big.NewInt(100), initCodeSelfdestructToSelf())
		b, rcpt := runTx(sdb, cfg, tx)
		aa := findAccount(b, createdC1)
		check("Tx succeeded", rcpt.Status == types.ReceiptStatusSuccessful)
		check("C4 contract C in BAL", aa != nil)
		if aa != nil {
			check("C4 EIP-8246: balanceChanges=[(1, 100)] (balance preserved)",
				len(aa.BalanceChanges) == 1 && aa.BalanceChanges[0].PostBalance.Uint64() == 100)
			check("C4 NO nonceChanges", len(aa.NonceChanges) == 0)
			check("C4 NO codeChanges", len(aa.CodeChanges) == 0)
		}
	}
	fmt.Println()

	// ── C5: EIP-8246 pre-funded (77 wei) CREATE(value=0) + SELFDESTRUCT(self). ──
	fmt.Println("=== C5: EIP-8246 pre-funded(77) + CREATE(value=0) + SELFDESTRUCT(self) ===")
	{
		sdb := mkState(cfg, sender, beneficiary, createdC1, nil, uint256.NewInt(77), 0)
		tx := signCreationTx(key, chainID, 0, big.NewInt(0), initCodeSelfdestructToSelf())
		b, rcpt := runTx(sdb, cfg, tx)
		aa := findAccount(b, createdC1)
		check("Tx succeeded", rcpt.Status == types.ReceiptStatusSuccessful)
		check("C5 contract C in BAL", aa != nil)
		if aa != nil {
			check("C5 EIP-8246: NO balanceChanges (post 77 == pre 77)", len(aa.BalanceChanges) == 0)
			check("C5 NO nonceChanges", len(aa.NonceChanges) == 0)
			check("C5 NO codeChanges", len(aa.CodeChanges) == 0)
		}
	}
	fmt.Println()

	// ── C6: Factory CREATE deploys runtime code R, then same-tx CALLs C -> SSTORE(0,1)+SELFDESTRUCT. ──
	fmt.Println("=== C6: Factory deploys runtime code R, then same-tx SSTORE+SELFDESTRUCT ===")
	{
		factory := common.HexToAddress("0x000000000000000000000000000000000000FAC7")
		deployedC := crypto.CreateAddress(factory, 1)
		runtimeCode := initCodeSstoreThenSelfdestruct(beneficiary)
		initCode := initCodeDeployRuntime(runtimeCode)
		sdb := mkState(cfg, sender, beneficiary, factory, factoryCreateAndCallCode(), nil, 1)
		tx := signCallTx(key, chainID, 0, factory, initCode)
		b, rcpt := runTx(sdb, cfg, tx)
		aa := findAccount(b, deployedC)
		check("Tx succeeded", rcpt.Status == types.ReceiptStatusSuccessful)
		check("C6 deployed contract C in BAL", aa != nil)
		if aa != nil {
			check("C6 NO nonceChanges (SetNonce(1) cleared to 0)", len(aa.NonceChanges) == 0)
			check("C6 NO codeChanges (SetCode(R) cleared to empty)", len(aa.CodeChanges) == 0)
			check("C6 NO balanceChanges", len(aa.BalanceChanges) == 0)
			check("C6 NO storageChanges (erased write demoted)", len(aa.StorageChanges) == 0)
			check("C6 slot 0 in storageReads", hasReadSlot(aa, 0))
		}
	}
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
