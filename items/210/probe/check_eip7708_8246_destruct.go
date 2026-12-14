package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/triedb"
	"github.com/holiman/uint256"
)

var (
	burnTopicOld         = common.HexToHash("0xcc16f5dbb4873280815c1ee09dbd06736cffcc184412cf7a71a0fdb75d397ca5")
	selfdestructTopicOld = common.HexToHash("0x4bfaba3443c1a1836cd362418edc679fc96cae8449cbefccb6457cdf2c943083")
)

func u64ptr(v uint64) *uint64 { return &v }

func makeConfig(fork string) *params.ChainConfig {
	z := big.NewInt(0)
	switch fork {
	case "berlin":
		return &params.ChainConfig{
			ChainID:             big.NewInt(1),
			HomesteadBlock:      z,
			EIP150Block:         z,
			EIP155Block:         z,
			EIP158Block:         z,
			ByzantiumBlock:      z,
			ConstantinopleBlock: z,
			PetersburgBlock:     z,
			IstanbulBlock:       z,
			MuirGlacierBlock:    z,
			BerlinBlock:         z,
		}
	case "prague":
		cfg := *params.MergedTestChainConfig
		cfg.PragueTime = u64ptr(0)
		cfg.OsakaTime = nil
		cfg.AmsterdamTime = nil
		return &cfg
	case "amsterdam":
		cfg := *params.MergedTestChainConfig
		cfg.PragueTime = u64ptr(0)
		cfg.OsakaTime = u64ptr(0)
		cfg.AmsterdamTime = u64ptr(0)
		return &cfg
	default:
		panic("unknown fork: " + fork)
	}
}

type envState struct {
	tdb  *triedb.Database
	sdb  *state.StateDB
	root common.Hash
}

func newEnvState(alloc types.GenesisAlloc) *envState {
	memdb := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(memdb, triedb.HashDefaults)
	sdb, err := state.New(types.EmptyRootHash, state.NewDatabase(tdb, nil))
	if err != nil {
		panic(err)
	}
	for addr, acc := range alloc {
		sdb.CreateAccount(addr)
		if acc.Balance != nil {
			sdb.SetBalance(addr, uint256.MustFromBig(acc.Balance), 0)
		}
		if acc.Nonce != 0 {
			sdb.SetNonce(addr, acc.Nonce, 0)
		}
		if len(acc.Code) > 0 {
			sdb.SetCode(addr, acc.Code, 0)
		}
		for k, v := range acc.Storage {
			sdb.SetState(addr, k, v)
		}
	}
	root, err := sdb.Commit(params.Rules{}, 0)
	if err != nil {
		panic(err)
	}
	if err := tdb.Commit(root, false); err != nil {
		panic(err)
	}
	sdb, err = state.New(root, state.NewDatabase(tdb, nil))
	if err != nil {
		panic(err)
	}
	return &envState{tdb: tdb, sdb: sdb, root: root}
}

func (e *envState) reopenAt(root common.Hash) *state.StateDB {
	sdb, err := state.New(root, state.NewDatabase(e.tdb, nil))
	if err != nil {
		panic(err)
	}
	return sdb
}

func makeBlockCtx(cfg *params.ChainConfig, coinbase common.Address, baseFee uint64, blockNum uint64) vm.BlockContext {
	var random *common.Hash
	var bf *big.Int
	if cfg.IsLondon(new(big.Int).SetUint64(blockNum)) {
		bf = new(big.Int).SetUint64(baseFee)
	}
	if cfg.TerminalTotalDifficulty != nil && cfg.TerminalTotalDifficulty.Sign() == 0 {
		h := common.HexToHash("0x1234")
		random = &h
	}
	return vm.BlockContext{
		CanTransfer:      core.CanTransfer,
		Transfer:         core.Transfer,
		GetHash:          func(uint64) common.Hash { return common.Hash{} },
		Coinbase:         coinbase,
		BlockNumber:      new(big.Int).SetUint64(blockNum),
		Time:             1000,
		Difficulty:       big.NewInt(0),
		BaseFee:          bf,
		BlobBaseFee:      big.NewInt(1),
		GasLimit:         30_000_000,
		Random:           random,
		CostPerStateByte: params.CostPerStateByte,
	}
}

func execTx(cfg *params.ChainConfig, sdb *state.StateDB, bctx vm.BlockContext, txIdx int, msg *core.Message) (*core.ExecutionResult, []*types.Log) {
	rules := cfg.Rules(bctx.BlockNumber, bctx.Random != nil, bctx.Time)
	txHash := common.BigToHash(big.NewInt(int64(txIdx + 1)))
	sdb.SetTxContext(txHash, txIdx, uint32(txIdx+1))
	evm := vm.NewEVM(bctx, sdb, cfg, vm.Config{})
	gp := core.NewGasPool(bctx.GasLimit)
	res, err := core.ApplyMessage(evm, msg, gp)
	if err != nil {
		panic(fmt.Sprintf("tx %d consensus error: %v", txIdx, err))
	}
	sdb.Finalise(rules)
	logs := sdb.GetLogs(txHash, bctx.BlockNumber.Uint64(), common.Hash{}, bctx.Time)
	return res, logs
}

func check(cond bool, msg string) {
	if !cond {
		fmt.Fprintf(os.Stderr, "FAIL: %s\n", msg)
		os.Exit(1)
	}
}

func isTransferLog(l *types.Log, from, to common.Address, amount uint64) bool {
	if l.Address != params.SystemAddress || len(l.Topics) != 3 {
		return false
	}
	if l.Topics[0] != params.EthTransferLogEvent {
		return false
	}
	if l.Topics[1] != common.BytesToHash(from.Bytes()) || l.Topics[2] != common.BytesToHash(to.Bytes()) {
		return false
	}
	want := uint256.NewInt(amount).Bytes32()
	return bytes.Equal(l.Data, want[:])
}

func hasNoBurnLogs(logs []*types.Log) bool {
	for _, l := range logs {
		if len(l.Topics) > 0 && (l.Topics[0] == burnTopicOld || l.Topics[0] == selfdestructTopicOld) {
			return false
		}
	}
	return true
}

func main() {
	sender := common.HexToAddress("0x1000000000000000000000000000000000000001")
	beneficiary := common.HexToAddress("0x2000000000000000000000000000000000000002")
	oneEth := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	fmt.Println("=== Section 1: Destroyed coinbase fee ordering & cross-tx persistence ===")

	// C1: Prague (EIP-6780, pre-EIP-8246) — same-tx CREATE(coinbase) + SELFDESTRUCT(self / other)
	{
		cfg := makeConfig("prague")
		coinbase := crypto.CreateAddress(sender, 0)
		// Self-SD initcode: ADDRESS (0x30), SELFDESTRUCT (0xff)
		initSelf := []byte{byte(vm.ADDRESS), byte(vm.SELFDESTRUCT)}
		env1 := newEnvState(types.GenesisAlloc{sender: {Balance: oneEth}})
		bctx := makeBlockCtx(cfg, coinbase, 10, 1)
		res1, logs1 := execTx(cfg, env1.sdb, bctx, 0, &core.Message{
			From: sender, Nonce: 0, GasLimit: 500_000,
			GasPrice: uint256.NewInt(12), GasFeeCap: uint256.NewInt(12), GasTipCap: uint256.NewInt(2),
			Value: uint256.NewInt(1000), Data: initSelf,
		})
		check(res1.Err == nil, "C1a failed")
		check(!env1.sdb.Exist(coinbase) && env1.sdb.GetBalance(coinbase).IsZero(), "C1a coinbase must be deleted pre-8246")
		check(len(logs1) == 0, "C1a no logs pre-Amsterdam")

		// Other-beneficiary SD initcode: PUSH20 beneficiary, SELFDESTRUCT
		initOther := append([]byte{byte(vm.PUSH20)}, beneficiary.Bytes()...)
		initOther = append(initOther, byte(vm.SELFDESTRUCT))
		env2 := newEnvState(types.GenesisAlloc{sender: {Balance: oneEth}})
		res2, logs2 := execTx(cfg, env2.sdb, bctx, 0, &core.Message{
			From: sender, Nonce: 0, GasLimit: 500_000,
			GasPrice: uint256.NewInt(12), GasFeeCap: uint256.NewInt(12), GasTipCap: uint256.NewInt(2),
			Value: uint256.NewInt(1000), Data: initOther,
		})
		check(res2.Err == nil, "C1b failed")
		check(!env2.sdb.Exist(coinbase) && env2.sdb.GetBalance(coinbase).IsZero(), "C1b coinbase must be deleted pre-8246 (fee burned)")
		check(env2.sdb.GetBalance(beneficiary).Uint64() == 1000, "C1b beneficiary must receive 1000")
		check(len(logs2) == 0, "C1b no logs pre-Amsterdam")
		fmt.Printf("  [PASS] C1 (Prague): self-SD & other-SD both burn coinbase tip (gasUsed=%d/%d, coinbaseExist=false, benefBal=%d, logs=0)\n",
			res1.UsedGas, res2.UsedGas, env2.sdb.GetBalance(beneficiary).Uint64())
	}

	// C2: Amsterdam (EIP-8246 + EIP-7708) — CREATE(coinbase) + SSTORE + SELFDESTRUCT(coinbase) + Tx 1 fee accumulation
	{
		cfg := makeConfig("amsterdam")
		coinbase := crypto.CreateAddress(sender, 0)
		slot5 := common.BigToHash(big.NewInt(5))
		// PUSH1 0xaa, PUSH1 0x05, SSTORE, ADDRESS, SELFDESTRUCT
		initcode := []byte{byte(vm.PUSH1), 0xaa, byte(vm.PUSH1), 0x05, byte(vm.SSTORE), byte(vm.ADDRESS), byte(vm.SELFDESTRUCT)}
		env := newEnvState(types.GenesisAlloc{sender: {Balance: oneEth}})
		bctx := makeBlockCtx(cfg, coinbase, 10, 1)

		res0, logs0 := execTx(cfg, env.sdb, bctx, 0, &core.Message{
			From: sender, Nonce: 0, GasLimit: 1_000_000,
			GasPrice: uint256.NewInt(12), GasFeeCap: uint256.NewInt(12), GasTipCap: uint256.NewInt(2),
			Value: uint256.NewInt(1000), Data: initcode,
		})
		check(res0.Err == nil, "C2 tx0 failed")
		wantBal0 := 1000 + res0.UsedGas*2
		check(env.sdb.Exist(coinbase), "C2 coinbase must survive under EIP-8246")
		check(env.sdb.GetBalance(coinbase).Uint64() == wantBal0, fmt.Sprintf("C2 bal=%d want=%d", env.sdb.GetBalance(coinbase).Uint64(), wantBal0))
		check(env.sdb.GetNonce(coinbase) == 0, "C2 nonce must reset to 0")
		check(env.sdb.GetCodeSize(coinbase) == 0, "C2 code must be cleared")
		check(env.sdb.GetState(coinbase, slot5) == (common.Hash{}), "C2 slot5 must be cleared")
		check(len(logs0) == 1 && isTransferLog(logs0[0], sender, coinbase, 1000), "C2 must emit only Transfer(sender->coinbase,1000)")
		check(hasNoBurnLogs(logs0), "C2 must emit no burn log")

		// Tx 1 in same block pays tip=3/gas to surviving coinbase
		res1, logs1 := execTx(cfg, env.sdb, bctx, 1, &core.Message{
			From: sender, To: &beneficiary, Nonce: 1, GasLimit: 100_000,
			GasPrice: uint256.NewInt(13), GasFeeCap: uint256.NewInt(13), GasTipCap: uint256.NewInt(3),
			Value: uint256.NewInt(0),
		})
		check(res1.Err == nil, "C2 tx1 failed")
		wantBal1 := wantBal0 + res1.UsedGas*3
		check(env.sdb.GetBalance(coinbase).Uint64() == wantBal1, "C2 tx1 must accumulate fee onto surviving coinbase")
		check(len(logs1) == 0, "C2 tx1 zero-value must emit 0 logs")
		fmt.Printf("  [PASS] C2 (Amsterdam self-SD coinbase + Tx1): bal0=%d (1000+%d*2), nonce=0, code=0, slot5=0, logs0=1(Transfer), bal1=%d (+%d*3)\n",
			wantBal0, res0.UsedGas, wantBal1, res1.UsedGas)
	}

	// C3: Amsterdam (EIP-8246 + EIP-7708) — CREATE(coinbase) + SELFDESTRUCT(beneficiary != coinbase), tip>0 vs tip==0
	{
		cfg := makeConfig("amsterdam")
		coinbase := crypto.CreateAddress(sender, 0)
		initOther := append([]byte{byte(vm.PUSH20)}, beneficiary.Bytes()...)
		initOther = append(initOther, byte(vm.SELFDESTRUCT))

		// 3a: tip = 2 > 0
		envA := newEnvState(types.GenesisAlloc{sender: {Balance: oneEth}})
		bctx := makeBlockCtx(cfg, coinbase, 10, 1)
		resA, logsA := execTx(cfg, envA.sdb, bctx, 0, &core.Message{
			From: sender, Nonce: 0, GasLimit: 1_000_000,
			GasPrice: uint256.NewInt(12), GasFeeCap: uint256.NewInt(12), GasTipCap: uint256.NewInt(2),
			Value: uint256.NewInt(1000), Data: initOther,
		})
		check(resA.Err == nil, "C3a failed")
		wantFee := resA.UsedGas * 2
		check(envA.sdb.Exist(coinbase) && envA.sdb.GetBalance(coinbase).Uint64() == wantFee, "C3a coinbase must keep fee balance")
		check(envA.sdb.GetNonce(coinbase) == 0 && envA.sdb.GetCodeSize(coinbase) == 0, "C3a coinbase nonce/code must clear")
		check(envA.sdb.GetBalance(beneficiary).Uint64() == 1000, "C3a beneficiary must get 1000")
		check(len(logsA) == 2 && isTransferLog(logsA[0], sender, coinbase, 1000) && isTransferLog(logsA[1], coinbase, beneficiary, 1000),
			"C3a must emit exactly [Transfer(sender->coinbase,1000), Transfer(coinbase->beneficiary,1000)]")
		check(hasNoBurnLogs(logsA), "C3a no burn logs")

		// 3b: tip = 0 -> coinbase ends empty -> deleted by EIP-161
		envB := newEnvState(types.GenesisAlloc{sender: {Balance: oneEth}})
		resB, logsB := execTx(cfg, envB.sdb, bctx, 0, &core.Message{
			From: sender, Nonce: 0, GasLimit: 1_000_000,
			GasPrice: uint256.NewInt(10), GasFeeCap: uint256.NewInt(10), GasTipCap: uint256.NewInt(0),
			Value: uint256.NewInt(1000), Data: initOther,
		})
		check(resB.Err == nil, "C3b failed")
		check(!envB.sdb.Exist(coinbase) && envB.sdb.GetBalance(coinbase).IsZero(), "C3b zero-tip empty coinbase must be pruned by EIP-161")
		check(len(logsB) == 2 && hasNoBurnLogs(logsB), "C3b logs mismatch")
		fmt.Printf("  [PASS] C3 (Amsterdam other-SD coinbase): tip=2 -> coinbaseBal=%d(exist=true,logs=2); tip=0 -> coinbaseExist=false(EIP-161)\n", wantFee)
	}

	fmt.Println("=== Section 2: Destroyed sender (tx.from) gas refund ===")

	// S1: Pre-Cancun (Berlin, pre-EIP-3607/6780) — contract sender self-destructs (succeeding vs inner-reverted)
	{
		cfg := makeConfig("berlin")
		coinbase := common.HexToAddress("0x3000000000000000000000000000000000000003")
		callerHelper := common.HexToAddress("0x4000000000000000000000000000000000000004")
		// sender code: PUSH20 beneficiary; SELFDESTRUCT
		senderCode := append([]byte{byte(vm.PUSH20)}, beneficiary.Bytes()...)
		senderCode = append(senderCode, byte(vm.SELFDESTRUCT))
		// helper code: CALL(gas=50000, addr=sender, value=0, 0,0,0,0); PUSH1 0; PUSH1 0; REVERT
		// Forces sender to execute SELFDESTRUCT in inner frame, then reverts that inner frame? Wait: if helper reverts, tx reverts!
		// Instead have router call helper (which calls sender -> SD, then helper reverts) and router stops cleanly!
		router := common.HexToAddress("0x5000000000000000000000000000000000000005")
		// helper: CALL(sender) then REVERT(0,0)
		helperCode := []byte{
			byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.PUSH1), 0,
			byte(vm.PUSH20),
		}
		helperCode = append(helperCode, sender.Bytes()...)
		helperCode = append(helperCode, byte(vm.GAS), byte(vm.CALL), byte(vm.POP), byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.REVERT))
		// router: CALL(helper) then STOP (ignores revert -> tx succeeds, inner SD reverted)
		routerCode := []byte{
			byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.PUSH1), 0,
			byte(vm.PUSH20),
		}
		routerCode = append(routerCode, callerHelper.Bytes()...)
		routerCode = append(routerCode, byte(vm.GAS), byte(vm.CALL), byte(vm.POP), byte(vm.STOP))

		// S1a: direct call tx.to == sender -> succeeding SELFDESTRUCT burns gas refund
		envA := newEnvState(types.GenesisAlloc{
			sender: {Balance: big.NewInt(10_000_000), Code: senderCode},
		})
		bctx := makeBlockCtx(cfg, coinbase, 0, 1)
		resA, _ := execTx(cfg, envA.sdb, bctx, 0, (&core.Message{
			From: sender, To: &sender, Nonce: 0, GasLimit: 200_000,
			GasPrice: uint256.NewInt(10), GasFeeCap: uint256.NewInt(10), GasTipCap: uint256.NewInt(10),
			Value: uint256.NewInt(0),
		}).SkipEOACheck())
		check(resA.Err == nil, "S1a failed")
		check(!envA.sdb.Exist(sender) && envA.sdb.GetBalance(sender).IsZero(), "S1a destroyed sender must be deleted (refund burned)")
		// Beneficiary received balance after buyGas: 10_000_000 - 200_000*10 = 8_000_000
		check(envA.sdb.GetBalance(beneficiary).Uint64() == 8_000_000, "S1a beneficiary must receive post-buyGas balance")

		// S1b: inner-reverted SELFDESTRUCT -> sender survives and receives unused gas refund
		envB := newEnvState(types.GenesisAlloc{
			sender:       {Balance: big.NewInt(10_000_000), Code: senderCode},
			callerHelper: {Code: helperCode},
			router:       {Code: routerCode},
		})
		resB, _ := execTx(cfg, envB.sdb, bctx, 0, (&core.Message{
			From: sender, To: &router, Nonce: 0, GasLimit: 200_000,
			GasPrice: uint256.NewInt(10), GasFeeCap: uint256.NewInt(10), GasTipCap: uint256.NewInt(10),
			Value: uint256.NewInt(0),
		}).SkipEOACheck())
		check(resB.Err == nil, "S1b failed")
		wantSenderB := 10_000_000 - resB.UsedGas*10
		check(envB.sdb.Exist(sender) && envB.sdb.GetBalance(sender).Uint64() == wantSenderB,
			fmt.Sprintf("S1b reverted SD must preserve sender refund: got=%d want=%d", envB.sdb.GetBalance(sender).Uint64(), wantSenderB))
		fmt.Printf("  [PASS] S1 (Berlin contract sender): commit-SD burns refund (senderExist=false, benef=8000000); inner-reverted-SD keeps refund (senderBal=%d, gasUsed=%d)\n",
			wantSenderB, resB.UsedGas)
	}

	// S2: Amsterdam EIP-7702 delegated sender executes SELFDESTRUCT(beneficiary)
	{
		cfg := makeConfig("amsterdam")
		coinbase := common.HexToAddress("0x3000000000000000000000000000000000000003")
		impl := common.HexToAddress("0x6000000000000000000000000000000000000006")
		implCode := append([]byte{byte(vm.PUSH20)}, beneficiary.Bytes()...)
		implCode = append(implCode, byte(vm.SELFDESTRUCT))
		delegation := types.AddressToEIP7702Delegation(impl)

		initBal := uint64(50_000_000)
		gasLimit := uint64(500_000)
		gasPrice := uint64(10)
		env := newEnvState(types.GenesisAlloc{
			sender: {Balance: new(big.Int).SetUint64(initBal), Code: delegation},
			impl:   {Code: implCode},
		})
		bctx := makeBlockCtx(cfg, coinbase, 10, 1)
		res, logs := execTx(cfg, env.sdb, bctx, 0, &core.Message{
			From: sender, To: &sender, Nonce: 0, GasLimit: gasLimit,
			GasPrice: uint256.NewInt(gasPrice), GasFeeCap: uint256.NewInt(gasPrice), GasTipCap: uint256.NewInt(0),
			Value: uint256.NewInt(0),
		})
		check(res.Err == nil, "S2 failed")
		swept := initBal - gasLimit*gasPrice
		wantRefund := (gasLimit - res.UsedGas) * gasPrice
		check(env.sdb.Exist(sender), "S2 EIP-7702 sender must NOT be destroyed under EIP-6780")
		check(env.sdb.GetBalance(sender).Uint64() == wantRefund, fmt.Sprintf("S2 sender refund=%d want=%d", env.sdb.GetBalance(sender).Uint64(), wantRefund))
		check(env.sdb.GetBalance(beneficiary).Uint64() == swept, "S2 beneficiary must receive swept balance")
		check(bytes.Equal(env.sdb.GetCode(sender), delegation), "S2 delegation code must persist")
		check(len(logs) == 1 && isTransferLog(logs[0], sender, beneficiary, swept), "S2 must emit Transfer(sender->beneficiary, swept)")
		fmt.Printf("  [PASS] S2 (Amsterdam EIP-7702 delegated sender): EIP-6780 keeps sender alive, swept=%d, refund=%d, logs=1(Transfer)\n",
			swept, wantRefund)
	}

	fmt.Println("=== Section 3: EIP-7708 log filtering & multi-destruct no-burn check (Amsterdam) ===")
	{
		cfg := makeConfig("amsterdam")
		coinbase := common.HexToAddress("0x3000000000000000000000000000000000000003")
		factory := common.HexToAddress("0x7000000000000000000000000000000000000007")
		// Child A initcode: ADDRESS; SELFDESTRUCT (keeps endowment=111)
		initA := []byte{byte(vm.ADDRESS), byte(vm.SELFDESTRUCT)}
		// Child B initcode: PUSH20 beneficiary; SELFDESTRUCT (sweeps endowment=222 to beneficiary)
		initB := append([]byte{byte(vm.PUSH20)}, beneficiary.Bytes()...)
		initB = append(initB, byte(vm.SELFDESTRUCT))

		// Build factory bytecode:
		// 1) Deploy initA via CREATE2(val=111, salt=saltHi) -> C_hi
		// 2) Deploy initB via CREATE2(val=222, salt=saltLo) -> C_lo, then CALL(C_lo, val=77) post-SD!
		// 3) CALL(beneficiary, val=0) (zero-value, must emit 0 logs)
		// 4) CALL(factory, val=5) (self-transfer; re-entry stops immediately via CALLDATASIZE check)
		// Pick two salts so addrA > addrB to exercise descending creation order.
		var saltA, saltB [32]byte
		var addrA, addrB common.Address
		for s := uint64(0); s < 10000; s++ {
			var cand [32]byte
			cand[31] = byte(s)
			cand[30] = byte(s >> 8)
			a := crypto.CreateAddress2(factory, cand, crypto.Keccak256(initA))
			b := crypto.CreateAddress2(factory, cand, crypto.Keccak256(initB))
			if bytes.Compare(a.Bytes(), b.Bytes()) > 0 {
				saltA, saltB = cand, cand
				addrA, addrB = a, b
				break
			}
		}
		check(bytes.Compare(addrA.Bytes(), addrB.Bytes()) > 0, "salt search failed")

		var fc []byte
		// If CALLDATASIZE > 0 (self-call guard), STOP immediately:
		// CALLDATASIZE (0x36), ISZERO (0x15), PUSH1 bodyOff, JUMPI (0x57), STOP (0x00), JUMPDEST (0x5b)
		fc = append(fc, byte(vm.CALLDATASIZE), byte(vm.ISZERO), byte(vm.PUSH1), 6, byte(vm.JUMPI), byte(vm.STOP), byte(vm.JUMPDEST))
		// Store initA (2 bytes) at mem[0..2]: PUSH2 0x30ff, PUSH1 0, MSTORE -> sits at bytes [30..32]
		fc = append(fc, byte(vm.PUSH2), initA[0], initA[1], byte(vm.PUSH0), byte(vm.MSTORE))
		// CREATE2(val=111, off=30, len=2, salt=saltA)
		fc = append(fc, byte(vm.PUSH32))
		fc = append(fc, saltA[:]...)
		fc = append(fc, byte(vm.PUSH1), 2, byte(vm.PUSH1), 30, byte(vm.PUSH1), 111, byte(vm.CREATE2), byte(vm.POP))
		// Store initB (22 bytes) right-aligned in 32-byte word at mem[0..32] -> sits at bytes [10..32]
		var wB [32]byte
		copy(wB[32-len(initB):], initB)
		fc = append(fc, byte(vm.PUSH32))
		fc = append(fc, wB[:]...)
		fc = append(fc, byte(vm.PUSH0), byte(vm.MSTORE))
		// CREATE2(val=222, off=10, len=22, salt=saltB), save C_lo at mem[64]
		fc = append(fc, byte(vm.PUSH32))
		fc = append(fc, saltB[:]...)
		fc = append(fc, byte(vm.PUSH1), byte(len(initB)), byte(vm.PUSH1), byte(32-len(initB)), byte(vm.PUSH1), 222, byte(vm.CREATE2))
		fc = append(fc, byte(vm.PUSH1), 64, byte(vm.MSTORE))
		// Post-SD CALL(C_lo, val=77)
		fc = append(fc, byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH1), 77, byte(vm.PUSH1), 64, byte(vm.MLOAD), byte(vm.GAS), byte(vm.CALL), byte(vm.POP))
		// Zero-value CALL(beneficiary, val=0)
		fc = append(fc, byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH20))
		fc = append(fc, beneficiary.Bytes()...)
		fc = append(fc, byte(vm.GAS), byte(vm.CALL), byte(vm.POP))
		// Self-CALL(factory, val=5, calldataLen=1)
		fc = append(fc, byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH1), 1, byte(vm.PUSH0), byte(vm.PUSH1), 5, byte(vm.ADDRESS), byte(vm.GAS), byte(vm.CALL), byte(vm.POP))
		fc = append(fc, byte(vm.STOP))

		env := newEnvState(types.GenesisAlloc{
			sender:  {Balance: oneEth},
			factory: {Nonce: 1, Balance: big.NewInt(1000), Code: fc},
		})
		bctx := makeBlockCtx(cfg, coinbase, 10, 1)
		res, logs := execTx(cfg, env.sdb, bctx, 0, &core.Message{
			From: sender, To: &factory, Nonce: 0, GasLimit: 2_000_000,
			GasPrice: uint256.NewInt(10), GasFeeCap: uint256.NewInt(10), GasTipCap: uint256.NewInt(0),
			Value: uint256.NewInt(0),
		})
		check(res.Err == nil, fmt.Sprintf("L1 failed: %v", res.Err))
		check(env.sdb.GetBalance(addrA).Uint64() == 111 && env.sdb.GetNonce(addrA) == 0 && env.sdb.GetCodeSize(addrA) == 0, "L1 addrA must survive with 111")
		check(env.sdb.GetBalance(addrB).Uint64() == 77 && env.sdb.GetNonce(addrB) == 0 && env.sdb.GetCodeSize(addrB) == 0, "L1 addrB must survive with 77")
		check(env.sdb.GetBalance(beneficiary).Uint64() == 222, "L1 beneficiary must receive 222")
		// Expected exact 4 Transfer logs:
		// [0] factory -> addrA (111) from CREATE2
		// [1] factory -> addrB (222) from CREATE2
		// [2] addrB -> beneficiary (222) from SELFDESTRUCT
		// [3] factory -> addrB (77) from post-SD CALL
		// Omitted: self-SD(addrA), zero-val CALL, self-CALL(factory->factory,5), and any Burn logs!
		check(len(logs) == 4, fmt.Sprintf("L1 expected 4 logs, got %d", len(logs)))
		check(isTransferLog(logs[0], factory, addrA, 111), "L1 log0 mismatch")
		check(isTransferLog(logs[1], factory, addrB, 222), "L1 log1 mismatch")
		check(isTransferLog(logs[2], addrB, beneficiary, 222), "L1 log2 mismatch")
		check(isTransferLog(logs[3], factory, addrB, 77), "L1 log3 mismatch")
		check(hasNoBurnLogs(logs), "L1 unexpected burn log")
		fmt.Printf("  [PASS] L1 (Amsterdam multi-destruct & filters): addrA=%s(bal=111) > addrB=%s(bal=77); exact 4 Transfer logs, 0 Burn logs, zero-val & self-CALL & self-SD omitted\n",
			addrA.Hex()[:10], addrB.Hex()[:10])
	}

	fmt.Println("=== Section 4: Same-tx EIP-8246 survivor storage wipe (fresh vs synthetic pre-storage) ===")

	// W1: Fresh address -> CREATE + SSTORE(K1, 0xdead) + SELFDESTRUCT(self), committed to MPT
	{
		cfg := makeConfig("amsterdam")
		coinbase := common.HexToAddress("0x3000000000000000000000000000000000000003")
		target := crypto.CreateAddress(sender, 0)
		k1 := common.BigToHash(big.NewInt(1))
		// PUSH2 0xdead, PUSH1 1, SSTORE, ADDRESS, SELFDESTRUCT
		initFresh := []byte{byte(vm.PUSH2), 0xde, 0xad, byte(vm.PUSH1), 1, byte(vm.SSTORE), byte(vm.ADDRESS), byte(vm.SELFDESTRUCT)}
		env := newEnvState(types.GenesisAlloc{sender: {Balance: oneEth}})
		bctx := makeBlockCtx(cfg, coinbase, 10, 1)
		res, _ := execTx(cfg, env.sdb, bctx, 0, &core.Message{
			From: sender, Nonce: 0, GasLimit: 1_000_000,
			GasPrice: uint256.NewInt(10), GasFeeCap: uint256.NewInt(10), GasTipCap: uint256.NewInt(0),
			Value: uint256.NewInt(500), Data: initFresh,
		})
		check(res.Err == nil, "W1 failed")
		postRoot, err := env.sdb.Commit(cfg.Rules(bctx.BlockNumber, bctx.Random != nil, bctx.Time), 1)
		check(err == nil, fmt.Sprintf("W1 commit err: %v", err))
		check(env.tdb.Commit(postRoot, false) == nil, "W1 tdb commit err")
		post := env.reopenAt(postRoot)
		check(post.GetBalance(target).Uint64() == 500, "W1 balance mismatch")
		check(post.GetNonce(target) == 0 && post.GetCodeSize(target) == 0, "W1 nonce/code mismatch")
		check(post.GetState(target, k1) == (common.Hash{}), "W1 fresh storage must be cleared")
		check(post.GetStorageRoot(target) == types.EmptyRootHash, "W1 storage root must be empty")
		fmt.Printf("  [PASS] W1 (Amsterdam fresh survivor): bal=500, nonce=0, code=0, slot1=0x00, storageRoot=EmptyRootHash\n")
	}

	// W2: Synthetic pre-existing storage {nonce: 0, bal: 100, code: nil, storage[K1]: 0xbeef}
	// Demonstrates geth finaliseAmsterdam (statedb.go:933-937) retaining obj.origin.Root!
	{
		cfg := makeConfig("amsterdam")
		coinbase := common.HexToAddress("0x3000000000000000000000000000000000000003")
		target := crypto.CreateAddress(sender, 0)
		k1 := common.BigToHash(big.NewInt(1))
		k2 := common.BigToHash(big.NewInt(2))
		vOld := common.HexToHash("0x000000000000000000000000000000000000000000000000000000000000beef")

		// Initcode: SSTORE(K1, 0); SSTORE(K2, 0xcafe); ADDRESS; SELFDESTRUCT
		initSynth := []byte{
			byte(vm.PUSH0), byte(vm.PUSH1), 1, byte(vm.SSTORE),
			byte(vm.PUSH2), 0xca, 0xfe, byte(vm.PUSH1), 2, byte(vm.SSTORE),
			byte(vm.ADDRESS), byte(vm.SELFDESTRUCT),
		}
		env := newEnvState(types.GenesisAlloc{
			sender: {Balance: oneEth},
			target: {Balance: big.NewInt(100), Nonce: 0, Storage: map[common.Hash]common.Hash{k1: vOld}},
		})
		bctx := makeBlockCtx(cfg, coinbase, 10, 1)
		res, _ := execTx(cfg, env.sdb, bctx, 0, &core.Message{
			From: sender, Nonce: 0, GasLimit: 1_000_000,
			GasPrice: uint256.NewInt(10), GasFeeCap: uint256.NewInt(10), GasTipCap: uint256.NewInt(0),
			Value: uint256.NewInt(50), Data: initSynth,
		})
		check(res.Err == nil, fmt.Sprintf("W2 failed: %v", res.Err))
		postRoot, err := env.sdb.Commit(cfg.Rules(bctx.BlockNumber, bctx.Random != nil, bctx.Time), 1)
		check(err == nil, fmt.Sprintf("W2 commit err: %v", err))
		check(env.tdb.Commit(postRoot, false) == nil, "W2 tdb commit err")
		post := env.reopenAt(postRoot)
		gotK1 := post.GetState(target, k1)
		gotK2 := post.GetState(target, k2)
		gotRoot := post.GetStorageRoot(target)
		check(post.GetBalance(target).Uint64() == 150, "W2 balance must be 150")
		check(post.GetNonce(target) == 0 && post.GetCodeSize(target) == 0, "W2 nonce/code must be 0")
		check(gotK1 == vOld, fmt.Sprintf("W2 expected geth to retain stale K1=0xbeef, got %s", hex.EncodeToString(gotK1[:])))
		check(gotK2 == (common.Hash{}), "W2 K2 should be 0")
		check(gotRoot != types.EmptyRootHash, "W2 expected geth storageRoot != EmptyRootHash")
		fmt.Printf("  [CONFIRMED SPLIT] W2 (Amsterdam synthetic pre-storage): bal=150, nonce=0, code=0, K2=0x00, BUT geth retains stale K1=0x%x (storageRoot=%s != EmptyRootHash)\n",
			gotK1[30:32], gotRoot.Hex()[:14])
	}

	fmt.Println("ALL CHECKS PASSED")
}
