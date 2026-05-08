// check_access_list_gas.go — empirical anchor for item #137's
// EIP-2930 access-list intrinsic gas cost audit at Prague.
//
// Strategy: drive geth's live `params.TxAccessListAddressGas`,
// `params.TxAccessListStorageKeyGas`, `types.AccessList.StorageKeys`,
// and `core.IntrinsicGas` across boundary access-list shapes:
//
//   * H1: ACCESS_LIST_ADDRESS_COST = 2400
//   * H2: ACCESS_LIST_STORAGE_KEY_COST = 1900
//   * H3: charged at intrinsic-gas step
//   * H4: nested (address, [keys]) iteration:
//         total = N×2400 + K×1900 where K = sum of keys-per-address
//
// Tested shapes:
//   * F1.1 priority: 1 address + 5 keys → 11_900
//   * F1.2: 10 addresses × 5 keys = 50 keys → 10×2400 + 50×1900 = 119_000
//   * F1.3: empty access list → 0
//   * F2.1: 1000 addresses × 100 keys = 100_000 keys → 192_400_000
//   * F2.2: 1 address with 0 keys → 2400 (per-address constant
//           charged even with no keys)
//   * F2.3: same address listed twice with different keys → no
//           dedup at intrinsic time
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/137/probe/check_access_list_gas.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/types"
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

	// ── H1, H2: constants ─────────────────────
	fmt.Println("[H1, H2] params.TxAccessListAddressGas = 2400; TxAccessListStorageKeyGas = 1900")
	{
		check(fmt.Sprintf("TxAccessListAddressGas = 2400 (got %d)",
			params.TxAccessListAddressGas),
			params.TxAccessListAddressGas == 2400)
		check(fmt.Sprintf("TxAccessListStorageKeyGas = 1900 (got %d)",
			params.TxAccessListStorageKeyGas),
			params.TxAccessListStorageKeyGas == 1900)
	}

	addr := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	addr2 := common.HexToAddress("0x0000000000000000000000000000000000000beef")
	mkKey := func(b byte) common.Hash {
		var h common.Hash
		h[31] = b
		return h
	}

	intrinsic := func(al types.AccessList) uint64 {
		gc, err := core.IntrinsicGas(nil, al, nil, false, true, true, true)
		if err != nil {
			panic(err)
		}
		return gc.RegularGas
	}

	// Baseline (no access list): TxGas = 21000.
	base, _ := core.IntrinsicGas(nil, nil, nil, false, true, true, true)
	check(fmt.Sprintf("baseline (no access list) = TxGas = 21000 (got %d)", base.RegularGas),
		base.RegularGas == 21000)

	// ── F1.3: empty access list → 0 adder ─────
	fmt.Println("\n[F1.3] empty access list → 0 adder (= TxGas only)")
	{
		gas := intrinsic(types.AccessList{})
		check(fmt.Sprintf("empty access list: gas = 21000 (got %d)", gas),
			gas == 21000)
	}

	// ── F1.1 priority: 1 address + 5 keys ─────
	fmt.Println("\n[F1.1 priority] 1 address + 5 storage keys → +11_900 gas")
	{
		keys := []common.Hash{mkKey(1), mkKey(2), mkKey(3), mkKey(4), mkKey(5)}
		al := types.AccessList{{Address: addr, StorageKeys: keys}}
		// Verify StorageKeys() flattening:
		check(fmt.Sprintf("AccessList.StorageKeys() = 5 (got %d)", al.StorageKeys()),
			al.StorageKeys() == 5)
		gas := intrinsic(al)
		// Expected: 21000 + 1*2400 + 5*1900 = 21000 + 2400 + 9500 = 32900
		want := uint64(21000 + 1*2400 + 5*1900)
		check(fmt.Sprintf("gas = %d (1×2400 + 5×1900 + TxGas; got %d)", want, gas),
			gas == want)
		// Net adder = 11_900.
		check(fmt.Sprintf("adder = 11_900 (got %d)", gas-21000),
			gas-21000 == 11_900)
	}

	// ── F1.2: 10 addresses × 5 keys = 50 keys ─
	fmt.Println("\n[F1.2] 10 addresses × 5 keys each (= 50 keys total) → +119_000 gas")
	{
		al := make(types.AccessList, 10)
		for i := range al {
			al[i] = types.AccessTuple{
				Address:     common.BigToAddress(common.Big1),
				StorageKeys: []common.Hash{mkKey(1), mkKey(2), mkKey(3), mkKey(4), mkKey(5)},
			}
		}
		check(fmt.Sprintf("AccessList.StorageKeys() = 50 (got %d)", al.StorageKeys()),
			al.StorageKeys() == 50)
		gas := intrinsic(al)
		want := uint64(21000 + 10*2400 + 50*1900)
		check(fmt.Sprintf("gas = %d (got %d); adder = %d", want, gas, gas-21000),
			gas == want)
		// Net adder = 24_000 + 95_000 = 119_000.
		check(fmt.Sprintf("adder = 119_000 (got %d)", gas-21000),
			gas-21000 == 119_000)
	}

	// ── F2.2: 1 address with 0 keys → 2400 adder ──
	fmt.Println("\n[F2.2] 1 address with 0 keys → +2400 (per-address constant always charged)")
	{
		al := types.AccessList{{Address: addr, StorageKeys: nil}}
		check(fmt.Sprintf("StorageKeys() = 0 (got %d)", al.StorageKeys()),
			al.StorageKeys() == 0)
		gas := intrinsic(al)
		want := uint64(21000 + 1*2400)
		check(fmt.Sprintf("gas = %d (got %d); adder = 2400", want, gas),
			gas == want)
	}

	// ── F2.3 priority: same address listed twice (no dedup) ──
	fmt.Println("\n[F2.3 priority] same address twice (no dedup at intrinsic time)")
	{
		al := types.AccessList{
			{Address: addr, StorageKeys: []common.Hash{mkKey(1), mkKey(2)}},
			{Address: addr, StorageKeys: []common.Hash{mkKey(3), mkKey(4), mkKey(5)}},
		}
		// Total keys = 5; total addresses = 2 (no dedup).
		check(fmt.Sprintf("StorageKeys() = 5 (got %d)", al.StorageKeys()),
			al.StorageKeys() == 5)
		gas := intrinsic(al)
		want := uint64(21000 + 2*2400 + 5*1900)
		// = 21000 + 4800 + 9500 = 35300
		check(fmt.Sprintf("gas = %d (got %d) — duplicate address charged twice",
			want, gas),
			gas == want)
	}

	// ── F2.1: 1000 addresses × 100 keys (large) ──
	fmt.Println("\n[F2.1 priority] 1000 addresses × 100 keys = 100_000 keys → +192_400_000")
	{
		al := make(types.AccessList, 1000)
		keys := make([]common.Hash, 100)
		for j := range keys {
			keys[j] = mkKey(byte(j))
		}
		for i := range al {
			al[i] = types.AccessTuple{
				Address:     common.BigToAddress(common.Big1),
				StorageKeys: keys,
			}
		}
		check(fmt.Sprintf("StorageKeys() = 100_000 (got %d)", al.StorageKeys()),
			al.StorageKeys() == 100_000)
		gas := intrinsic(al)
		want := uint64(21000 + 1000*2400 + 100_000*1900)
		// = 21000 + 2_400_000 + 190_000_000 = 192_421_000
		check(fmt.Sprintf("gas = %d (got %d)", want, gas), gas == want)
		check(fmt.Sprintf("adder = 192_400_000 (got %d)", gas-21000),
			gas-21000 == 192_400_000)
	}

	// ── delta verification: per-address and per-key deltas ──
	fmt.Println("\n[H4 deltas] per-address Δ = 2400; per-key Δ = 1900")
	{
		// Build base: 1 address with 0 keys.
		al0 := types.AccessList{{Address: addr, StorageKeys: nil}}
		gas0 := intrinsic(al0)

		// Add one key:
		al1 := types.AccessList{{Address: addr, StorageKeys: []common.Hash{mkKey(1)}}}
		gas1 := intrinsic(al1)
		check(fmt.Sprintf("Δ(adding 1 key) = 1900 (got %d)", gas1-gas0),
			gas1-gas0 == 1900)

		// Add another address (no keys):
		al2 := types.AccessList{
			{Address: addr, StorageKeys: nil},
			{Address: addr2, StorageKeys: nil},
		}
		gas2 := intrinsic(al2)
		check(fmt.Sprintf("Δ(adding 1 address with 0 keys) = 2400 (got %d)", gas2-gas0),
			gas2-gas0 == 2400)
	}

	// ── F3.1: same access list across tx types is irrelevant
	//         (IntrinsicGas signature is type-agnostic) ──
	fmt.Println("\n[F3.1] IntrinsicGas formula is tx-type-agnostic")
	{
		// The IntrinsicGas function does not take a tx type.
		// The same access list produces the same intrinsic gas
		// regardless of which typed tx wraps it.
		al := types.AccessList{
			{Address: addr, StorageKeys: []common.Hash{mkKey(1), mkKey(2)}},
		}
		gas := intrinsic(al)
		want := uint64(21000 + 1*2400 + 2*1900)
		check(fmt.Sprintf("type-agnostic intrinsic gas = %d (got %d)", want, gas),
			gas == want)
	}

	// ── identity: 0 access list and nil access list both give baseline ──
	fmt.Println("\n[identity] empty list and nil list both give baseline (TxGas = 21000)")
	{
		gasNil, _ := core.IntrinsicGas(nil, nil, nil, false, true, true, true)
		gasEmpty := intrinsic(types.AccessList{})
		check(fmt.Sprintf("nil list: %d == empty list: %d == 21000",
			gasNil.RegularGas, gasEmpty),
			gasNil.RegularGas == 21000 && gasEmpty == 21000)
	}

	// ── arithmetic identity: 2400 - 1900 = 500 ──
	fmt.Println("\n[arithmetic] address cost - storage cost = 500")
	{
		check(fmt.Sprintf("address cost > storage cost (got %d > %d)",
			params.TxAccessListAddressGas, params.TxAccessListStorageKeyGas),
			params.TxAccessListAddressGas > params.TxAccessListStorageKeyGas)
		check(fmt.Sprintf("difference = 500 (got %d)",
			params.TxAccessListAddressGas-params.TxAccessListStorageKeyGas),
			params.TxAccessListAddressGas-params.TxAccessListStorageKeyGas == 500)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
