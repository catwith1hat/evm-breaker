// items/188/probe/check_balance_overflow.go — empirical geth witness for
// item #188 (U256 balance addition overflow on CALL, CREATE/CREATE2,
// SELFDESTRUCT, EIP-4895 withdrawals, and EIP-1559 coinbase fee).
//
// Exercises geth (v1.17.11-40-gd8087aba2) at Prague/Osaka rules on six cases:
//
//   C1a  CALL value transfer: recipient.balance = 2^256 - 1, value = 5
//        -> wraps mod 2^256 to 4.
//   C1b  CALL value transfer (EIP-161 wrap-to-zero cascade):
//        recipient = (nonce=0, code=empty, balance=2^256 - 1), value = 1
//        -> wraps to 0 and EIP-161 deletes the account on Finalise.
//   C2a  CREATE onto pre-funded target: target.balance = 2^256 - 1, value = 7
//        -> wraps mod 2^256 to 6; contract exists with nonce = 1.
//   C2b  CREATE onto pre-funded target (wrap-to-zero): value = 1
//        -> wraps to 0; survives EIP-161 because nonce = 1.
//   C3a  SELFDESTRUCT (EIP-6780) onto 2^256 - 1 beneficiary:
//        contract.balance = 10, beneficiary.balance = 2^256 - 1
//        -> beneficiary wraps to 9; contract balance becomes 0.
//   C3b  SELFDESTRUCT (EIP-6780, EIP-161 wrap-to-zero cascade):
//        contract.balance = 1, beneficiary = (nonce=0, code=empty, balance=2^256 - 1)
//        -> beneficiary wraps to 0 and EIP-161 deletes the account.
//   C4   EIP-4895 Withdrawal onto 2^256 - 1 recipient: amount = 1 Gwei (10^9 wei)
//        -> wraps mod 2^256 to 999,999,999 wei.
//   C5a  Coinbase priority fee overflow: coinbase.balance = 2^256 - 1,
//        effectiveTip = 1 wei, gasUsed = 21000
//        -> coinbase wraps mod 2^256 to 20999 wei.
//   C5b  Sender gas refund overflow: sender starts with upfront gas budget
//        (800000 wei -> 0 after buyGas), receives 2^256 - 1 via SELFDESTRUCT
//        during execution, then leftover gas refund wraps sender.balance mod 2^256.
//   C6   Self-transfer (CALL to self with value = 2^256 - 1) and
//        self-beneficiary SELFDESTRUCT (EIP-6780, balance = 2^256 - 1)
//        -> no overflow; balance remains 2^256 - 1.
//
// Run from the go-ethereum vendor directory:
//
//   cd vendor/go-ethereum && go run ../../items/188/probe/check_balance_overflow.go
package main

import (
	"context"
	"crypto/ecdsa"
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

const (
	senderHexKey = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"
	blockTime    = uint64(1700000000)
)

var (
	u256Max = new(uint256.Int).SetAllOne() // 2^256 - 1
	bigBase = big.NewInt(7)
)

func pragueOsakaConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	now := blockTime
	cfg.ShanghaiTime = &now
	cfg.CancunTime = &now
	cfg.PragueTime = &now
	cfg.OsakaTime = &now
	cfg.AmsterdamTime = nil
	return &cfg
}

type accountSpec struct {
	addr    common.Address
	balance *uint256.Int
	nonce   uint64
	code    []byte
}

func mkState(cfg *params.ChainConfig, accounts []accountSpec) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	for _, a := range accounts {
		if a.balance != nil && !a.balance.IsZero() {
			sdb.AddBalance(a.addr, a.balance, tracing.BalanceChangeUnspecified)
		}
		if a.nonce != 0 {
			sdb.SetNonce(a.addr, a.nonce, tracing.NonceChangeUnspecified)
		}
		if len(a.code) > 0 {
			sdb.SetCode(a.addr, a.code, tracing.CodeChangeUnspecified)
		}
	}
	rules := cfg.Rules(big.NewInt(0), true, blockTime)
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

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig, coinbase common.Address) *vm.EVM {
	blockCtx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		Coinbase:    coinbase,
		BlockNumber: big.NewInt(1),
		Time:        blockTime,
		Difficulty:  new(big.Int),
		GasLimit:    30_000_000,
		BaseFee:     new(big.Int).Set(bigBase),
		Random:      &common.Hash{},
		BlobBaseFee: big.NewInt(1),
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func signTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to *common.Address, value *big.Int, tip *big.Int, feeCap *big.Int, gas uint64, data []byte) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: tip,
		GasFeeCap: feeCap,
		Gas:       gas,
		To:        to,
		Value:     value,
		Data:      data,
	})
	signer := types.LatestSignerForChainID(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		panic(err)
	}
	return signed
}

func applyTx(sdb *state.StateDB, cfg *params.ChainConfig, evm *vm.EVM, tx *types.Transaction) (*types.Receipt, error) {
	gp := core.NewGasPool(30_000_000)
	signer := types.MakeSigner(cfg, big.NewInt(1), blockTime)
	msg, err := core.TransactionToMessage(tx, signer, bigBase)
	if err != nil {
		return nil, err
	}
	sdb.SetTxContext(tx.Hash(), 0, 1)
	receipt, _, err := core.ApplyTransactionWithEVM(
		context.Background(),
		msg, gp, sdb,
		big.NewInt(1), common.Hash{}, blockTime,
		tx, evm,
	)
	return receipt, err
}

// buildSelfdestructCode builds: PUSH20 <beneficiary>; SELFDESTRUCT
func buildSelfdestructCode(beneficiary common.Address) []byte {
	code := make([]byte, 0, 22)
	code = append(code, 0x73) // PUSH20
	code = append(code, beneficiary.Bytes()...)
	code = append(code, 0xff) // SELFDESTRUCT
	return code
}

// buildInternalCreateCode builds a contract that executes:
//
//	PUSH1 0 (size=0); PUSH1 0 (offset=0); PUSH1 <val>; CREATE; POP; STOP
func buildInternalCreateCode(val byte) []byte {
	return []byte{
		0x60, 0x00, // PUSH1 0 (size)
		0x60, 0x00, // PUSH1 0 (offset)
		0x60, val, // PUSH1 val (endowment)
		0xf0, // CREATE
		0x50, // POP
		0x00, // STOP
	}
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

	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	coinbase := common.HexToAddress("0x000000000000000000000000000000000000c01b")
	recipient := common.HexToAddress("0x000000000000000000000000000000000000beef")
	factory := common.HexToAddress("0x000000000000000000000000000000000000fac1")
	sdContract := common.HexToAddress("0x0000000000000000000000000000000000005d01")
	selfCaller := common.HexToAddress("0x0000000000000000000000000000000000005e1f")

	oneEth := uint256.NewInt(1_000_000_000_000_000_000)
	cfg := pragueOsakaConfig()

	fmt.Printf("Item #188 geth balance-overflow probe (Prague/Osaka)\n")
	fmt.Printf("  sender    = %s\n", sender.Hex())
	fmt.Printf("  recipient = %s\n\n", recipient.Hex())

	// ── C1a: CALL value transfer overflow (2^256 - 1 + 5 -> 4) ──
	fmt.Println("=== C1a: CALL transfer onto 2^256 - 1 recipient (value = 5) ===")
	{
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: recipient, balance: u256Max},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &recipient, big.NewInt(5), big.NewInt(1), big.NewInt(8), 21_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotBal := sdb.GetBalance(recipient)
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check("recipient.balance wrapped mod 2^256 to 4", gotBal.Cmp(uint256.NewInt(4)) == 0)
		check("recipient exists after wrap to 4", sdb.Exist(recipient))
		fmt.Printf("  info: recipient.balance = %s (exists=%v)\n\n", gotBal.Dec(), sdb.Exist(recipient))
	}

	// ── C1b: CALL wrap-to-zero triggers EIP-161 account deletion ──
	fmt.Println("=== C1b: CALL transfer wrap-to-zero + EIP-161 deletion (value = 1) ===")
	{
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: recipient, balance: u256Max},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &recipient, big.NewInt(1), big.NewInt(1), big.NewInt(8), 21_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotBal := sdb.GetBalance(recipient)
		exists := sdb.Exist(recipient)
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check("recipient.balance wrapped mod 2^256 to 0", gotBal.IsZero())
		check("recipient deleted by EIP-161 on Finalise (exists == false)", !exists)
		fmt.Printf("  info: recipient.balance = %s (exists=%v)\n\n", gotBal.Dec(), exists)
	}

	// ── C2a: Internal CREATE onto pre-funded 2^256 - 1 target (value = 7) ──
	fmt.Println("=== C2a: CREATE onto pre-funded 2^256 - 1 target (value = 7) ===")
	{
		createdAddr := crypto.CreateAddress(factory, 1)
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: factory, balance: uint256.NewInt(100), nonce: 1, code: buildInternalCreateCode(7)},
			{addr: createdAddr, balance: u256Max, nonce: 0},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &factory, big.NewInt(0), big.NewInt(1), big.NewInt(8), 200_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotBal := sdb.GetBalance(createdAddr)
		gotNonce := sdb.GetNonce(createdAddr)
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check("created.balance wrapped mod 2^256 to 6", gotBal.Cmp(uint256.NewInt(6)) == 0)
		check("created.nonce == 1 (contract created)", gotNonce == 1)
		fmt.Printf("  info: created=%s balance=%s nonce=%d exists=%v\n\n",
			createdAddr.Hex(), gotBal.Dec(), gotNonce, sdb.Exist(createdAddr))
	}

	// ── C2b: Internal CREATE wrap-to-zero (value = 1) survives EIP-161 because nonce == 1 ──
	fmt.Println("=== C2b: CREATE wrap-to-zero (value = 1) — survives EIP-161 via nonce=1 ===")
	{
		createdAddr := crypto.CreateAddress(factory, 1)
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: factory, balance: uint256.NewInt(100), nonce: 1, code: buildInternalCreateCode(1)},
			{addr: createdAddr, balance: u256Max, nonce: 0},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &factory, big.NewInt(0), big.NewInt(1), big.NewInt(8), 200_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotBal := sdb.GetBalance(createdAddr)
		gotNonce := sdb.GetNonce(createdAddr)
		exists := sdb.Exist(createdAddr)
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check("created.balance wrapped mod 2^256 to 0", gotBal.IsZero())
		check("created exists with nonce == 1", exists && gotNonce == 1)
		fmt.Printf("  info: created=%s balance=%s nonce=%d exists=%v\n\n",
			createdAddr.Hex(), gotBal.Dec(), gotNonce, exists)
	}

	// ── C3a: SELFDESTRUCT (EIP-6780 SENDALL) onto 2^256 - 1 beneficiary (balance = 10) ──
	fmt.Println("=== C3a: SELFDESTRUCT (EIP-6780) onto 2^256 - 1 beneficiary (bal = 10) ===")
	{
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: sdContract, balance: uint256.NewInt(10), nonce: 1, code: buildSelfdestructCode(recipient)},
			{addr: recipient, balance: u256Max},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &sdContract, big.NewInt(0), big.NewInt(1), big.NewInt(8), 100_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotBen := sdb.GetBalance(recipient)
		gotSd := sdb.GetBalance(sdContract)
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check("beneficiary.balance wrapped mod 2^256 to 9", gotBen.Cmp(uint256.NewInt(9)) == 0)
		check("contract.balance swept to 0 (and contract preserved under EIP-6780)", gotSd.IsZero() && sdb.Exist(sdContract))
		fmt.Printf("  info: beneficiary.balance=%s contract.balance=%s contract.exists=%v\n\n",
			gotBen.Dec(), gotSd.Dec(), sdb.Exist(sdContract))
	}

	// ── C3b: SELFDESTRUCT wrap-to-zero deletes beneficiary via EIP-161 ──
	fmt.Println("=== C3b: SELFDESTRUCT wrap-to-zero + EIP-161 deletion (bal = 1) ===")
	{
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: sdContract, balance: uint256.NewInt(1), nonce: 1, code: buildSelfdestructCode(recipient)},
			{addr: recipient, balance: u256Max},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &sdContract, big.NewInt(0), big.NewInt(1), big.NewInt(8), 100_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotBen := sdb.GetBalance(recipient)
		existsBen := sdb.Exist(recipient)
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check("beneficiary.balance wrapped mod 2^256 to 0", gotBen.IsZero())
		check("beneficiary deleted by EIP-161 (exists == false)", !existsBen)
		fmt.Printf("  info: beneficiary.balance=%s exists=%v\n\n", gotBen.Dec(), existsBen)
	}

	// ── C4: EIP-4895 Withdrawal onto 2^256 - 1 recipient (amount = 1 Gwei) ──
	fmt.Println("=== C4: EIP-4895 Withdrawal onto 2^256 - 1 recipient (1 Gwei) ===")
	{
		sdb := mkState(cfg, []accountSpec{
			{addr: recipient, balance: u256Max},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		withdrawals := types.Withdrawals{
			{Index: 0, Validator: 0, Address: recipient, Amount: 1}, // 1 Gwei = 10^9 wei
		}
		core.ProcessWithdrawals(withdrawals, evm, 1, nil)
		gotBal := sdb.GetBalance(recipient)
		wantBal := uint256.NewInt(999_999_999)
		check("withdrawal wrapped recipient.balance mod 2^256 to 999999999", gotBal.Cmp(wantBal) == 0)
		fmt.Printf("  info: recipient.balance = %s (expected 999999999)\n\n", gotBal.Dec())
	}

	// ── C5a: Coinbase priority fee overflow (tip = 1 wei, gasUsed = 21000) ──
	fmt.Println("=== C5a: Coinbase priority fee overflow (tip=1, gasUsed=21000) ===")
	{
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: coinbase, balance: u256Max},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		// baseFee=7, tipCap=1, feeCap=8 -> effectiveTip=1, fee=21000 wei
		tx := signTx(key, cfg.ChainID, 0, &recipient, big.NewInt(0), big.NewInt(1), big.NewInt(8), 21_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotCb := sdb.GetBalance(coinbase)
		wantCb := uint256.NewInt(20_999)
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check("coinbase.balance wrapped mod 2^256 to 20999", gotCb.Cmp(wantCb) == 0)
		fmt.Printf("  info: coinbase.balance = %s (gasUsed=%d)\n\n", gotCb.Dec(), receipt.GasUsed)
	}

	// ── C5b: Sender gas refund overflow (sender credited to 2^256-1 mid-tx) ──
	fmt.Println("=== C5b: Sender gas refund overflow (sender reaches 2^256-1 mid-tx) ===")
	{
		// gasLimit=100_000, gasPrice=8 -> buyGas deducts 800_000 leaving sender at 0.
		// sdContract holds 2^256-1 and executes SELFDESTRUCT(sender) -> sender reaches 2^256-1.
		// Remaining gas refund = (100_000 - gasUsed) * 8 wraps sender.balance mod 2^256.
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: uint256.NewInt(800_000)},
			{addr: sdContract, balance: u256Max, nonce: 1, code: buildSelfdestructCode(sender)},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &sdContract, big.NewInt(0), big.NewInt(1), big.NewInt(8), 100_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotSender := sdb.GetBalance(sender)
		refundWei := (100_000 - receipt.GasUsed) * 8
		wantSender := uint256.NewInt(refundWei - 1) // (2^256 - 1 + refundWei) mod 2^256
		check("tx succeeded without error", err == nil && receipt.Status == types.ReceiptStatusSuccessful)
		check(fmt.Sprintf("sender.balance wrapped mod 2^256 to %d", refundWei-1), gotSender.Cmp(wantSender) == 0)
		fmt.Printf("  info: gasUsed=%d refundWei=%d sender.balance=%s\n\n", receipt.GasUsed, refundWei, gotSender.Dec())
	}

	// ── C6: Self-transfer (CALL to self) and self-beneficiary SELFDESTRUCT ──
	fmt.Println("=== C6: Self-transfer (CALL self, value=2^256-1) & SELFDESTRUCT(self) ===")
	{
		// Exact bytecode with correct JUMPDEST offset:
		// 0: 34          CALLVALUE
		// 1: 60 13       PUSH1 19
		// 3: 57          JUMPI
		// 4: 60 00       PUSH1 0 (retSize)
		// 6: 60 00       PUSH1 0 (retOffset)
		// 8: 60 00       PUSH1 0 (argsSize)
		// 10: 60 00      PUSH1 0 (argsOffset)
		// 12: 47         SELFBALANCE
		// 13: 30         ADDRESS
		// 14: 61 c3 50   PUSH2 50000
		// 17: f1         CALL
		// 18: 50         POP
		// 19: 5b         JUMPDEST
		// 20: 00         STOP
		selfCallCode := []byte{
			0x34, 0x60, 0x13, 0x57,
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00,
			0x47, 0x30, 0x61, 0xc3, 0x50, 0xf1, 0x50,
			0x5b, 0x00,
		}
		sdb := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: selfCaller, balance: u256Max, nonce: 1, code: selfCallCode},
		})
		evm := makeEVM(sdb, cfg, coinbase)
		tx := signTx(key, cfg.ChainID, 0, &selfCaller, big.NewInt(0), big.NewInt(1), big.NewInt(8), 200_000, nil)
		receipt, err := applyTx(sdb, cfg, evm, tx)
		gotBal := sdb.GetBalance(selfCaller)
		check("self-CALL (value=2^256-1) succeeded without overflow", err == nil && receipt.Status == types.ReceiptStatusSuccessful && gotBal.Cmp(u256Max) == 0)

		sdb2 := mkState(cfg, []accountSpec{
			{addr: sender, balance: oneEth},
			{addr: sdContract, balance: u256Max, nonce: 1, code: buildSelfdestructCode(sdContract)},
		})
		evm2 := makeEVM(sdb2, cfg, coinbase)
		tx2 := signTx(key, cfg.ChainID, 0, &sdContract, big.NewInt(0), big.NewInt(1), big.NewInt(8), 100_000, nil)
		receipt2, err2 := applyTx(sdb2, cfg, evm2, tx2)
		gotSdBal := sdb2.GetBalance(sdContract)
		check("self-SELFDESTRUCT (EIP-6780, bal=2^256-1) succeeded without overflow", err2 == nil && receipt2.Status == types.ReceiptStatusSuccessful && gotSdBal.Cmp(u256Max) == 0)
		fmt.Printf("  info: selfCaller.balance == 2^256-1: %v, selfDestruct.balance == 2^256-1: %v\n\n",
			gotBal.Cmp(u256Max) == 0, gotSdBal.Cmp(u256Max) == 0)
	}

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
