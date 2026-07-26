package transaction

import (
	"context"
	"explorer-backend/internal/chains"
	eth "explorer-backend/internal/chains/eth"
	tron "explorer-backend/internal/chains/tron"
	"explorer-backend/internal/clients/cmc"
	"explorer-backend/internal/clients/coingecko"
	"explorer-backend/internal/common"
	"explorer-backend/internal/db"
	"explorer-backend/internal/http/handlers/dto"
	"explorer-backend/internal/service/wallets"
	"explorer-backend/internal/utils"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/ethereum/go-ethereum/log"
)

type Service struct {
	ethAdapter  chains.ChainAdapter
	tronAdapter chains.ChainAdapter
	walletSvc   *wallets.WalletService
	cmcClient   *cmc.Client
	cgClient    *coingecko.Client
}

var verifyTokenCache sync.Map

func cacheKey(chain, addr string) string {
	return strings.ToLower(chain) + ":" + strings.ToLower(addr)
}

func NewService(ethAdapter, tronAdapter chains.ChainAdapter, walletSvc *wallets.WalletService, cmcClient *cmc.Client, cgClient *coingecko.Client) *Service {
	return &Service{
		ethAdapter:  ethAdapter,
		tronAdapter: tronAdapter,
		walletSvc:   walletSvc,
		cmcClient:   cmcClient,
		cgClient:    cgClient,
	}
}

func parseMixedTimestamp(ts string) (int64, error) {
	// Case 1: if it's a pure number -> UNIX timestamp
	if n, err := strconv.ParseInt(ts, 10, 64); err == nil {
		return n, nil
	}

	// Case 2: ISO8601 -> parse as time
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err == nil {
		return t.Unix(), nil
	}

	return 0, fmt.Errorf("unknown timestamp format: %s", ts)
}

func (s *Service) getAdapter(network, chain string) (chains.ChainAdapter, error) {
	if (chain == "trx" || chain == "tron" || chain == "65") && network == "mainnet" {
		chain = tron.MainNetTronID
	} else if (chain == "trx" || chain == "tron") && network == "testnet" {
		chain = tron.NileTestNetTronID
	} else if (chain == "eth" || chain == "ethereum" || chain == "1") && network == "mainnet" {
		chain = eth.MainNetEthereumID
	} else if (chain == "eth" || chain == "ethereum") && network == "testnet" {
		chain = eth.SepoliaTestNetID
	}
	adapter := chains.Get(network, chain)
	if adapter == nil {
		return nil, fmt.Errorf("no adapter found for %s/%s", network, chain)
	}
	return adapter, nil
}

func (s *Service) EstimateGas(ctx context.Context, network string, cm chains.ChainMeta,
	req chains.EstimateRequest) (*common.APIResponse[any], error) {
	chainIDInt, err := strconv.ParseInt(req.ChainID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid chainID: %v", err)
	}
	mainChainId := common.ChainID(chainIDInt)

	adapter, err := s.getAdapter(network, req.ChainID)
	if err != nil {
		return nil, err
	}

	switch mainChainId {
	case common.ETHMainnet:
		return adapter.EstimateGas(ctx, network, cm, req)

	case common.TRONMainnet:
		return adapter.EstimateGas(ctx, network, cm, req)

	default:
		return nil, fmt.Errorf("unsupported chainID: %s", req.ChainID)
	}
}

func (s *Service) FindTransactionByHash(chain, network, hash string) (*common.APIResponse[any], error) {
	adapter, err := s.getAdapter(network, chain)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(chain) {
	case "eth", "1":
		return adapter.FindTransactionByHash(chain, network, hash)
	case "tron", "65":
		return adapter.FindTransactionByHash(chain, network, hash)

	default:
		return nil, fmt.Errorf("unsupported chainID: %s", chain)

	}
}

func (s *Service) BuildUnsignedTx(ctx context.Context, network, chain string, params chains.BuildTxParams) (*common.APIResponse[*chains.UnsignedTxData], error) {

	var adapterID string
	chainLower := strings.ToLower(chain)

	// 1. Map the user-friendly chain name to the adapter's registered ID
	// This allows users to send "ethereum" or "eth" instead of just "1".
	switch chainLower {
	case "eth", "ethereum", "1":
		// This ID must match the ID used by the adapter in eth.go (MainNetEthereumID)
		adapterID = "1"
	case "tron", "trx", "65":
		// This ID must match the ID used by the adapter in tron.go
		adapterID = "65"
	default:
		// Pass through numeric IDs or other chains directly
		adapterID = chainLower
	}

	// 2. Get the specific adapter using the resolved ID
	adapter, err := s.getAdapter(network, adapterID)
	if err != nil {
		// This handles "no adapter found for mainnet/1" etc.
		// It returns an *internal* error, which the handler will turn into a 500.
		return nil, err
	}

	// 3. Delegate the work to the adapter
	// The adapter is responsible for all chain-specific logic and validation.
	// It will return either:
	//   - (common.Success(data), nil) -> HTTP 200
	//   - (common.Error(400, "..."), nil) -> HTTP 400
	//   - (nil, internalError) -> HTTP 500
	return adapter.BuildUnsignedTx(ctx, params)
}

func (s *Service) ListTransactionsByAddress(ctx context.Context, chain, network, address string, page, limit int) (*common.APIResponse[*chains.TxPage], error) {
	switch strings.ToLower(chain) {
	case "eth":
		return s.ethAdapter.ListTransactionsByAddress(ctx, chain, network, address, page, limit)
	case "tron":
		return s.tronAdapter.ListTransactionsByAddress(ctx, chain, network, address, page, limit)
	default:
		return nil, fmt.Errorf("unsupported chain: %s", chain)
	}
}

func (s *Service) BroadcastTx(ctx context.Context, chain string, network string, params BuildBroadcastReq) (*common.APIResponse[*chains.BuildBroadcastResp], error) {
	adapter, err := s.getAdapter(network, chain)
	if err != nil {
		return &common.APIResponse[*chains.BuildBroadcastResp]{
			Code:    utils.ErrorCodeAdapterNotFound,
			Message: fmt.Sprintf("getAdapter failed", err),
		}, err
	}

	chainID := strings.ToLower(chain)
	// allow only known chains; use AND to avoid always-true condition
	if chainID != "ethereum" && chainID != "eth" && chainID != "tron" && chainID != "trx" {
		return &common.APIResponse[*chains.BuildBroadcastResp]{
			Code:    utils.ErrorCodeUnsupportedChain,
			Message: fmt.Sprintf("unsupported chain: %s", chain),
		}, err
	}

	res, err := adapter.BroadcastTx(ctx, params)
	if err != nil {
		return &common.APIResponse[*chains.BuildBroadcastResp]{
			Code:    utils.ErrorCodeBroadcast,
			Message: fmt.Sprintf("BroadcastTx failed: %v", err),
		}, err
	}

	return res, nil
}

// normalizeChainKey maps a chain identifier or name to a canonical key used by adapters
func normalizeChainKey(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "eth", "ethereum", "1", "11155111":
		return "eth"
	case "tron", "trx", "65", "2":
		return "tron"
	default:
		return ""
	}
}

func normalizeAmount(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}

	// Parse string to big.Rat (exact rational)
	r := new(big.Rat)
	if _, ok := r.SetString(s); !ok {
		// Not a valid number, return original
		return s
	}

	// Check if denominator is 1 → integer
	if r.IsInt() {
		return r.Num().String() // integer as string
	}

	// Not integer → return original string
	return s
}

// chainMeta returns display metadata for a given chain key
func chainMeta(key string) (chainName, chainLogo, tokenSymbol, tokenName, tokenLogo string) {
	switch key {
	case "eth":
		return "Ethereum", "https://cryptologos.cc/logos/ethereum-eth-logo.png?v=033", "ETH", "Ether", "https://cryptologos.cc/logos/ethereum-eth-logo.png?v=033"
	case "tron":
		return "TRON", "https://cryptologos.cc/logos/tron-trx-logo.png?v=033", "TRX", "Tronix", "https://cryptologos.cc/logos/tron-trx-logo.png?v=033"
	default:
		return "", "", "", "", ""
	}
}

func MergeAndSortTxHistory(req []TxHistoryItem, fromTs, toTs int64) []TxHistoryItem {
	var resp []TxHistoryItem

	for i, chainData := range req {

		tmp := TxHistoryItem{
			Chain:       req[i].Chain,
			ChainName:   req[i].ChainName,
			ChainLogo:   req[i].ChainLogo,
			TokenSymbol: req[i].TokenSymbol,
			TokenName:   req[i].TokenName,
			TokenLogo:   req[i].TokenLogo,
			Address:     req[i].Address,
			Network:     req[i].Network,
			Page:        req[i].Page,
			Limit:       req[i].Limit,
			Total:       req[i].Total,
			Items:       []chains.TxUIDetail{},
		}

		for _, item := range chainData.Items {
			// --------- PARSE TIMESTAMP (string → int64) ----------
			ts, err := strconv.ParseInt(item.TimeStamp, 10, 64)
			if err != nil {
				continue
			}

			if ts > fromTs && ts < toTs {
				tmp.Items = append(tmp.Items, item)
			}
		}

		// ---------- SORT BY TIMESTAMP DESCENDING ----------
		sort.Slice(tmp.Items, func(i, j int) bool {
			ti, _ := strconv.ParseInt(tmp.Items[i].TimeStamp, 10, 64)
			tj, _ := strconv.ParseInt(tmp.Items[j].TimeStamp, 10, 64)
			return ti > tj // latest first
		})

		tmp.Total = len(tmp.Items)
		resp = append(resp, tmp)
	}

	return resp
}

func MapTxHistoryItem(req []TxHistoryItem, tokenSymbol string) []SortedTxHistoryItem {
	var resp []SortedTxHistoryItem
	resp = make([]SortedTxHistoryItem, 0)

	for i, chainData := range req {
		var chainId string
		var tmp SortedTxHistoryItem

		for _, item := range chainData.Items {

			if item.Status == "" {
				continue
			}
			if item.To == "" {
				continue
			}

			if tokenSymbol != "" {
				if item.Symbol != tokenSymbol {
					continue
				}
			}

			// --------- 1. LOGIC FIX: Prioritize Token Info over Chain Info ---------
			// If the transaction item has a symbol (e.g., USDT), use it.
			// Otherwise, fallback to the Chain's symbol (e.g., ETH).

			finalSymbol := item.Symbol
			if finalSymbol == "" {
				finalSymbol = req[i].TokenSymbol
			}

			finalName := item.TokenName
			if finalName == "" {
				finalName = req[i].TokenName
			}

			finalLogo := item.TokenLogo
			if finalLogo == "" {
				finalLogo = req[i].TokenLogo
			}

			ts, err := parseMixedTimestamp(item.TimeStamp)
			if err != nil {
				fmt.Println("err:", err, "time", item.TimeStamp)
				continue
			}

			// Chain ID logic
			if strings.EqualFold(req[i].Chain, "tron") {
				chainId = "65"
				// Tron timestamps are often in milliseconds, convert to seconds
				if ts > 1000000000000 {
					ts = ts / 1000
				}
			} else {
				chainId = "1"
			}

			// Build the response item
			tmp = SortedTxHistoryItem{
				Chain:     req[i].Chain,
				ChanID:    chainId,
				ChainName: req[i].ChainName,
				ChainLogo: req[i].ChainLogo,

				// USE THE CALCULATED VALUES HERE
				TokenSymbol: finalSymbol,
				TokenName:   finalName,
				TokenLogo:   finalLogo,
				Address:     req[i].Address,
				Network:     req[i].Network,
			}

			// Map transaction details
			tmp.Status = item.Status

			updAmt := normalizeAmount(item.Amount)
			//tmp.Amount = item.Amount
			tmp.Amount = updAmt
			tmp.Fiat = item.Fiat
			tmp.From = item.From
			tmp.To = item.To
			tmp.TxHashShort = item.TxHashShort
			tmp.TxHashFull = item.TxHashFull
			tmp.Time = item.Time
			tmp.GasFee = item.GasFee
			tmp.Symbol = finalSymbol
			tmp.BlockNumber = item.BlockNumber
			tmp.TimeStamp = item.TimeStamp
			tmp.Confirmations = item.Confirmations
			tmp.TokenTypeName = finalName
			tmp.Direction = item.Direction
			tmp.TimeStampInt = ts // In seconds

			resp = append(resp, tmp)
		}
	}

	return resp
}

func MergeAndSortTxHistoryV2(req []TxHistoryItem, fromTs, toTs int64) []SortedTxHistoryItem {
	var resp []SortedTxHistoryItem

	for i, chainData := range req {
		var chainId string
		var tmp SortedTxHistoryItem

		for _, item := range chainData.Items {

			if item.Status == "" {
				continue
			}
			if item.To == "" {
				continue
			}

			ts, err := parseMixedTimestamp(item.TimeStamp)
			if err != nil {
				fmt.Println("err:", err, "time", item.TimeStamp)
				continue
			}

			if req[i].Chain == "tron" {
				chainId = "65"
				if ts > 1000000000000 {
					ts = ts / 1000
				}
			} else {
				chainId = "1"
			}
			if ts > fromTs && ts < toTs {

				// --- FIX START ---
				finalSymbol := item.Symbol
				if finalSymbol == "" {
					finalSymbol = req[i].TokenSymbol
				}

				finalName := item.TokenName
				if finalName == "" {
					finalName = req[i].TokenName
				}

				finalLogo := item.TokenLogo
				if finalLogo == "" {
					finalLogo = req[i].TokenLogo
				}
				// --- FIX END ---

				tmp = SortedTxHistoryItem{
					Chain:     req[i].Chain,
					ChanID:    chainId,
					ChainName: req[i].ChainName,
					ChainLogo: req[i].ChainLogo,

					// Use Fixed Values
					TokenSymbol: finalSymbol,
					TokenName:   finalName,
					TokenLogo:   finalLogo,

					Address: req[i].Address,
					Network: req[i].Network,
				}

				tmp.Status = item.Status

				updAmt := normalizeAmount(item.Amount)
				//tmp.Amount = item.Amount
				tmp.Amount = updAmt
				tmp.Fiat = item.Fiat
				tmp.From = item.From
				tmp.To = item.To
				tmp.TxHashShort = item.TxHashShort
				tmp.TxHashFull = item.TxHashFull
				tmp.Time = item.Time
				tmp.GasFee = item.GasFee
				tmp.Symbol = finalSymbol // Use Fixed Value
				tmp.BlockNumber = item.BlockNumber
				tmp.TimeStamp = item.TimeStamp
				tmp.Confirmations = item.Confirmations
				tmp.TokenTypeName = item.TokenTypeName
				tmp.Direction = item.Direction
				tmp.TimeStampInt = ts

				resp = append(resp, tmp)
			}
		}
	}

	// ---------- SORT BY TIMESTAMP DESCENDING ----------
	sort.Slice(resp, func(i, j int) bool {
		ti := resp[i].TimeStampInt
		tj := resp[j].TimeStampInt
		return ti > tj // latest first
	})

	return resp
}

// GetWalletTransactions aggregates transactions per wallet across filtered chains/addresses
// func (s *Service) GetWalletTransactions(ctx context.Context, walletID, chainParam, network string, addressFilter []string, page, limit int, timeFrom, timeTo int64) (TxListResponse, error) {
func (s *Service) GetWalletTransactions(ctx context.Context, walletID, chainParam, network string, addressFilter []string, page, limit int, timeFrom, timeTo int64, tokenSymbol string) ([]SortedTxHistoryItem, error) {
	resp := TxListResponse{}
	resp1 := []SortedTxHistoryItem{}

	resp1 = make([]SortedTxHistoryItem, 0)
	resp.TxList = make([]TxHistoryItem, 0)
	resp.SortedList = make([]SortedTxHistoryItem, 0)

	if s.walletSvc == nil {
		//return resp, fmt.Errorf("wallet service not configured")
		return resp1, fmt.Errorf("wallet service not configured")
	}
	//oldLimit := limit
	if timeFrom > 0 && timeTo > 0 {
		limit = 10000
	}

	// Fetch all wallet addresses
	addrs, err := s.walletSvc.GetAllWalletAddresses(strings.TrimSpace(walletID))
	if err != nil {
		//return resp, err
		return resp1, err
	}

	// Apply filters
	chainKey := normalizeChainKey(chainParam)
	addrOut := make([]struct{ ChainID, Address string }, 0, len(addrs))
	for _, a := range addrs {
		chainID := strings.TrimSpace(a.ChainID)
		addr := strings.TrimSpace(a.Address)

		if len(addressFilter) > 0 {
			matched := false
			for _, filterAddr := range addressFilter {
				if strings.EqualFold(addr, filterAddr) {
					matched = true
					break
				}
			}

			if !matched {
				continue
			}
		}
		if chainParam != "" {
			if chainKey == "eth" {
				if chainID != "1" && chainID != "11155111" {
					continue
				}
			} else if chainKey == "tron" {
				if chainID != "65" && chainID != "2" {
					continue
				}
			} else {
				// assume numeric chainID provided
				if !strings.EqualFold(chainID, chainParam) {
					continue
				}
			}
		}
		addrOut = append(addrOut, struct{ ChainID, Address string }{ChainID: chainID, Address: addr})
	}

	if len(addrOut) == 0 {
		//return TxListResponse{}, nil
		return []SortedTxHistoryItem{}, nil
	}

	results := make([]TxHistoryItem, 0, len(addrOut))
	for _, it := range addrOut {
		ck := normalizeChainKey(it.ChainID)
		if ck == "" {
			ck = chainKey // Try from query param if provided
		}
		if ck == "" {
			// Fallback mapping by chainID
			switch strings.TrimSpace(it.ChainID) {
			case "1", "11155111":
				ck = "eth"
			case "65", "2":
				ck = "tron"
			default:
				ck = ""
			}
		}

		var pageData *chains.TxPage
		txList, err := s.ListTransactionsByAddress(ctx, ck, network, it.Address, page, limit)
		if err == nil && txList != nil && txList.Data != nil {
			pageData = txList.Data

			// We iterate through the items using the index 'i' to ensure we modify the original slice
			for i := range pageData.Items {
				// strings.EqualFold compares strings ignoring case (e.g. 0xABC == 0xabc)
				if strings.EqualFold(pageData.Items[i].From, it.Address) {
					pageData.Items[i].Direction = "Sent"
				} else {
					pageData.Items[i].Direction = "Received"
				}
			}

		} else {
			pageData = &chains.TxPage{Address: it.Address, Chain: ck, Network: network, Page: page, Limit: limit, Total: 0, Items: []chains.TxUIDetail{}}
		}

		cName, cLogo, sym, tName, tLogo := chainMeta(ck)
		results = append(results, TxHistoryItem{
			Chain:       ck,
			ChainName:   cName,
			ChainLogo:   cLogo,
			TokenSymbol: sym,
			TokenName:   tName,
			TokenLogo:   tLogo,
			Address:     it.Address,
			Network:     network,
			Page:        pageData.Page,
			Limit:       pageData.Limit,
			Total:       pageData.Total,
			Items:       pageData.Items,
		})
	}
	resp.TxList = results

	// Selecting only relevant Transactions based on time range
	if timeFrom > 0 && timeTo > 0 {
		/* This Sorts the TxList based on the timestamp
		timeStampResp := MergeAndSortTxHistory(results, timeFrom, timeTo)
		resp.TxList = timeStampResp
		*/

		// to make a combine sorted list based on TimeStamp
		sortedList := MergeAndSortTxHistoryV2(results, timeFrom, timeTo)
		resp.SortedList = sortedList

		if len(sortedList) == 0 {
			sortedList = make([]SortedTxHistoryItem, 0)
		}
		resp1 = sortedList

		//return resp, nil
		return resp1, nil
	} else {
		// Sending a consolidated list of all transactions
		resp1 = MapTxHistoryItem(results, tokenSymbol)
	}

	//return resp, nil
	return resp1, nil
}

// Converting chain name to chain id
func ChainNameToId(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "eth", "ethereum", "1", "11155111":
		return 1, nil
	case "tron", "trx", "65":
		return 65, nil
	default:
		return -1, fmt.Errorf("Unsupported chain")
	}
}

// Converting chain name to chain id
func ChainNameToPlatform(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "eth", "ethereum", "1", "11155111":
		return "ethereum", nil
	case "tron", "trx", "65", "tron20":
		return "tron", nil
	default:
		return "", fmt.Errorf("Unsupported chain")
	}
}

func ChainNameToInternal(in string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(in))
	switch s {
	case "eth", "ethereum", "1":
		return "Ethereum", nil
	case "tron", "tron20", "65", "trx":
		return "Tron", nil
	default:
		// assume already in internal form
		return "", fmt.Errorf("Unsupported chain")
	}
}
func (s *Service) VerifyCustomToken(ctx context.Context, req *dto.VerifyCustomTokenRequest) (*dto.VerifyCustomTokenResponse, error) {

	res := &dto.VerifyCustomTokenResponse{Code: utils.ErrorCodeReturnSuccess, Msg: "ok"}
	//Checking legit Params or Not
	if req == nil || strings.TrimSpace(req.ContractAddress) == "" || strings.TrimSpace(req.Chain) == "" {
		log.Warn("VerifyCustomToken: missing required parameters: contract_address and/or chain")
		res.Code = utils.ErrorCodeInvalidInput
		res.Msg = "contract_address and chain are required"
		return res, nil
	}

	chainId, err := ChainNameToId(req.Chain)
	if err != nil {
		res.Code = utils.ErrorChainIdNotFound
		res.Msg = "unsupported chain"
		return res, nil
	}
	fmt.Println("chainId: ", chainId)

	chainPlatform, err := ChainNameToPlatform(req.Chain)
	if err != nil {
		res.Code = utils.ErrorChainIdNotFound
		res.Msg = "unsupported chain"
		return res, nil
	}
	fmt.Println("chainPlatform: ", chainPlatform)

	chainInternal, err := ChainNameToInternal(req.Chain)
	if err != nil {
		res.Code = utils.ErrorChainIdNotFound
		res.Msg = "unsupported chain"
		return res, nil
	}
	fmt.Println("chainInternal: ", chainInternal)

	// --- FIX: Create a canonical address based on the chain's rules ---
	var canonicalAddress string
	if chainInternal == "Tron" {
		canonicalAddress = strings.TrimSpace(req.ContractAddress) // TRON is case-sensitive
	} else {
		canonicalAddress = strings.ToLower(strings.TrimSpace(req.ContractAddress)) // EVM chains are case-insensitive
	}
	fmt.Println("Canonical Address: ", canonicalAddress)
	// Call CoinMarketCap, CoinGecko is backup
	var verifiedToken *db.TokenList
	log.Info("VerifyCustomToken: attempting verification with CoinMarketCap")
	// --- FIX: Pass canonicalAddress to the CMC client ---
	cmcResp, err := s.cmcClient.GetInfo(ctx, "", "", canonicalAddress)
	if err != nil {
		res.Code = utils.ErrorCodeCMCClientError
		res.Msg = err.Error()
		log.Info("VerifyCustomToken: GetInfo by CoinMarketCap failed. Moving to CoinGecko")
	} else {
		res.Code = utils.ErrorCodeReturnSuccess
		res.Msg = "Token Verified for " + chainInternal
	}
	if cmcResp != nil && len(cmcResp.Data) > 0 {
		log.Info("CoinmarketCap Response", cmcResp.Data)
		for _, tokenData := range cmcResp.Data {
			fmt.Println("Chain Name from API", tokenData.Name)
			for _, data := range tokenData.ContractAddress {
				chainIntrnl1, _ := ChainNameToInternal(data.Platform.Coin.Name)
				if strings.EqualFold(data.ContractAddress, canonicalAddress) && chainInternal != chainIntrnl1 {
					fmt.Println("Client Chain", chainInternal, "Platform.Name", data.Platform.Name)
					fmt.Println("Address From the API", data.ContractAddress, "Client Address", canonicalAddress)
					res.Code = utils.ErrorChainIdNotMatched
					res.Msg = "Specified token not found on the specified chain"
					return res, nil
				}
				chainIntrnl2, _ := ChainNameToInternal(data.Platform.Name)
				//fmt.Println("params", data.Platform.Name, data.ContractAddress, canonicalAddress, chainInternal, chainIntrnl2)
				if strings.EqualFold(data.ContractAddress, canonicalAddress) && chainInternal == chainIntrnl2 {
					fmt.Println("---------------VerifyCustomToken: Matched-------------")
					cId := int64(chainId)
					symbol := strings.ToLower(tokenData.Symbol)
					decimals := int64(18)

					// TODO Fill all data
					verifiedToken = &db.TokenList{
						Chain:          &chainInternal,
						ChainID:        &cId,
						TokenListCmcID: strconv.Itoa(tokenData.Id),
						Symbol:         &symbol,
						Name:           &tokenData.Name,
						Decimals:       &decimals,
						//Price:
						//Volume24h:
						//VolumeChange24h:
						//PercentChange24h:
						//MarketCap:
						//MarketCapChange24h:
						ContractAddress: &canonicalAddress,
						LogoSrc1:        &tokenData.Logo,
						Description:     &tokenData.Description,
						//Urls:			 &tokenData.Urls,
						PlatformID:           &tokenData.Platform.Id,
						PlatformName:         &tokenData.Platform.Name,
						PlatformSymbol:       &tokenData.Platform.Symbol,
						PlatformSlug:         &tokenData.Platform.Slug,
						PlatformTokenAddress: &tokenData.Platform.TokenAddress,
						//CirculatingSupply:
						//TotalSupply:
						//LastUpdated:
						//TotalVolume:
					}
					fmt.Println("symbol", verifiedToken.Symbol, "VerifyCustomToken: successfully verified with CoinMarketCap")
					break
				}
			}
			break
		}
	}
	//Cannot  details from coinmarketcap, so we go to CoinGecko
	if verifiedToken == nil {
		log.Info("VerifyCustomToken: CoinMarketCap failed or returned no data, falling back to CoinGecko")
		cg := s.cgClient
		// --- FIX: Pass canonicalAddress to the CoinGecko client ---
		coin, err := cg.GetCoinInfoByContractAddress(ctx, chainPlatform, canonicalAddress)
		if err != nil {
			fmt.Println("VerifyCustomToken: GetCoinInfoByContractAddress failed")
			fmt.Println("VerifyCustomToken: Token Not Found in CoinMarketPlace or CoinGecko")
			res.Code = utils.ErrorTokenNotFound
			res.Msg = "could not verify token with any provider"
			return res, nil
		} else {
			res.Code = utils.ErrorCodeReturnSuccess
			res.Msg = "Token Verified for " + chainInternal
		}

		fmt.Println("name", coin.Name, "symbol", coin.Symbol, "VerifyCustomToken: CoinGecko returned")

		var decimals int32
		if coin.DetailPlatforms != nil {
			if dp, ok := coin.DetailPlatforms[chainPlatform]; ok && dp.DecimalPlace > 0 {
				decimals = int32(dp.DecimalPlace)
			}
		}
		if decimals == 0 {
			decimals = 18
		}

		var priceUSD, volume24hUSD, pctChange24h float64
		if coin.MarketData.CurrentPrice != nil {
			priceUSD = coin.MarketData.CurrentPrice["usd"]
		}
		if coin.MarketData.TotalVolume != nil {
			volume24hUSD = coin.MarketData.TotalVolume["usd"]
		}
		pctChange24h = coin.MarketData.PriceChangePercentage24h

		cId := int64(chainId)
		symbol := strings.ToLower(coin.Symbol)
		deci := int64(decimals)

		verifiedToken = &db.TokenList{
			Chain:            &chainInternal,
			ChainID:          &cId,
			TokenListCmcID:   coin.Id,
			Symbol:           &symbol,
			Name:             &coin.Name,
			Decimals:         &deci,
			Price:            &priceUSD,
			Volume24h:        &volume24hUSD,
			PercentChange24h: &pctChange24h,
			//MarketCap:
			//MarketCapChange24h:
			ContractAddress: &canonicalAddress, // --- FIX: Use canonical address ---
			LogoSrc1:        &coin.Image.Thumb,
			Description:     &coin.Description.En,
			//Urls:
			//PlatformID:
			//PlatformName:
			//PlatformSymbol:
			//PlatformSlug:
			//PlatformTokenAddress:
			//CirculatingSupply:
			//TotalSupply:
			//LastUpdated:
			//TotalVolume:
		}
		fmt.Println("symbol", verifiedToken.Symbol, "VerifyCustomToken: successfully verified with CoinGecko")
	}

	// --- FIX: cache under the single canonical key ---
	key := cacheKey(chainInternal, canonicalAddress)
	verifyTokenCache.Store(key, verifiedToken)
	fmt.Println("VerifyCustomToken: token cached for submit",
		"cache_key", key,
		"token_symbol", verifiedToken.Symbol,
		"token_name", verifiedToken.Name,
		"token_decimals", verifiedToken.Decimals,
		"token_address", verifiedToken.ContractAddress)

	res.Name = *verifiedToken.Name
	res.Symbol = *verifiedToken.Symbol
	res.Decimals = int32(*verifiedToken.Decimals)
	res.TokenAddress = *verifiedToken.ContractAddress
	res.ContractAddress = *verifiedToken.ContractAddress
	res.Chain = *verifiedToken.Chain
	res.LogoSrc = *verifiedToken.LogoSrc1
	fmt.Println("VerifyCustomToken: token details", res,
		"name", res.Name,
		"symbol", res.Symbol,
		"decimals", res.Decimals,
		"token_address", res.TokenAddress)
	return res, nil
}

func (s *Service) SubmitCustomToken(ctx context.Context, req *dto.SubmitCustomTokenRequest) (*dto.SubmitCustomTokenResponse, error) {
	dbCtx := s.walletSvc.DB
	res := &dto.SubmitCustomTokenResponse{Code: utils.ErrorCodeReturnSuccess, Msg: "ok"}

	if req == nil || strings.TrimSpace(req.ContractAddress) == "" || strings.TrimSpace(req.Chain) == "" {
		res.Code = utils.ErrorCodeInvalidInput
		res.Msg = "contract_address and chain are required"
		return res, nil
	}
	if req.Decimals < 0 {
		res.Code = utils.ErrorCodeInvalidInput
		res.Msg = "decimals must be >= 0"
		return res, nil
	}

	chainInternal, _ := ChainNameToInternal(req.Chain)
	chainId, err := ChainNameToId(chainInternal)
	if err != nil {
		res.Code = utils.ErrorCodeUnsupportedChain
		res.Msg = "unsupported chain"
		return res, nil
	}

	// --- FIX: Create canonical address based on chain rules ---
	var canonicalAddress string
	if chainInternal == "Tron" {
		canonicalAddress = strings.TrimSpace(req.ContractAddress) // TRON is case-sensitive
	} else {
		canonicalAddress = strings.ToLower(strings.TrimSpace(req.ContractAddress)) // EVM chains are case-insensitive
	}

	// --- FIX: Use single canonical key ---
	key := cacheKey(chainInternal, canonicalAddress)

	// Prefer cached token built by VerifyCustomToken if available
	var token *db.TokenList
	if v, ok := verifyTokenCache.Load(key); ok {
		if ct, ok2 := v.(*db.TokenList); ok2 {
			token = ct
			verifyTokenCache.Delete(key)
		}
	}

	if token != nil {
		// ensure chain fields align with the submit request
		token.Chain = &chainInternal
		cId := int64(chainId)
		token.ChainID = &cId
		// ensure normalized address
		token.ContractAddress = &canonicalAddress
		// ensure logo_src (full) is set to a non-nil pointer so GORM includes it in INSERT
		if token.LogoSrc1 == nil {
			empty := ""
			token.LogoSrc1 = &empty
		}
		fmt.Println("Logosrc", token.LogoSrc1, "SubmitCustomToken: token details", token)
	}

	// If Token Already Exists and doesn't found in cache
	// --- FIX: Use canonicalAddress for DB check ---
	if err := db.GetToken(ctx, dbCtx, int64(chainId), canonicalAddress); err != nil {
		if errors.Is(err, db.ErrTokenAlreadyExists) {
			res.Code = utils.ErrorCodeAlreadyExists
			res.Msg = "Token already exists, please do not add it again"
			// --- FIX: Use canonicalAddress in log ---
			return res, nil
		}
	}

	if token == nil {
		res.Code = utils.ErrorCodeAddressNotVerified
		res.Msg = "The address has been changed. Please re-verify the token information."
		// --- FIX: Use canonicalAddress in log ---
		return res, nil
	}

	if err := db.CreateOrGetToken(ctx, dbCtx, token); err != nil {
		if errors.Is(err, db.ErrTokenAlreadyExists) {
			res.Code = utils.ErrorCodeAlreadyExists
			res.Msg = "token already exists"
			return res, nil
		}
		res.Code = utils.ErrorCodeReturnError
		res.Msg = err.Error()
		return res, nil
	}
	/*
		// This now correctly holds the canonical address
		tokenAddr := []string{*token.ContractAddress}

		// handle chain-specific logic
		switch chainInternal {
		case "Ethereum":
			// keep existing behavior for Ethereum
			resp, err := w.UniswapV2.GetPairBaseByTokens(tokenAddr)
			if err != nil {
				log.WithError(err).Error("SubmitCustomToken: GetPairBaseByTokens failed for Ethereum")
			} else {
				pairList := uniswap_v2.ConvertPairBaseToDB(resp)
				if len(pairList) > 0 {
					_ = database.CreatPairList(pairList)
					log.WithField("pair_list", pairList).Info("SubmitCustomToken: CreatePairList success for Ethereum")
				}
			}

		case "Tron":
			// --- FIX: Use the canonical address from the token object ---
			tronTokenAddr := token.ContractAddress
			fmt.Println("tronTokenAddr:", tronTokenAddr)
			resp, err := rpc.GetPairBaseByTokensTron(tronTokenAddr)
			if err != nil {
				// --- FIX: Corrected log message typo ---
				log.WithError(err).Error("SubmitCustomToken: GetPairBaseByTokens failed for Tron")
			} else {
				pairList := rpc.ConvertPairBaseToDB_Tron(resp, chainId, tronTokenAddr, "USDT")
				if len(pairList) > 0 {
					fmt.Println("Adding pairlist in db len:", len(pairList), pairList)
					_ = db.CreatPairList(pairList)
					log.WithField("pair_list", pairList).Info("SubmitCustomToken: CreatePairList success for Tron")
				}
			}

		default:
			fmt.Println("chain", chainInternal, "SubmitCustomToken: no DEX handler for this chain")
		}
	*/
	fmt.Println("contract_address", token.ContractAddress, "chain_id", token.ChainID, "SubmitCustomToken: success")
	return res, nil
}
