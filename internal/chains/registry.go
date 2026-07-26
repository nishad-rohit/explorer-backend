package chains

import (
	"fmt"
	"math/big"
	"strings"
	"sync"
	"unicode"
)

var (
	mu sync.RWMutex
	//adapters = make(map[string]ChainAdapter)
	adapters = make(map[string]map[string]ChainAdapter) // [network][chain]
)

// Register adds a chain adapter for a specific network.
func Register(network string, a ChainAdapter) {
	if a == nil {
		panic("chains: cannot register nil adapter")
	}
	id := a.ID()
	mu.Lock()
	defer mu.Unlock()

	if adapters[network] == nil {
		adapters[network] = make(map[string]ChainAdapter)
	}
	if _, exists := adapters[network][id]; exists {
		panic(fmt.Sprintf("chains: adapter with id %q already registered for network %q", id, network))
	}
	adapters[network][id] = a
}

// To Get the adapter for a specific network and chain ID.
func Get(network, id string) ChainAdapter {
	mu.RLock()
	defer mu.RUnlock()

	if network == "" {
		network = "mainnet"
	}

	// Lookup adapter
	if netAdapters, ok := adapters[network]; ok {
		if a, ok := netAdapters[id]; ok {
			return a
		}
	}

	// Fallback to mainnet if not found
	if network != "mainnet" {
		if netAdapters, ok := adapters["mainnet"]; ok {
			return netAdapters[id]
		}
	}

	return nil
}

// ListNetworks returns all registered networks.
func ListNetworks() []string {
	mu.RLock()
	defer mu.RUnlock()
	keys := make([]string, 0, len(adapters))
	for k := range adapters {
		keys = append(keys, k)
	}
	return keys
}

func ListAdapters() []ChainAdapter {
	mu.RLock()
	defer mu.RUnlock()
	out := []ChainAdapter{}
	for _, netAdapters := range adapters { // iterate networks
		for _, a := range netAdapters { // iterate chains per network
			out = append(out, a)
		}
	}
	return out
}

var defaultChainMeta = map[string]ChainMeta{
	// --- ETH mainnet & sepolia (example) ---
	"1":        {Kind: KindEVM, ChainIDEVM: big.NewInt(1), Symbol: "ETH", Decimals: "18"},
	"11155111": {Kind: KindEVM, ChainIDEVM: big.NewInt(11155111), Symbol: "ETH", Decimals: "18"},

	// --- TRON variants ---
	"195":          {Kind: KindTRON, TronGRPC: "grpc.trongrid.io:50051", TronAPIKey: "", Symbol: "TRX", Decimals: "6"},
	"tron":         {Kind: KindTRON, TronGRPC: "grpc.trongrid.io:50051", TronAPIKey: "", Symbol: "TRX", Decimals: "6"},
	"tron-mainnet": {Kind: KindTRON, TronGRPC: "grpc.trongrid.io:50051", TronAPIKey: "", Symbol: "TRX", Decimals: "6"},
	"tron-nile":    {Kind: KindTRON, TronGRPC: "nile.trongrid.io:50051", TronAPIKey: "", Symbol: "TRX", Decimals: "6"},
}

// ResolveChainMeta resolves a chainID string into ChainMeta.
//
// Known keys:
//   - direct matches in defaultChainMeta (e.g. "1", "11155111", "tron", "tron-mainnet")
//   - any purely numeric ID falls back to generic EVM metadata (if "1" is present)
func ResolveChainMeta(id string, decimals string) (ChainMeta, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return ChainMeta{}, fmt.Errorf("empty chain id")
	}
	decimal := decimals
	if decimal == "" || decimal == "0" {
		decimal = "18"
	}

	// 1) Direct map lookup (ETH, BSC, POLY…)
	if m, ok := defaultChainMeta[id]; ok {
		return m, nil
	}

	// 2) Numeric chains
	if isDigits(id) {

		//---------------------------------------
		// 🔵 ETH Mainnet
		//---------------------------------------
		if id == "1" {
			return ChainMeta{
				Kind:       KindEVM,
				ChainIDEVM: big.NewInt(1),
				Symbol:     "ETH",
				Decimals:   decimal,
			}, nil
		}

		//---------------------------------------
		// 🔴 TRON Mainnet
		//---------------------------------------
		if id == "65" {
			return ChainMeta{
				Kind:       KindTRON,
				ChainIDEVM: strToBig(id), // your internal chain id
				Symbol:     "TRX",
				Decimals:   decimal,
			}, nil
		}

		//---------------------------------------
		// 🔧 Default fallback = EVM
		//---------------------------------------
		return ChainMeta{
			Kind:       KindEVM,
			ChainIDEVM: strToBig(id),
			Symbol:     "ETH",
			Decimals:   decimal,
		}, nil
	}

	return ChainMeta{}, fmt.Errorf("unknown chain id: %s", id)
}

// --- small helpers ---

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func strToBig(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return big.NewInt(0)
	}
	return n
}
