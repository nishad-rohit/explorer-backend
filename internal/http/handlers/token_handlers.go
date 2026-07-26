package handlers

import (
	tokensSvc "explorer-backend/internal/service/tokens"
	"net/http"
	"strconv"
	"strings"
)

var chainIDToSymbol = map[string]string{
	"1":  "ETH", // Ethereum
	"65": "TRX", // TRON (as requested)
}

// TokenPrices handles GET /api/token_prices
// Query params:
//   - addresses: comma-separated list of token addresses (e.g., 0x123,0x456) — required
//   - vs: quote currency (e.g., USD, EUR) — optional, defaults to USD
//
// Response example:
//
//	{
//	  "code": 200,
//	  "message": "Prices retrieved successfully",
//	  "data": {
//	    "vs": "USD",
//	    "tokens": {"0x123": 2200.12, "0x456": 0.11}
//	  }
//	}
func (h *Handlers) TokenPrices(w http.ResponseWriter, r *http.Request) {
	addressesParam := r.URL.Query().Get("addresses")
	if addressesParam == "" {
		// Use the new error handler with a handler-level code (e.g., 40000)
		WriteErrorJSON(w, http.StatusBadRequest, 40000, "Addresses query param is required (e.g., 0x123,0x456)")
		return
	}

	vs := r.URL.Query().Get("vs")
	if vs == "" {
		vs = "USD"
	}

	addresses := strings.Split(strings.TrimSpace(addressesParam), ",")
	for i := range addresses {
		addresses[i] = strings.TrimSpace(addresses[i])
	}

	prices, err := h.TokenService.GetTokenPrices(addresses, vs)
	if err != nil {
		// Use the generic app error handler
		// It will check if err is a *common.AppError or a generic error
		handleAppError(w, err)
		return
	}

	// Use the new success handler
	WriteSuccessJSON(w, http.StatusOK, "Prices retrieved successfully", map[string]any{
		"vs":     vs,
		"tokens": prices,
	})
}

func (h *Handlers) GetTrending(w http.ResponseWriter, r *http.Request) {
	searchQuery := r.URL.Query().Get("search")
	chainIDsParam := r.URL.Query().Get("chain_ids")

	var platformSymbols []string

	// Logic: Determine which chains to query
	if chainIDsParam != "" {
		// Case A: User specified chains -> Strict Filter
		rawIDs := strings.Split(chainIDsParam, ",")
		for _, id := range rawIDs {
			trimmedID := strings.TrimSpace(id)
			if symbol, ok := chainIDToSymbol[trimmedID]; ok {
				platformSymbols = append(platformSymbols, symbol)
			}
		}
		if len(platformSymbols) == 0 {
			WriteErrorJSON(w, http.StatusBadRequest, 40002, "Invalid or unsupported chain_ids provided")
			return
		}
	} else {
		// Case B: No chains specified
		if searchQuery != "" {
			// Case B1: Search is active -> Search Everywhere (Empty slice)
			platformSymbols = []string{}
		} else {
			// Case B2: No search, just trending -> Default to ETH & TRX
			platformSymbols = []string{"ETH", "TRX"}
		}
	}

	// Parse Pagination
	pageStr := r.URL.Query().Get("page")
	limitStr := r.URL.Query().Get("limit")

	page := 1
	if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
		page = p
	}

	limit := 20
	if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
		limit = l
	}

	// Call Service with the new searchQuery parameter
	tokensResp, err := h.TokenService.GetTrending(platformSymbols, searchQuery, page, limit)
	if err != nil {
		handleAppError(w, err)
		return
	}

	// Ensure it's an empty slice, not nil
	if tokensResp == nil {
		tokensResp = []tokensSvc.TrendingTokenResponse{}
	}

	// 5. Determine Message based on results
	message := "Tokens retrieved successfully"
	if len(tokensResp) == 0 {
		message = "No tokens found"
	}

	// 6. Return Response
	WriteSuccessJSON(w, http.StatusOK, message, map[string]any{
		"page":            page,
		"limit":           limit,
		"platformSymbols": platformSymbols,
		"search":          searchQuery,
		"tokens":          tokensResp,
	})
}
