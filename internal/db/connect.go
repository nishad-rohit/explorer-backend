package db

import (
	"fmt"
	"log"
	"os"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Connect opens a GORM DB connection using the DATABASE_URL env var.
func Connect() (*gorm.DB, error) {
	dsn := os.Getenv("DATABASE_URL")
	log.Printf("Connecting to database: %s", dsn)
	if dsn == "" {
		return nil, fmt.Errorf("DATABASE_URL is not set")
	}
	gdb, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, err
	}
	return gdb, nil
}

// AutoMigrate runs GORM automigrations for our models.
func AutoMigrate(gdb *gorm.DB) error {
	return gdb.AutoMigrate(&Wallet{}, &WalletAddress{}, &TokenList{})
}
