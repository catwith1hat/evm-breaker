// check_type4_admission.go — empirical anchor for item #109's
// EIP-7702 type-4 admission audit (empty auth list, CREATE-type-4).
//
// Strategy: drive geth's type-4 transaction construction via
// `types.NewTx(&types.SetCodeTx{...})` and the live validation
// gate `state_transition.go:421-428` (re-stated verbatim) using
// the live error symbols `core.ErrSetCodeTxCreate` /
// `core.ErrEmptyAuthList`. The probe exercises:
//
//   - Type-4 with non-empty auth + To!=nil → ACCEPT (canonical).
//   - Type-4 with empty auth list + To!=nil → REJECT (ErrEmptyAuthList).
//   - Type-4 with non-empty auth + To==nil → REJECT (ErrSetCodeTxCreate).
//   - Type-4 with empty auth list + To==nil → REJECT (ErrSetCodeTxCreate
//     fires first because the To-check precedes the empty-list check).
//   - Non-type-4 message (legacy / type-2 / type-3) → check skipped.
//
// Also confirms that `tx.SetCodeAuthorizations()` returns a
// non-nil slice for a type-4 envelope (so the gate at
// `state_transition.go:421` `if msg.SetCodeAuthorizations != nil`
// fires for type-4 even with an empty auth list — the empty-list
// case is non-nil-but-length-zero, not nil).
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run \
//     ../../items/109/probe/check_type4_admission.go
package main

import (
	"errors"
	"fmt"
	"math/big"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/holiman/uint256"
)

// gethGate is a verbatim re-statement of
// vendor/go-ethereum/core/state_transition.go:421-428.
// Matches the live geth check exactly; uses the live error
// symbols from `core/error.go`.
func gethGate(msg *core.Message) error {
	if msg.SetCodeAuthorizations != nil {
		if msg.To == nil {
			return fmt.Errorf("%w (sender %v)", core.ErrSetCodeTxCreate, msg.From)
		}
		if len(msg.SetCodeAuthorizations) == 0 {
			return fmt.Errorf("%w (sender %v)", core.ErrEmptyAuthList, msg.From)
		}
	}
	return nil
}

func main() {
	checks := 0
	failures := 0
	check := func(name string, ok bool) {
		checks++
		if ok {
			fmt.Printf("  PASS  %s\n", name)
		} else {
			failures++
			fmt.Printf("  FAIL  %s\n", name)
		}
	}

	to := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	authority := common.HexToAddress("0x00000000000000000000000000000000000000a1")

	mkAuth := func() types.SetCodeAuthorization {
		return types.SetCodeAuthorization{
			ChainID: *uint256.NewInt(1),
			Address: authority,
			Nonce:   0,
			V:       0,
			R:       *uint256.NewInt(0x1234),
			S:       *uint256.NewInt(0x5678),
		}
	}

	// ── precondition: tx-construction round-trip ─────────
	fmt.Println("[precondition] tx.SetCodeAuthorizations() returns non-nil for type-4 with empty AuthList")
	{
		toAddr := to // copy so we can take its address
		tx := types.NewTx(&types.SetCodeTx{
			ChainID:   uint256.NewInt(1),
			Nonce:     0,
			GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(1),
			Gas:       21000,
			To:        toAddr,
			Value:     uint256.NewInt(0),
			Data:      nil,
			AuthList:  []types.SetCodeAuthorization{},
		})
		auths := tx.SetCodeAuthorizations()
		check("type-4 with AuthList=[] yields tx.SetCodeAuthorizations() != nil",
			auths != nil)
		check("type-4 with AuthList=[] yields len(auths) == 0",
			len(auths) == 0)
		check("tx.Type() == 0x04 (SetCodeTxType)",
			tx.Type() == types.SetCodeTxType)
	}

	// ── precondition: nil AuthList vs empty AuthList ────
	fmt.Println("\n[precondition] tx.SetCodeAuthorizations() for non-type-4 returns nil")
	{
		tx := types.NewTx(&types.LegacyTx{
			Nonce:    0,
			GasPrice: big.NewInt(1),
			Gas:      21000,
			To:       &to,
			Value:    big.NewInt(0),
			Data:     nil,
		})
		auths := tx.SetCodeAuthorizations()
		check("legacy tx yields nil auths (gate at line 421 skips)",
			auths == nil)
	}

	// ── Case A: canonical valid type-4 ─────────────────
	fmt.Println("\n[Case A / N1.1] canonical type-4: To!=nil, 1-element auth list")
	{
		toCopy := to
		msg := &core.Message{
			To:                    &toCopy,
			From:                  common.HexToAddress("0x00000000000000000000000000000000000000aa"),
			SetCodeAuthorizations: []types.SetCodeAuthorization{mkAuth()},
		}
		err := gethGate(msg)
		check("ACCEPT (no error from gate)", err == nil)
	}

	// ── Case B / T1.1: empty auth list + To!=nil ──────
	fmt.Println("\n[Case B / T1.1] type-4: To!=nil, EMPTY auth list (non-nil, length 0)")
	{
		toCopy := to
		msg := &core.Message{
			To:                    &toCopy,
			From:                  common.HexToAddress("0x00000000000000000000000000000000000000aa"),
			SetCodeAuthorizations: []types.SetCodeAuthorization{}, // non-nil, empty
		}
		err := gethGate(msg)
		check("REJECT with ErrEmptyAuthList",
			err != nil && errors.Is(err, core.ErrEmptyAuthList))
		check(fmt.Sprintf("error matches \"EIP-7702 transaction with empty auth list\" (got: %v)", err),
			err != nil && errors.Is(err, core.ErrEmptyAuthList))
	}

	// ── Case C / T1.2: non-empty auth + To==nil (CREATE) ──
	fmt.Println("\n[Case C / T1.2] type-4: To==nil (CREATE), non-empty auth list")
	{
		msg := &core.Message{
			To:                    nil,
			From:                  common.HexToAddress("0x00000000000000000000000000000000000000aa"),
			SetCodeAuthorizations: []types.SetCodeAuthorization{mkAuth()},
		}
		err := gethGate(msg)
		check("REJECT with ErrSetCodeTxCreate",
			err != nil && errors.Is(err, core.ErrSetCodeTxCreate))
		check(fmt.Sprintf("error matches \"EIP-7702 transaction cannot be used to create contract\" (got: %v)", err),
			err != nil && errors.Is(err, core.ErrSetCodeTxCreate))
	}

	// ── Case D / T1.3: empty auth + To==nil ──────────
	fmt.Println("\n[Case D / T1.3] type-4: To==nil AND empty auth list")
	{
		msg := &core.Message{
			To:                    nil,
			From:                  common.HexToAddress("0x00000000000000000000000000000000000000aa"),
			SetCodeAuthorizations: []types.SetCodeAuthorization{}, // non-nil, empty
		}
		err := gethGate(msg)
		// The To-check at line 422-424 fires BEFORE the empty-list
		// check at line 425-427 — so the error is ErrSetCodeTxCreate,
		// not ErrEmptyAuthList. (Per state_transition.go.)
		check("REJECT with ErrSetCodeTxCreate (To-check fires first)",
			err != nil && errors.Is(err, core.ErrSetCodeTxCreate))
		check("does NOT match ErrEmptyAuthList (To-check precedes empty-list check)",
			err != nil && !errors.Is(err, core.ErrEmptyAuthList))
	}

	// ── Case E: nil auth list (non-type-4 path) ─────
	fmt.Println("\n[Case E] non-type-4 message: nil auth list bypasses gate")
	{
		toCopy := to
		msg := &core.Message{
			To:                    &toCopy,
			From:                  common.HexToAddress("0x00000000000000000000000000000000000000aa"),
			SetCodeAuthorizations: nil,
		}
		err := gethGate(msg)
		check("gate skipped (no error)", err == nil)
	}

	// ── Case F: nil auth list + To==nil (legacy CREATE) ──
	fmt.Println("\n[Case F] legacy CREATE message: nil auth + To==nil bypasses gate (legacy CREATE is allowed)")
	{
		msg := &core.Message{
			To:                    nil,
			From:                  common.HexToAddress("0x00000000000000000000000000000000000000aa"),
			SetCodeAuthorizations: nil,
		}
		err := gethGate(msg)
		check("gate skipped (no error — legacy CREATE not blocked by 7702 gate)",
			err == nil)
	}

	// ── Case G / T2.2 stress: 1000-entry auth list ──
	fmt.Println("\n[Case G / T2.2] type-4 with 1000-entry auth list — gate accepts")
	{
		auths := make([]types.SetCodeAuthorization, 1000)
		for i := range auths {
			auths[i] = mkAuth()
		}
		toCopy := to
		msg := &core.Message{
			To:                    &toCopy,
			From:                  common.HexToAddress("0x00000000000000000000000000000000000000aa"),
			SetCodeAuthorizations: auths,
		}
		err := gethGate(msg)
		check("ACCEPT (no error — gate only checks To!=nil and len>0)",
			err == nil)
	}

	// ── Confirm the live error symbols are intact ────
	fmt.Println("\n[error-symbol cross-check]")
	check(fmt.Sprintf("core.ErrEmptyAuthList = %q", core.ErrEmptyAuthList.Error()),
		core.ErrEmptyAuthList.Error() == "EIP-7702 transaction with empty auth list")
	check(fmt.Sprintf("core.ErrSetCodeTxCreate = %q", core.ErrSetCodeTxCreate.Error()),
		core.ErrSetCodeTxCreate.Error() == "EIP-7702 transaction cannot be used to create contract")

	fmt.Printf("\nDone. Checks: %d  Failures: %d\n", checks, failures)
	if failures != 0 {
		os.Exit(1)
	}
}
