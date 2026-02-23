# Uniswap V2/V3 Swap & Contract Deploy Benchmarks

23 February 2026

## What Was Done

Added 3 new benchmark categories to the SDM opgas benchmark (`op-acceptance-tests/tests/sdm/bench_test.go`):

1. **`uniswap_v2_swap`** — `swapExactTokensForTokens` on V2 Router (reserves update via SSTORE, 2 token transfers, events)
2. **`uniswap_v3_swap`** — `exactInputSingle` on V3 SwapRouter (tick state updates, sqrt price math, token transfers)
3. **`contract_deploy`** — Deploy a fresh TestERC20 contract each iteration (CREATE opcode, code storage)

These complement the existing 4 synthetic categories (`eoa_transfer`, `compute_heavy`, `event_emitter`, `state_bloat`) with realistic DeFi workloads.

## Files Created

### `op-acceptance-tests/tests/sdm/uniswap_bytecodes.go`
Compiled bytecodes (Forge, optimizer 200 runs) for:
- **TestERC20** (0.8.x) — Minimal mintable ERC20 with public `mint`
- **UniswapV2Factory** (0.5.16) — constructor: `(address _feeToSetter)`
- **UniswapV2Router02** (0.6.6) — constructor: `(address _factory, address _WETH)`
- **UniswapV3Factory** (0.7.6) — no constructor args
- **SwapRouter** (0.7.6) — constructor: `(address _factory, address _WETH9)`
- **V3LiquidityHelper** (0.7.6) — custom contract implementing `uniswapV3MintCallback`

Source contracts compiled from a temp Forge project at `/tmp/sdm-uniswap-contracts/` with dependencies:
- `Uniswap/v2-core`, `Uniswap/v2-periphery`, `Uniswap/v3-core`, `Uniswap/v3-periphery`
- `OpenZeppelin/openzeppelin-contracts@v3.4.2`, `Uniswap/solidity-lib`

## Files Modified

### `op-acceptance-tests/tests/sdm/bench_test.go`
- **New imports**: `accounts/abi`, `core/types`, `crypto` from go-ethereum
- **New w3 function selectors**: `mint`, `approve`, `addLiquidity` (V2/V3), `swapExactTokensForTokens`, `createPool`, `initialize`
- **`uniswapSetup` struct** — holds all deployed contract addresses
- **`setupUniswap(t, alice)`** — orchestrates full deployment:
  1. Deploy 2 TestERC20 tokens (sorted so tokenA < tokenB for V3)
  2. Mint 1e24 (1M tokens) to alice per token
  3. Deploy WETH
  4. V2: Factory → Router → approve → addLiquidity (100K each side)
  5. V3: Factory → createPool(fee=3000) → initialize(sqrtPriceX96=2^96) → V3Helper → mint tokens to helper → addLiquidity(full range ±887220, L=1e22) → SwapRouter → approve
- **New helpers**: `deployWithArgs`, `abiEncode`, `mustEncode`, `encodeExactInputSingle`, `extractPoolAddress`
- **3 new switch cases** in benchmark loop
- **`encodeExactInputSingle`** — manual method ID + ABI encoding (avoids w3 tuple ambiguity)
- **`extractPoolAddress`** — parses `PoolCreated` event from V3 Factory receipt

### `op-acceptance-tests/tests/sdm/visualize.py`
Added colors for new categories:
- `uniswap_v2_swap`: `#DD8452` (orange)
- `uniswap_v3_swap`: `#937860` (brown)
- `contract_deploy`: `#DA8BC3` (pink)

## Key Design Decisions

- **V3 pool address extraction**: From `PoolCreated` event log (robust against init code hash changes)
- **V3 liquidity**: Full-range ticks (±887220), L=1e22 for <0.02% price impact per 1-token swap
- **exactInputSingle encoding**: Manual method ID + `abi.Arguments.Pack` (static tuple = flat encoding) to avoid w3 struct/tuple edge cases
- **Optimizer**: 200 runs, matching production Uniswap deployments and keeping V2Router under 24KB EIP-170 limit
- **V3LiquidityHelper**: Custom contract that implements `uniswapV3MintCallback` — tokens minted directly to helper, then helper transfers to pool in callback

## Running

```bash
cd op-acceptance-tests
SDM_BENCH_OUTPUT=/tmp/sdm_bench_uniswap.jsonl go test ./tests/sdm/ -run TestSDMBenchmark -v -count=1 -timeout 10m
grep '"type":"summary"' /tmp/sdm_bench_uniswap.jsonl
python3 tests/sdm/visualize.py --input /tmp/sdm_bench_uniswap.jsonl --output /tmp/sdm_report_uniswap.png
```

## Expected Results

- V2/V3 swaps: moderate refund ratios (mix of SSTORE, computation, events)
- Contract deploys: high refund ratios (mostly calldata/code storage, little computation)
- With the SSTORE fix from PoC2, swaps triggering storage writes may see reduced refunds
