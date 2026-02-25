package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type rpcClient struct {
	url    string
	client *http.Client
}

func newRPCClient(url string) *rpcClient {
	return &rpcClient{
		url: url,
		client: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

type jsonrpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params"`
	ID      int         `json:"id"`
}

type jsonrpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	Result  json.RawMessage `json:"result"`
	Error   *jsonrpcError   `json:"error,omitempty"`
	ID      int             `json:"id"`
}

type jsonrpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (c *rpcClient) call(method string, params interface{}) (json.RawMessage, error) {
	req := jsonrpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
		ID:      1,
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	resp, err := c.client.Post(c.url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("http post: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	var rpcResp jsonrpcResponse
	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

// getBlockNumber returns the latest block number.
func (c *rpcClient) getBlockNumber() (uint64, error) {
	result, err := c.call("eth_blockNumber", []interface{}{})
	if err != nil {
		return 0, err
	}
	var hex string
	if err := json.Unmarshal(result, &hex); err != nil {
		return 0, fmt.Errorf("unmarshal block number: %w", err)
	}
	return parseHexUint64(hex)
}

// traceBlockResult is one entry in the debug_traceBlockByNumber array response.
type traceBlockResult struct {
	TxHash string          `json:"txHash"`
	Result json.RawMessage `json:"result"`
}

// traceBlock calls debug_traceBlockByNumber with the storageProfileTracer.
// Returns per-tx tracer results.
func (c *rpcClient) traceBlock(blockNum uint64) ([]TracerResult, error) {
	hexBlock := fmt.Sprintf("0x%x", blockNum)
	params := []interface{}{
		hexBlock,
		map[string]string{"tracer": "storageProfileTracer"},
	}

	result, err := c.call("debug_traceBlockByNumber", params)
	if err != nil {
		return nil, fmt.Errorf("traceBlock %d: %w", blockNum, err)
	}

	// The response is an array of {txHash, result} where result is an array of TracerResult
	// (one per tx). But since storageProfileTracer returns all tx results as a single array
	// in GetResult, and debug_traceBlockByNumber calls the tracer per-tx, each entry's
	// result is actually a single-element array for native tracers, or the full array
	// for the block-level tracer.
	//
	// Actually: debug_traceBlockByNumber with native tracers runs the tracer per-tx.
	// Each entry in the response array corresponds to one tx, and the result is
	// the tracer's GetResult for that tx. For storageProfileTracer, that's an array
	// with one element (the current tx's profile).

	var blockResults []traceBlockResult
	if err := json.Unmarshal(result, &blockResults); err != nil {
		return nil, fmt.Errorf("unmarshal trace results: %w", err)
	}

	var profiles []TracerResult
	for _, br := range blockResults {
		// Each result is a JSON array of TracerResult (typically length 1 per tx)
		var txProfiles []TracerResult
		if err := json.Unmarshal(br.Result, &txProfiles); err != nil {
			return nil, fmt.Errorf("unmarshal tx tracer result for %s: %w", br.TxHash, err)
		}
		profiles = append(profiles, txProfiles...)
	}

	return profiles, nil
}
