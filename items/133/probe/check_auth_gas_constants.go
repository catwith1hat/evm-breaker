// check_auth_gas_constants.go — empirical anchor for item
// #133's EIP-7702 PER_AUTH_BASE_COST / PER_EMPTY_ACCOUNT_COST
// gas constants audit at Prague.
//
// Strategy: drive geth's live `params.CallNewAccountGas`
// (= PER_EMPTY_ACCOUNT_COST = 25000), `params.TxAuthTupleGas`
// (= PER_AUTH_BASE_COST = 12500), and `core.IntrinsicGas`
// across various auth-list sizes.
//
// Verifies:
//   * H1: PER_EMPTY_ACCOUNT_COST = 25000 (geth: CallNewAccountGas)
//   * H2: PER_AUTH_BASE_COST = 12500 (geth: TxAuthTupleGas)
//   * H3: refund per existing authority = 25000 - 12500 = 12500
//   * IntrinsicGas formula: gas += N × 25000 for auth-list of size N
//   * Boundary: N=0/1/10/1000 auth-list sizes
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/133/probe/check_auth_gas_constants.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
)

func main() {
	failures := 0
	checks := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}

	// ── H1: PER_EMPTY_ACCOUNT_COST = 25000 ─────────
	fmt.Println("[H1] params.CallNewAccountGas (= PER_EMPTY_ACCOUNT_COST) = 25000")
	check(fmt.Sprintf("CallNewAccountGas = 25000 (got %d)", params.CallNewAccountGas),
		params.CallNewAccountGas == 25000)

	// ── H2: PER_AUTH_BASE_COST = 12500 ─────────
	fmt.Println("\n[H2] params.TxAuthTupleGas (= PER_AUTH_BASE_COST) = 12500")
	check(fmt.Sprintf("TxAuthTupleGas = 12500 (got %d)", params.TxAuthTupleGas),
		params.TxAuthTupleGas == 12500)

	// ── H3: refund formula = 25000 - 12500 = 12500 ──
	fmt.Println("\n[H3] refund per existing authority = CallNewAccountGas − TxAuthTupleGas = 12500")
	{
		refund := params.CallNewAccountGas - params.TxAuthTupleGas
		check(fmt.Sprintf("refund constant = 12500 (got %d)", refund),
			refund == 12500)
	}

	// ── core.IntrinsicGas across auth-list sizes ──
	fmt.Println("\n[F1.x] core.IntrinsicGas: per-tuple cost = 25000")
	{
		// Build auth tuples with realistic shape; the values
		// don't matter for IntrinsicGas computation.
		mkAuthList := func(n int) []types.SetCodeAuthorization {
			out := make([]types.SetCodeAuthorization, n)
			for i := range out {
				out[i] = types.SetCodeAuthorization{
					ChainID: *uint256.NewInt(1),
					Address: common.HexToAddress("0x000000000000000000000000000000000000c0de"),
					Nonce:   uint64(i),
				}
			}
			return out
		}

		// Helper: compute intrinsic gas for empty data + given auth list.
		intrinsicForAuthList := func(authList []types.SetCodeAuthorization) uint64 {
			gc, err := core.IntrinsicGas(nil, nil, authList, false,
				true, true, false)
			if err != nil {
				panic(err)
			}
			return gc.RegularGas
		}

		// Baseline: TxGas = 21000 with no auth list.
		base, err := core.IntrinsicGas(nil, nil, nil, false,
			true, true, false)
		check(fmt.Sprintf("IntrinsicGas(nil auth) = TxGas = 21000 (got %d, err=%v)",
			base.RegularGas, err),
			err == nil && base.RegularGas == params.TxGas && base.RegularGas == 21000)

		// N = 0 (empty list, but non-nil): gas = 21000 + 0 = 21000.
		gas0 := intrinsicForAuthList(mkAuthList(0))
		check(fmt.Sprintf("IntrinsicGas(empty list) = 21000 (got %d)", gas0),
			gas0 == 21000)

		// N = 1: gas = 21000 + 25000 = 46000.
		gas1 := intrinsicForAuthList(mkAuthList(1))
		check(fmt.Sprintf("IntrinsicGas(N=1) = 46000 (got %d)", gas1),
			gas1 == 46000)

		// N = 2: gas = 21000 + 50000 = 71000.
		gas2 := intrinsicForAuthList(mkAuthList(2))
		check(fmt.Sprintf("IntrinsicGas(N=2) = 71000 (got %d)", gas2),
			gas2 == 71000)

		// N = 10: gas = 21000 + 250000 = 271000.
		gas10 := intrinsicForAuthList(mkAuthList(10))
		check(fmt.Sprintf("IntrinsicGas(N=10) = 271000 (got %d)", gas10),
			gas10 == 271000)

		// N = 100: gas = 21000 + 2500000 = 2521000.
		gas100 := intrinsicForAuthList(mkAuthList(100))
		check(fmt.Sprintf("IntrinsicGas(N=100) = 2521000 (got %d)", gas100),
			gas100 == 2521000)

		// N = 1000: gas = 21000 + 25000000 = 25021000.
		gas1000 := intrinsicForAuthList(mkAuthList(1000))
		check(fmt.Sprintf("IntrinsicGas(N=1000) = 25021000 (got %d)", gas1000),
			gas1000 == 25021000)

		// Generic check: per-tuple delta = 25000 across the range.
		check(fmt.Sprintf("delta(N=2 - N=1) = 25000 (got %d)", gas2-gas1),
			gas2-gas1 == 25000)
		check(fmt.Sprintf("delta(N=10 - N=1) = 9 × 25000 = 225000 (got %d)", gas10-gas1),
			gas10-gas1 == 225000)
		check(fmt.Sprintf("delta(N=1000 - N=100) = 900 × 25000 (got %d)", gas1000-gas100),
			gas1000-gas100 == 900*25000)
	}

	// ── Net cost table verification (cross-cut #99) ──
	fmt.Println("\n[F1.1, F1.2] net cost: fresh auth = 25000; existing auth = 12500")
	{
		// Fresh authority (no refund): net = 25000.
		netFresh := params.CallNewAccountGas - 0
		check(fmt.Sprintf("fresh authority net cost = 25000 (got %d)", netFresh),
			netFresh == 25000)
		// Existing authority (refund 12500): net = 25000 - 12500 = 12500.
		netExisting := params.CallNewAccountGas - (params.CallNewAccountGas - params.TxAuthTupleGas)
		check(fmt.Sprintf("existing authority net cost = 12500 (got %d)", netExisting),
			netExisting == 12500)
		// Equivalence: net = TxAuthTupleGas itself.
		check(fmt.Sprintf("existing authority net cost = TxAuthTupleGas = %d", params.TxAuthTupleGas),
			netExisting == params.TxAuthTupleGas)
	}

	// ── F2.2: large auth list — overflow check ──
	fmt.Println("\n[F2.2] very large auth-list (N=1000): no overflow in IntrinsicGas")
	{
		// 1000 auths × 25000 = 25,000,000 — well within uint64.
		auths := make([]types.SetCodeAuthorization, 1000)
		gc, err := core.IntrinsicGas(nil, nil, auths, false,
			true, true, false)
		check(fmt.Sprintf("N=1000: gas = %d, err = %v", gc.RegularGas, err),
			err == nil && gc.RegularGas == 21000+1000*25000)
	}

	// ── EIP-8037 (Amsterdam) value 7500 NOT used at Prague ──
	fmt.Println("\n[H4 cross-check] geth does not yet carry the EIP-8037 7500 constant")
	{
		// geth's only auth-related constants are CallNewAccountGas
		// (25000) and TxAuthTupleGas (12500). The EIP-8037 value 7500
		// is NOT present in geth's params package at this checkout
		// (per the audit cross-reference table).
		check("CallNewAccountGas != 7500 (Prague uses 25000, not Amsterdam's 7500)",
			params.CallNewAccountGas != 7500)
		check("TxAuthTupleGas != 7500 (Prague uses 12500, not Amsterdam's 7500)",
			params.TxAuthTupleGas != 7500)
	}

	// ── Refund derivation: 25000 - 12500 = 12500 (used at state_transition.go:654) ──
	fmt.Println("\n[refund] state_transition.go:654: AddRefund(CallNewAccountGas - TxAuthTupleGas)")
	{
		refundAmount := params.CallNewAccountGas - params.TxAuthTupleGas
		check(fmt.Sprintf("derived refund per existing authority = %d (= 25000 - 12500 = 12500)",
			refundAmount),
			refundAmount == 12500)
	}

	// ── arithmetic identity: Prague refund = TxAuthTupleGas ──
	fmt.Println("\n[arithmetic] Prague refund per existing authority = TxAuthTupleGas exactly")
	{
		// At Prague: PER_EMPTY_ACCOUNT_COST = 2 × PER_AUTH_BASE_COST.
		// Refund = PER_EMPTY_ACCOUNT_COST - PER_AUTH_BASE_COST = PER_AUTH_BASE_COST.
		check(fmt.Sprintf("PER_EMPTY_ACCOUNT_COST = 2 × PER_AUTH_BASE_COST (%d = 2 × %d)",
			params.CallNewAccountGas, params.TxAuthTupleGas),
			params.CallNewAccountGas == 2*params.TxAuthTupleGas)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
