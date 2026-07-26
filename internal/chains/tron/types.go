package chains

import (
	"encoding/json"
	"explorer-backend/internal/chains"
)

// Tron response models used by the adapter. Kept separate from main implementation for clarity.

type tronNowBlock struct {
	BlockID     string          `json:"blockID"`
	BlockHeader tronBlockHeader `json:"block_header"`
}

type tronBlockByNum struct {
	BlockID     string          `json:"blockID"`
	BlockHeader tronBlockHeader `json:"block_header"`
}

type tronBlockHeader struct {
	RawData tronRawData `json:"raw_data"`
}

type tronRawData struct {
	Number     uint64 `json:"number"`
	ParentHash string `json:"parentHash,omitempty"`
	ParentID   string `json:"parentID,omitempty"`
	ParentID2  string `json:"parent_id,omitempty"`
	// Tron timestamps are in milliseconds
	Timestamp int64 `json:"timestamp"`
}

type EstimateResponse struct {
	Symbol       string
	Decimals     int
	DefaultIndex int
	Meta         any // engine-specific, pass to Send()
}

type tronMeta struct {
	GRPC       string
	FromBase58 string
	ToBase58   string
	AmountSun  int64
	BandwidthB int64
	FreeBW     int64
	PaidBW     int64
	Note       string
}

type TronScanTx struct {
	Hash        string `json:"hash"`
	Block       int64  `json:"block"`
	Timestamp   int64  `json:"timestamp"`
	Confirmed   bool   `json:"confirmed"`
	ContractRet string `json:"contractRet"` // "SUCCESS"
	Revert      bool   `json:"revert"`

	TokenInfo struct {
		TokenAbbr    string `json:"tokenAbbr"`
		TokenDecimal int    `json:"tokenDecimal"`
		TokenLogo    string `json:"tokenLogo"`
		TokenType    string `json:"tokenType"`
	} `json:"tokenInfo"`
	// Native TRX Data
	ContractData struct {
		Amount       int64  `json:"amount"` // Only present for native TRX transfers
		OwnerAddress string `json:"owner_address"`
		ToAddress    string `json:"to_address"`
	} `json:"contractData"`

	// TRC-20 Data (This is what you were missing)
	Trc20TransferInfo []struct {
		IconUrl         string `json:"icon_url"`
		Symbol          string `json:"symbol"`
		Decimals        int    `json:"decimals"`
		Name            string `json:"name"`
		ToAddress       string `json:"to_address"`
		FromAddress     string `json:"from_address"`
		AmountStr       string `json:"amount_str"` // Note: It comes as a string
		ContractAddress string `json:"contract_address"`
	} `json:"trc20TransferInfo"`

	// Cost info
	Cost struct {
		NetFee           int64 `json:"net_fee"`            // Bandwidth Burn
		EnergyFee        int64 `json:"energy_fee"`         // Energy Burn
		MultiSignFee     int64 `json:"multi_sign_fee"`     // Multisig Fee
		AccountCreateFee int64 `json:"account_create_fee"` // Activation Fee
		MemoFee          int64 `json:"memoFee"`            // Fee for adding a text note
	} `json:"cost"`
}

type TxLookupData struct {
	Status      string             `json:"status"`      // pending|confirmed|failed
	BlockNumber uint64             `json:"blockNumber"` // 0 if unknown
	Detail      *chains.TxUIDetail `json:"detail,omitempty"`
}

type TronBuildTxRequest struct {
	OwnerAddress string `json:"owner_address"`
	ToAddress    string `json:"to_address"`
	Amount       int64  `json:"amount"` // Amount in SUN
	Visible      bool   `json:"visible"`
}

// tronBuildTxResponse defines the successful response from TronGrid
type TronBuildTxResponse struct {
	TxID       string          `json:"txID"`
	RawData    json.RawMessage `json:"raw_data"` // Can be complex, we only need hex
	RawDataHex string          `json:"raw_data_hex"`
	Visible    bool            `json:"visible"`
	// Error field for TronGrid API errors
	Error string `json:"Error,omitempty"`
}
type TronTriggerSmartContractRequest struct {
	OwnerAddress     string `json:"owner_address"`
	ContractAddress  string `json:"contract_address"`
	FunctionSelector string `json:"function_selector"`
	Parameter        string `json:"parameter"`
	FeeLimit         int64  `json:"fee_limit"`
	CallValue        int64  `json:"call_value"`
	Visible          bool   `json:"visible"`
}

// TronTriggerSmartContractResponse is the nested response for TRC-20 transfers
type TronTriggerSmartContractResponse struct {
	Result struct {
		Result bool `json:"result"`
	} `json:"result"`
	Transaction struct {
		TxID       string `json:"txID"`
		RawDataHex string `json:"raw_data_hex"`
	} `json:"transaction"`
	Error string `json:"Error,omitempty"`
}

type TronGasResponse struct {
	// Standard Fields
	EstimatedFeeTRX string `json:"estimated_fee_trx"` // "0.3345"
	EstimatedFeeUSD string `json:"estimated_fee_usd"` // "2.24"

	// UI Specific: Resources Line
	EnergyUsed    string `json:"energy_used"`    // e.g., 64285
	BandwidthUsed string `json:"bandwidth_used"` // e.g., 345 (or 0 if fully free)

	// Internal Logic
	IsBandwidthFree     bool   `json:"is_bandwidth_free"` // true if covered by daily limit
	IsEnergyFree        bool   `json:"is_energy_free"`    // true if covered by staked energy
	RecommendedFeeLimit string `json:"recommended_fee_limit"`
}

type FeeOption struct {
	Speed  string `json:"speed"`
	Gwei   string `json:"gwei"`
	EthFee string `json:"eth_fee"`
	UsdFee string `json:"usd_fee"`
	ETA    string `json:"eta"`
}
type EstimateEnergyResult struct {
	Result  bool    `json:"result"`
	Code    *string `json:"code,omitempty"`
	Message *string `json:"message,omitempty"`
}

type EstimateEnergyResponse struct {
	Result         EstimateEnergyResult `json:"result"`
	EnergyRequired int64                `json:"energy_required"`
}
type tronScanTx struct {
	Hash         string `json:"hash"`
	Block        int64  `json:"block"`
	Timestamp    int64  `json:"timestamp"`
	Confirmed    bool   `json:"confirmed"`
	ContractRet  string `json:"contractRet"` // "SUCCESS"
	Revert       bool   `json:"revert"`
	ContractType int    `json:"contractType"`

	// This top-level TokenInfo sometimes appears, but TRC-10 specific data is usually inside ContractData
	TokenInfo struct {
		TokenAbbr    string `json:"tokenAbbr"`
		TokenDecimal int    `json:"tokenDecimal"`
		TokenLogo    string `json:"tokenLogo"`
		TokenType    string `json:"tokenType"`
	} `json:"tokenInfo"`

	// Native TRX & TRC-10 Data
	ContractData struct {
		Amount       int64  `json:"amount"`
		OwnerAddress string `json:"owner_address"`
		ToAddress    string `json:"to_address"`
		AssetName    string `json:"asset_name"` // Present for TRC-10

		// ✅ ADDED: Nested TokenInfo for TRC-10 assets
		TokenInfo struct {
			TokenID      string `json:"tokenId"`
			TokenAbbr    string `json:"tokenAbbr"`
			TokenName    string `json:"tokenName"`
			TokenDecimal int    `json:"tokenDecimal"`
			TokenType    string `json:"tokenType"`
			TokenLogo    string `json:"tokenLogo"`
		} `json:"tokenInfo"`
	} `json:"contractData"`

	// TRC-20 Data
	Trc20TransferInfo []struct {
		IconUrl         string `json:"icon_url"`
		Symbol          string `json:"symbol"`
		Decimals        int    `json:"decimals"`
		Name            string `json:"name"`
		ToAddress       string `json:"to_address"`
		FromAddress     string `json:"from_address"`
		AmountStr       string `json:"amount_str"`
		ContractAddress string `json:"contract_address"`
	} `json:"trc20TransferInfo"`

	// Cost info
	Cost struct {
		NetFee           int64 `json:"net_fee"`            // Bandwidth Burn
		EnergyFee        int64 `json:"energy_fee"`         // Energy Burn
		MultiSignFee     int64 `json:"multi_sign_fee"`     // Multisig Fee
		AccountCreateFee int64 `json:"account_create_fee"` // Activation Fee
		MemoFee          int64 `json:"memoFee"`            // Fee for adding a text note
	} `json:"cost"`
}
