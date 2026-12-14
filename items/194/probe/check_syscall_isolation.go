// check_syscall_isolation.go — empirical verification probe for item #194
// against vendor/go-ethereum (Amsterdam fork rules):
//
//   Surface 1: EIP-1153 transient storage isolation across system-call boundaries
//     - (a) EIP-4788 -> EIP-2935 at BAL index 0 (via shared helper contract H)
//     - (c) Last user tx -> EIP-7002 on both WithdrawalQueueAddress and H
//     - (d) EIP-7002 -> EIP-7251 at BAL index N+1 (via shared helper contract H)
//
//   Surface 2: feeRecipient (coinbase) == HistoryStorageAddress
//     - Verifies EIP-2935 storage write (index 0), user-tx priority fee credit
//       (index 1), and EIP-4895 withdrawal credit (index 2) all persist without
//       clobbering each other in state or merged BAL.
//
//   Surface 3: Pre-block & post-block ordering
//     - Verifies EIP-4788 runs strictly before EIP-2935 at pre-block.
//     - Verifies EIP-4895 withdrawals run strictly before EIP-7002 -> EIP-7251
//       -> EIP-8282 builder deposit -> EIP-8282 builder exit at post-block.
//
//   Surface 4: EIP-7702 delegated system contract under Amsterdam
//     - Empirically confirms go-ethereum follows the 0xef0100<target> delegation
//       and records <target> in the BAL, BUT does NOT charge the Amsterdam
//       3,000 cold target-access cost (EIP-8038) and does NOT warm <target>
//       (and leaves real header.Coinbase cold while warming 0x00..00).
//
//   Surface 5: COINBASE, BLOBBASEFEE, and BASEFEE inside a system call
//     - Builds vm.BlockContext via core.NewEVMBlockContext and verifies all
//       three opcodes return the real block header values (BLOBBASEFEE > 1 wei).
//
//   Surface 6: Non-fatal 4788/2935 revert BAL read retention & BALANCE(SYSTEM_ADDRESS)
//     - Verifies reverted EIP-4788 drops storage writes while retaining BAL reads.
//     - Verifies SYSTEM_ADDRESS is omitted from BAL on a normal system call, and
//       included in BAL when system bytecode executes BALANCE(CALLER).
//
// Run from the go-ethereum vendor tree:
//   cd vendor/go-ethereum && go run ../../items/194/probe/check_syscall_isolation.go
package main

import (
	"context"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/consensus"
	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

var (
	checks   int
	failures int

	helperAddr     = common.HexToAddress("0x0000000000000000000000000000000000011153")
	seqTrackerAddr = common.HexToAddress("0x0000000000000000000000000000000000053000")
	delegateTarget = common.HexToAddress("0x0000000000000000000000000000000000007702")
	userSender     = common.HexToAddress("0x000000000000000000000000000000000000a11c")
	coinbaseAddr   = common.HexToAddress("0x000000000000000000000000000000000000c01b")
)

func check(name string, ok bool, detail string) {
	checks++
	if ok {
		fmt.Printf("  PASS  %s (%s)\n", name, detail)
	} else {
		failures++
		fmt.Printf("  FAIL  %s (%s)\n", name, detail)
	}
}

type stubChainContext struct {
	cfg *params.ChainConfig
}

func (s *stubChainContext) Config() *params.ChainConfig                  { return s.cfg }
func (s *stubChainContext) CurrentHeader() *types.Header                 { return nil }
func (s *stubChainContext) GetHeader(common.Hash, uint64) *types.Header  { return nil }
func (s *stubChainContext) GetHeaderByNumber(uint64) *types.Header       { return nil }
func (s *stubChainContext) GetHeaderByHash(common.Hash) *types.Header    { return nil }
func (s *stubChainContext) GetTd(common.Hash, uint64) *big.Int           { return nil }
func (s *stubChainContext) Engine() consensus.Engine                     { return nil }

func mkAmsterdamConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	zero := uint64(0)
	cfg.OsakaTime = &zero
	cfg.AmsterdamTime = &zero
	return &cfg
}

type accSpec struct {
	balance *uint256.Int
	code    []byte
}

func mkState(alloc map[common.Address]accSpec) *state.StateDB {
	sdb, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	for addr, acc := range alloc {
		sdb.CreateAccount(addr)
		if acc.balance != nil {
			sdb.AddBalance(addr, acc.balance, tracing.BalanceChangeUnspecified)
		}
		if len(acc.code) > 0 {
			sdb.SetCode(addr, acc.code, tracing.CodeChangeUnspecified)
		}
	}
	sdb.Finalise(params.Rules{IsEIP158: true})
	return sdb
}

func mkHeader(coinbase common.Address, baseFee *big.Int, excessBlobGas uint64) *types.Header {
	slotNum := uint64(42)
	return &types.Header{
		Number:        big.NewInt(10),
		Time:          1_800_000_000,
		GasLimit:      36_000_000,
		Difficulty:    big.NewInt(0),
		Coinbase:      coinbase,
		BaseFee:       baseFee,
		ExcessBlobGas: &excessBlobGas,
		SlotNumber:    &slotNum,
	}
}

func mkEVM(sdb *state.StateDB, cfg *params.ChainConfig, hdr *types.Header) *vm.EVM {
	chainCtx := &stubChainContext{cfg: cfg}
	blkCtx := core.NewEVMBlockContext(hdr, chainCtx, &hdr.Coinbase)
	return vm.NewEVM(blkCtx, sdb, cfg, vm.Config{})
}

// Bytecode builder helper.
type asm struct{ b []byte }

func (a *asm) op(ops ...vm.OpCode) {
	for _, o := range ops {
		a.b = append(a.b, byte(o))
	}
}
func (a *asm) push1(v byte) {
	a.b = append(a.b, byte(vm.PUSH1), v)
}
func (a *asm) push2(v uint16) {
	a.b = append(a.b, byte(vm.PUSH2), byte(v>>8), byte(v))
}
func (a *asm) push20(addr common.Address) {
	a.b = append(a.b, byte(vm.PUSH20))
	a.b = append(a.b, addr.Bytes()...)
}
func (a *asm) emitCallWriteHelper(target common.Address, val uint16) {
	// MSTORE(0, val); CALL(gas=100000, target, 0, inOff=0, inSize=32, outOff=0, outSize=0); POP
	a.push2(val)
	a.push1(0)
	a.op(vm.MSTORE)
	a.push1(0) // outSize
	a.push1(0) // outOff
	a.push1(32) // inSize
	a.push1(0) // inOff
	a.push1(0) // value
	a.push20(target)
	a.op(vm.GAS)
	a.op(vm.CALL, vm.POP)
}
func (a *asm) emitCallReadHelper(target common.Address, outOff byte) {
	// CALL(gas=GAS, target, 0, 0, 0, outOff, 32); POP
	a.push1(32)
	a.push1(outOff)
	a.push1(0)
	a.push1(0)
	a.push1(0)
	a.push20(target)
	a.op(vm.GAS)
	a.op(vm.CALL, vm.POP)
}

// buildTransientHelper builds H:
//   if CALLDATASIZE == 0: MSTORE(0, TLOAD(0)); RETURN(0, 32)
//   else: TSTORE(0, CALLDATALOAD(0)); STOP
func buildTransientHelper() []byte {
	var a asm
	a.op(vm.CALLDATASIZE)
	a.push1(15) // JUMPDEST offset for write path
	a.op(vm.JUMPI)
	// read path (offset 4..14)
	a.push1(0)
	a.op(vm.TLOAD)
	a.push1(0)
	a.op(vm.MSTORE)
	a.push1(32)
	a.push1(0)
	a.op(vm.RETURN)
	// write path (offset 15)
	if len(a.b) != 15 {
		panic(fmt.Sprintf("unexpected JUMPDEST offset %d", len(a.b)))
	}
	a.op(vm.JUMPDEST)
	a.push1(0)
	a.op(vm.CALLDATALOAD)
	a.push1(0)
	a.op(vm.TSTORE)
	a.op(vm.STOP)
	return a.b
}

// buildSeqTracker builds seqTracker: SSTORE(0, SLOAD(0)*256 + CALLDATALOAD(0))
func buildSeqTracker() []byte {
	var a asm
	a.push1(0)
	a.op(vm.SLOAD)
	a.push2(0x0100)
	a.op(vm.MUL)
	a.push1(0)
	a.op(vm.CALLDATALOAD)
	a.op(vm.ADD)
	a.push1(0)
	a.op(vm.SSTORE)
	a.op(vm.STOP)
	return a.b
}

func testSurface1TransientIsolation() {
	fmt.Println("=== Surface 1: EIP-1153 transient storage isolation ===")
	cfg := mkAmsterdamConfig()

	// 4788 contract: TSTORE(0, 0xCAFE) locally AND call H with 0xCAFE, then SSTORE(0, 1).
	var code4788 asm
	code4788.push2(0xCAFE)
	code4788.push1(0)
	code4788.op(vm.TSTORE)
	code4788.emitCallWriteHelper(helperAddr, 0xCAFE)
	code4788.push1(1)
	code4788.push1(0)
	code4788.op(vm.SSTORE)
	code4788.op(vm.STOP)

	// 2935 contract: read H's TLOAD(0) into mem[0..32], write SSTORE(0, mem[0] + 1)
	// so slot 0 == 1 iff H's TLOAD(0) == 0.
	var code2935 asm
	code2935.emitCallReadHelper(helperAddr, 0)
	code2935.push1(0)
	code2935.op(vm.MLOAD)
	code2935.push1(1)
	code2935.op(vm.ADD)
	code2935.push1(0)
	code2935.op(vm.SSTORE)
	code2935.op(vm.STOP)

	// 7002 contract:
	//   if CALLER != SYSTEM_ADDRESS (user tx): TSTORE(0, 0xBEEF) locally, call H(0xBEEF), STOP
	//   else (system call):
	//     mem[0..32]  = local TLOAD(0)
	//     mem[32..64] = H's TLOAD(0)
	//     call H(0xDEAD) to test leak into EIP-7251
	//     RETURN(0, 64)
	var code7002 asm
	code7002.op(vm.CALLER)
	code7002.push20(params.SystemAddress)
	code7002.op(vm.EQ)
	// jump to syspath if equal; first compute user-path length
	var userPath asm
	userPath.push2(0xBEEF)
	userPath.push1(0)
	userPath.op(vm.TSTORE)
	userPath.emitCallWriteHelper(helperAddr, 0xBEEF)
	userPath.op(vm.STOP)
	sysDest := byte(len(code7002.b) + 2 + 1 + len(userPath.b))
	code7002.push1(sysDest)
	code7002.op(vm.JUMPI)
	code7002.b = append(code7002.b, userPath.b...)
	if byte(len(code7002.b)) != sysDest {
		panic("bad sysDest offset")
	}
	code7002.op(vm.JUMPDEST)
	code7002.push1(0)
	code7002.op(vm.TLOAD)
	code7002.push1(0)
	code7002.op(vm.MSTORE)
	code7002.emitCallReadHelper(helperAddr, 32)
	// Write 0xDEAD to H so a leak into EIP-7251 would return 0xDEAD.
	// Preserve mem[0..64] by writing to mem[64..96] for H call.
	code7002.push2(0xDEAD)
	code7002.push1(64)
	code7002.op(vm.MSTORE)
	code7002.push1(0)
	code7002.push1(0)
	code7002.push1(32)
	code7002.push1(64)
	code7002.push1(0)
	code7002.push20(helperAddr)
	code7002.op(vm.GAS)
	code7002.op(vm.CALL, vm.POP)
	code7002.push1(64)
	code7002.push1(0)
	code7002.op(vm.RETURN)

	// 7251 contract: read H's TLOAD(0) into mem[0..32], RETURN(0, 32)
	var code7251 asm
	code7251.emitCallReadHelper(helperAddr, 0)
	code7251.push1(32)
	code7251.push1(0)
	code7251.op(vm.RETURN)

	// 8282 contracts: STOP
	stopCode := []byte{byte(vm.STOP)}

	sdb := mkState(map[common.Address]accSpec{
		helperAddr:                       {code: buildTransientHelper()},
		params.BeaconRootsAddress:        {code: code4788.b},
		params.HistoryStorageAddress:     {code: code2935.b},
		params.WithdrawalQueueAddress:    {code: code7002.b},
		params.ConsolidationQueueAddress: {code: code7251.b},
		params.BuilderDepositAddress:     {code: stopCode},
		params.BuilderExitAddress:        {code: stopCode},
		userSender:                       {balance: uint256.NewInt(1e18)},
	})

	hdr := mkHeader(coinbaseAddr, big.NewInt(1_000_000_000), 0)
	evm := mkEVM(sdb, cfg, hdr)
	parent := &types.Header{Number: big.NewInt(9)}
	beaconRoot := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")

	// (a) PreExecution: EIP-4788 -> EIP-2935 at BAL index 0
	core.PreExecution(context.Background(), &beaconRoot, parent, cfg, evm, hdr.Number, hdr.Time)
	slot4788 := sdb.GetState(params.BeaconRootsAddress, common.Hash{}).Big().Uint64()
	slot2935 := sdb.GetState(params.HistoryStorageAddress, common.Hash{}).Big().Uint64()
	check("S1a: EIP-4788 executed", slot4788 == 1, fmt.Sprintf("slot0=%d", slot4788))
	check("S1a: EIP-4788->EIP-2935 transient isolated (H.TLOAD==0)", slot2935 == 1, fmt.Sprintf("slot0=%d (1 => TLOAD==0)", slot2935))

	// (c) User tx calls WithdrawalQueueAddress to TSTORE(0, 0xBEEF) locally & in H
	msg := &core.Message{
		From:      userSender,
		To:        &params.WithdrawalQueueAddress,
		GasLimit:  500_000,
		GasPrice:  uint256.NewInt(1_000_000_000),
		GasFeeCap: uint256.NewInt(1_000_000_000),
		GasTipCap: uint256.NewInt(0),
		Value:     uint256.NewInt(0),
	}
	sdb.SetTxContext(common.Hash{1}, 0, 1)
	gp := core.NewGasPool(hdr.GasLimit)
	res, err := core.ApplyMessage(evm, msg, gp)
	check("S1c: user tx succeeded", err == nil && res.Err == nil, fmt.Sprintf("err=%v resErr=%v", err, res.Err))
	sdb.Finalise(cfg.Rules(hdr.Number, true, hdr.Time))

	// (c) & (d) PostExecution: EIP-7002 -> EIP-7251 -> EIP-8282 at BAL index 2
	reqs, _, err := core.PostExecution(context.Background(), cfg, hdr.Number, hdr.Time, nil, nil, evm, 2)
	check("S1cd: PostExecution succeeded", err == nil && len(reqs) == 2, fmt.Sprintf("err=%v reqCount=%d", err, len(reqs)))
	if len(reqs) == 2 {
		// reqs[0] = 0x01 || local_tload (32B) || H_tload (32B)
		local7002 := new(big.Int).SetBytes(reqs[0][1:33]).Uint64()
		helper7002 := new(big.Int).SetBytes(reqs[0][33:65]).Uint64()
		// reqs[1] = 0x02 || H_tload (32B)
		helper7251 := new(big.Int).SetBytes(reqs[1][1:33]).Uint64()
		check("S1c: last-tx->EIP-7002 local TLOAD==0", local7002 == 0, fmt.Sprintf("local_tload=0x%x", local7002))
		check("S1c: last-tx->EIP-7002 helper H TLOAD==0", helper7002 == 0, fmt.Sprintf("H_tload=0x%x", helper7002))
		check("S1d: EIP-7002->EIP-7251 helper H TLOAD==0 (BAL index N+1)", helper7251 == 0, fmt.Sprintf("H_tload=0x%x", helper7251))
	}
}

func testSurface2CoinbaseIsSystemContract() {
	fmt.Println("=== Surface 2: coinbase == HistoryStorageAddress ===")
	cfg := mkAmsterdamConfig()

	// HistoryStorageAddress bytecode: SSTORE(1, CALLDATALOAD(0)); SSTORE(2, SELFBALANCE); STOP
	var code2935 asm
	code2935.push1(0)
	code2935.op(vm.CALLDATALOAD)
	code2935.push1(1)
	code2935.op(vm.SSTORE)
	code2935.op(vm.SELFBALANCE)
	code2935.push1(2)
	code2935.op(vm.SSTORE)
	code2935.op(vm.STOP)

	stopCode := []byte{byte(vm.STOP)}
	initialBal := uint256.NewInt(1000)
	recipient := common.HexToAddress("0x000000000000000000000000000000000000b0b0")
	sdb := mkState(map[common.Address]accSpec{
		params.BeaconRootsAddress:        {code: stopCode},
		params.HistoryStorageAddress:     {balance: initialBal, code: code2935.b},
		params.WithdrawalQueueAddress:    {code: stopCode},
		params.ConsolidationQueueAddress: {code: stopCode},
		params.BuilderDepositAddress:     {code: stopCode},
		params.BuilderExitAddress:        {code: stopCode},
		userSender:                       {balance: uint256.NewInt(1e18)},
		recipient:                        {balance: uint256.NewInt(1)},
	})

	// Header with Coinbase == HistoryStorageAddress
	baseFee := big.NewInt(1_000_000_000) // 1 gwei
	hdr := mkHeader(params.HistoryStorageAddress, baseFee, 0)
	evm := mkEVM(sdb, cfg, hdr)
	parent := &types.Header{Number: big.NewInt(9)}
	beaconRoot := common.HexToHash("0x2222222222222222222222222222222222222222222222222222222222222222")

	blockBal := bal.NewConstructionBlockAccessList()
	preBal := core.PreExecution(context.Background(), &beaconRoot, parent, cfg, evm, hdr.Number, hdr.Time)
	blockBal.Merge(preBal)

	// User tx pays 10 gwei priority fee to coinbase == HistoryStorageAddress
	tipPerGas := uint256.NewInt(10_000_000_000)
	feeCap := uint256.NewInt(11_000_000_000)
	msg := &core.Message{
		From:      userSender,
		To:        &recipient,
		GasLimit:  30_000,
		GasPrice:  feeCap,
		GasFeeCap: feeCap,
		GasTipCap: tipPerGas,
		Value:     uint256.NewInt(1),
	}
	sdb.SetTxContext(common.Hash{2}, 0, 1)
	gp := core.NewGasPool(hdr.GasLimit)
	res, err := core.ApplyMessage(evm, msg, gp)
	check("S2: user tx to EOA succeeded", err == nil && res.Err == nil, fmt.Sprintf("gasUsed=%d err=%v", res.UsedGas, err))
	txBal := sdb.Finalise(cfg.Rules(hdr.Number, true, hdr.Time))
	blockBal.Merge(txBal)

	// PostExecution with 5 gwei withdrawal to HistoryStorageAddress
	withdrawals := types.Withdrawals{{Index: 0, Validator: 1, Address: params.HistoryStorageAddress, Amount: 5}}
	_, postBal, err := core.PostExecution(context.Background(), cfg, hdr.Number, hdr.Time, nil, withdrawals, evm, 2)
	check("S2: PostExecution succeeded", err == nil, fmt.Sprintf("err=%v", err))
	blockBal.Merge(postBal)

	// Verify storage writes AND fee+withdrawal credits all survived
	gotSlot1 := sdb.GetState(params.HistoryStorageAddress, common.BigToHash(big.NewInt(1)))
	gotSlot2 := sdb.GetState(params.HistoryStorageAddress, common.BigToHash(big.NewInt(2))).Big().Uint64()
	expectedTip := new(uint256.Int).Mul(tipPerGas, uint256.NewInt(res.UsedGas))
	expectedWd := uint256.NewInt(5_000_000_000)
	expectedBal := new(uint256.Int).Add(initialBal, expectedTip)
	expectedBal.Add(expectedBal, expectedWd)
	gotBal := sdb.GetBalance(params.HistoryStorageAddress)

	check("S2: EIP-2935 parentHash storage persisted", gotSlot1 == parent.Hash(), fmt.Sprintf("slot1=%s", gotSlot1.Hex()[:18]))
	check("S2: EIP-2935 saw pre-tx balance 1000", gotSlot2 == 1000, fmt.Sprintf("slot2=%d", gotSlot2))
	check("S2: coinbase balance = initial + tip + withdrawal", gotBal.Cmp(expectedBal) == 0, fmt.Sprintf("got=%s expected=%s", gotBal.Dec(), expectedBal.Dec()))

	accBal := blockBal.Accounts[params.HistoryStorageAddress]
	hasSlot1Write := accBal != nil && accBal.StorageWrites[common.BigToHash(big.NewInt(1))][0] == parent.Hash()
	hasIdx1Bal := accBal != nil && accBal.BalanceChanges[1] != nil
	hasIdx2Bal := accBal != nil && accBal.BalanceChanges[2] != nil && accBal.BalanceChanges[2].Cmp(expectedBal) == 0
	check("S2: merged BAL retains index-0 storage write + index-1/2 balance changes",
		hasSlot1Write && hasIdx1Bal && hasIdx2Bal,
		fmt.Sprintf("slot1@0=%v bal@1=%v bal@2=%v", hasSlot1Write, hasIdx1Bal, hasIdx2Bal))
}

func testSurface3Ordering() {
	fmt.Println("=== Surface 3: Pre-block & post-block ordering ===")
	cfg := mkAmsterdamConfig()

	mkTagCaller := func(tag byte, returnSelfBalance bool) []byte {
		var a asm
		a.emitCallWriteHelper(seqTrackerAddr, uint16(tag))
		if returnSelfBalance {
			a.op(vm.SELFBALANCE)
			a.push1(0)
			a.op(vm.MSTORE)
			a.push1(32)
			a.push1(0)
			a.op(vm.RETURN)
		} else {
			a.op(vm.STOP)
		}
		return a.b
	}

	sdb := mkState(map[common.Address]accSpec{
		seqTrackerAddr:                   {code: buildSeqTracker()},
		params.BeaconRootsAddress:        {code: mkTagCaller(0x01, false)},
		params.HistoryStorageAddress:     {code: mkTagCaller(0x02, false)},
		params.WithdrawalQueueAddress:    {code: mkTagCaller(0x11, true)},
		params.ConsolidationQueueAddress: {code: mkTagCaller(0x22, false)},
		params.BuilderDepositAddress:     {code: mkTagCaller(0x33, false)},
		params.BuilderExitAddress:        {code: mkTagCaller(0x44, false)},
	})

	hdr := mkHeader(coinbaseAddr, big.NewInt(1_000_000_000), 0)
	evm := mkEVM(sdb, cfg, hdr)
	parent := &types.Header{Number: big.NewInt(9)}
	beaconRoot := common.HexToHash("0x3333333333333333333333333333333333333333333333333333333333333333")

	core.PreExecution(context.Background(), &beaconRoot, parent, cfg, evm, hdr.Number, hdr.Time)
	preSeq := sdb.GetState(seqTrackerAddr, common.Hash{}).Big().Uint64()
	check("S3a: pre-block order 4788 (0x01) -> 2935 (0x02)", preSeq == 0x0102, fmt.Sprintf("seq=0x%04x", preSeq))

	// Withdrawal of 7 gwei to WithdrawalQueueAddress before EIP-7002 executes
	withdrawals := types.Withdrawals{{Index: 0, Validator: 1, Address: params.WithdrawalQueueAddress, Amount: 7}}
	reqs, _, err := core.PostExecution(context.Background(), cfg, hdr.Number, hdr.Time, nil, withdrawals, evm, 1)
	check("S3b: PostExecution succeeded", err == nil && len(reqs) == 1, fmt.Sprintf("err=%v reqCount=%d", err, len(reqs)))
	if len(reqs) == 1 {
		seenBal := new(big.Int).SetBytes(reqs[0][1:33]).Uint64()
		check("S3b: EIP-4895 withdrawal credited BEFORE EIP-7002", seenBal == 7_000_000_000, fmt.Sprintf("7002 SELFBALANCE=%d", seenBal))
	}
	fullSeq := sdb.GetState(seqTrackerAddr, common.Hash{}).Big().Uint64()
	check("S3b: post-block order 7002->7251->8282_dep->8282_exit", fullSeq == 0x010211223344, fmt.Sprintf("seq=0x%012x", fullSeq))
}

func testSurface4DelegatedSystemContract() {
	fmt.Println("=== Surface 4: EIP-7702 delegated system contract (Amsterdam) ===")
	cfg := mkAmsterdamConfig()

	// Target code measures:
	//   word 0 (mem[0..32]):  entry GAS at PC=0
	//   word 1 (mem[32..64]): gas cost of BALANCE(delegateTarget)
	//   word 2 (mem[64..96]): gas cost of BALANCE(COINBASE)
	//   word 3 (mem[96..128]): gas cost of BALANCE(0x00..00)
	var target asm
	// word 0: GAS -> mem[0]
	target.op(vm.GAS)
	target.push1(0)
	target.op(vm.MSTORE)
	// helper to measure BALANCE(addr):
	//   g0 = GAS; PUSH20 addr; BALANCE; POP; g1 = GAS; delta = g0 - g1 - 7
	//   (overhead between g0 and g1: PUSH20=3, POP=2, GAS=2 -> 7)
	measureBal := func(addr common.Address, memOff byte) {
		target.op(vm.GAS)
		target.push20(addr)
		target.op(vm.BALANCE, vm.POP)
		target.op(vm.GAS)
		target.op(vm.SWAP1, vm.SUB)
		target.push1(7)
		target.op(vm.SWAP1, vm.SUB)
		target.push1(memOff)
		target.op(vm.MSTORE)
	}
	measureBal(delegateTarget, 32)
	measureBal(coinbaseAddr, 64)
	measureBal(common.Address{}, 96)
	target.push1(128)
	target.push1(0)
	target.op(vm.RETURN)

	// 23-byte EIP-7702 delegation designator: 0xef0100 || delegateTarget
	delegationCode := append([]byte{0xef, 0x01, 0x00}, delegateTarget.Bytes()...)

	sdb := mkState(map[common.Address]accSpec{
		params.WithdrawalQueueAddress: {code: delegationCode},
		delegateTarget:                {code: target.b},
	})
	hdr := mkHeader(coinbaseAddr, big.NewInt(1_000_000_000), 0)
	evm := mkEVM(sdb, cfg, hdr)
	rules := cfg.Rules(hdr.Number, true, hdr.Time)

	var reqs [][]byte
	outBal := bal.NewConstructionBlockAccessList()
	err := core.ProcessWithdrawalQueue(&reqs, rules, evm, 1, outBal)
	check("S4: delegated EIP-7002 call succeeded", err == nil && len(reqs) == 1 && len(reqs[0]) == 129,
		fmt.Sprintf("err=%v len=%d", err, len(reqs[0])))
	if len(reqs) == 1 && len(reqs[0]) == 129 {
		entryGas := new(big.Int).SetBytes(reqs[0][1:33]).Uint64()
		balTargetCost := new(big.Int).SetBytes(reqs[0][33:65]).Uint64()
		balCoinbaseCost := new(big.Int).SetBytes(reqs[0][65:97]).Uint64()
		balZeroCost := new(big.Int).SetBytes(reqs[0][97:129]).Uint64()
		_, targetInBal := outBal.Accounts[delegateTarget]

		check("S4: delegation target recorded in BAL", targetInBal, fmt.Sprintf("targetInBal=%v", targetInBal))
		check("S4 [DIVERGENCE CONFIRMED]: geth entry GAS omits 3000 cold target charge (29,999,998 vs spec 29,996,998)",
			entryGas == 30_000_000-2, fmt.Sprintf("entryGas=%d", entryGas))
		check("S4 [DIVERGENCE CONFIRMED]: geth leaves delegation target COLD (BALANCE cost=3000 vs spec 100)",
			balTargetCost == 3000, fmt.Sprintf("BALANCE(target)=%d", balTargetCost))
		check("S4 [DIVERGENCE CONFIRMED]: geth leaves real COINBASE COLD (3000) while warming 0x00..00 (100)",
			balCoinbaseCost == 3000 && balZeroCost == 100,
			fmt.Sprintf("BALANCE(coinbase)=%d BALANCE(0x0)=%d", balCoinbaseCost, balZeroCost))
	}
}

func testSurface5CoinbaseAndBlobBaseFee() {
	fmt.Println("=== Surface 5: COINBASE, BLOBBASEFEE, BASEFEE inside system call ===")
	cfg := mkAmsterdamConfig()

	// Return [COINBASE, BLOBBASEFEE, BASEFEE] (96 bytes)
	var code asm
	code.op(vm.COINBASE)
	code.push1(0)
	code.op(vm.MSTORE)
	code.op(vm.BLOBBASEFEE)
	code.push1(32)
	code.op(vm.MSTORE)
	code.op(vm.BASEFEE)
	code.push1(64)
	code.op(vm.MSTORE)
	code.push1(96)
	code.push1(0)
	code.op(vm.RETURN)

	sdb := mkState(map[common.Address]accSpec{
		params.WithdrawalQueueAddress: {code: code.b},
	})
	baseFee := big.NewInt(12_345_678_900)
	excessBlobGas := uint64(25_000_000)
	hdr := mkHeader(coinbaseAddr, baseFee, excessBlobGas)
	expectedBlobFee := eip4844.CalcBlobFee(cfg, hdr)
	evm := mkEVM(sdb, cfg, hdr)
	rules := cfg.Rules(hdr.Number, true, hdr.Time)

	var reqs [][]byte
	outBal := bal.NewConstructionBlockAccessList()
	err := core.ProcessWithdrawalQueue(&reqs, rules, evm, 1, outBal)
	check("S5: system call returned 96 bytes", err == nil && len(reqs) == 1 && len(reqs[0]) == 97,
		fmt.Sprintf("err=%v", err))
	if len(reqs) == 1 && len(reqs[0]) == 97 {
		gotCoinbase := common.BytesToAddress(reqs[0][13:33])
		gotBlobFee := new(big.Int).SetBytes(reqs[0][33:65])
		gotBaseFee := new(big.Int).SetBytes(reqs[0][65:97])

		check("S5: COINBASE matches header.Coinbase", gotCoinbase == coinbaseAddr,
			fmt.Sprintf("got=%s", gotCoinbase.Hex()))
		check("S5: BLOBBASEFEE matches CalcBlobFee (> 1 wei; ethrex returns 0)",
			gotBlobFee.Cmp(expectedBlobFee) == 0 && gotBlobFee.Cmp(big.NewInt(1)) > 0,
			fmt.Sprintf("got=%s expected=%s", gotBlobFee.String(), expectedBlobFee.String()))
		check("S5: BASEFEE matches header.BaseFee (ethrex returns 0)",
			gotBaseFee.Cmp(baseFee) == 0,
			fmt.Sprintf("got=%s expected=%s", gotBaseFee.String(), baseFee.String()))
	}
}

func testSurface6RevertReadsAndSystemAddressBalance() {
	fmt.Println("=== Surface 6: 4788/2935 revert BAL reads & BALANCE(SYSTEM_ADDRESS) ===")
	cfg := mkAmsterdamConfig()
	hdr := mkHeader(coinbaseAddr, big.NewInt(1_000_000_000), 0)
	parent := &types.Header{Number: big.NewInt(9)}
	beaconRoot := common.HexToHash("0x4444444444444444444444444444444444444444444444444444444444444444")

	// 6a: 4788 reads slot 0x42, writes slot 0x99 = 0x1234, then REVERT(0, 0).
	var rev4788 asm
	rev4788.push1(0x42)
	rev4788.op(vm.SLOAD, vm.POP)
	rev4788.push2(0x1234)
	rev4788.push1(0x99)
	rev4788.op(vm.SSTORE)
	rev4788.push1(0)
	rev4788.push1(0)
	rev4788.op(vm.REVERT)

	sdb6a := mkState(map[common.Address]accSpec{
		params.BeaconRootsAddress:    {code: rev4788.b},
		params.HistoryStorageAddress: {code: []byte{byte(vm.STOP)}},
	})
	evm6a := mkEVM(sdb6a, cfg, hdr)
	preBal := core.PreExecution(context.Background(), &beaconRoot, parent, cfg, evm6a, hdr.Number, hdr.Time)

	slot42 := common.BigToHash(big.NewInt(0x42))
	slot99 := common.BigToHash(big.NewInt(0x99))
	gotSlot99 := sdb6a.GetState(params.BeaconRootsAddress, slot99)
	acc4788 := preBal.Accounts[params.BeaconRootsAddress]
	_, hasRead42 := acc4788.StorageReads[slot42]
	_, hasRead99 := acc4788.StorageReads[slot99]
	writesEmpty := len(acc4788.StorageWrites) == 0
	check("S6a: reverted EIP-4788 dropped storage write", gotSlot99 == (common.Hash{}), fmt.Sprintf("slot99=%s", gotSlot99.Hex()))
	check("S6a: reverted EIP-4788 retained BAL reads (0x42, 0x99) and dropped BAL writes",
		hasRead42 && hasRead99 && writesEmpty,
		fmt.Sprintf("read42=%v read99=%v writesEmpty=%v", hasRead42, hasRead99, writesEmpty))

	// 6b: SYSTEM_ADDRESS in BAL only when bytecode explicitly reads BALANCE(CALLER)
	// Case 1: CALLER; POP; STOP (no state lookup on SYSTEM_ADDRESS)
	noReadCode := []byte{byte(vm.CALLER), byte(vm.POP), byte(vm.STOP)}
	sdbNoRead := mkState(map[common.Address]accSpec{
		params.WithdrawalQueueAddress: {code: noReadCode},
	})
	evmNoRead := mkEVM(sdbNoRead, cfg, hdr)
	balNoRead := bal.NewConstructionBlockAccessList()
	var reqs1 [][]byte
	err := core.ProcessWithdrawalQueue(&reqs1, cfg.Rules(hdr.Number, true, hdr.Time), evmNoRead, 1, balNoRead)
	_, sysInBalNoRead := balNoRead.Accounts[params.SystemAddress]
	check("S6b: normal system call excludes SYSTEM_ADDRESS from BAL",
		err == nil && !sysInBalNoRead,
		fmt.Sprintf("err=%v sysInBal=%v", err, sysInBalNoRead))

	// Case 2: CALLER; BALANCE; POP; STOP (explicit state read of SYSTEM_ADDRESS)
	readSysCode := []byte{byte(vm.CALLER), byte(vm.BALANCE), byte(vm.POP), byte(vm.STOP)}
	sdbRead := mkState(map[common.Address]accSpec{
		params.WithdrawalQueueAddress: {code: readSysCode},
	})
	evmRead := mkEVM(sdbRead, cfg, hdr)
	balRead := bal.NewConstructionBlockAccessList()
	var reqs2 [][]byte
	err = core.ProcessWithdrawalQueue(&reqs2, cfg.Rules(hdr.Number, true, hdr.Time), evmRead, 1, balRead)
	_, sysInBalRead := balRead.Accounts[params.SystemAddress]
	check("S6b: explicit BALANCE(CALLER) includes SYSTEM_ADDRESS in BAL (ethrex suppresses it)",
		err == nil && sysInBalRead,
		fmt.Sprintf("err=%v sysInBal=%v", err, sysInBalRead))
}

func main() {
	testSurface1TransientIsolation()
	testSurface2CoinbaseIsSystemContract()
	testSurface3Ordering()
	testSurface4DelegatedSystemContract()
	testSurface5CoinbaseAndBlobBaseFee()
	testSurface6RevertReadsAndSystemAddressBalance()

	fmt.Printf("\nSUMMARY: %d checks, %d failures\n", checks, failures)
	if failures > 0 {
		os.Exit(1)
	}
}
