# item45b — live Kurtosis fork demo

A two-client Kurtosis devnet (`reth+lighthouse` vs `geth+lighthouse`) that
demonstrates the **revm `fake_exponential` u128-overflow consensus split**
catalogued in [`items/045b/README.md`](../../items/045b/README.md).

## What it shows

Once `excess_blob_gas` crosses **284,284,039**, the two ELs compute different
`BLOBBASEFEE` values:

| client | BLOBBASEFEE pushed onto stack |
|---|---|
| geth (BigInt truth) | `4,513,890,120,847,598,646,169,468` |
| reth/revm (u128 wrap) | `2,232,503,661,301,042,500,055,690` |

The pre-deployed contract at `0x000000000000000000000000000000000000c0de`
(bytecode `4a5f5500` = `BLOBBASEFEE; PUSH0; SSTORE; STOP`) writes that value
into storage slot 0, so the divergence is visible via a single
`eth_getStorageAt` on each client.

Validator stake is split 50/50, so this is an actual consensus fork — each
client rejects the other's blocks and the chain bisects.

## Prereqs

- Kurtosis CLI (apt repo `https://sdk.kurtosis.com/kurtosis-cli-release-artifacts/`)
- Docker daemon running (used by Kurtosis and by the foundry container that
  sends the txs).

## Run

```bash
./run.sh             # ~3-5 min: pulls EL/CL images, builds genesis, starts everything
./spam-blobs.sh      # ~15-20 min: pumps 9-blob txs until excess_blob_gas >= 284,284,039
./trigger.sh         # 1 tx: regular EOA call to the witness contract
./observe.sh         # reads storage[0] on both ELs; expect divergence
```

After observing the fork:

```bash
./cleanup.sh         # tear down the enclave
```

## Inspecting

```bash
kurtosis enclave inspect item45b-fork
kurtosis service logs item45b-fork el-1-geth-lighthouse
kurtosis service logs item45b-fork el-2-reth-lighthouse
```

The `dora` block explorer is included as an additional service; its URL
appears in `enclave inspect` output under `dora`.

## Tuning

`network_params.yaml` notes the knobs. The most useful ones to change:

- `seconds_per_slot` — lower = faster divergence (lighthouse usually accepts
  down to 4s; below that things get fragile).
- `target_blobs_per_block_electra` / `max_blobs_per_block_electra` — wider
  gap = more excess-blob-gas growth per block.
- **Do not change** `base_fee_update_fraction_electra` — the
  `284,284,039` threshold was computed against the spec's `5,007,716` and
  any other value moves the threshold.
