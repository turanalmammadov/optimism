# Plan: Evaluating the Storage Formula for Cutting OPGas Refunds

25 February 2026

## Current State

The current storage-cutoff formula in `op-geth/core/state_transition.go` is a **binary kill-switch** with two hardcoded thresholds:

```go
const (
    opSstoreRatioThreshold = 0.5  // SSTORE gas / total gas used
    opSstoreCountThreshold = 20   // absolute SSTORE count
)
```

If **either** threshold is exceeded, the OPGas refund is **zeroed entirely**. Benchmark results show:
- `state_bloat` (50 SSTOREs): refund drops from 86.4% → 0%
- `compute_heavy` (0 SSTOREs): stays at ~70%
- `uniswap_v2_swap` / `uniswap_v3_swap`: untested against thresholds in detail

## Key Problems to Evaluate

1. **Binary cliff is too coarse** — a tx with 21 SSTOREs gets zero refund; one with 20 gets full refund. Real DeFi txs (Uniswap V3 swaps) do ~5–15 SSTOREs but also substantial computation. The cliff may punish legitimate users.

2. **Thresholds are arbitrary** — 50% ratio and 20-count were picked without empirical calibration against real chain data.

3. **SSTORE gas tracking double-counts** — the `SstoreGas` accumulation in `operations_acl.go` adds `cost + WarmStorageReadCostEIP2929` (sum of cold access + SSTORE cost), which may overcount the "storage" portion vs what the EVM actually charges.

4. **No SLOAD tracking** — only writes (SSTORE) are tracked. SLOADs also consume gas and indicate storage dependency, but are currently invisible to the formula.

5. **No gradual discount** — the formula doesn't support partial refund reduction (e.g., refund × (1 - storageWeight)).

---

## Evaluation Plan

### Phase 1: Data Collection on Real Chains (no code changes)

**Goal**: Understand the storage profile of real transactions to calibrate thresholds.

1. **Replay historical blocks from Base/OPM/Unichain** (using the existing replay infrastructure from `BENCHMARKING_STRATEGY.md` section 2a):
   - For each tx, record: `SstoreCount`, `SstoreGas`, `SloadCount`, `SloadGas`, `totalGasUsed`, `wallClockMicros`, `to` address, tx type.
   - Output as JSONL/Parquet.

2. **Classify transactions** using the "good/bad actors" framework (section 1 of `BENCHMARKING_STRATEGY.md`):
   - Tag each tx by interaction target (Uniswap routers = good, XEN-like = bad, etc.)
   - This gives labeled data to test formula fairness.

3. **Compute distributions**:
   - Histogram of `SstoreCount` per tx across all real txs.
   - Histogram of `SstoreGas / totalGas` ratio.
   - Joint distribution: scatter plot of (SstoreCount, SstoreGas/totalGas) color-coded by good/bad.
   - **Key question**: Where do "good" DeFi txs (Uniswap swaps, bridges) cluster vs "bad" txs (XEN, state-bloat)?

### Phase 2: Threshold Sensitivity Analysis (analytical, no code changes)

**Goal**: Find threshold values that maximize "good tx refunds" while minimizing "bad tx refunds."

1. **Simulate the formula** offline on the Phase 1 dataset:
   - For each tx, compute: `would_get_refund(count_threshold, ratio_threshold)` → boolean.
   - Sweep `count_threshold` ∈ {5, 10, 15, 20, 30, 50, 100} and `ratio_threshold` ∈ {0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8}.
   - For each (count, ratio) pair, compute:
     - **True positive rate**: % of "good" txs that still get refunds.
     - **False negative rate**: % of "good" txs incorrectly denied refunds.
     - **True negative rate**: % of "bad" txs correctly denied refunds.
     - **False positive rate**: % of "bad" txs that slip through and get refunds.
   - Plot as ROC-like curves or heatmaps.

2. **Evaluate the cliff problem**:
   - Compute the refund delta at the boundary (tx with N SSTOREs gets full refund, N+1 gets zero).
   - Quantify how much ETH this cliff costs users at the boundary.
   - Compare against a **graduated formula** (see Phase 3).

3. **Evaluate SSTORE gas accounting accuracy**:
   - Compare `evm.SstoreGas` (as currently accumulated) against the actual gas charged per SSTORE opcode in the interpreter loop.
   - Check if the `operations_acl.go` additions (`cost + WarmStorageReadCostEIP2929`) are double-counting cold-access costs.

### Phase 3: Alternative Formula Design (design + prototype)

**Goal**: Design and compare graduated alternatives to the binary cutoff.

**Option A: Linear taper**
```
storageWeight = clamp(SstoreGas / totalGas, 0, 1)
effectiveRefund = baseRefund × (1 - storageWeight)
```
Smooth degradation — a tx that is 30% SSTORE gas keeps 70% of its refund.

**Option B: Tiered thresholds**
```
if SstoreCount <= 10:   refund = 100%
if SstoreCount <= 30:   refund = 50%
if SstoreCount <= 50:   refund = 25%
if SstoreCount > 50:    refund = 0%
```
Discrete but less cliff-like.

**Option C: Combined weighted score**
```
storageScore = α × (SstoreGas / totalGas) + β × min(SstoreCount / maxCount, 1)
effectiveRefund = baseRefund × max(1 - storageScore, 0)
```
Tunable with α, β parameters calibrated from Phase 2 data.

**Option D: Include SLOADs** (requires new tracking)
```
storageScore = (SstoreGas + γ × SloadGas) / totalGas
```
SLOADs have lower state-growth impact than SSTOREs but still indicate storage-heavy tx. γ < 1 weights them lower.

For each option:
1. Implement as an offline simulation on the Phase 1 dataset.
2. Compute the same good/bad classification metrics from Phase 2.
3. Pick the best performer(s) for on-chain prototyping.

### Phase 4: On-Chain Validation (code changes in op-geth + benchmarks)

**Goal**: Validate the chosen formula against the existing benchmark suite.

1. **Implement the winning formula** in `op-geth/core/state_transition.go`, replacing the current binary check.

2. **Extend the existing benchmark** (`bench_test.go`) with edge-case categories:
   - `mixed_storage_compute`: contract that does N SSTOREs + M keccak loops (parameterized).
   - `uniswap_v3_multi_hop`: multi-hop swap (more SSTOREs than single swap).
   - `storage_at_boundary`: exactly at threshold count (e.g., 19, 20, 21 SSTOREs).
   - `warm_sstore_heavy`: many SSTOREs to already-warm slots (lower gas per SSTORE).

3. **Run the full benchmark suite** and compare:
   - Old binary formula results vs new graduated formula results.
   - Uniswap V2/V3 refund ratios should stay reasonable (not zeroed).
   - State bloat refund should still be near 0%.

4. **Replay validation**: Re-run Phase 1 replay with the new formula active (via `--from-block`/`--to-block` replay command) and compare effective gas across all transactions.

### Phase 5: Adversarial Testing

**Goal**: Ensure the formula can't be gamed.

1. **Gaming the graduated formula**: Can an attacker split a 100-SSTORE tx into 5 × 20-SSTORE txs to stay under thresholds? Analyze per-tx vs per-block storage budgets.

2. **Warm-slot exploitation**: Repeatedly writing to the same storage slot is cheaper in gas but still counts as state access. Does the formula handle this correctly?

3. **Cross-contract SSTORE hiding**: Delegatecall to a helper that does SSTOREs — does `evm.SstoreCount` track across call depth? (It should, since it's on the EVM instance, not the call frame.)

4. **Minimal-SSTORE state growth**: A single SSTORE to a new slot creates permanent state. Even 1 SSTORE per tx across millions of txs = significant state growth if refunded. Should there be a per-block or per-epoch storage budget instead?

---

## Deliverables

| Phase | Output | Effort |
|-------|--------|--------|
| 1 | JSONL dataset of SSTORE/SLOAD profiles for 3-6 months of Base/OPM blocks | 3-5 days |
| 2 | Sensitivity analysis report + heatmaps + recommended threshold ranges | 2-3 days |
| 3 | Comparison of 4 formula options on real data, with metrics | 2-3 days |
| 4 | Updated op-geth implementation + benchmark results | 3-5 days |
| 5 | Adversarial test suite + findings report | 2-3 days |

**Total**: ~2-3 weeks

## Decision Criteria

The formula is ready for production consideration when:
- [ ] "Good" DeFi txs (Uniswap, bridges, DEX aggregators) retain ≥60% of their wall-clock refund
- [ ] "Bad" state-bloat txs (XEN-like, pure SSTORE spam) retain ≤5% of their refund
- [ ] No cliff effects > 10% refund delta between adjacent SSTORE counts
- [ ] Formula is monotonic: more storage → less refund (no inversions)
- [ ] Cross-call-depth SSTORE tracking is verified correct
- [ ] Adversarial splitting attack is bounded (per-block budget or diminishing returns)

## Related Documents

- [BENCHMARKING_STRATEGY.md](BENCHMARKING_STRATEGY.md) — Overall SDM benchmarking strategy
- [PLAN_TRACK_SSTORE_OPS.md](PLAN_TRACK_SSTORE_OPS.md) — Original plan for SSTORE tracking implementation
- [SUMMARY_TRACK_SSTORE_OPS.md](SUMMARY_TRACK_SSTORE_OPS.md) — Summary of the binary cutoff implementation
- [POC1_REVIEW.md](POC1_REVIEW.md) — PoC1 review identifying the storage-refund concern
- [UNISWAP_BENCHMARKS.md](UNISWAP_BENCHMARKS.md) — Uniswap V2/V3 benchmark categories
