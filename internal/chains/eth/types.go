package chains

import (
	"encoding/json"
	"explorer-backend/internal/service/tokens"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"

	ethcommon "github.com/ethereum/go-ethereum/common"
)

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

// RPCConfig holds Ethereum RPC endpoints and credentials.
type RPCConfig struct {
	HTTPURL string
	GRPCURL string
	APIKey  string
}

// ScanConfig holds Etherscan-like API configuration.
type ScanConfig struct {
	BaseURL string
	APIKey  string
}

type EthAdapter struct {
	cfg        RPCConfig
	scan       ScanConfig
	httpClient *http.Client
	mu         sync.Mutex // To prevent race conditions
	lastNonce  uint64
	priceSvc   *tokens.Service
}

// ethRPCResponse represents a minimal JSON-RPC response for eth_getBlockByNumber.
type ethRPCResponse struct {
	JSONRPC string       `json:"jsonrpc"`
	ID      any          `json:"id"`
	Result  *ethBlock    `json:"result"`
	Error   *ethRPCError `json:"error"`
}

// ethRPCError is a standard JSON-RPC error payload.
type ethRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ethBlock is a trimmed Ethereum block view used by this package.
type ethBlock struct {
	Number       string            `json:"number"`
	Hash         string            `json:"hash"`
	ParentHash   string            `json:"parentHash"`
	Timestamp    string            `json:"timestamp"`
	Transactions []json.RawMessage `json:"transactions"`
}

type ChainKind int

const (
	KindEVM ChainKind = iota + 1
	KindTRON
)

type ChainMeta struct {
	Kind       ChainKind
	ChainIDEVM *big.Int // for ETH-family
	TronGRPC   string   // for TRON
	TronAPIKey string   // optional
	Symbol     string   // "ETH" or "TRX"
	Decimals   int      // 18 or 6 (TRX shows in TRX)
}

type EstimateResponse struct {
	Symbol       string
	Decimals     int
	DefaultIndex int
	Meta         any // engine-specific, pass to Send()
}

type EstimateRequest struct {
	ChainID string // e.g. "1" or "195" or "tron"
	From    string // hex for EVM, base58 for TRON
	To      string
	Amount  string    // in native units (e.g., "0.728" ETH or TRX)
	Token   string    // optional: ERC-20/TRC-20 contract (empty => native)
	Preset  FeePreset // Low/Medium/High (default Medium)
	FeeCap  int64     // TRON only: feeLimitSun for TRC-20 (e.g., 10_000_000)
}

type FeePreset string

const (
	FeeLow    FeePreset = "Low"
	FeeMedium FeePreset = "Medium"
	FeeHigh   FeePreset = "High"
)

type evmMeta struct {
	GasLimit    uint64
	BaseFee     *big.Int
	PriorityTip *big.Int
	MaxFeeLow   *big.Int
	MaxFeeMed   *big.Int
	MaxFeeHigh  *big.Int
	ValueWei    *big.Int
	To          ethcommon.Address
	ChainIDEVM  *big.Int
	Data        []byte
}
type TxLookupData struct {
	Status      string      `json:"status"`      // pending|confirmed|failed
	BlockNumber uint64      `json:"blockNumber"` // 0 if unknown
	Detail      *TxUIDetail `json:"detail,omitempty"`
}

type TxUIDetail struct {
	Status        string `json:"status"`
	Amount        string `json:"amount"`
	Fiat          string `json:"fiat"`
	From          string `json:"from"`
	To            string `json:"to"`
	TxHashShort   string `json:"txHashShort"` // or "tx_hash_short" if you prefer snake_case
	TxHashFull    string `json:"txHashFull"`  // or "tx_hash_full"
	Time          string `json:"time"`
	GasFee        string `json:"gasFee"`
	Symbol        string `json:"symbol"`
	BlockNumber   uint64 `json:"blockNumber"`
	Confirmations uint64 `json:"confirmations"`
	Timestamp     string `json:"timeStamp"`
}

type AddressTokenBalance struct {
	Token        TokenData `json:"tokenData"`
	TokenAddress string    `json:"tokenAddress"`
	Balance      string    `json:"balance"`
}
type TokenData struct {
	//TokenAddress string `json:"tokenAddress,omitempty"`
	Name     string `json:"name,omitempty"`
	Symbol   string `json:"symbol,omitempty"`
	Decimals int    `json:"decimals,omitempty"`
	Logo     string `json:"logo,omitempty"`
	PriceUSD string `json:"price_usd,omitempty"`
}
type TokenBalance struct {
	Token Token  `json:"token"`
	Value string `json:"value"`
}

type Token struct {
	AddressHash          string      `json:"address_hash"`
	CirculatingMarketCap string      `json:"circulating_market_cap"`
	Decimals             string      `json:"decimals"`
	ExchangeRate         FlexFloat64 `json:"exchange_rate"`
	HoldersCount         string      `json:"holders_count"`
	IconURL              string      `json:"icon_url"`
	Name                 string      `json:"name"`
	Symbol               string      `json:"symbol"`
	TotalSupply          string      `json:"total_supply"`
	Type                 string      `json:"type"`
	Volume24H            string      `json:"volume_24h"`
}
type GasUIResponse struct {
	Symbol          string      `json:"symbol"`
	Decimals        string      `json:"decimals"`
	DefaultIndex    int         `json:"default_index"`
	MaskedFrom      string      `json:"from_masked"`
	MaskedTo        string      `json:"to_masked"`
	EstimatedGasEth string      `json:"estimated_gas_eth"`
	EstimatedGasUsd string      `json:"estimated_gas_usd"`
	FeeOptions      []FeeOption `json:"fee_options"`
	Raw             any         `json:"raw"`
}

type RustSDKTxFields struct {
	Nonce    string `json:"nonce"`
	GasPrice string `json:"gasPrice"` // Rust expects camelCase
	GasLimit string `json:"gasLimit"` // Rust expects camelCase
	To       string `json:"to"`
	Value    string `json:"value"`
	Data     string `json:"data"`
	ChainID  uint64 `json:"chainId"` // Rust expects camelCase
}
type bsV2TxResponse struct {
	Hash          string `json:"hash"`
	BlockNumber   uint64 `json:"block_number"`
	Status        string `json:"status"`
	Timestamp     string `json:"timestamp"`
	Value         string `json:"value"`
	Confirmations uint64 `json:"confirmations"`
	// Root exchange rate (for ETH)
	ExchangeRate string `json:"exchange_rate"`

	Fee struct {
		Value string `json:"value"`
	} `json:"fee"`

	From struct {
		Hash string `json:"hash"`
	} `json:"from"`
	To struct {
		Hash string `json:"hash"`
	} `json:"to"`

	TokenTransfers []struct {
		Type  string `json:"type"`
		Total struct {
			Value    string `json:"value"`
			Decimals string `json:"decimals"`
		} `json:"total"`
		Token struct {
			Symbol   string `json:"symbol"`
			Decimals string `json:"decimals"`
			// Token exchange rate
			ExchangeRate string `json:"exchange_rate"`
		} `json:"token"`
		From struct {
			Hash string `json:"hash"`
		} `json:"from"`
		To struct {
			Hash string `json:"hash"`
		} `json:"to"`
	} `json:"token_transfers"`
}

type RawWrapper struct {
	Symbol       string   `json:"Symbol"`
	Decimals     string   `json:"Decimals"`
	DefaultIndex int      `json:"DefaultIndex"`
	Meta         *evmMeta `json:"Meta"`
}
