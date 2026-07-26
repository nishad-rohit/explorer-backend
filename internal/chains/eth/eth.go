package chains

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"explorer-backend/internal/chains"
	"explorer-backend/internal/common"
	prices "explorer-backend/internal/service/tokens"
	"explorer-backend/internal/utils"
	"fmt"
	"io"
	"log"
	"math"
	"math/big"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/rlp"

	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"golang.org/x/crypto/sha3"
)

func defaultEtherscanBase() string {
	if b := strings.TrimSpace(os.Getenv("ETHERSCAN_API_BASE")); b != "" {
		return b
	}
	return "https://api.etherscan.io"
}

// Ethereum Chain IDs as strings
const (
	MainNetEthereumID = "1"        // Ethereum Mainnet
	GoerliTestNetID   = "5"        // Goerli Testnet
	SepoliaTestNetID  = "11155111" // Sepolia Testnet
	// Add more Ethereum testnets if needed
)

// New creates an instance of EthAdapter with empty RPC config.
func New(cfg RPCConfig, priceSvc *prices.Service) chains.ChainAdapter {
	return &EthAdapter{
		cfg:        cfg,
		scan:       ScanConfig{BaseURL: defaultEtherscanBase(), APIKey: os.Getenv("ETHERSCAN_API_KEY")},
		httpClient: &http.Client{Timeout: 15 * time.Second},
		priceSvc:   priceSvc, // <-- Inject price service
	}
}

func (a *EthAdapter) ID() string {
	if a.Network() == "testnet" {
		return SepoliaTestNetID
	}
	return MainNetEthereumID
}
func (a *EthAdapter) Name() string { return "Ethereum" }
func (a *EthAdapter) Network() string {
	url := strings.ToLower(a.cfg.HTTPURL)
	switch {
	case strings.Contains(url, "sepolia"):
		return "testnet"
	case strings.Contains(url, "test"):
		return "testnet"
	default:
		return "mainnet"
	}
}

func (a *EthAdapter) Index() string {
	return fmt.Sprintf("%s:%s", a.ID(), a.Network())
}

func (a *EthAdapter) GetNativeBalance(ctx context.Context, address string) (string, string, int, error) {
	if !a.ValidateAddress(address) {
		return "0", "ETH", 18, fmt.Errorf("invalid ethereum address")
	}
	baseURL := strings.TrimSpace(a.cfg.HTTPURL)
	if baseURL == "" {
		return "0", "ETH", 18, errors.New("ethereum RPC HTTPURL not configured (ETH_RPC_HTTP)")
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "eth_getBalance",
		"params":  []any{address, "latest"},
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL, bytes.NewReader(buf))
	if err != nil {
		return "0", "ETH", 18, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.cfg.APIKey != "" {
		req.Header.Set("x-api-key", a.cfg.APIKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "0", "ETH", 18, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "0", "ETH", 18, fmt.Errorf("eth rpc http %d: %s", resp.StatusCode, string(body))
	}
	var rpcResp struct {
		Result string       `json:"result"`
		Error  *ethRPCError `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return "0", "ETH", 18, err
	}
	if rpcResp.Error != nil {
		return "0", "ETH", 18, fmt.Errorf("eth rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	amount := weiHexToDecimalString(rpcResp.Result, 18)
	return amount, "ETH", 18, nil
}

var (
	evnAddrRe = regexp.MustCompile(`^(?i)0x[0-9a-f]{40}$`)
)

func (a *EthAdapter) ValidateAddress(addr string) bool {
	log.Printf("validate address: %s", addr)
	log.Printf("validate address: %v", evnAddrRe.MatchString(addr))
	return evnAddrRe.MatchString(addr)
}

// GetBlock queries QuickNode (or compatible JSON-RPC) to fetch a real Ethereum block.
func (a *EthAdapter) GetBlock(ctx context.Context, number string) (chains.Block, error) {
	baseURL := strings.TrimSpace(a.cfg.HTTPURL)
	if baseURL == "" {
		return chains.Block{}, errors.New("ethereum RPC HTTPURL not configured (ETH_RPC_HTTP)")
	}
	// Determine block tag ("latest" or hex number)
	var tag string
	if number == "" || strings.EqualFold(number, "latest") {
		tag = "latest"
	} else {
		n, err := strconv.ParseUint(number, 10, 64)
		if err != nil {
			return chains.Block{}, fmt.Errorf("invalid block number: %q", number)
		}
		tag = "0x" + strconv.FormatUint(n, 16)

	}
	// Build JSON-RPC request
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "eth_getBlockByNumber",
		"params":  []any{tag, false},
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL, bytes.NewReader(buf))
	if err != nil {
		return chains.Block{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.cfg.APIKey != "" {
		req.Header.Set("x-api-key", a.cfg.APIKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return chains.Block{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return chains.Block{}, fmt.Errorf("eth rpc http %d: %s", resp.StatusCode, string(body))
	}
	var rpcResp ethRPCResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return chains.Block{}, err
	}
	if rpcResp.Error != nil {
		return chains.Block{}, fmt.Errorf("eth rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	if rpcResp.Result == nil {
		return chains.Block{}, errors.New("eth rpc: null result")
	}
	numDec, err := parseHexToUint64(rpcResp.Result.Number)
	if err != nil {
		return chains.Block{}, fmt.Errorf("parse block number: %w", err)
	}
	ts, err := parseHexToUint64(rpcResp.Result.Timestamp)
	if err != nil {
		return chains.Block{}, fmt.Errorf("parse timestamp: %w", err)
	}
	txCount := 0
	if rpcResp.Result.Transactions != nil {
		txCount = len(rpcResp.Result.Transactions)
	}
	return chains.Block{
		ChainID:    a.ID(),
		Number:     strconv.FormatUint(numDec, 10),
		Hash:       rpcResp.Result.Hash,
		ParentHash: rpcResp.Result.ParentHash,
		Timestamp:  int64(ts),
		TxCount:    txCount,
	}, nil
}

// helper to convert hex wei balance to decimal string with provided decimals
func weiHexToDecimalString(hexWei string, decimals int) string {
	s := strings.TrimPrefix(strings.TrimSpace(hexWei), "0x")
	if s == "" {
		return "0"
	}
	n := new(big.Int)
	n.SetString(s, 16)
	return intToDecimalString(n, decimals)
}

func intToDecimalString(n *big.Int, decimals int) string {
	if n == nil {
		return "0"
	}
	if decimals <= 0 {
		return n.String()
	}
	div := new(big.Int).Exp(big.NewInt(10), new(big.Int).SetInt64(int64(decimals)), nil)
	intPart := new(big.Int).Quo(n, div)
	fracPart := new(big.Int).Mod(n, div)
	if fracPart.Sign() == 0 {
		return intPart.String()
	}
	fracStr := fracPart.String()
	// zero-pad
	for len(fracStr) < decimals {
		fracStr = "0" + fracStr
	}
	// trim trailing zeros
	fracStr = strings.TrimRight(fracStr, "0")
	if fracStr == "" {
		return intPart.String()
	}
	return intPart.String() + "." + fracStr
}

// --- ETH JSON-RPC helpers ---

func parseHexToUint64(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty value")
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return strconv.ParseUint(s[2:], 16, 64)
	}
	return strconv.ParseUint(s, 10, 64)
}

func (a *EthAdapter) EstimateGas(ctx context.Context, network string, cm chains.ChainMeta, req chains.EstimateRequest) (*common.APIResponse[any], error) {
	if strings.TrimSpace(req.Token) == "" {
		return a.estimateGasNative(ctx, network, cm, req)
	}
	return a.estimateGasERC20(ctx, network, cm, req)
}

func (a *EthAdapter) FindTransactionByHash(chain, network, hash string) (*common.APIResponse[any], error) {
	// 1. Build Blockscout URL
	// Ensure the hash has 0x prefix
	if !strings.HasPrefix(hash, "0x") {
		hash = "0x" + hash
	}

	// Default to Mainnet, can add logic for Sepolia/Holesky if needed
	baseURL := "https://eth.blockscout.com/api/v2"
	apiKey := os.Getenv("BLOCKSCOUT_API_KEY")
	fmt.Println("a.Network() ", a.Network())
	if network == "testnet" {
		baseURL = "https://eth-sepolia.blockscout.com/api/v2"
	}

	reqURL := fmt.Sprintf("%s/transactions/%s", baseURL, hash)
	if apiKey != "" {
		reqURL = fmt.Sprintf("%s?api_key=%s", reqURL, apiKey)
	}

	// 2. Fetch Data
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, reqURL, nil)
	if err != nil {
		return common.Error[any](http.StatusInternalServerError, err.Error()), nil
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return common.Error[any](http.StatusServiceUnavailable, fmt.Sprintf("blockscout request failed: %v", err)), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return common.Error[any](resp.StatusCode, fmt.Sprintf("blockscout returned status %d", resp.StatusCode)), nil
	}

	// 3. Decode Response
	var txData bsV2TxResponse
	if err := json.NewDecoder(resp.Body).Decode(&txData); err != nil {
		return common.Error[any](http.StatusInternalServerError, "failed to decode response"), nil
	}

	// 4. Determine Raw Amount, Symbol, and PRICE
	var (
		displayAmount string
		displaySymbol string
		rateStr       string
	)

	nativeVal := new(big.Int)
	nativeVal.SetString(txData.Value, 10)

	if nativeVal.Sign() > 0 || len(txData.TokenTransfers) == 0 {
		// Case A: Native ETH
		displaySymbol = "ETH"
		displayAmount = toTokenAmount(nativeVal, 18)
		rateStr = txData.ExchangeRate // Root level rate
	} else {
		// Case B: ERC-20 (First transfer)
		firstTransfer := txData.TokenTransfers[0]
		displaySymbol = firstTransfer.Token.Symbol
		rateStr = firstTransfer.Token.ExchangeRate // Token level rate

		dec, err := strconv.Atoi(firstTransfer.Token.Decimals)
		if err != nil {
			dec = 18
		}

		tVal := new(big.Int)
		tVal.SetString(firstTransfer.Total.Value, 10)
		displayAmount = toTokenAmount(tVal, dec)
	}

	// 5. Clean Amount & Calculate Fiat
	fiatValue := ""

	// Parse the amount string to float
	amountF, err1 := strconv.ParseFloat(displayAmount, 64)

	// Clean up trailing zeros on displayAmount (e.g. "1.5000" -> "1.5")
	if err1 == nil {
		displayAmount = strconv.FormatFloat(amountF, 'f', -1, 64)
	}

	if rateStr != "" {
		// Parse Blockscout exchange rate
		rateF, err2 := strconv.ParseFloat(rateStr, 64)

		if err1 == nil && err2 == nil {
			// Fiat calculation: amount * USD-rate
			totalFiat := amountF * rateF

			// Dynamic formatting based on value
			if totalFiat < 0.01 && totalFiat > 0 {
				// Show more decimals for tiny fiat amounts
				fiatValue = fmt.Sprintf("%.6f", totalFiat)
			} else {
				// Normal case (e.g., 12.56)
				fiatValue = fmt.Sprintf("%.2f", totalFiat)
			}
		}
	}

	// 6. Gas Fee (Cleaned)
	feeWei := new(big.Int)
	feeWei.SetString(txData.Fee.Value, 10)
	gasFeeEth := toTokenAmount(feeWei, 18)

	// Remove trailing zeros from Gas Fee
	if gasVal, err := strconv.ParseFloat(gasFeeEth, 64); err == nil {
		gasFeeEth = strconv.FormatFloat(gasVal, 'f', -1, 64)
	}

	// 7. Return Result
	detail := &TxUIDetail{
		Status:        mapConfirmStatus(txData.Confirmations),
		Amount:        displayAmount, // Now cleaned
		Fiat:          fiatValue,
		From:          txData.From.Hash,
		To:            txData.To.Hash,
		TxHashShort:   shortHash(txData.Hash),
		TxHashFull:    txData.Hash,
		Time:          txData.Timestamp,
		GasFee:        gasFeeEth, // Now cleaned
		Symbol:        displaySymbol,
		BlockNumber:   txData.BlockNumber,
		Confirmations: txData.Confirmations,
		Timestamp:     txData.Timestamp,
	}

	return common.Success[any](TxLookupData{
		Status:      "Success",
		BlockNumber: txData.BlockNumber,
		Detail:      detail,
	}), nil
}

func mapConfirmStatus(confs uint64) string {
	if confs == 0 {
		return "Pending"
	}
	if confs < 12 {
		return "Confirmed"
	}
	return "Finalized"
}

func (a *EthAdapter) buildNativeDetail(tx struct {
	BlockHash   string `json:"blockHash"`
	BlockNumber string `json:"blockNumber"`
	From        string `json:"from"`
	To          string `json:"to"`
	Value       string `json:"value"`
	Input       string `json:"input"`
	Gas         string `json:"gas"`
	GasPrice    string `json:"gasPrice"`
	Hash        string `json:"hash"`
}) (*TxUIDetail, error) {

	blockNum, _ := strconv.ParseUint(strings.TrimPrefix(tx.BlockNumber, "0x"), 16, 64)

	valueWei := hexToBigInt(tx.Value)
	gasFee := calculateGasFee(tx.Gas, tx.GasPrice)

	return &TxUIDetail{
		Status:      "confirmed",
		Amount:      toTokenAmount(valueWei, 18),
		Fiat:        "",
		From:        tx.From,
		To:          tx.To,
		TxHashFull:  tx.Hash,
		Time:        "",
		GasFee:      toTokenAmount(gasFee, 18),
		Symbol:      "ETH",
		BlockNumber: blockNum,
	}, nil
}

// Handle ERC-20 token transfers
func (a *EthAdapter) buildERC20Detail(tx struct {
	BlockHash   string `json:"blockHash"`
	BlockNumber string `json:"blockNumber"`
	From        string `json:"from"`
	To          string `json:"to"`
	Value       string `json:"value"`
	Input       string `json:"input"`
	Gas         string `json:"gas"`
	GasPrice    string `json:"gasPrice"`
	Hash        string `json:"hash"`
}, apiKey, base string) (*TxUIDetail, error) {

	blockNum, _ := strconv.ParseUint(strings.TrimPrefix(tx.BlockNumber, "0x"), 16, 64)

	// Parse input: 0xa9059cbb + 32 bytes (recipient) + 32 bytes (amount)
	recipient := "0x" + tx.Input[34:74]
	amountHex := tx.Input[74:138]

	tokenAmount := hexToBigInt(amountHex)
	contractAddress := tx.To

	// Get token info (symbol & decimals)
	tokenInfo, err := a.getTokenInfo(contractAddress, apiKey, base)
	if err != nil {
		// Fallback to default if token info fails
		tokenInfo = &TokenInfo{Symbol: "TOKEN", Decimals: 18}
	}

	gasFee := calculateGasFee(tx.Gas, tx.GasPrice)

	return &TxUIDetail{
		Status:      "confirmed",
		Amount:      toTokenAmount(tokenAmount, tokenInfo.Decimals),
		Fiat:        "",
		From:        tx.From,
		To:          recipient,
		TxHashFull:  tx.Hash,
		Time:        "",
		GasFee:      toTokenAmount(gasFee, 18), // Gas is always in ETH
		Symbol:      tokenInfo.Symbol,
		BlockNumber: blockNum,
	}, nil
}

// Fetch token symbol and decimals
type TokenInfo struct {
	Symbol   string
	Decimals int
}

func (a *EthAdapter) getTokenInfo(contractAddress, apiKey, base string) (*TokenInfo, error) {
	// Call decimals()
	decimalsURL := fmt.Sprintf(
		"%s/v2/api?chainid=1&module=proxy&action=eth_call&to=%s&data=0x313ce567&apikey=%s",
		base, contractAddress, apiKey)

	var decimalsResp struct {
		Result string `json:"result"`
	}
	if err := common.HTTPSESSION(decimalsURL, nil, &decimalsResp); err != nil {
		return nil, err
	}

	// Call symbol()
	symbolURL := fmt.Sprintf(
		"%s/v2/api?chainid=1&module=proxy&action=eth_call&to=%s&data=0x95d89b41&apikey=%s",
		base, contractAddress, apiKey)

	var symbolResp struct {
		Result string `json:"result"`
	}
	if err := common.HTTPSESSION(symbolURL, nil, &symbolResp); err != nil {
		return nil, err
	}

	decimals, _ := strconv.ParseInt(strings.TrimPrefix(decimalsResp.Result, "0x"), 16, 64)
	symbol := decodeABIString(symbolResp.Result)

	return &TokenInfo{
		Symbol:   symbol,
		Decimals: int(decimals),
	}, nil
}

// Helper functions
func hexToBigInt(hexStr string) *big.Int {
	i := new(big.Int)
	i.SetString(strings.TrimPrefix(hexStr, "0x"), 16)
	return i
}

func calculateGasFee(gasHex, gasPriceHex string) *big.Int {
	gas := hexToBigInt(gasHex)
	gasPrice := hexToBigInt(gasPriceHex)
	return new(big.Int).Mul(gas, gasPrice)
}

func toTokenAmount(amount *big.Int, decimals int) string {
	divisor := new(big.Float).SetInt(new(big.Int).Exp(
		big.NewInt(10),
		big.NewInt(int64(decimals)),
		nil,
	))

	f := new(big.Float).Quo(new(big.Float).SetInt(amount), divisor)
	s := f.Text('f', decimals)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")

	if s == "" {
		s = "0"
	}
	return s
}

func decodeABIString(hexStr string) string {
	hexStr = strings.TrimPrefix(hexStr, "0x")
	if len(hexStr) < 128 {
		return ""
	}

	// Get length from bytes 64-128
	lengthHex := hexStr[64:128]
	length, _ := strconv.ParseInt(lengthHex, 16, 64)

	// Get string data starting at byte 128
	if len(hexStr) < 128+int(length)*2 {
		return ""
	}

	dataHex := hexStr[128 : 128+length*2]
	decoded, _ := hex.DecodeString(dataHex)

	return string(decoded)
}

func (a *EthAdapter) BuildUnsignedTx(ctx context.Context, params chains.BuildTxParams) (*common.APIResponse[*chains.UnsignedTxData], error) {
	// 1. Validate 'From' address
	if !a.ValidateAddress(params.From) {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'from' address"), nil
	}

	// 2. Route to the correct builder
	if params.ContractAddress == "" || params.ContractAddress == "ETH" {
		// Native ETH transfer
		log.Println("Building native ETH transaction")
		return a.buildNativeEthTx(ctx, params)
	} else {
		// ERC-20 Token transfer
		log.Println("Building ERC-20 token transaction")
		if !a.ValidateAddress(params.ContractAddress) {
			return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'contract_address'"), nil
		}
		return a.buildErc20Tx(ctx, params)
	}
}
func (a *EthAdapter) buildNativeEthTx(ctx context.Context, params chains.BuildTxParams) (*common.APIResponse[*chains.UnsignedTxData], error) {
	// 1. Validate 'To' address
	if !a.ValidateAddress(params.To) {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'to' address"), nil
	}
	toAddr := ethcommon.HexToAddress(params.To)

	// ---------------------------------------------------------
	// 2. Parse Amount (Using big.Rat for Precision)
	// ---------------------------------------------------------
	amountRat := new(big.Rat)
	_, ok := amountRat.SetString(params.Amount)
	if !ok {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'amount' format"), nil
	}

	// ETH uses 18 decimals: 1 ETH = 1,000,000,000,000,000,000 Wei
	// Create the multiplier 10^18
	tenTo18 := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	weiMultiplier := new(big.Rat).SetInt(tenTo18)

	// amount_wei = amount * 10^18
	amountWeiRat := new(big.Rat).Mul(amountRat, weiMultiplier)

	// Convert to integer Wei (exact)
	// We use Quo (Quotient) to divide Num by Denom.
	// This is safer than .Num() just in case the user provided more than 18 decimals.
	amount := new(big.Int).Quo(amountWeiRat.Num(), amountWeiRat.Denom())

	if amount.Cmp(big.NewInt(0)) <= 0 {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "amount must be greater than 0"), nil
	}
	// ---------------------------------------------------------

	// 3. Parse GasPrice (smallest denomination, e.g., Wei)
	gasPrice, ok := new(big.Int).SetString(params.GasPrice, 10)
	if !ok {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'gasPrice' format"), nil
	}

	// 4. Parse GasLimit
	gasLimitU64, err := strconv.ParseUint(params.GasLimit, 10, 64)
	if err != nil {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'gasLimit' format"), nil
	}
	gasLimit := new(big.Int).SetUint64(gasLimitU64)

	// 5. Decode optional Data
	var data []byte
	if params.Data != "" {
		data, err = hex.DecodeString(strings.TrimPrefix(params.Data, "0x"))
		if err != nil {
			return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'data' hex"), nil
		}
	}

	// 6. Fetch Nonce from the network (using QuickNode)
	nonce, err := a.getTransactionCount(ctx, params.From)
	log.Printf("nonce: %d", nonce)
	if err != nil {
		return nil, fmt.Errorf("failed to get nonce: %w", err)
	}

	// 7. Get Chain ID from our adapter's configuration
	chainIDStr := a.ID()
	chainIDU64, err := strconv.ParseUint(chainIDStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid chain id in adapter: %s", a.ID())
	}

	// 8. Build EIP-155 preimage bytes
	preimageBytes, err := BuildEIP155Preimage(nonce, gasPrice, gasLimit, toAddr, amount, data, chainIDU64)
	if err != nil {
		return nil, fmt.Errorf("failed to build preimage: %w", err)
	}

	// 9. Compute keccak256 hash of preimage
	h := sha3.NewLegacyKeccak256()
	_, _ = h.Write(preimageBytes)
	hashToSign := h.Sum(nil)

	preimageHex := "0x" + hex.EncodeToString(preimageBytes)
	hashHex := "0x" + hex.EncodeToString(hashToSign)

	// 10. Return the standardized success response per new architecture
	sdkFields := RustSDKTxFields{
		Nonce:    strconv.FormatUint(nonce, 10),
		GasPrice: gasPrice.String(),
		GasLimit: gasLimit.String(),
		To:       toAddr.Hex(),
		Value:    amount.String(),
		Data:     "0x" + hex.EncodeToString(data),
		ChainID:  chainIDU64,
	}

	// Serialize to JSON string
	fieldsBytes, err := json.Marshal(sdkFields)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal sdk fields: %w", err)
	}
	fieldsJsonString := string(fieldsBytes)

	// 11. Return the standardized response including the new JSON string
	respData := &chains.UnsignedTxData{
		ChainID:  chainIDU64,
		Nonce:    strconv.FormatUint(nonce, 10),
		GasPrice: gasPrice.String(),
		GasLimit: gasLimit.String(),
		To:       toAddr.Hex(),
		Value:    amount.String(),
		Data:     "0x" + hex.EncodeToString(data),

		// These are the two fields the Frontend needs for the SDK:
		TxPreimageHex: preimageHex,      // Pass to SDK argument 'tx_data'
		TxFieldsJson:  fieldsJsonString, // Pass to SDK argument 'tx_fields_json'

		TxHashToSign: hashHex,
		TxData:       preimageHex,
		TxHash:       hashHex,
	}

	return common.Success[*chains.UnsignedTxData](respData), nil
}

func (a *EthAdapter) buildErc20Tx(
	ctx context.Context,
	params chains.BuildTxParams,
) (*common.APIResponse[*chains.UnsignedTxData], error) {

	// 1. Validate the *real* recipient address
	if !a.ValidateAddress(params.To) {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'to' address"), nil
	}

	// The 'to' address for the transaction is the Contract Address
	contractAddr := ethcommon.HexToAddress(params.ContractAddress)

	// ---------------------------------------------------------
	// 2. Parse Token Amount (Using big.Rat for Precision)
	// ---------------------------------------------------------

	// A. Parse the amount string to Rational number
	amountRat := new(big.Rat)
	_, ok := amountRat.SetString(params.Amount)
	if !ok {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'amount' format"), nil
	}

	// B. Parse Decimals string (e.g., "6" or "18") to Int64
	if params.Decimals == "" {
		// Fallback safety: strictly require decimals for ERC20
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "token decimals required"), nil
	}
	decimalsInt64, err := strconv.ParseInt(params.Decimals, 10, 64)
	if err != nil {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'decimals' format"), nil
	}
	if decimalsInt64 < 0 {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "decimals cannot be negative"), nil
	}

	// C. Calculate Atomic Units: Amount * 10^Decimals
	// Create the multiplier 10^Decimals
	tenToDecimals := new(big.Int).Exp(big.NewInt(10), big.NewInt(decimalsInt64), nil)
	tokenMultiplier := new(big.Rat).SetInt(tenToDecimals)

	// Perform multiplication: Rat(Amount) * Rat(Multiplier)
	amountAtomicRat := new(big.Rat).Mul(amountRat, tokenMultiplier)

	// D. Convert to Big Int (final amount to encode)
	// We use Quo (Quotient) to divide Num by Denom to get the integer part.
	// This safely truncates any fractional dust if the user provided too much precision.
	amountBigInt := new(big.Int).Quo(amountAtomicRat.Num(), amountAtomicRat.Denom())

	// E. Validation: Ensure amount is positive
	if amountBigInt.Cmp(big.NewInt(0)) <= 0 {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "amount must be greater than 0"), nil
	}

	// ---------------------------------------------------------
	// 3. Parse GasPrice
	// ---------------------------------------------------------
	gasPrice, ok := new(big.Int).SetString(params.GasPrice, 10)
	if !ok {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'gasPrice' format"), nil
	}

	// 4. Parse GasLimit
	gasLimitU64, err := strconv.ParseUint(params.GasLimit, 10, 64)
	if err != nil {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'gasLimit' format"), nil
	}
	gasLimit := new(big.Int).SetUint64(gasLimitU64)

	// 5. Create the ERC-20 data payload
	// Method Signature: transfer(address,uint256)

	// Generate Method ID
	transferFnSignature := []byte("transfer(address,uint256)")
	hash := sha3.NewLegacyKeccak256()
	hash.Write(transferFnSignature)
	methodID := hash.Sum(nil)[:4]

	// Pad Recipient Address (params.To)
	recipientAddr := ethcommon.HexToAddress(params.To)
	paddedAddress := ethcommon.LeftPadBytes(recipientAddr.Bytes(), 32)

	// Pad Amount (The BigInt we calculated in Step 2)
	paddedAmount := ethcommon.LeftPadBytes(amountBigInt.Bytes(), 32)

	// Construct Data: [MethodID] + [PaddedAddress] + [PaddedAmount]
	var data []byte
	data = append(data, methodID...)
	data = append(data, paddedAddress...)
	data = append(data, paddedAmount...)

	// 6. Fetch Nonce
	nonce, err := a.getTransactionCount(ctx, params.From)
	log.Printf("nonce: %d", nonce)
	if err != nil {
		return nil, fmt.Errorf("failed to get nonce: %w", err)
	}

	// 7. Get Chain ID
	chainIDStr := a.ID()
	chainIDU64, err := strconv.ParseUint(chainIDStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid chain id in adapter: %s", a.ID())
	}

	// 8. Build EIP-155 preimage (Value is 0 for ERC20, we send 0 ETH, we only move tokens)
	preimageBytes, err := BuildEIP155Preimage(nonce, gasPrice, gasLimit, contractAddr, big.NewInt(0), data, chainIDU64)
	if err != nil {
		return nil, fmt.Errorf("failed to build preimage: %w", err)
	}

	// 9. Hash params
	h := sha3.NewLegacyKeccak256()
	_, _ = h.Write(preimageBytes)
	hashToSign := h.Sum(nil)

	preimageHex := "0x" + hex.EncodeToString(preimageBytes)
	hashHex := "0x" + hex.EncodeToString(hashToSign)

	// Optional: Reconstruct SDK Fields
	sdkFields := RustSDKTxFields{
		Nonce:    strconv.FormatUint(nonce, 10),
		GasPrice: gasPrice.String(),
		GasLimit: gasLimit.String(),
		To:       contractAddr.Hex(), // For ERC20, the 'To' is the contract
		Value:    "0",                // For ERC20, ETH value sent is 0
		Data:     "0x" + hex.EncodeToString(data),
		ChainID:  chainIDU64,
	}
	fieldsBytes, _ := json.Marshal(sdkFields)

	// 10. Return Response
	respData := &chains.UnsignedTxData{
		ChainID:  chainIDU64,
		Nonce:    strconv.FormatUint(nonce, 10),
		GasPrice: gasPrice.String(),
		GasLimit: gasLimit.String(),
		To:       contractAddr.Hex(),
		Value:    "0",
		Data:     "0x" + hex.EncodeToString(data),

		TxPreimageHex: preimageHex,
		TxFieldsJson:  string(fieldsBytes),
		TxHashToSign:  hashHex,
		TxData:        preimageHex,
		TxHash:        hashHex,
	}

	return common.Success[*chains.UnsignedTxData](respData), nil
}
func ParseTokenAmount(amountStr string, decimals int) (*big.Int, error) {
	// 1. Parse the decimal string (e.g., "150.11")
	valFloat, _, err := big.ParseFloat(amountStr, 10, 0, big.ToNearestEven)
	if err != nil {
		return nil, fmt.Errorf("invalid amount format: %w", err)
	}

	// 2. Calculate the multiplier: 10^decimals
	// e.g., for USDC (6 decimals), multiplier is 1,000,000
	multiplier := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)

	// 3. Multiply: amount * 10^decimals
	valFloat.Mul(valFloat, new(big.Float).SetInt(multiplier))

	// 4. Convert to BigInt
	result := new(big.Int)
	valFloat.Int(result) // Truncates decimal part if any remains
	return result, nil
}

// BuildEIP155Preimage builds the 9-field legacy EIP-155 signing preimage
// RLP([nonce, gasPrice, gasLimit, to, value, data, chainId, 0, 0])
func BuildEIP155Preimage(
	nonce uint64,
	gasPrice, gasLimit *big.Int,
	to ethcommon.Address,
	value *big.Int,
	data []byte,
	chainId uint64,
) ([]byte, error) {
	var toBytes []byte
	if to != (ethcommon.Address{}) {
		toBytes = to.Bytes()
	}
	payload := []interface{}{
		nonce,
		gasPrice,
		gasLimit,
		toBytes,
		value,
		data,
		new(big.Int).SetUint64(chainId),
		uint(0),
		uint(0),
	}
	return rlp.EncodeToBytes(payload)
}

func (a *EthAdapter) getTransactionCount(ctx context.Context, fromAddress string) (uint64, error) {
	baseURL := strings.TrimSpace(a.cfg.HTTPURL)
	if baseURL == "" {
		return 0, errors.New("ethereum RPC HTTPURL not configured (ETH_RPC_HTTP)")
	}

	// 1. QUERY THE NETWORK
	// We use "pending" to get the count of confirmed + mempool transactions.
	// This handles the case where a tx was just sent but not mined yet.
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "eth_getTransactionCount",
		"params":  []any{fromAddress, "pending"},
	}

	buf, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL, bytes.NewReader(buf))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.cfg.APIKey != "" {
		req.Header.Set("x-api-key", a.cfg.APIKey)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("eth rpc http %d: %s", resp.StatusCode, string(body))
	}

	var rpcResp struct {
		Result string       `json:"result"`
		Error  *ethRPCError `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return 0, err
	}
	if rpcResp.Error != nil {
		return 0, fmt.Errorf("eth rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	// 2. PARSE AND RETURN DIRECTLY
	// Do not use a.lastNonce or local incrementing logic here.
	// If we are building an unsigned transaction, we must strictly use
	// what the network expects next.
	nonce, err := parseHexToUint64(rpcResp.Result)
	if err != nil {
		return 0, err
	}

	return nonce, nil
}

func shortHash(h string) string {
	if len(h) <= 16 {
		return h
	}
	return h[:10] + "..." + h[len(h)-10:]
}

func getScanBase(chain string) string {
	switch chain {
	case "eth", "1":
		return "https://api.etherscan.io"
	case "bsc":
		return "https://api.bscscan.com"
	default:
		return ""
	}
}

// GetTokenBalances returns ERC-20 balances for an address using Blockscout API.
func (a *EthAdapter) GetTokenBalances(ctx context.Context, address string) ([]chains.TokenBalance, error) {
	if !a.ValidateAddress(address) {
		return nil, fmt.Errorf("invalid ethereum address")
	}
	chainID := strings.TrimSpace(a.ID())

	// Use Blockscout tokens endpoint as requested
	tokens, err := getAddressTokens(address)
	if err != nil {
		return nil, err
	}

	assets := make([]chains.TokenBalance, 0, len(tokens))
	for _, tb := range tokens {
		contract := tb.Token.AddressHash
		// Skip entries without a contract address (avoid native or malformed entries)
		if contract == "" {
			continue
		}
		dec := 18
		if d, err := strconv.Atoi(strings.TrimSpace(tb.Token.Decimals)); err == nil && d >= 0 && d <= 36 {
			dec = d
		}
		bi := new(big.Int)
		if _, ok := bi.SetString(strings.TrimSpace(tb.Value), 10); !ok {
			// If value isn't an integer string, skip
			continue
		}
		bal := intToDecimalString(bi, dec)
		rate := float64(tb.Token.ExchangeRate)
		// compute USD amount from decimal balance string; ignore parse errors by treating as 0
		balF, _ := strconv.ParseFloat(bal, 64)
		amountInUSD := rate * balF

		assets = append(assets, chains.TokenBalance{
			Address:       address,
			Chain:         "ethereum",
			ChainID:       chainID,
			Token:         tb.Token.Symbol,
			TokenAddress:  contract,
			Balance:       bal,
			Name:          tb.Token.Name,
			Logo:          tb.Token.IconURL,
			PriceUSD:      rate,
			AmountUSD:     amountInUSD,
			TokenDecimals: tb.Token.Decimals,
		})
	}
	return assets, nil
}
func getAddressTokens(address string) ([]TokenBalance, error) {
	resp, err := http.Get(fmt.Sprintf("https://eth.blockscout.com/api/v2/addresses/%s/token-balances", address))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var tokens []TokenBalance
	err = json.NewDecoder(resp.Body).Decode(&tokens)
	return tokens, err
}

// Blockscout token transfer event structures (ERC-20)
type bsAddrRef struct {
	Hash string `json:"hash"`
}

type bsTokenMeta struct {
	AddressHash  string `json:"address_hash"`
	Symbol       string `json:"symbol"`
	Decimals     string `json:"decimals"`
	ExchangeRate string `json:"exchange_rate"`
	IconURL      string `json:"icon_url,omitempty"`
	Name         string `json:"name"`
}

type bsTotalRef struct {
	Value    string `json:"value"`
	Decimals string `json:"decimals"`
}
type bsTokenTransferResponse struct {
	Items []bsTokenTransfer `json:"items"`
}

type bsTokenTransfer struct {
	TxHash      string      `json:"transaction_hash"`
	Amount      bsTotalRef  `json:"total,omitempty"`
	Value       string      `json:"value,omitempty"`
	Timestamp   string      `json:"timestamp"`
	BlockNumber uint64      `json:"block_number"`
	From        bsAddrRef   `json:"from"`
	To          bsAddrRef   `json:"to"`
	Token       bsTokenMeta `json:"token"`
}

// getAddressTokenTransfers fetches ERC-20 transfer events for an address from Blockscout v2 API.
// It returns most recent events in descending order.
func getAddressTokenTransfers(address string) ([]bsTokenTransfer, error) {
	// Use ERC-20 only; fetch first page with a reasonable limit
	url := fmt.Sprintf("https://eth.blockscout.com/api/v2/addresses/%s/token-transfers?type=ERC-20", address)
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("blockscout http %d: %s", resp.StatusCode, string(b))
	}
	var res bsTokenTransferResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

// parseISOTime attempts to parse several common timestamp formats used by Blockscout
func parseISOTime(s string) time.Time {
	return parseISOTimeImpl(s)
}

func mulIntByPriceToUSDString(n *big.Int, decimals int, price float64) string {
	if n == nil || decimals < 0 || math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 {
		return ""
	}
	bf := new(big.Float).SetInt(n)
	scaleInt := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	scale := new(big.Float).SetInt(scaleInt)
	if scale.Sign() == 0 {
		return ""
	}
	amount := new(big.Float).Quo(bf, scale)
	usd := new(big.Float).Mul(amount, big.NewFloat(price))
	f64, _ := usd.Float64()
	if f64 < 0 {
		f64 = 0
	}
	return fmt.Sprintf("%.2f", f64)
}

func parseISOTimeImpl(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func FilterSwapTransactions(list []bsTokenTransfer) []bsTokenTransfer {
	n := len(list)

	// 1. Count occurrences of each TxHash
	counts := make(map[string]int, n)
	for i := 0; i < n; i++ {
		counts[list[i].TxHash]++
	}

	// 2. Keep only those with count == 1
	result := make([]bsTokenTransfer, 0, n)
	for i := 0; i < n; i++ {
		if counts[list[i].TxHash] == 1 {
			result = append(result, list[i])
		}
	}

	return result
}

// ListTransactionsByAddress lists transactions for an address using Etherscan v2 API (normal txs)
// and augments the list with ERC-20 token transfer events from Blockscout.
func (a *EthAdapter) ListTransactionsByAddress(ctx context.Context, chain, network, address string, page, limit int) (*common.APIResponse[*chains.TxPage], error) {
	if !a.ValidateAddress(address) {
		return common.Error[*chains.TxPage](http.StatusBadRequest, "invalid address"), nil
	}
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 25
	}

	base := strings.TrimRight(a.scan.BaseURL, "/")
	if base == "" {
		return common.Error[*chains.TxPage](http.StatusServiceUnavailable, "etherscan base url not configured"), nil
	}
	// Determine chain ID to pass to Etherscan v2 (1 mainnet, 11155111 sepolia, etc.)
	chainID := strings.TrimSpace(a.ID())
	apiKey := strings.TrimSpace(a.scan.APIKey)
	// Build URL
	esURL := fmt.Sprintf("%s/v2/api?apikey=%s&chainid=%s&module=account&action=txlist&address=%s&tag=latest&startblock=0&endblock=9999999999&page=%d&offset=%d&sort=desc",
		base, apiKey, chainID, address, page, limit,
	)

	// Etherscan v2 response
	type etherscanTx struct {
		BlockNumber       string `json:"blockNumber"`
		BlockHash         string `json:"blockHash"`
		TimeStamp         string `json:"timeStamp"`
		Hash              string `json:"hash"`
		Nonce             string `json:"nonce"`
		TransactionIndex  string `json:"transactionIndex"`
		From              string `json:"from"`
		To                string `json:"to"`
		Value             string `json:"value"`
		Gas               string `json:"gas"`
		GasPrice          string `json:"gasPrice"`
		Input             string `json:"input"`
		MethodId          string `json:"methodId"`
		FunctionName      string `json:"functionName"`
		ContractAddress   string `json:"contractAddress"`
		CumulativeGasUsed string `json:"cumulativeGasUsed"`
		TxReceiptStatus   string `json:"txreceipt_status"`
		GasUsed           string `json:"gasUsed"`
		Confirmations     string `json:"confirmations"`
		IsError           string `json:"isError"`
	}
	var out struct {
		Status  string        `json:"status"`
		Message string        `json:"message"`
		Result  []etherscanTx `json:"result"`
	}

	// Use adapter's shared HTTP client
	reqES, _ := http.NewRequest(http.MethodGet, esURL, nil)
	reqES.Header.Set("Accept", "application/json")
	respES, err := a.httpClient.Do(reqES)
	if err == nil {
		defer respES.Body.Close()
		if respES.StatusCode >= 200 && respES.StatusCode < 300 {
			_ = json.NewDecoder(respES.Body).Decode(&out)
		}
	}

	type sortableItem struct {
		when int64
		blk  uint64
		item chains.TxUIDetail
	}
	merged := make([]sortableItem, 0, len(out.Result)+25)

	// Fetch ETH/USD price once for this request using price service if available
	ethUSDPrice := 0.0
	if a.priceSvc != nil {
		if m, err := a.priceSvc.GetSymbolPrices([]string{"ETH"}, "usd"); err == nil {
			if p, ok := m["ETH"]; ok {
				ethUSDPrice = p
			}
		}
	}

	for _, tx := range out.Result {
		// Parse block number
		var blkNum uint64
		if tx.BlockNumber != "" {
			if n, err := strconv.ParseUint(tx.BlockNumber, 10, 64); err == nil {
				blkNum = n
			}
		}
		// Parse confirmations
		var confs uint64
		if tx.Confirmations != "" {
			if n, err := strconv.ParseUint(tx.Confirmations, 10, 64); err == nil {
				confs = n
			}
		}
		// Parse timestamp (seconds)
		var when int64
		tmStr := ""
		if tx.TimeStamp != "" {
			if sec, err := strconv.ParseInt(tx.TimeStamp, 10, 64); err == nil {
				when = sec
				tmStr = time.Unix(sec, 0).Format("2006/01/02 15:04:05")
			}
		}
		// Amount in ETH
		valWei := new(big.Int)
		// 1. Trim whitespace
		// 2. Use base 0 to handle both "12345" (decimal) and "0x3039" (hex)
		// 3. Check the boolean ok to ensure parsing succeeded
		if cleanVal := strings.TrimSpace(tx.Value); cleanVal != "" {
			if _, ok := valWei.SetString(cleanVal, 0); !ok {
				// Fallback: If auto-detect fails, try forcing base 10
				// (sometimes needed for large decimals without 0x prefix)
				valWei.SetString(cleanVal, 10)
			}
		}
		amt := intToDecimalString(valWei, 18)
		// Gas fee in ETH: gasUsed * gasPrice
		gasUsed := new(big.Int)
		gasPrice := new(big.Int)
		if tx.GasUsed != "" {
			gasUsed.SetString(tx.GasUsed, 10)
		}
		if tx.GasPrice != "" {
			gasPrice.SetString(tx.GasPrice, 10)
		}
		feeWei := new(big.Int).Mul(gasUsed, gasPrice)
		fee := intToDecimalString(feeWei, 18)

		status := "Pending"
		if tx.IsError == "1" || tx.TxReceiptStatus == "0" {
			status = "Failed"
		} else if tx.TxReceiptStatus == "1" || tx.IsError == "0" {
			status = "Success"
		}
		// Compute fiat (USD) for native ETH value if price available
		fiatUSD := ""
		if ethUSDPrice > 0 {
			fiatUSD = mulIntByPriceToUSDString(valWei, 18, ethUSDPrice)
		}
		merged = append(merged, sortableItem{
			when: when,
			blk:  blkNum,
			item: chains.TxUIDetail{
				Status:        status,
				Amount:        amt,
				Fiat:          fiatUSD,
				From:          tx.From,
				To:            tx.To,
				TxHashShort:   shortHash(tx.Hash),
				TxHashFull:    tx.Hash,
				Time:          tmStr,
				GasFee:        fee,
				Symbol:        "ETH",
				BlockNumber:   blkNum,
				TimeStamp:     tx.TimeStamp,
				Confirmations: confs,
				TokenLogo:     "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
				ChainLogo:     "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
			},
		})
	}

	// Fetch ERC-20 token transfers from Blockscout and merge
	// Fetch ERC-20 token transfers from Blockscout and merge
	if tts, err := getAddressTokenTransfers(address); err == nil {
		filtrTts := FilterSwapTransactions(tts)
		//for _, ev := range tts {
		for _, ev := range filtrTts {
			raw := strings.TrimSpace(ev.Amount.Value)
			if raw == "" {
				raw = strings.TrimSpace(ev.Value)
			}
			valBi := new(big.Int)
			if len(raw) > 2 && (strings.HasPrefix(raw, "0x") || strings.HasPrefix(raw, "0X")) {
				valBi.SetString(raw[2:], 16)
			} else {
				valBi.SetString(raw, 10)
			}

			dec := 18
			if d, err := strconv.Atoi(ev.Token.Decimals); err == nil {
				dec = d
			}

			finalAmt := intToDecimalString(valBi, dec)
			//log.Printf("[DEBUG] Token Tx #%d | Amount: %s\n", i, finalAmt, "Hash: %s", ev.TxHash)

			// --- NEW FIAT LOGIC START ---
			fiatStr := "0.00"
			if ev.Token.ExchangeRate != "" {
				// 1. Parse Rate from Blockscout
				rate, err1 := strconv.ParseFloat(ev.Token.ExchangeRate, 64)
				// 2. Parse the Amount we just calculated
				amtF, err2 := strconv.ParseFloat(finalAmt, 64)

				if err1 == nil && err2 == nil && rate > 0 {
					// 3. Calculate Total USD
					totalUSD := amtF * rate
					fiatStr = fmt.Sprintf("%.6f", totalUSD)
					fiatStr = strings.TrimRight(fiatStr, "0")
				}
			}
			var when int64
			tmStr := ""
			if ev.Timestamp != "" {
				if tt := parseISOTime(ev.Timestamp); !tt.IsZero() {
					when = tt.Unix()
					tmStr = tt.Format("2006/01/02 15:04:05")
				}
			}

			merged = append(merged, sortableItem{
				when: when,
				blk:  ev.BlockNumber,
				item: chains.TxUIDetail{
					Status:      "Success",
					Amount:      finalAmt,
					Fiat:        fiatStr,
					From:        ev.From.Hash,
					To:          ev.To.Hash,
					TxHashShort: shortHash(ev.TxHash),
					TxHashFull:  ev.TxHash,
					Time:        tmStr,
					GasFee:      "",
					Symbol:      ev.Token.Symbol, // Gave Wrong Symbols
					//Symbol:        "ETH",
					BlockNumber:   ev.BlockNumber,
					TimeStamp:     ev.Timestamp,
					Confirmations: 0,
					TokenLogo:     ev.Token.IconURL,
					ChainLogo:     "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
					TokenName:     ev.Token.Name,
					Decimals:      ev.Token.Decimals,
				},
			})
		}
	}

	// dedupe first
	unique := make(map[string]sortableItem)
	for _, tx := range merged {
		key := tx.item.TxHashFull

		if existing, ok := unique[key]; ok {
			if tx.item.Amount > existing.item.Amount {
				unique[key] = tx
			}
		} else {
			unique[key] = tx
		}
	}

	// convert back to slice
	merged = merged[:0]
	for _, v := range unique {
		merged = append(merged, v)
	}

	// Sort all items by time desc, fallback to block number desc
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].when != merged[j].when {
			return merged[i].when > merged[j].when
		}
		return merged[i].blk > merged[j].blk
	})

	// Apply limit after merge
	items := make([]chains.TxUIDetail, 0, len(merged))
	for _, it := range merged {
		items = append(items, it.item)
		if len(items) >= limit {
			break
		}
	}

	resp := &chains.TxPage{
		Address: address,
		Chain:   chain,
		Network: network,
		Page:    page,
		Limit:   limit,
		Total:   0,
		Items:   items,
	}
	return common.Success[*chains.TxPage](resp), nil
}

type EthBroadcastResp struct {
	TxHash string `json:"tx_hash"`
}

// BroadcastEthereumTx broadcasts a signed raw Ethereum/ETC transaction using QuickNode JSON-RPC.
func (a *EthAdapter) BroadcastTx(ctx context.Context, req chains.BuildBroadcastReq) (*common.APIResponse[*chains.BuildBroadcastResp], error) {
	baseURL := strings.TrimSpace(a.cfg.HTTPURL)
	if baseURL == "" {
		return nil, errors.New("eth RPC HTTPURL not configured (ETH_RPC_HTTP)")
	}

	// data payload for quicknode request
	rpcReq := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "eth_sendRawTransaction", // or qn_broadcastRawTransaction if you have add-on
		"params":  []interface{}{req.SignedRawTx},
	}

	payload, _ := json.Marshal(rpcReq)

	client := http.DefaultClient
	endpoint := strings.TrimRight(baseURL, "/")

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if a.cfg.APIKey != "" {
		httpReq.Header.Set("x-api-key", a.cfg.APIKey)
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return &common.APIResponse[*chains.BuildBroadcastResp]{
			Code:    resp.StatusCode,
			Message: fmt.Sprintf("%s", string(body)),
		}, nil
	}

	var ethResp chains.BuildBroadcastResp

	var ethRpcRes struct {
		TxHash      string           `json:"tx_hash,omitempty"`
		Code        string           `json:"code,omitempty"`
		Message     string           `json:"message,omitempty"`
		JsonRPC     string           `json:"jsonrpc,omitempty"`
		Result      *json.RawMessage `json:"result,omitempty"`
		Transaction *json.RawMessage `json:"transaction,omitempty"`
		Error       *json.RawMessage `json:"error,omitempty"`
	}

	if err := json.Unmarshal(body, &ethRpcRes); err != nil {
		return nil, fmt.Errorf("invalid JSON-RPC response: %w", err)
	}
	if ethRpcRes.Error != nil {
		return &common.APIResponse[*chains.BuildBroadcastResp]{
			Code:    utils.ErrorCodeRPCCallError,
			Message: fmt.Sprintf("RPC Error: %s", string(*ethRpcRes.Error)),
		}, fmt.Errorf("RPC Error: %s", string(*ethRpcRes.Error))
	}
	if ethRpcRes.Result != nil {
		var resultStr string
		if err := json.Unmarshal(*ethRpcRes.Result, &resultStr); err == nil {
			ethResp.TxHash = resultStr
			ethResp.Result = true
		}
	}
	ethResp.Code = ethRpcRes.Code
	ethResp.Message = ethRpcRes.Message
	ethResp.JsonRPC = ethRpcRes.JsonRPC
	ethResp.Error = ethRpcRes.Error

	return common.Success[*chains.BuildBroadcastResp](&ethResp), nil
}

func (a *EthAdapter) estimateGasNative(
	ctx context.Context, network string,
	cm chains.ChainMeta,
	req chains.EstimateRequest,
) (*common.APIResponse[any], error) {

	// 1. Connection
	rpc := os.Getenv("ETH_RPC_URL")
	if rpc == "" {
		rpc = os.Getenv("ETH_RPC_URL") // Fallback
	}
	if network == "testnet" {
		rpc = os.Getenv("ETH_RPC_URL_SEPOLIA")
	}

	c, err := ethclient.DialContext(ctx, rpc)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	from := ethcommon.HexToAddress(req.From)
	to := ethcommon.HexToAddress(req.To)

	// 2. Amount Logic (Handles Decimals)
	// cm.Decimals is string → convert to int
	d, err := strconv.Atoi(cm.Decimals)
	if err != nil || d == 0 {
		d = 18 // default decimals
	}

	// now decimals is int
	decimals := d

	valF, ok := new(big.Float).SetString(req.Amount)
	if !ok {
		return nil, common.Err("invalid amount")
	}

	// multiplier = 10^decimals
	multiplier := new(big.Float).SetFloat64(math.Pow(10, float64(decimals)))

	valF.Mul(valF, multiplier)
	value := new(big.Int)
	valF.Int(value)

	// 3. Estimate Gas
	gl, err := c.EstimateGas(ctx, ethereum.CallMsg{
		From:  from,
		To:    &to,
		Value: value,
		Data:  []byte{},
	})
	if err != nil {
		return nil, err
	}

	// 4. Base Fee
	h, err := c.HeaderByNumber(ctx, nil)
	if err != nil {
		return nil, err
	}
	if h.BaseFee == nil {
		return nil, common.Err("chain does not support EIP-1559")
	}
	base := new(big.Int).Set(h.BaseFee)

	// ==========================================
	// 5. THE FIX: FORCE MINIMUM TIP
	// ==========================================
	tip, err := c.SuggestGasTipCap(ctx)
	if err != nil || tip == nil {
		tip = big.NewInt(100_000_000)
	}

	// Ensure minimum tip (0.5 Gwei)
	minTip := big.NewInt(500_000_000)
	if tip.Cmp(minTip) < 0 {
		tip = minTip
	}

	// Now your multipliers will actually have an effect

	maxLow := new(big.Int).Add(base, tip) // base + 1x tip
	maxMed := new(big.Int).Add(base, new(big.Int).Mul(tip, big.NewInt(15)))
	maxMed.Div(maxMed, big.NewInt(10)) // base + 1.5x tip

	maxHigh := new(big.Int).Add(base, new(big.Int).Mul(tip, big.NewInt(2)))

	// 6. Live Price
	ethPrice := 0.0
	if a.priceSvc != nil {
		price, err := a.priceSvc.GetSymbolPrices([]string{cm.Symbol}, "USD")
		if err == nil && price[cm.Symbol] > 0 {
			ethPrice = price[cm.Symbol]
		}
	}

	// Raw structure
	evm := &chains.EstimateResponse{
		Symbol:       cm.Symbol,
		Decimals:     cm.Decimals,
		DefaultIndex: 1,
		Meta: &evmMeta{
			GasLimit:    gl,
			BaseFee:     base,
			PriorityTip: tip, // This will now be ~1.5 Gwei, not 2 Wei
			MaxFeeLow:   maxLow,
			MaxFeeMed:   maxMed,
			MaxFeeHigh:  maxHigh,
			ValueWei:    value,
			To:          to,
			Data:        []byte{},
			ChainIDEVM:  common.IfNil(cm.ChainIDEVM, big.NewInt(1)),
		},
	}

	ui := BuildERC20UIResponse(
		cm.Symbol,
		cm.Decimals,
		req.From,
		req.To,
		gl,
		maxLow,
		maxMed,
		maxHigh,
		ethPrice,
		evm,
	)

	return common.Success[any](ui), nil
}

var erc20ABI = func() abi.ABI {
	a, _ := abi.JSON(strings.NewReader(`
	[
	  {"type":"function","name":"transfer","stateMutability":"nonpayable",
	   "inputs":[{"name":"to","type":"address"},{"name":"value","type":"uint256"}],
	   "outputs":[{"name":"","type":"bool"}]},
	  {"type":"function","name":"decimals","stateMutability":"view",
	   "inputs":[],"outputs":[{"name":"","type":"uint8"}]}
	]`))
	return a
}()

func (a *EthAdapter) estimateGasERC20(
	ctx context.Context,
	network string,
	cm chains.ChainMeta,
	req chains.EstimateRequest,
) (*common.APIResponse[any], error) {

	rpc := os.Getenv("ETH_RPC_URL")
	if network == "testnet" {
		rpc = os.Getenv("ETH_RPC_URL_SEPOLIA")
	}
	c, err := ethclient.DialContext(ctx, rpc)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	from := ethcommon.HexToAddress(req.From)
	token := ethcommon.HexToAddress(req.Token)
	to := ethcommon.HexToAddress(req.To)

	// -------------------------
	// 1. Get token decimals()
	// -------------------------
	// cm.Decimals is string → convert to int first
	if cm.Decimals == "" || cm.Decimals == "0" {
		cm.Decimals = "18"
	}
	decimals := cm.Decimals
	d, err := strconv.Atoi(decimals)
	if err != nil || d == 0 {
		d = 18 // fallback if empty/invalid/zero
	}

	// try reading decimals from contract
	decBytes, err := erc20ABI.Pack("decimals")
	if err == nil {
		out, err := c.CallContract(ctx, ethereum.CallMsg{To: &token, Data: decBytes}, nil)
		if err == nil {
			if vals, err := erc20ABI.Methods["decimals"].Outputs.Unpack(out); err == nil {
				d = int(vals[0].(uint8))
			}
		}
	}

	// final decimals value

	// -------------------------
	// 2. Scale amount → raw
	// -------------------------
	amountRaw, err := toTokenRaw(req.Amount, cm.Decimals)
	if err != nil {
		return nil, common.Err("invalid token amount")
	}

	// -------------------------
	// 3. ERC20 transfer data
	// -------------------------
	data, err := erc20ABI.Pack("transfer", to, amountRaw)
	if err != nil {
		return nil, err
	}

	// -------------------------
	// 4. Estimate gas
	// -------------------------
	gl, err := c.EstimateGas(ctx, ethereum.CallMsg{
		From:  from,
		To:    &token,
		Value: big.NewInt(0),
		Data:  data,
	})
	if err != nil {
		gl = 70000 // fallback
	}

	// -------------------------
	// 5. Gas fees
	// -------------------------
	header, err := c.HeaderByNumber(ctx, nil)
	if err != nil {
		return nil, err
	}
	baseFee := new(big.Int).Set(header.BaseFee)
	base := new(big.Int).Set(header.BaseFee)

	tip, err := c.SuggestGasTipCap(ctx)
	if err != nil || tip == nil {
		tip = big.NewInt(100_000_000)
	}

	// Ensure minimum tip (0.5 Gwei)
	minTip := big.NewInt(500_000_000)
	if tip.Cmp(minTip) < 0 {
		tip = minTip
	}

	// Now your multipliers will actually have an effect

	maxLow := new(big.Int).Add(base, tip) // base + 1x tip
	maxMed := new(big.Int).Add(base, new(big.Int).Mul(tip, big.NewInt(15)))
	maxMed.Div(maxMed, big.NewInt(10)) // base + 1.5x tip

	maxHigh := new(big.Int).Add(base, new(big.Int).Mul(tip, big.NewInt(2)))

	// -------------------------
	// 6. RAW EVM meta (needed for UI "raw" block)
	// -------------------------
	evm := &evmMeta{
		GasLimit:    gl,
		BaseFee:     baseFee,
		PriorityTip: tip,
		MaxFeeLow:   maxLow,
		MaxFeeMed:   maxMed,
		MaxFeeHigh:  maxHigh,
		ValueWei:    big.NewInt(0),
		To:          token,
		Data:        data,
		ChainIDEVM:  common.IfNil(cm.ChainIDEVM, big.NewInt(1)),
	}

	ethPrice := 0.0
	if a.priceSvc != nil {
		price, err := a.priceSvc.GetSymbolPrices([]string{"ETH"}, "USD")
		if err == nil && price["ETH"] > 0 {
			ethPrice = price["ETH"]
		}
	}
	b, _ := json.MarshalIndent(evm, "", "  ")
	fmt.Println("evm meta:", string(b))

	raw := &RawWrapper{
		Symbol:       cm.Symbol,
		Decimals:     decimals,
		DefaultIndex: 1,
		Meta:         evm,
	}

	ui := BuildERC20UIResponse(
		cm.Symbol,
		decimals,
		req.From,
		req.To,
		gl,
		maxLow,
		maxMed,
		maxHigh,
		ethPrice,
		raw,
	)

	// -------------------------
	// 8. Return UI response
	// -------------------------
	return common.Success[any](ui), nil
}

func toTokenRaw(human string, decimals string) (*big.Int, error) {
	// Convert decimals string → int64
	dInt, err := strconv.ParseInt(decimals, 10, 64)
	if err != nil || dInt < 0 {
		dInt = 18 // default fallback
	}

	// Convert human amount → big.Float
	f, ok := new(big.Float).SetString(human)
	if !ok {
		return nil, fmt.Errorf("bad amount")
	}

	// scale = 10^decimals
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(dInt), nil)
	scaleFloat := new(big.Float).SetInt(scale)

	// f = f * scale
	f.Mul(f, scaleFloat)

	out := new(big.Int)
	f.Int(out) // truncate decimals (same as ERC-20 behavior)

	return out, nil
}

type FeeOption struct {
	Speed  string `json:"speed"`
	Gwei   string `json:"gwei"`
	EthFee string `json:"eth_fee"`
	UsdFee string `json:"usd_fee"`
	ETA    string `json:"eta"`
}

func maskAddress(addr string) string {
	if len(addr) < 10 {
		return addr
	}
	// spacing every 4 chars
	out := ""
	for i := 0; i < len(addr); i += 4 {
		end := i + 4
		if end > len(addr) {
			end = len(addr)
		}
		out += addr[i:end] + " "
	}
	return strings.TrimSpace(out)
}

func weiToEth(v *big.Int) *big.Float {
	f := new(big.Float).SetInt(v)
	return new(big.Float).Quo(f, big.NewFloat(1e18))
}

func weiToGwei(v *big.Int) *big.Float {
	f := new(big.Float).SetInt(v)
	return new(big.Float).Quo(f, big.NewFloat(1e9))
}

func BuildERC20UIResponse(
	symbol string,
	decimals string,
	from string,
	to string,
	gasLimit uint64,
	maxLow *big.Int,
	maxMed *big.Int,
	maxHigh *big.Int,
	ethPrice float64,
	raw any,
) GasUIResponse {

	// ETH fees for Fast/Med/Slow
	feeLowWei := new(big.Int).Mul(big.NewInt(int64(gasLimit)), maxLow)
	feeMedWei := new(big.Int).Mul(big.NewInt(int64(gasLimit)), maxMed)
	feeHighWei := new(big.Int).Mul(big.NewInt(int64(gasLimit)), maxHigh)

	feeLowEth := weiToEth(feeLowWei)
	feeMedEth := weiToEth(feeMedWei)
	feeHighEth := weiToEth(feeHighWei)

	// USD fees
	lowUsd, _ := new(big.Float).Mul(feeLowEth, big.NewFloat(ethPrice)).Float64()
	medUsd, _ := new(big.Float).Mul(feeMedEth, big.NewFloat(ethPrice)).Float64()
	highUsd, _ := new(big.Float).Mul(feeHighEth, big.NewFloat(ethPrice)).Float64()

	// GWEI values
	gweiLow := weiToGwei(maxLow)
	gweiMed := weiToGwei(maxMed)
	gweiHigh := weiToGwei(maxHigh)

	return GasUIResponse{
		Symbol:       symbol,
		Decimals:     decimals,
		DefaultIndex: 1,

		MaskedFrom: maskAddress(from),
		MaskedTo:   maskAddress(to),

		EstimatedGasEth: feeMedEth.Text('f', 8),
		EstimatedGasUsd: fmt.Sprintf("%.2f", medUsd),

		FeeOptions: []FeeOption{
			{
				Speed:  "Fast",
				Gwei:   gweiHigh.Text('f', 4),
				EthFee: feeHighEth.Text('f', 8),
				UsdFee: fmt.Sprintf("%.2f", highUsd),
				ETA:    "~8 secs",
			},
			{
				Speed:  "Medium",
				Gwei:   gweiMed.Text('f', 4),
				EthFee: feeMedEth.Text('f', 8),
				UsdFee: fmt.Sprintf("%.2f", medUsd),
				ETA:    "~16 secs",
			},
			{
				Speed:  "Slow",
				Gwei:   gweiLow.Text('f', 4),
				EthFee: feeLowEth.Text('f', 8),
				UsdFee: fmt.Sprintf("%.2f", lowUsd),
				ETA:    "~24 secs",
			},
		},

		Raw: raw, // include your original Meta object
	}
}
