package transaction

import "explorer-backend/internal/chains"

type (
	EstimateRequest   = chains.EstimateRequest
	EstimateResponse  = chains.EstimateResponse
	ChainMeta         = chains.ChainMeta
	FeePreset         = chains.FeePreset
	BuildTxParams     = chains.BuildTxParams
	UnsignedTxData    = chains.UnsignedTxData
	BuildBroadcastReq = chains.BuildBroadcastReq
)

// TxListResponse represents a list of transactions for a specific address on a chain and a sorted list of transactions (only if requested)
type TxListResponse struct {
	TxList     []TxHistoryItem       `json:"txList"`
	SortedList []SortedTxHistoryItem `json:"sortedList"`
}

// TxHistoryItem represents enriched transaction history for a specific address on a chain
// Returned as an array when listing wallet transactions
type TxHistoryItem struct {
	Chain       string              `json:"chain"`
	ChainName   string              `json:"chainName"`
	ChainLogo   string              `json:"chainLogo"`
	TokenSymbol string              `json:"tokenSymbol"`
	TokenName   string              `json:"tokenName"`
	TokenLogo   string              `json:"tokenLogo"`
	Address     string              `json:"address"`
	Network     string              `json:"network"`
	Page        int                 `json:"page"`
	Limit       int                 `json:"limit"`
	Total       int                 `json:"total"`
	Items       []chains.TxUIDetail `json:"items"`
}
type SortedTxHistoryItem struct {
	Chain         string `json:"chain"`
	ChanID        string `json:"chainID"`
	ChainName     string `json:"chainName"`
	ChainLogo     string `json:"chainLogo"`
	TokenSymbol   string `json:"tokenSymbol"`
	TokenName     string `json:"tokenName"`
	TokenLogo     string `json:"tokenLogo"`
	Address       string `json:"address"`
	Network       string `json:"network"`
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
	TimeStampInt  int64  `json:"timeStampInt"`
	Confirmations uint64 `json:"confirmations"`
	TokenTypeName string `json:"tokenTypeName"`
	Direction     string `json:"direction"`
}

const (
	FeeLow    = chains.FeeLow
	FeeMedium = chains.FeeMedium
	FeeHigh   = chains.FeeHigh
)
