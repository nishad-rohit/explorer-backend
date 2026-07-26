package router

import (
	"net/http"

	"explorer-backend/internal/http/handlers"
)

func NewMux(h *handlers.Handlers) *http.ServeMux {
	mux := http.NewServeMux()
	/*
		ethAdapter := ethchain.New(*config.EthCfg, h.WalletService.Prices)
		tronAdapter := tronChain.NewWithRPC(*config.TronCfg, h.WalletService.Prices)

		// Services and handlers
		txService := txsvc.NewService(ethAdapter, tronAdapter, h.WalletService)
		txHandler := handlers.NewTxHandler(txService)

		// Ensure wallet service has initialized adapters
		if h.WalletService != nil {
			h.WalletService.EthAdapter = ethAdapter
			h.WalletService.TronAdapter = tronAdapter
			// Initialize pricing service on wallet service as well
			if h.TokenService != nil {
				h.WalletService.Prices = h.TokenService
			}
		}
	*/

	//TEST PANIC:
	mux.HandleFunc("/panic", func(w http.ResponseWriter, r *http.Request) {
		panic("🔥 manual test panic — simulating handler failure")
	})

	// Base API group
	mux.HandleFunc("/exp_back/api/health", h.Health)
	mux.HandleFunc("/exp_back/api/chains", h.Chains)

	// Wallet-related endpoints
	mux.HandleFunc("/exp_back/api/wallet/validateAddress", h.ValidateAddress)

	// --- Wallet CRUD Endpoints ---
	mux.HandleFunc("POST /exp_back/api/createWallet", h.CreateWallet)         // Create a new wallet
	mux.HandleFunc("GET /exp_back/api/getWallets", h.GetWallet)               // Get a specific wallet by ID
	mux.HandleFunc("PUT /exp_back/api/wallets/{walletID}", h.UpdateWallet)    // Update a wallet's label
	mux.HandleFunc("DELETE /exp_back/api/wallets/{walletID}", h.DeleteWallet) // Delete a wallet and all its associated addresses
	mux.HandleFunc("DELETE /exp_back/api/wallets", h.DeleteWallet)            // no walletID

	mux.HandleFunc("POST /exp_back/api/createWalletsAddress", h.CreateWalletAddress)                              // Create a new address for a wallet
	mux.HandleFunc("GET /exp_back/api/wallets/{walletID}/transactions", h.TxHanslerService.GetWalletTransactions) // List transactions for an address
	mux.HandleFunc("GET /exp_back/api/getAllCurrentAssets", h.GetAllCurrentAssets)
	//Get Prices Endpoint
	mux.HandleFunc("/exp_back/api/token_prices", h.TokenPrices)
	mux.HandleFunc("/exp_back/api/trending", h.GetTrending)

	//Build Unsigned Tx Endpoint
	mux.HandleFunc("POST /exp_back/api/transaction/build", h.TxHanslerService.BuildUnsignedTx)

	mux.HandleFunc("POST /exp_back/api/transaction/send", h.TxHanslerService.BroadcastTx)

	// Network / tokens endpoints
	mux.HandleFunc("/exp_back/api/network/block", h.GetBlock)
	mux.HandleFunc("/exp_back/api/tx/findTransactionByHash", h.TxHanslerService.FindTransactionByHash)
	mux.HandleFunc("/exp_back/api/tx/findEstimateGas", h.TxHanslerService.FindEstimateGas)

	mux.HandleFunc("/exp_back/api/token/verifyCustomToken", h.TxHanslerService.VerifyCustomToken)
	mux.HandleFunc("POST /exp_back/api/token/submitCustomToken", h.TxHanslerService.SubmitCustomToken)

	return mux
}
