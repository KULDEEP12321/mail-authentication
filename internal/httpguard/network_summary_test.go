package httpguard

import (
	"slices"
	"testing"
)

// The Network page warns about each risky combination, and only when it's
// there: plain HTTP sign-in on the local network, a reverse proxy Kuldeep can
// be reached around, and allowed networks that may turn away Microsoft.
func TestNetworkSummaryWarnings(t *testing.T) {
	load := func(t *testing.T, env map[string]string) *Config {
		t.Helper()
		for _, name := range []string{"KULDEEP_ADDR", "KULDEEP_BASE_URL", "KULDEEP_ALLOW_UNAUTHENTICATED_REMOTE", "KULDEEP_ALLOW_INSECURE_LAN", "KULDEEP_ALLOWED_CIDRS",
			"KULDEEP_TRUSTED_PROXY_CIDRS", "KULDEEP_OUTLOOK_WEBHOOKS", "KULDEEP_OUTLOOK_WEBHOOK_URL", "KULDEEP_OUTLOOK_WEBHOOKS_SKIP_ALLOWED_CIDRS"} {
			t.Setenv(name, env[name])
		}
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	for _, tc := range []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"defaults", nil, nil},
		{"plain HTTP on the local network", map[string]string{"KULDEEP_ADDR": "0.0.0.0:8090", "KULDEEP_BASE_URL": "http://192.168.0.10:8090", "KULDEEP_ALLOW_INSECURE_LAN": "true", "KULDEEP_ALLOWED_CIDRS": "192.168.0.0/24"},
			[]string{NetworkWarningInsecureLAN}},
		{"reachable around the proxy", map[string]string{"KULDEEP_ADDR": "0.0.0.0:8090", "KULDEEP_BASE_URL": "https://mail.example.test", "KULDEEP_TRUSTED_PROXY_CIDRS": "10.0.0.5/32"},
			[]string{NetworkWarningDirectBehindProxy}},
		{"proxy on this computer", map[string]string{"KULDEEP_ADDR": "127.0.0.1:8090", "KULDEEP_BASE_URL": "https://mail.example.test", "KULDEEP_TRUSTED_PROXY_CIDRS": "127.0.0.1/32"}, nil},
		{"proxy with allowed networks", map[string]string{"KULDEEP_ADDR": "0.0.0.0:8090", "KULDEEP_BASE_URL": "https://mail.example.test", "KULDEEP_TRUSTED_PROXY_CIDRS": "10.0.0.5/32", "KULDEEP_ALLOWED_CIDRS": "10.0.0.0/8"}, nil},
		{"webhooks behind allowed networks", map[string]string{"KULDEEP_BASE_URL": "https://mail.example.test", "KULDEEP_OUTLOOK_WEBHOOKS": "true", "KULDEEP_ALLOWED_CIDRS": "10.0.0.0/8"},
			[]string{NetworkWarningWebhooksAllowlist}},
		{"webhooks let past", map[string]string{"KULDEEP_BASE_URL": "https://mail.example.test", "KULDEEP_OUTLOOK_WEBHOOKS": "true", "KULDEEP_ALLOWED_CIDRS": "10.0.0.0/8", "KULDEEP_OUTLOOK_WEBHOOKS_SKIP_ALLOWED_CIDRS": "true"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			summary := load(t, tc.env).Summary(true)
			if !slices.Equal(summary.Warnings, tc.want) {
				t.Fatalf("warnings = %v, want %v", summary.Warnings, tc.want)
			}
		})
	}

	// Without sign-in there's no sign-in cookie to warn about; the summary
	// says what's set.
	summary := load(t, map[string]string{"KULDEEP_ADDR": "0.0.0.0:8090", "KULDEEP_BASE_URL": "http://192.168.0.10:8090", "KULDEEP_ALLOW_INSECURE_LAN": "true",
		"KULDEEP_ALLOWED_CIDRS": "192.168.0.0/24", "KULDEEP_TRUSTED_PROXY_CIDRS": "192.168.0.2/32"}).Summary(false)
	if len(summary.Warnings) != 0 || summary.HTTPS || summary.ListensOnLoopback || !summary.AllowInsecureLAN ||
		!slices.Equal(summary.AllowedCIDRs, []string{"192.168.0.0/24"}) || !slices.Equal(summary.TrustedProxyCIDRs, []string{"192.168.0.2/32"}) {
		t.Fatalf("summary = %+v", summary)
	}
	if (*Config)(nil).Summary(true).BaseURL != "" {
		t.Fatal("no configuration has an address")
	}
}
