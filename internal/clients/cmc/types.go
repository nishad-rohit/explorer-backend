package cmc

// APIResponse is the top-level structure for the entire JSON response.
type GetPrices struct {
	Status Status              `json:"status"`
	Data   map[string]CoinData `json:"data"` // Use a map for dynamic keys like "825"
}

// Status holds the metadata about the API call.
type Status struct {
	Timestamp    string  `json:"timestamp"`
	ErrorCode    int     `json:"error_code"`
	ErrorMessage *string `json:"error_message"` // Pointer to handle null
	Elapsed      int     `json:"elapsed"`
	CreditCount  int     `json:"credit_count"`
	Notice       *string `json:"notice"` // Pointer to handle null
}

// CoinData represents the detailed information for a single cryptocurrency.
type CoinData struct {
	ID                            int                  `json:"id"`
	Name                          string               `json:"name"`
	Symbol                        string               `json:"symbol"`
	Slug                          string               `json:"slug"`
	NumMarketPairs                int                  `json:"num_market_pairs"`
	DateAdded                     string               `json:"date_added"`
	Tags                          []Tag                `json:"tags"`
	MaxSupply                     *float64             `json:"max_supply"` // Pointer to handle null
	CirculatingSupply             float64              `json:"circulating_supply"`
	TotalSupply                   float64              `json:"total_supply"`
	Platform                      *Platform            `json:"platform"` // Pointer to handle null object
	IsActive                      int                  `json:"is_active"`
	InfiniteSupply                bool                 `json:"infinite_supply"`
	CMCRank                       int                  `json:"cmc_rank"`
	IsFiat                        int                  `json:"is_fiat"`
	SelfReportedCirculatingSupply *float64             `json:"self_reported_circulating_supply"` // Pointer to handle null
	SelfReportedMarketCap         *float64             `json:"self_reported_market_cap"`         // Pointer to handle null
	TvlRatio                      *float64             `json:"tvl_ratio"`                        // Pointer to handle null
	LastUpdated                   string               `json:"last_updated"`
	Quote                         map[string]QuoteData `json:"quote"` // Use a map for dynamic keys like "USD"
}

// Tag represents a single tag object.
type Tag struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Category string `json:"category"`
}

// Platform represents the parent platform of a token.
type Platform struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Symbol       string `json:"symbol"`
	Slug         string `json:"slug"`
	TokenAddress string `json:"token_address"`
}

// QuoteData holds the market data for a specific currency (e.g., USD).
type QuoteData struct {
	Price                 float64  `json:"price"`
	Volume24h             float64  `json:"volume_24h"`
	VolumeChange24h       float64  `json:"volume_change_24h"`
	PercentChange1h       float64  `json:"percent_change_1h"`
	PercentChange24h      float64  `json:"percent_change_24h"`
	PercentChange7d       float64  `json:"percent_change_7d"`
	PercentChange30d      float64  `json:"percent_change_30d"`
	PercentChange60d      float64  `json:"percent_change_60d"`
	PercentChange90d      float64  `json:"percent_change_90d"`
	MarketCap             float64  `json:"market_cap"`
	MarketCapDominance    float64  `json:"market_cap_dominance"`
	FullyDilutedMarketCap float64  `json:"fully_diluted_market_cap"`
	Tvl                   *float64 `json:"tvl"` // Pointer to handle null
	LastUpdated           string   `json:"last_updated"`
}
