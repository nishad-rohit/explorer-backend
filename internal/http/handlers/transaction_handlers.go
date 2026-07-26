package handlers

import (
	"context"
	"encoding/json"
	"explorer-backend/internal/chains"
	"explorer-backend/internal/common"
	"explorer-backend/internal/http/handlers/dto"
	txsvc "explorer-backend/internal/service/transaction"
	"explorer-backend/internal/utils"
	"fmt"
	"strconv"
	"strings"

	"net/http"
	"time"
)

type TxHandler struct {
	txSvc *txsvc.Service
}
type estimateGasReq struct {
	ChainID string          `json:"chainID"` // must match JSON key
	From    string          `json:"from"`
	To      string          `json:"to"`
	Amount  string          `json:"amount"`
	Preset  txsvc.FeePreset `json:"preset"`          // optional
	Token   string          `json:"token,omitempty"` // ERC-20/TRC-20 contract; empty => native
	Decimal string          `json:"decimals,omitempty"`
}
type buildTxReq struct {
	ChainID         string `json:"chainID"`
	From            string `json:"from"`
	To              string `json:"to"`
	Amount          string `json:"amount"`
	GasPrice        string `json:"gasPrice"`
	GasLimit        string `json:"gasLimit"`
	Data            string `json:"data"` // optional
	Decimals        string `json:"decimals,omitempty"`
	ContractAddress string `json:"contract_address,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// NewTxHandler Constructor for TX Handler with the TXN service
func NewTxHandler(s *txsvc.Service) *TxHandler {
	return &TxHandler{txSvc: s}
}

func (h *TxHandler) FindTransactionByHash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, utils.ErrorCodeMethodNotFound, common.Error[any](
			utils.ErrorCodeMethodNotFound,
			utils.FormatError(utils.ErrorCodeMethodNotFound, nil),
		))
		return
	}

	chain := strings.TrimSpace(r.URL.Query().Get("chain_id"))
	network := strings.TrimSpace(r.URL.Query().Get("network"))
	hash := strings.TrimSpace(r.URL.Query().Get("hash"))

	if chain == "" || network == "" || hash == "" {
		writeJSON(w, utils.ErrorCodeNotFound, common.Error[any](
			utils.ErrorCodeNotFound,
			utils.FormatError(utils.ErrorCodeNotFound, nil),
		))
		return
	}

	resp, err := h.txSvc.FindTransactionByHash(chain, network, hash)
	if err != nil {
		writeJSON(w, http.StatusNotFound, common.Error[any](
			utils.ErrorCodeNotFound,
			utils.FormatError(utils.ErrorCodeNotFound, err)))
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *TxHandler) FindEstimateGas(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed,
			common.Error[any](
				utils.ErrorCodeMethodNotFound,
				utils.FormatError(utils.ErrorCodeMethodNotFound, nil)))
		return
	}
	defer r.Body.Close()

	network := r.URL.Query().Get("network")
	if network == "" {
		network = "mainnet"
	}

	const maxBody = int64(1 << 20)
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()

	var in estimateGasReq
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest,
			common.Error[any](
				utils.ErrorCodeBadRequest,
				utils.FormatError(utils.ErrorCodeBadRequest, err)))
		return
	}

	if in.ChainID == "" || in.To == "" || in.Amount == "" {
		writeJSON(w, utils.ErrorChainIdNotFound,
			common.Error[any](
				utils.ErrorChainIdNotFound,
				utils.FormatError(utils.ErrorChainIdNotFound, nil)))
		return
	}
	if in.Preset == "" {
		in.Preset = txsvc.FeeMedium
	}
	cm, err := chains.ResolveChainMeta(in.ChainID, in.Decimal)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, common.Error[any](
			utils.ErrorCodeBadRequest,
			utils.FormatError(utils.ErrorCodeBadRequest, nil)))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	req := chains.EstimateRequest{
		ChainID:  in.ChainID,
		From:     in.From,
		To:       in.To,
		Amount:   in.Amount,
		Preset:   in.Preset,
		Token:    in.Token,
		Decimals: in.Decimal,
	}

	res, err := h.txSvc.EstimateGas(ctx, network, cm, req)
	if err != nil {
		writeJSON(w, http.StatusNotFound,
			common.Error[any](
				utils.ErrorCodeNotFound,
				utils.FormatError(utils.ErrorCodeNotFound, err)))
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func (h *TxHandler) BuildUnsignedTx(w http.ResponseWriter, r *http.Request) {
	// 1. Check method
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed,
			common.Error[any](http.StatusMethodNotAllowed, "method not allowed"))
		return
	}
	defer r.Body.Close()

	// 2. Get 'network' from query param, default to 'mainnet'
	network := r.URL.Query().Get("network")
	if network == "" {
		network = "mainnet"
	}

	// 3. Decode and validate JSON body
	const maxBody = int64(1 << 20) // 1MB
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()

	var in buildTxReq
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest,
			common.Error[any](http.StatusBadRequest, "invalid JSON: "+err.Error()))
		return
	}

	// 4. Validate required fields
	if in.ChainID == "" || in.From == "" || in.To == "" || in.Amount == "" || in.GasPrice == "" || in.GasLimit == "" {
		writeJSON(w, http.StatusBadRequest,
			common.Error[any](http.StatusBadRequest, "chainID, from, to, amount, gasPrice, gasLimit are required"))
		return
	}

	// --- NEW VALIDATION LOGIC ---
	// Check if ContractAddress and Decimals are mutually exclusive or mutually inclusive.
	// Logic: (HasContract AND NoDecimals) OR (NoContract AND HasDecimals) -> Error
	hasContract := in.ContractAddress != ""
	hasDecimals := in.Decimals != ""

	if hasContract != hasDecimals {
		writeJSON(w, http.StatusBadRequest,
			common.Error[any](http.StatusBadRequest, "contractAddress and decimals must either both be present (for tokens) or both be empty (for native currency)"))
		return
	}
	// ----------------------------

	// 5. Set up context with timeout
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	// 6. Map to service-layer params
	params := chains.BuildTxParams{
		From:            in.From,
		To:              in.To,
		Amount:          in.Amount,
		GasPrice:        in.GasPrice,
		GasLimit:        in.GasLimit,
		Data:            in.Data,
		ContractAddress: in.ContractAddress,
		Decimals:        in.Decimals,
	}

	// 7. Call the service
	res, err := h.txSvc.BuildUnsignedTx(ctx, network, in.ChainID, params)

	// 8. Handle errors from the service
	if err != nil {
		// This catches *internal* errors (e.g., "failed to get nonce", "RPC down")
		writeJSON(w, http.StatusInternalServerError,
			common.Error[any](http.StatusInternalServerError, err.Error()))
		return
	}

	// 9. Handle the response (check if service returned a logical error like 400 or 422)
	if res.Code >= 400 {
		writeJSON(w, res.Code, res)
		return
	}

	// 10. Success!
	writeJSON(w, http.StatusOK, res)
}

// GetWalletTransactions handles GET /api/wallets/{walletID}/transactions
// Behavior based on params:
// - If neither chain nor address provided: return transactions for all addresses across all supported chains in the wallet
// - If only chain provided: return transactions for all addresses on that chain
// - If only address provided: return transactions for that address across all chains found in the wallet
// - If both chain and address provided: return that specific address on that chain
func (h *TxHandler) GetWalletTransactions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, common.Error[any](http.StatusMethodNotAllowed, "method not allowed"))
		return
	}

	walletIDStr := strings.TrimSpace(r.PathValue("walletID"))
	if walletIDStr == "" {
		writeJSON(w, http.StatusBadRequest, common.Error[any](http.StatusBadRequest, "walletID is required in path"))
		return
	}

	q := r.URL.Query()
	chainParam := strings.TrimSpace(q.Get("chainId"))
	network := strings.TrimSpace(strings.ToLower(q.Get("network")))
	var addresses []string
	addressFilter := strings.TrimSpace(q.Get("address"))
	if addressFilter != "" {
		parts := strings.Split(addressFilter, ",")
		for _, p := range parts {
			addr := strings.TrimSpace(p)
			if addr != "" {
				addresses = append(addresses, addr)
			}
		}
	}
	pageStr := strings.TrimSpace(q.Get("page"))
	limitStr := strings.TrimSpace(q.Get("limit"))

	if network == "" {
		network = "mainnet"
	}
	page := 1
	if pageStr != "" {
		if v, err := strconv.Atoi(pageStr); err == nil && v > 0 {
			page = v
		}
	}
	limit := 20
	if limitStr != "" {
		if v, err := strconv.Atoi(limitStr); err == nil && v > 0 && v <= 2000 {
			limit = v
		}
	}
	if limit > 0 {
		if len(addresses) == 2 {
			limit = limit / 2
		}
	}

	var (
		timeFrom int64
		timeTo   int64
	)
	timeFromStr := strings.TrimSpace(q.Get("timeFrom"))
	if timeFromStr != "" {
		if v, err := strconv.ParseInt(timeFromStr, 10, 64); err == nil {
			timeFrom = v
		}
	}

	timeToStr := strings.TrimSpace(q.Get("timeTo"))
	if timeToStr != "" {
		if v, err := strconv.ParseInt(timeToStr, 10, 64); err == nil {
			timeTo = v
		}
	}

	if timeFrom > timeTo {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "timeTo must be greater than timeFrom")
		return
	}

	tokenSymbol := ""
	tokenSymbol = strings.TrimSpace(q.Get("tokenSymbol"))

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()

	results, err := h.txSvc.GetWalletTransactions(ctx, walletIDStr, chainParam, network, addresses, page, limit, timeFrom, timeTo, tokenSymbol)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, common.Error[any](http.StatusInternalServerError, err.Error()))
		return
	}

	writeJSON(w, http.StatusOK, common.Success(results))
}

func (h *TxHandler) BroadcastTx(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteErrorJSON(w, http.StatusMethodNotAllowed, utils.ErrorCodeForbidden, "method not allowed")
		return
	}
	defer r.Body.Close()

	network := r.URL.Query().Get("network")
	if network == "" {
		network = "mainnet"
	}

	const maxBody = int64(1 << 20) // 1MB
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()

	var in dto.TrxBroadcastReq
	if err := dec.Decode(&in); err != nil {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "invalid JSON: "+err.Error())
		return
	}

	// Validate required fields
	if len(in.ChainID) == 0 {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "chain_id is required")
		return
	}

	if strings.EqualFold(in.ChainID, "tron") || strings.EqualFold(in.ChainID, "trx") {
		if in.SignedRawTx == "" {
			WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "raw_data_hex is required")
			return
		}
	}

	if strings.EqualFold(in.ChainID, "ethereum") || strings.EqualFold(in.ChainID, "eth") {
		if len(in.SignedRawTx) == 0 {
			WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "signed_raw_tx is required")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var payload chains.BuildBroadcastReq
	if strings.EqualFold(in.ChainID, "tron") || strings.EqualFold(in.ChainID, "trx") || strings.EqualFold(in.ChainID, "1") {
		payload = chains.BuildBroadcastReq{
			TransactionHex: in.SignedRawTx,
		}
		// include optional fields only if provided
		if in.TxID != "" {
			payload.TxID = in.TxID
		}
		if in.Visible != nil {
			payload.Visible = in.Visible
		}
	} else if strings.EqualFold(in.ChainID, "ethereum") || strings.EqualFold(in.ChainID, "eth") || strings.EqualFold(in.ChainID, "65") {
		payload = chains.BuildBroadcastReq{
			SignedRawTx: in.SignedRawTx,
		}
	}

	// Call the service
	res, err := h.txSvc.BroadcastTx(ctx, in.ChainID, network, payload)
	if err != nil {
		// This catches internal server errors (e.g., "unsupported chain")
		WriteErrorJSON(w, http.StatusInternalServerError, utils.ErrorCodeInternalServer, err.Error())
		return
	}

	// Success! Use shared WriteJSON to write the service's success response
	WriteSuccessJSON(w, http.StatusOK, "Transaction built successfully", res)
}

// VerifyCustomToken 验证并保存自定义token，返回基本信息
// @Tags token相关
// @Summary 验证并保存自定义token
// @Security ApiKeyAuth
// @accept application/json
// @Produce application/json
// @Param chain query string true "链名称，如 ethereum|tron|binance-smart-chain 或内部 Ethereum|Tron|BscChain"
// @Param contract_address query string true "合约地址"
// @Success 200 {object} response.ApiResp "返回验证结果及token基础信息"
// @Router /gate_way/verifyCustomToken [get]
func (h *TxHandler) VerifyCustomToken(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	var req dto.VerifyCustomTokenRequest
	req.Chain = query.Get("chain")
	req.ContractAddress = query.Get("contract_address")

	if req.Chain == "" || req.ContractAddress == "" {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "chain and contract_address is required")
		return
	}

	rpcRes, err := h.txSvc.VerifyCustomToken(r.Context(), &req)
	if err != nil {
		fmt.Println("RPC Response Error:", err)
		WriteErrorJSON(w, http.StatusInternalServerError, utils.ErrorCodeInternalServer, err.Error())
		return
	}
	if rpcRes.Code != 0 {
		fmt.Println("RPC Error:", int(rpcRes.Code), rpcRes.Msg)
		WriteErrorJSON(w, http.StatusInternalServerError, utils.ErrorCodeRPCCallError, rpcRes.Msg)
		return
	}
	// Directly pass through fields
	resp := map[string]interface{}{
		"name":             rpcRes.Name,
		"symbol":           rpcRes.Symbol,
		"decimals":         rpcRes.Decimals,
		"token_address":    rpcRes.TokenAddress,
		"chain":            rpcRes.Chain,
		"contract_address": rpcRes.ContractAddress,
		"logo_src":         rpcRes.LogoSrc,
	}
	// Success! Use shared WriteJSON to write the service's success response
	WriteSuccessJSON(w, http.StatusOK, "Token successfully verified", resp)
}

// SubmitCustomToken 提交自定义token
// @Tags token相关
// @Summary 提交自定义token
// @Security ApiKeyAuth
// @accept application/json
// @Produce application/json
// @Param data body request.SubmitCustomTokenRequest true "提交自定义token请求参数"
// @Success 200 {object} response.ApiResp "返回提交结果"
// @Success 400 {object} response.ApiResp "失败返回"
// @Router /gate_way/ [post]
func (h *TxHandler) SubmitCustomToken(w http.ResponseWriter, r *http.Request) {
	// Only allow POST
	if r.Method != http.MethodPost {
		WriteErrorJSON(w, http.StatusMethodNotAllowed, utils.ErrorCodeInvalidInput, "Method not allowed")
		return
	}

	// Parse JSON body
	var req dto.SubmitCustomTokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "Invalid JSON: "+err.Error())
		return
	}

	// Validate required fields
	if req.Network == "" || req.Chain == "" || req.ContractAddress == "" || req.Name == "" || req.Symbol == "" || req.Decimals == 0 {
		WriteErrorJSON(w, http.StatusBadRequest, utils.ErrorCodeInvalidInput, "All fields are required")
		return
	}

	// Call gRPC service
	rpcRes, err := h.txSvc.SubmitCustomToken(r.Context(), &req)
	if err != nil {
		WriteErrorJSON(w, http.StatusInternalServerError, utils.ErrorCodeInternalServer, err.Error())
		return
	}

	// Handle gRPC response code
	if rpcRes.Code != 0 {
		WriteErrorJSON(w, http.StatusInternalServerError, utils.ErrorCodeRPCCallError, rpcRes.Msg)
		return
	}

	// Success
	WriteSuccessJSON(w, http.StatusOK, "Token successfully submitted", rpcRes)
}
