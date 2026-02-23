# Plan: Add Uniswap V2/V3 Swap and Contract Deployment Benchmark Categories

## Context

The SDM opgas benchmark (`op-acceptance-tests/tests/sdm/bench_test.go`) currently tests 4 categories of transactions: `eoa_transfer`, `compute_heavy`, `event_emitter`, and `state_bloat`. These are synthetic workloads. We need to add realistic DeFi workloads — Uniswap V2 swaps, V3 swaps, and contract deployments — to understand how the OPGas refund model behaves on production-representative transactions (which involve a mix of storage writes, computation, and event emission).

## New Benchmark Categories

1. **`uniswap_v2_swap`** — `swapExactTokensForTokens` on V2 Router (reserves update via SSTORE, 2 token transfers, events)
2. **`uniswap_v3_swap`** — `exactInputSingle` on V3 SwapRouter (tick state updates, sqrt price math, token transfers)
3. **`contract_deploy`** — Deploy a fresh TestERC20 contract each iteration (CREATE opcode, code storage)

## Files to Create

### 1. `op-acceptance-tests/tests/sdm/contracts/` — Forge project for compilation

Small Forge project to compile all needed contracts and extract bytecodes:

- **`foundry.toml`** — Multi-profile config (Solidity 0.6.6 for V2, 0.7.6 for V3, 0.8.x for TestERC20)
- **`src/TestERC20.sol`** — Minimal mintable ERC20 (public `mint`, standard `approve`/`transfer`/`transferFrom`)
- **`src/V3LiquidityHelper.sol`** — Implements `uniswapV3MintCallback` to add liquidity to V3 pools
- Dependencies: `@uniswap/v2-core`, `@uniswap/v2-periphery`, `@uniswap/v3-core`, `@uniswap/v3-periphery`
- **`extract_bytecodes.sh`** — Script to compile and print bytecodes for embedding in Go

Contracts to compile:
| Contract | Source | Constructor Args |
|----------|--------|-----------------|
| TestERC20 | Custom | `(string name, string symbol)` |
| UniswapV2Factory | v2-core | `(address _feeToSetter)` |
| UniswapV2Router02 | v2-periphery | `(address _factory, address _WETH)` |
| UniswapV3Factory | v3-core | none |
| SwapRouter | v3-periphery | `(address _factory, address _WETH9)` |
| V3LiquidityHelper | Custom | none |

### 2. `op-acceptance-tests/tests/sdm/uniswap_bytecodes.go` — Embedded bytecodes

All compiled bytecodes as `const` hex strings with Solidity source in comments (same pattern as `computeHeavyBin`/`stateBloatBin`).

## Files to Modify

### 3. `op-acceptance-tests/tests/sdm/bench_test.go`

**Add to var block** — new w3 function selectors:
```go
funcMint             = w3.MustNewFunc("mint(address,uint256)", "")
funcApprove          = w3.MustNewFunc("approve(address,uint256)", "bool")
funcAddLiquidityV2   = w3.MustNewFunc("addLiquidity(address,address,uint256,uint256,uint256,uint256,address,uint256)", "uint256,uint256,uint256")
funcSwapV2           = w3.MustNewFunc("swapExactTokensForTokens(uint256,uint256,address[],address,uint256)", "uint256[]")
funcCreatePoolV3     = w3.MustNewFunc("createPool(address,address,uint24)", "address")
funcInitialize       = w3.MustNewFunc("initialize(uint160)", "")
funcExactInputSingle = w3.MustNewFunc("exactInputSingle((address,address,uint24,address,uint256,uint256,uint256,uint160))", "uint256")
funcAddLiquidityV3   = w3.MustNewFunc("addLiquidity(address,int24,int24,uint128)", "")
```

**Add struct** for V3 tuple encoding:
```go
type ExactInputSingleParams struct {
    TokenIn, TokenOut          common.Address
    Fee                        *big.Int
    Recipient                  common.Address
    Deadline, AmountIn         *big.Int
    AmountOutMinimum           *big.Int
    SqrtPriceLimitX96          *big.Int
}
```

**Add helper functions**:
- `deployWithArgs(t, eoa, hexBytecode, constructorArgs []byte)` — deploy with constructor args
- `abiEncodeArgs(types []string, values ...interface{})` — encode constructor arguments
- `encodeMint`, `encodeApprove`, `encodeAddLiquidityV2`, `encodeSwapV2`, `encodeExactInputSingle`

**Add setup struct and methods**:
```go
type uniswapSetup struct {
    tokenA, tokenB, weth                    common.Address
    v2Factory, v2Router                     common.Address
    v3Factory, v3Pool, swapRouter, v3Helper common.Address
}
```

- `setupUniswap(t, alice)` — orchestrates the full deployment sequence:
  1. Deploy 2 TestERC20 tokens, ensure tokenA < tokenB (V3 ordering requirement)
  2. Mint 1,000,000 tokens of each to alice
  3. Deploy WETH via `alice.DeployWETH()`
  4. **V2**: Deploy Factory(alice) → Router(factory, weth) → approve Router → addLiquidity(100K each side)
  5. **V3**: Deploy Factory → createPool(tokenA, tokenB, fee=3000) → initialize(sqrtPriceX96=2^96 for 1:1) → Deploy V3LiquidityHelper → approve helper → addLiquidity(full range ticks -887220..887220) → Deploy SwapRouter(factory, weth) → approve SwapRouter

**Modify `TestSDMBenchmark`**:
- Call `setupUniswap(t, alice)` after existing contract deployments
- Expand `categories` to include the 3 new entries
- Add switch cases:
  - `uniswap_v2_swap`: swap 1 token via `router.swapExactTokensForTokens(1e18, 0, [tokenA, tokenB], alice, maxDeadline)`
  - `uniswap_v3_swap`: swap 1 token via `swapRouter.exactInputSingle({tokenA, tokenB, 3000, alice, maxDeadline, 1e18, 0, 0})`
  - `contract_deploy`: `alice.Transact(alice.Plan(), txplan.WithData(testERC20Bin + constructorArgs))`

**Pool sizing**: 100K tokens each side in V2, ~1M effective in V3. With 10 swaps of 1 token each, price impact is < 0.01% — gas measurements stay consistent across iterations.

### 4. `op-acceptance-tests/tests/sdm/visualize.py`

Add colors for new categories:
```python
"uniswap_v2_swap": "#DD8452",   # Orange
"uniswap_v3_swap": "#937860",   # Brown
"contract_deploy": "#DA8BC3",   # Pink
```

No other visualizer changes needed — it already handles arbitrary categories dynamically.

## V3 Pool Address Extraction

Extract the pool address from the `PoolCreated` event log in the `createPool` receipt (more robust than computing CREATE2 with a hardcoded init code hash that may differ across compiler versions).

## Implementation Order

1. Create forge project in `contracts/`, compile all 6 contracts, extract bytecodes
2. Create `uniswap_bytecodes.go` with embedded bytecodes
3. Add helper functions and encoding utilities to `bench_test.go`
4. Add `uniswapSetup` struct and setup methods
5. Modify `TestSDMBenchmark` — call setup, add 3 new switch cases
6. Update `visualize.py` colors

## Verification

```bash
cd op-acceptance-tests

# 1. Run benchmark
SDM_BENCH_OUTPUT=/tmp/sdm_bench_uniswap.jsonl go test ./tests/sdm/ -run TestSDMBenchmark -v -count=1 -timeout 10m

# 2. Check new categories appear
grep '"type":"summary"' /tmp/sdm_bench_uniswap.jsonl

# 3. Visualize
python3 tests/sdm/visualize.py --input /tmp/sdm_bench_uniswap.jsonl --output /tmp/sdm_report_uniswap.png
open /tmp/sdm_report_uniswap.png
```

Expected: V2/V3 swaps show moderate refund ratios (they involve a mix of SSTORE, computation, and events). Contract deploys should show high refund ratios (mostly calldata/code storage, little computation). With the SSTORE fix from PoC2, swaps that trigger many storage writes may see reduced refunds.
