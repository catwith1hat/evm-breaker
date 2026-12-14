// check_eip8038_constants_sstore.go — empirical verification probe for
// item #207 against vendor/go-ethereum (Amsterdam / Glamsterdam EL):
//
//   Surface 1: Exact Amsterdam gas schedule constants in params
//     - Verifies all EIP-8038 / EIP-2780 / EIP-8037 / EIP-7981 constants against
//       frozen spec values.
//
//   Surface 2: IntrinsicGas and FloorDataGas decomposition under Amsterdam
//     - Self-transfer, zero-value call, value transfer, CREATE (value=0 vs value>0),
//       EIP-2930 access list + EIP-7981 data surcharge, EIP-7702 auth tuple.
//
//   Surface 3: Live Amsterdam EVM opcode gas metering
//     - EXTCODESIZE / EXTCODECOPY (200 warm / 3,100 cold) vs BALANCE / EXTCODEHASH
//       (100 warm / 3,000 cold), SSTORE cold noop (2,100), cold create (12,100 +
//       97,920 state), cold clear refund (11,616), CALL with value (11,300 + access),
//       CREATE (12,000 + 183,600 state).
//
//   Surface 4: Cold SSTORE gas-before-read EIP-7928 BAL gate (EIPs#11854)
//     - SSTORE at gas_left == 2,300 halts OOG without adding the cold slot to BAL
//       StorageReads or StorageWrites.
//     - SSTORE at gas_left == 2,301 passes the access gate, reads the slot into BAL
//       StorageReads, and halts OOG on STORAGE_WRITE without adding to StorageWrites.
//     - SSTORE with ample gas succeeds and records the slot in BAL StorageWrites.
//
//   Surface 5: Synthetic-state EIP-7702 authority Empty() vs Exist() split
//     - Against a pre-existing EIP-161-empty trie leaf (balance=0, nonce=0, code=""),
//       geth evaluates st.state.Empty(authority) == true (core/state_transition.go:1221)
//       and charges +183,600 state gas (AccountCreationSize * CostPerStateByte),
//       causing runtime OOG at tight gas_limit = 67,006 and +183,600 extra gas used
//       at ample gas_limit = 500,000, whereas the other 5 clients check Exist().
//
// Run from the go-ethereum vendor tree:
//   cd vendor/go-ethereum && go run ../../items/207/probe/check_eip8038_constants_sstore.go
package main

import (
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

var (
	checks   int
	failures int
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

func checkEq(name string, got, want uint64) {
	check(name, got == want, fmt.Sprintf("got=%d want=%d", got, want))
}

func amsterdamConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	zero := uint64(0)
	cfg.OsakaTime = &zero
	cfg.AmsterdamTime = &zero
	return &cfg
}

func mkBlockContext(gasLimit uint64) vm.BlockContext {
	return vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		BlockNumber:      big.NewInt(1),
		Time:             1000,
		Random:           &common.Hash{},
		Difficulty:       big.NewInt(0),
		BaseFee:          big.NewInt(0),
		BlobBaseFee:      big.NewInt(0),
		GasLimit:         gasLimit,
		CostPerStateByte: params.CostPerStateByte,
	}
}

type accountSpec struct {
	balance *uint256.Int
	nonce   uint64
	code    []byte
	storage map[common.Hash]common.Hash
}

func mkState(alloc map[common.Address]accountSpec, commitEmpty bool) (*state.StateDB, common.Hash, state.Database) {
	db := state.NewDatabaseForTesting()
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	for addr, acc := range alloc {
		sdb.CreateAccount(addr)
		if acc.balance != nil {
			sdb.AddBalance(addr, acc.balance, tracing.BalanceChangeUnspecified)
		}
		if acc.nonce != 0 {
			sdb.SetNonce(addr, acc.nonce, tracing.NonceChangeUnspecified)
		}
		if len(acc.code) > 0 {
			sdb.SetCode(addr, acc.code, tracing.CodeChangeUnspecified)
		}
		for k, v := range acc.storage {
			sdb.SetState(addr, k, v)
		}
	}
	// Commit with IsEIP158=false when commitEmpty is true so synthetic EIP-161-empty
	// leaves survive trie commit as pre-state accounts.
	rules := params.Rules{IsEIP158: !commitEmpty}
	root, err := sdb.Commit(rules, 0)
	if err != nil {
		panic(err)
	}
	fresh, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return fresh, root, db
}

func applyAmsterdamTx(
	sdb *state.StateDB,
	cfg *params.ChainConfig,
	msg *core.Message,
	hooks *tracing.Hooks,
) (*core.ExecutionResult, *bal.ConstructionBlockAccessList, error) {
	sdb.SetTxContext(common.HexToHash("0x01"), 0, 1)
	evm := vm.NewEVM(mkBlockContext(100_000_000), sdb, cfg, vm.Config{NoBaseFee: true, Tracer: hooks})
	gp := core.NewGasPool(100_000_000)
	res, err := core.ApplyMessage(evm, msg, gp)
	if err != nil {
		return nil, nil, err
	}
	rules := cfg.Rules(big.NewInt(1), true, 1000)
	txBal := sdb.Finalise(rules)
	return res, txBal, nil
}

// measureOpCosts runs a single tx calling `contract` and returns all observed
// opcode execution-gas costs (as reported by OnOpcode) for the given opcode.
func measureOpCosts(sdb *state.StateDB, cfg *params.ChainConfig, sender, target common.Address, wantOp vm.OpCode) ([]uint64, *core.ExecutionResult) {
	var costs []uint64
	hooks := &tracing.Hooks{
		OnOpcode: func(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, rData []byte, depth int, err error) {
			if vm.OpCode(op) == wantOp {
				costs = append(costs, cost)
			}
		},
	}
	msg := &core.Message{
		From:      sender,
		To:        &target,
		GasLimit:  1_000_000,
		GasPrice:  uint256.NewInt(0),
		GasFeeCap: uint256.NewInt(0),
		GasTipCap: uint256.NewInt(0),
		Value:     uint256.NewInt(0),
	}
	res, _, err := applyAmsterdamTx(sdb, cfg, msg, hooks)
	if err != nil {
		panic(err)
	}
	return costs, res
}

// push20 emits PUSH20 <addr>.
func push20(addr common.Address) []byte {
	out := make([]byte, 0, 21)
	out = append(out, byte(vm.PUSH20))
	out = append(out, addr.Bytes()...)
	return out
}

// push4 emits PUSH4 <v>.
func push4(v uint32) []byte {
	return []byte{byte(vm.PUSH4), byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

func main() {
	cfg := amsterdamConfig()
	rules := cfg.Rules(big.NewInt(1), true, 1000)

	fmt.Println("=== Surface 1: Amsterdam EIP-8038 / EIP-2780 / EIP-8037 constants ===")
	checkEq("TxBaseCost2780", params.TxBaseCost2780, 12_000)
	checkEq("TxValueCost2780", params.TxValueCost2780, 6_000)
	checkEq("AccountWriteAmsterdam", params.AccountWriteAmsterdam, 9_000)
	checkEq("ColdAccountAccessAmsterdam", params.ColdAccountAccessAmsterdam, 3_000)
	checkEq("ColdStorageAccessAmsterdam", params.ColdStorageAccessAmsterdam, 2_100)
	checkEq("WarmAccountAccessAmsterdam", params.WarmAccountAccessAmsterdam, 100)
	checkEq("WarmStorageAccessAmsterdam", params.WarmStorageAccessAmsterdam, 100)
	checkEq("StorageWriteAmsterdam", params.StorageWriteAmsterdam, 10_000)
	checkEq("CreateAccessAmsterdam", params.CreateAccessAmsterdam, 12_000)
	checkEq("CallValueTransferAmsterdam", params.CallValueTransferAmsterdam, 11_300)
	checkEq("CallStipend", params.CallStipend, 2_300)
	checkEq("SstoreSentryGasEIP2200", params.SstoreSentryGasEIP2200, 2_300)
	checkEq("StorageClearRefundAmsterdam", params.StorageClearRefundAmsterdam, 11_616)
	checkEq("TxAccessListAddressGasAmsterdam", params.TxAccessListAddressGasAmsterdam, 2_900)
	checkEq("TxAccessListStorageKeyGasAmsterdam", params.TxAccessListStorageKeyGasAmsterdam, 2_000)
	checkEq("ExecutionPerAuthBaseCost", params.ExecutionPerAuthBaseCost, 7_816)
	checkEq("AccountCreationStateGas (120*1530)", params.AccountCreationSize*params.CostPerStateByte, 183_600)
	checkEq("StorageCreationStateGas (64*1530)", params.StorageCreationSize*params.CostPerStateByte, 97_920)
	checkEq("AuthCreationStateGas (23*1530)", params.AuthorizationCreationSize*params.CostPerStateByte, 35_190)

	fmt.Println("\n=== Surface 2: Amsterdam IntrinsicGas & FloorDataGas decomposition ===")
	from := common.HexToAddress("0x1000000000000000000000000000000000000001")
	to := common.HexToAddress("0x2000000000000000000000000000000000000002")
	zero := uint256.NewInt(0)
	one := uint256.NewInt(1)

	ig, err := core.IntrinsicGas(nil, nil, nil, from, &from, one, rules)
	fg, err2 := core.FloorDataGas(rules, from, &from, one, nil, nil)
	check("self-transfer intrinsic=12000 floor=12000", err == nil && err2 == nil && ig == 12_000 && fg == 12_000,
		fmt.Sprintf("intrinsic=%d floor=%d", ig, fg))

	ig, err = core.IntrinsicGas(nil, nil, nil, from, &to, zero, rules)
	fg, err2 = core.FloorDataGas(rules, from, &to, zero, nil, nil)
	check("zero-value call intrinsic=15000 floor=15000", err == nil && err2 == nil && ig == 15_000 && fg == 15_000,
		fmt.Sprintf("intrinsic=%d floor=%d", ig, fg))

	ig, err = core.IntrinsicGas(nil, nil, nil, from, &to, one, rules)
	fg, err2 = core.FloorDataGas(rules, from, &to, one, nil, nil)
	check("value call intrinsic=21000 floor=21000", err == nil && err2 == nil && ig == 21_000 && fg == 21_000,
		fmt.Sprintf("intrinsic=%d floor=%d", ig, fg))

	ig0, err := core.IntrinsicGas(nil, nil, nil, from, nil, zero, rules)
	ig1, err2 := core.IntrinsicGas(nil, nil, nil, from, nil, one, rules)
	fg1, err3 := core.FloorDataGas(rules, from, nil, one, nil, nil)
	check("CREATE tx value=0 vs value>0 both intrinsic=24000 floor=24000",
		err == nil && err2 == nil && err3 == nil && ig0 == 24_000 && ig1 == 24_000 && fg1 == 24_000,
		fmt.Sprintf("val0=%d val1=%d floor=%d", ig0, ig1, fg1))

	al := types.AccessList{{Address: common.HexToAddress("0x3333"), StorageKeys: []common.Hash{common.HexToHash("0x01")}}}
	ig, err = core.IntrinsicGas(nil, al, nil, from, &to, zero, rules)
	fg, err2 = core.FloorDataGas(rules, from, &to, zero, nil, al)
	// 15,000 + (2,900 + 20*64=1,280) + (2,000 + 32*64=2,048) = 23,228; floor = 15,000 + 1,280 + 2,048 = 18,328
	check("access-list + EIP-7981 data surcharge intrinsic=23228 floor=18328",
		err == nil && err2 == nil && ig == 23_228 && fg == 18_328,
		fmt.Sprintf("intrinsic=%d floor=%d", ig, fg))

	auths := []types.SetCodeAuthorization{{Address: common.HexToAddress("0x4444")}}
	ig, err = core.IntrinsicGas(nil, nil, auths, from, &to, zero, rules)
	fg, err2 = core.FloorDataGas(rules, from, &to, zero, nil, nil)
	check("EIP-7702 1-auth intrinsic=22816 floor=15000",
		err == nil && err2 == nil && ig == 22_816 && fg == 15_000,
		fmt.Sprintf("intrinsic=%d floor=%d", ig, fg))

	fmt.Println("\n=== Surface 3: Live Amsterdam EVM opcode gas metering ===")
	sender := common.HexToAddress("0x1000000000000000000000000000000000000010")
	runner := common.HexToAddress("0x2000000000000000000000000000000000000020")
	probeTarget := common.HexToAddress("0x3000000000000000000000000000000000000030")
	eth10 := new(uint256.Int).Mul(uint256.NewInt(10), uint256.NewInt(1e18))

	// 3a. EXTCODESIZE cold (3,100) then warm (200)
	codeExtSize := append(append(push20(probeTarget), byte(vm.EXTCODESIZE), byte(vm.POP)),
		append(push20(probeTarget), byte(vm.EXTCODESIZE), byte(vm.POP), byte(vm.STOP))...)
	sdb, _, _ := mkState(map[common.Address]accountSpec{
		sender:      {balance: eth10},
		runner:      {code: codeExtSize},
		probeTarget: {code: []byte{byte(vm.STOP)}},
	}, false)
	costs, res := measureOpCosts(sdb, cfg, sender, runner, vm.EXTCODESIZE)
	check("EXTCODESIZE cold=3100 warm=200",
		res.Err == nil && len(costs) == 2 && costs[0] == 3_100 && costs[1] == 200,
		fmt.Sprintf("costs=%v err=%v", costs, res.Err))

	// 3b. EXTCODECOPY (0 bytes) cold (3,100) then warm (200)
	extCopyOnce := func() []byte {
		b := []byte{byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0)}
		b = append(b, push20(probeTarget)...)
		b = append(b, byte(vm.EXTCODECOPY))
		return b
	}
	codeExtCopy := append(extCopyOnce(), append(extCopyOnce(), byte(vm.STOP))...)
	sdb, _, _ = mkState(map[common.Address]accountSpec{
		sender:      {balance: eth10},
		runner:      {code: codeExtCopy},
		probeTarget: {code: []byte{byte(vm.STOP)}},
	}, false)
	costs, res = measureOpCosts(sdb, cfg, sender, runner, vm.EXTCODECOPY)
	check("EXTCODECOPY(len=0) cold=3100 warm=200",
		res.Err == nil && len(costs) == 2 && costs[0] == 3_100 && costs[1] == 200,
		fmt.Sprintf("costs=%v err=%v", costs, res.Err))

	// 3c. BALANCE cold (3,000) then warm (100)
	codeBalance := append(append(push20(probeTarget), byte(vm.BALANCE), byte(vm.POP)),
		append(push20(probeTarget), byte(vm.BALANCE), byte(vm.POP), byte(vm.STOP))...)
	sdb, _, _ = mkState(map[common.Address]accountSpec{
		sender:      {balance: eth10},
		runner:      {code: codeBalance},
		probeTarget: {balance: one},
	}, false)
	costs, res = measureOpCosts(sdb, cfg, sender, runner, vm.BALANCE)
	check("BALANCE cold=3000 warm=100",
		res.Err == nil && len(costs) == 2 && costs[0] == 3_000 && costs[1] == 100,
		fmt.Sprintf("costs=%v err=%v", costs, res.Err))

	// 3d. EXTCODEHASH cold (3,000) then warm (100)
	codeExtHash := append(append(push20(probeTarget), byte(vm.EXTCODEHASH), byte(vm.POP)),
		append(push20(probeTarget), byte(vm.EXTCODEHASH), byte(vm.POP), byte(vm.STOP))...)
	sdb, _, _ = mkState(map[common.Address]accountSpec{
		sender:      {balance: eth10},
		runner:      {code: codeExtHash},
		probeTarget: {code: []byte{byte(vm.STOP)}},
	}, false)
	costs, res = measureOpCosts(sdb, cfg, sender, runner, vm.EXTCODEHASH)
	check("EXTCODEHASH cold=3000 warm=100",
		res.Err == nil && len(costs) == 2 && costs[0] == 3_000 && costs[1] == 100,
		fmt.Sprintf("costs=%v err=%v", costs, res.Err))

	// 3e. SSTORE cold noop (2,100 exec, 0 state), cold create (12,100 exec, 97,920 state),
	//     and cold clear (12,100 exec, 11,616 refund)
	// Slot 0x01=0 (noop 0->0), Slot 0x02=0 (create 0->1), Slot 0x03=1 (clear 1->0)
	codeSstore := []byte{
		byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x01, byte(vm.SSTORE), // cold noop: 2,100
		byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x02, byte(vm.SSTORE), // cold create: 12,100 + 97,920 state
		byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x03, byte(vm.SSTORE), // cold clear: 12,100, refund 11,616
		byte(vm.STOP),
	}
	sdb, _, _ = mkState(map[common.Address]accountSpec{
		sender: {balance: eth10},
		runner: {
			code:    codeSstore,
			storage: map[common.Hash]common.Hash{common.HexToHash("0x03"): common.HexToHash("0x01")},
		},
	}, false)
	var observedRefund uint64
	sdbHooks := &tracing.Hooks{
		OnOpcode: func(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, rData []byte, depth int, err error) {
			if vm.OpCode(op) == vm.SSTORE {
				costs = append(costs, cost)
			}
		},
		OnGasChangeV2: nil,
	}
	costs = nil
	msg := &core.Message{
		From:      sender,
		To:        &runner,
		GasLimit:  1_000_000,
		GasPrice:  zero,
		GasFeeCap: zero,
		GasTipCap: zero,
		Value:     zero,
	}
	res, _, err = applyAmsterdamTx(sdb, cfg, msg, sdbHooks)
	if err != nil {
		panic(err)
	}
	// Total exec gas = 15,000 intrinsic + 6*PUSH1(18) + 2,100 + 12,100 + 12,100 = 41,318
	// State gas = 97,920; gross total = 139,238; EIP-3529 refund cap = 139,238/5 = 27,847 >= 11,616
	// Net UsedGas = 139,238 - 11,616 = 127,622
	observedRefund = (15_000 + 18 + 2_100 + 12_100 + 12_100 + 97_920) - res.UsedGas
	check("SSTORE cold noop=2100, create=12100+97920s, clear=12100 refund=11616",
		res.Err == nil && len(costs) == 3 &&
			costs[0] == 2_100 && costs[1] == 12_100 && costs[2] == 12_100 &&
			observedRefund == 11_616,
		fmt.Sprintf("opCosts=%v usedGas=%d impliedRefund=%d", costs, res.UsedGas, observedRefund))

	// 3f. CALL with value (1 wei) to cold existing EOA: 3,000 cold + 11,300 CALL_VALUE = 14,300
	//     Note: target is EOA so stipend (2,300) is returned unused -> net tx gasdelta = 12,000
	codeCall := []byte{
		byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0),
		byte(vm.PUSH1), 0x01, // value = 1
	}
	codeCall = append(codeCall, push20(probeTarget)...)
	codeCall = append(codeCall, byte(vm.PUSH0), byte(vm.CALL), byte(vm.POP), byte(vm.STOP))
	sdb, _, _ = mkState(map[common.Address]accountSpec{
		sender:      {balance: eth10},
		runner:      {balance: eth10, code: codeCall},
		probeTarget: {balance: one},
	}, false)
	costs, res = measureOpCosts(sdb, cfg, sender, runner, vm.CALL)
	// In geth OnOpcode, CALL cost includes 0 forwarded + 3,000 cold + 11,300 CALL_VALUE = 14,300
	check("CALL value=1 to cold existing EOA opCost=14300 (3000+11300)",
		res.Err == nil && len(costs) == 1 && costs[0] == 14_300,
		fmt.Sprintf("costs=%v usedGas=%d", costs, res.UsedGas))

	// 3g. CREATE (empty initcode to fresh address): 12,000 exec + 183,600 state gas
	codeCreate := []byte{byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.CREATE), byte(vm.POP), byte(vm.STOP)}
	sdb, _, _ = mkState(map[common.Address]accountSpec{
		sender: {balance: eth10},
		runner: {balance: eth10, code: codeCreate},
	}, false)
	costs, res = measureOpCosts(sdb, cfg, sender, runner, vm.CREATE)
	// Total UsedGas = 15,000 intrinsic + 3*PUSH0(6) + 12,000 CREATE + POP(2) + 183,600 state = 210,608
	check("CREATE empty initcode exec=12000 state=183600 totalUsedGas=210608",
		res.Err == nil && len(costs) == 1 && costs[0] == 12_000 && res.UsedGas == 210_608,
		fmt.Sprintf("opCost=%v usedGas=%d", costs, res.UsedGas))

	fmt.Println("\n=== Surface 4: Cold SSTORE gas-before-read EIP-7928 BAL gate ===")
	callerAddr := common.HexToAddress("0x4000000000000000000000000000000000000040")
	calleeAddr := common.HexToAddress("0x5000000000000000000000000000000000000050")
	targetSlot := common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000042")
	// Callee: PUSH1 0x01 (3 gas), PUSH1 0x42 (3 gas), SSTORE -> 6 gas spent before SSTORE
	calleeCode := []byte{byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x42, byte(vm.SSTORE), byte(vm.STOP)}

	runSstoreGate := func(childGas uint32) (callSuccess bool, inReads bool, inWrites bool, sstoreEntryGas uint64) {
		callerCode := []byte{byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0)}
		callerCode = append(callerCode, push20(calleeAddr)...)
		callerCode = append(callerCode, push4(childGas)...)
		callerCode = append(callerCode, byte(vm.CALL), byte(vm.PUSH1), 0x00, byte(vm.MSTORE), byte(vm.PUSH1), 0x20, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		s, _, _ := mkState(map[common.Address]accountSpec{
			sender:     {balance: eth10},
			callerAddr: {code: callerCode},
			calleeAddr: {code: calleeCode},
		}, false)
		hooks := &tracing.Hooks{
			OnOpcode: func(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, rData []byte, depth int, err error) {
				if depth == 2 && vm.OpCode(op) == vm.SSTORE {
					sstoreEntryGas = gas
				}
			},
		}
		m := &core.Message{
			From:      sender,
			To:        &callerAddr,
			GasLimit:  1_000_000,
			GasPrice:  zero,
			GasFeeCap: zero,
			GasTipCap: zero,
			Value:     zero,
		}
		r, b, e := applyAmsterdamTx(s, cfg, m, hooks)
		if e != nil || r.Err != nil {
			panic(fmt.Sprintf("outer call failed: err=%v vmerr=%v", e, r.Err))
		}
		callSuccess = len(r.ReturnData) == 32 && r.ReturnData[31] == 1
		if acc, ok := b.Accounts[calleeAddr]; ok {
			_, inReads = acc.StorageReads[targetSlot]
			_, inWrites = acc.StorageWrites[targetSlot]
		}
		return callSuccess, inReads, inWrites, sstoreEntryGas
	}

	okA, readA, writeA, entryA := runSstoreGate(2306) // 2306 - 6 = 2300 (hits <= 2300 sentry)
	check("cold SSTORE at gas_left=2300 -> OOG, excluded from BAL reads & writes",
		!okA && entryA == 2300 && !readA && !writeA,
		fmt.Sprintf("entryGas=%d success=%v inReads=%v inWrites=%v", entryA, okA, readA, writeA))

	okB, readB, writeB, entryB := runSstoreGate(2307) // 2307 - 6 = 2301 (>2300, >=2100, <12100)
	check("cold SSTORE at gas_left=2301 -> passes gate, in BAL StorageReads, OOG on write",
		!okB && entryB == 2301 && readB && !writeB,
		fmt.Sprintf("entryGas=%d success=%v inReads=%v inWrites=%v", entryB, okB, readB, writeB))

	okB2, readB2, writeB2, entryB2 := runSstoreGate(20_006) // 20,000 >= 12,100 exec, < 110,020 total with 97,920 state spill
	check("cold SSTORE at gas_left=20000 -> passes exec, OOG on state spill, in BAL StorageReads",
		!okB2 && entryB2 == 20_000 && readB2 && !writeB2,
		fmt.Sprintf("entryGas=%d success=%v inReads=%v inWrites=%v", entryB2, okB2, readB2, writeB2))

	okC, readC, writeC, entryC := runSstoreGate(200_006) // 200,000 >= 12,100 + 97,920 = 110,020
	check("cold SSTORE at gas_left=200000 -> succeeds, in BAL StorageWrites (not Reads)",
		okC && entryC == 200_000 && !readC && writeC,
		fmt.Sprintf("entryGas=%d success=%v inReads=%v inWrites=%v", entryC, okC, readC, writeC))

	fmt.Println("\n=== Surface 5: Synthetic-state EIP-7702 authority Empty() vs Exist() split ===")
	authKey, err := crypto.HexToECDSA("1111111111111111111111111111111111111111111111111111111111111111")
	if err != nil {
		panic(err)
	}
	authAddr := crypto.PubkeyToAddress(authKey.PublicKey)
	delegateTarget := common.HexToAddress("0x6000000000000000000000000000000000000060")
	otherEOA := common.HexToAddress("0x7000000000000000000000000000000000000070")

	signedAuth, err := types.SignSetCode(authKey, types.SetCodeAuthorization{
		ChainID: *uint256.NewInt(cfg.ChainID.Uint64()),
		Address: delegateTarget,
		Nonce:   0,
	})
	if err != nil {
		panic(err)
	}

	// Build synthetic pre-state containing an explicit EIP-161-empty account leaf for authAddr
	// (balance=0, nonce=0, code="").
	sdbEmpty1, _, _ := mkState(map[common.Address]accountSpec{
		sender:   {balance: eth10},
		otherEOA: {balance: one},
		authAddr: {}, // balance=0, nonce=0, code="" committed with IsEIP158=false
	}, true)

	check("synthetic pre-state has Exist(auth)==true AND Empty(auth)==true",
		sdbEmpty1.Exist(authAddr) && sdbEmpty1.Empty(authAddr),
		fmt.Sprintf("Exist=%v Empty=%v", sdbEmpty1.Exist(authAddr), sdbEmpty1.Empty(authAddr)))

	// Expected gas for the 5 Exist()-checking clients (besu, erigon, evm2/reth, ethrex, nethermind):
	//   intrinsic = 12,000 (TX_BASE) + 3,000 (COLD_ACCOUNT to) + 7,816 (EXECUTION_PER_AUTH_BASE) = 22,816
	//   runtime   = 9,000 (ACCOUNT_WRITE) + 35,190 (AUTH_BASE state) = 44,190
	//   total     = 67,006
	tightGas := uint64(67_006)
	resTight, _, err := applyAmsterdamTx(sdbEmpty1, cfg, &core.Message{
		From:                  sender,
		To:                    &otherEOA,
		GasLimit:              tightGas,
		GasPrice:              zero,
		GasFeeCap:             zero,
		GasTipCap:             zero,
		Value:                 zero,
		SetCodeAuthorizations: []types.SetCodeAuthorization{signedAuth},
	}, nil)
	if err != nil {
		panic(err)
	}
	check("geth at tight gas=67006 halts runtime OOG on Empty(auth) (5 peers succeed)",
		resTight.Err != nil && resTight.UsedGas == tightGas && len(sdbEmpty1.GetCode(authAddr)) == 0,
		fmt.Sprintf("err=%v usedGas=%d authCodeLen=%d", resTight.Err, resTight.UsedGas, len(sdbEmpty1.GetCode(authAddr))))

	// At ample gas_limit = 500,000, geth succeeds but charges +183,600 extra state gas (total 250,606 vs 67,006).
	sdbEmpty2, _, _ := mkState(map[common.Address]accountSpec{
		sender:   {balance: eth10},
		otherEOA: {balance: one},
		authAddr: {},
	}, true)
	resAmple, _, err := applyAmsterdamTx(sdbEmpty2, cfg, &core.Message{
		From:                  sender,
		To:                    &otherEOA,
		GasLimit:              500_000,
		GasPrice:              zero,
		GasFeeCap:             zero,
		GasTipCap:             zero,
		Value:                 zero,
		SetCodeAuthorizations: []types.SetCodeAuthorization{signedAuth},
	}, nil)
	if err != nil {
		panic(err)
	}
	check("geth at ample gas=500000 charges 250606 (+183600 state gas vs 67006 in 5 peers)",
		resAmple.Err == nil && resAmple.UsedGas == 67_006+183_600 && len(sdbEmpty2.GetCode(authAddr)) == 23,
		fmt.Sprintf("err=%v usedGas=%d delta=%d authCodeLen=%d", resAmple.Err, resAmple.UsedGas, resAmple.UsedGas-67_006, len(sdbEmpty2.GetCode(authAddr))))

	fmt.Printf("\nSUMMARY: %d checks, %d failures\n", checks, failures)
	if failures > 0 {
		os.Exit(1)
	}
}
