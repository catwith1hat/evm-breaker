// check_eip8037_spill_floor.go — empirical verification probe for item #206
// against vendor/go-ethereum (Amsterdam / Glamsterdam EL):
//
//   Surface 1: Cross-frame sibling spill repayment (EIPs#12265) & negative
//              child UsedStateGas on revert/halt
//     - 1A: Child A spills 97,920 (SSTORE 0->1); sibling Child B clears slot
//           (SSTORE 0->1->0) and succeeds. Verifies parent's GAS increases by
//           repaid spill, net block state gas is 0, and EIP-7778 block
//           execution gas is undistorted (pre-refund).
//     - 1B: Child B clears parent's spilled slot (UsedStateGas = -97,920) then
//           REVERTs. Verifies slot stays 1, reservoir is restored to 0, and
//           block state gas stays 97,920.
//     - 1C: With R0 = 200,000, parent creates slot (R_entry = 102,080), Child B
//           clears slot (reservoir rises to 200,000) then HALTs (INVALID).
//           Verifies reservoir returns to 102,080 (not 200,000), block state
//           gas stays 97,920, and child execution gas is burned.
//
//   Surface 2: Exceptional-halt burning of mid-execution state-gas credits
//              (nethermind#12964) & failing precompile calls with value
//              (revm#3820, ethrex#7810)
//     - 2A: Nested child spills 97,920 via SSTORE(0,1), refills 97,920 into
//           gas_left via SSTORE(0,0), then HALTs (INVALID). Verifies full child
//           execution gas (including refilled 97,920) is burned and state gas=0.
//     - 2B: Top-level tx (R0 = 50,000) spills 47,920 via SSTORE(0,1), refills
//           via SSTORE(0,0), then HALTs (INVALID). Verifies only R0 = 50,000
//           returns unspent (all 16,777,216 execution gas burned).
//     - 2C: Nested CALL with value=1 to empty precompile 0x09 (blake2f) with
//           invalid input. Verifies 183,600 NEW_ACCOUNT state gas is refunded
//           LIFO to parent and block state gas is 0.
//     - 2D: Top-level tx (R0 = 100,000) with value=1 to empty precompile 0x09
//           with invalid input. Verifies 183,600 is refunded LIFO then spilled
//           83,600 is burned by DrainExecution(), returning only R0 = 100,000.
//
//   Surface 3: Failed CALLCODE with value to empty target (besu#11107)
//     - Parent spills 97,920 (SSTORE 0->1), then executes failing CALLCODE
//       with value=1 targeting empty precompile 0x09. Verifies no spurious
//       183,600 state-gas refund occurs (block state gas remains 97,920).
//
//   Surface 4: SSTORE inline refill ordering (geth#36089)
//     - 4A: Child executes SSTORE(0,0) at exact sentry boundary gas_left=2,300
//           and halts OOG. Verifies no 97,920 refill leaks to state/reservoir.
//     - 4B: Direct GasBudget check confirming failed ExecutionGas charge leaves
//           StateGas and UsedStateGas untouched.
//
//   Surface 5: Calldata floor base anchor & EIP-7778/8037 settlement (EIPs#11908)
//     - 5A: FloorDataGas across all 4 EIP-2780 shapes (12k self, 15k zero-val
//           call, 21k value call, 24k create) + EIP-7976 (64/byte) + EIP-7981
//           access list surcharge.
//     - 5B: Live settlement with 500-byte calldata (floor=47,000) + SSTORE(0,1)
//           (97,920 state gas). Verifies block execution gas == 47,000 (state
//           gas cannot discount the calldata floor) while user pays 127,026.
//     - 5C: Live self-transfer (100 zero bytes) accepted at gasLimit=18,400
//           (proving 12k base anchor rather than legacy 21k).
//     - 5D: Live CREATE tx (100 zero bytes) rejected at gasLimit=30,399 and
//           settled at block execution gas 30,400 (proving 24k base anchor
//           rather than flat 12k or legacy 21k).
//
// Run from the go-ethereum vendor tree:
//   cd vendor/go-ethereum && go run ../../items/206/probe/check_eip8037_spill_floor.go
package main

import (
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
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

func mkState(alloc map[common.Address]accountSpec) *state.StateDB {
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
	root, err := sdb.Commit(params.Rules{IsEIP158: true}, 0)
	if err != nil {
		panic(err)
	}
	fresh, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return fresh
}

type txOutcome struct {
	res       *core.ExecutionResult
	blockExec uint64
	blockSt   uint64
	blockUsed uint64
	err       error
}

func mkMsg(from common.Address, to *common.Address, gasLimit uint64, value uint64, data []byte) *core.Message {
	return &core.Message{
		From:      from,
		To:        to,
		GasLimit:  gasLimit,
		GasPrice:  uint256.NewInt(0),
		GasFeeCap: uint256.NewInt(0),
		GasTipCap: uint256.NewInt(0),
		Value:     uint256.NewInt(value),
		Data:      data,
	}
}

func runTx(sdb *state.StateDB, cfg *params.ChainConfig, msg *core.Message) txOutcome {
	sdb.SetTxContext(common.HexToHash("0x01"), 0, 1)
	const blockLimit = uint64(100_000_000)
	evm := vm.NewEVM(mkBlockContext(blockLimit), sdb, cfg, vm.Config{NoBaseFee: true})
	gp := core.NewGasPool(blockLimit)
	res, err := core.ApplyMessage(evm, msg, gp)
	if err != nil {
		return txOutcome{err: err}
	}
	return txOutcome{
		res:       res,
		blockExec: gp.CumulativeExecution(),
		blockSt:   gp.CumulativeState(),
		blockUsed: max(gp.CumulativeExecution(), gp.CumulativeState()),
	}
}

func u64FromReturn(ret []byte, wordIdx int) uint64 {
	start := wordIdx * 32
	if len(ret) < start+32 {
		panic(fmt.Sprintf("return data too short: len=%d wordIdx=%d", len(ret), wordIdx))
	}
	return new(big.Int).SetBytes(ret[start : start+32]).Uint64()
}

func pushAddr(addr common.Address) []byte {
	out := make([]byte, 21)
	out[0] = byte(vm.PUSH20)
	copy(out[1:], addr.Bytes())
	return out
}

func pushU32(v uint32) []byte {
	return []byte{byte(vm.PUSH4), byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

// appendCall appends CALL(gas, target, value, inOff, inLen, 0, 0) and pops status.
func appendCall(code []byte, op vm.OpCode, gas uint32, target common.Address, value byte, inOff, inLen byte) []byte {
	code = append(code,
		byte(vm.PUSH1), 0x00, // retSize
		byte(vm.PUSH1), 0x00, // retOffset
		byte(vm.PUSH1), inLen, // argSize
		byte(vm.PUSH1), inOff, // argOffset
		byte(vm.PUSH1), value, // value
	)
	code = append(code, pushAddr(target)...)
	code = append(code, pushU32(gas)...)
	code = append(code, byte(op))
	return code
}

func main() {
	cfg := amsterdamConfig()
	rules := cfg.Rules(big.NewInt(1), true, 1000)

	sender := common.HexToAddress("0x1000000000000000000000000000000000000001")
	parent := common.HexToAddress("0x2000000000000000000000000000000000000002")
	target := common.HexToAddress("0x3000000000000000000000000000000000000003")
	blake2f := common.HexToAddress("0x0000000000000000000000000000000000000009")

	const (
		stateSetSlot    = params.StorageCreationSize * params.CostPerStateByte // 64 * 1530 = 97,920
		stateNewAccount = params.AccountCreationSize * params.CostPerStateByte // 120 * 1530 = 183,600
	)
	rich := new(uint256.Int).Mul(uint256.NewInt(100), uint256.NewInt(1e18))

	fmt.Println("=== Surface 1: Cross-frame sibling spill repayment (EIPs#12265) & negative child UsedStateGas ===")
	{
		// Target T dispatches on calldata byte 0 (CALLDATALOAD(0) >> 248):
		//   1: SSTORE(0, 1); STOP
		//   2: SSTORE(0, 0); STOP
		//   3: SSTORE(0, 0); REVERT(0, 0)
		//   4: SSTORE(0, 0); INVALID
		//   5: SSTORE(0, 1); SSTORE(0, 0); INVALID
		// Construct simple jump-free dispatch using byte(0, calldataload(0)):
		// Byte 0 is 0x00 in PUSH1 0 CALLDATALOAD PUSH1 248 SHR.
		// To keep jumpdests exact and bug-free, use separate helper contracts!
		setContract := []byte{
			byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.STOP),
		}
		clearOk := []byte{
			byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.STOP),
		}
		clearRevert := []byte{
			byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x00, byte(vm.REVERT),
		}
		clearHalt := []byte{
			byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.INVALID),
		}
		// Dispatch contract T: calldataload(0) byte 0 selects branch via simple
		// 1-slot DELEGATECALL target address passed in calldata[0..32]!
		// T: PUSH1 0; CALLDATALOAD -> addr; DELEGATECALL(gas=GAS, addr, 0, 0, 0, 0)
		// Wait: if T executes SSTORE directly, both A and B touch T's storage!
		// Even simpler: T switches on CALLDATASIZE:
		//   size == 0 -> SSTORE(0, 1); STOP
		//   size == 1 -> SSTORE(0, 0); STOP
		//   size == 2 -> SSTORE(0, 0); REVERT(0, 0)
		//   size == 3 -> SSTORE(0, 0); INVALID
		_ = setContract
		_ = clearOk
		_ = clearRevert
		_ = clearHalt

		// Build T with exact PCs computed automatically:
		var tCode []byte
		emit := func(b ...byte) { tCode = append(tCode, b...) }
		// Placeholder jumps:
		// 0: CALLDATASIZE (1)
		// 1: DUP1 (1)
		// 2: ISZERO (1) -> PUSH1 pcSet; JUMPI (3) -> pc=6
		// 6: DUP1; PUSH1 1; EQ; PUSH1 pcClrOk; JUMPI -> 1+2+1+2+1 = 7 -> pc=13
		// 13: DUP1; PUSH1 2; EQ; PUSH1 pcClrRev; JUMPI -> 7 -> pc=20
		// 20: POP; PUSH1 0; PUSH1 0; SSTORE; INVALID -> 1+2+2+1+1 = 7 -> pc=27
		// 27 (pcSet): JUMPDEST; POP; PUSH1 1; PUSH1 0; SSTORE; STOP -> 1+1+2+2+1+1 = 8 -> pc=35
		// 35 (pcClrOk): JUMPDEST; POP; PUSH1 0; PUSH1 0; SSTORE; STOP -> 8 -> pc=43
		// 43 (pcClrRev): JUMPDEST; POP; PUSH1 0; PUSH1 0; SSTORE; PUSH1 0; PUSH1 0; REVERT -> 12
		emit(byte(vm.CALLDATASIZE))
		emit(byte(vm.DUP1), byte(vm.ISZERO), byte(vm.PUSH1), 27, byte(vm.JUMPI))
		emit(byte(vm.DUP1), byte(vm.PUSH1), 1, byte(vm.EQ), byte(vm.PUSH1), 35, byte(vm.JUMPI))
		emit(byte(vm.DUP1), byte(vm.PUSH1), 2, byte(vm.EQ), byte(vm.PUSH1), 43, byte(vm.JUMPI))
		emit(byte(vm.POP), byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.SSTORE), byte(vm.INVALID))
		// pc = 27
		emit(byte(vm.JUMPDEST), byte(vm.POP), byte(vm.PUSH1), 1, byte(vm.PUSH1), 0, byte(vm.SSTORE), byte(vm.STOP))
		// pc = 35
		emit(byte(vm.JUMPDEST), byte(vm.POP), byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.SSTORE), byte(vm.STOP))
		// pc = 43
		emit(byte(vm.JUMPDEST), byte(vm.POP), byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.SSTORE), byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.REVERT))

		// 1A: Parent calls T(len=0) [Child A spills 97,920], records GAS -> mem[0],
		//     calls T(len=1) [Child B clears slot, succeeds], records GAS -> mem[32],
		//     returns mem[0..64].
		var p1a []byte
		p1a = appendCall(p1a, vm.CALL, 200_000, target, 0, 0, 0)
		p1a = append(p1a, byte(vm.POP)) // status A
		p1a = append(p1a, byte(vm.GAS), byte(vm.PUSH1), 0x00, byte(vm.MSTORE))
		p1a = appendCall(p1a, vm.CALL, 200_000, target, 0, 0, 1)
		p1a = append(p1a, byte(vm.POP)) // status B
		p1a = append(p1a, byte(vm.GAS), byte(vm.PUSH1), 0x20, byte(vm.MSTORE))
		p1a = append(p1a, byte(vm.PUSH1), 0x40, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		sdb := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			parent: {code: p1a},
			target: {code: tCode},
		})
		out := runTx(sdb, cfg, mkMsg(sender, &parent, 500_000, 0, nil))
		check("1A tx succeeded", out.err == nil && !out.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out.err, out.res.Err))
		gasAfterA := u64FromReturn(out.res.ReturnData, 0)
		gasAfterB := u64FromReturn(out.res.ReturnData, 1)
		check("1A sibling B repays parent spilled gas_left (gasAfterB > gasAfterA)",
			gasAfterB > gasAfterA && gasAfterB-gasAfterA > 90_000,
			fmt.Sprintf("gasAfterA=%d gasAfterB=%d delta=+%d", gasAfterA, gasAfterB, gasAfterB-gasAfterA))
		checkEq("1A net block state gas is 0", out.blockSt, 0)
		// EIP-7778: block execution gas is pre-refund, while receipt gas applies EIP-3529 refund.
		// Child B restored slot 0 (original=0) -> +10,000 STORAGE_WRITE refund counter.
		// Cap is gasUsedBeforeRefund / 5 (here ~30,800/5 = ~6,160 < 10,000).
		expectedRefund := min(out.blockExec/5, params.StorageWriteAmsterdam)
		checkEq("1A EIP-7778 neutrality (user UsedGas = blockExec - cappedRefund)",
			out.res.UsedGas, out.blockExec-expectedRefund)
		check("1A blockExec < 50,000 (97,920 state gas did NOT leak into blockExec)",
			out.blockExec < 50_000,
			fmt.Sprintf("blockExec=%d userUsedGas=%d refund=%d", out.blockExec, out.res.UsedGas, expectedRefund))
		check("1A storage slot 0 cleared", sdb.GetState(target, common.Hash{}) == (common.Hash{}),
			fmt.Sprintf("slot0=%s", sdb.GetState(target, common.Hash{}).Hex()))

		// 1B: Parent creates slot 0 in T via Child A (spills 97,920), then Child B clears slot 0
		//     (UsedStateGas = -97,920) and REVERTs.
		var p1b []byte
		p1b = appendCall(p1b, vm.CALL, 200_000, target, 0, 0, 0)
		p1b = append(p1b, byte(vm.POP))
		p1b = append(p1b, byte(vm.GAS), byte(vm.PUSH1), 0x00, byte(vm.MSTORE))
		p1b = appendCall(p1b, vm.CALL, 200_000, target, 0, 0, 2) // clear + REVERT
		p1b = append(p1b, byte(vm.GAS), byte(vm.PUSH1), 0x20, byte(vm.MSTORE))
		p1b = append(p1b, byte(vm.PUSH1), 0x40, byte(vm.MSTORE)) // store status B at 0x40
		p1b = append(p1b, byte(vm.PUSH1), 0x60, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		sdb1b := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			parent: {code: p1b},
			target: {code: tCode},
		})
		out1b := runTx(sdb1b, cfg, mkMsg(sender, &parent, 500_000, 0, nil))
		check("1B tx succeeded", out1b.err == nil && !out1b.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out1b.err, out1b.res.Err))
		g1bA := u64FromReturn(out1b.res.ReturnData, 0)
		g1bB := u64FromReturn(out1b.res.ReturnData, 1)
		st1bB := u64FromReturn(out1b.res.ReturnData, 2)
		checkEq("1B child B reverted (status=0)", st1bB, 0)
		check("1B reverted child B did NOT repay parent gas_left (gasAfterB < gasAfterA)",
			g1bB < g1bA, fmt.Sprintf("gasAfterA=%d gasAfterB=%d", g1bA, g1bB))
		checkEq("1B block state gas remains 97,920 (negative child delta rolled back)", out1b.blockSt, stateSetSlot)
		check("1B storage slot 0 stays 1", sdb1b.GetState(target, common.Hash{}) == common.HexToHash("0x01"),
			fmt.Sprintf("slot0=%s", sdb1b.GetState(target, common.Hash{}).Hex()))

		// 1C: R0 = 200,000 (gasLimit = MaxTxGas + 200,000). Child A creates slot 0 from reservoir
		//     (R_entry for B = 200,000 - 97,920 = 102,080). Child B (gas=50,000) clears slot 0
		//     (reservoir rises to 200,000, UsedStateGas = -97,920) then HALTs (INVALID).
		var p1c []byte
		p1c = appendCall(p1c, vm.CALL, 200_000, target, 0, 0, 0)
		p1c = append(p1c, byte(vm.POP))
		p1c = appendCall(p1c, vm.CALL, 50_000, target, 0, 0, 3) // clear + INVALID
		p1c = append(p1c, byte(vm.PUSH1), 0x00, byte(vm.MSTORE))
		p1c = append(p1c, byte(vm.PUSH1), 0x20, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		sdb1c := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			parent: {code: p1c},
			target: {code: tCode},
		})
		const r0_1c = uint64(200_000)
		out1c := runTx(sdb1c, cfg, mkMsg(sender, &parent, params.MaxTxGas+r0_1c, 0, nil))
		check("1C tx succeeded", out1c.err == nil && !out1c.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out1c.err, out1c.res.Err))
		checkEq("1C child B halted (status=0)", u64FromReturn(out1c.res.ReturnData, 0), 0)
		checkEq("1C block state gas remains 97,920 (halted child restored R_entry=102,080)", out1c.blockSt, stateSetSlot)
		// User pays blockExec + 97,920 (no refunds since B halted), unspent reservoir 102,080 returned.
		checkEq("1C user UsedGas == blockExec + 97,920", out1c.res.UsedGas, out1c.blockExec+stateSetSlot)
		check("1C child B's 50,000 gas burned in blockExec", out1c.blockExec > 70_000 && out1c.blockExec < 95_000,
			fmt.Sprintf("blockExec=%d", out1c.blockExec))
	}

	fmt.Println("\n=== Surface 2: Exceptional-halt credit burn (nethermind#12964) & failing precompile with value ===")
	{
		// 2A: Child spills 97,920 via SSTORE(0,1), refills via SSTORE(0,0), then INVALID.
		childCode := []byte{
			byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.INVALID),
		}
		var p2a []byte
		p2a = append(p2a, byte(vm.GAS), byte(vm.PUSH1), 0x00, byte(vm.MSTORE))
		p2a = appendCall(p2a, vm.CALL, 200_000, target, 0, 0, 0)
		p2a = append(p2a, byte(vm.GAS), byte(vm.PUSH1), 0x20, byte(vm.MSTORE))
		p2a = append(p2a, byte(vm.PUSH1), 0x40, byte(vm.MSTORE))
		p2a = append(p2a, byte(vm.PUSH1), 0x60, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		sdb2a := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			parent: {code: p2a},
			target: {code: childCode},
		})
		out2a := runTx(sdb2a, cfg, mkMsg(sender, &parent, 500_000, 0, nil))
		check("2A tx succeeded", out2a.err == nil && !out2a.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out2a.err, out2a.res.Err))
		gBefore := u64FromReturn(out2a.res.ReturnData, 0)
		gAfter := u64FromReturn(out2a.res.ReturnData, 1)
		stChild := u64FromReturn(out2a.res.ReturnData, 2)
		checkEq("2A child halted (status=0)", stChild, 0)
		checkEq("2A block state gas is 0", out2a.blockSt, 0)
		// Child consumed full 200,000 forwarded gas (including refilled 97,920) + ~3,000 CALL overhead.
		delta2a := gBefore - gAfter
		check("2A full 200,000 child gas burned (refilled 97,920 credit NOT returned to parent)",
			delta2a > 200_000 && delta2a < 205_000,
			fmt.Sprintf("gBefore=%d gAfter=%d delta=%d", gBefore, gAfter, delta2a))
		checkEq("2A user UsedGas == blockExec (no reservoir credit leaked)", out2a.res.UsedGas, out2a.blockExec)

		// 2B: Top-level tx with R0 = 50,000 spills 47,920 via SSTORE(0,1), refills via SSTORE(0,0), then INVALID.
		sdb2b := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			target: {code: childCode},
		})
		const r0_2b = uint64(50_000)
		out2b := runTx(sdb2b, cfg, mkMsg(sender, &target, params.MaxTxGas+r0_2b, 0, nil))
		check("2B top-level tx halted", out2b.err == nil && out2b.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out2b.err, out2b.res.Err))
		checkEq("2B block state gas is 0", out2b.blockSt, 0)
		checkEq("2B user UsedGas == MaxTxGas (spilled 47,920 burned, only R0=50,000 returned)", out2b.res.UsedGas, params.MaxTxGas)
		checkEq("2B blockExec == MaxTxGas", out2b.blockExec, params.MaxTxGas)

		// 2C: Nested CALL with value=1 to empty precompile 0x09 (blake2f) with 1-byte invalid input.
		var p2c []byte
		p2c = append(p2c, byte(vm.GAS), byte(vm.PUSH1), 0x00, byte(vm.MSTORE))
		p2c = appendCall(p2c, vm.CALL, 50_000, blake2f, 1, 0, 1) // invalid 1-byte blake2f input
		p2c = append(p2c, byte(vm.GAS), byte(vm.PUSH1), 0x20, byte(vm.MSTORE))
		p2c = append(p2c, byte(vm.PUSH1), 0x40, byte(vm.MSTORE))
		p2c = append(p2c, byte(vm.PUSH1), 0x60, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		sdb2c := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			parent: {balance: rich, code: p2c},
		})
		out2c := runTx(sdb2c, cfg, mkMsg(sender, &parent, 500_000, 0, nil))
		check("2C tx succeeded", out2c.err == nil && !out2c.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out2c.err, out2c.res.Err))
		g2cBefore := u64FromReturn(out2c.res.ReturnData, 0)
		g2cAfter := u64FromReturn(out2c.res.ReturnData, 1)
		checkEq("2C precompile call failed (status=0)", u64FromReturn(out2c.res.ReturnData, 2), 0)
		checkEq("2C block state gas is 0 (183,600 NEW_ACCOUNT refunded)", out2c.blockSt, 0)
		check("2C blake2f 0x09 remains empty", sdb2c.Empty(blake2f), fmt.Sprintf("empty=%v", sdb2c.Empty(blake2f)))
		// Parent paid ~50,000 forwarded + 11,300 CALL_VALUE + 100 warm precompile = ~61,400 (NOT +183,600!).
		delta2c := g2cBefore - g2cAfter
		check("2C spilled 183,600 NEW_ACCOUNT refunded LIFO to parent gas_left",
			delta2c > 60_000 && delta2c < 65_000,
			fmt.Sprintf("gBefore=%d gAfter=%d delta=%d", g2cBefore, g2cAfter, delta2c))

		// 2D: Top-level tx (R0 = 100,000) with value=1 to empty precompile 0x09 with invalid 1-byte input.
		sdb2d := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
		})
		const r0_2d = uint64(100_000)
		out2d := runTx(sdb2d, cfg, mkMsg(sender, &blake2f, params.MaxTxGas+r0_2d, 1, []byte{0x00}))
		check("2D top-level precompile tx halted", out2d.err == nil && out2d.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out2d.err, out2d.res.Err))
		checkEq("2D block state gas is 0 (183,600 refunded)", out2d.blockSt, 0)
		check("2D blake2f 0x09 remains empty", sdb2d.Empty(blake2f), fmt.Sprintf("empty=%v", sdb2d.Empty(blake2f)))
		checkEq("2D user UsedGas == MaxTxGas (spilled 83,600 burned by DrainExecution, only R0=100,000 returned)",
			out2d.res.UsedGas, params.MaxTxGas)
		checkEq("2D blockExec == MaxTxGas", out2d.blockExec, params.MaxTxGas)
	}

	fmt.Println("\n=== Surface 3: Failed CALLCODE with value to empty target (besu#11107) ===")
	{
		// Parent first spills 97,920 via SSTORE(0,1), then runs failing CALLCODE with value=1
		// targeting empty precompile 0x09 (invalid 1-byte blake2f input).
		var p3 []byte
		p3 = append(p3, byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x00, byte(vm.SSTORE))
		p3 = append(p3, byte(vm.GAS), byte(vm.PUSH1), 0x00, byte(vm.MSTORE))
		p3 = appendCall(p3, vm.CALLCODE, 50_000, blake2f, 1, 0, 1)
		p3 = append(p3, byte(vm.GAS), byte(vm.PUSH1), 0x20, byte(vm.MSTORE))
		p3 = append(p3, byte(vm.PUSH1), 0x40, byte(vm.MSTORE))
		p3 = append(p3, byte(vm.PUSH1), 0x60, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		sdb3 := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			parent: {balance: rich, code: p3},
		})
		out3 := runTx(sdb3, cfg, mkMsg(sender, &parent, 500_000, 0, nil))
		check("3 tx succeeded", out3.err == nil && !out3.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out3.err, out3.res.Err))
		g3Before := u64FromReturn(out3.res.ReturnData, 0)
		g3After := u64FromReturn(out3.res.ReturnData, 1)
		checkEq("3 CALLCODE failed (status=0)", u64FromReturn(out3.res.ReturnData, 2), 0)
		checkEq("3 block state gas remains 97,920 (no spurious -183,600 CALLCODE refund)", out3.blockSt, stateSetSlot)
		check("3 parent gas_left decreased by ~61,400 (not inflated by +183,600)",
			g3Before > g3After && g3Before-g3After > 60_000 && g3Before-g3After < 65_000,
			fmt.Sprintf("gBefore=%d gAfter=%d delta=%d", g3Before, g3After, g3Before-g3After))
	}

	fmt.Println("\n=== Surface 4: SSTORE inline refill ordering (geth#36089) ===")
	{
		// 4A: Parent sets slot 0 (spills 97,920), then calls self via DELEGATECALL with gas=2,306
		//     so that after PUSH1 0 (3) + PUSH1 0 (3) = 6 gas, SSTORE(0,0) enters at exact sentry
		//     boundary gas_left == 2,300 and halts OOG without leaking 97,920 refill.
		child4 := []byte{
			byte(vm.PUSH1), 0x00, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.STOP),
		}
		var p4 []byte
		p4 = append(p4, byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x00, byte(vm.SSTORE))
		// DELEGATECALL(gas=2306, target=child4, 0, 0, 0, 0)
		p4 = append(p4,
			byte(vm.PUSH1), 0x00,
			byte(vm.PUSH1), 0x00,
			byte(vm.PUSH1), 0x00,
			byte(vm.PUSH1), 0x00,
		)
		p4 = append(p4, pushAddr(target)...)
		p4 = append(p4, pushU32(2306)...)
		p4 = append(p4, byte(vm.DELEGATECALL))
		p4 = append(p4, byte(vm.PUSH1), 0x00, byte(vm.MSTORE))
		p4 = append(p4, byte(vm.PUSH1), 0x20, byte(vm.PUSH1), 0x00, byte(vm.RETURN))

		sdb4 := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			parent: {code: p4},
			target: {code: child4},
		})
		out4 := runTx(sdb4, cfg, mkMsg(sender, &parent, 500_000, 0, nil))
		check("4A tx succeeded", out4.err == nil && !out4.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out4.err, out4.res.Err))
		checkEq("4A child SSTORE at gas_left==2300 halted OOG (status=0)", u64FromReturn(out4.res.ReturnData, 0), 0)
		checkEq("4A block state gas remains 97,920 (no leaked refill)", out4.blockSt, stateSetSlot)
		check("4A slot 0 remains 1", sdb4.GetState(parent, common.Hash{}) == common.HexToHash("0x01"),
			fmt.Sprintf("slot0=%s", sdb4.GetState(parent, common.Hash{}).Hex()))

		// 4B: Direct GasBudget check: failed execution Charge does not apply StateGasRefill.
		b := vm.NewGasBudget(50, 0)
		b.UsedStateGas = int64(stateSetSlot)
		_, ok := b.Charge(vm.GasCosts{ExecutionGas: 100})
		check("4B GasBudget.Charge fails when ExecutionGas(50) < cost(100)", !ok, fmt.Sprintf("ok=%v", ok))
		checkEq("4B StateGas remains 0 after failed charge", b.StateGas, 0)
		check("4B UsedStateGas remains 97,920 after failed charge", b.UsedStateGas == int64(stateSetSlot),
			fmt.Sprintf("usedStateGas=%d", b.UsedStateGas))
	}

	fmt.Println("\n=== Surface 5: Calldata floor base anchor & EIP-7778/8037 settlement (EIPs#11908) ===")
	{
		data100 := make([]byte, 100) // 100 zero bytes -> 100 * 64 = 6,400 floor data gas
		al := types.AccessList{
			{Address: target, StorageKeys: []common.Hash{{1}, {2}}}, // 20 + 64 = 84 bytes -> +5,376 floor gas
		}

		// 5A: Direct FloorDataGas verification across all 4 EIP-2780 shapes.
		fSelf0, err := core.FloorDataGas(rules, sender, &sender, uint256.NewInt(0), data100, nil)
		check("5A self-transfer value=0 (base=12,000)", err == nil && fSelf0 == 12_000+6_400, fmt.Sprintf("got=%d want=18400", fSelf0))

		fSelf1, err := core.FloorDataGas(rules, sender, &sender, uint256.NewInt(1), data100, nil)
		check("5A self-transfer value=1 (base=12,000)", err == nil && fSelf1 == 12_000+6_400, fmt.Sprintf("got=%d want=18400", fSelf1))

		fCall0, err := core.FloorDataGas(rules, sender, &target, uint256.NewInt(0), data100, nil)
		check("5A zero-value call (base=15,000)", err == nil && fCall0 == 15_000+6_400, fmt.Sprintf("got=%d want=21400", fCall0))

		fCall1, err := core.FloorDataGas(rules, sender, &target, uint256.NewInt(1), data100, nil)
		check("5A value call (base=21,000)", err == nil && fCall1 == 21_000+6_400, fmt.Sprintf("got=%d want=27400", fCall1))

		fCreate0, err := core.FloorDataGas(rules, sender, nil, uint256.NewInt(0), data100, nil)
		check("5A CREATE value=0 (base=24,000, excl initcode)", err == nil && fCreate0 == 24_000+6_400, fmt.Sprintf("got=%d want=30400", fCreate0))

		fCreate1, err := core.FloorDataGas(rules, sender, nil, uint256.NewInt(1), data100, nil)
		check("5A CREATE value=1 (base=24,000, no value surcharge)", err == nil && fCreate1 == 24_000+6_400, fmt.Sprintf("got=%d want=30400", fCreate1))

		fCallAL, err := core.FloorDataGas(rules, sender, &target, uint256.NewInt(0), data100, al)
		check("5A zero-val call + EIP-7981 access list (1 addr, 2 keys)", err == nil && fCallAL == 15_000+6_400+5_376,
			fmt.Sprintf("got=%d want=26776", fCallAL))

		// 5B: Live settlement — 500 zero bytes (floor = 15,000 + 32,000 = 47,000) + SSTORE(0,1) (97,920 state gas).
		//     Total gasUsedBeforeRefund = 17,000 (intrinsic) + 12,106 (exec) + 97,920 (state) = 127,026.
		//     Execution-only = 29,106 < floor 47,000 -> blockExec MUST be 47,000 (state gas cannot discount floor).
		data500 := make([]byte, 500)
		sstoreOnly := []byte{
			byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x00, byte(vm.SSTORE),
			byte(vm.STOP),
		}
		sdb5b := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
			target: {code: sstoreOnly},
		})
		out5b := runTx(sdb5b, cfg, mkMsg(sender, &target, 500_000, 0, data500))
		check("5B tx succeeded", out5b.err == nil && !out5b.res.Failed(), fmt.Sprintf("err=%v vmerr=%v", out5b.err, out5b.res.Err))
		checkEq("5B blockState == 97,920", out5b.blockSt, stateSetSlot)
		checkEq("5B blockExec == 47,000 (floor binds execution dim despite 127,026 total)", out5b.blockExec, 47_000)
		checkEq("5B user UsedGas == 127,026 (29,106 exec + 97,920 state > 47,000 floor)", out5b.res.UsedGas, 127_026)
		checkEq("5B header block_gas_used == max(47,000, 97,920) == 97,920", out5b.blockUsed, stateSetSlot)

		// 5C: Live self-transfer (100 zero bytes, value=1) accepted at gasLimit=18,400 (12k anchor, < 21k).
		sdb5c := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
		})
		out5c := runTx(sdb5c, cfg, mkMsg(sender, &sender, 18_400, 1, data100))
		check("5C self-transfer accepted at gasLimit=18,400 (< 21,000)", out5c.err == nil && !out5c.res.Failed(),
			fmt.Sprintf("err=%v vmerr=%v", out5c.err, out5c.res.Err))
		checkEq("5C user UsedGas == 18,400", out5c.res.UsedGas, 18_400)
		checkEq("5C blockExec == 18,400", out5c.blockExec, 18_400)

		// 5D: Live CREATE tx (100 zero bytes -> executes STOP on byte 0) anchored on 24,000 -> floor=30,400.
		sdb5dReject := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
		})
		out5dReject := runTx(sdb5dReject, cfg, mkMsg(sender, nil, 30_399, 0, data100))
		check("5D CREATE rejected at gasLimit=30,399 with ErrFloorDataGas",
			errors.Is(out5dReject.err, core.ErrFloorDataGas),
			fmt.Sprintf("err=%v", out5dReject.err))

		sdb5dOk := mkState(map[common.Address]accountSpec{
			sender: {balance: rich},
		})
		out5dOk := runTx(sdb5dOk, cfg, mkMsg(sender, nil, 300_000, 0, data100))
		check("5D CREATE succeeded at gasLimit=300,000", out5dOk.err == nil && !out5dOk.res.Failed(),
			fmt.Sprintf("err=%v vmerr=%v", out5dOk.err, out5dOk.res.Err))
		checkEq("5D CREATE blockState == 183,600 (NEW_ACCOUNT)", out5dOk.blockSt, stateNewAccount)
		checkEq("5D CREATE blockExec == 30,400 (24k base + 6.4k floor > 24,408 intrinsic)", out5dOk.blockExec, 30_400)
		// intrinsic = 24,000 + 100*4 (data) + 4*2 (initcode words) = 24,408; total = 24,408 + 183,600 = 208,008.
		checkEq("5D CREATE user UsedGas == 208,008", out5dOk.res.UsedGas, 208_008)
	}

	fmt.Printf("\nSUMMARY: %d checks, %d failures\n", checks, failures)
	if failures > 0 {
		os.Exit(1)
	}
}
