// Command manivardd follows deposits to a Manivard deposit contract and runs each through
// the deposit lifecycle: attribution, Umbra's decision under a versioned policy, and a
// balanced journal entry, all recorded in Postgres. It also serves the /v1 API and the
// demo exchange.
//
// Configuration is read from the environment:
//
//	DATABASE_URL                 Postgres URL (required)
//	MANIVARD_CONTRACT            deposit contract id, C... (required)
//	MANIVARD_RPC_URL             Stellar RPC (default https://soroban-testnet.stellar.org)
//	MANIVARD_NETWORK_PASSPHRASE  (default the testnet passphrase)
//	MANIVARD_START_LEDGER        ledger to start at when there is no stored cursor
//	                             (default the latest ledger: no backfill)
//	MANIVARD_POLICY              Umbra policy, as id/vN of a released policy in
//	                             internal/umbra/policies (default manivard-testnet/v2 on
//	                             testnet, manivard-public/v2 on mainnet)
//	MANIVARD_ASSAY_URL           base URL of an `assay serve` instance; without it every
//	                             asset not on the allow list is held
//	MANIVARD_HORIZON_URL         Horizon to read issuer flags from (default SDF's Horizon
//	                             for the network; "off" skips the flag check)
//	MANIVARD_HTTP_ADDR           where the demo exchange UI and API listen (default :8080;
//	                             "off" runs the watcher alone)
//	MANIVARD_WEBHOOK_ALLOW_PRIVATE  "1" lets webhooks go to loopback and private addresses
//	                             (local development and compose); by default they are refused
//	MANIVARD_WEBHOOK_MAX_ATTEMPTS  attempts before a delivery fails (default 8)
//	MANIVARD_WEBHOOK_BACKOFF     wait after the first failed attempt, a Go duration such as 2s;
//	                             it doubles each time, at most 1h (default 10s). The demo
//	                             scripts shorten both so a failure shows in seconds.
//	MANIVARD_REDRIVE_AFTER       least time between two re-drives of one failed delivery by the
//	                             reconciler, a Go duration (default 10m). The demo scripts set 5s:
//	                             otherwise a pass that re-drives while the shop's endpoint is still
//	                             down blocks the re-drive that would work once it is back.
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
	"github.com/Fury03/manivard/internal/chainread"
	"github.com/Fury03/manivard/internal/dbwatch"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/horizon"
	"github.com/Fury03/manivard/internal/intelligence/assistant"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/pay"
	"github.com/Fury03/manivard/internal/reconciliation"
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
	pageLimit         = 200
)

type config struct {
	DatabaseURL string
	Contract    string
	RPCURL      string
	Passphrase  string
	StartLedger uint32 // 0: the latest ledger
	Policy      umbra.Policy
	AssayURL    string
	HorizonURL  string // "" skips the issuer flag check
	HTTPAddr    string // "" serves no UI
	Network     string // "testnet" or "public", for explorer links
	DemoAssets  string // CODE=SECRET,...; testnet only
	// ChainCheck is false when MANIVARD_CHAIN_CHECK=off: reconciliation then does not compare
	// the contract's balances with the journal.
	ChainCheck bool
	// OperatorToken guards recording refunds and sweeps; empty leaves them open.
	OperatorToken string
	// LLMKey and LLMModel turn on the assistant's free-form questions and rewording. The
	// key lives only in the environment (.env); with none, everything else still works.
	LLMKey   string
	LLMModel string
	// WebhookAllowPrivate lets webhooks reach loopback and private addresses.
	WebhookAllowPrivate bool
	// WebhookMaxAttempts and WebhookBackoff tune delivery retries; zero keeps the defaults.
	WebhookMaxAttempts int
	WebhookBackoff     time.Duration
	// RedriveAfter tunes the reconciler's re-drive spacing; zero keeps the default.
	RedriveAfter time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	c := config{
		DatabaseURL:   getenv("DATABASE_URL"),
		Contract:      getenv("MANIVARD_CONTRACT"),
		RPCURL:        orDefault(getenv("MANIVARD_RPC_URL"), testnetRPC),
		Passphrase:    orDefault(getenv("MANIVARD_NETWORK_PASSPHRASE"), testnetPassphrase),
		AssayURL:      getenv("MANIVARD_ASSAY_URL"),
		HTTPAddr:      orDefault(getenv("MANIVARD_HTTP_ADDR"), ":8080"),
		DemoAssets:    getenv("MANIVARD_DEMO_ASSETS"),
		OperatorToken: getenv("MANIVARD_OPERATOR_TOKEN"),
		ChainCheck:    getenv("MANIVARD_CHAIN_CHECK") != "off",
		LLMKey:        getenv("MANIVARD_LLM_API_KEY"),
		LLMModel:      getenv("MANIVARD_LLM_MODEL"),
	}
	switch v := getenv("MANIVARD_WEBHOOK_ALLOW_PRIVATE"); v {
	case "", "0":
	case "1":
		c.WebhookAllowPrivate = true
	default:
		return c, fmt.Errorf("MANIVARD_WEBHOOK_ALLOW_PRIVATE is %q: set 1 or leave it unset", v)
	}
	if v := getenv("MANIVARD_WEBHOOK_MAX_ATTEMPTS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return c, fmt.Errorf("MANIVARD_WEBHOOK_MAX_ATTEMPTS is %q: a whole number of at least 1", v)
		}
		c.WebhookMaxAttempts = n
	}
	if v := getenv("MANIVARD_WEBHOOK_BACKOFF"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("MANIVARD_WEBHOOK_BACKOFF is %q: a positive duration such as 2s", v)
		}
		c.WebhookBackoff = d
	}
	if v := getenv("MANIVARD_REDRIVE_AFTER"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("MANIVARD_REDRIVE_AFTER is %q: a positive duration such as 5s", v)
		}
		c.RedriveAfter = d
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
	if getenv("MANIVARD_ALLOW") != "" {
		return c, errors.New("MANIVARD_ALLOW was replaced by versioned policy files: set MANIVARD_POLICY (see internal/umbra/policies)")
	}
	name := getenv("MANIVARD_POLICY")
	if name == "" {
		name = "manivard-testnet/v2"
		if c.Network == "public" {
			name = "manivard-public/v2"
		}
	}
	id, v, ok := strings.Cut(name, "/v")
	version, err := strconv.Atoi(v)
	if !ok || err != nil {
		return c, fmt.Errorf("MANIVARD_POLICY %q: want id/vN, one of %v", name, umbra.ReleasedPolicies())
	}
	if c.Policy, err = umbra.LoadPolicy(id, version); err != nil {
		return c, fmt.Errorf("MANIVARD_POLICY: %w; released: %v", err, umbra.ReleasedPolicies())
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
	// A stalled database leaves every handler waiting; exit so Fly restarts the machine.
	go dbwatch.Run(ctx, store.Ping, dbwatch.Config{Log: log})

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
	machine := &lifecycle.Machine{Store: store, Umbra: umbra.New(cfg.Policy, scanner, issuers), Log: log}
	// Webhooks: every change wakes the dispatcher, which also polls every second.
	wake := make(chan struct{}, 1)
	nudge := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	dispatcher := &events.Dispatcher{Store: store, Client: events.PublicClient(10 * time.Second), Log: log}
	if cfg.WebhookAllowPrivate {
		dispatcher.Client = &http.Client{Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		log.Warn("webhooks may go to loopback and private addresses (MANIVARD_WEBHOOK_ALLOW_PRIVATE=1)")
	}
	if cfg.WebhookMaxAttempts > 0 {
		dispatcher.MaxAttempts = cfg.WebhookMaxAttempts
	}
	if base := cfg.WebhookBackoff; base > 0 {
		dispatcher.Backoff = func(n int) time.Duration {
			d := base
			for i := 1; i < n && d < time.Hour; i++ {
				d *= 2
			}
			return min(d, time.Hour)
		}
	}
	machine.OnChange = func(lifecycle.Deposit) { nudge() }
	reconciler := &reconciliation.Reconciler{Store: store, Machine: machine, Log: log, RedriveAfter: cfg.RedriveAfter}
	if cfg.ChainCheck {
		reconciler.Chain = &chainread.Reader{RPC: client, Passphrase: cfg.Passphrase, Contract: cfg.Contract}
	}
	w := &watcher.Watcher{
		Source:    watcher.NewFallback(q, g, log),
		Store:     store,
		Parser:    watcher.Parser{Contract: cfg.Contract, Passphrase: cfg.Passphrase},
		Lifecycle: machine,
		Log:       log,
		Start:     start,
	}
	if cfg.HTTPAddr != "" {
		// The page's wallet send pays allow-listed assets only; the server builds the
		// transfer and relays it once the wallet has signed.
		payable := map[string]bool{}
		for _, a := range cfg.Policy.Allow {
			if sac, err := a.ContractID(cfg.Passphrase); err == nil {
				payable[sac] = true
			}
		}
		payments := &pay.Payments{RPC: client, Passphrase: cfg.Passphrase, Contract: cfg.Contract, Assets: payable}
		srv := &api.Server{Store: store, Contract: cfg.Contract, Network: cfg.Network, Passphrase: cfg.Passphrase,
			Allow: cfg.Policy.Allow, Hub: api.NewHub(), Pay: payments, Static: web.FS, Log: log, WakeDispatcher: nudge, Reconciler: reconciler, Machine: machine, OperatorToken: cfg.OperatorToken,
			Chain:    &chainread.Confirmer{RPC: client, Contract: cfg.Contract},
			PolicyID: cfg.Policy.ID, PolicyVersion: cfg.Policy.Version, PolicyHash: cfg.Policy.Hash()}
		if cfg.LLMKey != "" {
			srv.Assistant = &assistant.Assistant{Cat: srv.Catalogue(), LLM: &assistant.Client{Key: cfg.LLMKey, Model: cfg.LLMModel}}
		}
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
		publish := srv.OnChange()
		machine.OnChange = func(d lifecycle.Deposit) { publish(d); nudge() }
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
	log.Info("manivardd watching", "contract", cfg.Contract, "rpc", cfg.RPCURL,
		"policy", fmt.Sprintf("%s v%d", cfg.Policy.ID, cfg.Policy.Version), "policy_hash", cfg.Policy.Hash(), "allow", cfg.Policy.Allow)
	// The runner finishes deposits a crash left mid-way, re-checks holds whose evidence
	// may have arrived, and expires payment intents.
	go machine.Run(ctx)
	go dispatcher.Run(ctx, wake)
	go reconciler.Run(ctx)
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
