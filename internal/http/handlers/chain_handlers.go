package handlers

import (
	"context"
	"explorer-backend/internal/chains"
	"fmt"
	"net/http"
	"strings"
	"time"
)

/*
	func (h *Handlers) Chains(w http.ResponseWriter, r *http.Request) {
		list := chains.List()
		resp := make([]map[string]string, 0, len(list))
		for _, a := range list {
			resp = append(resp, map[string]string{"id": a.ID(), "name": a.Name()})
		}
		WriteJSON(w, http.StatusOK, resp)
	}
*/
var chainLogos = map[string]string{
	"1":  "https://cryptologos.cc/logos/ethereum-eth-logo.png",
	"65": "https://cryptologos.cc/logos/tron-trx-logo.png",
}

func (h *Handlers) Chains(w http.ResponseWriter, r *http.Request) {

	list := chains.ListAdapters()
	fmt.Println("Chains list:", list)

	resp := make([]map[string]string, 0, len(list))

	for _, a := range list {

		if strings.ToLower(a.Network()) == "testnet" {
			continue
		}

		chainID := a.ID()
		logo := chainLogos[chainID] // read from map, "" if not found

		resp = append(resp, map[string]string{
			"id":      chainID,
			"name":    a.Name(),
			"network": a.Network(),
			"index":   a.Index(),
			"logo":    logo,
		})
	}

	WriteJSON(w, http.StatusOK, resp)
}

func (h *Handlers) ValidateAddress(w http.ResponseWriter, r *http.Request) {
	chainID := r.URL.Query().Get("chain_id")
	addr := r.URL.Query().Get("address")
	network := r.URL.Query().Get("network")
	if chainID == "" || addr == "" {
		WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "chainId and address are required"})
		return
	}
	if network == "" {
		network = "mainnet"
	}
	adapter := chains.Get(network, chainID)
	if adapter == nil {
		WriteJSON(w, http.StatusNotFound, map[string]string{"error": "unknown chainId"})
		return
	}
	ok := adapter.ValidateAddress(addr)
	WriteJSON(w, http.StatusOK, map[string]any{
		"chainId": chainID,
		"address": addr,
		"valid":   ok,
	})
}

func (h *Handlers) Prices(w http.ResponseWriter, r *http.Request) {
	symbolsParam := r.URL.Query().Get("symbols")
	if symbolsParam == "" {
		WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "symbols query param is required (e.g., ETH,TRX)"})
		return
	}
	vs := r.URL.Query().Get("vs")
	if vs == "" {
		vs = "USD"
	}
	symbols := strings.Split(symbolsParam, ",")
	prices, err := h.TokenService.GetTokenPrices(symbols, vs)
	if err != nil {
		WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"vs":     vs,
		"tokens": prices,
	})
}

func (h *Handlers) GetBlock(w http.ResponseWriter, r *http.Request) {
	chainID := r.URL.Query().Get("chainId")
	number := r.URL.Query().Get("number")
	network := r.URL.Query().Get("network")
	if chainID == "" {
		WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "chainId is required"})
		return
	}
	if number == "" {
		number = "latest"
	}
	if network == "" {
		network = "mainnet"
	}
	adapter := chains.Get(network, chainID)
	if adapter == nil {
		WriteJSON(w, http.StatusNotFound, map[string]string{"error": "unknown chainId"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	blk, err := adapter.GetBlock(ctx, number)
	if err != nil {
		WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}
