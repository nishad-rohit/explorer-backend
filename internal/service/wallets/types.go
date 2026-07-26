package wallets

// Create Wallet Params
type CreateWalletParams struct {
	WalletID        string   `json:"walletID"`
	Label           string   `json:"label"`
	Address         []string `json:"address"`
	ChainID         []string `json:"chainID"`
	DerivationPath  []string `json:"derivationPath"`
	Index           []*int   `json:"index"`
	AddressHex      string   `json:"addressHex"`
	AddressChecksum string   `json:"addressChecksum"`
}

type AssetInfo struct {
	Address            string `json:"address"`
	Chain              string `json:"chain"`
	ChainID            string `json:"chainId"`
	Token              string `json:"token"`
	TokenAddress       string `json:"tokenAddress"`
	Balance            string `json:"balance"`
	Price              string `json:"price"`
	ValueUSD           string `json:"valueUSD"`
	Logo               string `json:"logo"`
	ChainLogo          string `json:"chainLogo"`
	PricePercentChange string `json:"pricePercentChange"`
	Decimals           string `json:"decimals"`
}

type AddressAsset struct {
	Address  string      `json:"address"`
	Chain    string      `json:"chain"`
	ChainID  string      `json:"chainId"`
	Items    []AssetInfo `json:"items"`
	TotalUSD float64     `json:"totalUSD"`
}

type TokenSummary struct {
	Name               string  `json:"name"`
	Symbol             string  `json:"symbol"`
	ChainID            string  `json:"chainId"`
	Address            string  `json:"address"`
	TokenAddress       string  `json:"tokenAddress"`
	Logo               string  `json:"logo"`
	Balance            string  `json:"balance"`
	AmountUSD          string  `json:"amountUSD"`
	ChainLogo          string  `json:"chainLogo"`
	PricePercentChange string  `json:"pricePercentChange"`
	TokenPriceInUSD    string  `json:"tokenPriceInUsd"`
	Decimals           string  `json:"decimals"`
	AmountUSDRaw       float64 `json:"-"`
}

type AllAssetsResponse struct {
	Addresses                   []AddressAsset `json:"addresses"`
	TotalAssetsUSD              string         `json:"totalAssetsUSD"`
	TotalAssetsPercentage       string         `json:"totalAssetsPercentage"`
	TotalAssetsPercentageAmount string         `json:"totalAssetsPercentageAmount"`
	Tokens                      []TokenSummary `json:"tokens"`
	TotalAssetsUSDRaw           float64        `json:"-"`
}
