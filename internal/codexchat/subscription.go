// Package codexchat runs personal mail conversations through Codex App Server.
package codexchat

import "regexp"

var zeroCap = regexp.MustCompile(`^0+([.]0+)?$`)

// Allowance is the part of account/rateLimits/read used to gate model work.
// Pointer fields distinguish absent billing information from a verified zero.
type Allowance struct {
	AccountID            string
	OrdinaryUsageAllowed bool
	RateLimits           usageSnapshot
}
type usageSnapshot struct {
	IndividualLimit      *struct{ Limit string }
	PlanType             string
	Primary, Secondary   *struct{ UsedPercent int }
	SpendControlReached  bool
	RateLimitReachedType string
	Credits              struct{ HasCredits, Unlimited *bool }
}

// Included reports whether the provider permits ordinary usage on a personal
// subscription and explicitly reports no paid credit balance.
func (a Allowance) Included() bool {
	switch a.RateLimits.PlanType {
	case "plus", "pro", "prolite", "promax":
	default:
		return false
	}
	r := a.RateLimits
	if r.IndividualLimit == nil || r.blocked() {
		return false
	}
	c := r.Credits
	return a.OrdinaryUsageAllowed && c.HasCredits != nil && !*c.HasCredits && c.Unlimited != nil && !*c.Unlimited
}

// Rolling notifications can omit fields. Only explicit denials override the
// full allowance snapshot already verified for the current turn.
func (r usageSnapshot) blocked() bool {
	return (r.IndividualLimit != nil && !zeroCap.MatchString(r.IndividualLimit.Limit)) || r.SpendControlReached || r.RateLimitReachedType != "" ||
		(r.Primary != nil && r.Primary.UsedPercent >= 100) ||
		(r.Secondary != nil && r.Secondary.UsedPercent >= 100) ||
		(r.Credits.HasCredits != nil && *r.Credits.HasCredits) ||
		(r.Credits.Unlimited != nil && *r.Credits.Unlimited)
}
