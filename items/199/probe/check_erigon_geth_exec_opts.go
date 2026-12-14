package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/holiman/uint256"
)

var (
	callerAddr   = common.HexToAddress("0x000000000000000000000000000000000000face")
	contractAddr = common.HexToAddress("0x000000000000000000000000000000000000c0de")
	calleeAddr   = common.HexToAddress("0x000000000000000000000000000000000000ca11")
	coldAddr     = common.HexToAddress("0x000000000000000000000000000000000000beef")
)

// calleeCode stores 0xbb in memory[0..32] and returns those 32 bytes.
var calleeCode = []byte{
	byte(vm.PUSH1), 0xbb, byte(vm.PUSH1), 0x00, byte(vm.MSTORE),
	byte(vm.PUSH1), 0x20, byte(vm.PUSH1), 0x00, byte(vm.RETURN),
}

type forkSpec struct {
	name   string
	cfg    *params.ChainConfig
	merged bool
}

func u64ptr(v uint64) *uint64 { return &v }

func makeForkSpecs() []forkSpec {
	z := big.NewInt(0)

	frontier := &params.ChainConfig{ChainID: big.NewInt(1)}

	spurious := &params.ChainConfig{
		ChainID:        big.NewInt(1),
		HomesteadBlock: z,
		EIP150Block:    z,
		EIP155Block:    z,
		EIP158Block:    z,
	}

	byzantium := *spurious
	byzantium.ByzantiumBlock = z

	constantinople := byzantium
	constantinople.ConstantinopleBlock = z
	constantinople.PetersburgBlock = z

	berlin := constantinople
	berlin.IstanbulBlock = z
	berlin.MuirGlacierBlock = z
	berlin.BerlinBlock = z

	shanghai := *params.MergedTestChainConfig
	shanghai.ShanghaiTime = u64ptr(0)
	shanghai.CancunTime = nil
	shanghai.PragueTime = nil
	shanghai.OsakaTime = nil
	shanghai.AmsterdamTime = nil

	cancun := shanghai
	cancun.CancunTime = u64ptr(0)

	prague := cancun
	prague.PragueTime = u64ptr(0)

	osaka := prague
	osaka.OsakaTime = u64ptr(0)

	amsterdam := osaka
	amsterdam.AmsterdamTime = u64ptr(0)

	return []forkSpec{
		{"Frontier", frontier, false},
		{"SpuriousDragon", spurious, false},
		{"Byzantium", &byzantium, false},
		{"Constantinople", &constantinople, false},
		{"Berlin", &berlin, false},
		{"Shanghai", &shanghai, true},
		{"Cancun", &cancun, true},
		{"Prague", &prague, true},
		{"Osaka", &osaka, true},
		{"Amsterdam", &amsterdam, true},
	}
}

type execOutcome struct {
	ret       []byte
	gasUsed   uint64
	stateUsed int64
	errStr    string
	slot0     common.Hash
	opCount   uint64
}

func runSingle(fs forkSpec, code []byte, gasLimit uint64, vmCfg vm.Config) execOutcome {
	statedb, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	statedb.CreateAccount(callerAddr)
	statedb.SetBalance(callerAddr, uint256.NewInt(1<<60), tracing.BalanceChangeUnspecified)
	statedb.CreateAccount(contractAddr)
	statedb.SetBalance(contractAddr, uint256.NewInt(1000), tracing.BalanceChangeUnspecified)
	statedb.SetCode(contractAddr, code, tracing.CodeChangeUnspecified)
	statedb.CreateAccount(calleeAddr)
	statedb.SetCode(calleeAddr, calleeCode, tracing.CodeChangeUnspecified)
	statedb.CreateAccount(coldAddr)
	statedb.SetBalance(coldAddr, uint256.NewInt(777), tracing.BalanceChangeUnspecified)
	statedb.Finalise(params.Rules{IsEIP158: true})

	blockCtx := vm.BlockContext{
		CanTransfer:      func(vm.StateDB, common.Address, *uint256.Int) bool { return true },
		Transfer:         func(vm.StateDB, common.Address, common.Address, *uint256.Int, *params.Rules) {},
		GetHash:          func(uint64) common.Hash { return common.Hash{0xaa} },
		Coinbase:         common.HexToAddress("0xc01ba5e"),
		BlockNumber:      big.NewInt(10),
		Time:             1000,
		Difficulty:       big.NewInt(1),
		GasLimit:         30_000_000,
		BaseFee:          big.NewInt(1),
		BlobBaseFee:      big.NewInt(1),
		CostPerStateByte: params.CostPerStateByte,
	}
	if fs.merged {
		h := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
		blockCtx.Random = &h
	}

	var ops uint64
	if vmCfg.Tracer != nil {
		vmCfg.Tracer.OnOpcode = func(uint64, byte, uint64, uint64, tracing.OpContext, []byte, int, error) {
			ops++
		}
	}

	evm := vm.NewEVM(blockCtx, statedb, fs.cfg, vmCfg)
	evm.SetTxContext(vm.TxContext{
		Origin:   callerAddr,
		GasPrice: uint256.NewInt(1),
	})

	// Prepare access lists per Berlin+/Shanghai+/Prague+ transaction rules.
	rules := fs.cfg.Rules(blockCtx.BlockNumber, fs.merged, blockCtx.Time)
	statedb.Prepare(rules, callerAddr, blockCtx.Coinbase, &contractAddr, vm.ActivePrecompiles(rules), nil)

	ret, left, callErr := evm.Call(callerAddr, contractAddr, nil, vm.NewGasBudget(gasLimit, 0), new(uint256.Int))
	errStr := ""
	if callErr != nil {
		errStr = callErr.Error()
	}
	return execOutcome{
		ret:       ret,
		gasUsed:   gasLimit - left.ExecutionGas,
		stateUsed: left.UsedStateGas,
		errStr:    errStr,
		slot0:     statedb.GetState(contractAddr, common.Hash{}),
		opCount:   ops,
	}
}

func runDiff(label string, fs forkSpec, code []byte, gasLimit uint64) (execOutcome, error) {
	// Untraced hits core/vm/interpreter_gen.go (execUntraced).
	u := runSingle(fs, code, gasLimit, vm.Config{})
	// Traced hits core/vm/interpreter.go (execTraced / canonical jump table).
	t := runSingle(fs, code, gasLimit, vm.Config{Tracer: &tracing.Hooks{}})
	if !bytes.Equal(u.ret, t.ret) || u.gasUsed != t.gasUsed || u.stateUsed != t.stateUsed || u.errStr != t.errStr || u.slot0 != t.slot0 {
		return u, fmt.Errorf("[%s/%s] DIVERGENCE untraced vs traced: ret=(%x vs %x) gas=(%d vs %d) stateGas=(%d vs %d) err=(%q vs %q) slot0=(%x vs %x)",
			label, fs.name, u.ret, t.ret, u.gasUsed, t.gasUsed, u.stateUsed, t.stateUsed, u.errStr, t.errStr, u.slot0, t.slot0)
	}
	return u, nil
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "FAIL: "+format+"\n", args...)
	os.Exit(1)
}

func main() {
	forks := makeForkSpecs()
	byName := map[string]forkSpec{}
	for _, f := range forks {
		byName[f.name] = f
	}
	prague := byName["Prague"]

	fmt.Println("=== 1. Geth interpreter_gen.go DUP1..DUP16 boundary stack checks (Prague, untraced vs traced) ===")
	dupChecks := 0
	for n := 1; n <= 16; n++ {
		dupOp := byte(vm.DUP1) + byte(n-1)

		// 1a. Underflow: sp == n-1
		underflow := make([]byte, 0, n)
		for i := 0; i < n-1; i++ {
			underflow = append(underflow, byte(vm.PUSH0))
		}
		underflow = append(underflow, dupOp)
		out, err := runDiff(fmt.Sprintf("DUP%d-underflow", n), prague, underflow, 100_000)
		if err != nil {
			fail("%v", err)
		}
		if out.errStr != fmt.Sprintf("stack underflow (%d <=> %d)", n-1, n) {
			fail("DUP%d underflow unexpected err: %q", n, out.errStr)
		}

		// 1b. Exact minimum valid: sp == n, push 1..n (bottom=1, top=n), DUPn duplicates 1
		minValid := make([]byte, 0, 2*n+12)
		for i := 1; i <= n; i++ {
			minValid = append(minValid, byte(vm.PUSH1), byte(i))
		}
		minValid = append(minValid, dupOp, byte(vm.PUSH0), byte(vm.MSTORE), byte(vm.PUSH1), 32, byte(vm.PUSH0), byte(vm.RETURN))
		out, err = runDiff(fmt.Sprintf("DUP%d-minvalid", n), prague, minValid, 100_000)
		if err != nil {
			fail("%v", err)
		}
		if out.errStr != "" || len(out.ret) != 32 || out.ret[31] != 1 {
			fail("DUP%d minvalid bad output: err=%q ret=%x", n, out.errStr, out.ret)
		}

		// 1c. Exact maximum valid: sp == 1023 -> DUPn -> sp == 1024 (no overflow)
		// Push (1023 - n) zeros, then marker 0xA0+n, then (n-1) zeros, so n-th from top is 0xA0+n.
		// After DUPn (sp=1024), POP 1 slot? No, we want to verify the duplicated top item using
		// MSTORE without exceeding sp=1024: push offset 0 would overflow! Instead:
		// SWAP1 POP? Wait: sp=1024, SWAP1 needs no extra stack, wait: MSTORE pops 2, pushing 0 needs sp<=1023.
		// So after DUPn (sp=1024), verify it did NOT overflow by doing: SWAP1, POP (drops old top, sp=1023,
		// leaving duplicated marker on top!), then PUSH0, MSTORE, PUSH1 32, PUSH0, RETURN.
		marker := byte(0xA0 + n)
		maxValid := make([]byte, 0, 1050)
		for i := 0; i < 1023-n; i++ {
			maxValid = append(maxValid, byte(vm.PUSH0))
		}
		maxValid = append(maxValid, byte(vm.PUSH1), marker)
		for i := 0; i < n-1; i++ {
			maxValid = append(maxValid, byte(vm.PUSH0))
		}
		maxValid = append(maxValid, dupOp, byte(vm.SWAP1), byte(vm.POP),
			byte(vm.PUSH0), byte(vm.MSTORE), byte(vm.PUSH1), 32, byte(vm.PUSH0), byte(vm.RETURN))
		out, err = runDiff(fmt.Sprintf("DUP%d-max1023", n), prague, maxValid, 100_000)
		if err != nil {
			fail("%v", err)
		}
		if out.errStr != "" || len(out.ret) != 32 || out.ret[31] != marker {
			fail("DUP%d max1023 bad output: err=%q ret=%x", n, out.errStr, out.ret)
		}

		// 1d. Exact overflow: sp == 1024 -> DUPn -> stack limit reached 1024 (1023)
		overflow := make([]byte, 1025)
		for i := 0; i < 1024; i++ {
			overflow[i] = byte(vm.PUSH0)
		}
		overflow[1024] = dupOp
		out, err = runDiff(fmt.Sprintf("DUP%d-overflow1024", n), prague, overflow, 100_000)
		if err != nil {
			fail("%v", err)
		}
		if out.errStr != "stack limit reached 1024 (1023)" {
			fail("DUP%d overflow unexpected err: %q", n, out.errStr)
		}
		dupChecks += 4
	}
	fmt.Printf("PASS: all %d DUP1..DUP16 boundary cases matched untraced==traced (underflow, min-valid, sp=1023->1024, sp=1024 overflow)\n", dupChecks)

	fmt.Println("=== 2. Geth interpreter_gen.go SWAP1..SWAP16 boundary stack checks (Prague, untraced vs traced) ===")
	swapChecks := 0
	for n := 1; n <= 16; n++ {
		swapOp := byte(vm.SWAP1) + byte(n-1)

		// 2a. Underflow: sp == n (SWAPn needs n+1 items)
		underflow := make([]byte, n+1)
		for i := 0; i < n; i++ {
			underflow[i] = byte(vm.PUSH0)
		}
		underflow[n] = swapOp
		out, err := runDiff(fmt.Sprintf("SWAP%d-underflow", n), prague, underflow, 100_000)
		if err != nil {
			fail("%v", err)
		}
		if out.errStr != fmt.Sprintf("stack underflow (%d <=> %d)", n, n+1) {
			fail("SWAP%d underflow unexpected err: %q", n, out.errStr)
		}

		// 2b. Exact minimum valid: sp == n+1 (bottom=0x11, middle=(n-1) zeros, top=0x22)
		// After SWAPn: top=0x11, bottom=0x22. Store top at mem[0], pop (n-1) zeros, store bottom at mem[32], return 64B.
		minValid := []byte{byte(vm.PUSH1), 0x11}
		for i := 0; i < n-1; i++ {
			minValid = append(minValid, byte(vm.PUSH0))
		}
		minValid = append(minValid, byte(vm.PUSH1), 0x22, swapOp,
			byte(vm.PUSH0), byte(vm.MSTORE))
		for i := 0; i < n-1; i++ {
			minValid = append(minValid, byte(vm.POP))
		}
		minValid = append(minValid, byte(vm.PUSH1), 32, byte(vm.MSTORE),
			byte(vm.PUSH1), 64, byte(vm.PUSH0), byte(vm.RETURN))
		out, err = runDiff(fmt.Sprintf("SWAP%d-minvalid", n), prague, minValid, 100_000)
		if err != nil {
			fail("%v", err)
		}
		if out.errStr != "" || len(out.ret) != 64 || out.ret[31] != 0x11 || out.ret[63] != 0x22 {
			fail("SWAP%d minvalid bad output: err=%q ret=%x", n, out.errStr, out.ret)
		}

		// 2c. Full stack sp == 1024 -> SWAPn must succeed (no overflow) and swap top with (n)-th below.
		fullStack := make([]byte, 0, 1060)
		for i := 0; i < 1024-(n+1); i++ {
			fullStack = append(fullStack, byte(vm.PUSH0))
		}
		fullStack = append(fullStack, byte(vm.PUSH1), 0x33)
		for i := 0; i < n-1; i++ {
			fullStack = append(fullStack, byte(vm.PUSH0))
		}
		fullStack = append(fullStack, byte(vm.PUSH1), 0x44, swapOp)
		// Stack is at 1024: pop top? No, SWAP1+POP would lose top; instead MSTORE needs PUSH0 -> sp=1025!
		// Wait: ADD pops 2 and pushes 1 (sp=1023), or better: if n == 1, [0x44, 0x33] ->
		// POP (sp=1023) would discard 0x33! How do we observe BOTH swapped values at sp=1024?
		// Simple: compute top*256 + next? Even cleaner: multiply top by 0x100? Still needs PUSH!
		// Use NOT or ISZERO? No, use ADD? If n >= 2, middle is 0, so ADD adds 0x33 + 0 = 0x33 (sp=1023)!
		// If n == 1, stack top-2 are [0x33 (top), 0x44 (2nd)]: POP doesn't verify 0x33.
		// Actually, even simpler: before SWAPn, leave sp=1024 with top=0x44, target=0x33;
		// after SWAPn (top=0x33), do SWAPn again? No, that undoes it.
		// Just store top to mem[0] ONLY when sp<=1023, wait: at sp=1024, `SIGNEXTEND` / `BYTE` / `SUB` pops 2 -> sp=1023!
		// Put a known sentinel `0x01` right below top (for n>=2) or `0x44` (for n==1):
		// For n==1: [..., 0x33, 0x44] -> SWAP1 -> [..., 0x44, 0x33(top)]. SUB gives 0x33 - 0x44 (mod 2^256) = -0x11 (proves order!).
		// For n>=2: [..., 0x33, 0x00..., 0x05, 0x44] -> SWAPn -> [..., 0x44, 0x00..., 0x05, 0x33(top)].
		// SUB gives 0x33 - 0x05 = 0x2e (sp=1023), store to mem[0], pop (n-2) zeros, store 0x44 to mem[32]!
		fullStack = fullStack[:0]
		for i := 0; i < 1024-(n+1); i++ {
			fullStack = append(fullStack, byte(vm.PUSH0))
		}
		fullStack = append(fullStack, byte(vm.PUSH1), 0x33) // position n below top
		if n == 1 {
			fullStack = append(fullStack, byte(vm.PUSH1), 0x44, swapOp,
				byte(vm.SUB), // top(0x33) - 2nd(0x44) = 0xff..ffef, sp=1023
				byte(vm.PUSH0), byte(vm.MSTORE), byte(vm.PUSH1), 32, byte(vm.PUSH0), byte(vm.RETURN))
		} else {
			for i := 0; i < n-2; i++ {
				fullStack = append(fullStack, byte(vm.PUSH0))
			}
			fullStack = append(fullStack, byte(vm.PUSH1), 0x05, byte(vm.PUSH1), 0x44, swapOp,
				byte(vm.SUB), // top(0x33) - 2nd(0x05) = 0x2e, sp=1023
				byte(vm.PUSH0), byte(vm.MSTORE))
			for i := 0; i < n-2; i++ {
				fullStack = append(fullStack, byte(vm.POP))
			}
			fullStack = append(fullStack, byte(vm.PUSH1), 32, byte(vm.MSTORE),
				byte(vm.PUSH1), 64, byte(vm.PUSH0), byte(vm.RETURN))
		}
		out, err = runDiff(fmt.Sprintf("SWAP%d-full1024", n), prague, fullStack, 100_000)
		if err != nil {
			fail("%v", err)
		}
		if n == 1 {
			if out.errStr != "" || len(out.ret) != 32 || out.ret[0] != 0xff || out.ret[31] != 0xef {
				fail("SWAP1 full1024 bad output: err=%q ret=%x", out.errStr, out.ret)
			}
		} else {
			if out.errStr != "" || len(out.ret) != 64 || out.ret[31] != 0x2e || out.ret[63] != 0x44 {
				fail("SWAP%d full1024 bad output: err=%q ret=%x", n, out.errStr, out.ret)
			}
		}
		swapChecks += 3
	}
	fmt.Printf("PASS: all %d SWAP1..SWAP16 boundary cases matched untraced==traced (underflow, min-valid, full sp=1024)\n", swapChecks)

	fmt.Println("=== 3. Geth EOF virtual STOP, truncated PUSH at EOF, and stale-res clearing ===")
	eofCases := []struct {
		name      string
		code      []byte
		wantGas   uint64
		wantErr   string
		wantRet   []byte
		wantSlot0 byte
	}{
		{"empty-bytecode", []byte{}, 0, "", nil, 0},
		{"fall-off-end-sstore", []byte{byte(vm.PUSH1), 0x42, byte(vm.PUSH0), byte(vm.SSTORE)}, 22105, "", nil, 0x42},
		{"truncated-PUSH1-eof", []byte{byte(vm.PUSH1)}, 3, "", nil, 0},
		{"truncated-PUSH32-eof", []byte{byte(vm.PUSH32), 0xaa, 0xbb}, 3, "", nil, 0},
		// CALL to callee (returns 32 bytes 0xbb) followed immediately by EOF (virtual STOP):
		// caller must return nil (not stale res from CALL).
		{"call-then-eof-virtual-stop", append(append([]byte{
			byte(vm.PUSH1), 0x20, byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0),
			byte(vm.PUSH20)}, calleeAddr.Bytes()...),
			byte(vm.PUSH2), 0x80, 0x00, byte(vm.CALL)), 0, "", nil, 0},
		// DELEGATECALL to callee followed by invalid JUMPI (stale-res regression check).
		{"delegatecall-then-invalid-jumpi", append(append([]byte{
			byte(vm.PUSH1), 0x20, byte(vm.PUSH0), byte(vm.PUSH0), byte(vm.PUSH0),
			byte(vm.PUSH20)}, calleeAddr.Bytes()...),
			byte(vm.PUSH2), 0x80, 0x00, byte(vm.DELEGATECALL), byte(vm.PC), byte(vm.PC), byte(vm.JUMPI)),
			0, "invalid jump destination", nil, 0},
	}
	for _, tc := range eofCases {
		out, err := runDiff(tc.name, prague, tc.code, 200_000)
		if err != nil {
			fail("%v", err)
		}
		if out.errStr != tc.wantErr {
			fail("%s: err=%q want=%q", tc.name, out.errStr, tc.wantErr)
		}
		if !bytes.Equal(out.ret, tc.wantRet) {
			fail("%s: ret=%x want=%x", tc.name, out.ret, tc.wantRet)
		}
		if tc.wantGas != 0 && out.gasUsed != tc.wantGas {
			fail("%s: gas=%d want=%d", tc.name, out.gasUsed, tc.wantGas)
		}
		if out.slot0[31] != tc.wantSlot0 {
			fail("%s: slot0=%x want trailing %x", tc.name, out.slot0, tc.wantSlot0)
		}
		fmt.Printf("  %-34s gasUsed=%-6d err=%-26q retLen=%d slot0[31]=0x%02x (untraced==traced)\n",
			tc.name, out.gasUsed, out.errStr, len(out.ret), out.slot0[31])
	}

	fmt.Println("=== 4. Fork-varying opcode gas & gating matrix (10 forks, untraced vs traced) ===")
	// 4a. EXP(2, 0x0100): PUSH2 0x0100 (3), PUSH1 0x02 (3), EXP (10 + 10*2=30 Frontier vs 10 + 50*2=110 SpuriousDragon+)
	expCode := []byte{byte(vm.PUSH2), 0x01, 0x00, byte(vm.PUSH1), 0x02, byte(vm.EXP), byte(vm.STOP)}
	// 4b. RETURNDATASIZE: invalid pre-Byzantium, 2 gas Byzantium+
	rdsCode := []byte{byte(vm.RETURNDATASIZE), byte(vm.STOP)}
	// 4c. SHL(4, 1): PUSH1 0x01 (3), PUSH1 0x04 (3), SHL (3) = 9 gas Constantinople+
	shlCode := []byte{byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x04, byte(vm.SHL), byte(vm.STOP)}
	// 4d. PUSH0: invalid pre-Shanghai, 2 gas Shanghai+
	push0Code := []byte{byte(vm.PUSH0), byte(vm.STOP)}
	// 4e. MCOPY(0, 0, 32): PUSH1 32 (3), PUSH1 0 (3), PUSH1 0 (3), MCOPY (3 + 3*1 + 3 mem = 9) = 18 gas Cancun+
	mcopyCode := []byte{byte(vm.PUSH1), 32, byte(vm.PUSH1), 0, byte(vm.PUSH1), 0, byte(vm.MCOPY), byte(vm.STOP)}
	// 4f. CLZ(1): PUSH1 0x01 (3), CLZ (5), PUSH1 0 (3), MSTORE (3+3=6), PUSH1 32 (3), PUSH1 0 (3), RETURN (0) = 23 gas Osaka+
	clzCode := []byte{byte(vm.PUSH1), 0x01, byte(vm.CLZ), byte(vm.PUSH1), 0x00, byte(vm.MSTORE), byte(vm.PUSH1), 32, byte(vm.PUSH1), 0x00, byte(vm.RETURN)}
	// 4g. Cold BALANCE(coldAddr): PUSH20 coldAddr (3), BALANCE (20 Frontier, 400 SpuriousDragon, 700 Istanbul/Berlin-warm? 2600 Berlin..Osaka, EIP-8038 Amsterdam)
	balCode := append(append([]byte{byte(vm.PUSH20)}, coldAddr.Bytes()...), byte(vm.BALANCE), byte(vm.STOP))
	// 4h. Cold SLOAD(0x01): PUSH1 0x01 (3), SLOAD (50 Frontier, 200 Spurious, 800 Istanbul, 2100 Berlin..Osaka, EIP-8038 Amsterdam)
	sloadCode := []byte{byte(vm.PUSH1), 0x01, byte(vm.SLOAD), byte(vm.STOP)}

	fmt.Printf("  %-15s | %-7s | %-9s | %-9s | %-9s | %-9s | %-9s | %-8s | %-8s\n",
		"Fork", "EXP", "RDSIZE", "SHL", "PUSH0", "MCOPY", "CLZ", "BALANCE", "SLOAD")
	fmt.Println("  " + string(bytes.Repeat([]byte("-"), 102)))

	var pragueBalGas, amsterdamBalGas, pragueSloadGas, amsterdamSloadGas uint64
	for _, fs := range forks {
		fmtCell := func(label string, code []byte) (string, execOutcome) {
			o, err := runDiff(label, fs, code, 200_000)
			if err != nil {
				fail("%v", err)
			}
			if o.errStr != "" {
				return "INVALID", o
			}
			return fmt.Sprintf("%dg", o.gasUsed), o
		}
		cExp, oExp := fmtCell("EXP", expCode)
		cRds, oRds := fmtCell("RDSIZE", rdsCode)
		cShl, oShl := fmtCell("SHL", shlCode)
		cP0, oP0 := fmtCell("PUSH0", push0Code)
		cMc, oMc := fmtCell("MCOPY", mcopyCode)
		cClz, oClz := fmtCell("CLZ", clzCode)
		cBal, oBal := fmtCell("BALANCE", balCode)
		cSl, oSl := fmtCell("SLOAD", sloadCode)

		fmt.Printf("  %-15s | %-7s | %-9s | %-9s | %-9s | %-9s | %-9s | %-8s | %-8s\n",
			fs.name, cExp, cRds, cShl, cP0, cMc, cClz, cBal, cSl)

		// Strict assertions per fork:
		switch fs.name {
		case "Frontier":
			if oExp.gasUsed != 36 || oRds.errStr == "" || oShl.errStr == "" || oP0.errStr == "" || oMc.errStr == "" || oClz.errStr == "" {
				fail("Frontier expectation failed")
			}
		case "SpuriousDragon":
			if oExp.gasUsed != 116 || oRds.errStr == "" || oShl.errStr == "" {
				fail("SpuriousDragon expectation failed")
			}
		case "Byzantium":
			if oExp.gasUsed != 116 || oRds.errStr != "" || oRds.gasUsed != 2 || oShl.errStr == "" {
				fail("Byzantium expectation failed")
			}
		case "Constantinople":
			if oShl.errStr != "" || oShl.gasUsed != 9 || oP0.errStr == "" {
				fail("Constantinople expectation failed")
			}
		case "Shanghai":
			if oP0.errStr != "" || oP0.gasUsed != 2 || oMc.errStr == "" {
				fail("Shanghai expectation failed")
			}
		case "Cancun":
			if oMc.errStr != "" || oMc.gasUsed != 18 || oClz.errStr == "" {
				fail("Cancun expectation failed")
			}
		case "Prague":
			if oClz.errStr == "" {
				fail("Prague CLZ must be invalid")
			}
			pragueBalGas, pragueSloadGas = oBal.gasUsed, oSl.gasUsed
		case "Osaka":
			if oClz.errStr != "" || oClz.gasUsed != 23 || len(oClz.ret) != 32 || oClz.ret[31] != 255 {
				fail("Osaka CLZ expectation failed: err=%q gas=%d ret=%x", oClz.errStr, oClz.gasUsed, oClz.ret)
			}
		case "Amsterdam":
			if oClz.errStr != "" || oClz.gasUsed != 23 {
				fail("Amsterdam CLZ expectation failed")
			}
			amsterdamBalGas, amsterdamSloadGas = oBal.gasUsed, oSl.gasUsed
		}
	}
	if pragueBalGas != 2603 || amsterdamBalGas != 3003 || pragueSloadGas != 2103 || amsterdamSloadGas != 2103 {
		fail("Unexpected EIP-8038 gas between Prague and Amsterdam: BAL=(%d vs %d, want 2603 vs 3003) SLOAD=(%d vs %d, want 2103 vs 2103)",
			pragueBalGas, amsterdamBalGas, pragueSloadGas, amsterdamSloadGas)
	}
	fmt.Printf("PASS: EIP-8038 repricing active on Amsterdam vs Prague (cold BALANCE %dg->%dg, cold SLOAD %dg->%dg) and untraced==traced across all 10 forks\n",
		pragueBalGas, amsterdamBalGas, pragueSloadGas, amsterdamSloadGas)

	// 4h2. EIP-8037/8038 multidimensional gas check: SSTORE 0->1 on Prague vs Amsterdam (untraced == traced).
	sstoreCode := []byte{byte(vm.PUSH1), 0x01, byte(vm.PUSH1), 0x02, byte(vm.SSTORE), byte(vm.STOP)}
	ssPrague, err := runDiff("SSTORE-0to1", byName["Prague"], sstoreCode, 200_000)
	if err != nil {
		fail("%v", err)
	}
	ssAms, err := runDiff("SSTORE-0to1", byName["Amsterdam"], sstoreCode, 200_000)
	if err != nil {
		fail("%v", err)
	}
	if ssPrague.stateUsed != 0 || ssAms.stateUsed == 0 {
		fail("Expected EIP-8037 state gas on Amsterdam SSTORE: pragueState=%d amsterdamState=%d", ssPrague.stateUsed, ssAms.stateUsed)
	}
	fmt.Printf("PASS: SSTORE 0->1 untraced==traced (Prague exec=%dg state=%dg; Amsterdam exec=%dg state=%dg)\n",
		ssPrague.gasUsed, ssPrague.stateUsed, ssAms.gasUsed, ssAms.stateUsed)

	// 4i. ExtraEips bypass check: PUSH0 on Berlin via ExtraEips=[3855] must bypass execUntraced and succeed.
	extraOut := runSingle(byName["Berlin"], push0Code, 100_000, vm.Config{ExtraEips: []int{3855}})
	if extraOut.errStr != "" || extraOut.gasUsed != 2 {
		fail("Berlin+ExtraEips[3855] PUSH0 failed: err=%q gas=%d", extraOut.errStr, extraOut.gasUsed)
	}
	fmt.Printf("PASS: Berlin + ExtraEips[3855] bypassed execUntraced and executed PUSH0 (gasUsed=%d)\n", extraOut.gasUsed)

	fmt.Println("=== 5. High-limb 256-bit MULMOD reference vector (F3 sanity check) ===")
	// MULMOD(a, b, m) with two consecutive moduli having m[3] != 0:
	// m1 = 2^255 + 19, a1 = 2^255 - 1, b1 = 2^255 - 1 -> (-20)*(-20) mod m1 = 400
	// m2 = 2^255 + 21, a2 = 2^255 - 1, b2 = 2^255 - 1 -> (-22)*(-22) mod m2 = 484
	m1 := new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	m2 := new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(21))
	ab := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(1))
	pad32 := func(x *big.Int) []byte {
		b := make([]byte, 32)
		x.FillBytes(b)
		return b
	}
	var mulmodCode []byte
	mulmodCode = append(mulmodCode, byte(vm.PUSH32))
	mulmodCode = append(mulmodCode, pad32(m1)...)
	mulmodCode = append(mulmodCode, byte(vm.PUSH32))
	mulmodCode = append(mulmodCode, pad32(ab)...)
	mulmodCode = append(mulmodCode, byte(vm.PUSH32))
	mulmodCode = append(mulmodCode, pad32(ab)...)
	mulmodCode = append(mulmodCode, byte(vm.MULMOD), byte(vm.PUSH0), byte(vm.MSTORE))
	mulmodCode = append(mulmodCode, byte(vm.PUSH32))
	mulmodCode = append(mulmodCode, pad32(m2)...)
	mulmodCode = append(mulmodCode, byte(vm.PUSH32))
	mulmodCode = append(mulmodCode, pad32(ab)...)
	mulmodCode = append(mulmodCode, byte(vm.PUSH32))
	mulmodCode = append(mulmodCode, pad32(ab)...)
	mulmodCode = append(mulmodCode, byte(vm.MULMOD), byte(vm.PUSH1), 32, byte(vm.MSTORE))
	mulmodCode = append(mulmodCode, byte(vm.PUSH1), 64, byte(vm.PUSH0), byte(vm.RETURN))

	mmOut, err := runDiff("MULMOD-256bit", prague, mulmodCode, 100_000)
	if err != nil {
		fail("%v", err)
	}
	r1 := new(big.Int).SetBytes(mmOut.ret[:32])
	r2 := new(big.Int).SetBytes(mmOut.ret[32:64])
	if r1.Uint64() != 400 || r2.Uint64() != 484 {
		fail("MULMOD mismatch: got (%s, %s) want (400, 484)", r1, r2)
	}
	fmt.Printf("PASS: MULMOD high-limb (z[3]!=0) returned (%d, %d), gasUsed=%d, hex=%s\n",
		r1.Uint64(), r2.Uint64(), mmOut.gasUsed, hex.EncodeToString(mmOut.ret))

	fmt.Println("=== 6. Erigon DeriveListRoot listIndex RLP-key order & embedded <32B nodes vs Geth StackTrie ===")
	erigonListIndex := func(pos, size int) int {
		zeroPos := size - 1
		if 127 < zeroPos {
			zeroPos = 127
		}
		switch {
		case pos < zeroPos:
			return pos + 1
		case pos == zeroPos:
			return 0
		}
		return pos
	}
	for _, size := range []int{0, 1, 2, 16, 127, 128, 129, 255, 256, 300} {
		// Verify strict lexicographic order of RLP(erigonListIndex(pos, size)) and bijection on [0, size).
		seen := make([]bool, size)
		var prevKey []byte
		stOrdered := trie.NewStackTrie(nil)
		vals := make([][]byte, size)
		for i := 0; i < size; i++ {
			// Short 1-byte values for even indices (embedded <32B nodes), 40-byte values for odd > 200.
			if i%2 == 0 || size <= 16 {
				vals[i] = []byte{byte(i)}
			} else {
				vals[i] = bytes.Repeat([]byte{byte(i)}, 40)
			}
		}
		for pos := 0; pos < size; pos++ {
			idx := erigonListIndex(pos, size)
			if idx < 0 || idx >= size || seen[idx] {
				fail("listIndex(%d, %d) = %d invalid or duplicate", pos, size, idx)
			}
			seen[idx] = true
			k, err := rlp.EncodeToBytes(uint(idx))
			if err != nil {
				fail("rlp encode %d: %v", idx, err)
			}
			if prevKey != nil && bytes.Compare(prevKey, k) >= 0 {
				fail("listIndex non-monotonic at size=%d pos=%d: prev=%x cur=%x", size, pos, prevKey, k)
			}
			prevKey = k
			if err := stOrdered.Update(k, vals[idx]); err != nil {
				fail("StackTrie.Update(size=%d, idx=%d): %v", size, idx, err)
			}
		}
		gotRoot := stOrdered.Hash()
		wantRoot := types.DeriveSha(byteSliceList(vals), trie.NewStackTrie(nil))
		if gotRoot != wantRoot {
			fail("DeriveListRoot mismatch at size=%d: ordered=%s deriveSha=%s", size, gotRoot.Hex(), wantRoot.Hex())
		}
	}
	fmt.Println("PASS: Erigon listIndex order strictly lexicographic and root-identical to Geth types.DeriveSha for sizes {0,1,2,16,127,128,129,255,256,300}")
	fmt.Println("ALL PROBE CHECKS PASSED")
}

type byteSliceList [][]byte

func (b byteSliceList) Len() int { return len(b) }
func (b byteSliceList) EncodeIndex(i int, w *bytes.Buffer) {
	w.Write(b[i])
}
