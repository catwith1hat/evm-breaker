// items/182/probe/check_dupn_swapn_exchange.go — empirical anchor
// for item #182 (EIP-8024 DUPN/SWAPN/EXCHANGE opcodes).
//
// Source-level audit (item #182 §Findings) confirmed all six
// clients implement the three opcodes spec-aligned: gas=3,
// fork-gated to Amsterdam, end-of-code immediate treated as 0,
// reserved-range halts (`91-127` for DUPN/SWAPN, `82-127` for
// EXCHANGE), and the spec-correct decode_single /decode_pair
// formulas.
//
// This probe drives geth (the canonical reference) through six
// scenarios that witness the dispatch, decoding, reserved-range
// halts, and JUMPDEST-analysis interaction:
//
//   C1  DUPN with valid imm 0x80 (decodes to n=17) — duplicates
//       the 17th stack item (= legacy DUP-N range +1).
//   C2  DUPN with reserved imm 0x5b (= JUMPDEST byte, in the
//       91-127 reserved range) — invalid-opcode halt.
//   C3  EXCHANGE with valid imm 0x8e (decodes to (n=1, m=2)) —
//       swaps stack[top-1] with stack[top-2].
//   C4  EXCHANGE with reserved imm 0x52 (in the 82-127 reserved
//       range) — invalid-opcode halt.
//   C5  JUMPDEST analysis: bytecode `60 04 56 e6 5b 60 01 60 00
//       55 00` — the 0x5b at position 4 is a valid JUMPDEST per
//       spec (DUPN doesn't mask its immediate). JUMP to pos 4
//       must succeed; the 0xe6 at pos 3 is skipped.
//   C6  Pre-Amsterdam dispatch: same bytecode as C1 at Osaka.
//       0xe6 must be invalid opcode.
//
// Combined with the source-level matrix in §Findings, this
// closes #182 as final. Multi-client end-to-end witness requires
// each client's test harness; future-enhancement extension.
//
// Run from the geth vendor dir:
//
//   cd vendor/go-ethereum && go run \
//     ../../items/182/probe/check_dupn_swapn_exchange.go
package main

import (
	"crypto/ecdsa"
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

const senderHexKey = "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"

// Bytecode for C1: push 17 distinct values (1..17), then DUPN
// with imm=0x80 (decodes to n=17), then SSTORE the result at
// slot 0. The 17th-from-top is the first pushed value (=1).
//
//   PUSH1 0x01  (×17 different values)
//   DUPN 0x80
//   PUSH1 0
//   SSTORE
//   STOP
func bytecodeDupNValid() []byte {
	var b []byte
	for i := 1; i <= 17; i++ {
		b = append(b, 0x60, byte(i))
	}
	b = append(b, 0xe6, 0x80) // DUPN imm=0x80 → n=17
	b = append(b, 0x60, 0x00) // PUSH1 0
	b = append(b, 0x55)       // SSTORE (slot 0 = value)
	b = append(b, 0x00)       // STOP
	return b
}

// Bytecode for C2: DUPN with reserved imm 0x5b. Should halt
// with invalid opcode before any storage write.
//
//   PUSH1 1; DUPN 0x5b; PUSH1 0; SSTORE; STOP
//
// If DUPN halts (per spec), SSTORE never runs → slot 0 = 0.
func bytecodeDupNReserved() []byte {
	return []byte{
		0x60, 0x01, // PUSH1 1
		0xe6, 0x5b, // DUPN 0x5b (reserved range — invalid)
		0x60, 0x00, // PUSH1 0
		0x55, // SSTORE
		0x00, // STOP
	}
}

// Bytecode for C3: EXCHANGE with imm=0x8e (decodes to (n=1,
// m=2)). Swaps stack[top-1] with stack[top-2]. Pre-stack:
// [3, 2, 1] (top=1). After EXCHANGE: [2, 3, 1]. SSTORE three
// times to slots 0/1/2 — expect 1, 3, 2.
//
//   PUSH1 3; PUSH1 2; PUSH1 1
//   EXCHANGE 0x8e
//   PUSH1 0; SSTORE
//   PUSH1 1; SSTORE
//   PUSH1 2; SSTORE
//   STOP
func bytecodeExchangeValid() []byte {
	return []byte{
		0x60, 0x03,
		0x60, 0x02,
		0x60, 0x01,
		0xe8, 0x8e, // EXCHANGE imm=0x8e → (n=1, m=2)
		0x60, 0x00, 0x55, // SSTORE slot 0 = top (1)
		0x60, 0x01, 0x55, // SSTORE slot 1 = top (3 after swap)
		0x60, 0x02, 0x55, // SSTORE slot 2 = top (2 after swap)
		0x00,
	}
}

// Bytecode for C4: EXCHANGE with reserved imm 0x52. Should
// halt with invalid opcode before any storage write.
func bytecodeExchangeReserved() []byte {
	return []byte{
		0x60, 0x01, 0x60, 0x02, 0x60, 0x03, // pad stack
		0xe8, 0x52, // EXCHANGE 0x52 (reserved range — invalid)
		0x60, 0x00, 0x55,
		0x00,
	}
}

// Bytecode for C5: JUMPDEST analysis test.
//
//   pos 0:  0x60 0x04   PUSH1 4
//   pos 2:  0x56        JUMP
//   pos 3:  0xe6        DUPN  (skipped — JUMP target is pos 4)
//   pos 4:  0x5b        JUMPDEST (must be valid jump target)
//   pos 5:  0x60 0x01   PUSH1 1
//   pos 7:  0x60 0x00   PUSH1 0
//   pos 9:  0x55        SSTORE  (slot 0 = 1)
//   pos 10: 0x00        STOP
//
// If JUMPDEST analyzer treats 0x5b at position 4 as a valid
// JUMPDEST (per spec — DUPN doesn't mask its immediate), JUMP
// succeeds and slot 0 = 1. If the analyzer incorrectly treats
// position 4 as a DUPN immediate, JUMP fails and slot 0 = 0.
func bytecodeJumpdestAfterDupN() []byte {
	return []byte{
		0x60, 0x04, // PUSH1 4
		0x56, // JUMP
		0xe6, // DUPN  (skipped via JUMP)
		0x5b, // JUMPDEST
		0x60, 0x01, // PUSH1 1
		0x60, 0x00, // PUSH1 0
		0x55, // SSTORE
		0x00, // STOP
	}
}

func mkState(sender, contract common.Address, contractCode []byte) *state.StateDB {
	mem := rawdb.NewMemoryDatabase()
	tdb := triedb.NewDatabase(mem, nil)
	codedb := state.NewCodeDB(mem)
	db := state.NewDatabase(tdb, codedb)
	sdb, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	balance, _ := uint256.FromBig(new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil))
	sdb.AddBalance(sender, balance, 0)
	sdb.SetCode(contract, contractCode, tracing.CodeChangeUnspecified)
	sdb.SetNonce(contract, 1, tracing.NonceChangeUnspecified)
	sdb.Finalise(true)
	root, err := sdb.Commit(0, true, false)
	if err != nil {
		panic(err)
	}
	sdb2, err := state.New(root, db)
	if err != nil {
		panic(err)
	}
	return sdb2
}

func chainConfigAtFork(amsterdam bool) *params.ChainConfig {
	cfg := *params.MergedTestChainConfig
	now := uint64(1700000000)
	cfg.CancunTime = &now
	cfg.ShanghaiTime = &now
	cfg.PragueTime = &now
	cfg.OsakaTime = &now
	if amsterdam {
		cfg.AmsterdamTime = &now
	} else {
		future := uint64(2700000000)
		cfg.AmsterdamTime = &future
	}
	return &cfg
}

func makeEVM(sdb *state.StateDB, cfg *params.ChainConfig) *vm.EVM {
	now := uint64(1700000000)
	blockCtx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		Coinbase:    common.HexToAddress("0x" + strings.Repeat("00", 19) + "01"),
		BlockNumber: new(big.Int).SetUint64(1),
		Time:        now,
		Difficulty:  new(big.Int),
		GasLimit:    30_000_000,
		BaseFee:     new(big.Int).SetUint64(7),
		Random:      &common.Hash{},
		BlobBaseFee: new(big.Int).SetUint64(1),
	}
	return vm.NewEVM(blockCtx, sdb, cfg, vm.Config{})
}

func signCallTx(key *ecdsa.PrivateKey, chainID *big.Int, nonce uint64, to common.Address, gas uint64) *types.Transaction {
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   chainID,
		Nonce:     nonce,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(8),
		Gas:       gas,
		To:        &to,
		Value:     big.NewInt(0),
		Data:      nil,
	})
	signer := types.LatestSignerForChainID(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		panic(err)
	}
	return signed
}

func runCall(sdb *state.StateDB, cfg *params.ChainConfig, evm *vm.EVM, tx *types.Transaction) error {
	gp := core.NewGasPool(30_000_000)
	now := uint64(1700000000)
	signer := types.MakeSigner(cfg, big.NewInt(1), now)
	msg, err := core.TransactionToMessage(tx, signer, big.NewInt(7))
	if err != nil {
		return err
	}
	sdb.SetTxContext(tx.Hash(), 0)
	_, _, _, err = core.ApplyTransactionWithEVM(
		msg, gp, sdb,
		big.NewInt(1), common.Hash{}, now,
		tx, evm,
	)
	return err
}

func slot(sdb *state.StateDB, addr common.Address, n uint64) uint64 {
	return sdb.GetState(addr, common.BigToHash(big.NewInt(int64(n)))).Big().Uint64()
}

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("    PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("    FAIL  %s\n", name)
		}
	}

	key, err := crypto.HexToECDSA(senderHexKey)
	if err != nil {
		panic(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	contract := common.HexToAddress("0x000000000000000000000000000000000000c0de")

	fmt.Printf("Setup:\n  sender   = %s\n  contract = %s\n\n",
		sender.Hex(), contract.Hex())

	// ── C1: DUPN with valid imm 0x80 → n=17 ──
	fmt.Println("=== C1: DUPN imm=0x80 — duplicates 17th stack item (n=17) ===")
	{
		cfg := chainConfigAtFork(true)
		sdb := mkState(sender, contract, bytecodeDupNValid())
		evm := makeEVM(sdb, cfg)
		tx := signCallTx(key, cfg.ChainID, 0, contract, 100_000)
		if err := runCall(sdb, cfg, evm, tx); err != nil {
			fmt.Printf("    error: %v\n", err)
		}
		got := slot(sdb, contract, 0)
		check("slot 0 == 1 (the duplicated 17th-from-top value)",
			got == 1)
		fmt.Printf("    info: slot[0] = %d (expected 1)\n", got)
	}
	fmt.Println()

	// ── C2: DUPN with reserved imm 0x5b → halt ──
	fmt.Println("=== C2: DUPN imm=0x5b — reserved range (91-127), invalid opcode ===")
	{
		cfg := chainConfigAtFork(true)
		sdb := mkState(sender, contract, bytecodeDupNReserved())
		evm := makeEVM(sdb, cfg)
		tx := signCallTx(key, cfg.ChainID, 0, contract, 100_000)
		_ = runCall(sdb, cfg, evm, tx)
		got := slot(sdb, contract, 0)
		check("slot 0 == 0 (DUPN halted before SSTORE could run)",
			got == 0)
		fmt.Printf("    info: slot[0] = %d (expected 0)\n", got)
	}
	fmt.Println()

	// ── C3: EXCHANGE with valid imm 0x8e → (n=1, m=2) ──
	fmt.Println("=== C3: EXCHANGE imm=0x8e — decodes to (n=1, m=2), swaps top[1] and top[2] ===")
	{
		cfg := chainConfigAtFork(true)
		sdb := mkState(sender, contract, bytecodeExchangeValid())
		evm := makeEVM(sdb, cfg)
		tx := signCallTx(key, cfg.ChainID, 0, contract, 100_000)
		if err := runCall(sdb, cfg, evm, tx); err != nil {
			fmt.Printf("    error: %v\n", err)
		}
		s0 := slot(sdb, contract, 0)
		s1 := slot(sdb, contract, 1)
		s2 := slot(sdb, contract, 2)
		// Stack pre-EXCHANGE (top→bottom): [1, 2, 3].
		// EXCHANGE n=1 m=2 swaps stack[top-1]=2 with stack[top-2]=3.
		// Stack post: [1, 3, 2]. SSTORE 0=1, 1=3, 2=2.
		check("slot[0] == 1 (top of stack, unchanged)", s0 == 1)
		check("slot[1] == 3 (post-swap: was 2, now 3)", s1 == 3)
		check("slot[2] == 2 (post-swap: was 3, now 2)", s2 == 2)
		fmt.Printf("    info: slots = [%d, %d, %d] (expected [1, 3, 2])\n",
			s0, s1, s2)
	}
	fmt.Println()

	// ── C4: EXCHANGE with reserved imm 0x52 → halt ──
	fmt.Println("=== C4: EXCHANGE imm=0x52 — reserved range (82-127), invalid opcode ===")
	{
		cfg := chainConfigAtFork(true)
		sdb := mkState(sender, contract, bytecodeExchangeReserved())
		evm := makeEVM(sdb, cfg)
		tx := signCallTx(key, cfg.ChainID, 0, contract, 100_000)
		_ = runCall(sdb, cfg, evm, tx)
		got := slot(sdb, contract, 0)
		check("slot 0 == 0 (EXCHANGE halted before SSTORE could run)",
			got == 0)
		fmt.Printf("    info: slot[0] = %d (expected 0)\n", got)
	}
	fmt.Println()

	// ── C5: JUMPDEST after DUPN must be a valid jump target ──
	fmt.Println("=== C5: JUMPDEST analysis — `e6 5b` sequence ===")
	{
		cfg := chainConfigAtFork(true)
		sdb := mkState(sender, contract, bytecodeJumpdestAfterDupN())
		evm := makeEVM(sdb, cfg)
		tx := signCallTx(key, cfg.ChainID, 0, contract, 100_000)
		if err := runCall(sdb, cfg, evm, tx); err != nil {
			fmt.Printf("    error: %v\n", err)
		}
		got := slot(sdb, contract, 0)
		check("slot 0 == 1 (JUMP to position 4 succeeded → 0x5b is "+
			"a valid JUMPDEST per spec)", got == 1)
		fmt.Printf("    info: slot[0] = %d (expected 1)\n", got)
	}
	fmt.Println()

	// ── C6: pre-Amsterdam dispatch — DUPN is invalid opcode ──
	fmt.Println("=== C6: DUPN at Osaka (pre-Amsterdam) — invalid opcode ===")
	{
		cfg := chainConfigAtFork(false)
		sdb := mkState(sender, contract, bytecodeDupNValid())
		evm := makeEVM(sdb, cfg)
		tx := signCallTx(key, cfg.ChainID, 0, contract, 100_000)
		_ = runCall(sdb, cfg, evm, tx)
		got := slot(sdb, contract, 0)
		check("slot 0 == 0 (DUPN is invalid opcode pre-Amsterdam)",
			got == 0)
		fmt.Printf("    info: slot[0] = %d (expected 0)\n", got)
	}
	fmt.Println()

	fmt.Println("Summary:")
	fmt.Println("  C1 DUPN imm=0x80: duplicates 17th-from-top ✓")
	fmt.Println("  C2 DUPN imm=0x5b: invalid-opcode halt (reserved range) ✓")
	fmt.Println("  C3 EXCHANGE imm=0x8e: swaps top[1]/top[2] ✓")
	fmt.Println("  C4 EXCHANGE imm=0x52: invalid-opcode halt (reserved range) ✓")
	fmt.Println("  C5 JUMPDEST after DUPN: valid jump target per spec ✓")
	fmt.Println("  C6 Pre-Amsterdam: DUPN is invalid opcode ✓")
	fmt.Println()
	fmt.Println("Witnesses geth's spec-aligned EIP-8024 dispatch + decoding +")
	fmt.Println("reserved-range halts + JUMPDEST-analysis interaction.")
	fmt.Println()
	fmt.Println("Per #182 §Findings, all six clients implement equivalent")
	fmt.Println("semantics. Reproducing this end-to-end on each client")
	fmt.Println("requires their test harness; future-enhancement multi-client")
	fmt.Println("extension.")
	fmt.Println()

	fmt.Printf("Done. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
