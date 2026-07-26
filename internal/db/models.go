package db

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

var ErrTokenAlreadyExists = errors.New("token already exists")

// Wallet maps to the `wallets` table.
// Columns: id (UUID PK), user_id (FK -> users.id ON DELETE CASCADE), label, created_at, updated_at.
type Wallet struct {
	WalletID  string          `gorm:"type:char(64);primaryKey" json:"wallet_id"`
	Label     string          `gorm:"size:255;not null" json:"label"`
	CreatedAt time.Time       `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time       `gorm:"autoUpdateTime" json:"updated_at"`
	Addresses []WalletAddress `gorm:"constraint:OnDelete:CASCADE" json:"addresses"`
	Active    bool            `gorm:"not null;default:true" json:"active"`
}

// WalletAddress maps to the `wallet_addresses` table.
// Unique constraints:
// - uq_wallet_chain_index (wallet_id, chain_id, index_n)
// - uq_chain_address (chain_id, address)
// Plus a convenience composite index idx_addr_wallet_chain (wallet_id, chain_id).
type WalletAddress struct {
	ID             int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	WalletID       string    `gorm:"type:char(64);not null;index:idx_addr_wallet_chain;uniqueIndex:uq_wallet_chain_index,priority:1" json:"wallet_id"`
	Wallet         Wallet    `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	ChainID        string    `gorm:"size:64;not null;index:idx_addr_wallet_chain;uniqueIndex:uq_wallet_chain_index,priority:2;uniqueIndex:uq_chain_address,priority:1" json:"chain_id"`
	IndexN         int       `gorm:"not null;uniqueIndex:uq_wallet_chain_index,priority:3" json:"index_n"`
	Address        string    `gorm:"size:128;not null;uniqueIndex:uq_chain_address,priority:2" json:"address"`
	DerivationPath *string   `gorm:"size:255" json:"derivation_path"`
	AddressHex     *string   `gorm:"size:255" json:"address_hex"`
	CreatedAt      time.Time `gorm:"autoCreateTime;type:timestamp" json:"created_at"`
	UpdatedAt      time.Time `gorm:"autoUpdateTime;type:timestamp" json:"updated_at"`
	Label          string    `gorm:"size:255;not null" json:"label"`
	Active         bool      `gorm:"not null;default:true" json:"active"`
}

// TokenList maps to the token_list_v2 table in your database.
type TokenList struct {
	ID                   int64    `gorm:"column:id;primaryKey;autoIncrement"`
	Chain                *string  `gorm:"column:chain;type:varchar(191)"`
	ChainID              *int64   `gorm:"column:chain_id"`
	TokenListCmcID       string   `gorm:"column:token_list_cmc_id;type:varchar(100);not null"`
	Symbol               *string  `gorm:"column:symbol;type:varchar(191)"`
	Name                 *string  `gorm:"column:name;type:varchar(191)"`
	Decimals             *int64   `gorm:"column:decimals"`
	Price                *float64 `gorm:"column:price"`
	Volume24h            *float64 `gorm:"column:volume_24h"`
	VolumeChange24h      *float64 `gorm:"column:volume_change_24h"`
	PercentChange24h     *float64 `gorm:"column:percent_change_24h"`
	MarketCap            *float64 `gorm:"column:market_cap"`
	MarketCapChange24h   *float64 `gorm:"column:market_cap_change_24h"`
	ContractAddress      *string  `gorm:"column:contract_address;type:varchar(191)"`
	LogoSrc1             *string  `gorm:"column:logo_src1;type:varchar(191)"`
	ChainLogoSrc         *string  `gorm:"column:chain_logo_src;type:varchar(191)"`
	Description          *string  `gorm:"column:description;type:text"`
	Urls                 *string  `gorm:"column:urls;type:text"`
	PlatformID           *string  `gorm:"column:platform_id;type:varchar(191)"`
	PlatformName         *string  `gorm:"column:platform_name;type:varchar(191)"`
	PlatformSymbol       *string  `gorm:"column:platform_symbol;type:varchar(191)"`
	PlatformSlug         *string  `gorm:"column:platform_slug;type:varchar(191)"`
	PlatformTokenAddress *string  `gorm:"column:platform_token_address;type:varchar(191)"`
	CirculatingSupply    *float64 `gorm:"column:circulating_supply"`
	TotalSupply          *float64 `gorm:"column:total_supply"`
	LastUpdated          *string  `gorm:"column:last_updated;type:varchar(191)"`
	TotalVolume          *string  `gorm:"column:total_volume;type:varchar(191)"`
}

func (TokenList) TableName() string {
	return "token_list_v2"
}

// GetToken retrieves a token from token_list
func GetToken(ctx context.Context, db *gorm.DB, chainId int64, contractAddr string) error {
	base := db.WithContext(ctx)

	contractAddr = strings.TrimSpace(contractAddr)

	var existing TokenList
	if err := base.Model(&TokenList{}).
		Where("LOWER(contract_address) = LOWER(?) AND chain_id = ?", contractAddr, chainId).
		First(&existing).Error; err == nil {
		return ErrTokenAlreadyExists
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return nil
}

// CreateOrGetToken inserts a token into token_list if it doesn't already exist
func CreateOrGetToken(ctx context.Context, db *gorm.DB, token *TokenList) error {
	base := db.WithContext(ctx)

	if token != nil {
		tokenList := strings.TrimSpace(*token.ContractAddress)
		token.ContractAddress = &tokenList
	}

	var existing TokenList
	if err := base.Model(&TokenList{}).
		Where("LOWER(contract_address) = LOWER(?) AND chain_id = ?", *token.ContractAddress, *token.ChainID).
		First(&existing).Error; err == nil {
		return ErrTokenAlreadyExists
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	if err := base.Model(&TokenList{}).Create(token).Error; err != nil {
		return err
	}
	return nil
}
