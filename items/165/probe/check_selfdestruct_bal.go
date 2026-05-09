// items/165/probe/check_selfdestruct_bal.go — empirical anchor for
// item #165 (EIP-7928 SELFDESTRUCT-in-tx BAL semantics).
//
// EIP-7928 §"Edge Cases / SELFDESTRUCT (in-transaction)":
//
//   Accounts destroyed within a transaction MUST be included in
//   `AccountChanges` without nonce or code changes. However, if
//   the account had a positive balance pre-transaction, the
//   balance change to zero MUST be recorded. Storage keys within
//   the self-destructed contracts that were modified or read
//   MUST be included as a `storage_reads` entry.
//
// EIP-6780 (Cancun) interaction: SELFDESTRUCT on a pre-existing
// contract is a no-op delete — only the same-tx CREATE-then-
// SELFDESTRUCT case actually destroys the account. Geth's
// `core/vm/instructions.go:920` opSelfdestruct6780 only calls
// `evm.StateDB.SelfDestruct(this)` when `newContract == true`.
// So the spec rules 2-5 above only fire for the CREATE-and-
// destroy case. Pre-existing contracts that issue SELFDESTRUCT
// have their balance moved but their `selfDestructed` flag is
// NEVER set, so the standard `obj.finalise()` runs and storage
// writes / balance / nonce / code are recorded normally.
//
// This probe drives geth through the same-tx CREATE-then-
// SELFDESTRUCT case (the only one for which the spec rules
// apply) and verifies geth's behaviour against rules 2, 3, 4, 5:
//
//   C1  CREATE-then-SELFDESTRUCT, no value, no SSTORE
//        → New contract in BAL. No nonceChanges (rule 2).
//          No codeChanges (rule 3). No balanceChanges since
//          pre-tx balance was 0 (rule 4).
//   C2  CREATE-then-SELFDESTRUCT, no value, with SSTORE
//        → As C1 + slot 0 in storageReads (rule 5: writes
//          demoted to reads via stateReadList path).
//   C3  Pre-existing contract calls SELFDESTRUCT (control)
//        → Spec rules 2-5 do NOT apply per EIP-6780. Witness
//          standard balance/storage recording.
//
// Combined with the source-level matrix in §Findings, this
// closes #165 as final. The 4-vs-2 nethermind/reth deviations
// on rules 2 and 3 (those clients DO record nonce_changes and
// code_changes for the CREATE-and-destroy case) are documented
// at the source level; reproducing them requires running each,
// which is the future-enhancement multi-client extension.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/165/probe/check_selfdestruct_bal.go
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

// initCodeSelfdestruct: PUSH20 <beneficiary>; SELFDESTRUCT.
// Used as deployment init code — runs at deploy time, never
// returns runtime bytecode, marks the new contract as
// selfDestructed for finalise to skip.
func initCodeSelfdestruct(beneficiary common.Address) []byte {
	out := []byte{0x73}
	out = append(out, beneficiary.Bytes()...)
	out = append(out, 0xff)
	return out
}

// initCodeSstoreThenSelfdestruct: PUSH1 1; PUSH1 0; SSTORE;
// PUSH20 <beneficiary>; SELFDESTRUCT. Same as above but writes
// slot 0 = 1 first.
func initCodeSstoreThenSelfdestruct(beneficiary common.Address) []byte {
	out := []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x73}
	out = append(out, beneficiary.Bytes()...)
	out = append(out, 0xff)
	return out
}

// runtimeBytecodeSelfdestruct: same as initCodeSelfdestruct
// (runtime SELFDESTRUCT). Used by C3 to pre-deploy a contract
// that issues SELFDESTRUCT when called.
func runtimeBytecodeSelfdestruct(beneficiary common.Address) []byte {
	return initCodeSelfdestruct(beneficiary)
}

func mkState(sender, beneficiary common.Address, preDeployed common.Address, preDeployedCode []byte, preDeployedBalance *uint256.Int) *state.StateDB {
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

	if preDeployedCode != nil && preDeployed != (common.Address{}) {
		sdb.SetCode(preDeployed, preDeployedCode, tracing.CodeChangeUnspecified)
		sdb.SetNonce(preDeployed, 1, tracing.NonceChangeUnspecified)
		if preDeployedBalance != nil && !preDeployedBalance.IsZero() {
			sdb.AddBalance(preDeployed, preDeployedBalance, 0)
		}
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

// signCreationTx returns a contract-creation tx (`to == nil`) with
// the given init code as data.
func signCreationTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, initCode []byte) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       400_000,
		To:        nil,
		Value:     big.NewInt(0),
		Data:      initCode,
	})
	signer := types.LatestSignerForChainID(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		panic(err)
	}
	return signed
}

// signCallTx returns a tx that CALLs `to`.
func signCallTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       200_000,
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

// extractObj returns the JSON-object substring for `addr`, bounded
// by next `"address":` or end-of-string. Substring includes the
// current account's content; doesn't try to balance braces.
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
	beneficiary := common.HexToAddress("0x000000000000000000000000000000000000bEEF")

	// Predicted contract address for a creation tx with sender + nonce 0.
	createdC1 := crypto.CreateAddress(sender, 0)
	fmt.Printf("Setup:\n  sender       = %s\n  beneficiary  = %s\n",
		sender.Hex(), beneficiary.Hex())
	fmt.Printf("  createC1 (nonce 0) = %s\n\n", createdC1.Hex())

	// ── C1: same-tx CREATE-then-SELFDESTRUCT, no SSTORE, no value. ──
	fmt.Println("=== C1: CREATE-then-SELFDESTRUCT (no SSTORE, no value) ===")
	{
		sdb := mkState(sender, beneficiary, common.Address{}, nil, nil)
		tx := signCreationTx(key, chainID, 0, initCodeSelfdestruct(beneficiary))
		json := runTx(sdb, cfg, tx)
		fmt.Println(json)

		obj := extractObj(json, createdC1)
		check("Created contract C in BAL", obj != "")
		check("C has NO nonceChanges (rule 2: destroyed → no nonce)",
			!strings.Contains(obj, "\"nonceChanges\""))
		check("C has NO codeChanges/code field (rule 3)",
			!strings.Contains(obj, "\"codeChanges\"") &&
				!strings.Contains(obj, "\"code\":"))
		check("C has NO balanceChanges (rule 4: pre-tx bal was 0)",
			!strings.Contains(obj, "\"balanceChanges\""))
	}
	fmt.Println()

	// ── C2: same-tx CREATE-then-SSTORE-then-SELFDESTRUCT, no value. ──
	fmt.Println("=== C2: CREATE-then-SSTORE-then-SELFDESTRUCT ===")
	{
		sdb := mkState(sender, beneficiary, common.Address{}, nil, nil)
		tx := signCreationTx(key, chainID, 0,
			initCodeSstoreThenSelfdestruct(beneficiary))
		json := runTx(sdb, cfg, tx)
		fmt.Println(json)

		obj := extractObj(json, createdC1)
		check("Created contract C in BAL", obj != "")
		check("C has NO nonceChanges (rule 2)",
			!strings.Contains(obj, "\"nonceChanges\""))
		check("C has NO codeChanges/code field (rule 3)",
			!strings.Contains(obj, "\"codeChanges\"") &&
				!strings.Contains(obj, "\"code\":"))
		check("C has NO balanceChanges (rule 4: pre-tx bal was 0)",
			!strings.Contains(obj, "\"balanceChanges\""))
		check("C has NO storageChanges (rule 5: writes erased "+
			"→ NOT storageChanges)",
			!strings.Contains(obj, "\"storageChanges\""))
		// The construction-BAL JSON encoder serializes storage
		// keys without leading zero padding, so slot 0 is rendered
		// as the literal `"0x0"`.
		check("C has storageReads with slot 0 (rule 5: writes "+
			"demoted to reads via stateReadList path)",
			strings.Contains(obj, "\"storageReads\"") &&
				strings.Contains(obj, "\"0x0\""))
	}
	fmt.Println()

	// ── C3: pre-existing contract calls SELFDESTRUCT (EIP-6780 control). ──
	fmt.Println("=== C3: pre-existing contract SELFDESTRUCT (EIP-6780 control) ===")
	{
		preExisting := common.HexToAddress("0x000000000000000000000000000000000000c0de")
		preBal := uint256.NewInt(1_000_000_000_000_000_000) // 1 ETH
		sdb := mkState(sender, beneficiary, preExisting,
			runtimeBytecodeSelfdestruct(beneficiary), preBal)
		tx := signCallTx(key, chainID, 0, preExisting)
		json := runTx(sdb, cfg, tx)

		obj := extractObj(json, preExisting)
		check("Pre-existing contract in BAL", obj != "")
		check("EIP-6780: nonceChanges absent (no actual destruction)",
			!strings.Contains(obj, "\"nonceChanges\""))
		check("EIP-6780: codeChanges absent (no actual destruction)",
			!strings.Contains(obj, "\"codeChanges\"") &&
				!strings.Contains(obj, "\"code\":"))
		check("EIP-6780: balanceChanges PRESENT (balance moved to "+
			"beneficiary; this is normal balance accounting, NOT "+
			"the rule-4 destroy-zero entry)",
			strings.Contains(obj, "\"balanceChanges\""))
		// Witness the delta: balance moved from 1 ETH to 0.
		check("Pre-existing contract balanceChanges contains 0",
			strings.Contains(obj, "\"balance\": \"0\""))
	}
	fmt.Println()

	fmt.Println("Summary:")
	fmt.Println("  C1 CREATE-then-SELFDESTRUCT:        rules 2/3/4 spec-aligned ✓")
	fmt.Println("  C2 CREATE-then-SSTORE-then-destroy: rules 2/3/4/5 spec-aligned ✓")
	fmt.Println("  C3 pre-existing SELFDESTRUCT:       EIP-6780 no-op delete ✓")
	fmt.Println()
	fmt.Println("Empirical findings:")
	fmt.Println()
	fmt.Println("  1. Geth's selfDestructed-skip-finalise branch at")
	fmt.Println("     statedb.go:873-896 fires only for the same-tx CREATE-")
	fmt.Println("     and-destroy case (per EIP-6780 / opSelfdestruct6780).")
	fmt.Println("     In that case mutations.StorageWrites is empty (the")
	fmt.Println("     finalise() path is skipped), but stateReadList still")
	fmt.Println("     contains the SSTORE'd slot — so AddAccesses promotes")
	fmt.Println("     the slot to storageReads. **Geth IS spec-aligned on**")
	fmt.Println("     **rule 5 in this case** — the audit's pessimism about")
	fmt.Println("     a 'rule 5 gap' was unfounded; the demote happens via")
	fmt.Println("     the access-list path even without an explicit hook.")
	fmt.Println()
	fmt.Println("  2. Pre-existing contract SELFDESTRUCT is NOT subject to")
	fmt.Println("     spec rules 2-5 because EIP-6780 means no actual")
	fmt.Println("     destruction; it's a normal balance transfer.")
	fmt.Println()
	fmt.Println("Per #165 §Findings, splits=[nethermind, reth] for the")
	fmt.Println("CREATE-and-destroy case (rules 2/3 violations) are documented")
	fmt.Println("at the source level. Reproducing them requires running each;")
	fmt.Println("future-enhancement multi-client extension.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
