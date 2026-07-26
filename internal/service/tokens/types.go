package tokens

import (
	"context"
	"time"
)

// Client defines a minimal interface for a price source shared across chains.
// Keep it generic so different providers (CoinMarketCap, Coingecko, internal cache)
// can implement it interchangeably.
//
// All amounts are returned as float64 for simplicity in this skeleton. In a real
// system prefer decimal libraries or strings to avoid precision issues.
//
// Example usage:
//   p := cmc.New("<api-key>")
//   tokens, _ := p.GetPrices([]string{"ETH", "TRX"}, "USD")
//   fmt.Println(tokens["ETH"]) // 2200.0

type Client interface {
	// GetPrices returns mapping of symbol -> price in the requested vs currency.
	// Symbols are case-insensitive (ETH, TRX, USDT...). Unknown symbols may be omitted
	// or returned with value 0 depending on implementation.
	GetPrices(CmcIDs []string, vs string) (map[string]float64, error)
	GetInfo(ctx context.Context, id string, symbol string, address string) (res *GetInfoResponse, err error)
	//GetCoinInfoByContractAddress(ctx context.Context, platform, contractAddress string) (*GetCoinInfoResponse, error)
}
type TrendingTokenResponse struct {
	Name               string `json:"name"`
	Symbol             string `json:"symbol"`
	ChianId            string `json:"chainId"`
	TokenAddress       string `json:"tokenAddress"`
	Logo               string `json:"logo"`
	Balance            string `json:"balance"`
	AmountUSD          string `json:"amountUSD"`
	ChainLogo          string `json:"chainLogo"`
	PricePercentChange string `json:"pricePercentChange"`
	TokenPriceInUsd    string `json:"tokenPriceInUsd"`
}

type Status struct {
	Timestamp    time.Time   `json:"timestamp"`
	ErrorCode    int         `json:"error_code"`
	ErrorMessage interface{} `json:"error_message,omitempty"`
	Elapsed      int         `json:"elapsed"`
	CreditCount  int         `json:"credit_count"`
	//Notice      interface{} `json:"notice"`
}

type Urls struct {
	Website      []string `json:"website"`
	Twitter      []string `json:"twitter"`
	MessageBoard []string `json:"message_board"`
	Chat         []string `json:"chat"`
	Facebook     []string `json:"facebook"`
	Explorer     []string `json:"explorer"`
	Reddit       []string `json:"reddit"`
	TechnicalDoc []string `json:"technical_doc"`
	SourceCode   []string `json:"source_code"`
	Announcement []string `json:"announcement"`
}

type Platform struct {
	Id           string `json:"id"`
	Name         string `json:"name"`
	Symbol       string `json:"symbol"`
	Slug         string `json:"slug"`
	TokenAddress string `json:"token_address"`
}

type ContractAddressInfo struct {
	ContractAddress string `json:"contract_address"`
	// Platform structure defined inside ContractAddressInfo
	Platform struct {
		Name string `json:"name"`
		// Coin structure defined inside the Platform nested struct
		Coin struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Symbol string `json:"symbol"`
			Slug   string `json:"slug"`
		} `json:"coin"`
	} `json:"platform"`
}
type TokenInfo struct {
	Id              int                   `json:"id"`
	Name            string                `json:"name"`
	Symbol          string                `json:"symbol"`
	Category        string                `json:"category"`
	Description     string                `json:"description"`
	Slug            string                `json:"slug"`
	Logo            string                `json:"logo"`
	Subreddit       string                `json:"subreddit"`
	Notice          string                `json:"notice"`
	Tags            []string              `json:"tags"`
	TagNames        []string              `json:"tag-names"`
	TagGroups       []string              `json:"tag-groups"`
	Urls            *Urls                 `json:"urls"`
	Platform        *Platform             `json:"platform"`
	DateAdded       time.Time             `json:"date_added"`
	TwitterUsername string                `json:"twitter_username"`
	IsHidden        int                   `json:"is_hidden"`
	DateLaunched    time.Time             `json:"date_launched"`
	ContractAddress []ContractAddressInfo `json:"contract_address"`
	InfiniteSupply  bool                  `json:"infinite_supply"`
}

type GetInfoResponse struct {
	Status Status               `json:"status"`
	Data   map[string]TokenInfo `json:"data"`
}

type DetailPlatformMetadata struct {
	DecimalPlace     int    `json:"decimal_place"`
	ContractAddress  string `json:"contract_address"`
	GeckoterminalURL string `json:"geckoterminal_url"`
}
type GetCoinInfoResponse struct {
	Id              string `json:"id"`
	Symbol          string `json:"symbol"`
	Name            string `json:"name"`
	AssetPlatformId string `json:"asset_platform_id"`
	Description     struct {
		En string `json:"en"`
	} `json:"description"`
	Image struct {
		Thumb string `json:"thumb"`
		Small string `json:"small"`
		Large string `json:"large"`
	} `json:"image"`
	Links struct {
		Homepage          []string `json:"homepage"`
		TwitterScreenName string   `json:"twitter_screen_name"`
		FacebookUsername  string   `json:"facebook_username"`
		ReposUrl          struct {
			Github []string `json:"github"`
		} `json:"repos_url"`
		ChatUrl      []string `json:"chat_url"`
		SubredditUrl string   `json:"subreddit_url"`
	} `json:"links"`
	Platforms       map[string]string                 `json:"platforms"`
	DetailPlatforms map[string]DetailPlatformMetadata `json:"detail_platforms"`
	// MarketData contains pricing/volume and change metrics
	MarketData struct {
		CurrentPrice             map[string]float64 `json:"current_price"`
		TotalVolume              map[string]float64 `json:"total_volume"`
		PriceChangePercentage24h float64            `json:"price_change_percentage_24h"`
	} `json:"market_data"`
}
