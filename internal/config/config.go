package config

import (
	ethchain "explorer-backend/internal/chains/eth"
	tronchain "explorer-backend/internal/chains/tron"
	"os"
)

var (
	EthCfg      *ethchain.RPCConfig
	TronCfg     *tronchain.RPCConfig
	EthTestCfg  *ethchain.RPCConfig
	TronTestCfg *tronchain.RPCConfig
)

func Load() {
	EthCfg = &ethchain.RPCConfig{
		HTTPURL: os.Getenv("ETH_RPC_HTTP"),
		APIKey:  os.Getenv("ETH_RPC_API_KEY"),
	}

	TronCfg = &tronchain.RPCConfig{
		HTTPURL: os.Getenv("TRON_RPC_HTTP"),
		APIKey:  os.Getenv("TRON_RPC_API_KEY"),
	}

	EthTestCfg = &ethchain.RPCConfig{
		HTTPURL: os.Getenv("ETH_TEST_RPC_HTTP"),
		APIKey:  os.Getenv("ETH_TEST_RPC_API_KEY"),
	}

	TronTestCfg = &tronchain.RPCConfig{
		HTTPURL: os.Getenv("TRON_TEST_RPC_HTTP"),
		APIKey:  os.Getenv("TRON_TEST_RPC_API_KEY"),
	}
}
