# Item Table of Contents

All items in this audit, sorted by number. For only the items that produced a confirmed cross-client divergence, see the Active findings table on the [project README](README.md).

| # | Title | Status |
|---|---|---|
| [#1](items/001/) | BLS12-381 G1Add / G2Add cross-client correctness | final |
| [#2](items/002/) | BLS12-381 MAP_FP2_TO_G2 with zero input — ethrex hardcoded constant | final |
| [#3](items/003/) | ModExp gas — adjusted exponent length with exponent=0 | final |
| [#4](items/004/) | ECRecover v-value validation | final |
| [#5](items/005/) | P256VERIFY (EIP-7951, Osaka secp256r1 precompile) | final |
| [#6](items/006/) | BN254 ecAdd / ecMul / ecPairing (alt_bn128, EIP-196/197) | final |
| [#7](items/007/) | EIP-7823 / EIP-7883 — Osaka ModExp gas and input-size changes | final |
| [#8](items/008/) | Precompile input length handling | final |
| [#9](items/009/) | BLS12-381 G2Add — affine y=0 division-by-zero (ethrex) | final |
| [#10](items/010/) | EIP-7702 set-code transaction handling | final |
| [#11](items/011/) | EIP-7623 floor data gas | final |
| [#12](items/012/) | BLS12-381 G1MSM / G2MSM discount tables | final |
| [#13](items/013/) | BLS12-381 G2 coordinate ordering (Fp2) | final |
| [#14](items/014/) | BLS12-381 G1Add — identity-point (infinity) shortcut in Nethermind | final |
| [#15](items/015/) | BLS12-381 `parse_coordinate` missing modulus validation — infinity-flag bug (ethrex, fixed) | final |
| [#16](items/016/) | BLS12-381 scalar reduction in MSM (scalar ≥ r handling) | final |
| [#17](items/017/) | BLS12-381 refactored code — full go-ethereum test vector suite | final |
| [#18](items/018/) | EVM opcode audit (ethrex, Osaka-extended) | final |
| [#19](items/019/) | BLS12-381 pairing — identity-point (infinity) handling | final |
| [#20](items/020/) | BN254 precompile review (ecAdd / ecMul / ecPairing, ethrex focus) | final |
| [#21](items/021/) | KZG point evaluation precompile (EIP-4844, address 0x0a) | final |
| [#22](items/022/) | ModExp precompile review (edge cases and Osaka) | final |
| [#23](items/023/) | EIP-7702 CALL gas accounting review | final |
| [#24](items/024/) | Recent security fixes review (ethrex) | final |
| [#25](items/025/) | EF State Tests — ethrex full suite | final |
| [#26](items/026/) | EF State Tests — go-ethereum full suite (Osaka-extended) | final |
| [#27](items/027/) | EIP-7702 spec change (PR #9710) — ethrex skipped test | final |
| [#28](items/028/) | Nethermind EIP-7702 authorization processing | final |
| [#29](items/029/) | CALL 63/64 gas rule (EIP-150) | final |
| [#30](items/030/) | revm-precompile fixes (ModExp output padding, BLS12-381) | final |
| [#31](items/031/) | Besu UInt256 arithmetic rewrite — meta-closure | final |
| [#32](items/032/) | Besu UInt256 DIV/MOD/SDIV/SMOD differential analysis | final |
| [#33](items/033/) | ECRECOVER edge case testing | final |
| [#34](items/034/) | CVE-2025-30147 — Besu BN254 ecPairing G2 subgroup check | final |
| [#35](items/035/) | OpDiffer paper (arxiv 2504.12034) | final |
| [#36](items/036/) | Arithmetic edge case comparison — geth vs ethrex | final |
| [#37](items/037/) | Besu UInt256 full-width 256-bit ADDMOD/MULMOD stress tests | final |
| [#38](items/038/) | EIP-7702 delegation to a precompile address | final |
| [#39](items/039/) | EIP-6780 same-tx SELFDESTRUCT on a prefunded future contract address | final |
| [#40](items/040/) | Besu explicit test — prefunded address + same-tx CREATE + SELFDESTRUCT | final |
| [#41](items/041/) | Besu structured 256-bit ADDMOD/MULMOD matrix | final |
| [#42](items/042/) | BLAKE2f malformed final-flag gas path | final |
| [#43](items/043/) | EIP-7702 invalid authorization tuples are skipped, not transaction-invalid | final |
| [#44](items/044/) | reth/evm2 raw bytecode decoding reserves the full `0xef01` prefix family | source-code-reviewed |
| [#45](items/045/) | Transaction validation — sender bytecode of the form `0xef01...` (malformed designator) | source-code-reviewed |
| [#45a](items/045a/) | Intrinsic gas vs EIP-7623 floor cost — admission ordering | final |
| [#45b](items/045b/) | Blob tx (type-3) base-fee interaction — `fake_exponential` u128 overflow | source-code-reviewed |
| [#45c](items/045c/) | Chain-ID mismatch and type-4 tx validation ordering | final |
| [#46](items/046/) | Besu `UInt256.mulMod` Knuth-divisor corner cases | final |
| [#47](items/047/) | Besu `UInt256.addMod` overflow edge cases | final |
| [#48](items/048/) | EIP-6780 same-tx CREATE + SELFDESTRUCT on prefunded future address — cross-client empirical | final |
| [#49](items/049/) | EIP-6780 same-tx CREATE + SELFDESTRUCT, self-beneficiary | final |
| [#50](items/050/) | BLAKE2F (EIP-152) compression-function divergence closure | final |
| [#51](items/051/) | EXP opcode gas calculation | final |
| [#52](items/052/) | EIP-161 empty-account state-clearing — ethrex misses pre-existing empties | source-code-reviewed |
| [#53](items/053/) | Access list gas + prewarm scope (EIP-2929 / EIP-2930) | final |
| [#54](items/054/) | Precompile gas on OOG and `Run` errors | final |
| [#55](items/055/) | EIP-3529 gas-refund cap (post-execution refund application) | final |
| [#56](items/056/) | SSTORE-refund rollback across call-frame REVERT boundaries | final |
| [#57](items/057/) | EIP-7702 EXTCODESIZE / EXTCODECOPY / EXTCODEHASH on delegated accounts | final |
| [#58](items/058/) | EIP-1153 TLOAD/TSTORE transient storage — REVERT rollback and tx-end clearing | final |
| [#59](items/059/) | Prague/Osaka system contracts — system-call mechanism + EIP-7685 requests-hash | final |
| [#60](items/060/) | EIP-4895 beacon-chain push withdrawals — cross-client audit | source-code-reviewed |
| [#61](items/061/) | EIP-4844 + EIP-7691 + EIP-7918 + EIP-7594 — blob mechanics across Prague→Osaka→BPO1/BPO2 | source-code-reviewed |
| [#62](items/062/) | CREATE / CREATE2 contract-creation pipeline — EIP-7610 retirement flip | source-code-reviewed |
| [#63](items/063/) | CALL / CALLCODE / DELEGATECALL / STATICCALL at Prague/Osaka | final |
| [#64](items/064/) | Transaction validation pipeline + intrinsic gas at Prague/Osaka | final |
| [#65](items/065/) | SSTORE / SLOAD gas schedule at Prague/Osaka | final |
| [#66](items/066/) | BALANCE / EXTCODESIZE / EXTCODECOPY / EXTCODEHASH at Prague/Osaka | final |
| [#67](items/067/) | LOG0 / LOG1 / LOG2 / LOG3 / LOG4 at Prague/Osaka | final |
| [#68](items/068/) | KECCAK256 (0x20) at Prague/Osaka | final |
| [#69](items/069/) | EXP (0x0A) at Prague/Osaka — six-client byte-count formula equivalence | final |
| [#70](items/070/) | SELFDESTRUCT (0xFF) at Prague/Osaka — six-client 2×2 semantic matrix | final |
| [#71](items/071/) | BLOCKHASH (0x40) at Prague/Osaka — six-client number-decoding equivalence | final |
| [#72](items/072/) | CALLDATACOPY / CODECOPY / RETURNDATACOPY / MCOPY at Prague/Osaka | final |
| [#73](items/073/) | MLOAD / MSTORE / MSTORE8 at Prague/Osaka — six-client memory primitives | final |
| [#74](items/074/) | JUMP / JUMPI / JUMPDEST / PC / GAS at Prague/Osaka — six-client control-flow primitives | final |
| [#75](items/075/) | RETURN / REVERT / STOP / INVALID at Prague/Osaka — six-client frame-exit primitives | final |
| [#76](items/076/) | SHL / SHR / SAR / BYTE / SIGNEXTEND at Prague/Osaka — six-client bitwise-shift band | final |
| [#77](items/077/) | ADD / SUB / MUL / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD at Prague/Osaka — six-client arithmetic band | final |
| [#78](items/078/) | LT / GT / SLT / SGT / EQ / ISZERO / AND / OR / XOR / NOT at Prague/Osaka — six-client comparison and bitwise-logic band | final |
| [#79](items/079/) | EXTCODESIZE / EXTCODEHASH / EXTCODECOPY on EIP-7702-delegated accounts at Prague/Osaka | final |
| [#80](items/080/) | MCOPY overlap semantics (EIP-5656) at Prague/Osaka | final |
| [#81](items/081/) | SELFDESTRUCT created-in-tx journal replay across nested reverts (EIP-6780) at Prague/Osaka | final |
| [#82](items/082/) | EIP-7702 delegation cycles (one-hop resolution) at Prague/Osaka | final |
| [#83](items/083/) | EIP-7702 executing-account identity preservation across all identity-reading opcodes at Prague/Osaka | final |
| [#84](items/084/) | EIP-1153 transient storage nested-revert replay at Prague/Osaka | final |
| [#85](items/085/) | ECRECOVER 127-byte input padding and v-byte validation at Prague/Osaka | final |
| [#86](items/086/) | EIP-4788 beacon-root system-call halt-handling divergence at Prague/Osaka | source-code-reviewed |
| [#87](items/087/) | MODEXP precompile with `mod_length == 0` at Prague/Osaka | final |
| [#88](items/088/) | SELFDESTRUCT with `beneficiary == self` under EIP-6780 at Prague/Osaka | final |
| [#89](items/089/) | `fake_exponential` early-exit / loop-bound / arithmetic-overflow regimes at Prague/Osaka | source-code-reviewed |
| [#90](items/090/) | EIP-2935 history-storage population pattern at Prague/Osaka and Amsterdam — EVM-call vs EVM-bypass divergence | source-code-reviewed |
| [#91](items/091/) | CREATE / CREATE2 at sender `nonce == 2^64 - 1` (EIP-2681 boundary) at Prague/Osaka | final |
| [#92](items/092/) | TSTORE under STATICCALL through EIP-7702 delegation at Prague/Osaka | final |
| [#93](items/093/) | EIP-7623 floor cost on type-4 (EIP-7702) auth list at Prague/Osaka | final |
| [#94](items/094/) | BLS12-381 MSM with `k == 0` (S6.4) | final |
| [#95](items/095/) | `tx.to` == SELFDESTRUCT'd contract in same block (S8.7) | final |
| [#96](items/096/) | Withdrawal to CREATE2'd address in same block (S8.6) | source-code-reviewed |
| [#97](items/097/) | BLOBHASH huge-index conversion (S7.1) | final |
| [#98](items/098/) | BLS12-381 MSM with `k == 1` (S6.3) | final |
| [#99](items/099/) | `codeHash == 0` in EIP-161 empty-account predicate (S8.2) | source-code-reviewed |
| [#100](items/100/) | EIP-7702 auth tuple `chain_id == 0` (universal) (S1.4) | final |
| [#101](items/101/) | EIP-7702 self-delegation nonce ordering (S1.5) | final |
| [#102](items/102/) | DELEGATECALL into 7702-delegated account (S1.3) | final |
| [#103](items/103/) | Receipt bloom filter byte-ordering (S8.1) | final |
| [#104](items/104/) | KZG `verifyKZGProof` with all-zero / edge-case inputs (S6.5) | final |
| [#105](items/105/) | EIP-7685 requests hash composition | final |
| [#106](items/106/) | EIP-6110 deposit log ABI parsing | source-code-reviewed |
| [#107](items/107/) | EIP-7002/7251/8282 request system calls — empty-code check flip | source-code-reviewed |
| [#108](items/108/) | Block header `requestsHash` fork-gating validation | source-code-reviewed |
| [#109](items/109/) | EIP-7702 type-4 transaction with empty auth list & CREATE-type-4 | final |
| [#110](items/110/) | EIP-7702 auth signature low-s rule (EIP-2 enforcement) | final |
| [#111](items/111/) | EIP-7702 auth signature `y_parity ∈ {0, 1}` enforcement | final |
| [#112](items/112/) | EIP-2718 typed transaction RLP boundary at Prague | source-code-reviewed |
| [#113](items/113/) | EIP-7702 multi-auth-same-authority "last-valid-wins" semantics | final |
| [#114](items/114/) | Per-tx `gasUsed` computation with EIP-3529 refund cap + EIP-7623 floor at Prague | final |
| [#115](items/115/) | Receipt RLP type-prefix encoding for typed transactions at Prague | final |
| [#116](items/116/) | Log entry RLP encoding `[address, topics[], data]` at Prague | final |
| [#117](items/117/) | Transactions trie RLP encoding for typed transactions at Prague | final |
| [#118](items/118/) | Withdrawals trie RLP encoding (EIP-4895) at Prague | final |
| [#119](items/119/) | EIP-7702 transaction sigHash + authorization sigHash at Prague | final |
| [#120](items/120/) | System-call gas accounting at block level at Prague | final |
| [#121](items/121/) | Block header `withdrawalsRoot` fork-gating at Prague | source-code-reviewed |
| [#122](items/122/) | Block header `parentBeaconBlockRoot` fork-gating at Prague | source-code-reviewed |
| [#123](items/123/) | Block header `excessBlobGas` / `blobGasUsed` fork-gating at Prague | final |
| [#124](items/124/) | Cross-fork `excessBlobGas` calculation at Cancun → Prague transition (EIP-7691) | final |
| [#125](items/125/) | `MAX_BLOBS_PER_BLOCK` enforcement at Prague (EIP-7691) | final |
| [#126](items/126/) | Type-1 / Type-2 / Type-3 transaction sigHash at Prague | final |
| [#127](items/127/) | Blob versioned hash version byte (`KZG_COMMITMENT_VERSION`) at Prague | final |
| [#128](items/128/) | Legacy transaction sigHash with EIP-155 at Prague | final |
| [#129](items/129/) | EIP-2537 BLS12-381 G1_ADD / G2_ADD precompile point-at-infinity at Prague | final |
| [#130](items/130/) | EIP-2537 BLS12-381 PAIRING_CHECK precompile (0x0f) at Prague | final |
| [#131](items/131/) | EIP-2537 BLS12-381 MAP_FP_TO_G1 (0x10) / MAP_FP2_TO_G2 (0x11) at Prague | final |
| [#132](items/132/) | EIP-2537 BLS12-381 G1_MSM / G2_MSM gas discount table at Prague | final |
| [#133](items/133/) | EIP-7702 PER_AUTH_BASE_COST / PER_EMPTY_ACCOUNT_COST gas constants at Prague | final |
| [#134](items/134/) | EIP-3860 initcode size limit and word gas cost at Prague | final |
| [#135](items/135/) | EIP-7702 access list pre-warming of authority addresses (EIP-2929) at Prague | final |
| [#136](items/136/) | EIP-4844 per-tx blob fee charging at Prague | final |
| [#137](items/137/) | EIP-2930 access list intrinsic gas cost at Prague | final |
| [#138](items/138/) | EIP-3855 PUSH0 opcode (0x5F) at Prague | final |
| [#139](items/139/) | EIP-2929 cold-vs-warm access cost constants at Prague | final |
| [#140](items/140/) | EIP-7516 BLOBBASEFEE opcode (0x4A) at Prague | final |
| [#141](items/141/) | EIP-3651 Warm COINBASE address at Prague | final |
| [#142](items/142/) | EIP-1559 base fee calculation across blocks at Prague | final |
| [#143](items/143/) | ECRECOVER precompile high-s acceptance vs EIP-7702 low-s rejection asymmetry at Prague | final |
| [#144](items/144/) | CREATE2 collision check vs EIP-7702 delegated EOA address at Prague | final |
| [#145](items/145/) | EIP-7702 auth list state persistence under tx revert at Prague | final |
| [#146](items/146/) | CODESIZE/CODECOPY vs EXTCODESIZE/EXTCODECOPY asymmetry inside EIP-7702 delegated execution at Prague | final |
| [#147](items/147/) | EIP-7702 designator-target warming on CALL into delegated EOA at Prague | final |
| [#148](items/148/) | EIP-3541 (London) reservation vs EIP-7702 (Prague) designator coexistence at Prague | final |
| [#149](items/149/) | CREATE/CREATE2 inside EIP-7702 delegated execution at Prague | final |
| [#150](items/150/) | SELFDESTRUCT inside EIP-7702 delegated execution at Prague | final |
| [#151](items/151/) | EIP-3675 post-merge header invariants enforcement at Prague | final |
| [#152](items/152/) | CALL value transfer destination for delegated EOA at Prague | final |
| [#153](items/153/) | secp256k1 recovery backend edge cases at Prague | final |
| [#154](items/154/) | EIP-7708 transfer logs under EIP-7702 delegation | final |
| [#155](items/155/) | EOF activation versus EIP-7702 designator namespace | final |
| [#156](items/156/) | EIP-7951 P-256 verify precompile edge cases | final |
| [#157](items/157/) | EIP-8037 state-gas implementation completeness at Amsterdam | final |
| [#158](items/158/) | EIP-8037 top-level revert state-gas accounting | final |
| [#159](items/159/) | EIP-7976 and EIP-7981 transaction floor gas at Amsterdam | final |
| [#160](items/160/) | EIP-7928 Block Access List — root mapping & canonicalization audit | source-code-reviewed |
| [#161](items/161/) | EIP-8037 runtime regular-gas cap at Amsterdam | source-code-reviewed |
| [#162](items/162/) | EIP-8025 execution request encoding and empty request hashes | final |
| [#163](items/163/) | EIP-7702 cross-tx authority "exists pollution" via reverted touch (ethrex) | final |
| [#164](items/164/) | EIP-7928 BAL recording model — legacy revm omitted SLOAD-only storage reads (remediated via evm2) | source-code-reviewed |
| [#165](items/165/) | EIP-7928 SELFDESTRUCT-in-tx BAL semantics | source-code-reviewed |
| [#166](items/166/) | EIP-7928 coinbase zero-reward inclusion in BAL | source-code-reviewed |
| [#167](items/167/) | EIP-7928 EIP-7702 authority recording on failed delegation | source-code-reviewed |
| [#168](items/168/) | EIP-7928 SYSTEM_ADDRESS filtering in BAL | final |
| [#169](items/169/) | EIP-7928 withdrawal recipient amount=0 inclusion in BAL | source-code-reviewed |
| [#170](items/170/) | EIP-7928 system-contract storage reads (EIP-7002 / EIP-7251 / EIP-8282) inclusion | source-code-reviewed |
| [#171](items/171/) | EIP-7928 post-execution BAL index bump (remediated via evm2) | source-code-reviewed |
| [#172](items/172/) | EIP-7928 BAL size-cap enforcement | final |
| [#173](items/173/) | EIP-7928 net-zero filtering: storage no-op writes, reverted writes, balance unchanged | source-code-reviewed |
| [#174](items/174/) | EIP-7928 EIP-7702 delegation target inclusion in BAL | final |
| [#175](items/175/) | EIP-7928 Engine API integration — `engine_newPayloadV5` / `engine_getPayloadV6` | source-code-reviewed |
| [#176](items/176/) | EIP-7928 BAL recording for EIP-2935 and EIP-4788 pre-exec system calls (remediated via evm2) | source-code-reviewed |
| [#177](items/177/) | EIP-7928 prewarmed-but-not-accessed access list entries in BAL | final |
| [#178](items/178/) | EIP-7928 dust-clearing (EIP-161) interaction with BAL inclusion | final |
| [#179](items/179/) | EIP-7928 CREATE / CREATE2 collision BAL recording | final |
| [#180](items/180/) | EIP-7928 long EIP-7702 delegation chains in BAL | final |
| [#181](items/181/) | EIP-7843 SLOTNUM opcode (0x4b) | final |
| [#182](items/182/) | EIP-8024 DUPN / SWAPN / EXCHANGE opcodes | final |
| [#183](items/183/) | EIP-8246 remove SELFDESTRUCT burn | final |
| [#184](items/184/) | bal-devnet-7 re-audit harness | source-code-reviewed |
| [#185](items/185/) | EIP-7594 6-blob-per-tx limit cross-client enforcement | source-code-reviewed |
| [#186](items/186/) | engine_hasBlobs — partial-blob availability EL API | final |
| [#187](items/187/) | EIP-7594 cell KZG proofs in EIP-4844 tx-pool wrapper | source-code-reviewed |
| [#188](items/188/) | U256 balance addition overflow on CALL, CREATE/CREATE2, SELFDESTRUCT, and withdrawals | source-code-reviewed |
| [#189](items/189/) | Unshipped evm2 post-v1.0.0 consensus and parallel-BAL bugs live in reth | source-code-reviewed |
| [#190](items/190/) | evm2-jit soundness, EIP-8037 gas-spill overflow, and crash bugs in reth --jit | source-code-reviewed |
| [#191](items/191/) | ethrex/main unmerged v34.0.0 canonical-cache, FCU-lock, and pre-commit persistence bugs | source-code-reviewed |
| [#192](items/192/) | EIP-8037 total tx gas cap (2^32 - 1) and system-call state-gas reservoir split | source-code-reviewed |
| [#193](items/193/) | Loose RLP nested list-limit check (C2C20102) and wrong-kind empty decoding across all six clients | source-code-reviewed |
| [#194](items/194/) | System-call isolation — EIP-1153 transient storage, coinbase==system-contract, call ordering, and delegated system contracts | source-code-reviewed |
| [#195](items/195/) | Header and transaction validation numeric overflows, scalar width bounds, and secp256k1 r in [n, p) | source-code-reviewed |
| [#196](items/196/) | Same-block remove/recreate storage persistence, precompile bytecode inspection, pre-Prague EIP-7702 gating, and early Hegota fork-gating bleed | source-code-reviewed |
| [#197](items/197/) | ethrex LEVM pure-Rust TCO interpreter, deferred i64 gas, and fused superinstructions | source-code-reviewed |
| [#198](items/198/) | ethrex LEVM canonical speculative replay (WarmedTx), SlotEntry/TcoSlotCache, inline TransientStorage, and FlatStateCache | source-code-reviewed |
| [#199](items/199/) | Erigon noMaterialize/calleeMemo/output-buffer/MULMOD/DeriveListRoot optimizations and Geth PGO-inlined interpreter | source-code-reviewed |
| [#200](items/200/) | Reth speculative prewarm-reuse & wipe-marker-free sparse trie, and Besu EVM v2 / pow2 UInt256 arithmetic | source-code-reviewed |
| [#201](items/201/) | MODEXP precompile (0x05) — custom prime-inversion shortcuts, Montgomery routing, and Osaka gas saturation | source-code-reviewed |
| [#202](items/202/) | KZG point evaluation precompile (0x0a) — custom blst/fixed-G2 rewrites replacing c-kzg | source-code-reviewed |
| [#203](items/203/) | BN254 precompiles (0x06/0x07/0x08) — custom G2 psi-endomorphism subgroup checks, affine AddG1, GLV, and ADX assembly | source-code-reviewed |
| [#204](items/204/) | Precompile result caches, SIMD JUMPDEST / noPushBefore analysis, and custom EXP / u256_div fast paths | source-code-reviewed |
| [#205](items/205/) | EIP-2780 runtime gas phase, deferred EIP-7702 authorization metering, and ACCOUNT_WRITE deduplication at Amsterdam | source-code-reviewed |
| [#206](items/206/) | EIP-8037 cross-frame state-gas spill repayment, exceptional-halt credit burning, CALLCODE refund target, and calldata-floor base anchor | source-code-reviewed |
| [#207](items/207/) | EIP-8038 Amsterdam gas schedule constants and cold SSTORE gas-before-read BAL gate | source-code-reviewed |
| [#208](items/208/) | EIP-8282 builder execution requests, EIP-7997 removal, and EIP-7954 64 KiB / 128 KiB code size limits at Amsterdam | source-code-reviewed |
| [#209](items/209/) | EIP-7928 BAL strict RLP validation, byte caps at 200M gas, >65,535 account changes, and no-fallback parallel BAL parity | source-code-reviewed |
| [#210](items/210/) | EIP-7708 / EIP-8246 destroyed coinbase fee ordering, destroyed sender gas refund, burn-log ordering, and survivor storage wipes | source-code-reviewed |
