package main

import (
	"bytes"
	chainsPkg "explorer-backend/internal/chains"
	ethchain "explorer-backend/internal/chains/eth"
	tronchain "explorer-backend/internal/chains/tron"
	"explorer-backend/internal/service/tokens"
	txsvc "explorer-backend/internal/service/transaction"
	"explorer-backend/internal/service/wallets"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"explorer-backend/internal/clients/cmc"
	cg "explorer-backend/internal/clients/coingecko"
	"explorer-backend/internal/clients/subgraph/graph"
	"explorer-backend/internal/config"
	"explorer-backend/internal/db"
	"explorer-backend/internal/http/handlers"
	"explorer-backend/internal/http/router"
	// "github.com/joho/godotenv"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// ==============================
// GLOBAL PANIC + SIGNAL RECOVERY
// ==============================

func setupSignalHandler() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGSEGV, syscall.SIGABRT)

	go func() {
		for sig := range sigCh {
			switch sig {
			case syscall.SIGSEGV, syscall.SIGABRT:
				logPanic(fmt.Sprintf("Fatal Signal: %v", sig))
				os.Exit(2)
			case syscall.SIGINT, syscall.SIGTERM:
				log.Printf("Received signal: %v, shutting down gracefully...", sig)
				os.Exit(0)
			}
		}
	}()
}

func logPanic(context string) {
	var buf bytes.Buffer
	buf.WriteString("=== PANIC OR SIGNAL RECOVERED ===\n")
	buf.WriteString(fmt.Sprintf("Time: %s\n", time.Now().Format(time.RFC3339)))
	if context != "" {
		buf.WriteString(fmt.Sprintf("Context: %s\n", context))
	}
	buf.WriteString("Stack Trace:\n")
	buf.Write(debug.Stack())
	buf.WriteString("\n===============================\n")
	log.Printf("%s", buf.String())
}

// safeGo runs a goroutine with panic recovery
func safeGo(name string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logPanic(fmt.Sprintf("goroutine %s panic: %v", name, r))
			}
		}()
		fn()
	}()
}

// ==============================
// HTTP RECOVERY MIDDLEWARE
// ==============================

func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logPanic(fmt.Sprintf("HTTP panic: %v", rec))
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func runTestDB() (*gorm.DB, error) {
	fmt.Println("Connecting to Local explorer_db...")

	dsn := "root:Root@123@tcp(127.0.0.1:3306)/explorer_db?parseTime=true"
	gdb, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to explorer_db: %w", err)
	}

	sqlDB, err := gdb.DB()
	if err != nil {
		return nil, fmt.Errorf("failed to get sql.DB from gorm.DB: %w", err)
	}

	// Optional: ping to verify the connection
	if err := sqlDB.Ping(); err != nil {
		return nil, fmt.Errorf("database ping failed: %w", err)
	} else {
		fmt.Println("DB Ping successfully!")
	}

	fmt.Println("✅ Connected to explorer_db successfully!")
	return gdb, nil
}

func main() {

	log.SetFlags(log.LstdFlags | log.Lshortfile)

	defer func() {
		if r := recover(); r != nil {
			logPanic(fmt.Sprintf("Uncaught panic in main: %v", r))
		}
	}()

	setupSignalHandler()

	//fetching envs from os environments
	// err := godotenv.Load("cfg.env")
	// if err != nil {
	// 	log.Fatalf("Error loading .env file: %v", err)
	// }

	// Connect to database and run automigrations
	gdb, err := db.Connect()
	if err != nil {
		log.Printf("Failed to Connecet to Global DB err: %v", err)
		gdb, err = runTestDB()
		if err != nil {
			log.Fatalf("Failed to Connecet to Local DB err: %v", err)
		}
		//log.Fatalf("db connect error: %v", err)
	}

	if err := db.AutoMigrate(gdb); err != nil {
		log.Fatalf("db automigrate error: %v", err)
	}

	//Initialising the Services
	walletSvc := wallets.NewService(gdb)

	// Initialize MainNet & TestNet adapters with placeholder RPC configs (QuickNode URLs/API keys to be provided via env)
	config.Load()

	// Shared cross-chain clients
	cmcKey := os.Getenv("CMC_API_KEY")
	cmcClient := cmc.New(cmcKey)
	cmcIDsCache := make(map[string]string)

	coinGeckoKey := os.Getenv("COINGECKO_API_KEY")
	coinGeckoUrl := os.Getenv("COINGECKO_URL")
	cgClient, err := cg.NewClient(coinGeckoUrl, coinGeckoKey)
	if err != nil {
		log.Fatalf("coinGecko client initialization error: %v", err)
	}

	//Initialize the price service
	priceService := tokens.NewService(cmcClient, gdb, cmcIDsCache)
	subgraphClient := graph.New()
	walletSvc.Prices = priceService

	ethAdapter := ethchain.New(*config.EthCfg, walletSvc.Prices)
	tronAdapter := tronchain.NewWithRPC(*config.TronCfg, walletSvc.Prices)

	// Services and handlers
	txService := txsvc.NewService(ethAdapter, tronAdapter, walletSvc, cmcClient, cgClient)
	txHandler := handlers.NewTxHandler(txService)

	// Register built-in adapters
	chainsPkg.Register("mainnet", ethchain.New(*config.EthCfg, priceService))
	chainsPkg.Register("mainnet", tronchain.NewWithRPC(*config.TronCfg, priceService))

	chainsPkg.Register("testnet", ethchain.New(*config.EthTestCfg, priceService))
	chainsPkg.Register("testnet", tronchain.NewWithRPC(*config.TronTestCfg, priceService))

	// Build handlers with Dependencies
	h := &handlers.Handlers{ //
		DB:               gdb,
		TokenService:     priceService,
		SubgraphClient:   subgraphClient,
		WalletService:    walletSvc,
		TxHanslerService: txHandler,
	}

	// Ensure wallet service has initialized adapters
	if h.WalletService != nil {
		h.WalletService.EthAdapter = ethAdapter
		h.WalletService.TronAdapter = tronAdapter
		// Initialize pricing service on wallet service as well
		if h.TokenService != nil {
			h.WalletService.Prices = h.TokenService
		}
	}

	// Build router with /api/* subpaths
	mux := router.NewMux(h)
	handler := recoverMiddleware(mux)

	addr := ":3333"
	log.Printf("server listening on %s", addr)
	//log.Fatal(http.ListenAndServe(addr, mux))

	// Run HTTP server safely
	safeGo("http-server", func() {
		if err := http.ListenAndServe(addr, handler); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	})

	// Keep process alive
	select {}

}
