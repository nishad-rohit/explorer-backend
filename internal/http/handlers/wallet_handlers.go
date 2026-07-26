package handlers

import (
	"encoding/json"
	"explorer-backend/internal/service/wallets"
	"explorer-backend/internal/utils"
	"fmt"
	"io"
	"log"
	"strings"

	// "log" // No longer needed here
	"net/http"

	"explorer-backend/internal/http/handlers/dto"
	// "gorm.io/gorm" // No longer needed here
)

// NOTE: The 'handleWalletError' function is removed.
// We now use 'handleAppError' from handlers.go

// CreateWallet handles GET /api/v1/wallets
func (h *Handlers) CreateWallet(w http.ResponseWriter, r *http.Request) {
	var wallet dto.CreateWalletRequest
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "Failed to read request body")
		return
	}
	defer r.Body.Close()

	// 2. Convert to string and replace the invalid escape sequence "\'" with "'"
	//    In Go strings, "\\" represents a literal backslash.
	rawBody := string(bodyBytes)
	sanitizedBody := strings.ReplaceAll(rawBody, "\\'", "'")

	// 3. Unmarshal the sanitized string into your struct
	if err := json.Unmarshal([]byte(sanitizedBody), &wallet); err != nil {
		// Log the specific error for debugging
		fmt.Printf("JSON Unmarshal Error: %v\n", err)
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "Invalid JSON format")
		return
	}
	log.Println(wallet)
	if wallet.Label == "" || len(wallet.Address) == 0 || len(wallet.ChainID) == 0 || wallet.WalletID == "" || len(wallet.Address) != len(wallet.ChainID) {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "label, address, and chainId paths are required")
		return
	}

	params := wallets.CreateWalletParams{
		WalletID:        wallet.WalletID,
		Label:           wallet.Label,
		Address:         wallet.Address,
		ChainID:         wallet.ChainID,
		Index:           wallet.Index,
		DerivationPath:  wallet.DerivationPath,
		AddressHex:      wallet.AddressHex,
		AddressChecksum: wallet.AddressChecksum,
	}

	newWallet, appErr := h.WalletService.CreateWallet(params)
	if appErr != nil {
		fmt.Println(appErr.Error()) // Good for debug
		handleAppError(w, appErr)   // Use the generic helper
		return
	}
	WriteSuccessJSON(w, http.StatusCreated, "Wallet created successfully", newWallet)

}

// GetWallet handles GET /api/getWallets
func (h *Handlers) GetWallet(w http.ResponseWriter, r *http.Request) {
	//var resp []db.Wallet
	var resp []dto.WalletResponse
	walletIDsParam := r.URL.Query().Get("wallet_ids")
	if walletIDsParam == "" {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "wallet_ids query param is required")
		return
	}

	// Split comma-separated ids
	ids := strings.Split(walletIDsParam, ",")
	walletIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" {
			walletIDs = append(walletIDs, id)
		}
	}

	if len(walletIDs) == 0 {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "invalid wallet IDs provided")
		return
	}

	for _, id := range walletIDs {
		wallet, appErr := h.WalletService.GetWallet(r.Context(), id)
		if appErr != nil {
			handleAppError(w, appErr)
			return
		}
		resp = append(resp, *wallet)
	}

	WriteSuccessJSON(w, http.StatusOK, "Wallet retrieved successfully", resp)
}

// UpdateWallet handles PUT /api/wallets/{walletID}
func (h *Handlers) UpdateWallet(w http.ResponseWriter, r *http.Request) {
	walletIDStr := r.PathValue("walletID")
	ctx := r.Context()

	if walletIDStr == "" {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "Wallet ID is required in URL path")
		return
	}

	var input struct {
		Label       string                 `json:"label"`
		SubAccounts []dto.SubAccountUpdate `json:"sub_accounts"`
	}

	err := json.NewDecoder(r.Body).Decode(&input)
	if err != nil {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "Invalid request payload")
		return
	}

	// 1) Update main wallet label
	if input.Label != "" {
		if _, appErr := h.WalletService.UpdateWalletLabel(walletIDStr, input.Label); appErr != nil {
			handleAppError(w, appErr)
			return
		}
	}

	// 2) Update sub-account labels
	// We now pass 'ctx' here so the service can use it for the Transaction and DB Context
	if len(input.SubAccounts) > 0 {
		if appErr := h.WalletService.UpdateSubAccountLabels(ctx, walletIDStr, input.SubAccounts); appErr != nil {
			handleAppError(w, appErr)
			return
		}
	}

	// 3) Reload final wallet AFTER both updates
	// This returns the full object with the new structure and balances
	finalWallet, appErr := h.WalletService.GetWallet(ctx, walletIDStr)
	if appErr != nil {
		handleAppError(w, appErr)
		return
	}

	WriteSuccessJSON(w, http.StatusOK, "Wallet updated successfully", finalWallet)
}

// DeleteWallet handles DELETE /api/wallets/{walletID}
func (h *Handlers) DeleteWallet(w http.ResponseWriter, r *http.Request) {
	walletIDStr := r.PathValue("walletID")

	var req struct {
		SubAccount []dto.SubAccountID `json:"subAccount"`
	}

	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "Invalid JSON body")
			return
		}
	}

	if walletIDStr == "" && len(req.SubAccount) == 0 {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput,
			"Provide walletID or subAccount")
		return
	}
	// Call service with SAME TYPE
	appErr := h.WalletService.DeleteWallet(walletIDStr, req.SubAccount)
	if appErr != nil {
		handleAppError(w, appErr)
		return
	}

	WriteSuccessJSON(w, http.StatusOK, "Wallet deleted successfully", EmptyData{})
}

// CreateWalletAddressBatch handles POST /api/createWalletsAddress
func (h *Handlers) CreateWalletAddress(w http.ResponseWriter, r *http.Request) {
	// Get context for cancellation/timeout propagation
	ctx := r.Context()

	var req []dto.CreateWalletAddressRequest

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "Invalid JSON")
		return
	}

	if len(req) == 0 {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "At least one wallet entry is required")
		return
	}

	// Debug log
	fmt.Println("CreateWalletAddressRequest: ", req)

	results := make([]interface{}, 0, len(req))

	for _, item := range req {

		// 1. Validate required fields
		if item.WalletID == "" {
			WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "wallet_id is required")
			return
		}
		if item.ChainID == "" {
			WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "chain_id is required")
			return
		}

		// CRITICAL FIX: Index 0 is valid in crypto! Only fail if negative.
		if item.Index < 0 {
			WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "index cannot be negative")
			return
		}

		if item.AddressHex == nil {
			addhex := "0x0"
			item.AddressHex = &addhex
		}
		if item.DerivationPath == nil {
			WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "derivation_path is required")
			return
		}

		// 2. Service call
		// We pass 'ctx' and map the 'Label' from the request
		walletAddr, appErr := h.WalletService.CreateWalletAddress(ctx, item.WalletID, dto.CreateWalletAddressRequest{
			WalletID:       item.WalletID,
			Address:        item.Address,
			ChainID:        item.ChainID,
			Index:          item.Index,
			Label:          item.Label,
			DerivationPath: item.DerivationPath,
			AddressHex:     item.AddressHex,
		})

		if appErr != nil {
			// If one fails, we stop.
			// (Alternatively, you could continue and return a report of success/failures)
			handleAppError(w, appErr)
			return
		}

		results = append(results, walletAddr)
	}

	WriteSuccessJSON(w, http.StatusOK, "Wallet addresses added successfully", results)
}

// GetAllCurrentAssets handles GET /getAllCurrentAssets
// Query params:
//   - walletID: UUID of the wallet (required)
//   - vs: quote currency (default USD)
//   - chainId: optional chain filter
//   - address: optional address filter
//
// Behavi
// Behavior:
//   - if chainId and address are both empty: behaves as before (all addresses/all chains)
//   - if only chainId provided: only that chain across all addresses in the wallet
//   - if only address provided: only that address across all chains in the wallet
//   - if tokenAddress is provided then only that token address's balalcne is returned
//
// both provided: only that specific address on that specific chain
//
// Ret
//   - if none provided: all addresses all addrsses tokens returned for that walletId
//
// Returns a list of assets based on the filters above
func (h *Handlers) GetAllCurrentAssets(w http.ResponseWriter, r *http.Request) {
	walletIDStr := r.URL.Query().Get("walletID")
	if walletIDStr == "" {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "walletID query param is required")
		return
	}

	vs := r.URL.Query().Get("vs")
	if vs == "" {
		vs = "USD"
	}
	chainID := r.URL.Query().Get("chainId")
	address := r.URL.Query().Get("address")
	tokenAddress := r.URL.Query().Get("tokenAddress")

	resp, svcErr := h.WalletService.GetAllCurrentAssets(r.Context(), walletIDStr, vs, chainID, address, tokenAddress)
	if svcErr != nil {
		handleAppError(w, svcErr)
		return
	}

	WriteSuccessJSON[*wallets.AllAssetsResponse](w, http.StatusOK, "Assets retrieved successfully", resp)
}
