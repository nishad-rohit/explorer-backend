package subgraph

// Client defines a minimal interface for a subgraph-like query service (e.g., The Graph).
// For the skeleton, we avoid pulling in GraphQL deps and keep it generic.
// Implementations could send HTTP GraphQL POST requests and return parsed data.
//
// To keep this generic and dependency-free, we'll just expose an Echo method in the stub
// to demonstrate cross-chain shared client wiring.

type Client interface {
	// Echo returns back the provided query string. Real implementations would
	// execute the query and return a structured result.
	Echo(query string) (string, error)
}
