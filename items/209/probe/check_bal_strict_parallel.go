// Verification probe for item #209:
// EIP-7928 BAL strict RLP validation, 200M-gas item caps, >65,535 per-account
// changes, and no-fallback parallel BAL parity against vendor/go-ethereum.
//
// Run from vendor/go-ethereum:
//   go run ../../items/209/probe/check_bal_strict_parallel.go
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/holiman/uint256"
)

var (
	checks   int
	failures int
)

func check(cond bool, label, detail string) {
	checks++
	if cond {
		fmt.Printf("  PASS  %s (%s)\n", label, detail)
	} else {
		failures++
		fmt.Printf("  FAIL  %s (%s)\n", label, detail)
	}
}

func wrapList(body []byte) []byte {
	n := len(body)
	var head []byte
	switch {
	case n < 56:
		head = []byte{byte(0xc0 + n)}
	case n < 256:
		head = []byte{0xf8, byte(n)}
	case n < 65536:
		head = []byte{0xf9, byte(n >> 8), byte(n)}
	case n < 1<<24:
		head = []byte{0xfa, byte(n >> 16), byte(n >> 8), byte(n)}
	default:
		head = []byte{0xfb, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	}
	out := make([]byte, 0, len(head)+n)
	out = append(out, head...)
	out = append(out, body...)
	return out
}

func encodeRawList(items ...[]byte) []byte {
	var body []byte
	for _, it := range items {
		body = append(body, it...)
	}
	return wrapList(body)
}

func encodeBytesItem(b []byte) []byte {
	out, err := rlp.EncodeToBytes(b)
	if err != nil {
		panic(err)
	}
	return out
}

func encodeUintItem(v uint64) []byte {
	out, err := rlp.EncodeToBytes(v)
	if err != nil {
		panic(err)
	}
	return out
}

func encodeAddr(a common.Address) []byte {
	return encodeBytesItem(a[:])
}

func emptyList() []byte {
	return []byte{0xc0}
}

func decodeBAL(raw []byte) (bal.BlockAccessList, error) {
	var out bal.BlockAccessList
	err := rlp.DecodeBytes(raw, &out)
	return out, err
}

func main() {
	addr1 := common.HexToAddress("0x0000000000000000000000000000000000000011")
	addr2 := common.HexToAddress("0x0000000000000000000000000000000000000022")

	fmt.Println("=== 1. Strict BAL RLP decoding (canonical minimal scalars, field counts, EIP-8298 3-elem CodeChange) ===")

	// 1a. Empty BAL 0xc0 vs empty bytes 0x.
	emptyDecoded, err := decodeBAL([]byte{0xc0})
	check(err == nil && len(emptyDecoded) == 0 && emptyDecoded.Hash() == types.EmptyBlockAccessListHash,
		"empty BAL 0xc0 decodes and matches EmptyBlockAccessListHash",
		fmt.Sprintf("err=%v hash=%s", err, emptyDecoded.Hash().Hex()))

	_, err = decodeBAL([]byte{})
	check(err != nil, "empty byte string 0x rejected by BAL RLP decoder", fmt.Sprintf("err=%v", err))

	_, err = decodeBAL([]byte{0xc0, 0x00})
	check(err != nil, "trailing byte after outer BAL list (0xc000) rejected", fmt.Sprintf("err=%v", err))

	// 1b. Canonical minimal scalar storage key (0x01) vs 32-byte padded storage key.
	validReadAcc := encodeRawList(
		encodeAddr(addr1),
		emptyList(),
		encodeRawList(encodeUintItem(1)), // storage_reads = [1]
		emptyList(),
		emptyList(),
		emptyList(),
	)
	decValidRead, err := decodeBAL(encodeRawList(validReadAcc))
	check(err == nil && len(decValidRead) == 1 && len(decValidRead[0].StorageReads) == 1,
		"minimal-scalar storage key 0x01 accepted", fmt.Sprintf("err=%v", err))

	paddedKey := make([]byte, 32)
	paddedKey[31] = 1
	paddedReadAcc := encodeRawList(
		encodeAddr(addr1),
		emptyList(),
		encodeRawList(encodeBytesItem(paddedKey)), // 32-byte zero-padded key
		emptyList(),
		emptyList(),
		emptyList(),
	)
	_, err = decodeBAL(encodeRawList(paddedReadAcc))
	check(err != nil && strings.Contains(err.Error(), "non-canonical"),
		"32-byte zero-padded storage_reads key rejected as non-canonical", fmt.Sprintf("err=%v", err))

	// 1c. 32-byte zero-padded StorageChange post_value & 0x00 zero encoding.
	paddedVal := make([]byte, 32)
	paddedVal[31] = 2
	paddedWriteAcc := encodeRawList(
		encodeAddr(addr1),
		encodeRawList(encodeRawList(encodeUintItem(1), encodeRawList(encodeRawList(encodeUintItem(1), encodeBytesItem(paddedVal))))),
		emptyList(), emptyList(), emptyList(), emptyList(),
	)
	_, err = decodeBAL(encodeRawList(paddedWriteAcc))
	check(err != nil && strings.Contains(err.Error(), "non-canonical"),
		"32-byte zero-padded storage_changes post_value rejected", fmt.Sprintf("err=%v", err))

	zeroByteValAcc := encodeRawList(
		encodeAddr(addr1),
		emptyList(), emptyList(),
		encodeRawList(encodeRawList(encodeUintItem(1), []byte{0x00})), // 0x00 instead of 0x80
		emptyList(), emptyList(),
	)
	_, err = decodeBAL(encodeRawList(zeroByteValAcc))
	check(err != nil && strings.Contains(err.Error(), "non-canonical"),
		"0x00 balance encoding rejected (zero must be 0x80)", fmt.Sprintf("err=%v", err))

	// 1d. Omitted trailing field (missing code_changes) & extra 7th field.
	missingCodeChanges := encodeRawList(
		encodeAddr(addr1),
		emptyList(), emptyList(), emptyList(), emptyList(),
	)
	_, err = decodeBAL(encodeRawList(missingCodeChanges))
	check(err != nil, "omitted trailing code_changes field rejected", fmt.Sprintf("err=%v", err))

	extraField := encodeRawList(
		encodeAddr(addr1),
		emptyList(), emptyList(), emptyList(), emptyList(), emptyList(), emptyList(),
	)
	_, err = decodeBAL(encodeRawList(extraField))
	check(err != nil, "extra 7th AccountChanges field rejected", fmt.Sprintf("err=%v", err))

	// 1e. Unfork-gated 3-element EIP-8298 CodeChange [index, 0x80, <32-byte hash>]:
	// geth strictly rejects; erigon & nethermind accept during Amsterdam decode!
	fakeCodeHash := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
	eip8298CodeChange := encodeRawList(
		encodeUintItem(1),
		encodeBytesItem(nil), // b"" -> 0x80
		encodeBytesItem(fakeCodeHash[:]),
	)
	eip8298Acc := encodeRawList(
		encodeAddr(addr1),
		emptyList(), emptyList(), emptyList(), emptyList(),
		encodeRawList(eip8298CodeChange),
	)
	_, err = decodeBAL(encodeRawList(eip8298Acc))
	check(err != nil, "3-element EIP-8298 CodeChange [idx, b\"\", hash] rejected by geth", fmt.Sprintf("err=%v", err))

	// 1f. BlockAccessIndex width: > u16::MAX (65536) accepted; > u32::MAX (1<<32) rejected.
	idxU16Plus := encodeRawList(
		encodeAddr(addr1),
		emptyList(), emptyList(),
		encodeRawList(encodeRawList(encodeUintItem(65536), encodeUintItem(42))),
		emptyList(), emptyList(),
	)
	decU16Plus, err := decodeBAL(encodeRawList(idxU16Plus))
	check(err == nil && decU16Plus[0].BalanceChanges[0].BlockAccessIndex == 65536,
		"block_access_index=65536 (> uint16::MAX) decoded as uint32", fmt.Sprintf("err=%v", err))

	idxOverU32 := encodeRawList(
		encodeAddr(addr1),
		emptyList(), emptyList(),
		encodeRawList(encodeRawList(encodeUintItem(uint64(1)<<32), encodeUintItem(42))),
		emptyList(), emptyList(),
	)
	_, err = decodeBAL(encodeRawList(idxOverU32))
	check(err != nil, "block_access_index=2^32 (> uint32::MAX) rejected", fmt.Sprintf("err=%v", err))

	fmt.Println("\n=== 2. Structural BAL validation (duplicates, overlap, empty SlotChanges, index bounds, code size) ===")

	// 2a. Duplicate accounts.
	dupAccRaw := encodeRawList(
		encodeRawList(encodeAddr(addr1), emptyList(), emptyList(), emptyList(), emptyList(), emptyList()),
		encodeRawList(encodeAddr(addr1), emptyList(), emptyList(), emptyList(), emptyList(), emptyList()),
	)
	dupAcc, err := decodeBAL(dupAccRaw)
	check(err == nil, "duplicate accounts RLP-decodes before Validate()", fmt.Sprintf("err=%v", err))
	valErr := dupAcc.Validate(30_000_000, 1)
	check(valErr != nil && strings.Contains(valErr.Error(), "lexicographic"),
		"duplicate accounts rejected by Validate()", fmt.Sprintf("err=%v", valErr))

	// 2b. Unsorted accounts.
	unsortedAccRaw := encodeRawList(
		encodeRawList(encodeAddr(addr2), emptyList(), emptyList(), emptyList(), emptyList(), emptyList()),
		encodeRawList(encodeAddr(addr1), emptyList(), emptyList(), emptyList(), emptyList(), emptyList()),
	)
	unsortedAcc, _ := decodeBAL(unsortedAccRaw)
	valErr = unsortedAcc.Validate(30_000_000, 1)
	check(valErr != nil && strings.Contains(valErr.Error(), "lexicographic"),
		"unsorted accounts rejected by Validate()", fmt.Sprintf("err=%v", valErr))

	// 2c. Slot appearing in BOTH storage_reads and storage_changes.
	overlapRaw := encodeRawList(encodeRawList(
		encodeAddr(addr1),
		encodeRawList(encodeRawList(encodeUintItem(7), encodeRawList(encodeRawList(encodeUintItem(1), encodeUintItem(99))))),
		encodeRawList(encodeUintItem(7)),
		emptyList(), emptyList(), emptyList(),
	))
	overlapBAL, err := decodeBAL(overlapRaw)
	check(err == nil, "read+write overlap RLP-decodes before Validate()", fmt.Sprintf("err=%v", err))
	valErr = overlapBAL.Validate(30_000_000, 1)
	check(valErr != nil && strings.Contains(valErr.Error(), "both read/write"),
		"slot in both storage_reads and storage_changes rejected by Validate()", fmt.Sprintf("err=%v", valErr))

	// 2d. Empty SlotChanges list [slot, []].
	emptySlotChangesRaw := encodeRawList(encodeRawList(
		encodeAddr(addr1),
		encodeRawList(encodeRawList(encodeUintItem(1), emptyList())),
		emptyList(), emptyList(), emptyList(), emptyList(),
	))
	emptySlotBAL, err := decodeBAL(emptySlotChangesRaw)
	check(err == nil, "empty SlotChanges RLP-decodes before Validate()", fmt.Sprintf("err=%v", err))
	valErr = emptySlotBAL.Validate(30_000_000, 1)
	check(valErr != nil && strings.Contains(valErr.Error(), "empty slot changes"),
		"empty SlotChanges [slot, []] rejected by Validate()", fmt.Sprintf("err=%v", valErr))

	// 2e. Out-of-range block_access_index > len(txs) + 1 vs boundary == len(txs) + 1.
	boundaryIdxRaw := encodeRawList(encodeRawList(
		encodeAddr(addr1),
		emptyList(), emptyList(),
		encodeRawList(encodeRawList(encodeUintItem(3), encodeUintItem(100))), // index=3
		emptyList(), emptyList(),
	))
	boundaryIdxBAL, _ := decodeBAL(boundaryIdxRaw)
	check(boundaryIdxBAL.Validate(30_000_000, 2) == nil,
		"block_access_index == len(txs)+1 (3 for 2 txs) accepted", "err=<nil>")
	valErr = boundaryIdxBAL.Validate(30_000_000, 1) // max allowed = 2, got 3
	check(valErr != nil && strings.Contains(valErr.Error(), "exceeds limit"),
		"block_access_index > len(txs)+1 (3 for 1 tx) rejected", fmt.Sprintf("err=%v", valErr))

	// 2f. Oversized CodeChange > params.MaxCodeSizeAmsterdam (65536).
	cbCode := bal.NewConstructionBlockAccessList()
	cbCode.CodeChange(addr1, 1, make([]byte, params.MaxCodeSizeAmsterdam))
	check(cbCode.ToEncodingObj().Validate(30_000_000, 1) == nil,
		"CodeChange at exact MaxCodeSizeAmsterdam (65536 B) accepted", "err=<nil>")
	cbCodeOver := bal.NewConstructionBlockAccessList()
	cbCodeOver.CodeChange(addr1, 1, make([]byte, params.MaxCodeSizeAmsterdam+1))
	valErr = cbCodeOver.ToEncodingObj().Validate(30_000_000, 1)
	check(valErr != nil && strings.Contains(valErr.Error(), "oversized code"),
		"CodeChange at MaxCodeSizeAmsterdam+1 (65537 B) rejected", fmt.Sprintf("err=%v", valErr))

	fmt.Println("\n=== 3. >65,535 changes per account & 200M-gas item cap (block_gas_limit / 2000) ===")

	// 3a. 65,537 balance changes on a single account (indices 0..65536, blockTxCount=65535).
	const bigChanges = 65537
	cbBig := bal.NewConstructionBlockAccessList()
	for i := uint32(0); i < bigChanges; i++ {
		cbBig.BalanceChange(i, addr1, uint256.NewInt(uint64(i)+1))
	}
	var bigBuf bytes.Buffer
	err = cbBig.EncodeRLP(&bigBuf)
	check(err == nil, "65,537 balance changes on 1 account RLP-encodes", fmt.Sprintf("bytes=%d err=%v", bigBuf.Len(), err))
	decBig, err := decodeBAL(bigBuf.Bytes())
	check(err == nil && len(decBig) == 1 && len(decBig[0].BalanceChanges) == bigChanges,
		"65,537 balance changes round-trip RLP decode without u16 truncation",
		fmt.Sprintf("decoded=%d err=%v", len(decBig[0].BalanceChanges), err))
	valErr = decBig.Validate(200_000_000, bigChanges-2) // maxBALIndex = 65536
	check(valErr == nil, "65,537 balance changes passes Validate(200M, 65535)", fmt.Sprintf("err=%v", valErr))

	// 3b. 200M-gas item cap: 200_000_000 / 2000 = 100,000 items.
	const gas200M = uint64(200_000_000)
	const cap200M = gas200M / params.BALItemCost // 100,000
	cbCap := bal.NewConstructionBlockAccessList()
	for i := uint64(0); i < cap200M-1; i++ { // 1 account + 99,999 slots = 100,000 items
		var slot common.Hash
		binary.BigEndian.PutUint64(slot[24:], i+1)
		slot[0] = 0x80 // force 32-byte minimal scalar to stress realistic RLP byte size
		cbCap.StorageRead(addr1, slot)
	}
	capEnc := cbCap.ToEncodingObj()
	var capBuf bytes.Buffer
	_ = capEnc.EncodeRLP(&capBuf)
	check(capEnc.Validate(gas200M, 1) == nil,
		"200M-gas exact cap (100,000 items: 1 acct + 99,999 32B reads) accepted",
		fmt.Sprintf("rlp_bytes=%d (%.2f MiB)", capBuf.Len(), float64(capBuf.Len())/(1024*1024)))

	var extraSlot common.Hash
	extraSlot[0] = 0x80
	binary.BigEndian.PutUint64(extraSlot[24:], cap200M+10)
	cbCap.StorageRead(addr1, extraSlot) // 100,001 items
	overCapEnc := cbCap.ToEncodingObj()
	valErr = overCapEnc.Validate(gas200M, 1)
	check(valErr != nil && strings.Contains(valErr.Error(), "exceeds size constraint"),
		"200M-gas cap+1 (100,001 items) rejected by Validate()", fmt.Sprintf("err=%v", valErr))

	// 3c. Repeated writes to the same slot across 10 txs count as 1 slot item (total 2 items).
	cbMulti := bal.NewConstructionBlockAccessList()
	slot1 := common.HexToHash("0x01")
	for txIdx := uint32(1); txIdx <= 10; txIdx++ {
		cbMulti.StorageWrite(txIdx, addr1, slot1, common.BigToHash(uint256.NewInt(uint64(txIdx)).ToBig()))
	}
	multiEnc := cbMulti.ToEncodingObj()
	check(multiEnc.Validate(4000, 10) == nil && multiEnc.Validate(3999, 10) != nil,
		"10 writes to 1 slot = 2 BAL items (passes gasLimit=4000, fails gasLimit=3999)",
		fmt.Sprintf("err_at_3999=%v", multiEnc.Validate(3999, 10)))

	fmt.Println("\n=== 4. CONFIRMED BUG #1: geth same-index multi-commit A->B->A fails to cancel (Finalise + Merge) ===")

	// End-to-end StateDB proof: commit baseline (slot1=valA, balance=1000),
	// then compare intra-tx A->B->A (single Finalise) vs system-phase A->B->A
	// (two Prepare->Finalise->Merge cycles sharing blockAccessIndex=0).
	valA := common.HexToHash("0x000000000000000000000000000000000000000000000000000000000000000a")
	valB := common.HexToHash("0x000000000000000000000000000000000000000000000000000000000000000b")
	balA := uint256.NewInt(1000)
	delta := uint256.NewInt(1000)
	amsterdamRules := params.Rules{IsEIP158: true, IsAmsterdam: true}

	dbSys := state.NewDatabaseForTesting()
	initSys, _ := state.New(types.EmptyRootHash, dbSys)
	initSys.SetBalance(addr1, balA, tracing.BalanceChangeUnspecified)
	initSys.SetState(addr1, slot1, valA)
	rootSys, err := initSys.Commit(params.Rules{IsEIP158: true}, 0)
	if err != nil {
		panic(err)
	}

	// 4a. Intra-tx A->B->A (single Prepare->Finalise): cancels cleanly.
	singleTx, _ := state.New(rootSys, dbSys)
	singleTx.Prepare(amsterdamRules, common.Address{}, common.Address{}, nil, nil, nil)
	singleTx.SetTxContext(common.Hash{}, 0, 1)
	singleTx.SetState(addr1, slot1, valB)
	singleTx.SetState(addr1, slot1, valA)
	singleTx.AddBalance(addr1, delta, tracing.BalanceChangeTransfer)
	singleTx.SubBalance(addr1, delta, tracing.BalanceChangeTransfer)
	singleEnc := singleTx.Finalise(amsterdamRules).ToEncodingObj()
	check(len(*singleEnc) == 1 && len((*singleEnc)[0].StorageChanges) == 0 && len((*singleEnc)[0].StorageReads) == 1 && len((*singleEnc)[0].BalanceChanges) == 0,
		"intra-tx A->B->A cancels cleanly to storage_read with no balance_change",
		fmt.Sprintf("storageChanges=%d storageReads=%d balanceChanges=%d",
			len((*singleEnc)[0].StorageChanges), len((*singleEnc)[0].StorageReads), len((*singleEnc)[0].BalanceChanges)))

	// 4b. Multi-commit same-index A->B->A at index=0 (two Prepare->Finalise->Merge cycles,
	// matching PreExecution / PostExecution in core/state_processor.go).
	sysState, _ := state.New(rootSys, dbSys)
	sysState.Prepare(amsterdamRules, common.Address{}, common.Address{}, nil, nil, nil)
	sysState.SetTxContext(common.Hash{}, 0, 0)
	sysState.SetState(addr1, slot1, valB)
	sysState.AddBalance(addr1, delta, tracing.BalanceIncreaseWithdrawal)
	subCall1 := sysState.Finalise(amsterdamRules)

	sysState.Prepare(amsterdamRules, common.Address{}, common.Address{}, nil, nil, nil)
	sysState.SetTxContext(common.Hash{}, 0, 0)
	sysState.SetState(addr1, slot1, valA)
	sysState.SubBalance(addr1, delta, tracing.BalanceChangeTransfer)
	subCall2 := sysState.Finalise(amsterdamRules)

	merged := bal.NewConstructionBlockAccessList()
	merged.Merge(subCall1)
	merged.Merge(subCall2)
	mergedEnc := merged.ToEncodingObj()

	hasSpuriousWrite := len(*mergedEnc) == 1 &&
		len((*mergedEnc)[0].StorageChanges) == 1 &&
		len((*mergedEnc)[0].StorageChanges[0].SlotChanges) == 1 &&
		(*mergedEnc)[0].StorageChanges[0].SlotChanges[0].PostValue.Cmp(uint256.NewInt(0x0a)) == 0 &&
		len((*mergedEnc)[0].StorageReads) == 0
	hasSpuriousBal := len(*mergedEnc) == 1 &&
		len((*mergedEnc)[0].BalanceChanges) == 1 &&
		(*mergedEnc)[0].BalanceChanges[0].PostBalance.Cmp(balA) == 0
	check(hasSpuriousWrite && hasSpuriousBal,
		"BUG CONFIRMED: StateDB Finalise()+Merge() emits spurious no-op [0, A] storage & balance entries",
		fmt.Sprintf("storageChanges=%d storageReads=%d balanceChanges=%d",
			len((*mergedEnc)[0].StorageChanges), len((*mergedEnc)[0].StorageReads), len((*mergedEnc)[0].BalanceChanges)))

	fmt.Println("\n=== 5. CONFIRMED BUG #2: parallel StateDB.ApplyBlockAccessList skips pre-existing EIP-161 empty account ===")

	// Build parent state containing a pre-existing EIP-161 empty account E
	// (committed with IsEIP158=false so the empty leaf exists in parentRoot).
	emptyAddr := common.HexToAddress("0x000000000000000000000000000000000000e161")
	db := state.NewDatabaseForTesting()
	base, err := state.New(types.EmptyRootHash, db)
	if err != nil {
		panic(err)
	}
	base.CreateAccount(emptyAddr) // nonce=0, balance=0, codeHash=EmptyCodeHash, root=EmptyRootHash
	parentRoot, err := base.Commit(params.Rules{IsEIP158: false}, 0)
	if err != nil {
		panic(err)
	}
	check(parentRoot != types.EmptyRootHash,
		"synthetic parent state contains persisted EIP-161 empty account",
		fmt.Sprintf("parentRoot=%s", parentRoot.Hex()))

	// Sequential path: 0-value CALL/withdrawal touches emptyAddr -> EIP-161 deletes it;
	// canonical BAL lists emptyAddr with all 5 change lists empty.
	seqState, err := state.New(parentRoot, db)
	if err != nil {
		panic(err)
	}
	seqState.Prepare(amsterdamRules, common.Address{}, common.Address{}, nil, nil, nil)
	seqState.SetTxContext(common.Hash{}, 0, 1)
	seqState.AddBalance(emptyAddr, uint256.NewInt(0), tracing.BalanceChangeTransfer)
	seqBAL := seqState.Finalise(amsterdamRules)
	seqRoot := seqState.IntermediateRoot(amsterdamRules)
	seqBALEnc := seqBAL.ToEncodingObj()

	balEntryEmpty := len(*seqBALEnc) == 1 &&
		(*seqBALEnc)[0].Address == emptyAddr &&
		len((*seqBALEnc)[0].StorageChanges) == 0 &&
		len((*seqBALEnc)[0].StorageReads) == 0 &&
		len((*seqBALEnc)[0].BalanceChanges) == 0 &&
		len((*seqBALEnc)[0].NonceChanges) == 0 &&
		len((*seqBALEnc)[0].CodeChanges) == 0
	check(seqRoot == types.EmptyRootHash && balEntryEmpty,
		"sequential execution deletes emptyAddr (EmptyRootHash) and emits change-free BAL [E,[],[],[],[],[]]",
		fmt.Sprintf("seqRoot=%s", seqRoot.Hex()))

	// Parallel BAL state-root path: ApplyBlockAccessList(seqBALEnc) -> IntermediateRoot.
	parState, err := state.New(parentRoot, db)
	if err != nil {
		panic(err)
	}
	if err := parState.ApplyBlockAccessList(seqBALEnc); err != nil {
		panic(err)
	}
	parRoot := parState.IntermediateRoot(amsterdamRules)
	check(parRoot == parentRoot && parRoot != seqRoot,
		"BUG CONFIRMED: parallel ApplyBlockAccessList skips !entry.mutated() -> retains emptyAddr -> state root mismatch",
		fmt.Sprintf("parRoot=%s != seqRoot=%s", parRoot.Hex(), seqRoot.Hex()))

	fmt.Printf("\nSUMMARY: %d/%d checks passed, %d failures\n", checks-failures, checks, failures)
	if failures > 0 {
		os.Exit(1)
	}
}
