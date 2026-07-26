package handlers

import (
	"errors" // New
	"explorer-backend/internal/clients/subgraph"
	"explorer-backend/internal/common" // New
	"explorer-backend/internal/service/tokens"
	"explorer-backend/internal/service/wallets"
	"log" // New
	"net/http"

	"gorm.io/gorm"
)

// Handlers struct holds all dependencies
type Handlers struct {
	DB             *gorm.DB
	TokenService   *tokens.Service
	SubgraphClient subgraph.Client
	WalletService  *wallets.WalletService
	//transactionService *txsvc.Service
	TxHanslerService *TxHandler
}

// Health returns basic health status
func (h *Handlers) Health(w http.ResponseWriter, r *http.Request) {
	// Standardized the health check response
	WriteSuccessJSON(w, http.StatusOK, "Service is healthy", EmptyData{})
}

func (h *Handlers) Ping(w http.ResponseWriter, r *http.Request) {
	WriteSuccessJSON(w, http.StatusOK, "Pong!", EmptyData{})
}

// handleAppError is a helper to standardize error responses
func handleAppError(w http.ResponseWriter, err error) {
	var appErr *common.AppError
	if errors.As(err, &appErr) {
		// This is our custom AppError from a service
		log.Printf("AppError: %s", appErr.Error())
		WriteErrorJSON(w, appErr.StatusCode, appErr.Code, appErr.Message)
	} else {
		// This is an unexpected error (not an AppError)
		log.Printf("Internal Server Error: %v", err)
		WriteErrorJSON(w, http.StatusInternalServerError, 50000, "An unexpected internal server error occurred")
	}
}
