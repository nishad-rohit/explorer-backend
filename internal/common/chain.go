package common

import "fmt"

type ChainID int64

const (
	ETHMainnet ChainID = 1
	Sepolia    ChainID = 11155111

	// ---- TRON (non-EVM) ----
	TRONMainnet ChainID = 65
	TRONShasta  ChainID = 2494104990
)

func (c ChainID) String() string {
	switch c {
	case ETHMainnet:
		return "Ethereum Mainnet"
	case Sepolia:
		return "Ethereum Sepolia"

	case TRONMainnet:
		return "TRON Mainnet"
	case TRONShasta:
		return "TRON Shasta"
	default:
		return fmt.Sprintf("Unknown Chain (%d)", c)
	}
}

func (c ChainID) Symbol() string {
	switch c {
	case ETHMainnet, Sepolia:
		return "ETH"
	case TRONMainnet, TRONShasta:
		return "TRX"
	default:
		return "ETH"
	}
}
