package dto

import (
	"explorer-backend/internal/utils"
	"time"
)

type CreateWalletRequest struct {
	WalletID        string   `json:"walletID"`
	Address         []string `json:"address"`
	Label           string   `json:"label"`
	ChainID         []string `json:"chainId"`
	Index           []*int   `json:"index,omitempty"`
	DerivationPath  []string `json:"derivation_path,omitempty"`
	AddressHex      string   `json:"address_hex,omitempty"`
	AddressChecksum string   `json:"address_checksum,omitempty"`
}

type CreateWalletAddressRequest struct {
	WalletID       string  `json:"wallet_id"`
	ChainID        string  `json:"chain_id"`
	Address        string  `json:"address"`
	Index          int     `json:"index"`
	DerivationPath *string `json:"derivation_path,omitempty"`
	AddressHex     *string `json:"address_hex,omitempty"`
	Label          string  `json:"label"`
}
type WalletResponse struct {
	WalletID          string             `json:"wallet_id"`
	Label             string             `json:"label"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
	TotalAssetsUSD    string             `json:"total_assets_usd"`
	SubAccounts       []*SubAccountGroup `json:"sub_accounts"`
	TotalAssetsUSDRaw float64            `json:"-"`
	LatestIndex       int                `json:"latest_index"`
}

type WalletAddressResponse struct {
	ID             int64     `json:"id"`
	WalletID       string    `json:"wallet_id"`
	ChainID        string    `json:"chain_id"`
	IndexN         int       `json:"index_n"`
	Address        string    `json:"address"`
	DerivationPath *string   `json:"derivation_path,omitempty"`
	AddressHex     *string   `json:"address_hex,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	Balance        float64   `json:"balance"`
	Label          string    `json:"label"`
	Active         bool      `json:"active"`
}
type SubAccountGroup struct {
	IndexN       int                     `json:"index_n"`
	Label        string                  `json:"label"`
	Accounts     []WalletAddressResponse `json:"accounts"`
	TotalBalance float64                 `json:"total_balance"`
}
type TrxBroadcastReq struct {
	ChainID        string `json:"chain_id"`
	TxID           string `json:"tx_id,omitempty"`
	Visible        *bool  `json:"visible,omitempty"`
	TransactionHex string `json:"transaction"`
	SignedRawTx    string `json:"signed_raw_tx,omitempty"` /* for eth */
}

type SubAccountUpdate struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

type SubAccountID struct {
	ID       int    `json:"id"`
	WalletID string `json:"wallet_id"`
}

type VerifyCustomTokenRequest struct {
	Chain           string `json:"chain" form:"chain" bind:"required"`
	ContractAddress string `json:"contract_address" form:"contract_address" bind:"required"`
}

type VerifyCustomTokenResponse struct {
	Code            utils.ErrorCode `json:"code"`
	Msg             string          `json:"msg"`
	Name            string          `json:"name,omitempty"`
	Symbol          string          `json:"symbol,omitempty"`
	Decimals        int32           `json:"decimals,omitempty"`
	TokenAddress    string          `json:"token_address,omitempty"`
	Chain           string          `json:"chain,omitempty"`
	LogoSrc         string          `json:"logo_src,omitempty"`
	ContractAddress string          `json:"contract_address,omitempty"`
}

type SubmitCustomTokenRequest struct {
	Network         string `json:"network" form:"network" bind:"required"`
	Chain           string `json:"chain" form:"chain" bind:"required"`
	ContractAddress string `json:"contract_address" form:"contract_address" bind:"required"`
	Name            string `json:"name" form:"name" bind:"required"`
	Symbol          string `json:"symbol" form:"symbol" bind:"required"`
	Decimals        int32  `json:"decimals" form:"decimals" bind:"required"`
}

type SubmitCustomTokenResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}
