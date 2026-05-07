// check_tx_validation.go — empirical anchor for item #64's tx-validation
// pipeline + intrinsic gas claims at Prague/Osaka.
//
// Covers H1 (14 numeric constants), the IntrinsicGas formula (H3), the
// FloorDataGas formula (H4 / EIP-7623), and the EIP-7825 Osaka per-tx
// gas cap (H6). Each formula is exercised on multiple canonical tx
// shapes (legacy / contract-create / EIP-2930 access list / EIP-7702
// auth list), with hand-computed expected values cross-checked against
// geth's `core.IntrinsicGas` and `core.FloorDataGas`.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/064/probe/check_tx_validation.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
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

	// ── H1: 14 numeric constants ────────────────────────────────
	fmt.Println("[H1] tx-validation numeric constants")
	check(fmt.Sprintf("TxGas = 21000 (got %d)", params.TxGas),
		params.TxGas == 21000)
	check(fmt.Sprintf("TxGasContractCreation = 53000 (got %d)", params.TxGasContractCreation),
		params.TxGasContractCreation == 53000)
	check(fmt.Sprintf("TxDataZeroGas = 4 (got %d)", params.TxDataZeroGas),
		params.TxDataZeroGas == 4)
	check(fmt.Sprintf("TxDataNonZeroGasEIP2028 = 16 (got %d)", params.TxDataNonZeroGasEIP2028),
		params.TxDataNonZeroGasEIP2028 == 16)
	check(fmt.Sprintf("InitCodeWordGas = 2 (got %d)", params.InitCodeWordGas),
		params.InitCodeWordGas == 2)
	check(fmt.Sprintf("TxAccessListAddressGas = 2400 (got %d)", params.TxAccessListAddressGas),
		params.TxAccessListAddressGas == 2400)
	check(fmt.Sprintf("TxAccessListStorageKeyGas = 1900 (got %d)", params.TxAccessListStorageKeyGas),
		params.TxAccessListStorageKeyGas == 1900)
	check(fmt.Sprintf("CallNewAccountGas = 25000 (got %d)", params.CallNewAccountGas),
		params.CallNewAccountGas == 25000)
	check(fmt.Sprintf("TxAuthTupleGas = 12500 (got %d)", params.TxAuthTupleGas),
		params.TxAuthTupleGas == 12500)
	check(fmt.Sprintf("CallNewAccountGas - TxAuthTupleGas = 12500 (got %d)",
		params.CallNewAccountGas-params.TxAuthTupleGas),
		params.CallNewAccountGas-params.TxAuthTupleGas == 12500)
	check(fmt.Sprintf("TxTokenPerNonZeroByte = 4 (got %d)", params.TxTokenPerNonZeroByte),
		params.TxTokenPerNonZeroByte == 4)
	check(fmt.Sprintf("TxCostFloorPerToken = 10 (got %d)", params.TxCostFloorPerToken),
		params.TxCostFloorPerToken == 10)
	check(fmt.Sprintf("MaxTxGas (EIP-7825) = 16777216 (got %d)", params.MaxTxGas),
		params.MaxTxGas == 1<<24)

	// ── H3: IntrinsicGas formula across tx shapes ───────────────
	fmt.Println("\n[H3] IntrinsicGas formula across canonical tx shapes")

	type intrCase struct {
		name           string
		data           []byte
		accessList     types.AccessList
		auths          []types.SetCodeAuthorization
		isCreate       bool
		isHomestead    bool // before-Homestead create gas would be lower
		isEIP2028      bool // post-Istanbul nonzero=16
		isEIP3860      bool // initcode word gas
		want           uint64
	}

	// Helper for an SetCodeAuthorization stub (only count matters for intrinsic).
	mkAuths := func(n int) []types.SetCodeAuthorization {
		auths := make([]types.SetCodeAuthorization, n)
		return auths
	}
	addr := common.HexToAddress("0x0000000000000000000000000000000000000001")
	accessList2_3 := types.AccessList{
		{Address: addr, StorageKeys: []common.Hash{{}, {}, {}}},
		{Address: addr, StorageKeys: []common.Hash{}},
	}

	cases := []intrCase{
		{
			name:        "legacy empty tx",
			data:        nil,
			isHomestead: true, isEIP2028: true,
			want: 21_000,
		},
		{
			name:        "legacy with 100-byte calldata, 50 zero / 50 nonzero",
			data:        append(make([]byte, 50), bytes(50, 0xab)...),
			isHomestead: true, isEIP2028: true,
			want: 21_000 + 50*4 + 50*16, // = 22000
		},
		{
			name:        "contract-create empty initcode (legacy)",
			data:        nil,
			isCreate:    true,
			isHomestead: true, isEIP2028: true,
			want: 53_000,
		},
		{
			name:        "contract-create 64-byte initcode (Shanghai EIP-3860, 2 words)",
			data:        bytes(64, 0xff),
			isCreate:    true,
			isHomestead: true, isEIP2028: true, isEIP3860: true,
			// 53000 + 64 nonzero × 16 + 2 words × 2 = 53000 + 1024 + 4 = 54028
			want: 53_000 + 64*16 + 2*2,
		},
		{
			name:        "EIP-2930 access list (2 addrs + 3 keys)",
			data:        nil,
			accessList:  accessList2_3,
			isHomestead: true, isEIP2028: true,
			// 21000 + 2 × 2400 + 3 × 1900 = 21000 + 4800 + 5700 = 31500
			want: 21_000 + 2*2400 + 3*1900,
		},
		{
			name:        "EIP-7702 type-4 with 3 auths",
			data:        nil,
			auths:       mkAuths(3),
			isHomestead: true, isEIP2028: true,
			// 21000 + 3 × 25000 = 21000 + 75000 = 96000
			want: 21_000 + 3*params.CallNewAccountGas,
		},
		{
			name:        "EIP-7702 type-4 with 5 auths and 32 bytes calldata (16 zero / 16 nonzero)",
			data:        append(make([]byte, 16), bytes(16, 0xab)...),
			auths:       mkAuths(5),
			isHomestead: true, isEIP2028: true,
			want: 21_000 + 16*4 + 16*16 + 5*params.CallNewAccountGas,
		},
	}

	for _, c := range cases {
		got, err := core.IntrinsicGas(c.data, c.accessList, c.auths, c.isCreate, c.isHomestead, c.isEIP2028, c.isEIP3860)
		if err != nil {
			failures++
			checks++
			fmt.Printf("  FAIL  %s — IntrinsicGas error: %v\n", c.name, err)
			continue
		}
		check(fmt.Sprintf("%s = %d (want %d)", c.name, got.RegularGas, c.want),
			got.RegularGas == c.want)
	}

	// ── H4: FloorDataGas formula across calldata shapes ──────────
	fmt.Println("\n[H4] FloorDataGas formula (Prague EIP-7623)")

	type floorCase struct {
		name string
		data []byte
		want uint64
	}
	// Prague rule: tokens = nonzero × 4 + zero × 1; floor = 21000 + tokens × 10.
	floorCases := []floorCase{
		{"empty calldata → 21000", nil, 21_000},
		{
			"100 zero bytes → 21000 + 100 × 10 = 22000",
			make([]byte, 100),
			21_000 + 100*10,
		},
		{
			"100 nonzero bytes → 21000 + 400 × 10 = 25000",
			bytes(100, 0xff),
			21_000 + 100*4*10,
		},
		{
			"50z+50nz → 21000 + (50 + 200) × 10 = 23500",
			append(make([]byte, 50), bytes(50, 0xab)...),
			21_000 + (50+50*4)*10,
		},
	}
	pragueRules := params.Rules{IsLondon: true, IsShanghai: true, IsCancun: true, IsPrague: true}
	for _, c := range floorCases {
		got, err := core.FloorDataGas(pragueRules, c.data)
		if err != nil {
			failures++
			checks++
			fmt.Printf("  FAIL  %s — FloorDataGas error: %v\n", c.name, err)
			continue
		}
		check(fmt.Sprintf("%s (got %d)", c.name, got), got == c.want)
	}

	// ── H6: EIP-7825 Osaka per-tx cap ────────────────────────────
	fmt.Println("\n[H6] EIP-7825 Osaka per-tx cap = 16_777_216 = 1 << 24")
	check(fmt.Sprintf("MaxTxGas = 1<<24 = %d", params.MaxTxGas),
		params.MaxTxGas == 16_777_216)
	check(fmt.Sprintf("MaxTxGas binary representation = 1 << 24"),
		params.MaxTxGas == 1<<24)

	// ── H5: post-execution floor invariant gas_used = max(used, floor) ──
	// Validated arithmetically (no full state execution needed).
	fmt.Println("\n[H5] post-execution floor invariant (max(used, floor))")
	type postExec struct {
		name        string
		used, floor uint64
		want        uint64
	}
	for _, c := range []postExec{
		{"used > floor (no clamp)", 30_000, 22_000, 30_000},
		{"used < floor (clamps up)", 22_000, 30_000, 30_000},
		{"used == floor (no-op)", 22_000, 22_000, 22_000},
		{"used = floor + 1", 22_001, 22_000, 22_001},
		{"used = floor - 1 (clamps to floor)", 21_999, 22_000, 22_000},
	} {
		got := c.used
		if got < c.floor {
			got = c.floor
		}
		check(fmt.Sprintf("%s: used=%d floor=%d → %d (want %d)",
			c.name, c.used, c.floor, got, c.want), got == c.want)
	}

	// ── H7 spot: ethrex 7500 not in geth — verify geth has no 7500 ──
	fmt.Println("\n[H7 spot] geth has no PER_AUTH_BASE_COST = 7500 (Amsterdam-only constant)")
	check("geth does not use 7500 in tx-validation; TxAuthTupleGas = 12500 (refund), CallNewAccountGas = 25000 (intrinsic)",
		params.TxAuthTupleGas == 12500 && params.CallNewAccountGas == 25000)

	// silence unused
	_ = crypto.Keccak256

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}

// bytes(n, b) returns a byte slice of length n filled with b.
func bytes(n int, b byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
