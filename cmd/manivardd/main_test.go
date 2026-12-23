package main

import (
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	base := map[string]string{
		"DATABASE_URL":      "postgres://x",
		"MANIVARD_CONTRACT": "CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K",
	}
	env := func(extra map[string]string) func(string) string {
		return func(k string) string {
			if v, ok := extra[k]; ok {
				return v
			}
			return base[k]
		}
	}
	c, err := loadConfig(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.RPCURL != testnetRPC || c.Passphrase != testnetPassphrase || c.StartLedger != 0 {
		t.Errorf("defaults %+v", c)
	}
	if c.Policy.ID != "manivard-testnet" || c.Policy.Version != 2 || len(c.Policy.Allow) != 2 || !c.Policy.Allow[0].IsNative() ||
		c.Policy.Allow[1].String() != "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5" {
		t.Errorf("default policy %+v", c.Policy)
	}
	if c, err := loadConfig(env(map[string]string{"MANIVARD_NETWORK_PASSPHRASE": mainnetPassphrase})); err != nil || c.Policy.ID != "manivard-public" {
		t.Errorf("mainnet policy: %+v %v", c.Policy, err)
	}

	if _, err := loadConfig(env(map[string]string{"MANIVARD_DEMO_ASSETS": "TRAP=S...",
		"MANIVARD_NETWORK_PASSPHRASE": mainnetPassphrase})); err == nil {
		t.Error("demo assets accepted on mainnet")
	}
	if c, err := loadConfig(env(map[string]string{"MANIVARD_DEMO_ASSETS": "TRAP=S..."})); err != nil || c.DemoAssets == "" {
		t.Errorf("demo assets on testnet: %v", err)
	}

	if c.HorizonURL != "https://horizon-testnet.stellar.org" {
		t.Errorf("default Horizon %q", c.HorizonURL)
	}
	if c, _ := loadConfig(env(map[string]string{"MANIVARD_HORIZON_URL": "off"})); c.HorizonURL != "" {
		t.Errorf("off: %q", c.HorizonURL)
	}
	if _, err := loadConfig(env(map[string]string{"MANIVARD_NETWORK_PASSPHRASE": "Standalone Network ; February 2017"})); err == nil {
		t.Error("unknown network without a Horizon URL accepted")
	}
	c, err = loadConfig(env(map[string]string{"MANIVARD_START_LEDGER": "123", "MANIVARD_POLICY": "manivard-public/v1"}))
	if err != nil || c.StartLedger != 123 || c.Policy.ID != "manivard-public" {
		t.Errorf("got %+v, %v", c, err)
	}

	if c, err := loadConfig(env(map[string]string{"MANIVARD_WEBHOOK_ALLOW_PRIVATE": "1"})); err != nil || !c.WebhookAllowPrivate {
		t.Errorf("MANIVARD_WEBHOOK_ALLOW_PRIVATE=1: %+v %v", c.WebhookAllowPrivate, err)
	}
	if c, _ := loadConfig(env(nil)); c.WebhookAllowPrivate {
		t.Error("private webhook addresses allowed by default")
	}

	for k, v := range map[string]string{
		"DATABASE_URL":                   "",
		"MANIVARD_CONTRACT":              "",
		"MANIVARD_START_LEDGER":          "-1",
		"MANIVARD_ALLOW":                 "native", // replaced by policy files
		"MANIVARD_POLICY":                "manivard-testnet/v9",
		"MANIVARD_WEBHOOK_ALLOW_PRIVATE": "yes",
	} {
		if _, err := loadConfig(env(map[string]string{k: v})); err == nil || !strings.Contains(err.Error(), k) && v != "" {
			t.Errorf("%s=%q: err %v", k, v, err)
		}
	}
}

func TestRedriveAfterConfig(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			switch k {
			case "DATABASE_URL":
				return "postgres://x"
			case "MANIVARD_CONTRACT":
				return "CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K"
			case "MANIVARD_REDRIVE_AFTER":
				return v
			}
			return ""
		}
	}
	if c, err := loadConfig(env("")); err != nil || c.RedriveAfter != 0 {
		t.Errorf("unset keeps the reconciler's default: %v %v", c.RedriveAfter, err)
	}
	if c, err := loadConfig(env("5s")); err != nil || c.RedriveAfter.Seconds() != 5 {
		t.Errorf("5s: %v %v", c.RedriveAfter, err)
	}
	for _, bad := range []string{"soon", "0s", "-1s"} {
		if _, err := loadConfig(env(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
