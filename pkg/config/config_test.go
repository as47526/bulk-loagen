package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sender = `
tenants:
  default:
    name: Sample Company
    short: Sample
    street: Sample Street 1
    city: Sample City
    noc: Sample NOC
    email: noc@example.com
`

func TestDefaults(t *testing.T) {
	cfg, err := Parse([]byte("netbox-host: netbox.example\nnetbox-token: x\n" + sender))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":8080" || cfg.NetBoxScheme != "https" || cfg.NetBoxAuth != AuthToken ||
		cfg.NetBoxPublicURL != "https://netbox.example" || cfg.NetBoxTimeout != 15*time.Second ||
		cfg.NetBoxSessionCookie != "sessionid" || cfg.Tenants["default"].ExpiryDays != 60 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestExpiryKeys(t *testing.T) {
	for key, want := range map[string]int{"expirydays: 50": 50, "expiry: 40": 40, "expirydays: 30\n    expiry: 40": 30} {
		cfg, err := Parse([]byte("netbox-host: n\nnetbox-token: x\n" + sender + "    " + key + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Tenants["default"].ExpiryDays; got != want {
			t.Errorf("%q: expiry %d, want %d", key, got, want)
		}
	}
}

func TestUpstreamSampleConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NETBOX_HOST", "netbox.example")
	t.Setenv("NETBOX_TOKEN", "x")
	cfg, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tenants["default"].ExpiryDays != 50 {
		t.Errorf("expirydays of the sample not read: %d", cfg.Tenants["default"].ExpiryDays)
	}
}

func TestErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"unknown key":       {"netbox-host: n\nnetbox-token: x\nnetbox-tokn: y\n" + sender, "netbox-tokn"},
		"no host":           {"netbox-token: x\n" + sender, "netbox-host"},
		"no token":          {"netbox-host: n\n" + sender, "netbox-token"},
		"token and forward": {"netbox-host: n\nnetbox-auth: forward\nnetbox-token: x\n" + sender, "not used"},
		"bad auth":          {"netbox-host: n\nnetbox-auth: basic\n" + sender, "netbox-auth"},
		"bad scheme":        {"netbox-host: n\nnetbox-token: x\nnetbox-scheme: ftp\n" + sender, "netbox-scheme"},
		"bad base path":     {"netbox-host: n\nnetbox-token: x\nbase-path: loa\n" + sender, "base-path"},
		"bad public url":    {"netbox-host: n\nnetbox-token: x\nnetbox-public-url: netbox\n" + sender, "netbox-public-url"},
		"no tenants":        {"netbox-host: n\nnetbox-token: x\n", "tenants"},
		"tenant field":      {"netbox-host: n\nnetbox-token: x\n" + strings.Replace(sender, "noc@example.com", "''", 1), "tenants.default.email"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one mentioning %q", name, err, tc.want)
		}
	}
}

func TestForwardAndBasePath(t *testing.T) {
	cfg, err := Parse([]byte("netbox-host: n\nnetbox-auth: forward\nbase-path: /loa/\nnetbox-public-url: https://nb.example/\n" + sender))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BasePath != "/loa" || cfg.NetBoxPublicURL != "https://nb.example" {
		t.Errorf("base path %q, public url %q", cfg.BasePath, cfg.NetBoxPublicURL)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(p, []byte("netbox-host: n\nnetbox-token: x\n"+sender), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err != nil {
		t.Errorf("Load(%s): %v", p, err)
	}
	if _, err := Load(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("missing explicit file did not fail")
	}
}
