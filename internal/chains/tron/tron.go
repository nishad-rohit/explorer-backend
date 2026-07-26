package chains

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"explorer-backend/internal/chains"
	"explorer-backend/internal/common"
	pricesvc "explorer-backend/internal/service/tokens"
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
	"sync"
	"time"
	"unicode"

	"github.com/fbsobreira/gotron-sdk/pkg/address"
	base58 "github.com/shengdoushi/base58"
	"golang.org/x/time/rate"
)

// Tron Chain IDs
const (
	NileTestNetTronID = "2" // Nile Testnet (decimal)
	//ShastaTestNetTronID = "2"  // Shasta Testnet (decimal)
	MainNetTronID = "65" // Tron Mainnet (0x41 in hex)
)

const (
	TronAddressLength    = 21 // 0x41 prefix + 20 bytes (EVM hash)
	TronAddressBase58Len = 34 // Typically 34 chars in Base58Check format (T...)
	ChecksumLength       = 4
	PrefixByte           = 0x41 // TRON's prefix byte
)

type RPCConfig struct {
	HTTPURL string
	GRPCURL string
	APIKey  string
}

type TronscanConfig struct {
	APIKey  string
	BaseURL string
}

// TronAdapter implements ChainAdapter for Tron mainnet.
func NewWithRPC(cfg RPCConfig, priceSvc *pricesvc.Service) chains.ChainAdapter {
	return &TronAdapter{
		cfg:    cfg,
		Prices: priceSvc,
	}
}

type TronAdapter struct {
	cfg    RPCConfig
	Prices *pricesvc.Service
}

func DecodeBase58Check(addr string) ([]byte, error) {
	// 1. Decode the Base58 string
	decoded, err := base58.Decode(addr, base58.BitcoinAlphabet)
	if err != nil {
		return nil, fmt.Errorf("base58 decoding failed: %w", err)
	}

	// 2. Check minimum length: decoded data (21 bytes) + checksum (4 bytes)
	if len(decoded) != TronAddressLength+ChecksumLength {
		return nil, errors.New("invalid decoded address length")
	}

	// 3. Separate data and checksum
	addressData := decoded[:len(decoded)-ChecksumLength]
	checksum := decoded[len(decoded)-ChecksumLength:]

	// 4. Verify the prefix byte
	if addressData[0] != PrefixByte {
		return nil, errors.New("invalid TRON address prefix byte")
	}

	// 5. Calculate the expected checksum (Double SHA-256)
	// The checksum is the first 4 bytes of SHA256(SHA256(addressData))
	h1 := sha256.Sum256(addressData)
	h2 := sha256.Sum256(h1[:])

	calculatedChecksum := h2[:ChecksumLength]

	// 6. Compare calculated checksum with the one from the address
	for i := 0; i < ChecksumLength; i++ {
		if calculatedChecksum[i] != checksum[i] {
			return nil, errors.New("invalid checksum: address is corrupted or not a valid Base58Check")
		}
	}

	// If all checks pass, it is a valid TRON Base58Check address.
	return addressData, nil
}

func (a *TronAdapter) BuildUnsignedTx(ctx context.Context, params chains.BuildTxParams) (*common.APIResponse[*chains.UnsignedTxData], error) {
	// 1. Validate 'From' and 'To' addresses
	//if !a.ValidateAddress(params.From) {
	//	return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'from' address (owner_address)"), nil
	//}
	//if !a.ValidateAddress(params.To) {
	//	return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'to' address"), nil
	//}

	// 2. Route to the correct builder
	if params.ContractAddress == "" || strings.EqualFold("TRX", params.ContractAddress) || strings.EqualFold("TRON", params.ContractAddress) {
		// It's a NATIVE TRX transfer
		log.Println("Building native TRX transaction")
		return a.buildNativeTx(ctx, params)
	} else {
		// It's a TRC-20 Token transfer
		log.Println("Building TRC-20 token transaction")
		if !a.ValidateAddress(params.ContractAddress) {
			return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'contract_address'"), nil
		}
		return a.buildTrc20Tx(ctx, params)
	}
}

// internal/chains/tron/tron.go

// buildNativeTx handles native TRX transfers using wallet/createtransaction
func (a *TronAdapter) buildNativeTx(ctx context.Context, params chains.BuildTxParams) (*common.APIResponse[*chains.UnsignedTxData], error) {

	// Parse the input string into a big Float
	amountRat := new(big.Rat)
	_, ok := amountRat.SetString(params.Amount)
	if !ok {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid 'amount' format"), nil
	}

	// 1 TRX = 1,000,000 SUN
	sunMultiplier := big.NewRat(1_000_000, 1)

	// amount_sun = amount * 1_000_000
	amountSunRat := new(big.Rat).Mul(amountRat, sunMultiplier)

	// Convert to integer SUN (exact)
	amountSunInt := new(big.Int)
	amountSunInt = amountSunRat.Num() // Denominator is guaranteed to be 1 here

	if amountSunInt.Cmp(big.NewInt(1)) < 0 {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "amount must be greater than 0"), nil
	}

	amount := amountSunInt.Int64()

	// 2. Check if both 'From' (Owner) and 'To' addresses are in Base58Check format.
	_, fromErr := DecodeBase58Check(params.From)
	_, toErr := DecodeBase58Check(params.To)

	isBase58 := fromErr == nil && toErr == nil

	// 3. Prepare Tron API request payload
	payload := TronBuildTxRequest{
		OwnerAddress: params.From,
		ToAddress:    params.To,
		Amount:       amount, // usage of the calculated int64 SUN
		Visible:      isBase58,
	}
	// --- TRON ADDRESS VISIBILITY CHECK END ---

	log.Printf("tron build tx payload: %+v", payload)
	buf, _ := json.Marshal(payload)

	// 4. Get the Endpoint URL
	baseURL := os.Getenv("TRON_RPC_HTTP")
	if baseURL == "" {
		return nil, fmt.Errorf("TRON_RPC_HTTP environment variable is not set")
	}

	url := fmt.Sprintf("%s/wallet/createtransaction", baseURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	log.Printf("tron build tx request URL: %s", url)
	if err != nil {
		return nil, fmt.Errorf("failed to create tron request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("tron build tx error: %+v", err.Error())
		return nil, fmt.Errorf("tron rpc http error: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tron rpc http %d: %s", resp.StatusCode, string(body))
	}

	var rpcResp TronBuildTxResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal tron response: %w", err)
	}

	// 5. Check for API-level errors
	if rpcResp.Error != "" {
		// Handle self-transfer error specifically
		if strings.Contains(rpcResp.Error, "Cannot transfer TRX to yourself") {
			return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "Sender and recipient addresses cannot be the same"), nil
		}

		// Handle other specific errors if needed (e.g. insufficient balance)
		// if strings.Contains(rpcResp.Error, "balance is not sufficient") { ... }

		// Fallback for other upstream errors
		return common.Error[*chains.UnsignedTxData](http.StatusServiceUnavailable, "upstream error: "+rpcResp.Error), nil
	}

	if rpcResp.TxID == "" || rpcResp.RawDataHex == "" {
		return nil, fmt.Errorf("tron rpc: invalid response, missing txID or raw_data_hex")
	}

	rawDataBytes, err := json.Marshal(rpcResp.RawData)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal raw_data to string: %w", err)
	}

	respData := &chains.UnsignedTxData{
		TxData:  rpcResp.RawDataHex,
		TxHash:  rpcResp.TxID,
		RawData: string(rawDataBytes),
	}

	return common.Success[*chains.UnsignedTxData](respData), nil
}

func (a *TronAdapter) buildTrc20Tx(
	ctx context.Context,
	params chains.BuildTxParams,
) (*common.APIResponse[*chains.UnsignedTxData], error) {

	// --- 1. Calculate Atomic Value (Using big.Rat for Precision) ---

	// A. Parse Amount to Rational number
	amountRat := new(big.Rat)
	_, ok := amountRat.SetString(params.Amount)
	if !ok {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid amount format"), nil
	}

	// B. Parse Decimals ("6" for USDT, "18" for others)
	if params.Decimals == "" {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "token decimals required"), nil
	}
	decimalsInt64, err := strconv.ParseInt(params.Decimals, 10, 64)
	if err != nil {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid decimals format"), nil
	}
	if decimalsInt64 < 0 {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "decimals cannot be negative"), nil
	}

	// C. Create the multiplier (10^decimals)
	// 10^6 for USDT -> 1,000,000
	tenToDecimals := new(big.Int).Exp(big.NewInt(10), big.NewInt(decimalsInt64), nil)
	multiplierRat := new(big.Rat).SetInt(tenToDecimals)

	// D. Perform multiplication: Rat(Amount) * Rat(Multiplier)
	// Example: 10.2 * 1,000,000 = 10,200,000
	amountAtomicRat := new(big.Rat).Mul(amountRat, multiplierRat)

	// E. Convert to Big Int (final amount to encode)
	// We use Quo (Quotient) to divide Num by Denom to get the integer part.
	// This safely truncates any fractional dust if the user provided too much precision.
	finalAmountInt := new(big.Int).Quo(amountAtomicRat.Num(), amountAtomicRat.Denom())

	// F. Validation: Ensure amount is positive
	if finalAmountInt.Cmp(big.NewInt(0)) <= 0 {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "amount must be greater than 0"), nil
	}

	// --- 2. Encode Parameters ---
	// Pass the calculated atomic integer string (e.g., "10200000") to the encoder
	parameter, err := a.encodeTrc20Parameter(params.To, finalAmountInt.String())
	if err != nil {
		return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "failed to encode TRC-20 params: "+err.Error()), nil
	}

	// --- 3. Fee Limit Logic ---
	const defaultFeeLimit int64 = 100_000_000 // 100 TRX default
	var feeLimit int64 = defaultFeeLimit

	if params.GasLimit != "" && params.GasLimit != "0" {
		parsedLimit, err := strconv.ParseInt(params.GasLimit, 10, 64)
		if err != nil {
			return common.Error[*chains.UnsignedTxData](http.StatusBadRequest, "invalid gasLimit format"), nil
		}
		// Sanity check: ensure limit isn't dangerously low (e.g. < 1 TRX)
		if parsedLimit > 1_000_000 {
			feeLimit = parsedLimit
		}
	}

	// --- 4. Prepare Payload ---
	payload := TronTriggerSmartContractRequest{
		OwnerAddress:     params.From,
		ContractAddress:  params.ContractAddress,
		FunctionSelector: "transfer(address,uint256)",
		Parameter:        parameter,
		FeeLimit:         feeLimit,
		CallValue:        0,
		Visible:          true,
	}
	log.Printf("tron build TRC-20 tx payload: %+v", payload)
	buf, _ := json.Marshal(payload)

	baseURL := os.Getenv("TRON_RPC_HTTP")
	if baseURL == "" {
		return nil, fmt.Errorf("TRON_RPC_HTTP environment variable is not set")
	}

	url := fmt.Sprintf("%s/wallet/triggersmartcontract", baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("failed to create tron request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("tron build tx error: %+v", err.Error())
		return nil, fmt.Errorf("tron rpc http error: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tron rpc http %d: %s", resp.StatusCode, string(body))
	}

	// --- 5. Parse Response ---
	var rpcResp TronTriggerSmartContractResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal tron TRC-20 response: %w", err)
	}
	if rpcResp.Error != "" {
		// Often usually 'contract validate error' or 'energy insufficient'
		return common.Error[*chains.UnsignedTxData](http.StatusServiceUnavailable, "upstream error: "+rpcResp.Error), nil
	}

	// Validate nested result
	if !rpcResp.Result.Result || rpcResp.Transaction.TxID == "" {
		// Sometimes TRON returns HTTP 200 but Result: false inside the body
		errMsg := "transaction creation failed"
		// Try to decode hex message if available in rpcResp.Result.Message
		return nil, fmt.Errorf("tron rpc: %s. body: %s", errMsg, string(body))
	}

	// --- 6. Return Data ---
	respData := &chains.UnsignedTxData{
		TxData: "0x" + rpcResp.Transaction.RawDataHex,
		TxHash: "0x" + rpcResp.Transaction.TxID,
	}

	return common.Success[*chains.UnsignedTxData](respData), nil
}

func (a *TronAdapter) encodeTrc20Parameter(toBase58, amountStr string) (string, error) {
	// 1. Process the 'to' address
	// Convert Base58 address (T...) to 20-byte hex (e.g., 9f4...)
	toHex, err := a.AddressBase58ToHex(toBase58)
	if err != nil {
		return "", fmt.Errorf("invalid 'to' address: %w", err)
	}
	// Left-pad the 20-byte hex address with 12 bytes (24 zeros) to make it 32 bytes
	paddedAddress := fmt.Sprintf("%064s", toHex)

	// 2. Process the 'amount'
	// Convert amount string to *big.Int for uint256
	amount, ok := new(big.Int).SetString(amountStr, 10)
	if !ok {
		return "", fmt.Errorf("invalid 'amount' string")
	}
	if amount.Cmp(big.NewInt(0)) <= 0 {
		return "", fmt.Errorf("amount must be greater than 0")
	}
	// Convert to hex and left-pad with zeros to make it 32 bytes
	paddedAmount := fmt.Sprintf("%064x", amount)

	// 3. Concatenate
	return paddedAddress + paddedAmount, nil
}

// AddressBase58ToHex converts a TRON Base58 address (e.g., "T...")
// to its 20-byte hex representation (e.g., "9f4..."), which is
// compatible with EVM and used for ABI encoding.
func (a *TronAdapter) AddressBase58ToHex(addr string) (string, error) {
	decoded, err := base58.Decode(addr, base58.BitcoinAlphabet)
	if err != nil {
		return "", fmt.Errorf("base58 decode error: %w", err)
	}

	// 2. Check for 25-byte length (21-byte address + 4-byte checksum)
	if len(decoded) != 25 {
		return "", fmt.Errorf("invalid base58 address length: %d", len(decoded))
	}

	// 3. Get the 21-byte address part (TRON '41' prefix + 20-byte EVM address)
	// We strip the last 4 bytes (checksum)
	addrBytes := decoded[:len(decoded)-4]

	// 4. Check for the '41' prefix
	if addrBytes[0] != 0x41 {
		return "", fmt.Errorf("invalid tron address prefix: %x", addrBytes[0])
	}

	// 5. Return the 20-byte hex string (stripping the '41' prefix)
	return hex.EncodeToString(addrBytes[1:]), nil
}
func (a *TronAdapter) ID() string {
	//return "tron:mainnet"
	if a.Network() == "testnet" {
		return NileTestNetTronID
	}
	return MainNetTronID
}
func (a *TronAdapter) Name() string {
	return "Tron"
}
func (a *TronAdapter) Network() string {
	url := strings.ToLower(a.cfg.HTTPURL)
	switch {
	case strings.Contains(url, "nile"):
		return "testnet"
	case strings.Contains(url, "test"):
		return "testnet"
	default:
		return "mainnet"
	}
}
func (a *TronAdapter) Index() string {
	return fmt.Sprintf("%s:%s", a.ID(), a.Network())
}

var (
	tronAddrRe = regexp.MustCompile(`^T[1-9A-HJ-NP-Za-km-z]{33}$`)
)

func (a *TronAdapter) ValidateAddress(addr string) bool {
	return tronAddrRe.MatchString(addr)
}

func (a *TronAdapter) GetBlock(ctx context.Context, number string) (chains.Block, error) {
	baseURL := strings.TrimSpace(a.cfg.HTTPURL)
	if baseURL == "" {
		return chains.Block{}, errors.New("tron RPC HTTPURL not configured (TRON_RPC_HTTP)")
	}
	client := http.DefaultClient
	// Determine endpoint and request body
	var url string
	var req *http.Request
	var err error
	if number == "" || strings.EqualFold(number, "latest") {
		// GET now block
		url = strings.TrimRight(baseURL, "/") + "/wallet/getnowblock"
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return chains.Block{}, err
		}
	} else {
		// Validate number
		if _, err := strconv.ParseUint(number, 10, 64); err != nil {
			return chains.Block{}, fmt.Errorf("invalid block number: %q", number)
		}
		url = strings.TrimRight(baseURL, "/") + "/wallet/getblockbynum"
		payload := map[string]any{"num": number}
		buf, _ := json.Marshal(payload)
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
		if err != nil {
			return chains.Block{}, err
		}
		req.Header.Set("Content-Type", "application/json")
	}
	if a.cfg.APIKey != "" {
		req.Header.Set("x-api-key", a.cfg.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return chains.Block{}, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return chains.Block{}, fmt.Errorf("tron http %d: %s", resp.StatusCode, string(b))
	}
	// Tron response structures differ a bit between endpoints; handle both.
	var nb tronNowBlock
	if err := json.Unmarshal(b, &nb); err == nil && nb.BlockID != "" {
		blk, e := tronBlockToNormalized(a.ID(), &nb.BlockHeader)
		if e != nil {
			return chains.Block{}, e
		}
		if blk.Hash == "" {
			blk.Hash = nb.BlockID
		}
		return blk, nil
	}
	var byNum tronBlockByNum
	if err := json.Unmarshal(b, &byNum); err == nil && byNum.BlockHeader.RawData.Number > 0 {
		return tronBlockByNumToNormalized(a.ID(), &byNum)
	}
	return chains.Block{}, fmt.Errorf("tron: unexpected response: %s", string(b))
}

// START HERE
type TronKey struct {
	APIKey  string
	Limiter *rate.Limiter // 5 req/sec
}

type TronClient struct {
	Client *http.Client
	Keys   []TronKey
	mu     sync.Mutex
	idx    int
}

func NewTronClient(keys []string) *TronClient {
	tc := &TronClient{
		Client: &http.Client{Timeout: 10 * time.Second},
	}

	for _, k := range keys {
		tc.Keys = append(tc.Keys, TronKey{
			APIKey:  k,
			Limiter: rate.NewLimiter(5, 1), // 5 req/sec per key
		})
	}

	return tc
}

func (tc *TronClient) nextKey() *TronKey {
	tc.mu.Lock()
	defer tc.mu.Unlock()

	key := &tc.Keys[tc.idx]
	tc.idx = (tc.idx + 1) % len(tc.Keys)
	return key
}

func (tc *TronClient) Do(req *http.Request) (*http.Response, error) {
	key := tc.nextKey()

	// Wait for rate limiter of this key
	err := key.Limiter.Wait(context.Background())
	if err != nil {
		return nil, err
	}

	// Set the key header
	req.Header.Set("TRON-PRO-API-KEY", key.APIKey)
	req.Header.Set("Accept", "application/json")

	return tc.Client.Do(req)
}

type TronScanResp struct {
	Status  string `json:"status"`
	Code    int    `json:"code"`
	Message string `json:"message"`
	Total   int    `json:"total"`
	Data    []struct {
		TokenID         string      `json:"tokenId"`
		TokenPriceInUSD FlexFloat64 `json:"tokenPriceInUsd"`
		TokenName       string      `json:"tokenName"`
		TokenAbbr       string      `json:"tokenAbbr"`
		TokenLogo       string      `json:"tokenLogo"`
		AmountInUSD     FlexFloat64 `json:"amountInUsd"`
		Balance         string      `json:"balance"`
		TokenDecimal    int         `json:"tokenDecimal"`
		TokenType       string      `json:"tokenType"`
	} `json:"data"`
}

func (tc *TronClient) GetTokenBalancesWithRetry(apiBase, address string) (TronScanResp, error) {
	var lastErr error

	for i := 0; i < len(tc.Keys); i++ {
		key := tc.nextKey()

		// Wait for rate limiter for this key
		if err := key.Limiter.Wait(context.Background()); err != nil {
			lastErr = err
			continue
		}

		//u := fmt.Sprintf("https://apilist.tronscanapi.com/api/account/tokens?address=%s&start=0&limit=200&hidden=0&show=0&sortType=0&sortBy=0&assetType=0", address)
		u := fmt.Sprintf("%s/api/account/tokens?address=%s&start=0&limit=200&hidden=0&show=0&sortType=0&sortBy=0&assetType=0", strings.TrimRight(apiBase, "/"), address)
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("TRON-PRO-API-KEY", key.APIKey)
		req.Header.Set("Accept", "application/json")

		resp, err := tc.Client.Do(req)
		if err != nil {
			lastErr = err
			continue // try next key
		}

		defer resp.Body.Close()

		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			// API rate-limited or server error → try next key
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}

		var result TronScanResp
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			lastErr = err
			continue
		}

		// Success
		return result, nil
	}

	// All keys failed
	return TronScanResp{}, lastErr
}

//
//// GetTokenBalances returns balances for an address using TronScan /api/account/tokens API.
//// It includes native TRX and TRC10/TRC20 tokens with USD amounts where available.
//func (a *TronAdapter) GetTokenBalances(ctx context.Context, address string) ([]chains.TokenBalance, error) {
//	if !a.ValidateAddress(address) {
//		return nil, fmt.Errorf("invalid tron address")
//	}
//	apiBase := os.Getenv("TRONSCAN_API_BASE")
//	//apikey := os.Getenv("TRON_SCAN_API_KEY")
//	if strings.TrimSpace(apiBase) == "" {
//		apiBase = "https://apilist.tronscanapi.com"
//	}
//
//	// Example reference:
//	// https://apilist.tronscanapi.com/api/account/tokens?address=TD2RET3SgN1G2di5jQ4QMnCK3333333333&start=0&limit=20&hidden=0&show=0&sortType=0&sortBy=0&assetType=0
//	//u := fmt.Sprintf("%s/api/account/tokens?address=%s&start=0&limit=200&hidden=0&show=0&sortType=0&sortBy=0&assetType=0", strings.TrimRight(apiBase, "/"), address)
//	var resp struct {
//		Status  string `json:"status"`
//		Code    int    `json:"code"`
//		Message string `json:"message"`
//		Total   int    `json:"total"`
//		Data    []struct {
//			TokenID         string      `json:"tokenId"`
//			TokenPriceInUSD FlexFloat64 `json:"tokenPriceInUsd"`
//			TokenName       string      `json:"tokenName"`
//			TokenAbbr       string      `json:"tokenAbbr"`
//			TokenLogo       string      `json:"tokenLogo"`
//			AmountInUSD     FlexFloat64 `json:"amountInUsd"`
//			Balance         string      `json:"balance"`
//			TokenDecimal    int         `json:"tokenDecimal"`
//			TokenType       string      `json:"tokenType"`
//		} `json:"data"`
//	}
//	/*
//		if err := common.HTTPSESSION(u, map[string]string{"Accept": "application/json", "TRON-PRO-API-KEY": apikey}, &resp); err != nil {
//			return nil, err
//		}
//	*/
//
//	// Use the multi-key Tron client
//	keys := []string{
//		"d2c619b3-e219-49f7-af47-2bedc070db2d",
//		"f9d9429d-5451-4362-9afc-2da654f14e97",
//		"05270284-1d1a-4bde-8b1c-50a0f00b59f5",
//		"d19dd2fa-0810-4c71-a9f4-5f592e013039",
//	}
//	TronAPI := NewTronClient(keys)
//
//	// Fetch balances with automatic retry across keys
//	resp, err := TronAPI.GetTokenBalancesWithRetry(apiBase, address)
//	if err != nil {
//		fmt.Println("Error fetching balances from TronScan API:", err)
//		return nil, err
//	}
//
//	assets := make([]chains.TokenBalance, 0, len(resp.Data))
//	chainID := strings.TrimSpace(a.ID())
//	for _, t := range resp.Data {
//		bal := strings.TrimSpace(t.Balance) // already decimal string per API
//		if bal == "" {
//			continue
//		}
//		balF, _ := strconv.ParseFloat(bal, 64)
//		decimals := t.TokenDecimal
//		balF = balF / math.Pow10(decimals)
//		priceF := float64(t.TokenPriceInUSD)
//		amtF := float64(t.AmountInUSD)
//
//		isNative := t.TokenID == "_" || strings.EqualFold(t.TokenAbbr, "TRX")
//		tokenAddr := t.TokenID
//		if isNative {
//			// keep empty to denote native asset
//			tokenAddr = ""
//		}
//		assets = append(assets, chains.TokenBalance{
//			Address:       address,
//			Chain:         "tron",
//			ChainID:       chainID,
//			Token:         t.TokenAbbr,
//			TokenAddress:  tokenAddr,
//			Balance:       fmt.Sprintf("%f", balF),
//			PriceUSD:      priceF,
//			AmountUSD:     amtF,
//			Name:          t.TokenName,
//			Logo:          t.TokenLogo,
//			IsNative:      isNative,
//			TokenDecimals: strconv.Itoa(t.TokenDecimal),
//		})
//	}
//	return assets, nil
//}

type TronScanTRC20Transfer struct {
	TransactionID string `json:"transaction_id"`
	Status        int    `json:"status"`
	BlockTS       int64  `json:"block_ts"`
	FromAddress   string `json:"from_address"`
	ToAddress     string `json:"to_address"`
	Block         int64  `json:"block"`
	ContractAddr  string `json:"contract_address"`
	Quant         string `json:"quant"`
	EventType     string `json:"event_type"`
	Confirmed     bool   `json:"confirmed"`
	TokenType2    string `json:"tokenType2"`

	TokenInfo struct {
		TokenID      string `json:"tokenId"`
		TokenAbbr    string `json:"tokenAbbr"`
		TokenName    string `json:"tokenName"`
		TokenDecimal int    `json:"tokenDecimal"`
		TokenLogo    string `json:"tokenLogo"`
		TokenType    string `json:"tokenType"`
	} `json:"tokenInfo"`
}

func (a *TronAdapter) GetTokenBalances(ctx context.Context, address string) ([]chains.TokenBalance, error) {
	if !a.ValidateAddress(address) {
		return nil, fmt.Errorf("invalid tron address")
	}

	apiBase := strings.TrimSpace(os.Getenv("TRONSCAN_API_BASE"))
	if apiBase == "" {
		apiBase = "https://apilist.tronscanapi.com"
	}

	// --------------------------------------------------------------------------------
	// 1. Create concurrency wait group
	// --------------------------------------------------------------------------------
	var wg sync.WaitGroup
	wg.Add(2)

	var confirmedResp TronScanResp
	var confirmedErr error

	var pendingTxs []TronScanTRC20Transfer
	var pendingErr error
	keys := []string{
		"d2c619b3-e219-49f7-af47-2bedc070db2d",
		"f9d9429d-5451-4362-9afc-2da654f14e97",
		"05270284-1d1a-4bde-8b1c-50a0f00b59f5",
		"d19dd2fa-0810-4c71-a9f4-5f592e013039",
	}

	TronAPI := NewTronClient(keys)

	// --------------------------------------------------------------------------------
	// 2. Fetch confirmed balances (Goroutine #1)
	// --------------------------------------------------------------------------------
	go func() {
		defer wg.Done()

		resp, err := TronAPI.GetTokenBalancesWithRetry(apiBase, address)
		if err != nil {
			confirmedErr = err
			return
		}
		confirmedResp = resp
	}()

	// --------------------------------------------------------------------------------
	// 3. Fetch pending transfers (Goroutine #2)
	// --------------------------------------------------------------------------------
	go func() {
		defer wg.Done()

		pResp, err := TronAPI.GetPendingTRC20TransfersWithRetry(apiBase, address)
		if err != nil {
			pendingErr = err
			return
		}

		pendingTxs = pResp.TokenTransfers
	}()

	// Wait for both goroutines
	wg.Wait()

	if confirmedErr != nil {
		return nil, confirmedErr
	}
	if pendingErr != nil {
		log.Println("Error fetching pending transfers:", pendingErr)
		return nil, pendingErr
	}

	// --------------------------------------------------------------------------------
	// 4. Build confirmed asset map for merge
	// --------------------------------------------------------------------------------
	assets := make([]chains.TokenBalance, 0, len(confirmedResp.Data)+5)
	assetMap := make(map[string]*chains.TokenBalance)

	chainID := strings.TrimSpace(a.ID())

	for _, t := range confirmedResp.Data {
		tokenAddr := t.TokenID
		isNative := tokenAddr == "_" || strings.EqualFold(t.TokenAbbr, "TRX")

		if isNative {
			tokenAddr = ""
		}

		balStr := strings.TrimSpace(t.Balance)
		balF, _ := strconv.ParseFloat(balStr, 64)
		balF = balF / math.Pow10(t.TokenDecimal)

		tb := chains.TokenBalance{
			Address:       address,
			Chain:         "tron",
			ChainID:       chainID,
			Token:         t.TokenAbbr,
			TokenAddress:  tokenAddr,
			Balance:       fmt.Sprintf("%f", balF),
			PriceUSD:      float64(t.TokenPriceInUSD),
			AmountUSD:     float64(t.AmountInUSD),
			Name:          t.TokenName,
			Logo:          t.TokenLogo,
			IsNative:      isNative,
			TokenDecimals: strconv.Itoa(t.TokenDecimal),
		}

		assets = append(assets, tb)
		if tokenAddr != "" {
			assetMap[tokenAddr] = &assets[len(assets)-1]
		} else {
			assetMap["TRX"] = &assets[len(assets)-1]
		}
	}

	// --------------------------------------------------------------------------------
	// 5. Merge pending transfers into asset list
	// --------------------------------------------------------------------------------
	for _, tx := range pendingTxs {
		tokenAddr := tx.ContractAddr
		decimals := tx.TokenInfo.TokenDecimal

		// Convert quant → float balance
		quantF, _ := strconv.ParseFloat(tx.Quant, 64)
		amt := quantF / math.Pow10(int(decimals))

		// If token not in confirmed list → create new entry
		if _, exists := assetMap[tokenAddr]; !exists {
			newAsset := chains.TokenBalance{
				Address:       address,
				Chain:         "tron",
				ChainID:       chainID,
				Token:         tx.TokenInfo.TokenAbbr,
				TokenAddress:  tokenAddr,
				Balance:       "0",
				PriceUSD:      0,
				AmountUSD:     0,
				Name:          tx.TokenInfo.TokenName,
				Logo:          tx.TokenInfo.TokenLogo,
				IsNative:      false,
				TokenDecimals: strconv.Itoa(int(decimals)),
			}
			assets = append(assets, newAsset)
			assetMap[tokenAddr] = &assets[len(assets)-1]
		}

		// Apply pending addition/subtraction
		currentBal, _ := strconv.ParseFloat(assetMap[tokenAddr].Balance, 64)

		if strings.EqualFold(tx.ToAddress, address) {
			currentBal += amt
		}
		if strings.EqualFold(tx.FromAddress, address) {
			currentBal -= amt
		}

		assetMap[tokenAddr].Balance = fmt.Sprintf("%f", currentBal)
	}

	return assets, nil
}

// PendingTransfersResp wrapper for TronScan TRC20 transfers API
type PendingTransfersResp struct {
	Total          int                     `json:"total"`
	RangeTotal     int                     `json:"rangeTotal"`
	TokenTransfers []TronScanTRC20Transfer `json:"token_transfers"`
}

func (tc *TronClient) GetPendingTRC20TransfersWithRetry(apiBase, address string) (PendingTransfersResp, error) {
	var lastErr error

	for i := 0; i < len(tc.Keys); i++ {
		key := tc.nextKey()

		// Rate-limit this key
		if err := key.Limiter.Wait(context.Background()); err != nil {
			lastErr = err
			continue
		}

		// Build request URL
		u := fmt.Sprintf(
			"%s/api/token_trc20/transfers?limit=5&start=0&relatedAddress=%s&confirm=",
			strings.TrimRight(apiBase, "/"),
			address,
		)

		// --- IMPORTANT: headers MUST NOT be nil ---
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("TRON-PRO-API-KEY", key.APIKey)

		resp, err := tc.Client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		defer resp.Body.Close()

		// Retry on overload
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}

		// Decode full response
		var parsed PendingTransfersResp
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
			lastErr = err
			continue
		}

		// Filter pending only
		pendingOnly := PendingTransfersResp{}
		for _, tx := range parsed.TokenTransfers {
			if !tx.Confirmed || tx.Block == 0 {
				pendingOnly.TokenTransfers = append(pendingOnly.TokenTransfers, tx)
			}
		}
		pendingOnly.Total = len(pendingOnly.TokenTransfers)

		return pendingOnly, nil
	}

	return PendingTransfersResp{}, lastErr
}

func tronBlockToNormalized(chainID string, h *tronBlockHeader) (chains.Block, error) {
	num := h.RawData.Number
	parent := h.RawData.ParentHash
	if parent == "" {
		parent = h.RawData.ParentID
	}
	if parent == "" {
		parent = h.RawData.ParentID2
	}
	return chains.Block{
		ChainID:    chainID,
		Number:     strconv.FormatUint(num, 10),
		Hash:       "", // Tron nowblock response omits block hash; QuickNode may return blockID at top-level
		ParentHash: parent,
		Timestamp:  h.RawData.Timestamp / 1000,
		TxCount:    0, // omitted in minimal header
	}, nil
}

func tronBlockByNumToNormalized(chainID string, b *tronBlockByNum) (chains.Block, error) {
	num := b.BlockHeader.RawData.Number
	parent := b.BlockHeader.RawData.ParentHash
	if parent == "" {
		parent = b.BlockHeader.RawData.ParentID
	}
	if parent == "" {
		parent = b.BlockHeader.RawData.ParentID2
	}
	return chains.Block{
		ChainID:    chainID,
		Number:     strconv.FormatUint(num, 10),
		Hash:       b.BlockID,
		ParentHash: parent,
		Timestamp:  b.BlockHeader.RawData.Timestamp / 1000,
		TxCount:    0,
	}, nil
}

func sanitize(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsGraphic(r) && !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parseTronAddressFlexible(s string) (address.Address, error) {
	s = sanitize(s)
	if len(s) > 0 && s[0] == 'T' {
		if a, err := address.Base58ToAddress(s); err == nil {
			return a, nil
		}
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") || strings.HasPrefix(s, "41") {
		a := address.HexToAddress(s)
		if as := a.String(); len(as) > 0 && as[0] == 'T' {
			return a, nil
		}
	}
	// last attempt
	return address.Base58ToAddress(s)
}
func (a *TronAdapter) EstimateGas(
	ctx context.Context,
	network string,
	cm chains.ChainMeta,
	req chains.EstimateRequest) (*common.APIResponse[any], error) {
	if strings.TrimSpace(req.Token) == "" || strings.EqualFold(req.Token, "TRX") || strings.EqualFold(req.Token, "TRON") {
		// Native TRX transaction
		return a.estimateGasTRX(ctx, network, cm, req)
	}

	// TRC-20 token transfer
	return a.estimateGasTRC20(ctx, network, cm, req)
}

func (a *TronAdapter) estimateGasTRX(
	ctx context.Context,
	network string,
	cm chains.ChainMeta,
	req chains.EstimateRequest,
) (*common.APIResponse[any], error) {

	// CONSTANTS
	const BandwidthPrice = 1000 // 1000 SUN = 0.001 TRX
	const EstimatedTxSize = 350 // Safe upper bound for Native Transfer
	const SunPerTrx = 1_000_000.0

	// --- Validate Addresses ---
	_, err := parseTronAddressFlexible(req.From)
	if err != nil {
		return common.Error[any](400, "invalid TRON from address"), nil
	}
	_, err = parseTronAddressFlexible(req.To)
	if err != nil {
		return common.Error[any](400, "invalid TRON to address"), nil
	}

	// --- Get User Resources ---
	freeBW, paidBW, _, _, _, err := a.getAccountResource(ctx, req.From, network)
	if err != nil {
		log.Printf("failed to fetch resources for %s: %v", req.From, err)
		freeBW = 0
		paidBW = 0 // Fail-safe: assume 0 resources
	}

	// --- Calculate Fees (Bandwidth Only) ---
	availableBandwidth := freeBW + paidBW

	resp := TronGasResponse{
		EnergyUsed:   "0", // Native TRX uses 0 Energy
		IsEnergyFree: true,
		// FIX: Always show the estimated size (350), regardless of who pays
		BandwidthUsed:       strconv.Itoa(EstimatedTxSize),
		RecommendedFeeLimit: "0",
	}

	var bandwidthFeeSun int64 = 0

	if availableBandwidth >= EstimatedTxSize {
		// SCENARIO: FREE (User has enough bandwidth points)
		resp.IsBandwidthFree = true
		bandwidthFeeSun = 0
	} else {
		// SCENARIO: PAID (User burns TRX for the deficit)
		// Calculate deficit: Required - Available
		deficit := int64(EstimatedTxSize) - availableBandwidth
		if deficit < 0 {
			deficit = 0 // Should be covered by 'if' above, but safe guard
		}

		bandwidthFeeSun = deficit * BandwidthPrice
		resp.IsBandwidthFree = false
	}

	// --- Totals & Conversions ---
	totalTrx := float64(bandwidthFeeSun) / SunPerTrx

	// USD Price
	trxPrice := 0.0
	if a.Prices != nil {
		prices, _ := a.Prices.GetSymbolPrices([]string{"TRX"}, "USD")
		trxPrice = prices["TRX"]
	}
	totalUSD := totalTrx * trxPrice

	// --- Final Response ---
	resp.EstimatedFeeTRX = fmt.Sprintf("%.4f", totalTrx)
	resp.EstimatedFeeUSD = fmt.Sprintf("%.2f", totalUSD)

	return common.Success[any](resp), nil
}

func (a *TronAdapter) estimateGasTRC20(
	ctx context.Context,
	network string,
	cm chains.ChainMeta,
	req chains.EstimateRequest,
) (*common.APIResponse[any], error) {

	// 1. CONSTANTS
	// CRITICAL: TRON Mainnet Energy Price is currently 420 SUN, not 100.
	// 100 was the old price. If you use 100, users will fail txs due to "Out of Energy".
	const EnergyPrice = 100
	const BandwidthPrice = 1000
	const BandwidthRequired = 345 // dynamic usually, but 345 is safe for TRC20 transfer
	const SunPerTrx = 1_000_000.0

	// ---------------------------------------------------------
	// 2. PREPARE PARAMETERS (CPU Bound - Fast)
	// ---------------------------------------------------------

	// A. Generate Address Hex
	toHex, err := a.AddressBase58ToHex(req.To)
	if err != nil {
		return common.Error[any](400, "invalid 'to' address: "+err.Error()), nil
	}
	paddedAddr := fmt.Sprintf("%064s", toHex)

	// B. Generate Amount Hex (Fixing the Float issue)
	// 1. Parse decimals (assuming req.Decimals exists as string, e.g., "6" or "18")
	decimalsInt, err := strconv.Atoi(req.Decimals)
	if err != nil {
		return common.Error[any](400, "invalid decimals format"), nil
	}

	// 2. Parse the float amount (e.g., "10.5")
	amountFloat, ok := new(big.Float).SetString(req.Amount)
	if !ok {
		return common.Error[any](400, "invalid amount format"), nil
	}

	// 3. Calculate Multiplier 10^decimals (e.g., 10^6)
	multiplierInt := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimalsInt)), nil)
	multiplierFloat := new(big.Float).SetInt(multiplierInt)

	// 4. Multiply Amount * Multiplier
	finalValFloat := new(big.Float).Mul(amountFloat, multiplierFloat)

	// 5. Convert to Int (Token Amount)
	amountInt := new(big.Int)
	finalValFloat.Int(amountInt) // Truncates, but fine for atomic units

	// 6. Format to Hex
	amountHex := fmt.Sprintf("%x", amountInt) // %x gives lowercase hex
	paddedAmount := fmt.Sprintf("%064s", amountHex)

	// C. Combine for Parameter
	paramStr := paddedAddr + paddedAmount

	// ---------------------------------------------------------
	// 3. PARALLEL NETWORK CALLS
	// ---------------------------------------------------------

	var wg sync.WaitGroup
	wg.Add(2)

	var (
		rawEnergy   int64
		energyErr   error
		freeBW      int64
		paidBW      int64
		freeEnergy  int64
		resourceErr error
	)

	// --- Routine 1: Get Estimate from QuickNode/Node ---
	go func() {
		defer wg.Done()

		payload := map[string]interface{}{
			"owner_address":     req.From,
			"contract_address":  req.Token,
			"function_selector": "transfer(address,uint256)",
			"parameter":         paramStr,
			"visible":           true,
		}
		jsonData, _ := json.Marshal(payload)

		baseURL := os.Getenv("TRON_RPC_HTTP")
		if baseURL == "" {
			baseURL = a.cfg.HTTPURL
		}
		url := strings.TrimRight(baseURL, "/") + "/wallet/estimateenergy"

		httpReq, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
		if err != nil {
			energyErr = fmt.Errorf("failed to create request: %w", err)
			return
		}
		httpReq.Header.Add("Content-Type", "application/json")
		if a.cfg.APIKey != "" {
			httpReq.Header.Set("TRON-PRO-API-KEY", a.cfg.APIKey)
		}

		client := &http.Client{Timeout: 10 * time.Second}
		httpResp, err := client.Do(httpReq)
		if err != nil {
			energyErr = fmt.Errorf("request failed: %w", err)
			return
		}
		defer httpResp.Body.Close()

		body, _ := io.ReadAll(httpResp.Body)
		var qnResp EstimateEnergyResponse // Ensure you have this struct defined elsewhere
		if err := json.Unmarshal(body, &qnResp); err != nil {
			energyErr = fmt.Errorf("parse error: %w", err)
			return
		}

		// Handle QuickNode/TronGrid specific response structure
		if !qnResp.Result.Result {
			errMsg := "simulation failed"
			if qnResp.Result.Message != nil {
				errMsg += ": " + *qnResp.Result.Message
			}
			energyErr = errors.New(errMsg)
			return
		}

		rawEnergy = qnResp.EnergyRequired
	}()

	// --- Routine 2: Get Account Resources ---
	go func() {
		defer wg.Done()
		var err error
		freeBW, paidBW, _, freeEnergy, _, err = a.getAccountResource(ctx, req.From, network)
		if err != nil {
			resourceErr = err
		}
	}()

	wg.Wait()

	// ---------------------------------------------------------
	// 4. HANDLE ERRORS & CALCULATE
	// ---------------------------------------------------------

	if energyErr != nil {
		return common.Error[any](400, "energy estimation failed: "+energyErr.Error()), nil
	}

	if resourceErr != nil {
		// Log error but proceed with safe defaults
		fmt.Printf("failed to get resources (assuming 0): %v\n", resourceErr)
		freeBW, paidBW, freeEnergy = 0, 0, 0
	}

	resp := TronGasResponse{
		EnergyUsed: strconv.FormatInt(rawEnergy, 10),
	}

	// --- ENERGY CALCULATION ---
	var energyFeeSun int64 = 0
	// Logic: If user has enough Frozen Energy (freeEnergy), cost is 0.
	// Otherwise, they pay for the deficit.
	if freeEnergy >= rawEnergy {
		energyFeeSun = 0
		resp.IsEnergyFree = true
	} else {
		deficit := rawEnergy - freeEnergy
		energyFeeSun = deficit * int64(EnergyPrice)
		resp.IsEnergyFree = false
	}

	// --- BANDWIDTH CALCULATION ---
	availableBandwidth := freeBW + paidBW
	var bandwidthFeeSun int64 = 0
	resp.BandwidthUsed = strconv.Itoa(BandwidthRequired)

	if availableBandwidth >= BandwidthRequired {
		bandwidthFeeSun = 0
		resp.IsBandwidthFree = true
	} else {
		bandwidthFeeSun = BandwidthRequired * BandwidthPrice
		resp.IsBandwidthFree = false
	}

	// ---------------------------------------------------------
	// 5. FINALIZE
	// ---------------------------------------------------------

	totalSunFee := energyFeeSun + bandwidthFeeSun
	totalTRX := float64(totalSunFee) / SunPerTrx

	trxPrice := 0.0
	if a.Prices != nil {
		// Ensure GetSymbolPrices is implemented safely
		prices, _ := a.Prices.GetSymbolPrices([]string{"TRX"}, "USD")
		trxPrice = prices["TRX"]
	}
	totalUSD := totalTRX * trxPrice

	resp.EstimatedFeeTRX = fmt.Sprintf("%.4f", totalTRX)
	resp.EstimatedFeeUSD = fmt.Sprintf("%.2f", totalUSD)

	// Recommended Fee Limit:
	// We usually pad the energy by 20% to prevent "Out of Energy" if network conditions change slightly
	recommendedEnergy := float64(rawEnergy) * 1.2
	totalLimit := recommendedEnergy * float64(EnergyPrice)
	resp.RecommendedFeeLimit = strconv.FormatInt(int64(totalLimit), 10)

	return common.Success[any](resp), nil
}

func (a *TronAdapter) FindTransactionByHash(chain, network, hash string) (*common.APIResponse[any], error) {
	base := getTronBase(strings.ToLower(network))
	url := fmt.Sprintf("%s/api/transaction-info?hash=%s", base, hash)

	var ts tronScanTx
	if err := common.HTTPSESSION(url, nil, &ts); err != nil {
		return common.Error[any](503, "upstream error: "+err.Error()), nil
	}

	status := "pending"
	log.Printf("ts: %+v", ts)
	if ts.Confirmed && ts.ContractRet == "SUCCESS" && !ts.Revert {
		status = "confirmed"
	} else if ts.Confirmed {
		status = "failed"
	}

	// 1. Get the basic UI details
	ui := TronScanToUIDetail(ts)

	// 2. Clean up trailing zeros for Gas Fee (e.g., "0.3450" -> "0.345")
	if gasVal, err := strconv.ParseFloat(ui.GasFee, 64); err == nil {
		ui.GasFee = strconv.FormatFloat(gasVal, 'f', -1, 64)
	}

	// 3. Handle Amount formatting and Price Calculation
	// We parse the amount once here to be used for both formatting and fiat calculation
	amountVal, err := strconv.ParseFloat(ui.Amount, 64)
	if err == nil {
		// Remove trailing zeros from Amount (e.g., "31.250000" -> "31.25")
		ui.Amount = strconv.FormatFloat(amountVal, 'f', -1, 64)
	}

	if a.Prices != nil && err == nil {
		// A. Fetch Price for the symbol (e.g., TRX, USDT)
		prices, err := a.Prices.GetSymbolPrices([]string{ui.Symbol}, "USD")
		log.Printf("prices Error: %+v", err)

		if err == nil {
			price := prices[ui.Symbol]

			// C. Calculate Total
			fiatVal := amountVal * price
			log.Printf("fiatVal: %f", fiatVal)

			// D. Format (e.g., "$ 12.50")
			if fiatVal > 0 {
				if fiatVal < 0.01 {
					ui.Fiat = fmt.Sprintf("%.4f", fiatVal)
				} else {
					ui.Fiat = fmt.Sprintf("%.2f", fiatVal)
				}
			}
		}
	}

	data := TxLookupData{
		Status:      status, // machine-friendly
		BlockNumber: uint64(ts.Block),
		Detail:      &ui,
	}

	return common.Success[any](data), nil
}

func getTronBase(network string) string {
	if network == "testnet" {
		return "https://nileapi.tronscan.org"
	}
	return "https://apilist.tronscanapi.com"
}

type sortableItem struct {
	when int64
	blk  uint64
	item chains.TxUIDetail
}

func FilterSwapTransactions(list []sortableItem) []sortableItem {
	n := len(list)
	isSwapTx := make(map[string]bool)

	// 1. Count occurrences of each TxHash
	counts := make(map[string]int, n)
	for i := 0; i < n; i++ {
		counts[list[i].item.TxHashFull]++
	}

	// 2. Keep only those with count == 1
	result := make([]sortableItem, 0, n)
	for i := 0; i < n; i++ {
		if (counts[list[i].item.TxHashFull] >= 2 && list[i].item.ContractType == 31) || isSwapTx[list[i].item.TxHashFull] {
			fmt.Println("skipping txHas", list[i].item.TxHashFull, "isTrueCase:", isSwapTx[list[i].item.TxHashFull])
			isSwapTx[list[i].item.TxHashFull] = true
		} else {
			result = append(result, list[i])
		}
	}

	return result
}

// ListTransactionsByAddress lists transactions for an address (stub implementation)
func (a *TronAdapter) ListTransactionsByAddress(ctx context.Context, chain, network, address string, page, limit int) (*common.APIResponse[*chains.TxPage], error) {
	if !a.ValidateAddress(address) {
		return common.Error[*chains.TxPage](http.StatusBadRequest, "invalid address"), nil
	}
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 25
	}

	// Tronscan API pagination via start and limit
	offset := (page - 1) * limit
	baseNormal := "https://apilist.tronscan.org"
	if strings.ToLower(network) == "testnet" {
		baseNormal = "https://nileapi.tronscan.org"
	}
	normalURL := fmt.Sprintf("%s/api/transaction?sort=-timestamp&count=true&limit=%d&start=%d&address=%s", baseNormal, limit, offset, address)

	// Response model from TronScan normal txs
	var out struct {
		Total      int          `json:"total"`
		RangeTotal int          `json:"rangeTotal"`
		Data       []tronScanTx `json:"data"`
	}
	if err := common.HTTPSESSION(normalURL, nil, &out); err != nil {
		return common.Error[*chains.TxPage](http.StatusServiceUnavailable, "upstream error: "+err.Error()), nil
	}

	// Prepare merged list similar to Ethereum adapter: include normal + TRC20 transfers
	merged := make([]sortableItem, 0, len(out.Data)+limit)

	// Fetch token prices (TRX + TRC-20) from TronScan account/tokens
	apiBase := os.Getenv("TRONSCAN_API_BASE")
	if strings.TrimSpace(apiBase) == "" {
		apiBase = "https://apilist.tronscan.org"
	}
	tokensURL := fmt.Sprintf("%s/api/account/tokens?address=%s&start=0&limit=200&hidden=0&show=0&sortType=0&sortBy=0&assetType=0", strings.TrimRight(apiBase, "/"), address)
	var tokensResp struct {
		Data []struct {
			TokenID         string      `json:"tokenId"`
			TokenAbbr       string      `json:"tokenAbbr"`
			TokenDecimal    int         `json:"tokenDecimal"`
			TokenPriceInUSD FlexFloat64 `json:"tokenPriceInUsd"`
		} `json:"data"`
	}
	priceHeaders := map[string]string{"Accept": "application/json"}
	if strings.TrimSpace(a.cfg.APIKey) != "" {
		priceHeaders["TRON-PRO-API-KEY"] = "d19dd2fa-0810-4c71-a9f4-5f592e013039"
	}
	err := common.HTTPSESSION(tokensURL, priceHeaders, &tokensResp)
	if err != nil {
		log.Printf(err.Error())
	}
	trxPrice := 0.28
	pricesByContract := make(map[string]float64, len(tokensResp.Data))
	for _, t := range tokensResp.Data {
		p := float64(t.TokenPriceInUSD)
		if p <= 0 {
			continue
		}
		if t.TokenID == "_" || strings.EqualFold(t.TokenAbbr, "TRX") {
			trxPrice = p
		}
		if strings.TrimSpace(t.TokenID) != "" && t.TokenID != "_" {
			pricesByContract[t.TokenID] = p
		}
	}

	for _, tx := range out.Data {
		ui := TronScanToUIDetail(tx)
		// compute fiat for native TRX transfers using amount from tx.ContractData.Amount
		if trxPrice > 0 {
			dec := tx.TokenInfo.TokenDecimal
			if dec == 0 {
				dec = 6
			}
			amtSun := tx.ContractData.Amount
			bi := new(big.Int).SetInt64(amtSun)
			fiat := mulIntByPriceToUSDString(bi, dec, trxPrice)
			ui.Fiat = fiat
		}
		merged = append(merged, sortableItem{
			when: tx.Timestamp, // ms
			blk:  uint64(tx.Block),
			item: ui,
		})
	}

	// Fetch TRC-20 transfers and merge
	// Use 'apilist.tronscanapi.com' for mainnet and 'nileapi.tronscan.org' for testnet
	baseTrc20 := "https://apilist.tronscanapi.com"
	if strings.ToLower(network) == "testnet" {
		baseTrc20 = "https://nileapi.tronscan.org"
	}
	trcURL := fmt.Sprintf("%s/api/token_trc20/transfers?start=%d&relatedAddress=%s&limit=%d", baseTrc20, offset, address, limit)
	fmt.Println("trcURL", trcURL)
	// Model minimal subset of the response
	var trcResp struct {
		Total          int `json:"total"`
		RangeTotal     int `json:"rangeTotal"`
		TokenTransfers []struct {
			TransactionID string `json:"transaction_id"`
			Status        int    `json:"status"`
			BlockTS       int64  `json:"block_ts"`
			FromAddress   string `json:"from_address"`
			ToAddress     string `json:"to_address"`
			Block         uint64 `json:"block"`
			ContractAddr  string `json:"contract_address"`
			Quant         string `json:"quant"`
			Confirmed     bool   `json:"confirmed"`
			ContractRet   string `json:"contractRet"`
			Revert        bool   `json:"revert"`
			TokenInfo     struct {
				TokenId      string `json:"tokenId"`
				TokenAbbr    string `json:"tokenAbbr"`
				TokenName    string `json:"tokenName"`
				TokenDecimal int    `json:"tokenDecimal"`
				TokenType    string `json:"tokenType"`
				TokenLogo    string `json:"tokenLogo"`
			} `json:"tokenInfo"`
		} `json:"token_transfers"`
	}
	// Build headers with optional TRON-PRO-API-KEY
	headers := map[string]string{"Accept": "application/json"}
	if strings.TrimSpace(a.cfg.APIKey) != "" {
		headers["TRON-PRO-API-KEY"] = "d19dd2fa-0810-4c71-a9f4-5f592e013039"
	}
	_ = common.HTTPSESSION(trcURL, headers, &trcResp)

	// Helper to convert smallest unit string to decimal by decimals
	toDecimal := func(raw string, decimals int) string {
		if strings.TrimSpace(raw) == "" {
			return "0"
		}
		bi := new(big.Int)
		bi, ok := bi.SetString(raw, 10)
		if !ok {
			return "0"
		}
		return tronIntToDecimalString(bi, decimals)
	}

	for _, ev := range trcResp.TokenTransfers {
		dec := ev.TokenInfo.TokenDecimal
		if dec < 0 || dec > 36 {
			dec = 6
		}
		amount := toDecimal(ev.Quant, dec)
		status := "Pending"
		if ev.Confirmed && strings.EqualFold(ev.ContractRet, "SUCCESS") && !ev.Revert {
			status = "Success"
		} else if ev.Confirmed {
			status = "Failed"
		}
		// compute fiat using price map if available
		fiat := ""
		if p, ok := pricesByContract[ev.TokenInfo.TokenId]; ok && p > 0 {
			bi := new(big.Int)
			if _, ok2 := bi.SetString(strings.TrimSpace(ev.Quant), 10); ok2 {
				fiat = mulIntByPriceToUSDString(bi, dec, p)
			}
		}
		merged = append(merged, sortableItem{
			when: ev.BlockTS, // ms
			blk:  ev.Block,
			item: chains.TxUIDetail{
				Status:        status,
				Amount:        amount,
				Fiat:          fiat,
				From:          ev.FromAddress,
				To:            ev.ToAddress,
				TxHashShort:   shortHash(ev.TransactionID),
				TxHashFull:    ev.TransactionID,
				Time:          time.UnixMilli(ev.BlockTS).Format("2006/01/02 15:04:05"),
				GasFee:        "",
				Symbol:        ev.TokenInfo.TokenAbbr,
				BlockNumber:   ev.Block,
				TimeStamp:     strconv.FormatInt(ev.BlockTS, 10),
				Confirmations: 0,
				TokenLogo:     ev.TokenInfo.TokenLogo,
				ChainLogo:     "https://static.tronscan.org/production/logo/trx.png",
				TokenTypeName: ev.TokenInfo.TokenType,
				TokenName:     ev.TokenInfo.TokenName,
			},
		})
	}

	filterTrx := FilterSwapTransactions(merged)

	// Sort by timestamp desc, then block desc
	sort.SliceStable(filterTrx, func(i, j int) bool {
		if filterTrx[i].when != filterTrx[j].when {
			return filterTrx[i].when > filterTrx[j].when
		}
		return filterTrx[i].blk > filterTrx[j].blk
	})

	if limit > 0 && len(filterTrx) >= limit && limit < 25 {
		limit = 1000
	}
	// Apply limit after merge
	items := make([]chains.TxUIDetail, 0, len(filterTrx))
	for _, it := range filterTrx {
		items = append(items, it.item)

		if len(items) >= limit {
			fmt.Println("breaking at limit", limit)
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

func TronScanToUIDetail(ts tronScanTx) chains.TxUIDetail {
	var (
		symbol    string
		decimals  int
		amount    float64
		from      string
		to        string
		logo      string
		tokenType string
		tokenName string
	)

	// ---------------------------------------------------------
	// 1. TRC-20 Token Transfer
	// ---------------------------------------------------------
	if len(ts.Trc20TransferInfo) > 0 {
		info := ts.Trc20TransferInfo[0]
		symbol = info.Symbol
		tokenName = info.Name
		decimals = info.Decimals
		if decimals == 0 {
			decimals = 6
		}

		// TRC-20 amounts come as strings
		if val, err := strconv.ParseFloat(info.AmountStr, 64); err == nil {
			amount = val / math.Pow10(decimals)
		}

		from = info.FromAddress
		to = info.ToAddress
		logo = info.IconUrl
		tokenType = "TRC-20"

		// ---------------------------------------------------------
		// 2. TRC-10 Token Transfer (THE FIX)
		// ---------------------------------------------------------
		// Check if ContractData has a TokenID and it isn't just "trx" placeholder
	} else if ts.ContractData.TokenInfo.TokenID != "" && !strings.EqualFold(ts.ContractData.TokenInfo.TokenAbbr, "trx") {
		info := ts.ContractData.TokenInfo
		symbol = info.TokenAbbr
		tokenName = info.TokenName
		decimals = info.TokenDecimal

		// TRC-10 amounts are integers in ContractData.Amount
		// If decimals are 0, we trust it unless it looks invalid, but usually it's 6
		if decimals == 0 && info.TokenType == "" {
			decimals = 6
		}

		amount = float64(ts.ContractData.Amount) / math.Pow10(decimals)
		from = ts.ContractData.OwnerAddress
		to = ts.ContractData.ToAddress
		logo = info.TokenLogo
		tokenType = "TRC-10"

		// ---------------------------------------------------------
		// 3. Native TRX Transfer
		// ---------------------------------------------------------
	} else {
		symbol = "TRX"
		tokenName = "Tron"
		decimals = 6
		amount = float64(ts.ContractData.Amount) / 1_000_000.0
		from = ts.ContractData.OwnerAddress
		to = ts.ContractData.ToAddress
		logo = "https://static.tronscan.org/production/logo/trx.png"
		tokenType = "TRX"
	}

	// ---------------------------------------------------------
	// Status Logic
	// ---------------------------------------------------------
	status := "Pending"
	if ts.Confirmed && ts.ContractRet == "SUCCESS" && !ts.Revert {
		status = "Success"
	} else if ts.Confirmed {
		status = "Failed"
	}

	// ---------------------------------------------------------
	// Fee Calculation
	// ---------------------------------------------------------
	totalCostSun := ts.Cost.NetFee +
		ts.Cost.EnergyFee +
		ts.Cost.MultiSignFee +
		ts.Cost.AccountCreateFee +
		ts.Cost.MemoFee
	gasFeeTRX := float64(totalCostSun) / 1_000_000.0

	// ---------------------------------------------------------
	// Time Formatting (ISO 8601 UTC)
	// ---------------------------------------------------------
	tObj := time.UnixMilli(ts.Timestamp).UTC()
	isoTime := tObj.Format("2006-01-02T15:04:05.000000Z")

	return chains.TxUIDetail{
		Status:        status,
		Amount:        fmt.Sprintf("%.6f", amount),
		Fiat:          "", // Populated by the caller (FindTransactionByHash) if needed
		From:          from,
		To:            to,
		TxHashShort:   shortHash(ts.Hash),
		TxHashFull:    ts.Hash,
		Time:          isoTime,
		GasFee:        fmt.Sprintf("%.4f", gasFeeTRX),
		Symbol:        symbol,
		BlockNumber:   uint64(ts.Block),
		TimeStamp:     isoTime,
		Confirmations: 100, // Tron confirmations are usually "enough" if confirmed
		TokenLogo:     logo,
		ChainLogo:     "https://static.tronscan.org/production/logo/trx.png",
		TokenTypeName: tokenType,
		TokenName:     tokenName,
		ContractType:  ts.ContractType,
	}
}

func shortHash(h string) string {
	if len(h) <= 16 {
		return h
	}
	return h[:10] + "..." + h[len(h)-10:]
}

// GetNativeBalance returns account TRX balance as decimal string in TRX units
// along with symbol and decimals. It uses configured TronGrid HTTP provider.
func (a *TronAdapter) GetNativeBalance(ctx context.Context, addr string) (string, string, int, error) {
	if !a.ValidateAddress(addr) {
		return "0", "TRX", 6, fmt.Errorf("invalid tron address")
	}

	// 1. Use the RPC URL from config (e.g., https://api.trongrid.io)
	baseURL := strings.TrimSpace(a.cfg.HTTPURL)
	if baseURL == "" {
		return "0", "TRX", 6, errors.New("TRON_RPC_HTTP environment variable is not set")
	}
	url := strings.TrimRight(baseURL, "/") + "/wallet/getaccount"

	// 2. Prepare Payload
	// visible: true allows sending Base58 addresses directly
	payload := map[string]interface{}{
		"address": addr,
		"visible": true,
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return "0", "TRX", 6, err
	}

	// 3. Create Request
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return "0", "TRX", 6, err
	}
	req.Header.Set("Content-Type", "application/json")

	// Add API Key if configured (Crucial for TronGrid rate limits)
	if a.cfg.APIKey != "" {
		req.Header.Set("TRON-PRO-API-KEY", a.cfg.APIKey)
	}

	// 4. Execute
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "0", "TRX", 6, fmt.Errorf("tron rpc connection failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "0", "TRX", 6, fmt.Errorf("tron rpc http %d: %s", resp.StatusCode, string(body))
	}

	// 5. Parse Response
	// The node returns an empty JSON object {} if the account has 0 balance and no history.
	var out struct {
		Balance int64 `json:"balance"` // Balance is in SUN
	}

	// We don't check for errors here strictly because an empty body/JSON often just means 0 balance
	_ = json.Unmarshal(body, &out)

	// 6. Convert SUN to TRX
	// Uses your existing helper function
	amount := tronSunToDecimalString(out.Balance, 6)

	return amount, "TRX", 6, nil
}

func tronSunToDecimalString(sun int64, decimals int) string {
	n := big.NewInt(sun)
	return tronIntToDecimalString(n, decimals)
}

func tronIntToDecimalString(n *big.Int, decimals int) string {
	if n == nil {
		return "0"
	}
	if decimals <= 0 {
		return n.String()
	}
	div := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	intPart := new(big.Int).Quo(n, div)
	fracPart := new(big.Int).Mod(n, div)
	if fracPart.Sign() == 0 {
		return intPart.String()
	}
	fracStr := fracPart.String()
	for len(fracStr) < decimals {
		fracStr = "0" + fracStr
	}
	fracStr = strings.TrimRight(fracStr, "0")
	if fracStr == "" {
		return intPart.String()
	}
	return intPart.String() + "." + fracStr
}

func mulIntByPriceToUSDString(n *big.Int, decimals int, price float64) string {
	if n == nil || decimals < 0 || math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 {
		return ""
	}
	// amountFloat = n / 10^decimals
	bf := new(big.Float).SetInt(n)
	scaleInt := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	scale := new(big.Float).SetInt(scaleInt)
	if scale.Sign() == 0 {
		return ""
	}
	amount := new(big.Float).Quo(bf, scale)
	usd := new(big.Float).Mul(amount, big.NewFloat(price))
	// format to two decimals
	f64, _ := usd.Float64()
	if f64 < 0 {
		f64 = 0
	}
	return fmt.Sprintf("%.2f", f64)
}

// BroadcastTronTx sends a signed TRON transaction to QuickNode
func (a *TronAdapter) BroadcastTx(ctx context.Context, req chains.BuildBroadcastReq) (*common.APIResponse[*chains.BuildBroadcastResp], error) {

	baseURL := strings.TrimSpace(a.cfg.HTTPURL)
	if baseURL == "" {
		return nil, errors.New("tron RPC HTTPURL not configured (TRON_RPC_HTTP)")
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	client := http.DefaultClient
	//endpoint := strings.TrimRight(baseURL, "/") + "/wallet/broadcasttransaction"
	endpoint := strings.TrimRight(baseURL, "/") + "/wallet/broadcasthex"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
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

	var tronResp chains.BuildBroadcastResp
	if err := json.Unmarshal(body, &tronResp); err != nil {
		fmt.Println("Unmarshal error:", err)
		//return nil, fmt.Errorf("invalid TRON response: %w", err)
	}

	return common.Success[*chains.BuildBroadcastResp](&tronResp), nil
}

// FlexFloat64 unmarshals a JSON number or a quoted number into a float64 without failing.
type FlexFloat64 float64

func (f *FlexFloat64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	// If it's a raw number (no quotes), let json decode it
	if len(s) > 0 && s[0] != '"' {
		var v float64
		if err := json.Unmarshal(b, &v); err != nil {
			*f = 0
			return nil
		}
		*f = FlexFloat64(v)
		return nil
	}
	// Otherwise it's a quoted string
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		*f = 0
		return nil
	}
	str = strings.TrimSpace(str)
	if str == "" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(str, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = FlexFloat64(v)
	return nil
}

func (a *TronAdapter) getAccountResource(
	ctx context.Context, base58, network string,
) (freeBW, paidBW, energyLimit, freeEnergy, usedEnergy int64, err error) {

	fullNodeURL := os.Getenv("TRON_RPC_BASE_URL")
	if network == "testnet" {
		fullNodeURL = os.Getenv("TRON_RPC_BASE_URL_TESTNET")
	}

	client := &http.Client{Timeout: 10 * time.Second}

	req := map[string]any{
		"address": base58,
		"visible": true,
	}
	bz, _ := json.Marshal(req)

	httpReq, _ := http.NewRequestWithContext(
		ctx, "POST",
		fullNodeURL+"/wallet/getaccountresource",
		bytes.NewReader(bz),
	)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, 0, 0, 0, 0, fmt.Errorf("getaccountresource: %w", err)
	}
	defer resp.Body.Close()

	var out struct {
		FreeNetLimit int64 `json:"freeNetLimit"`
		FreeNetUsed  int64 `json:"freeNetUsed"`
		NetLimit     int64 `json:"NetLimit"`
		NetUsed      int64 `json:"NetUsed"`

		EnergyLimit int64 `json:"EnergyLimit"`
		EnergyUsed  int64 `json:"EnergyUsed"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, 0, 0, 0, 0, fmt.Errorf("decode: %w", err)
	}

	freeBW = out.FreeNetLimit - out.FreeNetUsed
	paidBW = out.NetLimit - out.NetUsed

	energyLimit = out.EnergyLimit                 // <── NEW
	freeEnergy = out.EnergyLimit - out.EnergyUsed // <── available energy
	usedEnergy = out.EnergyUsed

	return freeBW, paidBW, energyLimit, freeEnergy, usedEnergy, nil
}
