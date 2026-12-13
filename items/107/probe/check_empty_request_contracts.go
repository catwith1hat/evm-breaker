//go:build ignore

// check_empty_request_contracts.go — live geth probe for item #107.
//
// Calls go-ethereum's actual core.ProcessWithdrawalQueue,
// core.ProcessConsolidationQueue, core.ProcessBuilderDepositQueue,
// core.ProcessBuilderExitQueue, and core.PostExecution against in-memory
// StateDBs to confirm that geth v1.17.11-40 now strictly rejects empty code
// (as well as reverts/halts) on all four request system contracts while
// forwarding non-aligned return bytes opaquely.
//
// Run from repo root:
//   (cd vendor/go-ethereum && go run ../../items/107/probe/check_empty_request_contracts.go)
package main

import (
	"context"
	"encoding/hex"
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
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

type requestContract struct {
	name    string
	reqType byte
	addr    common.Address
	call    func(*[][]byte, params.Rules, *vm.EVM, uint32, *bal.ConstructionBlockAccessList) error
}

var contracts = []requestContract{
	{"EIP-7002 WithdrawalQueue (0x01)", 0x01, params.WithdrawalQueueAddress, core.ProcessWithdrawalQueue},
	{"EIP-7251 ConsolidationQueue (0x02)", 0x02, params.ConsolidationQueueAddress, core.ProcessConsolidationQueue},
	{"EIP-8282 BuilderDeposit (0x03)", 0x03, params.BuilderDepositAddress, core.ProcessBuilderDepositQueue},
	{"EIP-8282 BuilderExit (0x04)", 0x04, params.BuilderExitAddress, core.ProcessBuilderExitQueue},
}

func amsterdamConfig() *params.ChainConfig {
	cfg := *params.AllDevChainProtocolChanges
	cfg.BogotaTime = nil
	return &cfg
}

func newEVM(cfg *params.ChainConfig, statedb *state.StateDB) *vm.EVM {
	blockCtx := vm.BlockContext{
		CanTransfer: core.CanTransfer,
		Transfer:    core.Transfer,
		GetHash:     func(uint64) common.Hash { return common.Hash{} },
		Coinbase:    common.Address{0xc0},
		BlockNumber: big.NewInt(1),
		Time:        12,
		Difficulty:  big.NewInt(0),
		GasLimit:    30_000_000,
		BaseFee:     big.NewInt(1),
		BlobBaseFee: big.NewInt(1),
		Random:      &common.Hash{},
	}
	return vm.NewEVM(blockCtx, statedb, cfg, vm.Config{})
}

func freshState() *state.StateDB {
	sdb, err := state.New(common.Hash{}, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return sdb
}

// returnNZeroBytes builds EVM bytecode: PUSH1 n; PUSH0; RETURN (returns n zero bytes).
func returnNZeroBytes(n byte) []byte {
	return []byte{0x60, n, 0x5f, 0xf3}
}

func main() {
	cfg := amsterdamConfig()
	num := big.NewInt(1)
	const blockTime uint64 = 12
	rules := cfg.Rules(num, true, blockTime)
	failures := 0

	fmt.Println("=== Item #107 Go Probe: geth request system call checks (Prague + Amsterdam) ===")
	fmt.Printf("Rules: IsPrague=%v IsOsaka=%v IsAmsterdam=%v IsBogota=%v\n\n",
		rules.IsPrague, rules.IsOsaka, rules.IsAmsterdam, rules.IsBogota)

	// 1. Empty code (absent account) — all 4 contracts must REJECT.
	fmt.Println("[1] Empty code (absent account) per-contract direct call:")
	for _, c := range contracts {
		sdb := freshState()
		evm := newEVM(cfg, sdb)
		var reqs [][]byte
		b := bal.NewConstructionBlockAccessList()
		err := c.call(&reqs, rules, evm, 1, b)
		if err == nil || !strings.Contains(err.Error(), "empty system contract") {
			fmt.Printf("  FAIL %-36s addr=%s err=%v\n", c.name, c.addr.Hex(), err)
			failures++
		} else {
			fmt.Printf("  PASS %-36s addr=%s REJECTED: %v\n", c.name, c.addr.Hex(), err)
		}
	}
	fmt.Println()

	// 2. Empty code (balance-only EOA, balance=1 wei, codeSize=0) — all 4 must REJECT.
	fmt.Println("[2] Empty code (balance-only account, balance=1 wei, codeSize=0):")
	for _, c := range contracts {
		sdb := freshState()
		sdb.AddBalance(c.addr, uint256.NewInt(1), tracing.BalanceChangeUnspecified)
		evm := newEVM(cfg, sdb)
		var reqs [][]byte
		b := bal.NewConstructionBlockAccessList()
		err := c.call(&reqs, rules, evm, 1, b)
		if err == nil || !strings.Contains(err.Error(), "empty system contract") {
			fmt.Printf("  FAIL %-36s addr=%s err=%v\n", c.name, c.addr.Hex(), err)
			failures++
		} else {
			fmt.Printf("  PASS %-36s addr=%s REJECTED: %v\n", c.name, c.addr.Hex(), err)
		}
	}
	fmt.Println()

	// 3. PostExecution end-to-end: omit exactly 1 of the 4 contracts at a time.
	fmt.Println("[3] core.PostExecution with 3-of-4 deployed (omitting each contract in turn):")
	for omitIdx, omitted := range contracts {
		sdb := freshState()
		for i, c := range contracts {
			if i == omitIdx {
				continue
			}
			sdb.SetCode(c.addr, []byte{0x00}, tracing.CodeChangeUnspecified) // STOP
		}
		evm := newEVM(cfg, sdb)
		_, _, err := core.PostExecution(context.Background(), cfg, num, blockTime, nil, nil, evm, 1)
		if err == nil || !strings.Contains(err.Error(), "empty system contract") {
			fmt.Printf("  FAIL omit %-36s err=%v\n", omitted.name, err)
			failures++
		} else {
			fmt.Printf("  PASS omit %-36s REJECTED: %v\n", omitted.name, err)
		}
	}
	fmt.Println()

	// 4. Positive control: all 4 deployed with STOP (0x00) -> PostExecution succeeds with EmptyRequestsHash.
	fmt.Println("[4] Positive control (all 4 contracts deployed with STOP 0x00):")
	{
		sdb := freshState()
		for _, c := range contracts {
			sdb.SetCode(c.addr, []byte{0x00}, tracing.CodeChangeUnspecified)
		}
		evm := newEVM(cfg, sdb)
		reqs, _, err := core.PostExecution(context.Background(), cfg, num, blockTime, nil, nil, evm, 1)
		hash := types.CalcRequestsHash(reqs)
		if err != nil || len(reqs) != 0 || hash != types.EmptyRequestsHash {
			fmt.Printf("  FAIL err=%v len(reqs)=%d hash=%s\n", err, len(reqs), hash.Hex())
			failures++
		} else {
			fmt.Printf("  PASS ACCEPTED len(reqs)=%d requestsHash=%s (matches EmptyRequestsHash)\n",
				len(reqs), hash.Hex())
		}
	}
	fmt.Println()

	// 5. Strict revert & INVALID halt rejection (H4) across all 4 contracts.
	fmt.Println("[5] Strict REVERT (0x5f5ffd) and INVALID (0xfe) rejection (H4):")
	for _, caseSpec := range []struct {
		label string
		code  []byte
	}{
		{"REVERT", []byte{0x5f, 0x5f, 0xfd}},
		{"INVALID", []byte{0xfe}},
	} {
		for _, c := range contracts {
			sdb := freshState()
			sdb.SetCode(c.addr, caseSpec.code, tracing.CodeChangeUnspecified)
			evm := newEVM(cfg, sdb)
			var reqs [][]byte
			b := bal.NewConstructionBlockAccessList()
			err := c.call(&reqs, rules, evm, 1, b)
			if err == nil {
				fmt.Printf("  FAIL %-7s %-36s accepted unexpectedly\n", caseSpec.label, c.name)
				failures++
			} else {
				fmt.Printf("  PASS %-7s %-36s REJECTED: %v\n", caseSpec.label, c.name, err)
			}
		}
	}
	fmt.Println()

	// 6. Opaque non-aligned output forwarding (H5): 75B on 7002 (vs 76B), 183B on 8282 deposit (vs 184B).
	fmt.Println("[6] Opaque non-aligned return forwarding (H5):")
	{
		sdb := freshState()
		sdb.SetCode(params.WithdrawalQueueAddress, returnNZeroBytes(75), tracing.CodeChangeUnspecified)
		sdb.SetCode(params.ConsolidationQueueAddress, []byte{0x00}, tracing.CodeChangeUnspecified)
		sdb.SetCode(params.BuilderDepositAddress, returnNZeroBytes(183), tracing.CodeChangeUnspecified)
		sdb.SetCode(params.BuilderExitAddress, returnNZeroBytes(67), tracing.CodeChangeUnspecified)
		evm := newEVM(cfg, sdb)
		reqs, _, err := core.PostExecution(context.Background(), cfg, num, blockTime, nil, nil, evm, 1)
		if err != nil || len(reqs) != 3 ||
			reqs[0][0] != 0x01 || len(reqs[0]) != 76 ||
			reqs[1][0] != 0x03 || len(reqs[1]) != 184 ||
			reqs[2][0] != 0x04 || len(reqs[2]) != 68 {
			fmt.Printf("  FAIL err=%v len(reqs)=%d\n", err, len(reqs))
			failures++
		} else {
			hash := types.CalcRequestsHash(reqs)
			fmt.Printf("  PASS ACCEPTED opaque non-aligned outputs:\n")
			for _, r := range reqs {
				fmt.Printf("       type=0x%02x payloadLen=%d totalLen=%d prefix=%s...\n",
					r[0], len(r)-1, len(r), hex.EncodeToString(r[:4]))
			}
			fmt.Printf("       requestsHash=%s\n", hash.Hex())
		}
	}
	fmt.Println()

	if failures > 0 {
		fmt.Printf("RESULT: FAILED (%d failure(s))\n", failures)
		os.Exit(1)
	}
	fmt.Println("RESULT: ALL CHECKS PASSED (geth strictly enforces empty-code & revert/halt checks on 7002/7251/8282)")
}
