package tokens

import (
	"context"
	"encoding/json"
	"errors"
	"explorer-backend/internal/db" // Import the db package to access models
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"gorm.io/gorm"
)

// Service provides token price related operations backed by a provider Client.
type Service struct {
	Client      Client // CMC-compatible client
	DB          *gorm.DB
	cmcIDsCache map[string]string
	mu          sync.RWMutex
}

func NewService(client Client, db *gorm.DB, cmcIDsCache map[string]string) *Service {
	return &Service{
		Client:      client,
		DB:          db,
		cmcIDsCache: cmcIDsCache,
	}
}

// GetTokenPrices converts contract addresses to CMC IDs before fetching tokens.
func (s *Service) GetTokenPrices(addresses []string, vs string) (map[string]float64, error) {
	if len(addresses) == 0 {
		return make(map[string]float64), nil
	}

	// addressToCmcID will store the final mappings from both cache and DB
	addressToCmcID := make(map[string]string)
	// cmcIDsToFetch is a set (using a map) to de-duplicate CMC IDs
	cmcIDsToFetch := make(map[string]struct{})
	// addressesToFetchFromDB holds cache misses
	addressesToFetchFromDB := make([]string, 0)

	// --- 1. Check the cache ---
	// NOTE: This assumes s.CmcIDs is thread-safe.
	// If this service is used concurrently, s.CmcIDs should be protected by a mutex.
	for _, addr := range addresses {
		s.mu.RLock()
		cmcID, found := s.cmcIDsCache[addr]
		s.mu.RUnlock()
		if found {
			// CACHE HIT
			log.Printf("Found CMC ID for %s in cache: %s", addr, cmcID)
			addressToCmcID[addr] = cmcID
			if cmcID != "" {
				cmcIDsToFetch[cmcID] = struct{}{}
			}
		} else {
			// CACHE MISS
			addressesToFetchFromDB = append(addressesToFetchFromDB, addr)
		}
	}

	// --- 2. Fetch cache misses from the database ---
	if len(addressesToFetchFromDB) > 0 {
		var tokenMappings []db.TokenList
		err := s.DB.
			Table("token13_app.token_list_v2").
			Select("platform_token_address as contract_address", "token_list_cmc_id").
			Where("platform_token_address IN ?", addressesToFetchFromDB).
			Find(&tokenMappings).Error

		if err != nil {
			log.Printf("Error fetching token mappings from DB: %v", err)
			return nil, err
		}

		// Process DB results
		for _, mapping := range tokenMappings {
			if mapping.ContractAddress == nil {
				continue
			}

			addr := *mapping.ContractAddress
			cmcID := mapping.TokenListCmcID

			// Add to our lookup map for this request
			addressToCmcID[addr] = cmcID
			// Add to the list to fetch from the client
			if cmcID != "" {
				cmcIDsToFetch[cmcID] = struct{}{}
			}

			// --- IMPORTANT: Update the cache for next time ---
			s.mu.Lock()
			s.cmcIDsCache[addr] = cmcID
			s.mu.Unlock()
		}
	}

	// --- 3. Convert cmcIDsToFetch set to a slice ---
	cmcIDs := make([]string, 0, len(cmcIDsToFetch))
	for id := range cmcIDsToFetch {
		cmcIDs = append(cmcIDs, id)
	}

	if len(cmcIDs) == 0 {
		log.Println("No contract addresses mapped to a CMC ID, returning empty tokens.")
		err := errors.New("no contract addresses mapped to a CMC ID")
		return nil, err
	}

	// --- 4. Call the client (Same as before) ---
	cmcIDPrices, err := s.Client.GetPrices(cmcIDs, vs)
	if err != nil {
		return nil, err
	}

	// --- 5. Map the tokens back (Same as before) ---
	finalPrices := make(map[string]float64)
	for _, addr := range addresses {
		// Find the cmc_id for this address (e.g., "bitcoin")
		cmcID, found := addressToCmcID[addr]
		if !found {
			finalPrices[addr] = 0.0
			continue
		}

		// Find the price for that cmc_id (e.g., price for "bitcoin")
		price, found := cmcIDPrices[cmcID]
		if !found {
			finalPrices[addr] = 0.0
			continue
		}

		// Map: "0x..." -> price
		finalPrices[addr] = price
	}

	return finalPrices, nil
}

type Quote struct {
	Price            float64
	PercentChange24h float64
}

// GetTokenQuotes returns Quote using Dexscreener.
func (s *Service) GetTokenQuotes(addresses []string, vs string) (map[string]Quote, error) {
	out := make(map[string]Quote)
	if len(addresses) == 0 {
		return out, nil
	}
	// Normalize: lowercase only 0x-prefixed (EVM); keep others (e.g., Tron base58) as-is
	normAddr := func(a string) string {
		a = strings.TrimSpace(a)
		if strings.HasPrefix(a, "0x") || strings.HasPrefix(a, "0X") {
			return strings.ToLower(a)
		}
		return a
	}
	// Deduplicate using normalized addresses while preserving normalized key
	uniq := make([]string, 0, len(addresses))
	seen := make(map[string]struct{})
	for _, a := range addresses {
		na := normAddr(a)
		if na == "" {
			continue
		}
		if _, ok := seen[na]; ok {
			continue
		}
		seen[na] = struct{}{}
		uniq = append(uniq, na)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dexQuotesByAddr := s.fetchDexScreenerBatch(ctx, uniq)

	for _, addr := range uniq {
		if q, ok := dexQuotesByAddr[addr]; ok {
			out[addr] = q
		} else {
			out[addr] = Quote{}
		}
	}
	return out, nil
}

// fetchDexScreenerBatch fetches quotes concurrently for a list of contract addresses.
func (s *Service) fetchDexScreenerBatch(ctx context.Context, addresses []string) map[string]Quote {
	out := make(map[string]Quote, len(addresses))
	if len(addresses) == 0 {
		return out
	}

	type job struct{ addr string }
	type res struct {
		addr string
		q    Quote
	}

	jobs := make(chan job)
	results := make(chan res)
	workers := 6
	var wg sync.WaitGroup

	worker := func() {
		defer wg.Done()
		for j := range jobs {
			q, _ := fetchDexScreenerQuote(ctx, j.addr)
			results <- res{addr: j.addr, q: q}
		}
	}

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go worker()
	}

	go func() {
		for _, a := range addresses {
			jobs <- job{addr: a}
		}
		close(jobs)
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	for r := range results {
		out[r.addr] = r.q
	}
	return out
}

func fetchDexScreenerQuote(ctx context.Context, address string) (Quote, error) {
	url := "https://api.dexscreener.com/latest/dex/tokens/" + address
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Quote{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Quote{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		log.Printf("dexscreener %s http %d: %s", address, resp.StatusCode, string(b))
		return Quote{}, errors.New("dexscreener http error")
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return Quote{}, err
	}
	var parsed struct {
		SchemaVersion string `json:"schemaVersion"`
		Pairs         []struct {
			ChainID     string `json:"chainId"`
			DexID       string `json:"dexId"`
			URL         string `json:"url"`
			PairAddress string `json:"pairAddress"`

			BaseToken struct {
				Address string `json:"address"`
				Name    string `json:"name"`
				Symbol  string `json:"symbol"`
			} `json:"baseToken"`

			QuoteToken struct {
				Address string `json:"address"`
				Name    string `json:"name"`
				Symbol  string `json:"symbol"`
			} `json:"quoteToken"`

			PriceNative string `json:"priceNative"` // values are strings in JSON
			PriceUsd    string `json:"priceUsd"`

			Txns struct {
				M5 struct {
					Buys  int `json:"buys"`
					Sells int `json:"sells"`
				} `json:"m5"`
				H1 struct {
					Buys  int `json:"buys"`
					Sells int `json:"sells"`
				} `json:"h1"`
				H6 struct {
					Buys  int `json:"buys"`
					Sells int `json:"sells"`
				} `json:"h6"`
				H24 struct {
					Buys  int `json:"buys"`
					Sells int `json:"sells"`
				} `json:"h24"`
			} `json:"txns"`

			Volume struct {
				H24 float64 `json:"h24"`
				H6  float64 `json:"h6"`
				H1  float64 `json:"h1"`
				M5  float64 `json:"m5"`
			} `json:"volume"`

			// priceChange can contain h1 and/or h24; use pointers to detect absence
			PriceChange struct {
				H1  float64 `json:"h1,omitempty"`
				H24 float64 `json:"h24,omitempty"`
			} `json:"priceChange"`

			Liquidity struct {
				Usd   float64 `json:"usd"`
				Base  float64 `json:"base"`
				Quote float64 `json:"quote"`
			} `json:"liquidity"`

			Fdv           float64 `json:"fdv"`
			MarketCap     float64 `json:"marketCap"`
			PairCreatedAt int64   `json:"pairCreatedAt"`
		} `json:"pairs"`
	}

	if err := json.Unmarshal(b, &parsed); err != nil {
		return Quote{}, err
	}
	best := Quote{}
	bestLiq := -1.0
	for _, p := range parsed.Pairs {
		if p.PriceUsd == "" {
			continue
		}
		price, _ := strconv.ParseFloat(p.PriceUsd, 64)
		liq := p.Liquidity.Usd
		if liq > bestLiq {
			bestLiq = liq
			best = Quote{Price: price, PercentChange24h: p.PriceChange.H24}
		}
	}
	return best, nil
}

func (s *Service) GetSymbolPrices(symbols []string, vs string) (map[string]float64, error) {
	out := make(map[string]float64)
	if len(symbols) == 0 {
		return out, nil
	}

	// Normalize symbols to upper-case for DB search consistency
	norm := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		norm = append(norm, strings.ToUpper(strings.TrimSpace(sym)))
	}

	var rows []db.TokenList
	err := s.DB.
		Model(&db.TokenList{}).
		Select("symbol", "token_list_cmc_id").
		Where("UPPER(symbol) IN ?", norm).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		for _, sym := range symbols {
			out[sym] = 0
		}
		// It is often safer to return nil error with 0 prices than a hard error here,
		// but keeping your original logic:
		return out, errors.New("no symbols mapped to a CMC ID")
	}

	symToID := make(map[string]string)
	ids := make([]string, 0, len(rows))

	for _, r := range rows {
		if r.Symbol == nil {
			continue
		}

		cleanID := strings.TrimSpace(r.TokenListCmcID)

		// --- VALIDATION START ---

		// 1. Check if empty
		if cleanID == "" {
			continue
		}

		// 2. Check if numeric (CMC IDs must be integers)
		isNumeric := true
		for _, c := range cleanID {
			if !unicode.IsDigit(c) {
				isNumeric = false
				break
			}
		}

		if !isNumeric {
			// Log a warning so you can fix the bad data in your DB later
			log.Printf("Warning: Skipping invalid non-numeric CMC ID '%s' found for symbol '%s'", cleanID, *r.Symbol)
			continue
		}
		// --- VALIDATION END ---

		upper := strings.ToUpper(*r.Symbol)
		symToID[upper] = cleanID
		ids = append(ids, cleanID)
	}

	// Guard: If all rows were invalid/skipped, return early to prevent sending empty list to API
	if len(ids) == 0 {
		// Return 0s for requested symbols without failing the whole request
		for _, sym := range symbols {
			out[sym] = 0
		}
		return out, nil
	}

	cmcPrices, err := s.Client.GetPrices(ids, vs)
	if err != nil {
		return nil, err
	}

	for _, sym := range symbols {
		upper := strings.ToUpper(sym)
		id := symToID[upper]

		// If ID is empty (because it was skipped or not found), price is 0
		if id == "" {
			out[sym] = 0
			continue
		}

		price := cmcPrices[id]
		out[sym] = price
	}
	return out, nil
}

func (s *Service) GetTrending(platformSymbols []string, searchQuery string, page int, limit int) ([]TrendingTokenResponse, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	offset := (page - 1) * limit

	type DBTokenResult struct {
		Name                 string  `gorm:"column:name"`
		Symbol               string  `gorm:"column:symbol"`
		ChianID              int     `gorm:"column:chain_id"`
		PlatformSymbol       string  `gorm:"column:platform_symbol"`
		PlatformTokenAddress *string `gorm:"column:platform_token_address"`
		LogoSrc1             string  `gorm:"column:logo_src1"`
		Price                float64 `gorm:"column:price"`
		PercentChange24h     float64 `gorm:"column:percent_change_24h"`
		Volume24h            float64 `gorm:"column:volume_24h"`
		ChainLogoSrc         string  `gorm:"column:chain_logo_src"`
	}

	var rows []DBTokenResult

	// Start building the query
	query := s.DB.Table("token13_app.token_list_v2").
		Select("name, symbol, platform_symbol, platform_token_address, logo_src1, price, percent_change_24h, volume_24h, chain_logo_src")

	// 1. Apply Platform Filter
	if len(platformSymbols) > 0 {
		query = query.Where("platform_symbol IN ?", platformSymbols)
	}

	// 2. Apply Search Filter
	if searchQuery != "" {
		searchParam := "%" + searchQuery + "%"
		query = query.Where("(symbol LIKE ? OR platform_token_address = ?)", searchParam, searchQuery)
	}

	// 3. Sort and Paginate
	err := query.
		Order("volume_24h DESC").
		Offset(offset).
		Limit(limit).
		Find(&rows).Error

	if err != nil {
		log.Printf("Error fetching tokens: %v", err)
		return nil, err
	}

	response := make([]TrendingTokenResponse, 0, len(rows))
	const ethLogo = "https://assets.coingecko.com/coins/images/279/large/ethereum.png"
	const trxLogo = "https://static.tronscan.org/production/logo/trx.png"

	for _, r := range rows {
		// Default behavior: fetch from DB pointer
		tokenAddr := ""
		if r.PlatformTokenAddress != nil {
			tokenAddr = *r.PlatformTokenAddress
		}

		chainId := ""
		if r.PlatformSymbol == "ETH" {
			chainId = "1"
		} else if r.ChianID == 65 || r.PlatformSymbol == "TRX" {
			chainId = "65"
		}

		// --- NEW LOGIC START ---
		// Override Address if it is the Native Token
		if r.Symbol == "ETH" {
			tokenAddr = "ETH"
		} else if r.Symbol == "TRX" {
			tokenAddr = "TRX"
		}
		// --- NEW LOGIC END ---

		chainLogo := r.ChainLogoSrc
		switch r.PlatformSymbol {
		case "ETH":
			chainLogo = ethLogo
		case "TRX":
			chainLogo = trxLogo
		}

		priceStr := strconv.FormatFloat(r.Price, 'f', -1, 64)
		changeStr := strconv.FormatFloat(r.PercentChange24h, 'f', -1, 64)

		item := TrendingTokenResponse{
			Name:               r.Name,
			Symbol:             r.Symbol,
			ChianId:            chainId,
			TokenAddress:       tokenAddr,
			Logo:               r.LogoSrc1,
			ChainLogo:          chainLogo,
			Balance:            "0",
			AmountUSD:          "0",
			PricePercentChange: changeStr,
			TokenPriceInUsd:    priceStr,
		}
		response = append(response, item)
	}

	return response, nil
}
