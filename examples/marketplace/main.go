// Command marketplace is Kettle & Kiln, a multi-seller marketplace for independent makers.
// It is a product of its own, with its own database, accounts, catalogue, carts, orders,
// seller workspace and admin pages. It takes payment in Stellar through Manivard, which it
// reaches only over HTTP with the public Go SDK (sdk/go): checkout asks Manivard for a payment
// intent, the order page shows the intent's own W... address, and an order becomes paid only when
// a signed Manivard webhook says so (or Manivard itself says so when asked server to server).
//
// Settings (environment):
//
//	DATABASE_URL         the marketplace's own Postgres database (required)
//	MANIVARD_URL         the Manivard server (default http://127.0.0.1:8080)
//	SHOP_ADDR            where the marketplace listens (default 127.0.0.1:8081)
//	SHOP_PUBLIC_URL      how Manivard reaches the marketplace (default http://127.0.0.1:8081)
//	SHOP_ASSET           the payment asset: native, or CODE:ISSUER (default Circle's testnet USDC)
//	SHOP_XLM_PER_USD     with SHOP_ASSET=native, the fixed demo rate in XLM per US dollar (default 1)
//	SHOP_PAY_WINDOW      how long a buyer has to pay (default 30m)
//	SHOP_RECONCILE_AFTER how old an unpaid order must be before Manivard is asked about it (default 10m)
//	SHOP_NETWORK         testnet or public, for explorer links (default testnet)
//	SHOP_SEED            1 fills an empty database with the demonstration catalogue
//	SHOP_DEMO            1 shows the demo accounts and the webhook switch at /demo
//	SHOP_DEMO_PASSWORD   password of the demo buyer and demo seller (default kettle-demo; with SHOP_DEMO=1)
//	SHOP_ADMIN_EMAIL, SHOP_ADMIN_PASSWORD   create an admin account when both are set
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	manivard "github.com/Fury03/manivard/sdk/go"

	"github.com/Fury03/manivard/examples/marketplace/internal/dbwatch"
	"github.com/Fury03/manivard/examples/marketplace/internal/payments"
	"github.com/Fury03/manivard/examples/marketplace/internal/seed"
	"github.com/Fury03/manivard/examples/marketplace/internal/store"
	"github.com/Fury03/manivard/examples/marketplace/internal/web"
)

//go:embed templates static
var assets embed.FS

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("marketplace stopped", "err", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func duration(k, def string) (time.Duration, error) {
	d, err := time.ParseDuration(env(k, def))
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a duration such as 30m", k)
	}
	return d, nil
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is not set: the marketplace keeps its own data in Postgres")
	}
	window, err := duration("SHOP_PAY_WINDOW", "30m")
	if err != nil {
		return err
	}
	reconcileAfter, err := duration("SHOP_RECONCILE_AFTER", "10m")
	if err != nil {
		return err
	}
	rate, ok := new(big.Rat).SetString(env("SHOP_XLM_PER_USD", "1"))
	if !ok || rate.Sign() <= 0 {
		return errors.New("SHOP_XLM_PER_USD must be a positive number such as 1 or 8.5")
	}
	assetID := env("SHOP_ASSET", manivard.USDCTestnet)
	if assetID != manivard.Native {
		rate = big.NewRat(1, 1) // a dollar stablecoin is one to one
	}
	mv := strings.TrimRight(env("MANIVARD_URL", "http://127.0.0.1:8080"), "/")
	public := strings.TrimRight(env("SHOP_PUBLIC_URL", "http://127.0.0.1:8081"), "/")
	demo := env("SHOP_DEMO", "") == "1"
	demoPass := ""
	if demo {
		demoPass = env("SHOP_DEMO_PASSWORD", "kettle-demo")
	}

	st, err := store.Open(ctx, dbURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if env("SHOP_SEED", "") == "1" {
		if err := seed.Run(ctx, st, seed.Options{DemoPassword: demoPass, AdminEmail: os.Getenv("SHOP_ADMIN_EMAIL"), AdminPassword: os.Getenv("SHOP_ADMIN_PASSWORD")}); err != nil {
			return fmt.Errorf("seed: %w", err)
		}
	}

	gw := &payments.Gateway{Client: manivard.New(mv), ManivardURL: mv, PublicURL: public, Asset: assetID, PerUSD: rate, Window: window, Store: st, Log: log}
	gw.Up.Store(true)
	if err := gw.Subscribe(ctx); err != nil {
		return fmt.Errorf("subscribe to Manivard webhooks: %w", err)
	}
	sac := learnSAC(ctx, mv, assetID)

	srv, err := web.New(web.Config{Store: st, Pay: gw, Log: log, Assets: assets, PublicURL: public, ManivardURL: mv, SAC: sac,
		Network: env("SHOP_NETWORK", "testnet"), Demo: demo, DemoPassword: demoPass})
	if err != nil {
		return err
	}
	go dbwatch.Run(ctx, st.Ping, dbwatch.Config{Log: log})
	go gw.Reconcile(ctx, 30*time.Second, reconcileAfter)

	addr := env("SHOP_ADDR", "127.0.0.1:8081")
	hs := &http.Server{Addr: addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	log.Info("Kettle & Kiln listening", "addr", addr, "manivard", mv, "asset", assetID, "webhook", public+"/hooks/manivard", "demo", demo)
	if err := hs.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// learnSAC reads the payment asset's contract id from Manivard's public config, for the
// command-line hint on the payment page. The marketplace works without it.
func learnSAC(ctx context.Context, mv, assetID string) string {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, mv+"/api/config", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var cfg struct {
		Allow []struct{ ID, SAC string } `json:"allow"`
	}
	if json.NewDecoder(resp.Body).Decode(&cfg) != nil {
		return ""
	}
	for _, a := range cfg.Allow {
		if a.ID == assetID {
			return a.SAC
		}
	}
	return ""
}
