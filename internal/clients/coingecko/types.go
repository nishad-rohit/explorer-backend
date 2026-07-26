package coingecko

// CoinData represents the detailed information about a coin from CoinGecko
type CoinData struct {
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

// DetailPlatformMetadata represents metadata for a specific platform within CoinData
type DetailPlatformMetadata struct {
	DecimalPlace     int    `json:"decimal_place"`
	ContractAddress  string `json:"contract_address"`
	GeckoterminalURL string `json:"geckoterminal_url"`
}

// CoinByContractResponse represents the response when querying a coin by contract address
type CoinByContractResponse struct {
	Id        string            `json:"id"`
	Symbol    string            `json:"symbol"`
	Name      string            `json:"name"`
	Platforms map[string]string `json:"platforms"`
}

type TokenPriceResponse map[string]TokenPriceItem

type TokenPriceItem struct {
	Usd          float64 `json:"usd"`
	UsdMarketCap float64 `json:"usd_market_cap"`
	Usd24HVol    float64 `json:"usd_24h_vol"`
	Usd24HChange float64 `json:"usd_24h_change"`
}
