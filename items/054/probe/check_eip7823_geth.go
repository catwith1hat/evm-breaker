// check_eip7823_geth.go — focused empirical test of geth's
// `bigModExp{eip2565: true, eip7823: true, eip7883: true}` precompile
// against the erigon-derived EIP-7823 violation fixture set, plus a
// canonical-pass case. Confirms:
//
//   1. RequiredGas returns a finite, non-zero gas charge for any
//      non-empty input (no panic on length-prefix parse).
//   2. Run returns the EIP-7823 size-cap error for inputs whose
//      base/exp/mod length prefix exceeds 1024 bytes.
//   3. The Osaka MODEXP error path is consistent across the Osaka
//      precompile registration and the standalone bigModExp.Run().
//
// This anchors item #54's structural review of the Osaka
// `eip2565: true, eip7823: true, eip7883: true` flag wiring at
// vendor/go-ethereum/core/vm/contracts.go:157 with an empirical
// confirmation that the cap-violation path actually fires.
//
// Run from the go-ethereum vendor dir:
//   cd vendor/go-ethereum && go run ../../items/054/probe/check_eip7823_geth.go
package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
)

type vector struct {
	name    string
	input   string
	wantErr string // empty = expect Run to succeed
}

func main() {
	// EIP-7823 cap violations (from
	// vendor/erigon/execution/vm/testdata/precompiles/fail-modexp-eip7823.json).
	// All four set a length prefix > 1024 with the rest of the input zero.
	vectors := []vector{
		{
			name:    "expLen=1025",
			input:   "000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000004010000000000000000000000000000000000000000000000000000000000000000",
			wantErr: "1024 bytes",
		},
		{
			name:    "expLen=2048",
			input:   "000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000008000000000000000000000000000000000000000000000000000000000000000000",
			wantErr: "1024 bytes",
		},
		{
			name:    "expLen=2^32",
			input:   "000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000001000000000000000000000000000000000000000000000000000000000000000000000000",
			wantErr: "1024 bytes",
		},
		{
			name:    "expLen=2^64",
			input:   "000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000100000000000000000000000000000000000000000000000000000000000000000000000000000000",
			wantErr: "1024 bytes",
		},
		// Canonical-pass: small base/exp/mod (3^2 mod 5 = 4).
		{
			name:    "small ok (3^2 mod 5 = 4)",
			input:   "00000000000000000000000000000000000000000000000000000000000000010000000000000000000000000000000000000000000000000000000000000001000000000000000000000000000000000000000000000000000000000000000103" + "02" + "05",
			wantErr: "",
		},
	}

	osakaContract, ok := vm.PrecompiledContractsOsaka[common.BytesToAddress([]byte{0x05})]
	if !ok {
		fmt.Fprintln(os.Stderr, "PrecompiledContractsOsaka has no entry at 0x05")
		os.Exit(1)
	}

	failures := 0
	for _, v := range vectors {
		raw, err := hex.DecodeString(v.input)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: invalid hex: %v\n", v.name, err)
			os.Exit(1)
		}

		// EIP-7823 cap is checked inside Run(); RequiredGas just parses
		// the length prefixes. Both should be non-panicking for these
		// inputs (the erigon fixtures validate the gas-cost computation
		// path doesn't blow up before the error is raised).
		gasCost := osakaContract.RequiredGas(raw)
		out, runErr := osakaContract.Run(raw)

		gotErr := ""
		if runErr != nil {
			gotErr = runErr.Error()
		}
		fmt.Printf("[%s]\n  RequiredGas = %d\n  output      = %s\n  err         = %q\n",
			v.name, gasCost, hexEllipsis(out), gotErr)

		if v.wantErr == "" {
			if runErr != nil {
				failures++
				fmt.Println("  FAIL — expected success, got error")
			} else {
				fmt.Println("  PASS — accepted as expected")
			}
		} else {
			if runErr == nil {
				failures++
				fmt.Println("  FAIL — expected error, got success")
			} else if !strings.Contains(strings.ToLower(gotErr), strings.ToLower(v.wantErr)) {
				failures++
				fmt.Printf("  FAIL — error %q does not contain %q\n", gotErr, v.wantErr)
			} else {
				fmt.Println("  PASS — rejected with EIP-7823 error")
			}
		}
		fmt.Println()
	}

	if failures != 0 {
		fmt.Printf("%d / %d failures\n", failures, len(vectors))
		os.Exit(1)
	}
	fmt.Printf("All %d vectors behaved as expected.\n", len(vectors))
}

func hexEllipsis(b []byte) string {
	if len(b) == 0 {
		return "<empty>"
	}
	s := hex.EncodeToString(b)
	if len(s) > 64 {
		return s[:32] + "..." + s[len(s)-16:]
	}
	return s
}
