package coingecko

import (
	"context"
	"encoding/json"
	"explorer-backend/internal/service/tokens"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	Ethereum = "ethereum"
	BitCoin  = "bitcoin"
	Tron     = "tron"
	DogeCoin = "dogecoin"
	Bnb      = "binancecoin"
	Matic    = "matic-network"
	Sonic    = "sonic-3"
	Solana   = "solana"
)

type Contract struct {
	Router  string `json:"router"`
	Approve string `json:"approve"`
}

func (c *Client) MapChainName(chain string) string {
	switch chain {
	case "Ethereum":
		return "ethereum"
	case "BscChain":
		return "binance-smart-chain"
	case "Tron":
		return "tron"
	default:
		return chain
	}
}

type Client struct {
	HTTPClient *http.Client
	BaseURL    string
	APIKey     string
}

func NewClient(url, APIKey string) (*Client, error) {
	// Create a standard HTTP client with default settings
	httpClient := &http.Client{
		Timeout: 15 * time.Second, // optional timeout
	}

	c := &Client{
		BaseURL:    url,
		APIKey:     APIKey,
		HTTPClient: httpClient,
	}
	return c, nil
}

const (
	CoinPriceByTokenAddressesPoint = "/api/v3/simple/token_price"
	CoinPriceByIDs                 = "/api/v3/simple/price"
	CoinInfoByContractAddress      = "/api/v3/coins/%s/contract/%s"
)

func (c *Client) GetCoinInfoByContractAddress(ctx context.Context, platform, contractAddress string) (*tokens.GetCoinInfoResponse, error) {
	// Build URL
	//cgUrl := fmt.Sprintf(c.BaseURL, CoinInfoByContractAddress, platform, contractAddress)
	cgUrl := fmt.Sprintf(
		"%s/api/v3/coins/%s/contract/%s",
		c.BaseURL,
		platform,
		contractAddress,
	)
	fmt.Println("GetCoinInfoByContractAddress cgUrl: ", cgUrl)

	// Create HTTP request with context
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cgUrl, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", err)
	}

	// Set headers (if your API needs API key or JSON Accept)
	req.Header.Set("Accept", "application/json")
	if c.APIKey != "" {
		req.Header.Set("X-API-KEY", c.APIKey) // replace with actual header name
	}

	fmt.Println("GetCoinInfoByContractAddress req: ", req)
	// Execute request
	res, err := c.HTTPClient.Do(req)
	if err != nil {
		fmt.Println("GetCoinInfoByContractAddress err: ", err)
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer res.Body.Close()

	fmt.Println("GetCoinInfoByContractAddress res: ", res)

	// Check HTTP status code
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		return nil, fmt.Errorf("unexpected status code: %d, body: %s", res.StatusCode, string(body))
	}

	// Decode JSON response
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	resp := new(tokens.GetCoinInfoResponse)
	if err := json.Unmarshal(body, resp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w, body: %s", err, string(body))
	}

	// Check if response is empty
	if resp.Id == "" { // adjust field according to your GetCoinInfoResponse
		return nil, fmt.Errorf("API returned empty data: %s", string(body))
	}

	return resp, nil
}
