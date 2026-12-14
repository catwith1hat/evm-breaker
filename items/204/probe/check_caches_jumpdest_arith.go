// items/204/probe/check_caches_jumpdest_arith.go — empirical probe for item #204
// (Precompile result caches, SIMD JUMPDEST / noPushBefore analysis, and custom
// EXP / u256_div fast paths).
//
// Exercises go-ethereum's live EVM and vm.PrecompileCache across all three audit
// surfaces and cross-checks Erigon's expOdd/expEven/log2Exact/noPushBefore and
// Nethermind's WordPower.Exp binomial-series formulas against geth's canonical
// EVM outputs and math/big:
//
//   P1  PrecompileCache cross-fork isolation (Prague vs Osaka EIP-7823 MODEXP)
//   P2  PrecompileCache MODEXP NormalizeInput suffix collapse & slice immutability
//   P3  PrecompileCache 25k-gas floor, OOG gas settlement on cache hit, error non-caching
//   P4  EVM.SetPrecompiles cache detachment & keyless 128-bit hash semantics note
//   J1  PUSH32-straddling JUMPDEST across 32-byte & 64-byte SIMD chunk boundaries
//       (both deployed contract and hashless CREATE initcode for noPushBefore)
//   J2  EIP-8024 DUPN/SWAPN/EXCHANGE + 0x5b (valid JUMPDEST on JUMP; invalid on fallthrough)
//   J3  EIP-8024 DUPN + 0x60 + 0x5b (0x60 acts as PUSH1 and masks 0x5b)
//   A1  EXP boundary vectors (0^0, 2^255, 2^256, (-1)^e, expOdd h>=4, WordPower
//       squares==0 & terms==0, expEven k*e>=256, 64-bit native loop boundary)
//   A2  DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD boundary vectors (div-by-0,
//       pow2 limbs 0..255, SDIV(-2^255,-1), Knuth Alg D u2==d1 && u1==d0)
//
// Run from vendor/go-ethereum:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/204/probe/check_caches_jumpdest_arith.go
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

var (
	callerAddr   = common.HexToAddress("0x000000000000000000000000000000000000cafe")
	contractAddr = common.HexToAddress("0x000000000000000000000000000000000000c0de")
	modExpAddr   = common.BytesToAddress([]byte{0x05})
	ecAddAddr    = common.BytesToAddress([]byte{0x06})
	ecPairAddr   = common.BytesToAddress([]byte{0x08})
	two256       = new(big.Int).Lsh(big.NewInt(1), 256)
	two255       = new(big.Int).Lsh(big.NewInt(1), 255)
)

func u64ptr(v uint64) *uint64 { return &v }

func makeChainConfig(osaka, amsterdam bool) *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	cfg.ShanghaiTime = u64ptr(0)
	cfg.CancunTime = u64ptr(0)
	cfg.PragueTime = u64ptr(0)
	if osaka {
		cfg.OsakaTime = u64ptr(0)
	} else {
		cfg.OsakaTime = nil
	}
	if amsterdam {
		cfg.AmsterdamTime = u64ptr(0)
	} else {
		cfg.AmsterdamTime = nil
	}
	return &cfg
}

func newEVM(cfg *params.ChainConfig, statedb *state.StateDB, cache *vm.PrecompileCache) *vm.EVM {
	blockCtx := vm.BlockContext{
		CanTransfer: func(db vm.StateDB, addr common.Address, amount *uint256.Int) bool {
			return db.GetBalance(addr).Cmp(amount) >= 0
		},
		Transfer: func(db vm.StateDB, sender, recipient common.Address, amount *uint256.Int, _ *params.Rules) {
			db.SubBalance(sender, amount, tracing.BalanceChangeTransfer)
			db.AddBalance(recipient, amount, tracing.BalanceChangeTransfer)
		},
		GetHash:          func(n uint64) common.Hash { return common.Hash{} },
		Coinbase:         common.HexToAddress("0x0000000000000000000000000000000000000001"),
		BlockNumber:      big.NewInt(100),
		Time:             1_800_000_000,
		Difficulty:       big.NewInt(0),
		GasLimit:         30_000_000,
		BaseFee:          big.NewInt(1),
		BlobBaseFee:      big.NewInt(1),
		Random:           &common.Hash{1},
		CostPerStateByte: params.CostPerStateByte,
	}
	evm := vm.NewEVM(blockCtx, statedb, cfg, vm.Config{})
	evm.SetTxContext(vm.TxContext{
		Origin:   callerAddr,
		GasPrice: uint256.NewInt(1),
	})
	if cache != nil {
		evm.SetPrecompileCache(cache)
	}
	return evm
}

func runCode(cfg *params.ChainConfig, code []byte, gasLimit uint64, cache *vm.PrecompileCache) ([]byte, uint64, common.Hash, error) {
	statedb, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	statedb.CreateAccount(callerAddr)
	statedb.SetBalance(callerAddr, uint256.NewInt(1<<60), tracing.BalanceChangeUnspecified)
	statedb.CreateAccount(contractAddr)
	statedb.SetCode(contractAddr, code, tracing.CodeChangeUnspecified)
	rules := cfg.Rules(big.NewInt(100), true, 1_800_000_000)
	statedb.Prepare(rules, callerAddr, common.HexToAddress("0x0000000000000000000000000000000000000001"), &contractAddr, vm.ActivePrecompiles(rules), nil)

	evm := newEVM(cfg, statedb, cache)
	ret, left, execErr := evm.Call(callerAddr, contractAddr, nil, vm.NewGasBudget(gasLimit, 0), uint256.NewInt(0))
	slot0 := statedb.GetState(contractAddr, common.Hash{})
	return ret, gasLimit - left.ExecutionGas, slot0, execErr
}

func runInitcode(cfg *params.ChainConfig, initcode []byte, gasLimit uint64) (common.Address, uint64, error) {
	statedb, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	statedb.CreateAccount(callerAddr)
	statedb.SetBalance(callerAddr, uint256.NewInt(1<<60), tracing.BalanceChangeUnspecified)
	rules := cfg.Rules(big.NewInt(100), true, 1_800_000_000)
	statedb.Prepare(rules, callerAddr, common.HexToAddress("0x0000000000000000000000000000000000000001"), nil, vm.ActivePrecompiles(rules), nil)

	evm := newEVM(cfg, statedb, nil)
	_, addr, left, execErr := evm.Create(callerAddr, initcode, vm.NewGasBudget(gasLimit, 0), uint256.NewInt(0))
	return addr, gasLimit - left.ExecutionGas, execErr
}

func buildModExpInput(baseLen, expLen, modLen uint64, base, exp, mod []byte) []byte {
	hdr := make([]byte, 96)
	binary.BigEndian.PutUint64(hdr[24:32], baseLen)
	binary.BigEndian.PutUint64(hdr[56:64], expLen)
	binary.BigEndian.PutUint64(hdr[88:96], modLen)
	out := append(hdr, base...)
	out = append(out, exp...)
	out = append(out, mod...)
	return out
}

func mustCheck(cond bool, msg string) {
	if !cond {
		fmt.Fprintf(os.Stderr, "FAIL: %s\n", msg)
		os.Exit(1)
	}
}

type sentinelPrecompile struct{}

func (sentinelPrecompile) RequiredGas(_ []byte) uint64        { return 100 }
func (sentinelPrecompile) Run(_ []byte) ([]byte, error)       { return []byte{0x42}, nil }
func (sentinelPrecompile) Name() string                       { return "SENTINEL" }

// ---------------------------------------------------------------------------
// Section 1: Precompile cache edge cases
// ---------------------------------------------------------------------------
func runPrecompileCacheChecks() {
	fmt.Println("=== Section 1: Precompile result cache checks (geth vm.PrecompileCache) ===")
	pragueCfg := makeChainConfig(false, false)
	osakaCfg := makeChainConfig(true, false)
	pragueRules := pragueCfg.Rules(big.NewInt(100), true, 1_800_000_000)
	osakaRules := osakaCfg.Rules(big.NewInt(100), true, 1_800_000_000)
	pragueSet := vm.ActivePrecompiledContracts(pragueRules)
	osakaSet := vm.ActivePrecompiledContracts(osakaRules)
	sharedCache := vm.NewPrecompileCache()

	// P1: Cross-fork isolation on shared PrecompileCache (Prague vs Osaka EIP-7823)
	// baseLen=0, modLen=0, expLen=1025: succeeds on Prague ([]), fails on Osaka (EIP-7823 > 1024).
	inZeroModOverCap := buildModExpInput(0, 1025, 0, nil, nil, nil)
	retP, _, errP := vm.RunPrecompiledContract(nil, pragueSet[modExpAddr], modExpAddr, inZeroModOverCap, vm.NewGasBudget(1_000_000, 0), nil, pragueRules, sharedCache)
	retO, _, errO := vm.RunPrecompiledContract(nil, osakaSet[modExpAddr], modExpAddr, inZeroModOverCap, vm.NewGasBudget(1_000_000, 0), nil, osakaRules, sharedCache)
	mustCheck(errP == nil && len(retP) == 0, fmt.Sprintf("P1 Prague expected empty success, got ret=%x err=%v", retP, errP))
	mustCheck(errO != nil, fmt.Sprintf("P1 Osaka expected EIP-7823 error, got ret=%x err=%v", retO, errO))

	// Also test baseLen=1025, expLen=32, modLen=1 (gas >= 25,000 on Prague -> ACTUALLY CACHED on Prague!)
	base1025 := make([]byte, 1025)
	base1025[1024] = 1
	exp32 := make([]byte, 32)
	exp32[0] = 0x80 // high bit set so EIP-2565 adjusted exp len pushes gas >> 25,000
	exp32[31] = 2
	inOver1024 := buildModExpInput(1025, 32, 1, base1025, exp32, []byte{7})
	pGas := pragueSet[modExpAddr].RequiredGas(inOver1024)
	retP2, _, errP2 := vm.RunPrecompiledContract(nil, pragueSet[modExpAddr], modExpAddr, inOver1024, vm.NewGasBudget(10_000_000, 0), nil, pragueRules, sharedCache)
	retO2, _, errO2 := vm.RunPrecompiledContract(nil, osakaSet[modExpAddr], modExpAddr, inOver1024, vm.NewGasBudget(10_000_000, 0), nil, osakaRules, sharedCache)
	mustCheck(pGas >= 25000 && errP2 == nil && bytes.Equal(retP2, []byte{1}), fmt.Sprintf("P1 Prague 1025B expected 0x01 (gas=%d), got %x err=%v", pGas, retP2, errP2))
	mustCheck(errO2 != nil, fmt.Sprintf("P1 Osaka 1025B must fail EIP-7823 despite Prague cache entry, got %x err=%v", retO2, errO2))
	fmt.Printf("  [PASS] P1: MODEXP cross-fork isolation: Prague(baseLen=1025,gas=%d)->0x%x, Osaka->err(%v); Prague(0,1025,0)->empty, Osaka->err(%v)\n",
		pGas, retP2, errO2, errO)

	// P2: NormalizeInput suffix collapse + slice immutability on high-gas MODEXP (>= 25,000 gas)
	base128 := make([]byte, 128)
	exp128 := make([]byte, 128)
	mod128 := make([]byte, 128)
	base128[127] = 5
	exp128[0] = 0x80 // high bit set so adjusted exp len is large => gas >= 25,000
	exp128[127] = 3
	mod128[0] = 0x01
	mod128[127] = 0x0d
	inCanon := buildModExpInput(128, 128, 128, base128, exp128, mod128)
	inPadded := append(append([]byte{}, inCanon...), bytes.Repeat([]byte{0xff}, 128)...)
	reqGas := osakaSet[modExpAddr].RequiredGas(inCanon)
	mustCheck(reqGas >= 25000, fmt.Sprintf("P2 expected gas >= 25000, got %d", reqGas))

	out1, rem1, err1 := vm.RunPrecompiledContract(nil, osakaSet[modExpAddr], modExpAddr, inCanon, vm.NewGasBudget(10_000_000, 0), nil, osakaRules, sharedCache)
	mustCheck(err1 == nil && len(out1) == 128, fmt.Sprintf("P2 first call failed: %v", err1))
	wantOut := bytes.Clone(out1)
	// Mutate caller's returned slice to verify cache does not alias it.
	for i := range out1 {
		out1[i] ^= 0xaa
	}
	out2, rem2, err2 := vm.RunPrecompiledContract(nil, osakaSet[modExpAddr], modExpAddr, inPadded, vm.NewGasBudget(10_000_000, 0), nil, osakaRules, sharedCache)
	mustCheck(err2 == nil && bytes.Equal(out2, wantOut) && rem1.ExecutionGas == rem2.ExecutionGas, "P2 padded hit or copy isolation mismatch")
	fmt.Printf("  [PASS] P2: MODEXP NormalizeInput suffix collapse & CopyBytes isolation (gas=%d, len=%d->%d, out[124:128]=%x)\n",
		reqGas, len(inCanon), len(inPadded), out2[124:128])

	// P3: OOG on cached entry + error non-caching (BN254_PAIRING gas=79,000 >= 25,000)
	pairValid := make([]byte, 192) // (0,0) + (0,0,0,0) -> valid identity pair -> returns 1
	pairGas := osakaSet[ecPairAddr].RequiredGas(pairValid)
	mustCheck(pairGas == 79000, fmt.Sprintf("P3 expected pair gas 79000, got %d", pairGas))
	pOut1, pRem1, pErr1 := vm.RunPrecompiledContract(nil, osakaSet[ecPairAddr], ecPairAddr, pairValid, vm.NewGasBudget(100_000, 0), nil, osakaRules, sharedCache)
	mustCheck(pErr1 == nil && len(pOut1) == 32 && pOut1[31] == 1 && pRem1.ExecutionGas == 21_000, "P3 valid pairing warm failed")
	// Re-run with insufficient gas (78,999 < 79,000) against warm cache
	pOutOOG, pRemOOG, pErrOOG := vm.RunPrecompiledContract(nil, osakaSet[ecPairAddr], ecPairAddr, pairValid, vm.NewGasBudget(78_999, 0), nil, osakaRules, sharedCache)
	mustCheck(errors.Is(pErrOOG, vm.ErrOutOfGas) && pOutOOG == nil && pRemOOG.ExecutionGas == 78_999, fmt.Sprintf("P3 OOG mismatch: out=%x rem=%d err=%v", pOutOOG, pRemOOG.ExecutionGas, pErrOOG))
	// Invalid BN254_PAIRING point (not on curve) -> error, never cached
	pairInvalid := make([]byte, 192)
	pairInvalid[31] = 1
	pairInvalid[63] = 1 // (1,1) not on y^2 = x^3 + 3
	_, _, pErrInv := vm.RunPrecompiledContract(nil, osakaSet[ecPairAddr], ecPairAddr, pairInvalid, vm.NewGasBudget(100_000, 0), nil, osakaRules, sharedCache)
	mustCheck(pErrInv != nil, "P3 invalid pairing must fail")
	// Cheap BN254_ADD (150 gas < 25,000 floor) still returns exact result with trailing garbage
	addIn := make([]byte, 160)
	addIn[31], addIn[63] = 1, 2 // G1 generator (1, 2) + infinity (0, 0) + 32B garbage
	addIn[159] = 0xfe
	addOut, _, addErr := vm.RunPrecompiledContract(nil, osakaSet[ecAddAddr], ecAddAddr, addIn, vm.NewGasBudget(10_000, 0), nil, osakaRules, sharedCache)
	mustCheck(addErr == nil && len(addOut) == 64 && addOut[31] == 1 && addOut[63] == 2, "P3 BN254_ADD failed")
	fmt.Printf("  [PASS] P3: BN254_PAIRING warm OOG (gas=78999<79000)->ErrOutOfGas; invalid point->err(%v); BN254_ADD(150g<25k floor)->(1,2)\n", pErrInv)

	// P4: EVM.SetPrecompiles detaches precompileCache (no stale hit after override)
	statedb, _ := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	statedb.Prepare(osakaRules, callerAddr, common.HexToAddress("0x0000000000000000000000000000000000000001"), nil, vm.ActivePrecompiles(osakaRules), nil)
	evm := newEVM(osakaCfg, statedb, sharedCache)
	customMap := vm.PrecompiledContracts{ecPairAddr: sentinelPrecompile{}}
	evm.SetPrecompiles(customMap) // clears evm.precompileCache = nil
	retAfter, _, errAfter := evm.StaticCall(callerAddr, ecPairAddr, pairValid, vm.NewGasBudget(100_000, 0))
	mustCheck(errAfter == nil && bytes.Equal(retAfter, []byte{0x42}), fmt.Sprintf("P4 StaticCall after SetPrecompiles expected 0x42, got %x err=%v", retAfter, errAfter))
	fmt.Printf("  [PASS] P4: EVM.SetPrecompiles detaches warm cache cleanly; StaticCall(0x08)->0x%x (not stale 0x01)\n", retAfter)
}

// ---------------------------------------------------------------------------
// Section 2: PUSH32-straddling JUMPDEST & EIP-8024 DUPN/SWAPN/EXCHANGE + 0x5b
// ---------------------------------------------------------------------------

// noPushBeforeModel mirrors vendor/erigon/execution/vm/contract.go:91-98.
func noPushBeforeModel(code []byte, pos uint64) bool {
	start := uint64(0)
	if pos > 32 {
		start = pos - 32
	}
	for _, b := range code[start:pos] {
		if b >= byte(vm.PUSH1) && b <= byte(vm.PUSH32) {
			return false
		}
	}
	return true
}

func runJumpdestChecks() {
	fmt.Println("=== Section 2: PUSH32-straddling JUMPDEST & EIP-8024 DUPN/SWAPN/EXCHANGE checks ===")
	amstCfg := makeChainConfig(true, true)
	osakaCfg := makeChainConfig(true, false)

	// J1: PUSH32 at offset 31, followed by 32 bytes of 0x5b (entire chunk 1 is push-free!),
	// followed by a real JUMPDEST at offset 64 that stores 0x11 into slot 0.
	// Layout:
	//   [0..2]   PUSH1 target, JUMP  (3 bytes)
	//   [3..30]  28x STOP (0x00)
	//   [31]     PUSH32 (0x7f)
	//   [32..63] 32x 0x5b (ALL masked by PUSH32 at 31; chunk 1 has NO PUSH bytes!)
	//   [64]     0x5b (VALID JUMPDEST)
	//   [65..69] PUSH1 0x11, PUSH1 0x00, SSTORE, STOP
	buildChunkBoundaryCode := func(target byte) []byte {
		c := make([]byte, 0, 72)
		c = append(c, byte(vm.PUSH1), target, byte(vm.JUMP))
		c = append(c, make([]byte, 28)...) // pads to offset 31
		c = append(c, byte(vm.PUSH32))     // offset 31
		c = append(c, bytes.Repeat([]byte{byte(vm.JUMPDEST)}, 32)...)
		c = append(c, byte(vm.JUMPDEST)) // offset 64
		c = append(c, byte(vm.PUSH1), 0x11, byte(vm.PUSH1), 0x00, byte(vm.SSTORE), byte(vm.STOP))
		return c
	}

	for _, badTarget := range []byte{32, 47, 63} {
		code := buildChunkBoundaryCode(badTarget)
		_, _, slot0, err := runCode(amstCfg, code, 200_000, nil)
		mustCheck(errors.Is(err, vm.ErrInvalidJump) && slot0 == (common.Hash{}),
			fmt.Sprintf("J1 badTarget=%d expected ErrInvalidJump, got err=%v slot0=%x", badTarget, err, slot0))
		// Verify Erigon's noPushBefore sees PUSH32 at offset 31 and returns false (forces full analysis)
		mustCheck(!noPushBeforeModel(code, uint64(badTarget)), fmt.Sprintf("J1 noPushBefore should be false at %d", badTarget))
	}
	codeValid64 := buildChunkBoundaryCode(64)
	_, _, slot0, err := runCode(amstCfg, codeValid64, 200_000, nil)
	mustCheck(err == nil && slot0[31] == 0x11, fmt.Sprintf("J1 target=64 expected slot0=0x11, got err=%v slot0=%x", err, slot0))
	// At pos=64, window is [32..64) which has NO PUSH bytes -> noPushBefore returns true (fast path!)
	mustCheck(noPushBeforeModel(codeValid64, 64), "J1 noPushBefore should be true at offset 64")

	// Also exercise as hashless CREATE initcode (the exact codepath where Erigon's noPushBefore activates)
	initValid := buildChunkBoundaryCode(64)
	_, _, initErrOK := runInitcode(amstCfg, initValid, 500_000)
	mustCheck(initErrOK == nil, fmt.Sprintf("J1 initcode target=64 failed: %v", initErrOK))
	initBad := buildChunkBoundaryCode(63)
	_, _, initErrBad := runInitcode(amstCfg, initBad, 500_000)
	mustCheck(errors.Is(initErrBad, vm.ErrInvalidJump), fmt.Sprintf("J1 initcode target=63 expected ErrInvalidJump, got %v", initErrBad))
	fmt.Printf("  [PASS] J1: PUSH32@31 straddling push-free chunk [32..63]: targets {32,47,63}->ErrInvalidJump, target 64->slot0=0x11 (deployed & CREATE initcode; noPushBefore matches)\n")

	// J2: EIP-8024 DUPN(0xe6)/SWAPN(0xe7)/EXCHANGE(0xe8) followed by 0x5b (JUMPDEST)
	// Per EIP-8024 §Specification, JUMPDEST analysis is unchanged: 0x5b at offset 4 MUST be valid.
	for _, tc := range []struct {
		name string
		op   byte
	}{
		{"DUPN", 0xe6},
		{"SWAPN", 0xe7},
		{"EXCHANGE", 0xe8},
	} {
		// [0] PUSH1 0x04, [2] JUMP, [3] op, [4] JUMPDEST, [5] PUSH1 0xaa, [7] PUSH1 0x00, [9] SSTORE, [10] STOP
		code := []byte{
			byte(vm.PUSH1), 0x04, byte(vm.JUMP),
			tc.op, byte(vm.JUMPDEST),
			byte(vm.PUSH1), 0xaa, byte(vm.PUSH1), 0x00, byte(vm.SSTORE), byte(vm.STOP),
		}
		_, _, slotAmst, errAmst := runCode(amstCfg, code, 200_000, nil)
		_, _, slotOsaka, errOsaka := runCode(osakaCfg, code, 200_000, nil)
		mustCheck(errAmst == nil && slotAmst[31] == 0xaa, fmt.Sprintf("J2 Amsterdam %s+0x5b jump failed: %v", tc.name, errAmst))
		mustCheck(errOsaka == nil && slotOsaka[31] == 0xaa, fmt.Sprintf("J2 Osaka %s+0x5b jump failed: %v", tc.name, errOsaka))
		// Verify noPushBeforeModel also accepts offset 4 (only PUSH1 at offset 0 -> returns false -> falls back to full bitmap -> true;
		// add 32 NOPs before op+0x5b so noPushBefore takes the fast path!)
		longCode := append([]byte{byte(vm.PUSH1), 36, byte(vm.JUMP)}, make([]byte, 32)...)
		longCode = append(longCode, tc.op, byte(vm.JUMPDEST), byte(vm.PUSH1), 0xab, byte(vm.PUSH1), 0x00, byte(vm.SSTORE), byte(vm.STOP))
		mustCheck(noPushBeforeModel(longCode, 36) && longCode[36] == byte(vm.JUMPDEST), "J2 long noPushBefore fast path")
		_, _, slotLong, errLong := runCode(amstCfg, longCode, 200_000, nil)
		mustCheck(errLong == nil && slotLong[31] == 0xab, fmt.Sprintf("J2 long %s+0x5b failed: %v", tc.name, errLong))

		// Fallthrough into `op 0x5b` MUST halt with InvalidOpCode on Amsterdam (0x5b = 91 in reserved range)
		fallthroughCode := []byte{byte(vm.PUSH1), 0x01, tc.op, byte(vm.JUMPDEST), byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x00, byte(vm.SSTORE), byte(vm.STOP)}
		_, _, slotFT, errFT := runCode(amstCfg, fallthroughCode, 200_000, nil)
		mustCheck(errFT != nil && slotFT == (common.Hash{}), fmt.Sprintf("J2 fallthrough %s 0x5b must halt, got err=%v", tc.name, errFT))
	}
	fmt.Printf("  [PASS] J2: EIP-8024 {DUPN,SWAPN,EXCHANGE}+0x5b: JUMP to 0x5b succeeds (Amsterdam & Osaka & noPushBefore fast path); fallthrough halts InvalidOpCode\n")

	// J3: EIP-8024 `DUPN 0x60 0x5b` — 0x60 MUST still act as PUSH1 and mask 0x5b!
	// [0] PUSH1 0x05, [2] JUMP, [3] DUPN (0xe6), [4] PUSH1 (0x60), [5] 0x5b, ...
	codeDupnPush := []byte{
		byte(vm.PUSH1), 0x05, byte(vm.JUMP),
		0xe6, byte(vm.PUSH1), byte(vm.JUMPDEST),
		byte(vm.PUSH1), 0xbb, byte(vm.PUSH1), 0x00, byte(vm.SSTORE), byte(vm.STOP),
	}
	_, _, slotJ3, errJ3 := runCode(amstCfg, codeDupnPush, 200_000, nil)
	mustCheck(errors.Is(errJ3, vm.ErrInvalidJump) && slotJ3 == (common.Hash{}),
		fmt.Sprintf("J3 DUPN+PUSH1+0x5b expected ErrInvalidJump, got err=%v slot=%x", errJ3, slotJ3))
	mustCheck(!noPushBeforeModel(codeDupnPush, 5), "J3 noPushBefore must see 0x60 at offset 4")
	fmt.Printf("  [PASS] J3: EIP-8024 DUPN+PUSH1+0x5b -> ErrInvalidJump (0x60 masks 0x5b; noPushBefore=false)\n")
}

// ---------------------------------------------------------------------------
// Section 3: EXP / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD boundary checks
// ---------------------------------------------------------------------------

// erigonExpOdd mirrors vendor/erigon/execution/vm/instructions.go:215-237.
func erigonExpOdd(b, e *uint256.Int) *uint256.Int {
	res, p := uint256.Int{1}, *b
	for i := range 62 {
		if e[0]>>i&1 != 0 {
			res.Mul(&res, &p)
		}
		p.Mul(&p, &p)
	}
	var h, u, h1, h2, c2, poly, z uint256.Int
	h.Rsh(e, 62)
	u.SubUint64(&p, 1)
	h1.SubUint64(&h, 1)
	h2.SubUint64(&h, 2)
	c2.Mul(&h, &h1)
	poly.Mul(&c2, &h2)
	c3 := poly.Rsh(&poly, 1)[0] * 0xaaaaaaaaaaaaaaab
	c2.Rsh(&c2, 1)
	poly = uint256.Int{c3}
	poly.Mul(&poly, &u).Add(&poly, &c2)
	poly.Mul(&poly, &u).Add(&poly, &h)
	poly.Mul(&poly, &u).AddUint64(&poly, 1)
	z.Mul(&res, &poly)
	return &z
}

// erigonLog2Exact mirrors vendor/erigon/execution/vm/instructions.go:92-102.
func erigonLog2Exact(y *uint256.Int) (uint, bool) {
	switch {
	case y[3] != 0:
		return 192 + uint(bits.TrailingZeros64(y[3])), y[0]|y[1]|y[2]|y[3]&(y[3]-1) == 0
	case y[2] != 0:
		return 128 + uint(bits.TrailingZeros64(y[2])), y[0]|y[1]|y[2]&(y[2]-1) == 0
	case y[1] != 0:
		return 64 + uint(bits.TrailingZeros64(y[1])), y[0]|y[1]&(y[1]-1) == 0
	}
	return uint(bits.TrailingZeros64(y[0])), y[0] != 0 && y[0]&(y[0]-1) == 0
}

// nmSeriesFactors mirrors vendor/nethermind/src/Nethermind/Nethermind.Evm/WordPower.zkevm.cs:236-245.
var nmSeriesFactors = [7]uint256.Int{
	{0x0000000100000000, 0x0000000000000000, 0x0000000000000000, 0x0000000000000000},
	{0x8000000000000000, 0x0000000000000000, 0x0000000000000000, 0x0000000000000000},
	{0x0000000000000000, 0x5555555580000000, 0x5555555555555555, 0x5555555555555555},
	{0x0000000000000000, 0x6000000000000000, 0x5555555555555555, 0x5555555555555555},
	{0x0000000000000000, 0x0000000000000000, 0xDDDDDDDDE0000000, 0xDDDDDDDDDDDDDDDD},
	{0x0000000000000000, 0x0000000000000000, 0x5000000000000000, 0xA4FA4FA4FA4FA4FA},
	{0x0000000000000000, 0x0000000000000000, 0x0000000000000000, 0xFF2FF2FF30000000},
}

// nmWordPowerExp mirrors vendor/nethermind/src/Nethermind/Nethermind.Evm/WordPower.zkevm.cs:44-215.
func nmWordPowerExp(b, e *uint256.Int) *uint256.Int {
	if b[0]&b[1]&b[2]&b[3] == math.MaxUint64 {
		if e[0]&1 != 0 {
			return new(uint256.Int).SetAllOne()
		}
		return uint256.NewInt(1)
	}
	if b[0]&1 == 0 {
		return new(uint256.Int).Exp(b, e)
	}
	sq := *b
	val := uint256.Int{1}
	hasVal := false
	squares := uint(0)
	for uint32(sq[0]) != 1 {
		if (e[0]>>squares)&1 != 0 {
			if hasVal {
				val.Mul(&val, &sq)
			} else {
				val = sq
				hasVal = true
			}
		}
		sq.Mul(&sq, &sq)
		squares++
	}
	var count, x uint256.Int
	count.Rsh(e, squares)
	x.Rsh(&sq, 32)
	low := 32
	switch {
	case x[0] != 0:
		low += bits.TrailingZeros64(x[0])
	case x[1] != 0:
		low += 64 + bits.TrailingZeros64(x[1])
	case x[2] != 0:
		low += 128 + bits.TrailingZeros64(x[2])
	case x[3] != 0:
		low += 192 + bits.TrailingZeros64(x[3])
	default:
		low += 224
	}
	terms := 255 / low
	sum := uint256.Int{1}
	prod := count
	for k := 0; k < terms; k++ {
		prod.Mul(&prod, &x)
		var term uint256.Int
		term.Mul(&prod, &nmSeriesFactors[k])
		sum.Add(&sum, &term)
		if k == terms-1 {
			break
		}
		count.SubUint64(&count, 1)
		prod.Mul(&prod, &count)
	}
	if hasVal {
		var out uint256.Int
		out.Mul(&val, &sum)
		return &out
	}
	return &sum
}

func runBinaryOpEVM(cfg *params.ChainConfig, op vm.OpCode, a, b *uint256.Int) *uint256.Int {
	// Stack order for binary op(a, b): push b, push a, op, PUSH1 0, MSTORE, PUSH1 32, PUSH1 0, RETURN
	aBytes := a.Bytes32()
	bBytes := b.Bytes32()
	code := make([]byte, 0, 76)
	code = append(code, byte(vm.PUSH32))
	code = append(code, bBytes[:]...)
	code = append(code, byte(vm.PUSH32))
	code = append(code, aBytes[:]...)
	code = append(code, byte(op), byte(vm.PUSH1), 0x00, byte(vm.MSTORE), byte(vm.PUSH1), 0x20, byte(vm.PUSH1), 0x00, byte(vm.RETURN))
	ret, _, _, err := runCode(cfg, code, 1_000_000, nil)
	mustCheck(err == nil && len(ret) == 32, fmt.Sprintf("opcode %v failed: err=%v len=%d", op, err, len(ret)))
	return new(uint256.Int).SetBytes(ret)
}

func runTernaryOpEVM(cfg *params.ChainConfig, op vm.OpCode, a, b, m *uint256.Int) *uint256.Int {
	// Stack order for op(a, b, m): push m, push b, push a, op, MSTORE, RETURN
	aB, bB, mB := a.Bytes32(), b.Bytes32(), m.Bytes32()
	code := make([]byte, 0, 110)
	code = append(code, byte(vm.PUSH32))
	code = append(code, mB[:]...)
	code = append(code, byte(vm.PUSH32))
	code = append(code, bB[:]...)
	code = append(code, byte(vm.PUSH32))
	code = append(code, aB[:]...)
	code = append(code, byte(op), byte(vm.PUSH1), 0x00, byte(vm.MSTORE), byte(vm.PUSH1), 0x20, byte(vm.PUSH1), 0x00, byte(vm.RETURN))
	ret, _, _, err := runCode(cfg, code, 1_000_000, nil)
	mustCheck(err == nil && len(ret) == 32, fmt.Sprintf("opcode %v failed: err=%v len=%d", op, err, len(ret)))
	return new(uint256.Int).SetBytes(ret)
}

func mustU256Hex(s string) *uint256.Int {
	if len(s)%2 == 1 {
		s = "0" + s
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return new(uint256.Int).SetBytes(b)
}

func runArithChecks() {
	fmt.Println("=== Section 3: EXP / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD boundary checks ===")
	amstCfg := makeChainConfig(true, true)

	uMax := new(uint256.Int).SetAllOne()
	uMinS := new(uint256.Int).Lsh(uint256.NewInt(1), 255) // -2^255 in two's complement

	// A1: EXP boundary vectors
	expVectors := []struct {
		name string
		b, e *uint256.Int
	}{
		{"0^0", uint256.NewInt(0), uint256.NewInt(0)},
		{"0^1", uint256.NewInt(0), uint256.NewInt(1)},
		{"1^MAX", uint256.NewInt(1), uMax},
		{"2^255", uint256.NewInt(2), uint256.NewInt(255)},
		{"2^256", uint256.NewInt(2), uint256.NewInt(256)},
		{"(-1)^(MAX-1)", uMax, new(uint256.Int).SubUint64(uMax, 1)},
		{"(-1)^MAX", uMax, uMax},
		{"3^32 (native u64 boundary BitLen*e=64)", uint256.NewInt(3), uint256.NewInt(32)},
		{"3^(2^64) (erigon expOdd h=4 boundary)", uint256.NewInt(3), new(uint256.Int).Lsh(uint256.NewInt(1), 64)},
		{"3^MAX (erigon expOdd full-width)", uint256.NewInt(3), uMax},
		{"(2^32+1)^MAX (WordPower squares=0)", new(uint256.Int).AddUint64(new(uint256.Int).Lsh(uint256.NewInt(1), 32), 1), uMax},
		{"(2^255-1)^(2^255+3) (WordPower p=1, terms=0)", new(uint256.Int).SubUint64(uMinS, 1), new(uint256.Int).AddUint64(uMinS, 3)},
		{"(2^255+1)^MAX (WordPower low=255, terms=1)", new(uint256.Int).AddUint64(uMinS, 1), uMax},
		{"6^255 (expEven k=1, k*e=255)", uint256.NewInt(6), uint256.NewInt(255)},
		{"6^256 (expEven k*e>=256 -> 0)", uint256.NewInt(6), uint256.NewInt(256)},
		{"(2^64)^3 (expEven power-of-2 shift)", new(uint256.Int).Lsh(uint256.NewInt(1), 64), uint256.NewInt(3)},
		{"(2^64)^4 (expEven overflow -> 0)", new(uint256.Int).Lsh(uint256.NewInt(1), 64), uint256.NewInt(4)},
	}
	for _, tc := range expVectors {
		gotEVM := runBinaryOpEVM(amstCfg, vm.EXP, tc.b, tc.e)
		refBig := new(big.Int).Exp(tc.b.ToBig(), tc.e.ToBig(), two256)
		refU256, _ := uint256.FromBig(refBig)
		mustCheck(gotEVM.Eq(refU256), fmt.Sprintf("A1 EXP %s mismatch: evm=%s ref=%s", tc.name, gotEVM.Hex(), refU256.Hex()))
		if tc.b[0]&1 == 1 && !tc.e.IsUint64() {
			gotErigon := erigonExpOdd(tc.b, tc.e)
			mustCheck(gotErigon.Eq(refU256), fmt.Sprintf("A1 erigonExpOdd %s mismatch", tc.name))
		}
		if tc.b.GtUint64(1) && !tc.e.IsZero() {
			gotNM := nmWordPowerExp(tc.b, tc.e)
			mustCheck(gotNM.Eq(refU256), fmt.Sprintf("A1 nmWordPowerExp %s mismatch", tc.name))
		}
	}
	fmt.Printf("  [PASS] A1: %d EXP boundary vectors verified across live geth EVM, math/big, erigon expOdd, and nethermind WordPower.Exp\n", len(expVectors))

	// A2: DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD boundary vectors
	// Power-of-two divisors across all 4 limbs (Erigon log2Exact + Besu UInt256.div fast path)
	for _, k := range []uint{0, 1, 63, 64, 127, 128, 191, 192, 255} {
		d := new(uint256.Int).Lsh(uint256.NewInt(1), k)
		n, ok := erigonLog2Exact(d)
		mustCheck(ok && n == k, fmt.Sprintf("A2 log2Exact(2^%d) got (%d,%v)", k, n, ok))
		got := runBinaryOpEVM(amstCfg, vm.DIV, uMax, d)
		want := new(uint256.Int).Rsh(uMax, k)
		mustCheck(got.Eq(want), fmt.Sprintf("A2 DIV(MAX, 2^%d) mismatch", k))
	}
	_, okZero := erigonLog2Exact(uint256.NewInt(0))
	mustCheck(!okZero, "A2 log2Exact(0) must be false")
	mustCheck(runBinaryOpEVM(amstCfg, vm.DIV, uMax, uint256.NewInt(0)).IsZero(), "A2 DIV(MAX, 0) != 0")

	// SDIV & SMOD signed-min / -1 special case and sign combinations
	mustCheck(runBinaryOpEVM(amstCfg, vm.SDIV, uMinS, uMax).Eq(uMinS), "A2 SDIV(-2^255, -1) != -2^255")
	mustCheck(runBinaryOpEVM(amstCfg, vm.SDIV, uMinS, uint256.NewInt(0)).IsZero(), "A2 SDIV(-2^255, 0) != 0")
	mustCheck(runBinaryOpEVM(amstCfg, vm.SMOD, uMinS, uMax).IsZero(), "A2 SMOD(-2^255, -1) != 0")
	neg7 := new(uint256.Int).Neg(uint256.NewInt(7))
	neg2 := new(uint256.Int).Neg(uint256.NewInt(2))
	neg3 := new(uint256.Int).Neg(uint256.NewInt(3))
	neg1 := new(uint256.Int).Neg(uint256.NewInt(1))
	mustCheck(runBinaryOpEVM(amstCfg, vm.SDIV, neg7, uint256.NewInt(2)).Eq(neg3), "A2 SDIV(-7, 2) != -3")
	mustCheck(runBinaryOpEVM(amstCfg, vm.SDIV, uint256.NewInt(7), neg2).Eq(neg3), "A2 SDIV(7, -2) != -3")
	mustCheck(runBinaryOpEVM(amstCfg, vm.SMOD, neg7, uint256.NewInt(3)).Eq(neg1), "A2 SMOD(-7, 3) != -1")

	// Knuth Alg D u2==d1 && u1==d0 vectors (Ethrex u256_div::udivrem shortcut)
	knuthPairs := [][2]*uint256.Int{
		{
			mustU256Hex("8000000000001234ffffffffffffffff00000000000000000000000000000000"),
			mustU256Hex("00000000000000008000000000001234ffffffffffffffffffffffffffffffff"),
		},
		{
			mustU256Hex("ffffffffffffffffffffffffffffffff00000000000000000000000000000000"),
			mustU256Hex("0000000000000000ffffffffffffffffffffffffffffffffffffffffffffffff"),
		},
		{
			mustU256Hex("7effffff80000000000000000000000000020000440000000000000000000001"),
			mustU256Hex("00000000000000007effffff800000007effffff800000008000ff0000010000"),
		},
	}
	for i, kp := range knuthPairs {
		qGot := runBinaryOpEVM(amstCfg, vm.DIV, kp[0], kp[1])
		rGot := runBinaryOpEVM(amstCfg, vm.MOD, kp[0], kp[1])
		qRef, rRef := new(big.Int).QuoRem(kp[0].ToBig(), kp[1].ToBig(), new(big.Int))
		qRefU, _ := uint256.FromBig(qRef)
		rRefU, _ := uint256.FromBig(rRef)
		mustCheck(qGot.Eq(qRefU) && rGot.Eq(rRefU), fmt.Sprintf("A2 Knuth pair %d mismatch", i))
	}

	// ADDMOD / MULMOD 257-bit & 512-bit overflow boundaries
	mustCheck(runTernaryOpEVM(amstCfg, vm.ADDMOD, uMax, uMax, uMax).IsZero(), "A2 ADDMOD(MAX,MAX,MAX) != 0")
	mustCheck(runTernaryOpEVM(amstCfg, vm.ADDMOD, new(uint256.Int).SubUint64(uMax, 1), new(uint256.Int).SubUint64(uMax, 1), uMax).Eq(new(uint256.Int).SubUint64(uMax, 2)), "A2 ADDMOD(MAX-1,MAX-1,MAX)")
	mustCheck(runTernaryOpEVM(amstCfg, vm.MULMOD, uMax, uMax, new(uint256.Int).SubUint64(uMax, 1)).Eq(uint256.NewInt(1)), "A2 MULMOD(MAX,MAX,MAX-1) != 1")
	mustCheck(runTernaryOpEVM(amstCfg, vm.MULMOD, uMax, uMax, mustU256Hex("80000000001000008000020000200001")).Eq(
		func() *uint256.Int {
			p := new(big.Int).Mul(uMax.ToBig(), uMax.ToBig())
			m := mustU256Hex("80000000001000008000020000200001").ToBig()
			r, _ := uint256.FromBig(new(big.Int).Mod(p, m))
			return r
		}(),
	), "A2 MULMOD 512-bit Knuth vector mismatch")

	fmt.Printf("  [PASS] A2: pow2 DIV limbs (9 shifts), SDIV(-2^255,-1)=-2^255, SMOD, Knuth u2==d1&&u1==d0 pairs (3), and 257b/512b ADDMOD/MULMOD all match math/big\n")
}

func main() {
	runPrecompileCacheChecks()
	runJumpdestChecks()
	runArithChecks()
	fmt.Println("ALL CHECKS PASSED")
}
