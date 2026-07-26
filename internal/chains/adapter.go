package chains

import (
	"context"

	"explorer-backend/internal/common"
)

type ChainAdapter interface {
	// Identity
	ID() string      // e.g., "eth", "tron"
	Name() string    // human-readable name
	Network() string // e.g., "mainnet", "testnet"
	Index() string   // composite key: "eth:mainnet"

	ValidateAddress(addr string) bool
	GetBlock(ctx context.Context, number string) (Block, error)
	FindTransactionByHash(chain, network, hash string) (*common.APIResponse[any], error)
	EstimateGas(ctx context.Context, network string, cm ChainMeta, req EstimateRequest) (*common.APIResponse[any], error)
	BuildUnsignedTx(ctx context.Context, params BuildTxParams) (*common.APIResponse[*UnsignedTxData], error)
	BroadcastTx(ctx context.Context, req BuildBroadcastReq) (*common.APIResponse[*BuildBroadcastResp], error)
	ListTransactionsByAddress(ctx context.Context, chain, network, address string, page, limit int) (*common.APIResponse[*TxPage], error)
	GetNativeBalance(ctx context.Context, address string) (amount string, symbol string, decimals int, err error)
	GetTokenBalances(ctx context.Context, address string) ([]TokenBalance, error)
}
