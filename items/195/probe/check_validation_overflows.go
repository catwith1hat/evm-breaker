// check_validation_overflows.go — empirical verification probe for item #195
// against vendor/go-ethereum across all eight header/tx validation numeric
// boundary surfaces:
//
//   [A] Surface 1: EIP-4844 2^256 upfront balance overflow check (core.ApplyMessage)
//   [B] Surface 2: EIP-1559 near-2^256 base fee (CalcBaseFee, VerifyEIP1559Header,
//       raw-RLP 33-byte BaseFee acceptance vs dead-code Header.SanityCheck)
//   [C] Surface 3: EIP-7918 huge parent.BaseFee (2^63, 2^243) & huge excessBlobGas
//       (fakeExponential bit-255, >= 2^256, live BLOBBASEFEE opcode truncation)
//   [D] Surface 4: EIP-7702 authorization signature r in [n, p) recovery rejection
//   [E] Surface 5: Signed 64-bit boundaries (tx.gasLimit = 2^63, timestamp = 2^63)
//   [F] Surface 6: Header blobGasUsed % 131072 != 0 & > maxBlobGasPerBlock
//   [G] Surface 7: Legacy EIP-155 v > 64 bits (chain_id = 2^64 - 1), 33-byte v
//       rejection, and top-level CREATE at sender nonce == 2^64 - 2
//   [H] Surface 8: BPO3+ blob schedule at/after amsterdamTime (consensus
//       eip4844.MaxBlobsPerBlock vs ChainConfig.LatestFork/BlobConfig bug)
//
// Run from the go-ethereum vendor tree:
//   cd vendor/go-ethereum && go run ../../items/195/probe/check_validation_overflows.go
package main

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/consensus/misc/eip1559"
	"github.com/ethereum/go-ethereum/consensus/misc/eip4844"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/params/forks"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/holiman/uint256"
)

var (
	checks   int
	failures int

	secp256k1N = crypto.S256().Params().N
	secp256k1P = crypto.S256().Params().P
	two256     = new(big.Int).Lsh(big.NewInt(1), 256)
	maxU256Big = new(big.Int).Sub(two256, big.NewInt(1))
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

func u64Ptr(v uint64) *uint64 { return &v }

func mkOsakaConfig() *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	zero := uint64(0)
	cfg.CancunTime = &zero
	cfg.PragueTime = &zero
	cfg.OsakaTime = &zero
	cfg.BPO1Time = nil
	cfg.BPO2Time = nil
	cfg.BPO3Time = nil
	cfg.BPO4Time = nil
	cfg.BPO5Time = nil
	cfg.AmsterdamTime = nil
	cfg.BogotaTime = nil
	cfg.BlobScheduleConfig = &params.BlobScheduleConfig{
		Cancun: params.DefaultCancunBlobConfig,
		Prague: params.DefaultPragueBlobConfig,
	}
	return &cfg
}

func mkPragueConfig() *params.ChainConfig {
	cfg := mkOsakaConfig()
	cfg.OsakaTime = nil
	return cfg
}

func mkState(alloc map[common.Address]struct {
	balance *uint256.Int
	nonce   uint64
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
		if acc.nonce != 0 {
			sdb.SetNonce(addr, acc.nonce, tracing.NonceChangeUnspecified)
		}
		if len(acc.code) > 0 {
			sdb.SetCode(addr, acc.code, tracing.CodeChangeUnspecified)
		}
	}
	sdb.Finalise(params.Rules{IsEIP158: true})
	return sdb
}

func runSurface1() {
	fmt.Println("\n[A] Surface 1: EIP-4844 2^256 upfront balance overflow check (geth ApplyMessage)")
	cfg := mkOsakaConfig()
	sender := common.HexToAddress("0x1111111111111111111111111111111111111111")
	target := common.HexToAddress("0x2222222222222222222222222222222222222222")
	coinbase := common.HexToAddress("0x3333333333333333333333333333333333333333")
	maxU256 := uint256.MustFromBig(maxU256Big)
	blobHash := common.Hash{0x01, 0xaa}

	runBlobTx := func(gasLimit uint64, gasFeeCap, blobFeeCap, value *uint256.Int) error {
		sdb := mkState(map[common.Address]struct {
			balance *uint256.Int
			nonce   uint64
			code    []byte
		}{
			sender: {balance: new(uint256.Int).Set(maxU256)},
			target: {code: []byte{0x00}},
		})
		bctx := vm.BlockContext{
			CanTransfer: core.CanTransfer,
			Transfer:    core.Transfer,
			GetHash:     func(uint64) common.Hash { return common.Hash{} },
			Coinbase:    coinbase,
			BlockNumber: big.NewInt(1),
			Time:        100,
			Difficulty:  big.NewInt(0),
			Random:      &common.Hash{0x01},
			GasLimit:    30_000_000,
			BaseFee:     big.NewInt(1),
			BlobBaseFee: big.NewInt(1),
		}
		evm := vm.NewEVM(bctx, sdb, cfg, vm.Config{})
		msg := &core.Message{
			From:          sender,
			To:            &target,
			Nonce:         0,
			Value:         value,
			GasLimit:      gasLimit,
			GasPrice:      uint256.NewInt(1),
			GasFeeCap:     gasFeeCap,
			GasTipCap:     uint256.NewInt(0),
			BlobGasFeeCap: blobFeeCap,
			BlobHashes:    []common.Hash{blobHash},
		}
		evm.SetTxContext(core.NewEVMTxContext(msg))
		gp := core.NewGasPool(30_000_000)
		_, err := core.ApplyMessage(evm, msg, gp)
		return err
	}

	// Exact 2^256 - 1 total upfront cost: gas(21000*1) + blob(131072*1) + value = 2^256 - 1
	exactVal := new(uint256.Int).Sub(maxU256, uint256.NewInt(21_000+131_072))
	err1a := runBlobTx(21_000, uint256.NewInt(1), uint256.NewInt(1), exactVal)
	check("EIP-4844 upfront cost == 2^256-1 accepted", err1a == nil, fmt.Sprintf("err=%v", err1a))

	// Exact evm2/reth saturating_add trigger: total upfront = 2^256 (1 wei over U256::MAX)
	over1Val := new(uint256.Int).Sub(maxU256, uint256.NewInt(21_000+131_072-1))
	err1b := runBlobTx(21_000, uint256.NewInt(1), uint256.NewInt(1), over1Val)
	check("EIP-4844 upfront cost == 2^256 rejected (ErrInsufficientFunds)",
		errors.Is(err1b, core.ErrInsufficientFunds), fmt.Sprintf("err=%v", err1b))

	// Blob gas * BlobGasFeeCap intermediate overflow: 131072 * 2^239 == 2^256
	two239 := new(uint256.Int).Lsh(uint256.NewInt(1), 239)
	err1c := runBlobTx(21_000, uint256.NewInt(1), two239, uint256.NewInt(0))
	check("EIP-4844 blobGas*blobFeeCap == 2^256 rejected (ErrInsufficientFunds)",
		errors.Is(err1c, core.ErrInsufficientFunds), fmt.Sprintf("err=%v", err1c))
}

func runSurface2() {
	fmt.Println("\n[B] Surface 2: EIP-1559 near-2^256 base fee (CalcBaseFee, VerifyEIP1559Header, RLP)")
	cfg := mkOsakaConfig()

	// 2a: parentBaseFee = 2^240, gasLimit = 30M, gasUsed = 30M -> parentBaseFee*gasDelta > 2^256, next < 2^256
	two240 := new(big.Int).Lsh(big.NewInt(1), 240)
	parent2a := &types.Header{
		Number:   big.NewInt(10),
		GasLimit: 30_000_000,
		GasUsed:  30_000_000,
		BaseFee:  two240,
	}
	next2a := eip1559.CalcBaseFee(cfg, parent2a)
	want2a := new(big.Int).Add(two240, new(big.Int).Rsh(two240, 3)) // 2^240 + 2^237
	check("CalcBaseFee intermediate > 2^256 (2^240 * 15M) exact without wrap",
		next2a.Cmp(want2a) == 0 && next2a.BitLen() == 241,
		fmt.Sprintf("bitLen=%d exact=%v", next2a.BitLen(), next2a.Cmp(want2a) == 0))

	// 2b: parentBaseFee = 2^256 - 1, gasUsed = target + 1 -> nextBaseFee > 2^256 (257 bits)
	// feeDelta = floor((2^256 - 1) * 1 / 15_000_000 / 8) = floor((2^256 - 1) / 120_000_000)
	parent2b := &types.Header{
		Number:   big.NewInt(10),
		GasLimit: 30_000_000,
		GasUsed:  15_000_001,
		BaseFee:  new(big.Int).Set(maxU256Big),
	}
	wantDelta2b := new(big.Int).Div(maxU256Big, big.NewInt(15_000_000*8))
	wantNext2b := new(big.Int).Add(maxU256Big, wantDelta2b)
	wrappedNext2b := new(big.Int).Mod(wantNext2b, two256) // == wantDelta2b - 1 (what Besu & Erigon compute)
	next2b := eip1559.CalcBaseFee(cfg, parent2b)
	check("CalcBaseFee(2^256-1, target+1) returns exact 257-bit value (not wrapped mod 2^256)",
		next2b.Cmp(wantNext2b) == 0 && next2b.BitLen() == 257,
		fmt.Sprintf("bitLen=%d next=0x%x wrappedMod256=0x%x", next2b.BitLen(), next2b, wrappedNext2b))

	// 2c: RLP encode/decode 33-byte BaseFee=wantNext2b and VerifyEIP1559Header vs SanityCheck
	child257 := &types.Header{
		Number:   big.NewInt(11),
		GasLimit: 30_000_000,
		GasUsed:  0,
		BaseFee:  new(big.Int).Set(wantNext2b),
	}
	enc, err := rlp.EncodeToBytes(child257)
	var dec types.Header
	decErr := rlp.DecodeBytes(enc, &dec)
	verifyErr := eip1559.VerifyEIP1559Header(cfg, parent2b, &dec)
	sanityErr := dec.SanityCheck()
	check("geth raw-RLP decodes 33-byte BaseFee>2^256 & VerifyEIP1559Header accepts (SanityCheck uncalled)",
		err == nil && decErr == nil && verifyErr == nil && sanityErr != nil,
		fmt.Sprintf("decErr=%v verifyErr=%v sanityErr=%v", decErr, verifyErr, sanityErr))

	// 2d: Wrapped BaseFee child (accepted by Besu/Erigon) rejected by geth VerifyEIP1559Header
	childWrapped := &types.Header{
		Number:   big.NewInt(11),
		GasLimit: 30_000_000,
		GasUsed:  0,
		BaseFee:  new(big.Int).Set(wrappedNext2b),
	}
	wrappedErr := eip1559.VerifyEIP1559Header(cfg, parent2b, childWrapped)
	check("geth VerifyEIP1559Header rejects wrapped mod-2^256 BaseFee child (Besu/Erigon target)",
		wrappedErr != nil, fmt.Sprintf("rejected=%v", wrappedErr != nil))
}

func runSurface3() {
	fmt.Println("\n[C] Surface 3: EIP-7918 huge base fee & FakeExponential bit-255 / >= 2^256")
	cfg := mkOsakaConfig() // Prague/Osaka: target=6, max=9, updateFraction=5_007_716

	// 3a: parentBaseFee = 2^63 (Besu Wei.toLong() crash boundary)
	two63 := new(big.Int).Lsh(big.NewInt(1), 63)
	p3a := &types.Header{
		Number:        big.NewInt(10),
		Time:          100,
		BaseFee:       two63,
		ExcessBlobGas: u64Ptr(1_000_000),
		BlobGasUsed:   u64Ptr(3 * 131_072),
	}
	got3a := eip4844.CalcExcessBlobGas(cfg, p3a, 112)
	wantReserve := uint64(1_000_000 + 3*131_072*(9-6)/9) // 1_131_072
	check("Osaka CalcExcessBlobGas at parent.BaseFee=2^63 takes EIP-7918 reserve branch",
		got3a == wantReserve, fmt.Sprintf("got=%d want=%d", got3a, wantReserve))

	// 3b: parentBaseFee = 2^243 (Erigon & Nethermind 8192*2^243 == 0 mod 2^256 wrap boundary)
	two243 := new(big.Int).Lsh(big.NewInt(1), 243)
	p3b := &types.Header{
		Number:        big.NewInt(10),
		Time:          100,
		BaseFee:       two243,
		ExcessBlobGas: u64Ptr(1_000_000),
		BlobGasUsed:   u64Ptr(3 * 131_072),
	}
	got3b := eip4844.CalcExcessBlobGas(cfg, p3b, 112)
	check("Osaka CalcExcessBlobGas at parent.BaseFee=2^243 takes EIP-7918 reserve branch (no 2^256 wrap)",
		got3b == wantReserve, fmt.Sprintf("got=%d want=%d", got3b, wantReserve))

	// 3c: Erigon FakeExponential overflow boundary (excess = 811_346_079, denom = 5_007_716)
	h3c := &types.Header{
		Number:        big.NewInt(10),
		Time:          100,
		BaseFee:       new(big.Int).Lsh(big.NewInt(1), 250),
		ExcessBlobGas: u64Ptr(811_346_079),
		BlobGasUsed:   u64Ptr(3 * 131_072),
	}
	fee3c := eip4844.CalcBlobFee(cfg, h3c)
	got3c := eip4844.CalcExcessBlobGas(cfg, h3c, 112)
	want3cReserve := uint64(811_346_079 + 3*131_072*(9-6)/9)
	check("Osaka excess=811_346_079 (Erigon overflow): CalcBlobFee exact ~2^234 & reserve branch with BaseFee=2^250",
		fee3c.BitLen() == 234 && got3c == want3cReserve,
		fmt.Sprintf("feeBitLen=%d gotExcess=%d want=%d", fee3c.BitLen(), got3c, want3cReserve))

	// 3d: Exact bit-255 regime (blobBaseFee in [2^255, 2^256)) and >= 2^256 regime
	hBit255 := &types.Header{Time: 100, ExcessBlobGas: u64Ptr(886_000_000)}
	feeBit255 := eip4844.CalcBlobFee(cfg, hBit255)
	check("CalcBlobFee bit-255 regime (excess=886_000_000 -> BitLen==256)",
		feeBit255.BitLen() == 256,
		fmt.Sprintf("bitLen=%d hexPrefix=%x...", feeBit255.BitLen(), feeBit255.Bytes()[:4]))

	// >= 2^256 regime: excess=900_000_000 -> BitLen > 256; test live BLOBBASEFEE (0x4a) opcode
	hOver256 := &types.Header{Time: 100, ExcessBlobGas: u64Ptr(900_000_000)}
	feeOver256 := eip4844.CalcBlobFee(cfg, hOver256)
	wantTrunc := new(big.Int).Mod(feeOver256, two256)

	// Contract bytecode: 4a 5f 55 00 (BLOBBASEFEE; PUSH0; SSTORE; STOP)
	sender := common.HexToAddress("0x4444444444444444444444444444444444444444")
	target := common.HexToAddress("0x5555555555555555555555555555555555555555")
	sdb := mkState(map[common.Address]struct {
		balance *uint256.Int
		nonce   uint64
		code    []byte
	}{
		sender: {balance: uint256.NewInt(1_000_000_000_000)},
		target: {code: []byte{0x4a, 0x5f, 0x55, 0x00}},
	})
	bctx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		GetHash:     func(uint64) common.Hash { return common.Hash{} },
		Coinbase:    common.HexToAddress("0x3333333333333333333333333333333333333333"),
		BlockNumber: big.NewInt(1),
		Time:        100,
		Difficulty:  big.NewInt(0),
		Random:      &common.Hash{0x01},
		GasLimit:    30_000_000,
		BaseFee:     big.NewInt(1),
		BlobBaseFee: feeOver256,
	}
	evm := vm.NewEVM(bctx, sdb, cfg, vm.Config{})
	msg := &core.Message{
		From:      sender,
		To:        &target,
		Nonce:     0,
		Value:     uint256.NewInt(0),
		GasLimit:  100_000,
		GasPrice:  uint256.NewInt(1),
		GasFeeCap: uint256.NewInt(1),
		GasTipCap: uint256.NewInt(0),
	}
	evm.SetTxContext(core.NewEVMTxContext(msg))
	res, err := core.ApplyMessage(evm, msg, core.NewGasPool(30_000_000))
	stored := sdb.GetState(target, common.Hash{}).Big()
	check("geth opBlobBaseFee at excess=900_000_000 (BitLen>256) silently truncates mod 2^256",
		feeOver256.BitLen() > 256 && err == nil && !res.Failed() && stored.Cmp(wantTrunc) == 0,
		fmt.Sprintf("feeBitLen=%d err=%v storedEqMod256=%v", feeOver256.BitLen(), err, stored.Cmp(wantTrunc) == 0))
}

func isSecp256k1XCoord(x *big.Int) bool {
	if x.Sign() < 0 || x.Cmp(secp256k1P) >= 0 {
		return false
	}
	// y^2 = x^3 + 7 (mod p)
	rhs := new(big.Int).Exp(x, big.NewInt(3), secp256k1P)
	rhs.Add(rhs, big.NewInt(7))
	rhs.Mod(rhs, secp256k1P)
	return new(big.Int).ModSqrt(rhs, secp256k1P) != nil
}

func runSurface4() {
	fmt.Println("\n[D] Surface 4: EIP-7702 authorization signature r in [n, p)")
	sValid := uint256.NewInt(1)

	// Largest r < n that is a valid curve x-coordinate, and smallest r >= n on curve
	rBelowOnCurve := new(big.Int).Sub(secp256k1N, big.NewInt(1))
	for !isSecp256k1XCoord(rBelowOnCurve) {
		rBelowOnCurve.Sub(rBelowOnCurve, big.NewInt(1))
	}
	rInNPOnCurve := new(big.Int).Set(secp256k1N)
	for !isSecp256k1XCoord(rInNPOnCurve) {
		rInNPOnCurve.Add(rInNPOnCurve, big.NewInt(1))
	}

	cases := []struct {
		name      string
		r         *big.Int
		wantValid bool
	}{
		{"r = 0", big.NewInt(0), false},
		{"largest valid on-curve r < n", rBelowOnCurve, true},
		{"r = n (exact group order)", new(big.Int).Set(secp256k1N), false},
		{"smallest on-curve r in [n, p) (BouncyCastle trigger)", rInNPOnCurve, false},
		{"r = p - 1 (upper edge of [n, p))", new(big.Int).Sub(secp256k1P, big.NewInt(1)), false},
		{"r = p", new(big.Int).Set(secp256k1P), false},
	}
	for _, tc := range cases {
		okVal := crypto.ValidateSignatureValues(0, tc.r, big.NewInt(1), true)
		auth := types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			Nonce:   0,
			V:       0,
			R:       *uint256.MustFromBig(tc.r),
			S:       *sValid,
		}
		addr, authErr := auth.Authority()
		if tc.wantValid {
			check("EIP-7702 "+tc.name+" recovers authority", okVal && authErr == nil && addr != (common.Address{}),
				fmt.Sprintf("r=0x%x addr=%s", tc.r, addr.Hex()))
		} else {
			check("EIP-7702 "+tc.name+" rejected", !okVal && errors.Is(authErr, types.ErrInvalidSig),
				fmt.Sprintf("r=0x%x validate=%v authErr=%v", tc.r, okVal, authErr))
		}
	}
}

func runSurface5() {
	fmt.Println("\n[E] Surface 5: Signed 64-bit boundaries (tx.gasLimit = 2^63, timestamp = 2^63)")
	pragueCfg := mkPragueConfig()
	osakaCfg := mkOsakaConfig()
	amsterdamCfg := mkOsakaConfig()
	amsterdamCfg.AmsterdamTime = u64Ptr(0)

	const msb64 uint64 = 1 << 63
	pragueRules := pragueCfg.Rules(big.NewInt(1), true, 100)
	osakaRules := osakaCfg.Rules(big.NewInt(1), true, 100)
	amsterdamRules := amsterdamCfg.Rules(big.NewInt(1), true, 100)

	check("CheckGasLimitCap(2^63) Prague uncapped",
		core.CheckGasLimitCap(msb64, pragueRules) == nil, "err=<nil>")
	check("CheckGasLimitCap(2^63) Osaka rejected",
		errors.Is(core.CheckGasLimitCap(msb64, osakaRules), core.ErrGasLimitTooHigh),
		fmt.Sprintf("err=%v", core.CheckGasLimitCap(msb64, osakaRules)))
	check("CheckGasLimitCap(2^63) Amsterdam rejected",
		errors.Is(core.CheckGasLimitCap(msb64, amsterdamRules), core.ErrGasLimitTooHigh),
		fmt.Sprintf("err=%v", core.CheckGasLimitCap(msb64, amsterdamRules)))

	// Live Prague ApplyMessage with tx.GasLimit = 2^63 and Time = 2^63 (TIMESTAMP -> slot 0)
	sender := common.HexToAddress("0x6666666666666666666666666666666666666666")
	target := common.HexToAddress("0x7777777777777777777777777777777777777777")
	sdb := mkState(map[common.Address]struct {
		balance *uint256.Int
		nonce   uint64
		code    []byte
	}{
		sender: {balance: uint256.NewInt(0)},
		target: {code: []byte{0x42, 0x5f, 0x55, 0x00}}, // TIMESTAMP; PUSH0; SSTORE; STOP
	})
	bctx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		GetHash:     func(uint64) common.Hash { return common.Hash{} },
		Coinbase:    common.HexToAddress("0x3333333333333333333333333333333333333333"),
		BlockNumber: big.NewInt(1),
		Time:        msb64,
		Difficulty:  big.NewInt(0),
		Random:      &common.Hash{0x01},
		GasLimit:    msb64,
		BaseFee:     big.NewInt(0),
		BlobBaseFee: big.NewInt(1),
	}
	evm := vm.NewEVM(bctx, sdb, pragueCfg, vm.Config{})
	msg := &core.Message{
		From:      sender,
		To:        &target,
		Nonce:     0,
		Value:     uint256.NewInt(0),
		GasLimit:  msb64,
		GasPrice:  uint256.NewInt(0),
		GasFeeCap: uint256.NewInt(0),
		GasTipCap: uint256.NewInt(0),
	}
	evm.SetTxContext(core.NewEVMTxContext(msg))
	res, err := core.ApplyMessage(evm, msg, core.NewGasPool(msb64))
	tsStored := sdb.GetState(target, common.Hash{}).Big()
	check("Prague ApplyMessage tx.GasLimit=2^63 & Time=2^63 succeeds (contrasts ethrex/besu)",
		err == nil && !res.Failed() && tsStored.Uint64() == msb64,
		fmt.Sprintf("err=%v usedGas=%d storedTS=0x%x", err, res.UsedGas, tsStored.Uint64()))

	check("ChainConfig.IsOsaka at time=2^63 and 2^64-1 unsigned",
		osakaCfg.IsOsaka(big.NewInt(1), msb64) && osakaCfg.IsOsaka(big.NewInt(1), math.MaxUint64),
		"both true")
}

func runSurface6() {
	fmt.Println("\n[F] Surface 6: Header blobGasUsed divisibility & max cap (VerifyEIP4844Header)")
	cfg := mkOsakaConfig() // max=9 -> maxBlobGas = 9 * 131_072 = 1_179_648
	parent := &types.Header{
		Number:        big.NewInt(10),
		Time:          100,
		BaseFee:       big.NewInt(1),
		ExcessBlobGas: u64Ptr(0),
		BlobGasUsed:   u64Ptr(0),
	}
	testHeader := func(blobGasUsed uint64) error {
		h := &types.Header{
			Number:        big.NewInt(11),
			Time:          112,
			BaseFee:       big.NewInt(1),
			ExcessBlobGas: u64Ptr(0),
			BlobGasUsed:   u64Ptr(blobGasUsed),
		}
		return eip4844.VerifyEIP4844Header(cfg, parent, h)
	}
	check("blobGasUsed = 1 (not multiple of 131072) rejected",
		testHeader(1) != nil, fmt.Sprintf("err=%v", testHeader(1)))
	check("blobGasUsed = 131073 (131072+1) rejected",
		testHeader(131_073) != nil, fmt.Sprintf("err=%v", testHeader(131_073)))
	check("blobGasUsed = 10*131072 (> max 9*131072) rejected",
		testHeader(10*131_072) != nil, fmt.Sprintf("err=%v", testHeader(10*131_072)))
	check("blobGasUsed = 2^63 (multiple of 131072, Besu signed bypass) rejected",
		testHeader(1<<63) != nil, fmt.Sprintf("err=%v", testHeader(1<<63)))
	check("blobGasUsed = 9*131072 (exact max) accepted",
		testHeader(9*131_072) == nil, fmt.Sprintf("err=%v", testHeader(9*131_072)))
}

func runSurface7() {
	fmt.Println("\n[G] Surface 7: Legacy v > 64b, 33-byte v rejection, & top-level CREATE at nonce == 2^64-2")
	// 7a: Legacy EIP-155 tx for chain_id = 2^64 - 1 (v = 2^65 + 33/34, 9 bytes)
	chainMaxU64 := new(big.Int).SetUint64(math.MaxUint64)
	key, err := crypto.GenerateKey()
	if err != nil {
		panic(err)
	}
	signer := types.NewEIP155Signer(chainMaxU64)
	to := common.HexToAddress("0x8888888888888888888888888888888888888888")
	signedTx, err := types.SignNewTx(key, signer, &types.LegacyTx{
		Nonce:    0,
		GasPrice: big.NewInt(1),
		Gas:      21_000,
		To:       &to,
		Value:    big.NewInt(0),
	})
	if err != nil {
		panic(err)
	}
	v, _, _ := signedTx.RawSignatureValues()
	txBytes, err := rlp.EncodeToBytes(signedTx)
	var decTx types.Transaction
	decErr := rlp.DecodeBytes(txBytes, &decTx)
	recovered, recErr := signer.Sender(&decTx)
	wantSender := crypto.PubkeyToAddress(key.PublicKey)
	check("Legacy EIP-155 chain_id=2^64-1 (66-bit v) RLP roundtrip & sender recovery succeeds",
		err == nil && decErr == nil && recErr == nil && v.BitLen() == 66 && recovered == wantSender,
		fmt.Sprintf("vBitLen=%d chainEq=%v senderMatch=%v", v.BitLen(), decTx.ChainId().Cmp(chainMaxU64) == 0, recovered == wantSender))

	// 7b: 33-byte legacy v = 2^256 rejected by validateDecoded
	oversizedLegacy := &types.LegacyTx{
		Nonce:    0,
		GasPrice: big.NewInt(1),
		Gas:      21_000,
		To:       &to,
		Value:    big.NewInt(0),
		V:        new(big.Int).Set(two256),
		R:        big.NewInt(1),
		S:        big.NewInt(1),
	}
	badBytes, _ := rlp.EncodeToBytes(oversizedLegacy)
	var badDec types.Transaction
	badErr := rlp.DecodeBytes(badBytes, &badDec)
	check("Legacy 33-byte v=2^256 rejected at RLP decode (validateDecoded)",
		badErr != nil, fmt.Sprintf("err=%v", badErr))

	// 7c: Top-level CREATE at sender nonce == 2^64 - 2 (math.MaxUint64 - 1) vs 2^64 - 1
	cfg := mkOsakaConfig()
	creator := common.HexToAddress("0x9999999999999999999999999999999999999999")
	// Initcode: PUSH1 0x01; PUSH0; MSTORE8; PUSH1 0x01; PUSH0; RETURN -> deploys 1-byte runtime 0x01
	initCode := []byte{0x60, 0x01, 0x5f, 0x53, 0x60, 0x01, 0x5f, 0xf3}
	runCreate := func(startNonce uint64) (*state.StateDB, *core.ExecutionResult, error) {
		sdb := mkState(map[common.Address]struct {
			balance *uint256.Int
			nonce   uint64
			code    []byte
		}{
			creator: {balance: uint256.NewInt(1_000_000_000), nonce: startNonce},
		})
		bctx := vm.BlockContext{
			CanTransfer: core.CanTransfer,
			Transfer:    core.Transfer,
			GetHash:     func(uint64) common.Hash { return common.Hash{} },
			Coinbase:    common.HexToAddress("0x3333333333333333333333333333333333333333"),
			BlockNumber: big.NewInt(1),
			Time:        100,
			Difficulty:  big.NewInt(0),
			Random:      &common.Hash{0x01},
			GasLimit:    30_000_000,
			BaseFee:     big.NewInt(1),
			BlobBaseFee: big.NewInt(1),
		}
		evm := vm.NewEVM(bctx, sdb, cfg, vm.Config{})
		msg := &core.Message{
			From:      creator,
			To:        nil,
			Nonce:     startNonce,
			Value:     uint256.NewInt(0),
			GasLimit:  200_000,
			GasPrice:  uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(1),
			GasTipCap: uint256.NewInt(0),
			Data:      initCode,
		}
		evm.SetTxContext(core.NewEVMTxContext(msg))
		res, err := core.ApplyMessage(evm, msg, core.NewGasPool(30_000_000))
		return sdb, res, err
	}

	sdbOk, resOk, errOk := runCreate(math.MaxUint64 - 1)
	deployedAddr := crypto.CreateAddress(creator, math.MaxUint64-1)
	deployedCode := sdbOk.GetCode(deployedAddr)
	finalNonce := sdbOk.GetNonce(creator)
	check("Top-level CREATE at nonce == 2^64-2 succeeds, deploys code, increments nonce once to 2^64-1",
		errOk == nil && !resOk.Failed() && bytes.Equal(deployedCode, []byte{0x01}) && finalNonce == math.MaxUint64,
		fmt.Sprintf("err=%v code=%x finalNonce=%d", errOk, deployedCode, finalNonce))

	_, _, errMax := runCreate(math.MaxUint64)
	check("Top-level CREATE at nonce == 2^64-1 rejected with ErrNonceMax",
		errors.Is(errMax, core.ErrNonceMax), fmt.Sprintf("err=%v", errMax))
}

func runSurface8() {
	fmt.Println("\n[H] Surface 8: BPO3+ blob schedule activating at/after amsterdamTime")
	cfg := *params.MergedTestChainConfig
	cfg.CancunTime = u64Ptr(0)
	cfg.PragueTime = u64Ptr(0)
	cfg.OsakaTime = u64Ptr(0)
	cfg.BPO1Time = u64Ptr(0)
	cfg.BPO2Time = u64Ptr(0)
	cfg.AmsterdamTime = u64Ptr(1000)
	cfg.BPO3Time = u64Ptr(2000)
	cfg.BPO4Time = nil
	cfg.BPO5Time = nil
	cfg.BogotaTime = nil
	cfg.BlobScheduleConfig = &params.BlobScheduleConfig{
		Cancun: params.DefaultCancunBlobConfig,
		Prague: params.DefaultPragueBlobConfig,
		BPO1:   params.DefaultBPO1BlobConfig,
		BPO2:   params.DefaultBPO2BlobConfig,
		BPO3:   &params.BlobConfig{Target: 21, Max: 32, UpdateFraction: 17527006},
	}

	orderErr := cfg.CheckConfigForkOrder()
	check("CheckConfigForkOrder accepts AmsterdamTime(1000) < BPO3Time(2000)",
		orderErr == nil, fmt.Sprintf("err=%v", orderErr))

	maxAt1500 := eip4844.MaxBlobsPerBlock(&cfg, 1500)
	maxAt2000 := eip4844.MaxBlobsPerBlock(&cfg, 2000)
	check("Consensus eip4844.MaxBlobsPerBlock respects BPO2(21) at t=1500 & BPO3(32) at t=2000",
		maxAt1500 == 21 && maxAt2000 == 32,
		fmt.Sprintf("t=1500->%d t=2000->%d", maxAt1500, maxAt2000))

	// Reproduce geth's LatestFork / ChainConfig.BlobConfig (eth_config) bug:
	lf1500 := cfg.LatestFork(1500)
	bc1500 := cfg.BlobConfig(lf1500)
	lf2000 := cfg.LatestFork(2000)
	check("Reproduced geth LatestFork/BlobConfig bug: at t=1500 (< BPO3Time), BlobConfig(LatestFork) prematurely returns BPO3(max=32) & LatestFork(2000)==Amsterdam",
		lf1500 == forks.Amsterdam && bc1500 != nil && bc1500.Max == 32 && lf2000 == forks.Amsterdam,
		fmt.Sprintf("LatestFork(1500)=%s BlobConfig.Max=%d LatestFork(2000)=%s", lf1500, bc1500.Max, lf2000))
}

func main() {
	fmt.Println("=== Item #195 Probe: Header/Tx Validation Numeric Overflows & Bounds (geth) ===")
	runSurface1()
	runSurface2()
	runSurface3()
	runSurface4()
	runSurface5()
	runSurface6()
	runSurface7()
	runSurface8()
	fmt.Printf("\nSUMMARY: %d/%d checks passed\n", checks-failures, checks)
	if failures > 0 {
		os.Exit(1)
	}
}
