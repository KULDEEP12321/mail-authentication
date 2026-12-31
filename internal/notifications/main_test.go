package notifications

import (
	"os"
	"testing"

	"kuldeep/internal/handler"
	"kuldeep/internal/netguard/netguardtest"
)

// The push tests start the same Kuldeep as the end-to-end tests in
// internal/e2e, so they set up the network the same way.
func TestMain(m *testing.M) {
	netguardtest.FollowDefaultTransport()
	handler.RequireDAVProxyChoiceForTests()
	os.Exit(m.Run())
}
