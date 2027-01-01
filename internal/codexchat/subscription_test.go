package codexchat_test

import (
	"encoding/json"
	"kuldeep/internal/codexchat"
	"testing"
)

// These are wire fields from Codex App Server's account/rateLimits/read schema.
func TestSubscriptionAllowsOnlyIncludedPersonalUsage(t *testing.T) {
	for _, tt := range []struct {
		name, wire string
		want       bool
	}{
		{"included", `{"ordinaryUsageAllowed":true,"rateLimits":{"individualLimit":{"limit":"0.00"},"planType":"pro","credits":{"hasCredits":false,"unlimited":false}}}`, true},
		{"missing cap", `{"ordinaryUsageAllowed":true,"rateLimits":{"planType":"pro","credits":{"hasCredits":false,"unlimited":false}}}`, false},
		{"unlimited cap", `{"ordinaryUsageAllowed":true,"rateLimits":{"individualLimit":{"limit":"unlimited"},"planType":"pro","credits":{"hasCredits":false,"unlimited":false}}}`, false},
		{"positive cap", `{"ordinaryUsageAllowed":true,"rateLimits":{"individualLimit":{"limit":"1"},"planType":"pro","credits":{"hasCredits":false,"unlimited":false}}}`, false},
		{"no remaining allowance", `{"ordinaryUsageAllowed":false,"rateLimits":{"individualLimit":{"limit":"0.00"},"planType":"pro","credits":{"hasCredits":false,"unlimited":false}}}`, false},
		{"no provider decision", `{"rateLimits":{"individualLimit":{"limit":"0.00"},"planType":"pro","credits":{"hasCredits":false,"unlimited":false}}}`, false},
		{"full usage window", `{"ordinaryUsageAllowed":true,"rateLimits":{"individualLimit":{"limit":"0.00"},"planType":"pro","primary":{"usedPercent":100},"credits":{"hasCredits":false,"unlimited":false}}}`, false},
		{"unknown credits", `{"ordinaryUsageAllowed":true,"rateLimits":{"individualLimit":{"limit":"0.00"},"planType":"pro"}}`, false},
		{"available credits", `{"ordinaryUsageAllowed":true,"rateLimits":{"individualLimit":{"limit":"0.00"},"planType":"plus","credits":{"hasCredits":true,"unlimited":false}}}`, false},
		{"metered workspace", `{"ordinaryUsageAllowed":true,"rateLimits":{"individualLimit":{"limit":"0.00"},"planType":"self_serve_business_usage_based","credits":{"hasCredits":false,"unlimited":false}}}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var limits codexchat.Allowance
			if err := json.Unmarshal([]byte(tt.wire), &limits); err != nil {
				t.Fatal(err)
			}
			if got := limits.Included(); got != tt.want {
				t.Fatalf("Included() = %v, want %v", got, tt.want)
			}
		})
	}
}
