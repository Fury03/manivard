// Command manivardd follows deposits to a Manivard deposit contract, asks Umbra for a
// verdict on each, and records them in Postgres.
//
// Configuration is read from the environment:
//
//	DATABASE_URL                 Postgres URL (required)
//	MANIVARD_CONTRACT            deposit contract id, C... (required)
//	MANIVARD_RPC_URL             Stellar RPC (default https://soroban-testnet.stellar.org)
//	MANIVARD_NETWORK_PASSPHRASE  (default the testnet passphrase)
//	MANIVARD_START_LEDGER        ledger to start at when there is no stored cursor
//	                             (default the latest ledger: no backfill)
//	MANIVARD_ALLOW               comma-separated SEP-11 assets Umbra credits without
//	                             asking Assay (default native and Circle's testnet USDC)
//	MANIVARD_ASSAY_URL           base URL of an `assay serve` instance; without it every
//	                             asset not on the allow list is held
//	MANIVARD_HORIZON_URL         Horizon to read issuer flags from (default SDF's Horizon
//	                             for the network; "off" skips the flag check)
//	MANIVARD_HTTP_ADDR           where the demo exchange UI and API listen (default :8080;
//	                             "off" runs the watcher alone)
//	MANIVARD_DEMO_ASSETS         testnet only: CODE=SECRET,... issuer secret seeds of assets
//	                             the page can send to an account on request (5 units each),
//	                             so a visitor can watch Umbra refuse them; unset turns it off.
//	                             Keep it in .env or the environment, never in a file in git.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Fury03/manivard/internal/api"
	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/horizon"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/pay"
	"github.com/Fury03/manivard/internal/rpc"
	"github.com/Fury03/manivard/internal/umbra"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
	"github.com/Fury03/manivard/internal/watcher"
	"github.com/Fury03/manivard/web"
)

const (
	testnetPassphrase = "Test SDF Network ; September 2015"
	testnetRPC        = "https://soroban-testnet.stellar.org"
	mainnetPassphrase = "Public Global Stellar Network ; September 2015"
	// Circle's testnet USDC issuer (https://developers.circle.com/stablecoins/usdc-contract-addresses).
	testnetUSDC = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
	pageLimit   = 200
)

type config struct {
	DatabaseURL string
	Contract    string
	RPCURL      string
	Passphrase  string
	StartLedger uint32 // 0: the latest ledger
	Allow       []asset.Asset
	AssayURL    string
	HorizonURL  string // "" skips the issuer flag check
	HTTPAddr    string // "" serves no UI
	Network     string // "testnet" or "public", for explorer links
	DemoAssets  string // CODE=SECRET,...; testnet only
}

func loadConfig(getenv func(string) string) (config, error) {
	c := config{
		DatabaseURL: getenv("DATABASE_URL"),
		Contract:    getenv("MANIVARD_CONTRACT"),
		RPCURL:      orDefault(getenv("MANIVARD_RPC_URL"), testnetRPC),
		Passphrase:  orDefault(getenv("MANIVARD_NETWORK_PASSPHRASE"), testnetPassphrase),
		AssayURL:    getenv("MANIVARD_ASSAY_URL"),
		HTTPAddr:    orDefault(getenv("MANIVARD_HTTP_ADDR"), ":8080"),
		DemoAssets:  getenv("MANIVARD_DEMO_ASSETS"),
	}
	if c.HTTPAddr == "off" {
		c.HTTPAddr = ""
	}
	c.Network = "testnet"
	if c.Passphrase == mainnetPassphrase {
		c.Network = "public"
	}
	switch h := getenv("MANIVARD_HORIZON_URL"); {
	case h == "off":
	case h != "":
		c.HorizonURL = h
	case c.Passphrase == testnetPassphrase:
		c.HorizonURL = "https://horizon-testnet.stellar.org"
	case c.Passphrase == mainnetPassphrase:
		c.HorizonURL = "https://horizon.stellar.org"
	default:
		return c, errors.New("MANIVARD_HORIZON_URL is not set and there is no default for this network (set it, or \"off\")")
	}
	if c.DemoAssets != "" && c.Passphrase != testnetPassphrase {
		return c, errors.New("MANIVARD_DEMO_ASSETS works on testnet only")
	}
	if c.DatabaseURL == "" {
		return c, errors.New("DATABASE_URL is not set")
	}
	if c.Contract == "" {
		return c, errors.New("MANIVARD_CONTRACT is not set")
	}
	if s := getenv("MANIVARD_START_LEDGER"); s != "" {
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return c, fmt.Errorf("MANIVARD_START_LEDGER: %w", err)
		}
		c.StartLedger = uint32(n)
	}
	for _, s := range strings.Split(orDefault(getenv("MANIVARD_ALLOW"), "native,"+testnetUSDC), ",") {
		a, err := asset.Parse(strings.TrimSpace(s))
		if err != nil {
			return c, fmt.Errorf("MANIVARD_ALLOW: %w", err)
		}
		c.Allow = append(c.Allow, a)
	}
	return c, nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log); err != nil {
		log.Error("manivardd stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	client := rpc.New(cfg.RPCURL, nil)
	q, err := watcher.NewQueryEvents(client, cfg.Contract, pageLimit)
	if err != nil {
		return err
	}
	g, err := watcher.NewGetEvents(client, cfg.Contract, pageLimit)
	if err != nil {
		return err
	}
	store, err := ledger.OpenPostgres(ctx, cfg.DatabaseURL, cfg.Contract)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	defer store.Close()

	start, err := startLedger(ctx, client, store, cfg.StartLedger, log)
	if err != nil {
		return err
	}
	var scanner umbra.Scanner
	if cfg.AssayURL != "" {
		ac := assayclient.New(cfg.AssayURL, nil)
		if m, err := ac.Meta(ctx); err != nil {
			// Not fatal: Umbra holds every deposit Assay cannot answer for.
			log.Error("assay not usable, deposits that need it will be held", "url", cfg.AssayURL, "err", err)
		} else {
			log.Info("assay", "url", cfg.AssayURL, "schema_version", m.SchemaVersion)
		}
		scanner = ac
	} else {
		log.Warn("MANIVARD_ASSAY_URL not set: assets not on the allow list will be held unless their issuer flags quarantine them")
	}
	var issuers umbra.Issuers
	if cfg.HorizonURL != "" {
		issuers = horizon.New(cfg.HorizonURL, nil)
		log.Info("issuer flag check", "horizon", cfg.HorizonURL)
	} else {
		log.Warn("issuer flag check off")
	}
	w := &watcher.Watcher{
		Source: watcher.NewFallback(q, g, log),
		Store:  store,
		Parser: watcher.Parser{Contract: cfg.Contract, Passphrase: cfg.Passphrase},
		Umbra:  umbra.New(umbra.Policy{Allow: cfg.Allow}, scanner, issuers),
		Log:    log,
		Start:  start,
	}
	if cfg.HTTPAddr != "" {
		// The page's wallet send pays allow-listed assets only; the server builds the
		// transfer and relays it once the wallet has signed.
		payable := map[string]bool{}
		for _, a := range cfg.Allow {
			if sac, err := a.ContractID(cfg.Passphrase); err == nil {
				payable[sac] = true
			}
		}
		payments := &pay.Payments{RPC: client, Passphrase: cfg.Passphrase, Contract: cfg.Contract, Assets: payable}
		srv := &api.Server{Store: store, Contract: cfg.Contract, Network: cfg.Network, Passphrase: cfg.Passphrase,
			Allow: cfg.Allow, Hub: api.NewHub(), Pay: payments, Static: web.FS, Log: log}
		if cfg.DemoAssets != "" {
			demo, err := pay.ParseDemo(cfg.DemoAssets, payments, 5_0000000)
			if err != nil {
				return fmt.Errorf("MANIVARD_DEMO_ASSETS: %w", err)
			}
			srv.Demo = demo
			for _, a := range demo.Assets() {
				log.Info("demo asset", "code", a.Code, "issuer", a.Issuer, "sac", a.SAC)
			}
		}
		w.OnRecord = srv.OnRecord()
		httpSrv := &http.Server{Addr: cfg.HTTPAddr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			log.Info("demo exchange listening", "addr", cfg.HTTPAddr)
			if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Error("http server stopped", "err", err)
			}
		}()
		defer func() {
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(sctx)
		}()
	}
	log.Info("manivardd watching", "contract", cfg.Contract, "rpc", cfg.RPCURL, "allow", cfg.Allow)
	return w.Run(ctx)
}

// startLedger checks the stored cursor against the RPC's retention window and picks
// where to begin when there is no cursor. An RPC keeps events for a limited window
// (120,960 ledgers, about 7 days, on the public testnet RPC). If the watcher was down
// longer than that, deposits in the gap cannot be read from this RPC: say so loudly.
func startLedger(ctx context.Context, c *rpc.Client, st ledger.Store, want uint32, log *slog.Logger) (uint32, error) {
	oldest, latest, retention, err := c.Health(ctx)
	if err != nil {
		return 0, fmt.Errorf("rpc health: %w", err)
	}
	log.Info("rpc", "oldest_ledger", oldest, "latest_ledger", latest, "retention_ledgers", retention)
	cur, ok, err := st.Cursor(ctx)
	if err != nil {
		return 0, err
	}
	if ok {
		if cur.Ledger < oldest {
			log.Error("cursor is older than the RPC keeps events: deposits in ledgers before the oldest kept "+
				"were not read and need reconciling from another source",
				"cursor_ledger", cur.Ledger, "oldest_ledger", oldest)
		}
		return 0, nil // the cursor wins
	}
	switch {
	case want == 0:
		return latest, nil
	case want < oldest:
		log.Warn("start ledger is older than the RPC keeps events, starting at the oldest kept",
			"start_ledger", want, "oldest_ledger", oldest)
		return oldest, nil
	default:
		return want, nil
	}
}
