package chains

import (
	"encoding/json"
	"math/big"

	ethcommon "github.com/ethereum/go-ethereum/common"
)

// Block is a minimal, normalized block header representation used across chains.
// Keep it small and chain-agnostic so handlers and services can work uniformly.
// Numbers are strings to avoid precision issues and to unify hex/dec formats.
//
// Example number formats accepted by adapters: "latest" or base-10 integer string.
// Returned Number should always be base-10 string in this skeleton.
//
// TxCount is optional and may be 0 in stub implementations.

type Block struct {
	ChainID    string `json:"chainId"`
	Number     string `json:"number"`
	Hash       string `json:"hash"`
	ParentHash string `json:"parentHash"`
	Timestamp  int64  `json:"timestamp"`
	TxCount    int    `json:"txCount"`
}

type UnsignedTxData struct {
	TxData        string `json:"raw_data_hex,omitempty"` // Used to return RLP; now holds EIP-155 preimage RLP hex for ETH
	TxHash        string `json:"txid,omitempty"`         // Hash to sign; now equals txHashToSign for ETH
	RawData       string `json:"raw_data,omitempty"`
	ChainID       uint64 `json:"chainId,omitempty"`
	Nonce         string `json:"nonce,omitempty"`
	GasPrice      string `json:"gasPrice,omitempty"`
	GasLimit      string `json:"gasLimit,omitempty"`
	To            string `json:"to,omitempty"`
	Value         string `json:"value,omitempty"`
	Data          string `json:"data,omitempty"`
	TxPreimageHex string `json:"txPreimageHex,omitempty"`
	TxHashToSign  string `json:"txHashToSign,omitempty"`
	TxFieldsJson  any    `json:"txFieldsJson,omitempty"`
}
type BuildTxParams struct {
	From            string `json:"from"`
	To              string `json:"to"`
	Amount          string `json:"amount"`   // Amount in smallest denomination (e.g., Wei)
	GasPrice        string `json:"gasPrice"` // Gas price in smallest denomination (e.g., Wei)
	GasLimit        string `json:"gasLimit"`
	Data            string `json:"data"` // Optional hex-encoded data
	ContractAddress string `json:"contract_address,omitempty"`
	Visible         bool   `json:"visible,omitempty"`
	Decimals        string `json:"decimals,omitempty"`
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
	Decimals   string   // 18 or 6 (TRX shows in TRX)
}

type EstimateResponse struct {
	Symbol       string
	Decimals     string
	DefaultIndex int
	Meta         any // engine-specific, pass to Send()
}
type EstimateRequest struct {
	ChainID  string // e.g. "1" or "195" or "tron"
	From     string // hex for EVM, base58 for TRON
	To       string
	Amount   string    // in native units (e.g., "0.728" ETH or TRX)
	Token    string    // optional: ERC-20/TRC-20 contract (empty => native)
	Preset   FeePreset // Low/Medium/High (default Medium)
	FeeCap   int64     // TRON only: feeLimitSun for TRC-20 (e.g., 10_000_000)
	Decimals string
}

type FeePreset string

const (
	FeeLow    FeePreset = "Low"
	FeeMedium FeePreset = "Medium"
	FeeHigh   FeePreset = "High"
)

type EvmMeta struct {
	GasLimit    uint64
	BaseFee     *big.Int
	PriorityTip *big.Int
	MaxFeeLow   *big.Int
	MaxFeeMed   *big.Int
	MaxFeeHigh  *big.Int
	ValueWei    *big.Int
	To          ethcommon.Address
	ChainIDEVM  *big.Int
}

type TxUIDetail struct {
	Status        string `json:"status"`
	Amount        string `json:"amount"`
	Fiat          string `json:"fiat"`
	From          string `json:"from"`
	To            string `json:"to"`
	TxHashShort   string `json:"txHashShort"`
	TxHashFull    string `json:"txHashFull"`
	Time          string `json:"time"`
	GasFee        string `json:"gasFee"`
	Symbol        string `json:"symbol"`
	BlockNumber   uint64 `json:"blockNumber"`
	TimeStamp     string `json:"timeStamp"`
	Confirmations uint64 `json:"confirmations"`
	TokenLogo     string `json:"tokenLogo"`
	ChainLogo     string `json:"chainLogo"`
	TokenTypeName string `json:"tokenTypeName"`
	Direction     string `json:"direction"`
	TokenName     string `json:"tokenName"`
	Decimals      string `json:"decimals"`
	ContractType  int    `json:"contractType"`
}

type TxPage struct {
	Address string       `json:"address"`
	Chain   string       `json:"chain"`
	Network string       `json:"network"`
	Page    int          `json:"page"`
	Limit   int          `json:"limit"`
	Total   int          `json:"total"`
	Items   []TxUIDetail `json:"items"`
}

// TokenBalance represents a fungible token balance returned by a ChainAdapter.
// It intentionally mirrors the fields needed by higher-level services without pricing.
type TokenBalance struct {
	Address      string `json:"address"`
	Chain        string `json:"chain"`
	ChainID      string `json:"chainId"`
	Token        string `json:"token"`
	TokenAddress string `json:"tokenAddress,omitempty"`
	Balance      string `json:"balance"`
	// Optional metadata used by some adapters (e.g., TronScan tokens/v2)
	PriceUSD      float64 `json:"priceUSD,omitempty"`
	AmountUSD     float64 `json:"amountUSD,omitempty"`
	Name          string  `json:"name,omitempty"`
	Logo          string  `json:"logo,omitempty"`
	IsNative      bool    `json:"isNative,omitempty"`
	TokenDecimals string  `json:"tokenDecimals,omitempty"`
}

type BuildBroadcastReq struct {
	TxID           string `json:"txID,omitempty"`
	Visible        *bool  `json:"visible,omitempty"`
	TransactionHex string `json:"transaction"`
	SignedRawTx    string `json:"signed_raw_tx,omitempty"` /* for eth */
}

type BuildBroadcastResp struct {
	TxHash      string           `json:"tx_hash,omitempty"`
	Code        string           `json:"code,omitempty"`
	Message     string           `json:"message,omitempty"`
	JsonRPC     string           `json:"jsonrpc,omitempty"`
	Id          string           `json:"txid,omitempty"`
	Result      bool             `json:"result"`
	Transaction *json.RawMessage `json:"transaction,omitempty"`
	Error       *json.RawMessage `json:"error,omitempty"`
}
