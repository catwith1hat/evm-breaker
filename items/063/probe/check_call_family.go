// check_call_family.go — empirical anchor for item #63's CALL /
// CALLCODE / DELEGATECALL / STATICCALL claims at Prague/Osaka.
//
// Covers:
//   H3 / H6 (call-family gas constants):
//     CallValueTransferGas = 9000
//     CallStipend = 2300
//     CallNewAccountGas = 25000
//     ColdAccountAccessCostEIP2929 = 2600
//     WarmStorageReadCostEIP2929 = 100
//
//   H4 (EIP-7702 single-hop delegation resolution):
//     ParseDelegation(0xef0100 || addr20) returns (addr, true)
//     ParseDelegation on len != 23 / wrong prefix returns (_, false)
//     AddressToDelegation produces canonical 23-byte designator.
//
//   H8 (access-list journal-revert discipline):
//     Warming an address inside a snapshot followed by RevertToSnapshot
//     rolls back the access-list entry. Mirrors the geth ordering of
//     warm-then-static-value-reject in opCall: even if the cold-target
//     is warmed before ErrWriteProtection fires, the access-list entry
//     is rolled back when the frame's exceptional halt path triggers
//     RevertToSnapshot.
//
//   F12 anchor: malformed delegation bytes (3-byte 0xef0100, 22 bytes,
//   24 bytes, wrong-version 0xef0101) → ParseDelegation returns
//   (_, false), confirming the 23-byte / 0xef0100-exact predicate.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/063/probe/check_call_family.go
package main

import (
	"fmt"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
)

func newState() *state.StateDB {
	db, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		panic(err)
	}
	return db
}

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

	// ── H3 / H5 / H6: call-family gas constants ──────────────────
	fmt.Println("[H3 / H5 / H6] call-family gas constants")
	check(fmt.Sprintf("CallValueTransferGas = 9000   (got %d)", params.CallValueTransferGas),
		params.CallValueTransferGas == 9000)
	check(fmt.Sprintf("CallStipend = 2300           (got %d)", params.CallStipend),
		params.CallStipend == 2300)
	check(fmt.Sprintf("CallNewAccountGas = 25000     (got %d)", params.CallNewAccountGas),
		params.CallNewAccountGas == 25000)
	check(fmt.Sprintf("ColdAccountAccessCostEIP2929 = 2600  (got %d)", params.ColdAccountAccessCostEIP2929),
		params.ColdAccountAccessCostEIP2929 == 2600)
	check(fmt.Sprintf("WarmStorageReadCostEIP2929 = 100    (got %d)", params.WarmStorageReadCostEIP2929),
		params.WarmStorageReadCostEIP2929 == 100)
	// EIP-2929 extra-cold cost for first-touch when access-list base is paid:
	// extra = cold - warm = 2500.
	check(fmt.Sprintf("cold - warm = 2500           (got %d)",
		params.ColdAccountAccessCostEIP2929-params.WarmStorageReadCostEIP2929),
		params.ColdAccountAccessCostEIP2929-params.WarmStorageReadCostEIP2929 == 2500)

	// ── H4 / F12: EIP-7702 single-hop delegation resolution ──────
	fmt.Println("\n[H4 / F12] EIP-7702 ParseDelegation / AddressToDelegation")

	target := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	canonical := types.AddressToDelegation(target)
	check(fmt.Sprintf("AddressToDelegation length = 23 (got %d)", len(canonical)),
		len(canonical) == 23)
	check("AddressToDelegation prefix = 0xef0100",
		canonical[0] == 0xef && canonical[1] == 0x01 && canonical[2] == 0x00)
	parsedAddr, parsedOk := types.ParseDelegation(canonical)
	check("ParseDelegation(canonical) = (target, true)",
		parsedOk && parsedAddr == target)

	// Malformed inputs — F12 anchor.
	malformed := []struct {
		name  string
		input []byte
	}{
		{"3-byte prefix only (no addr)", []byte{0xef, 0x01, 0x00}},
		{"22 bytes (1 byte short)", append([]byte{0xef, 0x01, 0x00}, make([]byte, 19)...)},
		{"24 bytes (1 byte too many)", append([]byte{0xef, 0x01, 0x00}, make([]byte, 21)...)},
		{"wrong version byte (0xef0101)", append([]byte{0xef, 0x01, 0x01}, make([]byte, 20)...)},
		{"wrong prefix (0xef02 family)", append([]byte{0xef, 0x02, 0x00}, make([]byte, 20)...)},
		{"empty", []byte{}},
		{"single 0xef byte", []byte{0xef}},
	}
	for _, m := range malformed {
		_, ok := types.ParseDelegation(m.input)
		check(fmt.Sprintf("ParseDelegation rejects: %s", m.name), !ok)
	}

	// ── H8: access-list journal-revert discipline ────────────────
	fmt.Println("\n[H8] access-list journal-revert discipline")
	{
		s := newState()
		coldA := common.HexToAddress("0xc0ffeebabe0000000000000000000000000000aa")
		coldB := common.HexToAddress("0xc0ffeebabe0000000000000000000000000000bb")
		// Outer frame warms A.
		s.AddAddressToAccessList(coldA)
		check("after AddAddressToAccessList(A), AddressInAccessList(A) = true",
			s.AddressInAccessList(coldA))
		// Inner frame snapshot, then warms B.
		snap := s.Snapshot()
		s.AddAddressToAccessList(coldB)
		check("inside frame, AddressInAccessList(B) = true",
			s.AddressInAccessList(coldB))
		// Inner frame exceptional-halts: RevertToSnapshot.
		s.RevertToSnapshot(snap)
		check("after RevertToSnapshot, AddressInAccessList(A) still true",
			s.AddressInAccessList(coldA))
		check("after RevertToSnapshot, AddressInAccessList(B) = false (reverted)",
			!s.AddressInAccessList(coldB))
	}

	// ── F1 anchor: warm-then-reject ordering still consistent ────
	// Mirror the geth `opCall` static-value-reject ordering: cold target
	// is warmed by the gas-table phase BEFORE the readOnly check fires.
	// On exceptional halt, the access-list warm entry is reverted.
	fmt.Println("\n[F1] warm-then-reject — access-list rolled back on exceptional halt")
	{
		s := newState()
		target := common.HexToAddress("0xc0ffee0000000000000000000000000000000001")
		// Snapshot at frame entry (mirroring opCall).
		snap := s.Snapshot()
		// Gas-table phase warms the target.
		s.AddAddressToAccessList(target)
		check("after warm, target in access list", s.AddressInAccessList(target))
		// Static-value reject fires → ErrWriteProtection → RevertToSnapshot.
		s.RevertToSnapshot(snap)
		check("after revert, target NOT in access list",
			!s.AddressInAccessList(target))
	}

	// ── H4 deeper: ParseDelegation+AddressToDelegation roundtrip ─
	fmt.Println("\n[H4] ParseDelegation/AddressToDelegation roundtrip across multiple targets")
	targets := []common.Address{
		common.HexToAddress("0x0000000000000000000000000000000000000000"), // zero
		common.HexToAddress("0x0000000000000000000000000000000000000001"), // ECRECOVER
		common.HexToAddress("0xffffffffffffffffffffffffffffffffffffffff"), // all-ones
		common.HexToAddress("0xdeadbeefcafe1234567890abcdef1234567890ab"), // arbitrary
	}
	for _, t := range targets {
		des := types.AddressToDelegation(t)
		got, ok := types.ParseDelegation(des)
		check(fmt.Sprintf("roundtrip: %s", t.Hex()),
			ok && got == t)
	}

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
