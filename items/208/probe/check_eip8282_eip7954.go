// items/208/probe/check_eip8282_eip7954.go — empirical probe for item #208
// (EIP-8282 builder execution requests, EIP-7997 removal, and EIP-7954
// 64 KiB / 128 KiB code and initcode limits at Amsterdam).
//
// Exercises go-ethereum's live state processor, EVM, and BAL validator across
// all three audit scopes:
//
//   B1  EIP-8282 canonical addresses, bytecode keccak256 hashes (cross-checked
//       against Nethermind Eip8282Constants), and Hoodi Amsterdam timestamp
//   B2  EIP-8282 fork gating (Osaka skips 0x03/0x04; Amsterdam rejects empty
//       code at BuilderDepositAddress or BuilderExitAddress)
//   B3  EIP-8282 PostExecution ordering (0x00 -> 0x01 -> 0x02 -> 0x03 -> 0x04),
//       empty-output omission (EmptyRequestsHash), INHIBITOR clearing on
//       BuilderExitCode, CalcRequestsHash, and BAL index N+1 (SYSTEM_ADDRESS excluded)
//   N1  EIP-7997 removal: PreExecution at Amsterdam activation leaves
//       0x4e59b44847b379578588920cA78FbF26c0B4956C empty (no irregular transition)
//   C1  EIP-7954 CheckMaxCodeSize / CheckMaxInitCodeSize (Osaka vs Amsterdam)
//   C2  EIP-7954 live runtime code deposit: 65,536 ok (with JUMPDEST at pc=65535)
//       vs 65,537 reject across CREATE, CREATE2, and tx-to-nil ApplyMessage
//   C3  EIP-7954 live initcode limit: 131,072 ok (with >16-bit JUMP to pc=131070)
//       vs 131,073 reject across CREATE, CREATE2, and tx-to-nil ApplyMessage
//   C4  EIP-7954 / EIP-7928 BAL code_changes cap: 65,536 valid vs 65,537 reject
//
// Run from vendor/go-ethereum:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/208/probe/check_eip8282_eip7954.go
package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"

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
	callerAddr   = common.HexToAddress("0x000000000000000000000000000000000000cafe")
	factoryAddr  = common.HexToAddress("0x000000000000000000000000000000000000f0c7")
	coinbaseAddr = common.HexToAddress("0x0000000000000000000000000000000000000001")
	depositAddr  = common.HexToAddress("0x00000000219ab540356cBB839Cbe05303d7705Fa")
)

func u64ptr(v uint64) *uint64 { return &v }

func mustCheck(cond bool, msg string) {
	if !cond {
		fmt.Fprintf(os.Stderr, "FAIL: %s\n", msg)
		os.Exit(1)
	}
}

func makeChainConfig(amsterdamTime *uint64) *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	cfg.ShanghaiTime = u64ptr(0)
	cfg.CancunTime = u64ptr(0)
	cfg.PragueTime = u64ptr(0)
	cfg.OsakaTime = u64ptr(0)
	cfg.AmsterdamTime = amsterdamTime
	cfg.DepositContractAddress = depositAddr
	return &cfg
}

func newBlockContext(blockNum, blockTime, gasLimit uint64) vm.BlockContext {
	return vm.BlockContext{
		CanTransfer: func(db vm.StateDB, addr common.Address, amount *uint256.Int) bool {
			return db.GetBalance(addr).Cmp(amount) >= 0
		},
		Transfer: func(db vm.StateDB, sender, recipient common.Address, amount *uint256.Int, _ *params.Rules) {
			db.SubBalance(sender, amount, tracing.BalanceChangeTransfer)
			db.AddBalance(recipient, amount, tracing.BalanceChangeTransfer)
		},
		GetHash:          func(n uint64) common.Hash { return common.Hash{} },
		Coinbase:         coinbaseAddr,
		BlockNumber:      new(big.Int).SetUint64(blockNum),
		Time:             blockTime,
		Difficulty:       big.NewInt(0),
		GasLimit:         gasLimit,
		BaseFee:          big.NewInt(1),
		BlobBaseFee:      big.NewInt(1),
		Random:           &common.Hash{1},
		CostPerStateByte: params.CostPerStateByte,
	}
}

func newTestStateDB() *state.StateDB {
	sdb, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	mustCheck(err == nil, fmt.Sprintf("state.New failed: %v", err))
	return sdb
}

func newFundedStateDB() *state.StateDB {
	sdb := newTestStateDB()
	sdb.CreateAccount(callerAddr)
	balWei, _ := uint256.FromBig(new(big.Int).Mul(big.NewInt(1_000_000), big.NewInt(1e18)))
	sdb.SetBalance(callerAddr, balWei, tracing.BalanceChangeUnspecified)
	return sdb
}

func deploySystemContracts(sdb *state.StateDB, withBuilderDeposit, withBuilderExit bool) {
	deploy := func(addr common.Address, code []byte) {
		sdb.CreateAccount(addr)
		sdb.SetNonce(addr, 1, tracing.NonceChangeUnspecified)
		sdb.SetCode(addr, code, tracing.CodeChangeUnspecified)
	}
	deploy(params.BeaconRootsAddress, params.BeaconRootsCode)
	deploy(params.HistoryStorageAddress, params.HistoryStorageCode)
	deploy(params.WithdrawalQueueAddress, params.WithdrawalQueueCode)
	deploy(params.ConsolidationQueueAddress, params.ConsolidationQueueCode)
	if withBuilderDeposit {
		deploy(params.BuilderDepositAddress, params.BuilderDepositCode)
	}
	if withBuilderExit {
		deploy(params.BuilderExitAddress, params.BuilderExitCode)
	}
}

// buildDepositLog creates a syntactically valid EIP-6110 DepositEvent log.
func buildDepositLog() *types.Log {
	topic0 := crypto.Keccak256Hash([]byte("DepositEvent(bytes,bytes,bytes,bytes,bytes)"))
	// ABI encoding: 5 offsets (160B), pubkey (32+64), creds (32+32), amt (32+32), sig (32+96), idx (32+32) = 576B
	data := make([]byte, 576)
	writeU64 := func(off int, v uint64) {
		binary.BigEndian.PutUint64(data[off+24:off+32], v)
	}
	writeU64(0, 160)   // pubkey offset
	writeU64(32, 256)  // withdrawal_credentials offset
	writeU64(64, 320)  // amount offset
	writeU64(96, 384)  // signature offset
	writeU64(128, 512) // index offset

	writeU64(160, 48) // pubkey len
	for i := 0; i < 48; i++ {
		data[192+i] = 0xAA
	}
	writeU64(256, 32) // withdrawal_credentials len
	data[288] = 0x01
	writeU64(320, 8) // amount len
	binary.LittleEndian.PutUint64(data[352:360], 32_000_000_000)
	writeU64(384, 96) // signature len
	for i := 0; i < 96; i++ {
		data[416+i] = 0xBB
	}
	writeU64(512, 8) // index len
	binary.LittleEndian.PutUint64(data[544:552], 7)

	return &types.Log{
		Address: depositAddr,
		Topics:  []common.Hash{topic0},
		Data:    data,
	}
}

func manualRequestsHash(reqs [][]byte) common.Hash {
	outer := sha256.New()
	for _, r := range reqs {
		if len(r) <= 1 {
			continue
		}
		h := sha256.Sum256(r)
		outer.Write(h[:])
	}
	var out common.Hash
	outer.Sum(out[:0])
	return out
}

// ---------------------------------------------------------------------------
// Section 1: EIP-8282 builder execution requests
// ---------------------------------------------------------------------------
func runEIP8282Checks() {
	fmt.Println("=== Section 1: EIP-8282 builder execution requests (0x03, 0x04) ===")

	// B1: Exact canonical addresses, bytecode hashes vs Nethermind Eip8282Constants, and Hoodi activation.
	wantDepositAddr := common.HexToAddress("0x0000bFF46984e3725691FA540a8C7589300D8282")
	wantExitAddr := common.HexToAddress("0x000064D678505ad48F8cCb093BC65613800E8282")
	mustCheck(params.BuilderDepositAddress == wantDepositAddr, "B1 BuilderDepositAddress mismatch")
	mustCheck(params.BuilderExitAddress == wantExitAddr, "B1 BuilderExitAddress mismatch")

	depCodeHash := crypto.Keccak256Hash(params.BuilderDepositCode)
	exitCodeHash := crypto.Keccak256Hash(params.BuilderExitCode)
	wantDepCodeHash := common.HexToHash("0x1dd29c1e0dbc3ab670d229dbd3438003ec9015c1df9058beeb64ff301b60b98d")
	wantExitCodeHash := common.HexToHash("0x90a0b24eb190d6c50f00f6f751dc4c2778658abf3631aceb80586c43f8bd9f2f")
	mustCheck(depCodeHash == wantDepCodeHash, fmt.Sprintf("B1 BuilderDepositCode hash %x != %x", depCodeHash, wantDepCodeHash))
	mustCheck(exitCodeHash == wantExitCodeHash, fmt.Sprintf("B1 BuilderExitCode hash %x != %x", exitCodeHash, wantExitCodeHash))

	mustCheck(params.HoodiChainConfig.AmsterdamTime != nil && *params.HoodiChainConfig.AmsterdamTime == 1797361944,
		fmt.Sprintf("B1 Hoodi AmsterdamTime unexpected: %v", params.HoodiChainConfig.AmsterdamTime))
	fmt.Printf("  [PASS] B1: canonical addresses match (0x03=%s, 0x04=%s); code hashes match Nethermind Eip8282Constants (%s, %s); Hoodi amsterdamTime=%d\n",
		params.BuilderDepositAddress.Hex(), params.BuilderExitAddress.Hex(),
		depCodeHash.Hex()[:18]+"...", exitCodeHash.Hex()[:18]+"...", *params.HoodiChainConfig.AmsterdamTime)

	// B2: Fork gating (Osaka ignores missing 0x03/0x04; Amsterdam rejects empty code at either address).
	osakaCfg := makeChainConfig(nil)
	amstCfg := makeChainConfig(u64ptr(0))

	sdbOsaka := newFundedStateDB()
	deploySystemContracts(sdbOsaka, false, false)
	evmOsaka := vm.NewEVM(newBlockContext(10, 1000, 30_000_000), sdbOsaka, osakaCfg, vm.Config{})
	reqsOsaka, _, err := core.PostExecution(context.Background(), osakaCfg, big.NewInt(10), 1000, nil, nil, evmOsaka, 1)
	mustCheck(err == nil && len(reqsOsaka) == 0, fmt.Sprintf("B2 Osaka must succeed without builder contracts: err=%v len=%d", err, len(reqsOsaka)))

	sdbNoDep := newFundedStateDB()
	deploySystemContracts(sdbNoDep, false, true)
	evmNoDep := vm.NewEVM(newBlockContext(10, 1000, 30_000_000), sdbNoDep, amstCfg, vm.Config{})
	_, _, errNoDep := core.PostExecution(context.Background(), amstCfg, big.NewInt(10), 1000, nil, nil, evmNoDep, 1)
	mustCheck(errNoDep != nil && strings.Contains(errNoDep.Error(), "empty system contract"),
		fmt.Sprintf("B2 Amsterdam missing 0x03 must fail empty-code check, got: %v", errNoDep))

	sdbNoExit := newFundedStateDB()
	deploySystemContracts(sdbNoExit, true, false)
	evmNoExit := vm.NewEVM(newBlockContext(10, 1000, 30_000_000), sdbNoExit, amstCfg, vm.Config{})
	_, _, errNoExit := core.PostExecution(context.Background(), amstCfg, big.NewInt(10), 1000, nil, nil, evmNoExit, 1)
	mustCheck(errNoExit != nil && strings.Contains(errNoExit.Error(), "empty system contract"),
		fmt.Sprintf("B2 Amsterdam missing 0x04 must fail empty-code check, got: %v", errNoExit))

	fmt.Printf("  [PASS] B2: Osaka skips missing 0x03/0x04 (ok); Amsterdam rejects missing 0x03 (%v) and missing 0x04 (%v)\n",
		errNoDep, errNoExit)

	// B3: INHIBITOR clearing, full 5-type ordering 0x00..0x04, empty-output omission, CalcRequestsHash, BAL N+1.
	sdb := newFundedStateDB()
	deploySystemContracts(sdb, true, true)
	// Per EIP-8282 spec: BuilderExit constructor initializes slot 0 (stored_excess) to INHIBITOR (2^256 - 1).
	inhibitor := common.HexToHash("0xffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	sdb.SetState(params.BuilderExitAddress, common.Hash{}, inhibitor)
	sdb.Finalise(amstCfg.Rules(big.NewInt(10), true, 1000))

	evm := vm.NewEVM(newBlockContext(10, 1000, 60_000_000), sdb, amstCfg, vm.Config{})
	rules := amstCfg.Rules(big.NewInt(10), true, 1000)

	// Verify user call to BuilderExit reverts while INHIBITOR is set.
	exitInput := make([]byte, 48) // 48-byte pubkey
	for i := range exitInput {
		exitInput[i] = 0x55
	}
	sdb.Prepare(rules, callerAddr, coinbaseAddr, &params.BuilderExitAddress, vm.ActivePrecompiles(rules), nil)
	_, _, errInhib := evm.Call(callerAddr, params.BuilderExitAddress, exitInput, vm.NewGasBudget(1_000_000, 1_000_000), uint256.NewInt(1))
	mustCheck(errors.Is(errInhib, vm.ErrExecutionReverted), fmt.Sprintf("B3 inhibited exit must revert, got %v", errInhib))
	sdb.Finalise(rules)

	// Block 10 PostExecution with empty queues: omits all empty requests -> EmptyRequestsHash, clears INHIBITOR to 0.
	emptyReqs, balEmpty, err := core.PostExecution(context.Background(), amstCfg, big.NewInt(10), 1000, nil, nil, evm, 1)
	mustCheck(err == nil && len(emptyReqs) == 0, fmt.Sprintf("B3 empty PostExecution failed: err=%v len=%d", err, len(emptyReqs)))
	mustCheck(types.CalcRequestsHash(emptyReqs) == types.EmptyRequestsHash, "B3 empty requestsHash != EmptyRequestsHash")
	mustCheck(sdb.GetState(params.BuilderExitAddress, common.Hash{}) == (common.Hash{}), "B3 PostExecution must clear INHIBITOR slot 0 to 0")
	_, hasSysEmpty := balEmpty.Accounts[params.SystemAddress]
	mustCheck(!hasSysEmpty, "B3 SYSTEM_ADDRESS must be excluded from BAL")

	// Block 11: enqueue 1 withdrawal (0x01), 1 consolidation (0x02), 1 builder deposit (0x03), 1 builder exit (0x04),
	// plus 1 deposit log (0x00), then execute PostExecution at BAL index N+1 = 4 (simulating N = 3 user txs).
	evm11 := vm.NewEVM(newBlockContext(11, 1012, 60_000_000), sdb, amstCfg, vm.Config{})
	callUser := func(to common.Address, input []byte, valWei *uint256.Int) {
		sdb.Prepare(rules, callerAddr, coinbaseAddr, &to, vm.ActivePrecompiles(rules), nil)
		sdb.SetTxContext(common.Hash{1}, 0, 1)
		_, _, callErr := evm11.Call(callerAddr, to, input, vm.NewGasBudget(1_000_000, 1_000_000), valWei)
		mustCheck(callErr == nil, fmt.Sprintf("B3 enqueue call to %s failed: %v", to.Hex(), callErr))
		sdb.Finalise(rules)
	}

	// 0x01 withdrawal input: 48B pubkey + 8B amount = 56B, value >= 1 wei fee
	wdInput := make([]byte, 56)
	wdInput[0] = 0x11
	callUser(params.WithdrawalQueueAddress, wdInput, uint256.NewInt(1))

	// 0x02 consolidation input: 48B src pubkey + 48B dst pubkey = 96B, value >= 1 wei fee
	consInput := make([]byte, 96)
	consInput[0] = 0x22
	consInput[48] = 0x33
	callUser(params.ConsolidationQueueAddress, consInput, uint256.NewInt(1))

	// 0x03 builder deposit input: 184B (48B pubkey + 32B creds + 8B LE amount + 96B sig),
	// amount = 1 ETH in gwei (1_000_000_000 = 0x3b9aca00), value = 1 ETH + 1 wei fee.
	bDepInput := make([]byte, 184)
	bDepInput[0] = 0x44
	bDepInput[48] = 0x03
	// Note BuilderDepositCode reads uint64 amount at offset 0x38..0x57 masked by 0xffffffffffffffff (low 8 bytes of word at 0x38, i.e., bytes 80..87 big-endian? Wait: 0x38=56, 56+32=88! Bytes 80..87 = big-endian gwei!).
	// Let's verify offset: pubkey(0..48), creds(48..80), amount(80..88) -> calldataload(0x38=56) puts bytes 56..87 in word, low 64 bits are bytes 80..87 big-endian!
	binary.BigEndian.PutUint64(bDepInput[80:88], 1_000_000_000)
	bDepInput[88] = 0x66
	oneEthPlusFee := uint256.NewInt(1_000_000_000_000_000_001)
	callUser(params.BuilderDepositAddress, bDepInput, oneEthPlusFee)

	// 0x04 builder exit input: 48B pubkey, value >= 1 wei fee (now uninhibited!).
	callUser(params.BuilderExitAddress, exitInput, uint256.NewInt(1))

	const balPostIdx uint32 = 4 // N=3 txs => N+1=4
	reqs, balPost, err := core.PostExecution(context.Background(), amstCfg, big.NewInt(11), 1012, []*types.Log{buildDepositLog()}, nil, evm11, balPostIdx)
	mustCheck(err == nil, fmt.Sprintf("B3 PostExecution failed: %v", err))
	mustCheck(len(reqs) == 5, fmt.Sprintf("B3 expected 5 request types, got %d", len(reqs)))

	wantTypes := []byte{0x00, 0x01, 0x02, 0x03, 0x04}
	wantLens := []int{1 + 192, 1 + 76, 1 + 116, 1 + 184, 1 + 68}
	for i := range wantTypes {
		mustCheck(reqs[i][0] == wantTypes[i], fmt.Sprintf("B3 req[%d] type 0x%02x != 0x%02x", i, reqs[i][0], wantTypes[i]))
		mustCheck(len(reqs[i]) == wantLens[i], fmt.Sprintf("B3 req[%d] len %d != %d", i, len(reqs[i]), wantLens[i]))
	}
	// Verify BuilderDeposit output re-encodes amount as little-endian at bytes 1+80..1+88.
	gotAmtLE := binary.LittleEndian.Uint64(reqs[3][1+80 : 1+88])
	mustCheck(gotAmtLE == 1_000_000_000, fmt.Sprintf("B3 builder deposit LE amount %d != 1_000_000_000", gotAmtLE))

	reqHash := types.CalcRequestsHash(reqs)
	mustCheck(reqHash == manualRequestsHash(reqs), "B3 CalcRequestsHash mismatch")

	// Verify BAL contains BuilderDepositAddress and BuilderExitAddress with writes at N+1=4, and excludes SYSTEM_ADDRESS.
	encBAL := balPost.ToEncodingObj()
	mustCheck(encBAL.Validate(60_000_000, 3) == nil, fmt.Sprintf("B3 BAL Validate failed: %v", encBAL.Validate(60_000_000, 3)))
	foundDepBAL, foundExitBAL, foundSysBAL := false, false, false
	for _, acc := range *encBAL {
		if acc.Address == params.SystemAddress {
			foundSysBAL = true
		}
		if acc.Address == params.BuilderDepositAddress {
			for _, sc := range acc.StorageChanges {
				for _, ch := range sc.SlotChanges {
					mustCheck(ch.BlockAccessIndex == balPostIdx, fmt.Sprintf("B3 dep BAL idx %d != %d", ch.BlockAccessIndex, balPostIdx))
					foundDepBAL = true
				}
			}
		}
		if acc.Address == params.BuilderExitAddress {
			for _, sc := range acc.StorageChanges {
				for _, ch := range sc.SlotChanges {
					mustCheck(ch.BlockAccessIndex == balPostIdx, fmt.Sprintf("B3 exit BAL idx %d != %d", ch.BlockAccessIndex, balPostIdx))
					foundExitBAL = true
				}
			}
		}
	}
	mustCheck(!foundSysBAL && foundDepBAL && foundExitBAL,
		fmt.Sprintf("B3 BAL check failed: sys=%v dep=%v exit=%v", foundSysBAL, foundDepBAL, foundExitBAL))

	fmt.Printf("  [PASS] B3: INHIBITOR cleared; empty->EmptyRequestsHash; 5-type order [0x00..0x04] lens=[193,77,117,185,69] requestsHash=%s; BAL index N+1=%d (dep=true, exit=true, SYSTEM_ADDRESS=false)\n",
		reqHash.Hex()[:18]+"...", balPostIdx)
}

// ---------------------------------------------------------------------------
// Section 2: EIP-7997 removal check
// ---------------------------------------------------------------------------
func runEIP7997Checks() {
	fmt.Println("=== Section 2: EIP-7997 removal (no irregular state transition at Amsterdam) ===")
	amstCfg := makeChainConfig(u64ptr(1000))
	sdb := newTestStateDB()
	deploySystemContracts(sdb, true, true)
	sdb.Finalise(amstCfg.Rules(big.NewInt(1), true, 1000))

	evm := vm.NewEVM(newBlockContext(1, 1000, 30_000_000), sdb, amstCfg, vm.Config{})
	parent := &types.Header{Number: big.NewInt(0), Time: 988}
	beaconRoot := common.HexToHash("0x1234")
	preBAL := core.PreExecution(context.Background(), &beaconRoot, parent, amstCfg, evm, big.NewInt(1), 1000)

	factory := params.DeterministicFactoryAddress
	mustCheck(factory == common.HexToAddress("0x4e59b44847b379578588920cA78FbF26c0B4956C"), "N1 factory address constant mismatch")
	mustCheck(sdb.GetCodeSize(factory) == 0 && !sdb.Exist(factory), "N1 PreExecution must NOT deploy EIP-7997 factory")
	_, inBAL := preBAL.Accounts[factory]
	mustCheck(!inBAL, "N1 EIP-7997 factory must NOT appear in PreExecution BAL")
	_, beaconInBAL := preBAL.Accounts[params.BeaconRootsAddress]
	_, historyInBAL := preBAL.Accounts[params.HistoryStorageAddress]
	mustCheck(beaconInBAL && historyInBAL, "N1 PreExecution must still execute EIP-4788 and EIP-2935")

	fmt.Printf("  [PASS] N1: PreExecution at Amsterdam activation (t=1000) ran EIP-4788 & EIP-2935 only; %s codeSize=0 exist=false inBAL=false\n",
		factory.Hex())
}

// ---------------------------------------------------------------------------
// Section 3: EIP-7954 64 KiB / 128 KiB code and initcode limits at Amsterdam
// ---------------------------------------------------------------------------

// makeDeployRuntimeInitcode constructs initcode that returns `runtimeLen` bytes
// of runtime bytecode: byte 0..3 = `PUSH2 (runtimeLen-1); JUMP` (for runtimeLen <= 65536),
// middle bytes = 0xfe (INVALID), and last byte = 0x5b (JUMPDEST -> implicit STOP).
func makeDeployRuntimeInitcode(runtimeLen uint32) []byte {
	// Initcode writes:
	//   PUSH1 0x61; PUSH1 0; MSTORE8          (PUSH2)
	//   PUSH1 hi;   PUSH1 1; MSTORE8
	//   PUSH1 lo;   PUSH1 2; MSTORE8
	//   PUSH1 0x56; PUSH1 3; MSTORE8          (JUMP)
	//   PUSH1 0x5b; PUSH3 (runtimeLen-1); MSTORE8  (JUMPDEST at last byte)
	//   PUSH3 runtimeLen; PUSH1 0; RETURN
	target := runtimeLen - 1
	hi := byte((target >> 8) & 0xff)
	lo := byte(target & 0xff)
	return []byte{
		0x60, 0x61, 0x60, 0x00, 0x53,
		0x60, hi, 0x60, 0x01, 0x53,
		0x60, lo, 0x60, 0x02, 0x53,
		0x60, 0x56, 0x60, 0x03, 0x53,
		0x60, 0x5b, 0x62, byte(target >> 16), byte(target >> 8), byte(target), 0x53,
		0x62, byte(runtimeLen >> 16), byte(runtimeLen >> 8), byte(runtimeLen), 0x60, 0x00, 0xf3,
	}
}

// makeLargeInitcode builds initcode of exact size `initLen` (>= 8) that jumps
// over 0xfe (INVALID) padding to a JUMPDEST at `initLen-2` followed by STOP,
// proving >16-bit PC jumpdest analysis and JUMP execution at 131,072 bytes.
func makeLargeInitcode(initLen int) []byte {
	code := make([]byte, initLen)
	for i := range code {
		code[i] = 0xfe // INVALID: catches any 16-bit PC truncation!
	}
	dest := initLen - 2
	code[0] = 0x62 // PUSH3
	code[1] = byte(dest >> 16)
	code[2] = byte(dest >> 8)
	code[3] = byte(dest)
	code[4] = 0x56      // JUMP
	code[dest] = 0x5b   // JUMPDEST
	code[dest+1] = 0x00 // STOP
	return code
}

// runOpcodeCreate executes a factory contract invoking CREATE (isCreate2=false)
// or CREATE2 (isCreate2=true) with calldata copied into memory as initcode.
func runOpcodeCreate(cfg *params.ChainConfig, isCreate2 bool, initcode []byte) (common.Address, error) {
	sdb := newFundedStateDB()
	// Factory bytecode:
	//   CALLDATASIZE; PUSH1 0; PUSH1 0; CALLDATACOPY
	//   [PUSH1 0 (salt if CREATE2)]; CALLDATASIZE; PUSH1 0; PUSH1 0; CREATE[2]
	//   PUSH1 0; MSTORE; PUSH1 32; PUSH1 0; RETURN
	var factoryCode []byte
	if isCreate2 {
		factoryCode = []byte{
			0x36, 0x60, 0x00, 0x60, 0x00, 0x37,
			0x60, 0x00, 0x36, 0x60, 0x00, 0x60, 0x00, 0xf5,
			0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3,
		}
	} else {
		factoryCode = []byte{
			0x36, 0x60, 0x00, 0x60, 0x00, 0x37,
			0x36, 0x60, 0x00, 0x60, 0x00, 0xf0,
			0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3,
		}
	}
	sdb.CreateAccount(factoryAddr)
	sdb.SetCode(factoryAddr, factoryCode, tracing.CodeChangeUnspecified)
	rules := cfg.Rules(big.NewInt(100), true, 1_800_000_000)
	sdb.Prepare(rules, callerAddr, coinbaseAddr, &factoryAddr, vm.ActivePrecompiles(rules), nil)

	evm := vm.NewEVM(newBlockContext(100, 1_800_000_000, 300_000_000), sdb, cfg, vm.Config{})
	evm.SetTxContext(vm.TxContext{Origin: callerAddr, GasPrice: uint256.NewInt(1)})
	ret, _, err := evm.Call(callerAddr, factoryAddr, initcode, vm.NewGasBudget(16_000_000, 200_000_000), uint256.NewInt(0))
	if err != nil {
		return common.Address{}, err
	}
	if len(ret) != 32 {
		return common.Address{}, nil
	}
	addr := common.BytesToAddress(ret[12:32])
	// If runtime code was deployed (non-zero address & non-empty code), call it to verify JUMPDEST at pc=len-1.
	if addr != (common.Address{}) && sdb.GetCodeSize(addr) > 0 {
		_, _, callErr := evm.Call(callerAddr, addr, nil, vm.NewGasBudget(1_000_000, 0), uint256.NewInt(0))
		mustCheck(callErr == nil, fmt.Sprintf("deployed contract at %s (len=%d) failed execution: %v", addr.Hex(), sdb.GetCodeSize(addr), callErr))
	}
	return addr, nil
}

func runTxToNilCreate(cfg *params.ChainConfig, initcode []byte, txGas uint64) (*core.ExecutionResult, *state.StateDB, error) {
	sdb := newFundedStateDB()
	evm := vm.NewEVM(newBlockContext(100, 1_800_000_000, 300_000_000), sdb, cfg, vm.Config{})
	msg := &core.Message{
		From:      callerAddr,
		Nonce:     0,
		GasLimit:  txGas,
		GasPrice:  uint256.NewInt(1),
		GasFeeCap: uint256.NewInt(1),
		GasTipCap: uint256.NewInt(0),
		To:        nil,
		Value:     uint256.NewInt(0),
		Data:      initcode,
	}
	gp := core.NewGasPool(300_000_000)
	res, err := core.ApplyMessage(evm, msg, gp)
	return res, sdb, err
}

func runEIP7954Checks() {
	fmt.Println("=== Section 3: EIP-7954 64 KiB / 128 KiB code & initcode limits at Amsterdam ===")
	osakaCfg := makeChainConfig(nil)
	amstCfg := makeChainConfig(u64ptr(0))
	osakaRules := osakaCfg.Rules(big.NewInt(100), true, 1_800_000_000)
	amstRules := amstCfg.Rules(big.NewInt(100), true, 1_800_000_000)

	// C1: Helper boundary checks (Osaka vs Amsterdam)
	mustCheck(vm.CheckMaxCodeSize(&osakaRules, 24576) == nil, "C1 Osaka code 24576 must pass")
	mustCheck(errors.Is(vm.CheckMaxCodeSize(&osakaRules, 24577), vm.ErrMaxCodeSizeExceeded), "C1 Osaka code 24577 must fail")
	mustCheck(vm.CheckMaxInitCodeSize(&osakaRules, 49152) == nil, "C1 Osaka initcode 49152 must pass")
	mustCheck(errors.Is(vm.CheckMaxInitCodeSize(&osakaRules, 49153), vm.ErrMaxInitCodeSizeExceeded), "C1 Osaka initcode 49153 must fail")

	mustCheck(vm.CheckMaxCodeSize(&amstRules, 65536) == nil, "C1 Amsterdam code 65536 must pass")
	mustCheck(errors.Is(vm.CheckMaxCodeSize(&amstRules, 65537), vm.ErrMaxCodeSizeExceeded), "C1 Amsterdam code 65537 must fail")
	mustCheck(vm.CheckMaxInitCodeSize(&amstRules, 131072) == nil, "C1 Amsterdam initcode 131072 must pass")
	mustCheck(errors.Is(vm.CheckMaxInitCodeSize(&amstRules, 131073), vm.ErrMaxInitCodeSizeExceeded), "C1 Amsterdam initcode 131073 must fail")
	fmt.Println("  [PASS] C1: CheckMaxCodeSize / CheckMaxInitCodeSize exact boundaries: Osaka(24576/24577, 49152/49153), Amsterdam(65536/65537, 131072/131073)")

	// C2: Live runtime code deposit boundaries (65,536 ok + JUMPDEST@65535 vs 65,537 reject; 24,577 Osaka reject vs Amsterdam ok)
	init24577 := makeDeployRuntimeInitcode(24577)
	init65536 := makeDeployRuntimeInitcode(65536)
	init65537 := makeDeployRuntimeInitcode(65537)

	// Osaka rejects 24,577
	addrO, errO := runOpcodeCreate(osakaCfg, false, init24577)
	mustCheck(errO == nil && addrO == (common.Address{}), fmt.Sprintf("C2 Osaka CREATE 24577 must fail (addr=0), got addr=%s err=%v", addrO.Hex(), errO))

	// Amsterdam accepts 24,577 and 65,536 (and executes JUMP to pc=65535 JUMPDEST!), rejects 65,537 across CREATE, CREATE2, tx-to-nil.
	for _, isCreate2 := range []bool{false, true} {
		label := "CREATE"
		if isCreate2 {
			label = "CREATE2"
		}
		addr64k, err64k := runOpcodeCreate(amstCfg, isCreate2, init65536)
		mustCheck(err64k == nil && addr64k != (common.Address{}), fmt.Sprintf("C2 Amsterdam %s 65536 must succeed, got addr=%s err=%v", label, addr64k.Hex(), err64k))

		addrOver, errOver := runOpcodeCreate(amstCfg, isCreate2, init65537)
		mustCheck(errOver == nil && addrOver == (common.Address{}), fmt.Sprintf("C2 Amsterdam %s 65537 must return addr=0, got addr=%s err=%v", label, addrOver.Hex(), errOver))
	}

	// tx-to-nil ApplyMessage: 65,536 succeeds (needs ~100.3M state gas + exec gas => 120M txGas), 65,537 fails with ErrMaxCodeSizeExceeded.
	res64k, sdb64k, errTx64k := runTxToNilCreate(amstCfg, init65536, 120_000_000)
	mustCheck(errTx64k == nil && res64k.Err == nil, fmt.Sprintf("C2 Amsterdam tx-to-nil 65536 failed: err=%v resErr=%v", errTx64k, res64k.Err))
	deployedAddr := crypto.CreateAddress(callerAddr, 0)
	mustCheck(sdb64k.GetCodeSize(deployedAddr) == 65536, fmt.Sprintf("C2 deployed code size %d != 65536", sdb64k.GetCodeSize(deployedAddr)))

	resOver, _, errTxOver := runTxToNilCreate(amstCfg, init65537, 120_000_000)
	mustCheck(errTxOver == nil && errors.Is(resOver.Err, vm.ErrMaxCodeSizeExceeded),
		fmt.Sprintf("C2 Amsterdam tx-to-nil 65537 expected ErrMaxCodeSizeExceeded, got err=%v resErr=%v", errTxOver, resOver.Err))
	fmt.Printf("  [PASS] C2: runtime code limit 65,536 ok (CREATE, CREATE2, tx-to-nil gasUsed=%d, JUMPDEST@pc=65535 executed) vs 65,537 reject (%v); Osaka 24,577 reject\n",
		res64k.UsedGas, resOver.Err)

	// C3: Live initcode limit (131,072 ok with >16-bit JUMP to pc=131,070 vs 131,073 reject)
	init49153 := makeLargeInitcode(49153)
	init131072 := makeLargeInitcode(131072)
	init131073 := makeLargeInitcode(131073)

	// Osaka rejects 49,153 initcode on tx-to-nil and CREATE
	_, _, errOsakaInit := runTxToNilCreate(osakaCfg, init49153, 15_000_000)
	mustCheck(errors.Is(errOsakaInit, vm.ErrMaxInitCodeSizeExceeded), fmt.Sprintf("C3 Osaka tx-to-nil 49153 expected ErrMaxInitCodeSizeExceeded, got %v", errOsakaInit))

	// Amsterdam accepts 131,072 initcode (jumping across 0xfe padding to pc=131,070!) and rejects 131,073 on CREATE, CREATE2, tx-to-nil.
	for _, isCreate2 := range []bool{false, true} {
		label := "CREATE"
		if isCreate2 {
			label = "CREATE2"
		}
		addr128k, err128k := runOpcodeCreate(amstCfg, isCreate2, init131072)
		mustCheck(err128k == nil && addr128k != (common.Address{}), fmt.Sprintf("C3 Amsterdam %s 131072 must succeed, got addr=%s err=%v", label, addr128k.Hex(), err128k))

		_, errOver := runOpcodeCreate(amstCfg, isCreate2, init131073)
		mustCheck(errOver != nil && errors.Is(errOver, vm.ErrOutOfGas) && strings.Contains(errOver.Error(), "max initcode size exceeded: code size 131073 limit 131072"),
			fmt.Sprintf("C3 Amsterdam %s 131073 expected OOG(max initcode size exceeded), got %v", label, errOver))
	}

	resInit128k, _, errTxInit128k := runTxToNilCreate(amstCfg, init131072, 16_000_000)
	mustCheck(errTxInit128k == nil && resInit128k.Err == nil,
		fmt.Sprintf("C3 Amsterdam tx-to-nil 131072 failed: err=%v resErr=%v", errTxInit128k, resInit128k.Err))

	_, _, errTxInitOver := runTxToNilCreate(amstCfg, init131073, 16_000_000)
	mustCheck(errors.Is(errTxInitOver, vm.ErrMaxInitCodeSizeExceeded),
		fmt.Sprintf("C3 Amsterdam tx-to-nil 131073 expected ErrMaxInitCodeSizeExceeded, got %v", errTxInitOver))
	fmt.Printf("  [PASS] C3: initcode limit 131,072 ok (CREATE, CREATE2, tx-to-nil gasUsed=%d, >16-bit JUMP to pc=131070 succeeded) vs 131,073 reject (%v); Osaka 49,153 reject\n",
		resInit128k.UsedGas, errTxInitOver)

	// C4: BAL code_changes 64 KiB cap validation (geth core/types/bal/bal_encoding.go:320)
	cbalOk := bal.NewConstructionBlockAccessList()
	cbalOk.CodeChange(factoryAddr, 1, make([]byte, 65536))
	errBalOk := cbalOk.ToEncodingObj().Validate(30_000_000, 1)
	mustCheck(errBalOk == nil, fmt.Sprintf("C4 BAL 65536 code_change must pass Validate, got %v", errBalOk))

	cbalOver := bal.NewConstructionBlockAccessList()
	cbalOver.CodeChange(factoryAddr, 1, make([]byte, 65537))
	errBalOver := cbalOver.ToEncodingObj().Validate(30_000_000, 1)
	mustCheck(errBalOver != nil && strings.Contains(errBalOver.Error(), "oversized code"),
		fmt.Sprintf("C4 BAL 65537 code_change must fail Validate, got %v", errBalOver))
	fmt.Printf("  [PASS] C4: BAL BlockAccessList.Validate: 65,536-byte code_change=ok, 65,537-byte code_change=err(%v)\n", errBalOver)
}

func main() {
	runEIP8282Checks()
	runEIP7997Checks()
	runEIP7954Checks()
	fmt.Println("ALL PROBE CHECKS PASSED")
}
