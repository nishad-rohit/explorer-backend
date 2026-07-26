package cmc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"explorer-backend/internal/service/tokens" // Import the interface
)

// This compile-time check ensures your *Client implements the tokens.Client interface.
var _ tokens.Client = (*Client)(nil)

const (
	baseURL      = "https://pro-api.coinmarketcap.com/v2/"
	apiKeyHeader = "X-CMC_PRO_API_KEY"
)

// Client holds dependencies for the CoinMarketCap client.
type Client struct {
	HTTPClient *http.Client
	BaseURL    string
	APIKey     string
}

// New creates and returns a new CMC client.
func New(apiKey string) *Client {
	return &Client{
		HTTPClient: http.DefaultClient,
		BaseURL:    baseURL,
		APIKey:     os.Getenv("CMC_API_KEY"),
	}
}

// getPrices implements the tokens.Client interface
func (c *Client) GetPrices(cmcIDs []string, vs string) (map[string]float64, error) {
	log.Printf("Fetching tokens for %d CMC IDs: %v", len(cmcIDs), cmcIDs)
	if len(cmcIDs) == 0 {
		return make(map[string]float64), nil
	}

	// 1. Build the request
	req, err := http.NewRequest("GET", c.BaseURL+"cryptocurrency/quotes/latest", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create cmc request: %w", err)
	}

	// 2. Set query parameters
	q := url.Values{}
	q.Add("id", strings.Join(cmcIDs, ","))
	q.Add("convert", vs)
	req.URL.RawQuery = q.Encode()

	// 3. Set required API key header
	req.Header.Set("Accepts", "application/json")
	req.Header.Set(apiKeyHeader, c.APIKey)
	// 4. Execute the request
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to execute cmc request: %w", err)
	}
	defer resp.Body.Close()

	// 5. Read and parse the response body
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read cmc response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cmc api request failed with status %d: %s", resp.StatusCode, string(body))
	}

	var apiResp GetPrices
	if err := json.Unmarshal(body, &apiResp); err != nil {
		log.Println(&apiResp)
		return nil, fmt.Errorf("failed to parse cmc response json: %w", err)
	}

	// 6. This is the API-level check
	if apiResp.Status.ErrorCode != 0 {
		msg := ""
		if apiResp.Status.ErrorMessage != nil {
			msg = *apiResp.Status.ErrorMessage
		}
		return nil, fmt.Errorf("cmc api error (%d): %s", apiResp.Status.ErrorCode, msg)
	}

	// First, build a temporary map from the API's array response for easy lookup
	// (e.g., "BTC" -> 65000.0)
	tempPrices := make(map[string]float64)
	// Iterate over the map to get BOTH the key (id) and value (coin)
	for id, coin := range apiResp.Data {
		quote, ok := coin.Quote[strings.ToUpper(vs)]
		if !ok {
			// Log a warning but don't fail the whole request
			log.Printf("cmc response missing required quote '%s' for coin ID '%s' (%s)", vs, id, coin.Symbol)
			continue // Skip this coin
		}
		// Use the numeric ID ("1", "1027") as the key
		tempPrices[id] = quote.Price
	}

	// Now, build the final map using the *original* cmcIDs
	// This ensures the map keys (e.g., "bitcoin") match what the service expects
	pricesMap := make(map[string]float64)
	for _, id := range cmcIDs {
		price, ok := tempPrices[strings.ToUpper(id)]
		if !ok {
			pricesMap[id] = 0.0 // Default value for unknown symbols
			continue
		}
		pricesMap[id] = price
	}

	return pricesMap, nil
}

// getInfo fetches info for a coin using id, symbol, or address
// getInfo https://coinmarketcap.com/api/documentation/v1/#operation/getV2CryptocurrencyInfo
func (c *Client) GetInfo(ctx context.Context, id, symbol, address string) (*tokens.GetInfoResponse, error) {
	start := time.Now()

	q := url.Values{}

	switch {
	case id != "":
		q.Set("id", id)
	case symbol != "":
		q.Set("symbol", symbol)
	case address != "":
		q.Set("address", address)
	default:
		return nil, fmt.Errorf("id, symbol, or address must be provided")
	}

	log.Printf("CMC GetInfo request: %s", q.Encode())

	req, err := http.NewRequestWithContext(
		ctx,
		"GET",
		c.BaseURL+"cryptocurrency/info?"+q.Encode(),
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to build GetInfo request: %w", err)
	}

	req.Header.Set("Accepts", "application/json")
	req.Header.Set(apiKeyHeader, c.APIKey)

	fmt.Println("GetInfo req: ", req)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		log.Printf("CMC GetInfo error params=%s err=%v duration_ms=%d",
			q.Encode(), err, time.Since(start).Milliseconds())
		return nil, fmt.Errorf("failed to perform GetInfo request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read GetInfo response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		log.Printf("CMC GetInfo HTTP failure params=%s code=%d body=%s duration_ms=%d",
			q.Encode(), resp.StatusCode, string(body), time.Since(start).Milliseconds())
		return nil, fmt.Errorf("cmc GetInfo failed with status %d: %s", resp.StatusCode, body)
	}

	var infoResp tokens.GetInfoResponse
	if err := json.Unmarshal(body, &infoResp); err != nil {
		log.Printf("CMC GetInfo JSON parse error body=%s", string(body))
		return nil, fmt.Errorf("failed to parse GetInfo json: %w", err)
	}

	if infoResp.Status.ErrorCode != 0 {
		msg := ""
		if infoResp.Status.ErrorMessage != nil {
			if s, ok := infoResp.Status.ErrorMessage.(string); ok {
				msg = s
			} else {
				// fallback to JSON encoding for non-string error messages (rare)
				b, _ := json.Marshal(infoResp.Status.ErrorMessage)
				msg = string(b)
			}
		}

		log.Printf("CMC GetInfo API error params=%s error_code=%d msg=%s duration_ms=%d",
			q.Encode(), infoResp.Status.ErrorCode, msg, time.Since(start).Milliseconds())

		return nil, fmt.Errorf("cmc GetInfo error (%d): %s", infoResp.Status.ErrorCode, msg)
	}

	log.Printf("CMC GetInfo OK params=%s duration_ms=%d",
		q.Encode(), time.Since(start).Milliseconds())

	fmt.Println("GetInfo Successfull resp infoResp: ", infoResp)

	return &infoResp, nil
}
