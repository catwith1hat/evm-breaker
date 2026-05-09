// items/166/probe/check_coinbase_in_bal.go — empirical anchor for
// item #166 (geth's BAL recorder includes the coinbase address even
// on transactions where the priority-fee-per-gas is zero, in
// violation of EIP-7928 §"Edge Cases / COINBASE": "A zero-value
// block reward MUST NOT trigger a balance change in the block
// access list and MUST NOT, by itself, cause the recipient
// address to be included.").
//
// The source-level audit (item #166) flagged the offending line at
// `vendor/go-ethereum/core/state_transition.go:719-727`:
//
//     // always read the coinbase account to include it in the BAL
//     // (TODO check this is actually part of the spec)
//     st.state.GetBalance(st.evm.Context.Coinbase)
//     st.state.AddBalance(st.evm.Context.Coinbase, fee, ...)
//
// The unconditional `GetBalance(coinbase)` at line 720 marks the
// coinbase as accessed in the journal regardless of whether the
// fee is zero, surfacing it in the BAL.
//
// This probe drives geth's `core.ApplyTransactionWithEVM` with two
// transactions and inspects the returned StateAccessList:
//
//   * C1: priority_fee_per_gas = 0 → coinbase still in BAL (bug)
//   * C2: priority_fee_per_gas = 1 → coinbase in BAL (legitimate;
//                                    has balance change)
//
// C1 is the witness of the spec violation: same code path that's
// supposed to skip-on-zero-fee per EIP-7928 actually records the
// coinbase regardless.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/166/probe/check_coinbase_in_bal.go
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
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

const senderHexKey = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"

func mkState(sender common.Address) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	// Pre-fund sender with a generous balance so the tx can pay base fee.
	balance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(sender, balance, 0)
	return sdb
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

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig, coinbase common.Address) *vm.EVM {
	now := uint64(1700000000)
	blockCtx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		Coinbase:    coinbase,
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

func signTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, tipCap, feeCap *big.Int) *types.Transaction {
	to := common.HexToAddress("0x" + strings.Repeat("00", 19) + "ff")
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: tipCap,
		GasFeeCap: feeCap,
		Gas:       21_000,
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

func balContainsAddress(bjson string, addr common.Address) bool {
	hexLower := strings.ToLower(addr.Hex())
	plainLower := strings.ToLower(strings.TrimPrefix(addr.Hex(), "0x"))
	js := strings.ToLower(bjson)
	return strings.Contains(js, hexLower) || strings.Contains(js, plainLower)
}

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}

	cfg := makeChainConfig()
	chainID := cfg.ChainID
	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	coinbase := common.HexToAddress("0x" + strings.Repeat("00", 19) + "01")

	// ── Scenario C1: priority_fee_per_gas = 0 ──
	sdb := mkState(sender)
	evm := makeEVM(sdb, cfg, coinbase)

	// GasFeeCap = base fee, GasTipCap = 0 → priority fee = 0.
	tx0 := signTx(key, chainID, 0, big.NewInt(0), big.NewInt(7))
	gp := core.NewGasPool(30_000_000)
	now := uint64(1700000000)
	signer := types.MakeSigner(cfg, big.NewInt(1), now)
	msg, err := core.TransactionToMessage(tx0, signer, big.NewInt(7))
	if err != nil {
		panic(err)
	}
	sdb.SetTxContext(tx0.Hash(), 0)
	accesses0, mutations0, _, err := core.ApplyTransactionWithEVM(
		msg, gp, sdb,
		big.NewInt(1), common.Hash{}, now,
		tx0, evm,
	)
	if err != nil {
		panic(fmt.Errorf("C1 apply error: %w", err))
	}

	cbal0 := bal.NewConstructionBlockAccessList()
	cbal0.AddTransactionMutations(mutations0, 0)
	cbal0.AddAccesses(accesses0)
	json0 := cbal0.ToEncodingObj().JSONString()

	fmt.Println("=== C1: priority_fee_per_gas = 0 ===")
	fmt.Println(json0)
	fmt.Println()

	hasCoinbase0 := balContainsAddress(json0, coinbase)
	hasSender0 := balContainsAddress(json0, sender)
	check(fmt.Sprintf("C1: sender %s in BAL (always; baseline)",
		sender.Hex()), hasSender0)
	check(fmt.Sprintf("C1: coinbase %s in BAL on zero-priority-fee — empirically witnesses item #166 spec violation",
		coinbase.Hex()), hasCoinbase0)

	// ── Scenario C2: priority_fee_per_gas = 1 (positive control) ──
	sdb2 := mkState(sender)
	evm2 := makeEVM(sdb2, cfg, coinbase)
	tx1 := signTx(key, chainID, 0, big.NewInt(1), big.NewInt(8))
	gp2 := core.NewGasPool(30_000_000)
	msg2, _ := core.TransactionToMessage(tx1, signer, big.NewInt(7))
	sdb2.SetTxContext(tx1.Hash(), 0)
	accesses2, mutations2, _, err := core.ApplyTransactionWithEVM(
		msg2, gp2, sdb2,
		big.NewInt(1), common.Hash{}, now,
		tx1, evm2,
	)
	if err != nil {
		panic(fmt.Errorf("C2 apply error: %w", err))
	}
	cbal2 := bal.NewConstructionBlockAccessList()
	cbal2.AddTransactionMutations(mutations2, 0)
	cbal2.AddAccesses(accesses2)
	json2 := cbal2.ToEncodingObj().JSONString()

	fmt.Println("=== C2: priority_fee_per_gas = 1 (positive control) ===")
	fmt.Println(json2)
	fmt.Println()

	hasCoinbase2 := balContainsAddress(json2, coinbase)
	check(fmt.Sprintf("C2: coinbase %s in BAL with priority_fee > 0 (legitimate; spec-required)",
		coinbase.Hex()), hasCoinbase2)

	if hasCoinbase0 {
		fmt.Println()
		fmt.Println("  Empirical: coinbase is in the BAL on a zero-priority-fee tx.")
		fmt.Println("  EIP-7928 §\"Edge Cases / COINBASE\" forbids this:")
		fmt.Println("    \"A zero-value block reward MUST NOT trigger a balance change")
		fmt.Println("    in the block access list and MUST NOT, by itself, cause the")
		fmt.Println("    recipient address to be included.\"")
		fmt.Println("  Source: vendor/go-ethereum/core/state_transition.go:720")
		fmt.Println("    `st.state.GetBalance(st.evm.Context.Coinbase)`")
		fmt.Println("    The unconditional read marks the coinbase as accessed in the journal,")
		fmt.Println("    regardless of fee. The TODO comment at line 719 acknowledges spec")
		fmt.Println("    uncertainty.")
		fmt.Println()
		fmt.Println("  Spec violation confirmed. Item #166 splits=[geth, besu, reth].")
	} else {
		fmt.Println()
		fmt.Println("  Empirical: coinbase is NOT in the BAL on a zero-priority-fee tx.")
		fmt.Println("  This refutes the source-level hypothesis; geth's BAL recorder")
		fmt.Println("  filters the coinbase by some mechanism (e.g., the access-list")
		fmt.Println("  add-then-remove dance, or the read not actually reaching the")
		fmt.Println("  recorder). Re-check the source.")
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
