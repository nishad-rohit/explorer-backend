package wallets

import (
	"context"
	"encoding/json"
	"errors"
	"explorer-backend/internal/chains"
	"explorer-backend/internal/common"
	"explorer-backend/internal/db"
	"explorer-backend/internal/http/handlers/dto"
	pricesvc "explorer-backend/internal/service/tokens"
	"explorer-backend/internal/utils"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/log"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type WalletService struct {
	DB          *gorm.DB
	Prices      *pricesvc.Service
	EthAdapter  chains.ChainAdapter
	TronAdapter chains.ChainAdapter
}

type NativeToken struct {
	Amount string
	Symbol string
}

type SymbolPrices struct {
	EthPrice float64
	TrxPrice float64
}

type CachedTokenBalance struct {
	Balances []chains.TokenBalance
	CachedAt time.Time
}
type CachedNativeTokenBalance struct {
	Balances NativeToken
	CachedAt time.Time
}

type CachedSymbolPrice struct {
	Balances SymbolPrices
	CachedAt time.Time
}

// ---------- TOKEN CACHE ----------
var TokenCache = struct {
	sync.RWMutex
	Data map[string]CachedTokenBalance
}{
	Data: make(map[string]CachedTokenBalance),
}

var NativeTokenCache = struct {
	sync.RWMutex
	Data map[string]CachedNativeTokenBalance
}{
	Data: make(map[string]CachedNativeTokenBalance),
}

var SymbolPriceCache = struct {
	sync.RWMutex
	Data map[string]CachedSymbolPrice
}{
	Data: make(map[string]CachedSymbolPrice),
}

func NewService(db *gorm.DB) *WalletService {
	return &WalletService{DB: db}
}

// // CreateWallet handles the database transaction for creating a wallet and its first address
func (s *WalletService) CreateWallet(params CreateWalletParams) (*db.Wallet, *common.AppError) {
	log.Info("CreateWallet")

	// --- 1. Basic Input Validation (HTTP 400) ---
	if params.WalletID == "" {
		log.Error("walletID cannot be nil")
		return nil, &common.AppError{
			StatusCode: 400,
			Code:       400,
			Message:    "WalletID cannot be empty",
			Err:        errors.New("missing walletID"),
		}
	}

	if params.Label == "" {
		log.Error("wallet label cannot be empty")
		return nil, &common.AppError{
			StatusCode: 400,
			Code:       400,
			Message:    "Wallet label cannot be empty",
			Err:        errors.New("missing label"),
		}
	}

	if len(params.Address) == 0 {
		log.Error("address cannot be empty")
		return nil, &common.AppError{
			StatusCode: 400,
			Code:       400,
			Message:    "Address cannot be empty",
			Err:        errors.New("missing address"),
		}
	}

	if len(params.ChainID) == 0 {
		log.Error("chainID cannot be empty")
		return nil, &common.AppError{
			StatusCode: 400,
			Code:       400,
			Message:    "ChainID cannot be empty",
			Err:        errors.New("missing chainID"),
		}
	}

	var existingWallet db.Wallet

	// We use Preload("Addresses") to ensure the returned wallet has its address list populated
	err := s.DB.Preload("Addresses").Where("wallet_id = ?", params.WalletID).First(&existingWallet).Error

	if err == nil {
		// Wallet found! Return the existing data immediately.
		log.Info("WalletID %s already exists, returning existing record", params.WalletID)
		existingWallet.Label = params.Label
		return &existingWallet, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		// If the error is anything other than "Not Found", it is a real DB connection error
		log.Error("database error checking wallet existence: %v", err)
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    "Internal server error checking wallet",
			Err:        err,
		}
	}

	// If we are here, err is gorm.ErrRecordNotFound, so we create the wallet.

	if len(params.ChainID) != len(params.Address) {
		log.Error("gave proper addresses for each chainID")
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    "gave proper addresses for each chainID",
			Err:        errors.New("gave proper addresses, chainID's and derivation paths"),
		}
	}

	fmt.Printf("wallet: %+v\n", params)

	// --- 3. Start Transaction ---
	tx := s.DB.Begin()
	if tx.Error != nil {
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    "Failed to start database transaction",
			Err:        tx.Error,
		}
	}

	// --- 4. Create Wallet Object ---
	wallet := &db.Wallet{
		WalletID: params.WalletID,
		Label:    params.Label,
	}

	if err := tx.Create(wallet).Error; err != nil {
		tx.Rollback()
		log.Error("failed to create wallet: %v", err)
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    "Failed to create wallet record",
			Err:        err,
		}
	}

	addresses := make([]db.WalletAddress, len(params.Address))

	strToPtr := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}

	for i, addr := range params.Address {
		derivationPath := ""
		indexN := -1
		chainIdStr := params.ChainID[i]

		if len(params.DerivationPath) > i && params.DerivationPath[i] != "" {
			derivationPath = params.DerivationPath[i]
		}

		if len(params.Index) > i && params.Index[i] != nil {
			indexN = *params.Index[i]
		}

		// --- 3a. Chain Validation (HTTP 400) ---
		chainIDInt, err := strconv.ParseInt(chainIdStr, 10, 64)
		if err != nil {
			tx.Rollback()
			return nil, &common.AppError{
				StatusCode: 400,
				Code:       400,
				Message:    "Invalid chain ID format, expected integer",
				Err:        err,
			}
		}

		chainID := common.ChainID(chainIDInt)
		var isValidChain bool

		switch chainID {
		case common.ETHMainnet, common.Sepolia, common.TRONMainnet, common.TRONShasta:
			isValidChain = true
		default:
			isValidChain = false
		}

		if !isValidChain {
			tx.Rollback()
			return nil, &common.AppError{
				StatusCode: 400,
				Code:       400,
				Message:    fmt.Sprintf("Unsupported chain id: %s", params.ChainID),
				Err:        errors.New("unsupported chain"),
			}
		}

		// Generate label with "Account" prefix and zero-padded number
		label := fmt.Sprintf("Account%02d", indexN+1)

		address := &db.WalletAddress{
			WalletID:       params.WalletID,
			ChainID:        chainIdStr,
			IndexN:         indexN,
			Address:        addr,
			DerivationPath: strToPtr(derivationPath),
			AddressHex:     strToPtr(params.AddressHex),
			Label:          label,
		}

		// --- 5. Insert Address ---
		if err := tx.Create(address).Error; err != nil {
			tx.Rollback()
			log.Error("failed to create wallet address: %v", err)
			return nil, &common.AppError{
				StatusCode: 500,
				Code:       500,
				Message:    "Failed to create wallet address record",
				Err:        err,
			}
		}

		addresses[i] = *address
	}

	// --- 6. Commit Transaction ---
	if err := tx.Commit().Error; err != nil {
		tx.Rollback()
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    "Failed to commit wallet transaction",
			Err:        err,
		}
	}

	wallet.Addresses = addresses
	return wallet, nil
}

// GetWallet retrieves a single wallet by its ID, including its associated addresses.
// GetWallet retrieves a single wallet by its ID, including its associated addresses.
func (s *WalletService) GetWallet(ctx context.Context, walletID string) (*dto.WalletResponse, *common.AppError) {
	log.Info("Fetching wallet details", "walletID", walletID)

	// 1. Input validation
	if walletID == "" {
		return nil, &common.AppError{
			StatusCode: 400,
			Code:       400,
			Message:    "WalletID cannot be empty",
			Err:        errors.New("missing walletID"),
		}
	}

	// 2. Fetch wallet from database
	var wallet db.Wallet
	err := s.DB.
		WithContext(ctx).
		Where("wallet_id = ? AND active = true", walletID).
		Preload("Addresses", func(db *gorm.DB) *gorm.DB {
			return db.Where("active = true").Order("index_n ASC")
		}).
		First(&wallet).
		Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, &common.AppError{
				StatusCode: 404,
				Code:       404,
				Message:    fmt.Sprintf("Wallet not found: %s", walletID),
				Err:        err,
			}
		}
		log.Error("Database error retrieving wallet", "walletID", walletID, "error", err)
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    "Failed to retrieve wallet from database",
			Err:        err,
		}
	}

	// 3. Initialize response
	resp := dto.WalletResponse{
		WalletID:       wallet.WalletID,
		Label:          wallet.Label,
		CreatedAt:      wallet.CreatedAt,
		UpdatedAt:      wallet.UpdatedAt,
		SubAccounts:    []*dto.SubAccountGroup{},
		TotalAssetsUSD: strconv.Itoa(0), // Will be updated later
		LatestIndex:    -1,              // Will be updated in the loop
	}

	// 4. Build sub-account groups from addresses (O(N) linear scan)
	for _, addr := range wallet.Addresses {
		// Check if we need to create a new group
		// New group needed if: first item OR IndexN differs from previous group
		isNewGroup := len(resp.SubAccounts) == 0 ||
			resp.SubAccounts[len(resp.SubAccounts)-1].IndexN != addr.IndexN

		if isNewGroup {
			newGroup := &dto.SubAccountGroup{
				IndexN:       addr.IndexN,
				Label:        addr.Label, // Use the label from the address
				Accounts:     []dto.WalletAddressResponse{},
				TotalBalance: 0, // Will be calculated later
			}
			resp.SubAccounts = append(resp.SubAccounts, newGroup)
		}

		// Create address response item
		item := dto.WalletAddressResponse{
			ID:             addr.ID,
			WalletID:       addr.WalletID,
			ChainID:        addr.ChainID,
			IndexN:         addr.IndexN,
			Address:        addr.Address,
			DerivationPath: addr.DerivationPath,
			AddressHex:     addr.AddressHex,
			CreatedAt:      addr.CreatedAt,
			UpdatedAt:      addr.UpdatedAt,
			Balance:        0, // Will be populated from assets
			Label:          addr.Label,
			Active:         addr.Active,
		}

		// Append to the current (last) group
		lastIndex := len(resp.SubAccounts) - 1
		resp.SubAccounts[lastIndex].Accounts = append(
			resp.SubAccounts[lastIndex].Accounts,
			item,
		)

		// Track the latest index
		if addr.IndexN > resp.LatestIndex {
			resp.LatestIndex = addr.IndexN
		}
	}

	// 5. Fetch and apply balance information
	assets, err := s.GetAllCurrentAssets(ctx, wallet.WalletID, "USD", "", "", "")
	if err != nil {
		// Log error but continue - return wallet structure without balances
		log.Error("Failed to fetch assets for wallet", "walletID", walletID, "error", err)
	} else if assets != nil {
		// Set total assets
		resp.TotalAssetsUSD = assets.TotalAssetsUSD

		// A. Build balance lookup map (address -> total USD value)
		balanceMap := make(map[string]float64, len(assets.Addresses))
		for _, addrAsset := range assets.Addresses {
			// Normalize address to lowercase for case-insensitive matching
			balanceMap[strings.ToLower(addrAsset.Address)] = addrAsset.TotalUSD
		}

		// B. Apply balances to each account in response
		for _, group := range resp.SubAccounts {
			for i := range group.Accounts {
				targetAddr := strings.ToLower(group.Accounts[i].Address)
				if balance, exists := balanceMap[targetAddr]; exists {
					group.Accounts[i].Balance = balance
				}
			}

			// C. Calculate total balance for this sub-account group
			totalGroupBalance := 0.0
			for _, acc := range group.Accounts {
				totalGroupBalance += acc.Balance
			}
			group.TotalBalance = totalGroupBalance
		}
	}

	return &resp, nil
}

// UpdateWalletLabel updates a wallet's label.'
func (s *WalletService) UpdateWalletLabel(walletID string, newLabel string) (*db.Wallet, *common.AppError) {
	if newLabel == "" {
		return nil, &common.AppError{
			StatusCode: 400,
			Code:       400,
			Message:    "Label cannot be empty",
		}
	}

	// 1. Check if wallet exists (We use Count to avoid scanning the dates)
	var count int64
	if err := s.DB.Model(&db.Wallet{}).Where("wallet_id = ? AND active = true ", walletID).Count(&count).Error; err != nil {
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    fmt.Sprintf("Failed to check wallet existence: %s", walletID),
		}
	}
	if count == 0 {
		return nil, &common.AppError{
			StatusCode: 404,
			Code:       404,
			Message:    fmt.Sprintf("Wallet not found: %s", walletID),
		}
	}

	// 2. Update ONLY the label.
	// We DO NOT use Save() because we don't have the full object loaded properly.
	// This avoids overwriting CreatedAt with empty values.
	err := s.DB.Model(&db.Wallet{}).Where("wallet_id = ? AND active = true ", walletID).Update("label", newLabel).Error
	if err != nil {
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    fmt.Sprintf("Failed to update wallet label: %s", walletID),
		}
	}

	// 3. Fetch the updated wallet to return it (Ignoring dates to prevent error)
	var wallet db.Wallet
	err = s.DB.
		Preload("Addresses", func(db *gorm.DB) *gorm.DB {
			return db.Omit("CreatedAt", "UpdatedAt") // Ignore dates in Address
		}).
		Omit("CreatedAt", "UpdatedAt"). // Ignore dates in Wallet
		First(&wallet, "wallet_id = ?", walletID).
		Error

	if err != nil {
		return nil, &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    fmt.Sprintf("Failed to get updated wallet: %s", walletID),
		}
	}

	return &wallet, nil
}

func (s *WalletService) UpdateSubAccountLabels(ctx context.Context, walletID string, subs []dto.SubAccountUpdate) *common.AppError {

	tx := s.DB.WithContext(ctx).Begin()
	if tx.Error != nil {
		return &common.AppError{StatusCode: 500, Code: 500, Message: "Failed to start transaction", Err: tx.Error}
	}

	for _, sub := range subs {

		if strings.TrimSpace(sub.Label) == "" {
			tx.Rollback()
			return &common.AppError{StatusCode: 400, Code: 400, Message: "Label cannot be empty"}
		}

		fmt.Println("Updating sub account", walletID, "index_n =", sub.ID)

		result := tx.Model(&db.WalletAddress{}).
			Where("TRIM(wallet_id) = ?", walletID). // FIX CHAR padding issue
			Where("index_n = ?", sub.ID).           // Use index NOT id
			Where("active = ?", true).
			Update("label", sub.Label)

		if result.Error != nil {
			tx.Rollback()
			return &common.AppError{
				StatusCode: 500,
				Code:       500,
				Message:    fmt.Sprintf("Failed to update label for index %d", sub.ID),
				Err:        result.Error,
			}
		}

		if result.RowsAffected == 0 {
			tx.Rollback()
			return &common.AppError{
				StatusCode: 404,
				Code:       404,
				Message:    fmt.Sprintf("No active sub-account found for wallet %s at index %d", walletID, sub.ID),
			}
		}
	}

	if err := tx.Commit().Error; err != nil {
		return &common.AppError{StatusCode: 500, Code: 500, Message: "Failed to commit transaction", Err: err}
	}

	return nil
}

// DeleteWallet deletes a wallet and all its associated addresses.
func (s *WalletService) DeleteWallet(walletID string, subAccounts []dto.SubAccountID) error {

	// ---------------------------------------
	// 1️⃣ Determine final walletID to use
	// ---------------------------------------
	finalWalletID := strings.TrimSpace(walletID)

	if len(subAccounts) > 0 {
		// If subAccount wallet_id is provided → override
		if strings.TrimSpace(subAccounts[0].WalletID) != "" {
			finalWalletID = strings.TrimSpace(subAccounts[0].WalletID)
		}
	}

	// ---------------------------------------
	// 2️⃣ Deactivate selected wallet addresses
	// ---------------------------------------
	if len(subAccounts) > 0 {

		var indexes []int

		for _, sa := range subAccounts {
			// Allow index_n = 0 also
			indexes = append(indexes, sa.ID)
		}

		if len(indexes) > 0 {
			if err := s.DB.Model(&db.WalletAddress{}).
				Where("wallet_id = ?", finalWalletID).
				Where("index_n IN ?", indexes).
				Update("active", false).Error; err != nil {

				return &common.AppError{
					StatusCode: 500,
					Code:       500,
					Message:    "Failed to deactivate wallet sub-accounts",
					Err:        err,
				}
			}
		}
	}

	// ---------------------------------------
	// 3️⃣ Auto-deactivate wallet if no active addresses remain
	// ---------------------------------------
	var activeCount int64
	if err := s.DB.Model(&db.WalletAddress{}).
		Where("wallet_id = ? AND active = true", finalWalletID).
		Count(&activeCount).Error; err != nil {

		return &common.AppError{
			StatusCode: 500,
			Code:       500,
			Message:    "Failed to count active wallet addresses",
			Err:        err,
		}
	}

	if activeCount == 0 {
		// No active addresses → deactivate wallet
		if err := s.DB.Model(&db.Wallet{}).
			Where("wallet_id = ?", finalWalletID).
			Update("active", false).Error; err != nil {

			return &common.AppError{
				StatusCode: 500,
				Code:       500,
				Message:    "Failed to auto-deactivate wallet",
				Err:        err,
			}
		}
	}

	return nil
}

// GetWalletAddressTbData retrieves a single wallet by its ID, including its associated addresses.
func (s *WalletService) GetWalletAddressTbData(walletID uuid.UUID) (*db.Wallet, error) {
	var wallet db.Wallet

	// Find the wallet by its primary key (WalletID) and Preload its Addresses.
	// Preload("Addresses") tells GORM to run a second query to fetch all
	// WalletAddress records matching this wallet's ID.
	err := s.DB.Preload("Addresses").First(&wallet, "wallet_id = ?", walletID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("wallet not found: %s", walletID)
		}
		return nil, fmt.Errorf("database error: %w", err)
	}

	return &wallet, nil
}

// GetAllWalletAddresses retrieves all WalletAddress entries for a given walletID.
func (s *WalletService) GetAllWalletAddresses(walletID string) ([]db.WalletAddress, error) {
	var addresses []db.WalletAddress

	err := s.DB.Where("wallet_id = ?", walletID).
		Order("index_n ASC"). // optional: order by index
		Find(&addresses).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Return empty slice if no addresses exist
			return []db.WalletAddress{}, nil
		}
		return nil, fmt.Errorf("database error: %w", err)
	}

	return addresses, nil
}

// GetLastWalletAddressIndex retrieves the last WalletAddress for a given walletID
// and returns its IndexN. Returns -1 if no addresses exist yet.
func (s *WalletService) GetLastWalletAddressIndex(walletID string) (int, error) {
	var index int

	err := s.DB.
		Table("wallet_addresses").
		Where("wallet_id = ?", walletID).
		Order("index_n DESC").
		Limit(1).
		Pluck("index_n", &index).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return -1, nil
		}
		return -1, fmt.Errorf("database error: %w", err)
	}

	var lastAddr db.WalletAddress

	// Find the last added address for this walletID, ordered by IndexN descending
	err = s.DB.Table("wallet_addresses").
		Where("wallet_id = ?", walletID).
		Order("index_n DESC").
		First(&lastAddr).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// No addresses exist yet
			return -1, nil
		}
		return -1, fmt.Errorf("database error: %w", err)
	}
	fmt.Println("lastAddr: ", lastAddr)

	return index, nil
}

// CreateWalletAddress creates a new WalletAddress entry for a wallet.
func (s *WalletService) CreateWalletAddress(
	ctx context.Context,
	walletID string,
	walletAddrReq dto.CreateWalletAddressRequest,
) (*db.WalletAddress, *common.AppError) {

	now := time.Now()

	// ---------------------------------------------------------
	// STEP 0 — Check if same ADDRESS exists for this wallet+chain
	// ---------------------------------------------------------
	var existing db.WalletAddress
	err := s.DB.WithContext(ctx).
		Where("wallet_id = ? AND chain_id = ? AND address = ?", walletID, walletAddrReq.ChainID, walletAddrReq.Address).
		First(&existing).Error

	if err == nil {
		// Address already exists in DB
		if !existing.Active {
			// CASE A: Address exists but inactive → REACTIVATE + UPDATE INDEX

			updateData := map[string]interface{}{
				"index_n":    walletAddrReq.Index,
				"active":     true,
				"updated_at": now,
			}

			if err := s.DB.WithContext(ctx).
				Model(&db.WalletAddress{}).
				Where("id = ?", existing.ID).
				Updates(updateData).
				Error; err != nil {
				return nil, &common.AppError{
					StatusCode: http.StatusInternalServerError,
					Code:       utils.ErrorCodeDBError,
					Message:    "Failed to reactivate existing address",
					Err:        err,
				}
			}

			// Reload updated row
			s.DB.WithContext(ctx).First(&existing, existing.ID)
			return &existing, nil
		}

		// CASE B: Address exists AND active
		return nil, &common.AppError{
			StatusCode: 400,
			Code:       400,
			Message:    "Address already exists and active",
		}
	}

	// ---------------------------------------------------------
	// STEP 1 — Determine Label based on index group
	// ---------------------------------------------------------
	var finalLabel string
	var existingGroup db.WalletAddress

	groupErr := s.DB.WithContext(ctx).
		Select("label").
		Where("wallet_id = ? AND index_n = ?", walletID, walletAddrReq.Index).
		First(&existingGroup).Error

	if groupErr == nil {
		finalLabel = existingGroup.Label
	} else {
		finalLabel = fmt.Sprintf("Account%02d", walletAddrReq.Index+1)
	}

	// ---------------------------------------------------------
	// STEP 2 — Normal CREATE
	// ---------------------------------------------------------
	newAddr := db.WalletAddress{
		WalletID:       walletID,
		ChainID:        walletAddrReq.ChainID,
		IndexN:         walletAddrReq.Index,
		Label:          finalLabel,
		Address:        walletAddrReq.Address,
		DerivationPath: walletAddrReq.DerivationPath,
		AddressHex:     walletAddrReq.AddressHex,
		Active:         true,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	if err := s.DB.WithContext(ctx).Create(&newAddr).Error; err != nil {
		return nil, &common.AppError{
			StatusCode: http.StatusInternalServerError,
			Code:       utils.ErrorCodeDBError,
			Message:    "WalletAddress Creation DB failed",
			Err:        err,
		}
	}

	return &newAddr, nil
}

/*
// GetAllCurrentAssets returns all native assets and ERC-20/TRC-20 tokens
func (s *WalletService) GetAllCurrentAssets(ctx context.Context, walletID string, vs string, chainFilter string, addressFilter string, tokenAddress string) (*AllAssetsResponse, error) {
	fmt.Printf("GetAllCurrentAssets called addr: %s\n", addressFilter)

	// helper to format USD numbers without scientific notation
	formatUSD := func(v float64) string {
		s := strconv.FormatFloat(v, 'f', 18, 64)
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
		if s == "" || s == "-0" {
			return "0"
		}
		return s
	}
	formatUSD := func(v float64) string {
		// Convert float64 to big.Float
		f := new(big.Float).SetPrec(256).SetFloat64(v)

		// Convert big.Float to string with 18 decimals
		s := f.Text('f', 18)
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
		if s == "" || s == "-0" {
			return "0"
		}
		return s
	}
		parseUSD := func(sv string) float64 {
			f, _ := strconv.ParseFloat(strings.TrimSpace(sv), 64)
			return f
		}
	parseUSD := func(sv string) float64 {
		if sv == "" {
			return 0
		}
		f, _, err := big.ParseFloat(strings.TrimSpace(sv), 10, 256, big.ToNearestEven)
		if err != nil || f == nil {
			return 0
		}
		v, _ := f.Float64() // convert to float64 once
		return v
	}
	formatBig := func(f *big.Float) string {
		s := f.Text('f', 18)
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
		if s == "" {
			return "0"
		}
		return s
	}

	addrs, err := s.GetAllWalletAddresses(walletID)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return &AllAssetsResponse{
			Addresses:      []AddressAsset{},
			TotalAssetsUSD: "0",
			Tokens:         []TokenSummary{},
		}, nil
	}

	// --- Filter: Multi-Address & Chain ---
	cf := strings.TrimSpace(chainFilter)
	allowedAddrs := make(map[string]bool)
	rawAf := strings.TrimSpace(addressFilter)
	if rawAf != "" {
		parts := strings.Split(rawAf, ",")
		for _, p := range parts {
			clean := strings.ToLower(strings.TrimSpace(p))
			if clean != "" {
				allowedAddrs[clean] = true
			}
		}
	}

	// Apply Filters
	if cf != "" || len(allowedAddrs) > 0 {
		filtered := make([]db.WalletAddress, 0, len(addrs))
		for _, a := range addrs {
			chainIn := strings.TrimSpace(a.ChainID)
			addrIn := strings.TrimSpace(a.Address)

			// Chain Filter
			if cf != "" && !strings.EqualFold(chainIn, cf) {
				continue
			}
			// Address Filter
			if len(allowedAddrs) > 0 {
				if !allowedAddrs[strings.ToLower(addrIn)] {
					continue
				}
			}
			filtered = append(filtered, a)
		}
		addrs = filtered
	}

	if len(addrs) == 0 {
		return &AllAssetsResponse{
			Addresses:      []AddressAsset{},
			TotalAssetsUSD: "0",
			Tokens:         []TokenSummary{},
		}, nil
	}

	// --- PRE-FETCH PRICES (Optimization) ---
	// Fetch ETH and TRX prices once globally to use with Native Balances
	ethPrice := 0.0
	trxPrice := 0.0
	if s.Prices != nil {
		list := []string{"ETH", "TRX"}
		key := walletID
		if m, err := s.Prices.GetSymbolPrices(list, vs); err == nil {
			if p, ok := m["ETH"]; ok && !math.IsNaN(p) && !math.IsInf(p, 0) {
				ethPrice = p
			}
			if p, ok := m["TRX"]; ok && !math.IsNaN(p) && !math.IsInf(p, 0) {
				trxPrice = p
			}

			//Updating Cache
			symbolPrice := SymbolPrices{EthPrice: ethPrice, TrxPrice: trxPrice}
			SymbolPriceCache.Lock()
			SymbolPriceCache.Data[key] = CachedSymbolPrice{
				Balances: symbolPrice,
				CachedAt: time.Now(),
			}
			SymbolPriceCache.Unlock()
		} else {
			// Loading from Cache
			SymbolPriceCache.RLock()
			cached, ok := SymbolPriceCache.Data[key]
			SymbolPriceCache.RUnlock()
			if ok && time.Since(cached.CachedAt) < 300*time.Second {
				symbolPrice := cached.Balances
				ethPrice = symbolPrice.EthPrice
				trxPrice = symbolPrice.TrxPrice
			}
		}
	}

	// --- Concurrency Setup ---
	assets := make([]AssetInfo, 0, len(addrs)*4)
	var wg sync.WaitGroup
	var mu sync.Mutex

	// Adapters
	ethBal, _ := s.EthAdapter.(chains.ChainAdapter)
	tronBal, _ := s.TronAdapter.(chains.ChainAdapter)

	// --- Concurrent Loop ---
	for _, a := range addrs {
		wg.Add(1)

		go func(addrItem db.WalletAddress) {
			defer wg.Done()

			chainID := strings.TrimSpace(addrItem.ChainID)
			addr := strings.TrimSpace(addrItem.Address)
			key := walletID + ":" + chainID + ":" + addr

			// Local slice for thread safety
			var localAssets []AssetInfo

			switch chainID {
			case "1", "11155111":
				// 1. ETH Native
				if ethBal != nil {
					amount, symbol, _, bErr := ethBal.GetNativeBalance(ctx, addr)
					if bErr != nil || amount == "" {
						amount = "0"
						symbol = "ETH"
					}

					// Cache Fallback Logic
					if bErr != nil || amount == "" || symbol == "" {
						NativeTokenCache.RLock()
						cached, ok := NativeTokenCache.Data[key]
						NativeTokenCache.RUnlock()
						if ok && time.Since(cached.CachedAt) < 300*time.Second {
							amount = cached.Balances.Amount
							symbol = cached.Balances.Symbol
						}
					} else {
						// Update Cache
						nativeToken := NativeToken{Amount: amount, Symbol: symbol}
						NativeTokenCache.Lock()
						NativeTokenCache.Data[key] = CachedNativeTokenBalance{
							Balances: nativeToken,
							CachedAt: time.Now(),
						}
						NativeTokenCache.Unlock()
					}

					// Include USD price/value for native ETH
					balF, _ := strconv.ParseFloat(amount, 64)
					localAssets = append(localAssets, AssetInfo{
						Address:            addr,
						Chain:              "ethereum",
						ChainID:            chainID,
						Token:              symbol,
						Balance:            amount,
						Price:              formatUSD(ethPrice),
						TokenAddress:       "ETH",
						ValueUSD:           formatUSD(balF * ethPrice),
						Logo:               "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
						ChainLogo:          "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
						PricePercentChange: "0", // Removed random for safety
						Decimals:           "18",
					})
				} else {
					localAssets = append(localAssets, AssetInfo{
						Address: addr, Chain: "ethereum", ChainID: chainID, Token: "ETH", Balance: "0",
						Logo:      "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
						ChainLogo: "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
					})
				}

				// 2. ETH Tokens
				if ethBal != nil {
					tkns, err := ethBal.GetTokenBalances(ctx, addr)
					useCache := err != nil || len(tkns) == 0

					if useCache {
						TokenCache.RLock()
						cached, ok := TokenCache.Data[key]
						TokenCache.RUnlock()
						if ok && time.Since(cached.CachedAt) < 300*time.Second {
							tkns = cached.Balances
						}
					} else {
						TokenCache.Lock()
						TokenCache.Data[key] = CachedTokenBalance{Balances: tkns, CachedAt: time.Now()}
						TokenCache.Unlock()
					}

					for _, tb := range tkns {
						localAssets = append(localAssets, AssetInfo{
							Address:            tb.Address,
							Chain:              tb.Chain,
							ChainID:            tb.ChainID,
							Token:              tb.Token,
							TokenAddress:       tb.TokenAddress,
							Balance:            tb.Balance,
							Price:              formatUSD(tb.PriceUSD),
							ValueUSD:           formatUSD(tb.AmountUSD),
							Logo:               tb.Logo,
							ChainLogo:          "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
							PricePercentChange: "0",
							Decimals:           tb.TokenDecimals,
						})
					}
				}

			case "tron", "tron-mainnet", "195", "65":
				// 1. Tron Native (Fast RPC)
				if tronBal != nil {
					amount, _, _, bErr := tronBal.GetNativeBalance(ctx, addr)

					if bErr != nil || amount == "" {
						// Fallback logic could go here, or just assume 0
						amount = "0"
					}

					balF, _ := strconv.ParseFloat(amount, 64)

					// Add Native TRX (Calculated with global price)
					localAssets = append(localAssets, AssetInfo{
						Address:            addr,
						Chain:              "tron",
						ChainID:            chainID,
						Token:              "TRX",
						TokenAddress:       "TRX",
						Balance:            amount,
						Price:              formatUSD(trxPrice),
						ValueUSD:           formatUSD(balF * trxPrice),
						Logo:               "https://static.tronscan.org/production/logo/trx.png",
						ChainLogo:          "https://static.tronscan.org/production/logo/trx.png",
						PricePercentChange: "0",
						Decimals:           "6",
					})

					// 2. Tron Tokens (Scan API)
					tkns, err := tronBal.GetTokenBalances(ctx, addr)

					if err != nil || len(tkns) == 0 {
						TokenCache.RLock()
						cached, ok := TokenCache.Data[key]
						TokenCache.RUnlock()
						if ok && time.Since(cached.CachedAt) < 300*time.Second {
							tkns = cached.Balances
						}
					} else {
						TokenCache.Lock()
						TokenCache.Data[key] = CachedTokenBalance{
							Balances: tkns,
							CachedAt: time.Now(),
						}
						TokenCache.Unlock()
					}

					for _, tb := range tkns {
						// CRITICAL: FILTER OUT SLOW TRX FROM SCAN API
						if strings.EqualFold(tb.Token, "TRX") || tb.IsNative || strings.Contains(strings.ToLower(tb.Token), "gas") {
							continue
						}

						localAssets = append(localAssets, AssetInfo{
							Address:            tb.Address,
							Chain:              tb.Chain,
							ChainID:            tb.ChainID,
							Token:              tb.Token,
							TokenAddress:       tb.TokenAddress,
							Balance:            tb.Balance,
							Price:              formatUSD(tb.PriceUSD),
							ValueUSD:           formatUSD(tb.AmountUSD),
							Logo:               tb.Logo,
							ChainLogo:          "https://static.tronscan.org/production/logo/trx.png",
							PricePercentChange: "0",
							Decimals:           tb.TokenDecimals,
						})
					}
				} else {
					localAssets = append(localAssets, AssetInfo{Address: addr, Chain: "tron", ChainID: chainID, Token: "TRX", Balance: "0"})
				}

			default:
				localAssets = append(localAssets, AssetInfo{Address: addr, Chain: chainID, ChainID: chainID, Token: "UNKNOWN", Balance: "0"})
			}

			// Safe write to main list
			if len(localAssets) > 0 {
				mu.Lock()
				assets = append(assets, localAssets...)
				mu.Unlock()
			}
		}(a)
	}

	// Wait for all goroutines to finish
	wg.Wait()

	// --- Build nested response ---
	// 1) Group by address
	addrMap := map[string]*AddressAsset{}
	//totalUSD := 0.0
	totalUSD := new(big.Float).SetPrec(256)

	// Optional tokenAddress filtering
	ta := strings.TrimSpace(tokenAddress)
	if ta != "" {
		lower := strings.ToLower(ta)
		filtered := make([]AssetInfo, 0, len(assets))
		for _, it := range assets {
			// Check TokenAddress OR Token Symbol
			if strings.ToLower(strings.TrimSpace(it.TokenAddress)) == lower || strings.ToLower(strings.TrimSpace(it.Token)) == lower {
				filtered = append(filtered, it)
			}
		}
		assets = filtered
	}

	for _, it := range assets {
		aa := addrMap[it.Address]
		if aa == nil {
			aa = &AddressAsset{Address: it.Address, Chain: it.Chain, ChainID: it.ChainID}
			addrMap[it.Address] = aa
		}
		aa.Items = append(aa.Items, it)
		aa.TotalUSD += parseUSD(it.ValueUSD)
		//totalUSD += parseUSD(it.ValueUSD)
		v, _, _ := big.ParseFloat(it.ValueUSD, 10, 256, big.ToZero)
		totalUSD.Add(totalUSD, v)

	}
	addresses := make([]AddressAsset, 0, len(addrMap))
	for _, v := range addrMap {
		addresses = append(addresses, *v)
	}
	sort.Slice(addresses, func(i, j int) bool { return addresses[i].Address < addresses[j].Address })

	// 2) Token summary across all addresses
	type agg struct {
		Name               string
		Symbol             string
		TokenAddress       string
		ChainID            string
		Address            string
		Logo               string
		Balance            *big.Float
		AmountUSD          float64
		ChainLogo          string
		PricePercentChange float64
		TokenPriceInUSD    float64
		Decimals           string
	}
	tokAgg := map[string]*agg{}
	mkKey := func(tkn, addr string) string {
		if addr != "" && addr != "TRX" && addr != "ETH" && addr != "TRON" {
			return "contract:" + strings.ToLower(addr)
		}
		return "symbol:" + strings.ToUpper(strings.TrimSpace(tkn))
	}

	for _, it := range assets {
		key := mkKey(it.Token, it.TokenAddress)
		a := tokAgg[key]
		p := parseUSD(it.Price)
		pc := parseUSD(it.PricePercentChange)
		if a == nil {
			a = &agg{
				Symbol:             it.Token,
				ChainID:            it.ChainID,
				Address:            it.Address,
				TokenAddress:       it.TokenAddress,
				Balance:            new(big.Float).SetPrec(256),
				Logo:               it.Logo,
				AmountUSD:          0,
				PricePercentChange: pc,
				TokenPriceInUSD:    p,
				ChainLogo:          it.ChainLogo,
				Decimals:           it.Decimals,
			}
			tokAgg[key] = a
		}
		if bf, ok := new(big.Float).SetPrec(256).SetString(it.Balance); ok {
			a.Balance.Add(a.Balance, bf)
		}
		// update token price if we have a better (non-zero) price
		if (a.TokenPriceInUSD == 0 && p > 0) || (p > 0 && p != a.TokenPriceInUSD) {
			a.TokenPriceInUSD = p
		}
		a.AmountUSD += parseUSD(it.ValueUSD)
	}

	// 4) Build token summaries
	tokens := make([]TokenSummary, 0, len(tokAgg))
	for _, a := range tokAgg {
		balStr := func(f *big.Float) string {
			if f == nil {
				return "0"
			}
			var rat big.Rat
			f.Rat(&rat)
			s := rat.FloatString(18)
			s = strings.TrimRight(s, "0")
			s = strings.TrimRight(s, ".")
			if s == "" {
				s = "0"
			}
			return s
		}(a.Balance)

		tokens = append(tokens, TokenSummary{
			Name:               a.Name,
			Symbol:             a.Symbol,
			ChainID:            a.ChainID,
			Address:            a.Address,
			TokenAddress:       a.TokenAddress,
			Logo:               a.Logo,
			Balance:            balStr,
			AmountUSD:          formatUSD(a.AmountUSD),
			PricePercentChange: formatUSD(a.PricePercentChange),
			TokenPriceInUSD:    formatUSD(a.TokenPriceInUSD),
			ChainLogo:          a.ChainLogo,
			Decimals:           a.Decimals,
			AmountUSDRaw:       a.AmountUSD,
		})
	}
	// deterministic order: by AmountUSD desc then Symbol
	sort.Slice(tokens, func(i, j int) bool {
		if math.Abs(tokens[i].AmountUSDRaw-tokens[j].AmountUSDRaw) > 1e-9 {
			return tokens[i].AmountUSDRaw > tokens[j].AmountUSDRaw
		}
		return strings.ToUpper(tokens[i].Symbol) < strings.ToUpper(tokens[j].Symbol)
	})

	totalAssetsPercentage := "0" // Mock or calc if you have 24h data
	// --- Compute USD amount of percentage change
	//percVal := parseUSD(totalAssetsPercentage)
	//percentageAmount := totalUSD * (percVal / 100)
	//percentageAmountStr := formatUSD(percentageAmount)

	percValFloat := parseUSD(totalAssetsPercentage)
	percValBig := new(big.Float).SetPrec(256).SetFloat64(percValFloat)
	hundred := new(big.Float).SetFloat64(100)

	percentageAmountBig := new(big.Float).Quo(percValBig, hundred)
	percentageAmountBig.Mul(percentageAmountBig, totalUSD)

	percentageAmountStr := formatBig(percentageAmountBig)

	resp := &AllAssetsResponse{
		Addresses: addresses,
		//TotalAssetsUSD:              formatUSD(totalUSD),
		TotalAssetsUSD:              formatBig(totalUSD),
		TotalAssetsPercentage:       totalAssetsPercentage,
		Tokens:                      tokens,
		TotalAssetsPercentageAmount: percentageAmountStr,
	}
	return resp, nil
}
*/

// GetAllCurrentAssets returns all native assets and ERC-20/TRC-20 tokens
func (s *WalletService) GetAllCurrentAssets(ctx context.Context, walletID string, vs string, chainFilter string, addressFilter string, tokenAddress string) (*AllAssetsResponse, error) {
	fmt.Printf("GetAllCurrentAssets called addr: %s\n", addressFilter)

	// Helpers: high-precision parse/format
	parseBig := func(sv string) *big.Float {
		if strings.TrimSpace(sv) == "" {
			return new(big.Float).SetPrec(256).SetFloat64(0)
		}
		f, _, err := big.ParseFloat(strings.TrimSpace(sv), 10, 256, big.ToNearestEven)
		if err != nil || f == nil {
			return new(big.Float).SetPrec(256).SetFloat64(0)
		}
		return f
	}

	formatBig := func(f *big.Float) string {
		if f == nil {
			return "0"
		}
		// text with 18 decimal places, trim trailing zeros
		s := f.Text('f', 18)
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
		if s == "" || s == "-0" {
			return "0"
		}
		return s
	}

	// convert float64 -> *big.Float safely
	fromFloat64 := func(v float64) *big.Float {
		return new(big.Float).SetPrec(256).SetFloat64(v)
	}

	// safe float64 extraction from big.Float
	toFloat64 := func(f *big.Float) float64 {
		if f == nil {
			return 0
		}
		v, _ := f.Float64()
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0
		}
		return v
	}

	addrs, err := s.GetAllWalletAddresses(walletID)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return &AllAssetsResponse{
			Addresses:      []AddressAsset{},
			TotalAssetsUSD: "0",
			Tokens:         []TokenSummary{},
		}, nil
	}

	// --- Filter: Multi-Address & Chain ---
	cf := strings.TrimSpace(chainFilter)
	allowedAddrs := make(map[string]bool)
	rawAf := strings.TrimSpace(addressFilter)
	if rawAf != "" {
		parts := strings.Split(rawAf, ",")
		for _, p := range parts {
			clean := strings.ToLower(strings.TrimSpace(p))
			if clean != "" {
				allowedAddrs[clean] = true
			}
		}
	}

	// Apply Filters
	if cf != "" || len(allowedAddrs) > 0 {
		filtered := make([]db.WalletAddress, 0, len(addrs))
		for _, a := range addrs {
			chainIn := strings.TrimSpace(a.ChainID)
			addrIn := strings.TrimSpace(a.Address)

			// Chain Filter
			if cf != "" && !strings.EqualFold(chainIn, cf) {
				continue
			}
			// Address Filter
			if len(allowedAddrs) > 0 {
				if !allowedAddrs[strings.ToLower(addrIn)] {
					continue
				}
			}
			filtered = append(filtered, a)
		}
		addrs = filtered
	}

	if len(addrs) == 0 {
		return &AllAssetsResponse{
			Addresses:      []AddressAsset{},
			TotalAssetsUSD: "0",
			Tokens:         []TokenSummary{},
		}, nil
	}

	// --- PRE-FETCH PRICES (Optimization) ---
	// We'll keep float64 prices as returned by s.Prices but also keep big.Float copies
	ethPriceF := 0.0
	trxPriceF := 0.0
	if s.Prices != nil {
		list := []string{"ETH", "TRX"}
		key := walletID
		if m, err := s.Prices.GetSymbolPrices(list, vs); err == nil {
			if p, ok := m["ETH"]; ok && !math.IsNaN(p) && !math.IsInf(p, 0) {
				ethPriceF = p
			}
			if p, ok := m["TRX"]; ok && !math.IsNaN(p) && !math.IsInf(p, 0) {
				trxPriceF = p
			}

			//Updating Cache (unchanged)
			symbolPrice := SymbolPrices{EthPrice: ethPriceF, TrxPrice: trxPriceF}
			SymbolPriceCache.Lock()
			SymbolPriceCache.Data[key] = CachedSymbolPrice{
				Balances: symbolPrice,
				CachedAt: time.Now(),
			}
			SymbolPriceCache.Unlock()
		} else {
			// Loading from Cache
			SymbolPriceCache.RLock()
			cached, ok := SymbolPriceCache.Data[key]
			SymbolPriceCache.RUnlock()
			if ok && time.Since(cached.CachedAt) < 300*time.Second {
				symbolPrice := cached.Balances
				ethPriceF = symbolPrice.EthPrice
				trxPriceF = symbolPrice.TrxPrice
			}
		}
	}
	ethPrice := fromFloat64(ethPriceF)
	trxPrice := fromFloat64(trxPriceF)

	// --- Concurrency Setup ---
	assets := make([]AssetInfo, 0, len(addrs)*4)
	var wg sync.WaitGroup
	var mu sync.Mutex

	// Adapters (unchanged)
	ethBal, _ := s.EthAdapter.(chains.ChainAdapter)
	tronBal, _ := s.TronAdapter.(chains.ChainAdapter)

	// --- Concurrent Loop ---
	for _, a := range addrs {
		wg.Add(1)

		go func(addrItem db.WalletAddress) {
			defer wg.Done()

			chainID := strings.TrimSpace(addrItem.ChainID)
			addr := strings.TrimSpace(addrItem.Address)
			key := walletID + ":" + chainID + ":" + addr

			// Local slice for thread safety
			var localAssets []AssetInfo

			switch chainID {
			case "1", "11155111":
				// 1. ETH Native
				if ethBal != nil {
					amount, symbol, _, bErr := ethBal.GetNativeBalance(ctx, addr)
					if bErr != nil || amount == "" {
						amount = "0"
						symbol = "ETH"
					}

					// Cache Fallback Logic
					if bErr != nil || amount == "" || symbol == "" {
						NativeTokenCache.RLock()
						cached, ok := NativeTokenCache.Data[key]
						NativeTokenCache.RUnlock()
						if ok && time.Since(cached.CachedAt) < 300*time.Second {
							amount = cached.Balances.Amount
							symbol = cached.Balances.Symbol
						}
					} else {
						// Update Cache
						nativeToken := NativeToken{Amount: amount, Symbol: symbol}
						NativeTokenCache.Lock()
						NativeTokenCache.Data[key] = CachedNativeTokenBalance{
							Balances: nativeToken,
							CachedAt: time.Now(),
						}
						NativeTokenCache.Unlock()
					}

					// Compute USD value using big.Float
					balBig := parseBig(amount) // balance as big.Float
					valueUSDBig := new(big.Float).SetPrec(256).Mul(balBig, ethPrice)

					localAssets = append(localAssets, AssetInfo{
						Address:            addr,
						Chain:              "ethereum",
						ChainID:            chainID,
						Token:              symbol,
						Balance:            formatBig(balBig),
						Price:              formatBig(ethPrice),
						TokenAddress:       "ETH",
						ValueUSD:           formatBig(valueUSDBig),
						Logo:               "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
						ChainLogo:          "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
						PricePercentChange: "0",
						Decimals:           "18",
					})
				} else {
					localAssets = append(localAssets, AssetInfo{
						Address: addr, Chain: "ethereum", ChainID: chainID, Token: "ETH", Balance: "0",
						Logo:      "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
						ChainLogo: "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
					})
				}

				// 2. ETH Tokens
				if ethBal != nil {
					tkns, err := ethBal.GetTokenBalances(ctx, addr)
					useCache := err != nil || len(tkns) == 0

					if useCache {
						TokenCache.RLock()
						cached, ok := TokenCache.Data[key]
						TokenCache.RUnlock()
						if ok && time.Since(cached.CachedAt) < 300*time.Second {
							tkns = cached.Balances
						}
					} else {
						TokenCache.Lock()
						TokenCache.Data[key] = CachedTokenBalance{Balances: tkns, CachedAt: time.Now()}
						TokenCache.Unlock()
					}

					for _, tb := range tkns {
						// tb.Balance (string), tb.PriceUSD (float64?), tb.AmountUSD (float64?) assumed from your implementation
						balBig := parseBig(tb.Balance)
						priceBig := fromFloat64(tb.PriceUSD) // assume tb.PriceUSD is float64
						amtUSD := new(big.Float).SetPrec(256)
						amtUSD.Mul(balBig, priceBig)

						localAssets = append(localAssets, AssetInfo{
							Address:            tb.Address,
							Chain:              tb.Chain,
							ChainID:            tb.ChainID,
							Token:              tb.Token,
							TokenAddress:       tb.TokenAddress,
							Balance:            formatBig(balBig),
							Price:              formatBig(priceBig),
							ValueUSD:           formatBig(amtUSD),
							Logo:               tb.Logo,
							ChainLogo:          "https://assets.coingecko.com/coins/images/279/large/ethereum.png",
							PricePercentChange: "0",
							Decimals:           tb.TokenDecimals,
						})
					}
				}

			case "tron", "tron-mainnet", "195", "65":
				// 1. Tron Native (Fast RPC)
				if tronBal != nil {
					amount, _, _, bErr := tronBal.GetNativeBalance(ctx, addr)

					if bErr != nil || amount == "" {
						amount = "0"
					}

					balBig := parseBig(amount)

					// Add Native TRX (Calculated with global price)
					valueUSDBig := new(big.Float).SetPrec(256).Mul(balBig, trxPrice)

					localAssets = append(localAssets, AssetInfo{
						Address:            addr,
						Chain:              "tron",
						ChainID:            chainID,
						Token:              "TRX",
						TokenAddress:       "TRX",
						Balance:            formatBig(balBig),
						Price:              formatBig(trxPrice),
						ValueUSD:           formatBig(valueUSDBig),
						Logo:               "https://static.tronscan.org/production/logo/trx.png",
						ChainLogo:          "https://static.tronscan.org/production/logo/trx.png",
						PricePercentChange: "0",
						Decimals:           "6",
					})

					// 2. Tron Tokens (Scan API)
					tkns, err := tronBal.GetTokenBalances(ctx, addr)

					if err != nil || len(tkns) == 0 {
						TokenCache.RLock()
						cached, ok := TokenCache.Data[key]
						TokenCache.RUnlock()
						if ok && time.Since(cached.CachedAt) < 300*time.Second {
							tkns = cached.Balances
						}
					} else {
						TokenCache.Lock()
						TokenCache.Data[key] = CachedTokenBalance{
							Balances: tkns,
							CachedAt: time.Now(),
						}
						TokenCache.Unlock()
					}

					for _, tb := range tkns {
						// CRITICAL: FILTER OUT SLOW TRX FROM SCAN API
						if strings.EqualFold(tb.Token, "TRX") || tb.IsNative || strings.Contains(strings.ToLower(tb.Token), "gas") {
							continue
						}

						balBig := parseBig(tb.Balance)
						priceBig := fromFloat64(tb.PriceUSD) // assume tb.PriceUSD float64
						amtUSD := new(big.Float).SetPrec(256)
						amtUSD.Mul(balBig, priceBig)

						localAssets = append(localAssets, AssetInfo{
							Address:            tb.Address,
							Chain:              tb.Chain,
							ChainID:            tb.ChainID,
							Token:              tb.Token,
							TokenAddress:       tb.TokenAddress,
							Balance:            formatBig(balBig),
							Price:              formatBig(priceBig),
							ValueUSD:           formatBig(amtUSD),
							Logo:               tb.Logo,
							ChainLogo:          "https://static.tronscan.org/production/logo/trx.png",
							PricePercentChange: "0",
							Decimals:           tb.TokenDecimals,
						})
					}
				} else {
					localAssets = append(localAssets, AssetInfo{Address: addr, Chain: "tron", ChainID: chainID, Token: "TRX", Balance: "0"})
				}

			default:
				localAssets = append(localAssets, AssetInfo{Address: addr, Chain: chainID, ChainID: chainID, Token: "UNKNOWN", Balance: "0"})
			}

			// Safe write to main list
			if len(localAssets) > 0 {
				mu.Lock()
				assets = append(assets, localAssets...)
				mu.Unlock()
			}
		}(a)
	}

	// Wait for all goroutines to finish
	wg.Wait()

	// --- Enrich assets with 24h percent change using Dexscreener only ---
	if s.Prices != nil {
		// Normalize addresses: lowercase only 0x-prefixed (EVM); keep TRON/Base58 as-is
		normAddr := func(a string) string {
			a = strings.TrimSpace(a)
			if a == "" {
				return a
			}
			if strings.HasPrefix(a, "0x") || strings.HasPrefix(a, "0X") {
				return strings.ToLower(a)
			}
			return a
		}

		contractSet := map[string]struct{}{}
		for _, it := range assets {
			if strings.TrimSpace(it.TokenAddress) != "" && it.TokenAddress != "ETH" && it.TokenAddress != "TRX" {
				contractSet[normAddr(it.TokenAddress)] = struct{}{}
			}
		}
		contracts := make([]string, 0, len(contractSet))
		for k := range contractSet {
			contracts = append(contracts, k)
		}

		var tokenQuotes map[string]pricesvc.Quote
		if len(contracts) > 0 {
			if tq, err := s.Prices.GetTokenQuotes(contracts, vs); err == nil {
				tokenQuotes = tq
			} else {
				tokenQuotes = map[string]pricesvc.Quote{}
			}
		} else {
			tokenQuotes = map[string]pricesvc.Quote{}
		}

		for i := range assets {
			ai := &assets[i]
			if strings.TrimSpace(ai.TokenAddress) != "" && ai.TokenAddress != "ETH" && ai.TokenAddress != "TRX" {
				q := tokenQuotes[normAddr(ai.TokenAddress)]
				ai.PricePercentChange = strconv.FormatFloat(q.PercentChange24h, 'f', -1, 64)
			}
		}
	}

	// --- Dexscreener percent change for native ETH/TRX ---
	{
		// Endpoints
		const ethPairSearchURL = "https://api.dexscreener.com/latest/dex/search?q=0x00b9edc1583bf6ef09ff3a09f6c23ecb57fd7d0bb75625717ec81eed181e22d7"
		const trxPairSearchURL = "https://api.dexscreener.com/latest/dex/search?q=0x9A84A1852bC7FB608794960960ADb04666A12B41"

		// Helper to fetch best pair's h24 priceChange (and optional priceUsd) from Dexscreener search
		fetchDexSearch := func(ctx context.Context, url string) (price float64, h24 float64, err error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return 0, 0, err
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return 0, 0, err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				b, _ := io.ReadAll(resp.Body)
				return 0, 0, fmt.Errorf("dexscreener search http %d: %s", resp.StatusCode, string(b))
			}
			var parsed struct {
				SchemaVersion string `json:"schemaVersion"`
				Pairs         []struct {
					PriceUsd    string `json:"priceUsd"`
					PriceChange struct {
						H24 float64 `json:"h24,omitempty"`
					} `json:"priceChange"`
					Liquidity struct {
						Usd float64 `json:"usd"`
					} `json:"liquidity"`
				} `json:"pairs"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
				return 0, 0, err
			}
			bestLiq := -1.0
			bestPrice := 0.0
			bestH24 := 0.0
			for _, p := range parsed.Pairs {
				liq := p.Liquidity.Usd
				if liq > bestLiq {
					bestLiq = liq
					bestH24 = p.PriceChange.H24
					if p.PriceUsd != "" {
						if v, err := strconv.ParseFloat(p.PriceUsd, 64); err == nil {
							bestPrice = v
						}
					}
				}
			}
			return bestPrice, bestH24, nil
		}

		ctx2, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var wg2 sync.WaitGroup
		wg2.Add(2)
		var ethH24, trxH24 float64
		go func() {
			defer wg2.Done()
			_, h, err := fetchDexSearch(ctx2, ethPairSearchURL)
			if err == nil {
				ethH24 = h
			}
		}()
		go func() {
			defer wg2.Done()
			_, h, err := fetchDexSearch(ctx2, trxPairSearchURL)
			if err == nil {
				trxH24 = h
			}
		}()
		wg2.Wait()

		if ethH24 != 0 || trxH24 != 0 {
			for i := range assets {
				ai := &assets[i]
				if ai.TokenAddress == "ETH" {
					ai.PricePercentChange = strconv.FormatFloat(ethH24, 'f', -1, 64)
				} else if ai.TokenAddress == "TRX" {
					ai.PricePercentChange = strconv.FormatFloat(trxH24, 'f', -1, 64)
				}
			}
		}
	}

	// --- Build nested response ---
	// 1) Group by address
	addrMap := map[string]*AddressAsset{}
	totalUSDBig := new(big.Float).SetPrec(256).SetFloat64(0)

	// Optional tokenAddress filtering
	ta := strings.TrimSpace(tokenAddress)
	if ta != "" {
		lower := strings.ToLower(ta)
		filtered := make([]AssetInfo, 0, len(assets))
		for _, it := range assets {
			// Check TokenAddress OR Token Symbol
			if strings.ToLower(strings.TrimSpace(it.TokenAddress)) == lower || strings.ToLower(strings.TrimSpace(it.Token)) == lower {
				filtered = append(filtered, it)
			}
		}
		assets = filtered
	}

	for _, it := range assets {
		aa := addrMap[it.Address]
		if aa == nil {
			aa = &AddressAsset{Address: it.Address, Chain: it.Chain, ChainID: it.ChainID, Items: []AssetInfo{}}
			addrMap[it.Address] = aa
		}
		aa.Items = append(aa.Items, it)

		// Sum to aa.TotalUSD (field is float64 in your struct; convert from big.Float)
		itValBig := parseBig(it.ValueUSD)
		aa.TotalUSD += toFloat64(itValBig) // preserves existing field type (float64)

		// Add to global total (big.Float)
		totalUSDBig.Add(totalUSDBig, itValBig)
	}

	addresses := make([]AddressAsset, 0, len(addrMap))
	for _, v := range addrMap {
		addresses = append(addresses, *v)
	}
	sort.Slice(addresses, func(i, j int) bool { return addresses[i].Address < addresses[j].Address })

	// 2) Token summary across all addresses
	type agg struct {
		Name               string
		Symbol             string
		TokenAddress       string
		ChainID            string
		Address            string
		Logo               string
		Balance            *big.Float
		AmountUSDBig       *big.Float
		ChainLogo          string
		PricePercentChange float64
		TokenPriceInUSD    *big.Float
		Decimals           string
	}
	tokAgg := map[string]*agg{}
	mkKey := func(tkn, addr string) string {
		if addr != "" && addr != "TRX" && addr != "ETH" && addr != "TRON" {
			return "contract:" + strings.ToLower(addr)
		}
		return "symbol:" + strings.ToUpper(strings.TrimSpace(tkn))
	}

	for _, it := range assets {
		key := mkKey(it.Token, it.TokenAddress)
		a := tokAgg[key]
		priceBig := parseBig(it.Price)
		pcBig := parseBig(it.PricePercentChange)
		if a == nil {
			a = &agg{
				Symbol:             it.Token,
				ChainID:            it.ChainID,
				Address:            it.Address,
				TokenAddress:       it.TokenAddress,
				Balance:            new(big.Float).SetPrec(256).SetFloat64(0),
				AmountUSDBig:       new(big.Float).SetPrec(256).SetFloat64(0),
				PricePercentChange: toFloat64(pcBig),
				TokenPriceInUSD:    priceBig,
				Logo:               it.Logo,
				ChainLogo:          it.ChainLogo,
				Decimals:           it.Decimals,
			}
			tokAgg[key] = a
		}
		// Add balance (string) to agg.Balance
		if bf, ok := new(big.Float).SetPrec(256).SetString(it.Balance); ok {
			a.Balance.Add(a.Balance, bf)
		} else {
			// fallback parse
			a.Balance.Add(a.Balance, parseBig(it.Balance))
		}
		if a.PricePercentChange == 0 {
			ppc := toFloat64(pcBig)
			if ppc != 0 {
				a.PricePercentChange = ppc
			}
		}
		// update token price if we have a better (non-zero) price
		p := toFloat64(priceBig)
		if (toFloat64(a.TokenPriceInUSD) == 0 && p > 0) || (p > 0 && p != toFloat64(a.TokenPriceInUSD)) {
			a.TokenPriceInUSD = priceBig
		}
		// a.AmountUSDBig += it.ValueUSD
		a.AmountUSDBig.Add(a.AmountUSDBig, parseBig(it.ValueUSD))
	}

	// 4) Build token summaries
	tokens := make([]TokenSummary, 0, len(tokAgg))
	for _, a := range tokAgg {
		// Balance string formatting (18 decimals)
		balStr := func(f *big.Float) string {
			if f == nil {
				return "0"
			}
			// Use Rat -> FloatString to avoid scientific notation
			var rat big.Rat
			f.Rat(&rat)
			s := rat.FloatString(18)
			s = strings.TrimRight(s, "0")
			s = strings.TrimRight(s, ".")
			if s == "" {
				s = "0"
			}
			return s
		}(a.Balance)

		amountUSDFmt := formatBig(a.AmountUSDBig)
		amountUSDRaw := toFloat64(a.AmountUSDBig)

		tokens = append(tokens, TokenSummary{
			Name:               a.Name,
			Symbol:             a.Symbol,
			ChainID:            a.ChainID,
			Address:            a.Address,
			TokenAddress:       a.TokenAddress,
			Logo:               a.Logo,
			Balance:            balStr,
			AmountUSD:          amountUSDFmt,
			PricePercentChange: formatBig(fromFloat64(a.PricePercentChange)),
			TokenPriceInUSD:    formatBig(a.TokenPriceInUSD),
			ChainLogo:          a.ChainLogo,
			Decimals:           a.Decimals,
			AmountUSDRaw:       amountUSDRaw,
		})
	}
	// deterministic order: by AmountUSD desc then Symbol
	sort.Slice(tokens, func(i, j int) bool {
		if math.Abs(tokens[i].AmountUSDRaw-tokens[j].AmountUSDRaw) > 1e-9 {
			return tokens[i].AmountUSDRaw > tokens[j].AmountUSDRaw
		}
		return strings.ToUpper(tokens[i].Symbol) < strings.ToUpper(tokens[j].Symbol)
	})

	// --- Compute portfolio 24h change ---
	changeUSDBig := new(big.Float).SetPrec(256).SetFloat64(0)
	for _, it := range assets {
		pc := parseBig(it.PricePercentChange) // percent
		val := parseBig(it.ValueUSD)          // USD
		if val.Sign() == 0 {
			continue
		}
		part := new(big.Float).SetPrec(256)
		part.Quo(pc, new(big.Float).SetPrec(256).SetFloat64(100))
		part.Mul(part, val)
		changeUSDBig.Add(changeUSDBig, part)
	}
	portfolioPct := new(big.Float).SetPrec(256).SetFloat64(0)
	if totalUSDBig.Sign() > 0 {
		portfolioPct.Quo(changeUSDBig, totalUSDBig)
		portfolioPct.Mul(portfolioPct, new(big.Float).SetPrec(256).SetFloat64(100))
	}

	resp := &AllAssetsResponse{
		Addresses:                   addresses,
		TotalAssetsUSD:              formatBig(totalUSDBig),
		TotalAssetsPercentage:       formatBig(portfolioPct),
		Tokens:                      tokens,
		TotalAssetsPercentageAmount: formatBig(changeUSDBig),
	}

	return resp, nil
}

func isFinite(f float64) bool {
	return !math.IsInf(f, 0) && !math.IsNaN(f)
}
