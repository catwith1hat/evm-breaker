// check_eip8037_cap_and_syscall_reservoir.go — empirical verification probe for
// item #192 against vendor/go-ethereum:
//
//   Surface 1: EIP-8037 TX_MAX_TOTAL_GAS_LIMIT = 2^32 - 1 (4,294,967,295)
//     - Exercises core.CheckGasLimitCap across Prague, Osaka, and Amsterdam at
//       2^24, 2^24+1, 2^32-1, 2^32, 2^63, and 2^64-1.
//     - Executes core.ApplyMessage under Amsterdam (block GasLimit = 5,000,000,000)
//       at tx.GasLimit = 2^32-1 (accepted; excess enters state-gas reservoir) vs
//       tx.GasLimit = 2^32 (rejected with core.ErrGasLimitTooHigh).
//
//   Surface 2: EIP-8037 system-call state-gas reservoir split
//     - Inspects the exact entry Gas{Execution, State} via tracing.Hooks.OnEnterV2
//       across all six Amsterdam system calls (EIP-4788, EIP-2935, EIP-7002,
//       EIP-7251, EIP-8282 builder deposit & builder exit) and Osaka pre-fork.
//     - Executes a live EVM bytecode probe via core.ProcessWithdrawalQueue under
//       Amsterdam that reads GAS at entry (verifying 30M - 2, not 31,566,720 - 2),
//       writes 16 new storage slots (draining the 1,566,720 reservoir with 0 spill),
//       and writes a 17th new storage slot (spilling exactly 97,920 into gas_left).
//
// Run from the go-ethereum vendor tree:
//   cd vendor/go-ethereum && go run ../../items/192/probe/check_eip8037_cap_and_syscall_reservoir.go
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

const (
	expectedMaxTxGas             uint64 = 1 << 24          // 16,777,216
	expectedMaxTxTotalGas        uint64 = (1 << 32) - 1    // 4,294,967,295
	expectedSysCallExecGas       uint64 = 30_000_000       // 30M regular gas
	expectedSstoreSetStateGas    uint64 = 64 * 1530        // 97,920
	expectedSysCallStateGas      uint64 = 16 * 64 * 1530   // 1,566,720
	expectedLegacyRevmSysCallGas uint64 = 30_000_000 + 16*64*1530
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

func mkChainConfig(osaka, amsterdam bool) *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	zero := uint64(0)
	if !osaka {
		cfg.OsakaTime = nil
	} else {
		cfg.OsakaTime = &zero
	}
	if amsterdam {
		cfg.AmsterdamTime = &zero
	} else {
		cfg.AmsterdamTime = nil
	}
	return &cfg
}

func mkState(alloc map[common.Address]struct {
	balance *uint256.Int
	code    []byte
}) *state.StateDB {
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

func mkEVM(sdb *state.StateDB, cfg *params.ChainConfig, blockGasLimit uint64, hooks *tracing.Hooks) *vm.EVM {
	ctx := vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		BlockNumber:      big.NewInt(1),
		Time:             1000,
		Random:           &common.Hash{},
		Difficulty:       big.NewInt(0),
		BaseFee:          big.NewInt(0),
		BlobBaseFee:      big.NewInt(0),
		GasLimit:         blockGasLimit,
		CostPerStateByte: params.CostPerStateByte,
	}
	return vm.NewEVM(ctx, sdb, cfg, vm.Config{NoBaseFee: true, Tracer: hooks})
}

// buildSysCallProbeBytecode builds EVM bytecode that:
//  1. Reads GAS at PC=0 and stores it at memory[0..32].
//  2. Executes 16 cold SSTORE(slot=1..16, val=1), recording GAS immediately
//     before slot 16 at memory[32..64] and immediately after slot 16 at memory[64..96].
//  3. Executes a 17th cold SSTORE(slot=17, val=1), recording GAS immediately
//     before slot 17 at memory[96..128] and immediately after slot 17 at memory[128..160].
//  4. Returns all 5 32-byte words (160 bytes).
func buildSysCallProbeBytecode() []byte {
	var code []byte
	emit := func(b ...byte) { code = append(code, b...) }
	// Record GAS -> MSTORE at offset
	recordGas := func(memOffset byte) {
		emit(0x5a)            // GAS
		emit(0x60, memOffset) // PUSH1 memOffset
		emit(0x52)            // MSTORE
	}
	// Cold new-slot SSTORE(slot, 1)
	sstoreSlot := func(slot byte) {
		emit(0x60, 0x01) // PUSH1 1 (value)
		emit(0x60, slot) // PUSH1 slot (key)
		emit(0x55)       // SSTORE
	}

	// Word 0: GAS at entry (first instruction, costs 2 gas -> returns gas_left - 2)
	recordGas(0x00)
	// Slots 1..15 (15 new slots -> consumes 15 * 97,920 = 1,468,800 from reservoir)
	for s := byte(1); s <= 15; s++ {
		sstoreSlot(s)
	}
	// Word 1 & Word 2: GAS before and after 16th new slot (still covered by reservoir)
	recordGas(0x20)
	sstoreSlot(16)
	recordGas(0x40)
	// Word 3 & Word 4: GAS before and after 17th new slot (reservoir empty -> spills 97,920)
	recordGas(0x60)
	sstoreSlot(17)
	recordGas(0x80)

	// RETURN(0, 160)
	emit(0x60, 0xa0) // PUSH1 160
	emit(0x60, 0x00) // PUSH1 0
	emit(0xf3)       // RETURN
	return code
}

func wordToU64(b []byte, idx int) uint64 {
	return binary.BigEndian.Uint64(b[idx*32+24 : (idx+1)*32])
}

func main() {
	fmt.Println("=== Item #192 Probe: EIP-8037 TX_MAX_TOTAL_GAS_LIMIT & System-Call Reservoir (geth) ===")

	// ── Part A: Constants & CheckGasLimitCap ──
	fmt.Println("\n[A] CheckGasLimitCap boundary matrix (Prague / Osaka / Amsterdam)")
	check("params.MaxTxGas == 2^24", params.MaxTxGas == expectedMaxTxGas,
		fmt.Sprintf("got %d", params.MaxTxGas))
	check("params.MaxTxTotalGas == 2^32-1", params.MaxTxTotalGas == expectedMaxTxTotalGas,
		fmt.Sprintf("got %d", params.MaxTxTotalGas))
	check("EIP-8037 system state-gas constants",
		params.SystemMaxSStoresPerCall == 16 && params.StorageCreationSize == 64 && params.CostPerStateByte == 1530,
		fmt.Sprintf("16*64*1530 = %d", uint64(params.SystemMaxSStoresPerCall*params.StorageCreationSize*params.CostPerStateByte)))

	pragueRules := mkChainConfig(false, false).Rules(big.NewInt(1), true, 1000)
	osakaRules := mkChainConfig(true, false).Rules(big.NewInt(1), true, 1000)
	amsterdamRules := mkChainConfig(true, true).Rules(big.NewInt(1), true, 1000)

	type capCase struct {
		name      string
		rules     params.Rules
		gasLimit  uint64
		expectErr bool
	}
	capCases := []capCase{
		{"Prague gas=2^32 (uncapped)", pragueRules, expectedMaxTxTotalGas + 1, false},
		{"Osaka gas=2^24 (at EIP-7825 cap)", osakaRules, expectedMaxTxGas, false},
		{"Osaka gas=2^24+1 (above EIP-7825 cap)", osakaRules, expectedMaxTxGas + 1, true},
		{"Osaka gas=2^32-1 (above EIP-7825 cap)", osakaRules, expectedMaxTxTotalGas, true},
		{"Amsterdam gas=2^24 (at execution cap)", amsterdamRules, expectedMaxTxGas, false},
		{"Amsterdam gas=2^24+1 (reservoir allowed)", amsterdamRules, expectedMaxTxGas + 1, false},
		{"Amsterdam gas=2^32-1 (at EIP-8037 total cap)", amsterdamRules, expectedMaxTxTotalGas, false},
		{"Amsterdam gas=2^32 (1 above EIP-8037 total cap)", amsterdamRules, expectedMaxTxTotalGas + 1, true},
		{"Amsterdam gas=2^63 (unsigned MSB boundary)", amsterdamRules, 1 << 63, true},
		{"Amsterdam gas=2^64-1 (MaxUint64)", amsterdamRules, math.MaxUint64, true},
	}
	for _, tc := range capCases {
		err := core.CheckGasLimitCap(tc.gasLimit, tc.rules)
		if tc.expectErr {
			check(tc.name, errors.Is(err, core.ErrGasLimitTooHigh), fmt.Sprintf("err=%v", err))
		} else {
			check(tc.name, err == nil, fmt.Sprintf("err=%v", err))
		}
	}

	// ── Part B: End-to-end ApplyMessage at 2^32-1 vs 2^32 under Amsterdam ──
	fmt.Println("\n[B] Live core.ApplyMessage under Amsterdam (block GasLimit = 5,000,000,000)")
	amsterdamCfg := mkChainConfig(true, true)
	sender := common.HexToAddress("0x000000000000000000000000000000000000aaaa")
	target := common.HexToAddress("0x000000000000000000000000000000000000bbbb")
	runTxAtCap := func(gasLimit uint64) (tracing.Gas, *core.ExecutionResult, error) {
		sdb := mkState(map[common.Address]struct {
			balance *uint256.Int
			code    []byte
		}{
			sender: {balance: uint256.NewInt(1_000_000_000_000_000_000)},
			target: {code: []byte{0x00}}, // STOP
		})
		var entryGas tracing.Gas
		hooks := &tracing.Hooks{
			OnEnterV2: func(depth int, typ byte, from, to common.Address, input []byte, gas tracing.Gas, value *big.Int) {
				if depth == 0 {
					entryGas = gas
				}
			},
		}
		evm := mkEVM(sdb, amsterdamCfg, 5_000_000_000, hooks)
		msg := &core.Message{
			From:      sender,
			To:        &target,
			Nonce:     0,
			Value:     uint256.NewInt(0),
			GasLimit:  gasLimit,
			GasPrice:  uint256.NewInt(0),
			GasFeeCap: uint256.NewInt(0),
			GasTipCap: uint256.NewInt(0),
		}
		evm.SetTxContext(core.NewEVMTxContext(msg))
		gp := core.NewGasPool(5_000_000_000)
		res, err := core.ApplyMessage(evm, msg, gp)
		return entryGas, res, err
	}

	entryAtCap, resAtCap, errAtCap := runTxAtCap(expectedMaxTxTotalGas)
	check("ApplyMessage tx.gas=2^32-1 accepted & succeeds",
		errAtCap == nil && resAtCap != nil && !resAtCap.Failed(),
		fmt.Sprintf("err=%v usedGas=%d entryExec=%d entryState=%d", errAtCap, resAtCap.UsedGas, entryAtCap.Execution, entryAtCap.State))
	check("ApplyMessage tx.gas=2^32-1 reservoir split exact",
		entryAtCap.Execution == expectedMaxTxGas-resAtCap.UsedGas &&
			entryAtCap.State == expectedMaxTxTotalGas-expectedMaxTxGas,
		fmt.Sprintf("exec=%d (2^24 - %d), reservoir=%d (2^32-1 - 2^24)", entryAtCap.Execution, resAtCap.UsedGas, entryAtCap.State))

	_, _, errAboveCap := runTxAtCap(expectedMaxTxTotalGas + 1)
	check("ApplyMessage tx.gas=2^32 rejected with ErrGasLimitTooHigh",
		errors.Is(errAboveCap, core.ErrGasLimitTooHigh),
		fmt.Sprintf("err=%v", errAboveCap))

	// ── Part C: System-call budget & reservoir across all 6 system calls ──
	fmt.Println("\n[C] System-call gas budget & reservoir inspection (Osaka vs Amsterdam)")
	inspectSysCalls := func(cfg *params.ChainConfig, forkName string, wantState uint64, runEIP8282 bool) {
		alloc := map[common.Address]struct {
			balance *uint256.Int
			code    []byte
		}{
			params.BeaconRootsAddress:        {code: []byte{0x00}},
			params.HistoryStorageAddress:     {code: []byte{0x00}},
			params.WithdrawalQueueAddress:    {code: []byte{0x00}},
			params.ConsolidationQueueAddress: {code: []byte{0x00}},
			params.BuilderDepositAddress:     {code: []byte{0x00}},
			params.BuilderExitAddress:        {code: []byte{0x00}},
		}
		sdb := mkState(alloc)
		var lastEntry tracing.Gas
		hooks := &tracing.Hooks{
			OnEnterV2: func(depth int, typ byte, from, to common.Address, input []byte, gas tracing.Gas, value *big.Int) {
				if depth == 0 {
					lastEntry = gas
				}
			},
		}
		evm := mkEVM(sdb, cfg, 60_000_000, hooks)
		rules := cfg.Rules(big.NewInt(1), true, 1000)
		balList := bal.NewConstructionBlockAccessList()
		var reqs [][]byte

		lastEntry = tracing.Gas{}
		core.ProcessBeaconBlockRoot(common.HexToHash("0x01"), evm, balList)
		check(forkName+" EIP-4788 entry budget",
			lastEntry.Execution == expectedSysCallExecGas && lastEntry.State == wantState,
			fmt.Sprintf("exec=%d state=%d", lastEntry.Execution, lastEntry.State))

		lastEntry = tracing.Gas{}
		core.ProcessParentBlockHash(common.HexToHash("0x02"), evm, balList)
		check(forkName+" EIP-2935 entry budget",
			lastEntry.Execution == expectedSysCallExecGas && lastEntry.State == wantState,
			fmt.Sprintf("exec=%d state=%d", lastEntry.Execution, lastEntry.State))

		lastEntry = tracing.Gas{}
		err := core.ProcessWithdrawalQueue(&reqs, rules, evm, 1, balList)
		check(forkName+" EIP-7002 entry budget",
			err == nil && lastEntry.Execution == expectedSysCallExecGas && lastEntry.State == wantState,
			fmt.Sprintf("err=%v exec=%d state=%d", err, lastEntry.Execution, lastEntry.State))

		lastEntry = tracing.Gas{}
		err = core.ProcessConsolidationQueue(&reqs, rules, evm, 1, balList)
		check(forkName+" EIP-7251 entry budget",
			err == nil && lastEntry.Execution == expectedSysCallExecGas && lastEntry.State == wantState,
			fmt.Sprintf("err=%v exec=%d state=%d", err, lastEntry.Execution, lastEntry.State))

		if runEIP8282 {
			lastEntry = tracing.Gas{}
			err = core.ProcessBuilderDepositQueue(&reqs, rules, evm, 1, balList)
			check(forkName+" EIP-8282 builder deposit entry budget",
				err == nil && lastEntry.Execution == expectedSysCallExecGas && lastEntry.State == wantState,
				fmt.Sprintf("err=%v exec=%d state=%d", err, lastEntry.Execution, lastEntry.State))

			lastEntry = tracing.Gas{}
			err = core.ProcessBuilderExitQueue(&reqs, rules, evm, 1, balList)
			check(forkName+" EIP-8282 builder exit entry budget",
				err == nil && lastEntry.Execution == expectedSysCallExecGas && lastEntry.State == wantState,
				fmt.Sprintf("err=%v exec=%d state=%d", err, lastEntry.Execution, lastEntry.State))
		}
	}

	inspectSysCalls(mkChainConfig(true, false), "Osaka", 0, false)
	inspectSysCalls(amsterdamCfg, "Amsterdam", expectedSysCallStateGas, true)

	// ── Part D: Live 16-vs-17 SSTORE spill probe inside Amsterdam system call ──
	fmt.Println("\n[D] Live EVM GAS opcode & 16-vs-17 SSTORE reservoir-boundary probe (Amsterdam)")
	probeCode := buildSysCallProbeBytecode()
	sdb := mkState(map[common.Address]struct {
		balance *uint256.Int
		code    []byte
	}{
		params.WithdrawalQueueAddress: {code: probeCode},
	})
	var entryGas, exitGas tracing.Gas
	hooks := &tracing.Hooks{
		OnEnterV2: func(depth int, typ byte, from, to common.Address, input []byte, gas tracing.Gas, value *big.Int) {
			if depth == 0 {
				entryGas = gas
			}
		},
		OnExitV2: func(depth int, output []byte, gasLeft tracing.Gas, usage tracing.FrameGasUsage, err error, reverted bool) {
			if depth == 0 {
				exitGas = gasLeft
			}
		},
	}
	evm := mkEVM(sdb, amsterdamCfg, 60_000_000, hooks)
	balList := bal.NewConstructionBlockAccessList()
	var reqs [][]byte
	err := core.ProcessWithdrawalQueue(&reqs, amsterdamRules, evm, 1, balList)
	check("17-SSTORE system-call probe succeeded", err == nil && len(reqs) == 1 && len(reqs[0]) == 161,
		fmt.Sprintf("err=%v reqLen=%d", err, len(reqs[0])))

	out := reqs[0][1:] // strip 0x01 EIP-7002 request type byte
	gasAtEntry := wordToU64(out, 0)
	gasBefore16 := wordToU64(out, 1)
	gasAfter16 := wordToU64(out, 2)
	gasBefore17 := wordToU64(out, 3)
	gasAfter17 := wordToU64(out, 4)

	delta16 := gasBefore16 - gasAfter16
	delta17 := gasBefore17 - gasAfter17
	spillDelta := delta17 - delta16

	check("GAS opcode at entry observes 30,000,000 - 2 (NOT legacy revm 31,566,718)",
		gasAtEntry == expectedSysCallExecGas-2 && gasAtEntry != expectedLegacyRevmSysCallGas-2,
		fmt.Sprintf("GAS=%d (entryExec=%d, entryState=%d)", gasAtEntry, entryGas.Execution, entryGas.State))
	// Between recordGas(0x20) and recordGas(0x40):
	// PUSH1 0x20 (3) + MSTORE (3 + 3 mem expansion 1->2 words) + PUSH1 1 (3) + PUSH1 16 (3)
	// + cold SSTORE exec (2100 + 10000 = 12100) + GAS (2) = 12,117.
	const expectedSlot16ExecDelta uint64 = 3 + 3 + 3 + 3 + 3 + 12100 + 2
	check("16th new SSTORE draws state gas from reservoir with 0 spill into gas_left",
		delta16 == expectedSlot16ExecDelta,
		fmt.Sprintf("gas_left delta for slot #16 = %d (want %d)", delta16, expectedSlot16ExecDelta))
	check("17th new SSTORE spills exactly 97,920 (64 * 1530) into gas_left",
		spillDelta == expectedSstoreSetStateGas,
		fmt.Sprintf("delta17=%d, delta16=%d, spill=%d (want %d)", delta17, delta16, spillDelta, expectedSstoreSetStateGas))
	check("Exit state-gas reservoir fully exhausted (0 remaining)",
		exitGas.State == 0,
		fmt.Sprintf("exitExec=%d exitState=%d", exitGas.Execution, exitGas.State))

	fmt.Printf("\nSUMMARY: %d/%d checks passed\n", checks-failures, checks)
	if failures > 0 {
		os.Exit(1)
	}
}
