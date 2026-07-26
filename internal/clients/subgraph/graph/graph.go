package graph

import "explorer-backend/internal/clients/subgraph"

// Client is a stub implementation of a The Graph subgraph client.
// Production code would perform HTTP GraphQL POST requests to a subgraph endpoint
// and unmarshal JSON responses into structured types.

type Client struct{}

func New() subgraph.Client { return &Client{} }

func (c *Client) Echo(query string) (string, error) {
	return query, nil
}
