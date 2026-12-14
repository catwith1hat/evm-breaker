// items/196/probe/check_state_and_gating_edges.go — empirical go-ethereum witness
// for item #196 (same-block remove/recreate storage, EIP-7702 is_empty, precompile
// bytecode inspection, RIPEMD-160 nested-revert touch, pre-Prague 0xef0100 gating,
// and pre-Bogota 0xef0101 / SETSELFDELEGATE gating).
//
// Exercises vendor/go-ethereum (v1.17.11-40-gd8087aba2) live across six groups:
//
//   P1a  Same-block Tx1 CREATE2+SSTORE(0,0xdead)+SELFDESTRUCT -> Tx2 CREATE2 at
//        same address: SLOAD(0)==0, write-back SSTORE(0,0xdead) persists across Commit.
//   P1b  Synthetic EIP-161 empty account with residual storage (nonce=0, bal=0,
//        code="", slot0=0xbeef) touched at Prague MPT -> geth Commit returns
//        "unexpected storage wiping" error (statedb.go:1321-1323).
//   P2   EIP-7702 value-CALL to delegated EOA pointing to absent/empty delegate
//        at Prague & Amsterdam -> NO 25,000 CALL_NEW_ACCOUNT_GAS / NO EIP-8037
//        NEW_ACCOUNT state gas charged.
//   P3a  Precompile 0x04 (IDENTITY) holding 10-byte bytecode in synthetic state:
//        EXTCODESIZE==10, EXTCODECOPY==exact bytes, EXTCODEHASH==keccak256(code),
//        while STATICCALL(0x04, "hello") runs IDENTITY precompile ("hello").
//   P3b  Zero-value CALL to absent precompile 0x02 (SHA256) -> !Exist(0x02).
//   P4a  RIPEMD-160 (0x03) pre-existing empty + 2-level nested revert -> deleted.
//   P4b  RIPEMD-160 (0x03) pre-existing empty + Sub1{CALL(0x03,0);REVERT} then
//        Sub2{CALL(0x03,1);REVERT} -> deleted (contrasts Erigon).
//   P4c  RIPEMD-160 (0x03) pre-existing empty + Sub1{CALL(0x03,1);REVERT} only
//        -> kept (contrasts evm2/reth).
//   P4d  RIPEMD-160 (0x03) pre-existing empty + reverted zero-balance
//        SELFDESTRUCT(0x03) -> deleted (contrasts Nethermind).
//   P4e  RIPEMD-160 (0x03) absent in pre-state + nested revert -> stays absent.
//   P5a-d Cancun (pre-Prague) with 0xef0100||target: sender rejected (ErrSenderNoEOA),
//        CALL halts on 0xef (returns 0), top-level tx.to halts with ErrInvalidOpCode,
//        type-4 SetCodeTx rejected with ErrTxTypeNotSupported (contrasts ethrex).
//   P5e  Prague control: 0xef0100 sender accepted and CALL executes target (0x42).
//   P6a-c Prague, Osaka, and Amsterdam (pre-Bogota) with EIP-7851 0xef0101||target
//        and SETSELFDELEGATE (0xa7): CALL halts on 0xef, sender rejected, 0xa7
//        halts with ErrInvalidOpCode.
//   P6d  Bogota control: CALL follows 0xef0101 (0x42), sender still rejected,
//        SETSELFDELEGATE succeeds and writes 0xef0101||target.
//
// Run from the go-ethereum vendor directory:
//
//   cd vendor/go-ethereum && go run ../../items/196/probe/check_state_and_gating_edges.go
package main

import (
	"bytes"
	"errors"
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
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

const (
	senderHexKey1 = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"
	senderHexKey2 = "4f3edf983ac636a65a842ce7c78d9aa706d3b113bce9c46f30d7d21715b23b1d"
	blockTime     = uint64(1700000000)
)

var (
	bigBase    = big.NewInt(7)
	oneEth     = uint256.NewInt(1_000_000_000_000_000_000)
	coinbase   = common.HexToAddress("0x000000000000000000000000000000000000c01b")
	ripemdAddr = common.BytesToAddress([]byte{0x03})
	identAddr  = common.BytesToAddress([]byte{0x04})
	sha256Addr = common.BytesToAddress([]byte{0x02})
)

func forkConfig(prague, osaka, amsterdam, bogota bool) *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	now := blockTime
	cfg.ShanghaiTime = &now
	cfg.CancunTime = &now
	if prague {
		cfg.PragueTime = &now
	} else {
		cfg.PragueTime = nil
	}
	if osaka {
		cfg.OsakaTime = &now
	} else {
		cfg.OsakaTime = nil
	}
	if amsterdam {
		cfg.AmsterdamTime = &now
	} else {
		cfg.AmsterdamTime = nil
	}
	if bogota {
		cfg.BogotaTime = &now
	} else {
		cfg.BogotaTime = nil
	}
	return &cfg
}

type accountSpec struct {
	addr         common.Address
	balance      *uint256.Int
	nonce        uint64
	code         []byte
	storage      map[common.Hash]common.Hash
	forcePresent bool // create account even if empty (uses pre-EIP-158 genesis commit)
}

func mkState(accounts []accountSpec) (*state.StateDB, state.Database) {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	for _, a := range accounts {
		if a.forcePresent {
			sdb.CreateAccount(a.addr)
		}
		if a.balance != nil && !a.balance.IsZero() {
			sdb.AddBalance(a.addr, a.balance, tracing.BalanceChangeUnspecified)
		}
		if a.nonce != 0 {
			sdb.SetNonce(a.addr, a.nonce, tracing.NonceChangeUnspecified)
		}
		if len(a.code) > 0 {
			sdb.SetCode(a.addr, a.code, tracing.CodeChangeUnspecified)
		}
		for k, v := range a.storage {
			sdb.SetState(a.addr, k, v)
		}
	}
	// Commit block 0 with pre-EIP-158 rules so forcePresent empty accounts survive into block 1.
	genesisRules := params.Rules{}
	sdb.Finalise(genesisRules)
	root, err := sdb.Commit(genesisRules, 0)
	if err != nil {
		panic(err)
	}
	sdb2, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return sdb2, db
}

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig) *vm.EVM {
	blockCtx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		Coinbase:         coinbase,
		BlockNumber:      big.NewInt(1),
		Time:             blockTime,
		Difficulty:       new(big.Int),
		GasLimit:         30_000_000,
		BaseFee:          new(big.Int).Set(bigBase),
		Random:           &common.Hash{},
		BlobBaseFee:      big.NewInt(1),
		CostPerStateByte: params.CostPerStateByte,
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func runMsg(sdb *state.StateDB, cfg *params.ChainConfig, msg *core.Message, txIdx int) (*core.ExecutionResult, error) {
	evm := makeEVM(sdb, cfg)
	gp := core.NewGasPool(30_000_000)
	rules := cfg.Rules(big.NewInt(1), true, blockTime)
	sdb.SetTxContext(common.BigToHash(big.NewInt(int64(txIdx+1))), txIdx, uint32(txIdx+1))
	res, err := core.ApplyMessage(evm, msg, gp)
	if err == nil {
		sdb.Finalise(rules)
	}
	return res, err
}

func baseMsg(from common.Address, to *common.Address, nonce uint64, value *big.Int, gas uint64, data []byte) *core.Message {
	val256 := new(uint256.Int)
	if value != nil {
		val256.SetFromBig(value)
	}
	base256 := uint256.MustFromBig(bigBase)
	return &core.Message{
		From:      from,
		To:        to,
		Nonce:     nonce,
		Value:     val256,
		GasLimit:  gas,
		GasPrice:  base256.Clone(),
		GasFeeCap: base256.Clone(),
		GasTipCap: new(uint256.Int),
		Data:      data,
	}
}

// buildCallAndRevert builds:
//   PUSH1 0 (retSize); PUSH1 0 (retOff); PUSH1 0 (argSize); PUSH1 0 (argOff);
//   PUSH1 <val>; PUSH20 <target>; PUSH3 0x0186a0 (100000 gas); CALL; POP;
//   PUSH1 0; PUSH1 0; REVERT
func buildCallAndRevert(target common.Address, val byte) []byte {
	code := []byte{0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, val, 0x73}
	code = append(code, target.Bytes()...)
	code = append(code, 0x62, 0x01, 0x86, 0xa0, 0xf1, 0x50, 0x60, 0x00, 0x60, 0x00, 0xfd)
	return code
}

// buildCallSequenceAndStop calls each target in order (value=0, gas=200000) and STOPs.
func buildCallSequenceAndStop(targets ...common.Address) []byte {
	var code []byte
	for _, target := range targets {
		code = append(code, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x73)
		code = append(code, target.Bytes()...)
		code = append(code, 0x62, 0x03, 0x0d, 0x40, 0xf1, 0x50)
	}
	code = append(code, 0x00)
	return code
}

// buildCallReturnStatusAndWord calls <target> (gas=100000, value=0, ret=[0..32]),
// stores CALL success bit in slot 0 and 32-byte return word in slot 1, then STOPs.
func buildCallReturnStatusAndWord(target common.Address) []byte {
	code := []byte{
		0x60, 0x20, // retSize = 32
		0x60, 0x00, // retOff = 0
		0x60, 0x00, // argSize = 0
		0x60, 0x00, // argOff = 0
		0x60, 0x00, // value = 0
		0x73,       // PUSH20 target
	}
	code = append(code, target.Bytes()...)
	code = append(code,
		0x62, 0x01, 0x86, 0xa0, // gas = 100000
		0xf1,       // CALL
		0x60, 0x00, // slot 0
		0x55,       // SSTORE(0, ok)
		0x60, 0x00, // offset 0
		0x51,       // MLOAD(0)
		0x60, 0x01, // slot 1
		0x55,       // SSTORE(1, retWord)
		0x00,       // STOP
	)
	return code
}

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool, detail string) {
		checks++
		if ok {
			fmt.Printf("  PASS  %-58s (%s)\n", name, detail)
		} else {
			failures++
			fmt.Printf("  FAIL  %-58s (%s)\n", name, detail)
		}
	}

	key1, _ := crypto.HexToECDSA(senderHexKey1)
	key2, _ := crypto.HexToECDSA(senderHexKey2)
	sender1 := crypto.PubkeyToAddress(key1.PublicKey)
	sender2 := crypto.PubkeyToAddress(key2.PublicKey)

	fmt.Println("=== Item #196 Empirical Witness (go-ethereum v1.17.11-40-gd8087aba2) ===")

	// ------------------------------------------------------------------
	// P1a: Same-block CREATE2+SSTORE+SELFDESTRUCT -> CREATE2+SLOAD+SSTORE
	// ------------------------------------------------------------------
	fmt.Println("\n[P1] Surface 1: Same-block remove/recreate & synthetic EIP-161 residual storage")
	{
		pragueCfg := forkConfig(true, false, false, false)
		factory := common.HexToAddress("0x000000000000000000000000000000000000fac1")
		// factory: copy calldata to mem[0..], CREATE2(value=callvalue, off=0, len=calldatasize, salt=0), return addr
		factoryCode := []byte{
			0x36, 0x60, 0x00, 0x60, 0x00, 0x37,
			0x60, 0x00, 0x36, 0x60, 0x00, 0x34, 0xf5,
			0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3,
		}
		// initcode (same hash for Tx1 & Tx2):
		//   if CALLVALUE==1: SSTORE(0, 0xdead); SELFDESTRUCT(0x0)
		//   else:            SSTORE(1, SLOAD(0)); SSTORE(0, 0xdead); RETURN(mem[0..1])
		initCode := []byte{
			0x34, 0x60, 0x01, 0x14, 0x60, 0x1a, 0x57, // 0..6: if callvalue==1 goto 0x1a
			0x60, 0x00, 0x54, // 7..9: SLOAD(0)
			0x60, 0x01, 0x55, // 10..12: SSTORE(1, oldSlot0)
			0x61, 0xde, 0xad, 0x60, 0x00, 0x55, // 13..18: SSTORE(0, 0xdead)
			0x60, 0x01, 0x60, 0x00, 0xf3, // 19..23: RETURN 1 byte (0x00)
			0x00, 0x00, // 24..25: pad
			0x5b,                               // 26 (0x1a): JUMPDEST
			0x61, 0xde, 0xad, 0x60, 0x00, 0x55, // 27..32: SSTORE(0, 0xdead)
			0x60, 0x00, 0xff, // 33..35: SELFDESTRUCT(0x0)
		}
		expectedAddr := crypto.CreateAddress2(factory, [32]byte{}, crypto.Keccak256(initCode))
		sdb, db := mkState([]accountSpec{
			{addr: sender1, balance: oneEth},
			{addr: factory, code: factoryCode},
		})
		res1, err1 := runMsg(sdb, pragueCfg, baseMsg(sender1, &factory, 0, big.NewInt(1), 500_000, initCode), 0)
		res2, err2 := runMsg(sdb, pragueCfg, baseMsg(sender1, &factory, 1, big.NewInt(2), 500_000, initCode), 1)
		rules := pragueCfg.Rules(big.NewInt(1), true, blockTime)
		root, commitErr := sdb.Commit(rules, 1)
		reloaded, _ := state.New(root, db)
		slot0 := reloaded.GetState(expectedAddr, common.Hash{})
		slot1 := reloaded.GetState(expectedAddr, common.BigToHash(big.NewInt(1)))
		check("P1a same-block CREATE2+SD -> CREATE2+SLOAD+writeback",
			err1 == nil && res1.Err == nil && err2 == nil && res2.Err == nil && commitErr == nil &&
				slot1 == (common.Hash{}) && slot0 == common.BigToHash(big.NewInt(0xdead)),
			fmt.Sprintf("tx1Err=%v tx2Err=%v commitErr=%v preReadSlot1=%#x persistedSlot0=%#x",
				err1, err2, commitErr, slot1.Big(), slot0.Big()))
	}

	// P1b: Synthetic EIP-161 empty account with residual storage -> geth MPT Commit error
	{
		pragueCfg := forkConfig(true, false, false, false)
		ghost := common.HexToAddress("0x000000000000000000000000000000000000dead")
		sdb, _ := mkState([]accountSpec{
			{addr: sender1, balance: oneEth},
			{
				addr:         ghost,
				forcePresent: true,
				storage:      map[common.Hash]common.Hash{{}: common.BigToHash(big.NewInt(0xbeef))},
			},
		})
		res, err := runMsg(sdb, pragueCfg, baseMsg(sender1, &ghost, 0, big.NewInt(0), 100_000, nil), 0)
		rules := pragueCfg.Rules(big.NewInt(1), true, blockTime)
		_, commitErr := sdb.Commit(rules, 1)
		check("P1b Prague MPT Commit on EIP-161 empty w/ residual storage",
			err == nil && res.Err == nil && commitErr != nil && strings.Contains(commitErr.Error(), "unexpected storage wiping"),
			fmt.Sprintf("txErr=%v commitErr=%q", err, commitErr))
	}

	// ------------------------------------------------------------------
	// P2: EIP-7702 value-CALL to delegated EOA pointing to empty delegate
	// ------------------------------------------------------------------
	fmt.Println("\n[P2] Surface 2: EIP-7702 CALL is_empty uses delegated EOA, not empty delegate")
	for _, tc := range []struct {
		name      string
		amsterdam bool
		coldDelta uint64
	}{
		{"P2a Prague", false, params.ColdAccountAccessCostEIP2929},
		{"P2b Amsterdam (EIP-8037)", true, params.ColdAccountAccessAmsterdam},
	} {
		cfg := forkConfig(true, true, tc.amsterdam, false)
		caller := common.HexToAddress("0x000000000000000000000000000000000000ca11")
		delegatedA := common.HexToAddress("0x0000000000000000000000000000000000007702")
		emptyB := common.HexToAddress("0x000000000000000000000000000000000000e001")
		plainEOA := common.HexToAddress("0x000000000000000000000000000000000000e002")
		absentAddr := common.HexToAddress("0x000000000000000000000000000000000000e003")
		// caller: CALL(50000, calldataload(0), value=1, 0, 0, 0, 0); POP; STOP
		callerCode := []byte{
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00,
			0x60, 0x01, // value = 1
			0x60, 0x00, 0x35, // CALLDATALOAD(0) = target
			0x61, 0xc3, 0x50, // gas = 50000
			0xf1, 0x50, 0x00,
		}
		runOne := func(target common.Address) *core.ExecutionResult {
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: caller, balance: oneEth, code: callerCode},
				{addr: delegatedA, nonce: 1, code: types.AddressToEIP7702Delegation(emptyB)},
				{addr: plainEOA, nonce: 1, balance: uint256.NewInt(1)},
			})
			res, err := runMsg(sdb, cfg, baseMsg(sender1, &caller, 0, nil, 500_000, common.LeftPadBytes(target.Bytes(), 32)), 0)
			if err != nil || res.Err != nil {
				panic(fmt.Sprintf("%s %v: err=%v vmerr=%v", tc.name, target, err, res.Err))
			}
			return res
		}
		rDeleg := runOne(delegatedA)
		rPlain := runOne(plainEOA)
		rAbsent := runOne(absentAddr)
		deltaDelegVsPlain := rDeleg.UsedGas - rPlain.UsedGas
		deltaAbsentVsPlain := rAbsent.UsedGas - rPlain.UsedGas
		expectedNewAcct := uint64(params.CallNewAccountGas)
		if tc.amsterdam {
			expectedNewAcct = params.AccountCreationSize * params.CostPerStateByte
		}
		check(tc.name+" value-CALL to delegated->empty skips NEW_ACCOUNT",
			deltaDelegVsPlain == tc.coldDelta && deltaAbsentVsPlain == expectedNewAcct,
			fmt.Sprintf("deleg-plain=%d (want coldDelegate=%d), absent-plain=%d (want newAcct=%d)",
				deltaDelegVsPlain, tc.coldDelta, deltaAbsentVsPlain, expectedNewAcct))
	}

	// ------------------------------------------------------------------
	// P3: Precompile holding synthetic bytecode + zero-value CALL to absent precompile
	// ------------------------------------------------------------------
	fmt.Println("\n[P3] Surface 3: Precompile bytecode inspection & zero-value CALL to absent precompile")
	{
		pragueCfg := forkConfig(true, false, false, false)
		inspector := common.HexToAddress("0x0000000000000000000000000000000000001052")
		// 10-byte code placed at precompile 0x04 (IDENTITY): returns 0x2a if executed as EVM
		precompCode := []byte{0x60, 0x2a, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3}
		// inspector:
		//   slot0 = EXTCODESIZE(0x04)
		//   EXTCODECOPY(0x04, mem=0, off=0, len=10); slot1 = MLOAD(0)
		//   slot2 = EXTCODEHASH(0x04)
		//   MSTORE(0x40, "hello" << 216); STATICCALL(50000, 0x04, 0x40, 5, 0x60, 5); slot3 = MLOAD(0x60)
		//   CALL(50000, 0x02, val=0, 0, 0, 0, 0); STOP
		inspectorCode := []byte{
			0x60, 0x04, 0x3b, 0x60, 0x00, 0x55, // slot0 = EXTCODESIZE(0x04)
			0x60, 0x0a, 0x60, 0x00, 0x60, 0x00, 0x60, 0x04, 0x3c, // EXTCODECOPY(0x04, 0, 0, 10)
			0x60, 0x00, 0x51, 0x60, 0x01, 0x55, // slot1 = MLOAD(0)
			0x60, 0x04, 0x3f, 0x60, 0x02, 0x55, // slot2 = EXTCODEHASH(0x04)
			0x64, 'h', 'e', 'l', 'l', 'o', // PUSH5 "hello"
			0x60, 0xd8, 0x1b, // SHL 216 (left-align 5 bytes)
			0x60, 0x40, 0x52, // MSTORE(0x40, "hello"...)
			0x60, 0x05, 0x60, 0x60, 0x60, 0x05, 0x60, 0x40, 0x60, 0x04, 0x61, 0xc3, 0x50, 0xfa, 0x50, // STATICCALL(0x04)
			0x60, 0x60, 0x51, 0x60, 0x03, 0x55, // slot3 = MLOAD(0x60)
			0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x02, 0x61, 0xc3, 0x50, 0xf1, 0x50, // CALL(0x02, val=0)
			0x00,
		}
		sdb, _ := mkState([]accountSpec{
			{addr: sender1, balance: oneEth},
			{addr: inspector, code: inspectorCode},
			{addr: identAddr, code: precompCode},
		})
		res, err := runMsg(sdb, pragueCfg, baseMsg(sender1, &inspector, 0, nil, 500_000, nil), 0)
		s0 := sdb.GetState(inspector, common.Hash{}).Big().Uint64()
		s1 := sdb.GetState(inspector, common.BigToHash(big.NewInt(1))).Bytes()
		s2 := sdb.GetState(inspector, common.BigToHash(big.NewInt(2)))
		s3 := sdb.GetState(inspector, common.BigToHash(big.NewInt(3))).Bytes()
		wantHash := crypto.Keccak256Hash(precompCode)
		check("P3a EXTCODE* sees 0x04 bytecode; STATICCALL runs IDENTITY",
			err == nil && res.Err == nil && s0 == 10 && bytes.Equal(s1[:10], precompCode) && s2 == wantHash && string(s3[:5]) == "hello",
			fmt.Sprintf("size=%d copyMatch=%v hashMatch=%v callRet=%q", s0, bytes.Equal(s1[:10], precompCode), s2 == wantHash, string(s3[:5])))
		check("P3b zero-value CALL to absent precompile 0x02 not persisted",
			!sdb.Exist(sha256Addr),
			fmt.Sprintf("Exist(0x02)=%v", sdb.Exist(sha256Addr)))
	}

	// ------------------------------------------------------------------
	// P4: RIPEMD-160 (0x03) touch surviving nested / sequential / SD reverts
	// ------------------------------------------------------------------
	fmt.Println("\n[P4] Surface 4: RIPEMD-160 (0x03) touch survival under reverts")
	{
		pragueCfg := forkConfig(true, false, false, false)
		outer := common.HexToAddress("0x000000000000000000000000000000000000a000")
		sub1 := common.HexToAddress("0x000000000000000000000000000000000000a001")
		sub2 := common.HexToAddress("0x000000000000000000000000000000000000a002")

		// P4a: 2-level nested revert: outer -> sub1{CALL(sub2); REVERT} -> sub2{CALL(0x03,0); REVERT}
		{
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: ripemdAddr, forcePresent: true},
				{addr: sub2, code: buildCallAndRevert(ripemdAddr, 0)},
				{addr: sub1, code: buildCallAndRevert(sub2, 0)},
				{addr: outer, code: buildCallSequenceAndStop(sub1)},
			})
			preExist := sdb.Exist(ripemdAddr)
			res, err := runMsg(sdb, pragueCfg, baseMsg(sender1, &outer, 0, nil, 500_000, nil), 0)
			check("P4a 2-level nested revert deletes pre-existing empty 0x03",
				preExist && err == nil && res.Err == nil && !sdb.Exist(ripemdAddr),
				fmt.Sprintf("preExist=%v postExist=%v (contrasts besu)", preExist, sdb.Exist(ripemdAddr)))
		}

		// P4b: Sequential reverts: sub1{CALL(0x03,0); REVERT} then sub2{CALL(0x03,1); REVERT}
		{
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: ripemdAddr, forcePresent: true},
				{addr: sub1, code: buildCallAndRevert(ripemdAddr, 0)},
				{addr: sub2, balance: oneEth, code: buildCallAndRevert(ripemdAddr, 1)},
				{addr: outer, code: buildCallSequenceAndStop(sub1, sub2)},
			})
			res, err := runMsg(sdb, pragueCfg, baseMsg(sender1, &outer, 0, nil, 500_000, nil), 0)
			check("P4b sequential CALL(0x03,0)+rev then CALL(0x03,1)+rev deletes",
				err == nil && res.Err == nil && !sdb.Exist(ripemdAddr),
				fmt.Sprintf("postExist=%v (contrasts erigon)", sdb.Exist(ripemdAddr)))
		}

		// P4c: Reverted non-zero CALL(0x03, 1) ONLY -> keeps empty 0x03
		{
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: ripemdAddr, forcePresent: true},
				{addr: sub2, balance: oneEth, code: buildCallAndRevert(ripemdAddr, 1)},
				{addr: outer, code: buildCallSequenceAndStop(sub2)},
			})
			res, err := runMsg(sdb, pragueCfg, baseMsg(sender1, &outer, 0, nil, 500_000, nil), 0)
			check("P4c reverted non-zero CALL(0x03,1) keeps empty 0x03",
				err == nil && res.Err == nil && sdb.Exist(ripemdAddr),
				fmt.Sprintf("postExist=%v (contrasts evm2/reth)", sdb.Exist(ripemdAddr)))
		}

		// P4d: Reverted zero-balance SELFDESTRUCT(0x03) -> deletes empty 0x03
		{
			sdZero := common.HexToAddress("0x000000000000000000000000000000000000a003")
			// sdZero: PUSH20 0x03; SELFDESTRUCT (balance = 0)
			sdCode := append(append([]byte{0x73}, ripemdAddr.Bytes()...), 0xff)
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: ripemdAddr, forcePresent: true},
				{addr: sdZero, code: sdCode},
				{addr: sub1, code: buildCallAndRevert(sdZero, 0)},
				{addr: outer, code: buildCallSequenceAndStop(sub1)},
			})
			res, err := runMsg(sdb, pragueCfg, baseMsg(sender1, &outer, 0, nil, 500_000, nil), 0)
			check("P4d reverted zero-bal SELFDESTRUCT(0x03) deletes empty 0x03",
				err == nil && res.Err == nil && !sdb.Exist(ripemdAddr),
				fmt.Sprintf("postExist=%v (contrasts nethermind)", sdb.Exist(ripemdAddr)))
		}

		// P4e: Absent 0x03 + 2-level nested revert -> stays absent
		{
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: sub2, code: buildCallAndRevert(ripemdAddr, 0)},
				{addr: sub1, code: buildCallAndRevert(sub2, 0)},
				{addr: outer, code: buildCallSequenceAndStop(sub1)},
			})
			res, err := runMsg(sdb, pragueCfg, baseMsg(sender1, &outer, 0, nil, 500_000, nil), 0)
			check("P4e absent 0x03 + nested revert remains absent",
				err == nil && res.Err == nil && !sdb.Exist(ripemdAddr),
				fmt.Sprintf("postExist=%v", sdb.Exist(ripemdAddr)))
		}
	}

	// ------------------------------------------------------------------
	// P5: Pre-Prague EIP-7702 0xef0100 rejection (Cancun vs Prague)
	// ------------------------------------------------------------------
	fmt.Println("\n[P5] Surface 5: Pre-Prague EIP-7702 0xef0100 gating (Cancun vs Prague)")
	{
		cancunCfg := forkConfig(false, false, false, false)
		pragueCfg := forkConfig(true, false, false, false)
		target := common.HexToAddress("0x0000000000000000000000000000000000000042")
		targetCode := []byte{0x60, 0x42, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3}
		caller := common.HexToAddress("0x000000000000000000000000000000000000ca55")
		delegCode := types.AddressToEIP7702Delegation(target)

		mk7702State := func() *state.StateDB {
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: sender2, balance: oneEth, code: delegCode},
				{addr: target, code: targetCode},
				{addr: caller, code: buildCallReturnStatusAndWord(sender2)},
			})
			return sdb
		}

		// P5a: Pre-Prague sender with 0xef0100 rejected (ErrSenderNoEOA)
		{
			sdb := mk7702State()
			_, err := runMsg(sdb, cancunCfg, baseMsg(sender2, &sender1, 0, nil, 100_000, nil), 0)
			check("P5a Cancun rejects 0xef0100 sender (ErrSenderNoEOA)",
				errors.Is(err, core.ErrSenderNoEOA),
				fmt.Sprintf("err=%v (contrasts ethrex)", err))
		}
		// P5b: Pre-Prague CALL to 0xef0100 halts on 0xef (does not delegate)
		{
			sdb := mk7702State()
			res, err := runMsg(sdb, cancunCfg, baseMsg(sender1, &caller, 0, nil, 500_000, nil), 0)
			okBit := sdb.GetState(caller, common.Hash{}).Big().Uint64()
			retVal := sdb.GetState(caller, common.BigToHash(big.NewInt(1))).Big().Uint64()
			check("P5b Cancun CALL(0xef0100) halts on 0xef (ok=0, ret=0)",
				err == nil && res.Err == nil && okBit == 0 && retVal == 0,
				fmt.Sprintf("ok=%d ret=%#x (contrasts ethrex)", okBit, retVal))
		}
		// P5c: Pre-Prague top-level tx.to=0xef0100 halts with ErrInvalidOpCode
		{
			sdb := mk7702State()
			res, err := runMsg(sdb, cancunCfg, baseMsg(sender1, &sender2, 0, nil, 100_000, nil), 0)
			check("P5c Cancun top-level tx.to=0xef0100 halts (0xef INVALID)",
				err == nil && res.Err != nil && strings.Contains(res.Err.Error(), "invalid opcode") && len(res.ReturnData) == 0,
				fmt.Sprintf("vmErr=%v retLen=%d (contrasts ethrex)", res.Err, len(res.ReturnData)))
		}
		// P5d: Pre-Prague type-4 SetCodeTx rejected
		{
			sdb := mk7702State()
			auth, _ := types.SignSetCode(key2, types.SetCodeAuthorization{
				ChainID: *uint256.NewInt(1),
				Address: target,
				Nonce:   0,
			})
			msg := baseMsg(sender1, &sender1, 0, nil, 100_000, nil)
			msg.SetCodeAuthorizations = []types.SetCodeAuthorization{auth}
			_, err := runMsg(sdb, cancunCfg, msg, 0)
			check("P5d Cancun rejects type-4 SetCodeTx (ErrTxTypeNotSupported)",
				errors.Is(err, core.ErrTxTypeNotSupported),
				fmt.Sprintf("err=%v", err))
		}
		// P5e: Prague control — sender accepted & CALL delegates to target (0x42)
		{
			sdb := mk7702State()
			_, errSender := runMsg(sdb, pragueCfg, baseMsg(sender2, &sender1, 0, nil, 100_000, nil), 0)
			resCall, errCall := runMsg(sdb, pragueCfg, baseMsg(sender1, &caller, 0, nil, 500_000, nil), 1)
			okBit := sdb.GetState(caller, common.Hash{}).Big().Uint64()
			retVal := sdb.GetState(caller, common.BigToHash(big.NewInt(1))).Big().Uint64()
			check("P5e Prague control: 0xef0100 sender ok & CALL returns 0x42",
				errSender == nil && errCall == nil && resCall.Err == nil && okBit == 1 && retVal == 0x42,
				fmt.Sprintf("senderErr=%v ok=%d ret=%#x", errSender, okBit, retVal))
		}
	}

	// ------------------------------------------------------------------
	// P6: Pre-Bogota EIP-7851 0xef0101 & SETSELFDELEGATE (0xa7) gating
	// ------------------------------------------------------------------
	fmt.Println("\n[P6] Surface 7: Early Bogota EIP-7851 (0xef0101 / 0xa7) gating")
	{
		target := common.HexToAddress("0x0000000000000000000000000000000000000042")
		targetCode := []byte{0x60, 0x42, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3}
		ssdImpl := common.HexToAddress("0x0000000000000000000000000000000000007851")
		// ssdImpl: PUSH20 target; SETSELFDELEGATE (0xa7)
		ssdImplCode := append(append([]byte{0x73}, target.Bytes()...), 0xa7)
		ssdAccount := common.HexToAddress("0x0000000000000000000000000000000000007852")
		caller := common.HexToAddress("0x000000000000000000000000000000000000ca78")
		disabledCode := types.AddressToEIP7851Delegation(target)

		for _, tc := range []struct {
			name      string
			cfg       *params.ChainConfig
			isBogota  bool
		}{
			{"P6a Prague (pre-Bogota)", forkConfig(true, false, false, false), false},
			{"P6b Osaka (pre-Bogota)", forkConfig(true, true, false, false), false},
			{"P6c Amsterdam (pre-Bogota)", forkConfig(true, true, true, false), false},
			{"P6d Bogota (control)", forkConfig(true, true, true, true), true},
		} {
			sdb, _ := mkState([]accountSpec{
				{addr: sender1, balance: oneEth},
				{addr: sender2, balance: oneEth, code: disabledCode},
				{addr: target, code: targetCode},
				{addr: ssdImpl, code: ssdImplCode},
				{addr: ssdAccount, nonce: 1, code: types.AddressToEIP7702Delegation(ssdImpl)},
				{addr: caller, code: buildCallReturnStatusAndWord(sender2)},
			})
			// 1. Sender check: 0xef0101 MUST be rejected on ALL forks (including Bogota!)
			_, errSender := runMsg(sdb, tc.cfg, baseMsg(sender2, &sender1, 0, nil, 100_000, nil), 0)
			// 2. CALL to 0xef0101||target
			resCall, errCall := runMsg(sdb, tc.cfg, baseMsg(sender1, &caller, 0, nil, 500_000, nil), 1)
			okBit := sdb.GetState(caller, common.Hash{}).Big().Uint64()
			retVal := sdb.GetState(caller, common.BigToHash(big.NewInt(1))).Big().Uint64()
			// 3. Top-level tx to ssdAccount executing 0xa7 (SETSELFDELEGATE)
			resSSD, errSSD := runMsg(sdb, tc.cfg, baseMsg(sender1, &ssdAccount, 1, nil, 500_000, nil), 2)
			newCode := sdb.GetCode(ssdAccount)

			if !tc.isBogota {
				check(tc.name+" rejects 0xef0101 & 0xa7",
					errors.Is(errSender, core.ErrSenderNoEOA) &&
						errCall == nil && resCall.Err == nil && okBit == 0 && retVal == 0 &&
						errSSD == nil && resSSD.Err != nil && strings.Contains(resSSD.Err.Error(), "invalid opcode") &&
						bytes.Equal(newCode, types.AddressToEIP7702Delegation(ssdImpl)),
					fmt.Sprintf("senderErr=%v callOk=%d ret=%#x 0xa7Err=%v", errSender, okBit, retVal, resSSD.Err))
			} else {
				check(tc.name+" activates 0xef0101 & 0xa7 (ECDSA still disabled)",
					errors.Is(errSender, core.ErrSenderNoEOA) &&
						errCall == nil && resCall.Err == nil && okBit == 1 && retVal == 0x42 &&
						errSSD == nil && resSSD.Err == nil &&
						bytes.Equal(newCode, disabledCode),
					fmt.Sprintf("senderErr=%v callOk=%d ret=%#x 0xa7Err=%v wrote7851=%v",
						errSender, okBit, retVal, resSSD.Err, bytes.Equal(newCode, disabledCode)))
			}
		}
	}

	fmt.Printf("\nSummary: %d/%d checks passed\n", checks-failures, checks)
	if failures > 0 {
		os.Exit(1)
	}
}
