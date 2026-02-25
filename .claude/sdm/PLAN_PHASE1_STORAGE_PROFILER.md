# Phase 1: SDM Storage Profiler — Implementation Plan

25 February 2026

## Goal

Build a CLI tool (`sdm-profiler`) that profiles SSTORE usage and opgas refund behavior of real OPM transactions by re-executing them through the modified op-geth EVM (with wall-clock measurement, SSTORE tracking, and opgas refund calculation).

## Architecture

```
sdm-profiler --rpc http://localhost:8545 --from-block N --to-block M --top 20 --output profile.jsonl
  │
  └── native storageProfileTracer via debug_traceBlockByNumber on local modified op-geth
      └── innerExecute() computes wall-clock, opgas refund, storage cutoff
      └── OnTxEnd(receipt) captures: opGasRefund, sstoreCount, sstoreGas, wallClockMicros, storageHeavy
```

Requires running the modified op-geth (`nonsense/opgas-geth` branch) as the local node. The node must have state for the requested block range (regular node = recent ~128 blocks).

## Changes Required

### op-geth (nonsense/opgas-geth branch) — 4 files

1. **`core/state_transition.go`** — Add to `ExecutionResult`:
   - `SstoreCount uint64`
   - `SstoreGas uint64`
   - `WallClockMicros int64`
   - `StorageHeavy bool`
   Populate in `innerExecute()` return statements.

2. **`core/types/receipt.go`** — Add non-consensus fields to `Receipt`:
   - `SstoreCount uint64`
   - `SstoreGas uint64`
   - `WallClockMicros int64`
   - `StorageHeavy bool`

3. **`core/state_processor.go`** — In `MakeReceipt()`, forward fields from `ExecutionResult` to `Receipt`.

4. **`eth/tracers/native/storage_profile.go`** — New native tracer `storageProfileTracer`:
   - `OnTxStart`: record tx metadata
   - `OnTxEnd(receipt)`: capture opgas fields from receipt, emit per-tx result
   - `GetResult`: return JSON array of per-tx profiles

### optimism repo — new CLI tool

5. **`op-chain-ops/cmd/sdm-profiler/`**:
   - `main.go` — CLI flags, block loop, output
   - `rpc.go` — RPC client (getBlock, traceBlock, getReceipts)
   - `types.go` — TxProfile, Summary structs
   - `summary.go` — Top-N extraction, histograms, per-address aggregation

## CLI Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--rpc` | `http://localhost:8545` | RPC endpoint of local modified op-geth |
| `--from-block` | (required) | Start block (hex, decimal, or `latest`, `latest-N`) |
| `--to-block` | (required) | End block (inclusive) |
| `--top` | `10` | Number of top transactions to show per ranking |
| `--output` | `/tmp/sdm_profile.jsonl` | Output JSONL file path |

## Per-tx JSONL Output

```json
{
  "type": "tx",
  "blockNum": 148372915,
  "txIndex": 1,
  "txHash": "0xb4c7...",
  "from": "0xb845...",
  "to": "0x63f8...",
  "gasUsed": 458390,
  "opGasRefund": 0,
  "effectiveGas": 458390,
  "refundRatio": 0.0,
  "sstoreCount": 78,
  "sstoreGas": 226600,
  "sstoreRatio": 0.494,
  "storageHeavy": true,
  "wallClockMicros": 1450,
  "calldataLen": 1234
}
```

## Summary Output (written to same JSONL after all tx records)

Top-N rankings (configurable via `--top`):
- Top N txs by `sstoreCount` (most storage writes)
- Top N txs by `sstoreRatio` (most storage-dominated)
- Top N txs by `gasUsed` (most expensive)
- Top N txs by `refundRatio` DESC (most benefit from opgas)
- Top N txs by `refundRatio` ASC where `storageHeavy=true` (penalized by cutoff)

Distribution histograms:
- `sstoreCount` buckets: 0, 1-5, 6-10, 11-20, 21-50, 51-100, 100+
- `sstoreRatio` buckets: 0%, 0-10%, 10-25%, 25-50%, 50-75%, 75-100%
- `refundRatio` buckets: 0%, 0-10%, 10-25%, 25-50%, 50-75%, 75-100%

Per-`to`-address aggregation:
- For each unique `to` address: tx count, total SSTOREs, avg sstoreRatio, avg refundRatio

## Verification

```bash
# Build modified op-geth and swap binary on local OPM node
cd /Users/nonsenseop/code/src/github.com/ethereum-optimism/op-geth
go build -o geth ./cmd/geth
# ... replace node binary, restart, let it sync to head ...

# Build profiler
cd /Users/nonsenseop/code/src/github.com/ethereum-optimism/optimism/op-chain-ops
go build ./cmd/sdm-profiler/

# Run against 1 block
./cmd/sdm-profiler/sdm-profiler \
  --rpc http://localhost:8545 \
  --from-block latest --to-block latest \
  --top 20 \
  --output /tmp/sdm_profile.jsonl

# Inspect
head -5 /tmp/sdm_profile.jsonl | python3 -m json.tool
grep '"type":"top_' /tmp/sdm_profile.jsonl
grep '"type":"histogram"' /tmp/sdm_profile.jsonl
```

## Related Documents

- [PLAN_EVALUATE_STORAGE_FORMULA.md](PLAN_EVALUATE_STORAGE_FORMULA.md)
- [BENCHMARKING_STRATEGY.md](BENCHMARKING_STRATEGY.md)
- [SUMMARY_TRACK_SSTORE_OPS.md](SUMMARY_TRACK_SSTORE_OPS.md)
