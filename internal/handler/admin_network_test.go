package handler

import (
	"net/http"
	"strings"
	"testing"

	"kuldeep/internal/httpguard"
	"kuldeep/internal/views"
)

// The Network page shows the address and network settings Kuldeep started
// with, and a warning for a risky one saying what to change.
func TestAdminNetworkPage(t *testing.T) {
	f := newOwnedAdminDiagnosticFixture(t)
	if response := f.request(views.AdminNetworkPath); response.Code != http.StatusNotFound {
		t.Fatalf("Network page without the server's settings = %d", response.Code)
	}

	for name, value := range map[string]string{"KULDEEP_ADDR": "0.0.0.0:8090", "KULDEEP_BASE_URL": "https://mail.example.test", "KULDEEP_ALLOW_UNAUTHENTICATED_REMOTE": "",
		"KULDEEP_ALLOW_INSECURE_LAN": "", "KULDEEP_ALLOWED_CIDRS": "", "KULDEEP_TRUSTED_PROXY_CIDRS": "10.0.0.5/32", "KULDEEP_OUTLOOK_WEBHOOKS": "",
		"KULDEEP_OUTLOOK_WEBHOOK_URL": "", "KULDEEP_OUTLOOK_WEBHOOKS_SKIP_ALLOWED_CIDRS": ""} {
		t.Setenv(name, value)
	}
	network, err := httpguard.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	f.admin.SetNetworkConfig(network)
	response := f.request(views.AdminNetworkPath)
	body := strings.Join(strings.Fields(response.Body.String()), " ")
	if response.Code != http.StatusOK {
		t.Fatalf("Network page = %d", response.Code)
	}
	for _, want := range []string{
		`data-admin-navigation-label="Network"`,
		`data-admin-network-base-url>https://mail.example.test</code>`, "https: connections are encrypted",
		"0.0.0.0:8090", "Other computers on the network can connect directly.",
		"Any network", "10.0.0.5/32", "KULDEEP_TRUSTED_PROXY_CIDRS",
		`data-admin-network-warning="direct_behind_proxy"`, "Kuldeep can be reached around your reverse proxy",
		"Outlook mailboxes are checked for changes regularly instead.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the Network page is missing %s", want)
		}
	}
	if strings.Contains(body, "data-admin-network-webhook-url") {
		t.Error("the Network page shows an announcement address with announcements off")
	}
}
