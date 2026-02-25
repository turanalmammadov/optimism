package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func main() {
	rpcURL := flag.String("rpc", "http://localhost:8545", "RPC endpoint of local modified op-geth")
	fromBlockStr := flag.String("from-block", "", "Start block (hex, decimal, 'latest', or 'latest-N')")
	toBlockStr := flag.String("to-block", "", "End block (hex, decimal, 'latest', or 'latest-N')")
	topN := flag.Int("top", 10, "Number of top transactions per ranking")
	output := flag.String("output", "/tmp/sdm_profile.jsonl", "Output JSONL file path")
	flag.Parse()

	if *fromBlockStr == "" || *toBlockStr == "" {
		fmt.Fprintf(os.Stderr, "Usage: sdm-profiler --from-block N --to-block M [flags]\n")
		flag.PrintDefaults()
		os.Exit(1)
	}

	client := newRPCClient(*rpcURL)

	fromBlock, err := resolveBlockNum(client, *fromBlockStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error resolving --from-block: %v\n", err)
		os.Exit(1)
	}
	toBlock, err := resolveBlockNum(client, *toBlockStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error resolving --to-block: %v\n", err)
		os.Exit(1)
	}

	if fromBlock > toBlock {
		fmt.Fprintf(os.Stderr, "Error: --from-block (%d) > --to-block (%d)\n", fromBlock, toBlock)
		os.Exit(1)
	}

	outFile, err := os.Create(*output)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating output file: %v\n", err)
		os.Exit(1)
	}
	defer outFile.Close()

	enc := json.NewEncoder(outFile)
	var allProfiles []TxProfile
	totalTxs := 0

	fmt.Fprintf(os.Stderr, "Profiling blocks %d to %d (%d blocks)\n", fromBlock, toBlock, toBlock-fromBlock+1)

	for blockNum := fromBlock; blockNum <= toBlock; blockNum++ {
		fmt.Fprintf(os.Stderr, "  Block %d ...", blockNum)

		tracerResults, err := client.traceBlock(blockNum)
		if err != nil {
			fmt.Fprintf(os.Stderr, " error: %v\n", err)
			os.Exit(1)
		}

		fmt.Fprintf(os.Stderr, " %d txs\n", len(tracerResults))

		for i, tr := range tracerResults {
			to := ""
			if tr.To != nil {
				to = *tr.To
			}

			profile := TxProfile{
				Type:            "tx",
				BlockNum:        blockNum,
				TxIndex:         i,
				TxHash:          tr.TxHash,
				From:            tr.From,
				To:              to,
				GasUsed:         tr.GasUsed,
				OPGasRefund:     tr.OPGasRefund,
				EffectiveGas:    tr.EffectiveGas,
				RefundRatio:     tr.RefundRatio,
				SstoreCount:     tr.SstoreCount,
				SstoreGas:       tr.SstoreGas,
				SstoreRatio:     tr.SstoreRatio,
				StorageHeavy:    tr.StorageHeavy,
				WallClockMicros: tr.WallClockMicros,
				CalldataLen:     tr.CalldataLen,
				Status:          tr.Status,
			}

			if err := enc.Encode(profile); err != nil {
				fmt.Fprintf(os.Stderr, "Error writing profile: %v\n", err)
				os.Exit(1)
			}
			allProfiles = append(allProfiles, profile)
			totalTxs++
		}
	}

	// Write summaries
	fmt.Fprintf(os.Stderr, "Writing summaries for %d transactions (top %d per ranking)...\n", totalTxs, *topN)
	if err := writeSummaries(outFile, allProfiles, *topN); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing summaries: %v\n", err)
		os.Exit(1)
	}

	fmt.Fprintf(os.Stderr, "Done. Output: %s (%d txs across %d blocks)\n", *output, totalTxs, toBlock-fromBlock+1)
}

// resolveBlockNum parses a block number string which can be:
// - "latest" → fetches current block number
// - "latest-N" → fetches current block number minus N
// - "0x..." → hex block number
// - decimal string
func resolveBlockNum(client *rpcClient, s string) (uint64, error) {
	s = strings.TrimSpace(s)

	if s == "latest" {
		return client.getBlockNumber()
	}
	if strings.HasPrefix(s, "latest-") {
		offset, err := strconv.ParseUint(strings.TrimPrefix(s, "latest-"), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid latest-N offset: %w", err)
		}
		latest, err := client.getBlockNumber()
		if err != nil {
			return 0, err
		}
		if offset > latest {
			return 0, fmt.Errorf("offset %d exceeds latest block %d", offset, latest)
		}
		return latest - offset, nil
	}
	return parseBlockNum(s)
}

// parseBlockNum parses a hex or decimal block number.
func parseBlockNum(s string) (uint64, error) {
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return strconv.ParseUint(s[2:], 16, 64)
	}
	return strconv.ParseUint(s, 10, 64)
}

// parseHexUint64 parses a "0x..." hex string to uint64.
func parseHexUint64(s string) (uint64, error) {
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	return strconv.ParseUint(s, 16, 64)
}
