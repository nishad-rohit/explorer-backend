# Backend Explorer - Multi-chain Wallet

Minimal, extensible skeleton to support multiple chains via adapters. Starting with Ethereum and Tron.
## Run

- Go 1.21+ recommended (module sets 1.24)
- Start the HTTP server:

```
go run ./cmd/server
```

Server listens on :8080

## Environment (placeholders for RPC)

Set these env vars to wire your QuickNode (or other) endpoints. Leave empty to use stubs.

- ETH_RPC_HTTP, ETH_RPC_GRPC, ETH_RPC_API_KEY
- TRON_RPC_HTTP, TRON_RPC_GRPC, TRON_RPC_API_KEY

## Endpoints

Base path: /api

- GET /api/health → "ok"
- GET /api/chains → list registered chains
- GET /api/wallet/validateAddress?chainId=eip155:1&address=0x0000000000000000000000000000000000000000
  - Returns `{ chainId, address, valid }`
- GET /api/network/prices?symbols=ETH,TRX&vs=USD
  - Returns `{ vs, prices: { ETH: 2200, TRX: 0.13 } }`
- GET /api/network/block?chainId=eip155:1&number=latest
  - Returns a normalized block: `{ chainId, number, hash, parentHash, timestamp, txCount }`
- POST /api/subgraph/echo { "query": "..." }
  - Returns `{ echo: "..." }`

## Architecture

- internal/chains: core interfaces and registry
  - adapter.go: ChainAdapter interface (ValidateAddress, GetBlock)
  - types.go: normalized Block type
  - registry.go: in-memory registry
  - eth/: Ethereum adapter (ValidateAddress, GetBlock; RPC placeholders)
  - tron/: Tron adapter (ValidateAddress, GetBlock; RPC placeholders)
- internal/clients: cross-chain shared clients
  - price/
    - price.go: generic price client interface
    - cmc/: CoinMarketCap-style client (stub impl returning fixed values)
  - subgraph/
    - subgraph.go: generic subgraph client interface
    - graph/: The Graph-style client (stub impl with Echo)
- internal/http: handlers and router
  - handlers/: request handlers and JSON helpers
  - router/: registers routes under /api
- cmd/server/main.go: web server, registers adapters with RPC configs, initializes shared clients, and exposes endpoints

## Pattern: Shared Clients Across Chains

- Define narrow interfaces in `internal/clients/*` that your app uses everywhere.
- Provide provider-specific implementations (CMC, Coingecko, The Graph, custom indexers).
- Wire them once at startup and inject into services/handlers.
- Chain adapters don’t need to know about which price or subgraph provider you use; they can receive these clients if needed via composition.

Example wiring (cmd/server/main.go):

- priceClient := cmc.New(os.Getenv("CMC_API_KEY"))
- subgraphClient := graph.New()
- pass these to services or handlers

## Extending functionality

Keep the core interfaces small. If you need more operations, add new optional interfaces alongside, e.g. `QuoteDex`, `BroadcastTx`, `BalanceReader`. Implement them per chain or as shared services. Avoid bloated interfaces.

## Notes

- The stub CMC client returns fixed values to avoid external dependencies.
- Replace with a real HTTP client when you’re ready and keep the `price.Client` interface stable.
- For precise financial values, use decimal types or strings instead of float64.
