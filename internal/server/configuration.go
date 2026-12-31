package server

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"kuldeep/internal/auth"
	"kuldeep/internal/googlefonts"
	"kuldeep/internal/httpguard"
	"kuldeep/internal/mail"
	"kuldeep/internal/mail/imap"
	"kuldeep/internal/mailauth"
	"kuldeep/internal/models"
)

// configurationInputs are the settings as the server parsed them at start,
// for System → Configuration.
type configurationInputs struct {
	// managed is set in managed mode, the only one that uses the sync and
	// IDLE limits and the open database limit.
	managed      bool
	databasePath string
	shutdown     time.Duration
	http         *httpguard.Config
	auth         *auth.Config
	mailbox      *mailauth.Config
	// capacity is the running mail service's limits, in managed mode.
	capacity        mail.UserIMAPCapacity
	maxOpenStores   int
	vapidPublicKey  string
	vapidSubject    string
	diagnostics     diagnosticsConfig
	avatarProviders map[string]bool
	// lookup reads the environment; nil is os.LookupEnv.
	lookup func(string) (string, bool)
}

// configurationNotShown are variables Kuldeep's code reads that the page
// leaves out on purpose. GO_ENV is set by the release image and only
// decides how Kuldeep caches its own scripts and styles. The KULDEEP_ADMIN_
// ones are read by "kuldeep admin users" and "kuldeep admin groups", on
// whatever computer they run, never by the server. Variables read only by
// tests never need listing.
var configurationNotShown = []string{"GO_ENV", "KULDEEP_ADMIN_URL", "KULDEEP_ADMIN_TOKEN", "KULDEEP_ADMIN_TOKEN_FILE"}

// configurationSettings lists every environment variable an administrator
// can set, in the order System → Configuration shows them, with the value
// in effect. Secrets only say whether they are set.
func configurationSettings(in configurationInputs) []models.ConfigSetting {
	lookup := in.lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	env := func(name string) string {
		value, _ := lookup(name)
		return strings.TrimSpace(value)
	}
	set := func(name string) bool { return env(name) != "" }

	var list []models.ConfigSetting
	value := func(group, name, value string) {
		list = append(list, models.ConfigSetting{Name: name, Group: group, Value: value, FromEnvironment: set(name)})
	}
	word := func(group, name, word string) {
		list = append(list, models.ConfigSetting{Name: name, Group: group, Word: word, FromEnvironment: set(name)})
	}
	onOff := func(group, name string, on bool) {
		if on {
			word(group, name, models.ConfigValueOn)
		} else {
			word(group, name, models.ConfigValueOff)
		}
	}
	secret := func(group, name string) {
		if set(name) {
			word(group, name, models.ConfigValueSet)
		} else {
			word(group, name, models.ConfigValueNotSet)
		}
	}
	// plain shows a value that isn't secret as the environment gave it.
	plain := func(group, name string) {
		if v := env(name); v != "" {
			value(group, name, v)
		} else {
			word(group, name, models.ConfigValueNotSet)
		}
	}
	managedNumber := func(group, name string, n int) {
		if in.managed {
			value(group, name, strconv.Itoa(n))
		} else {
			word(group, name, models.ConfigValueUnused)
		}
	}

	network := in.http.Summary(in.auth != nil && in.auth.Enabled)

	g := models.ConfigGroupServer
	value(g, "KULDEEP_ADDR", network.ListenAddr)
	value(g, "KULDEEP_BASE_URL", network.BaseURL)
	value(g, "KULDEEP_DB_PATH", in.databasePath)
	mode := auth.ModeOpen
	if in.auth != nil {
		mode = in.auth.AuthenticationMode()
	}
	value(g, "KULDEEP_AUTH_MODE", string(mode))
	if set("KULDEEP_AUTH_ENABLED") && !set("KULDEEP_AUTH_MODE") {
		value(g, "KULDEEP_AUTH_ENABLED", env("KULDEEP_AUTH_ENABLED"))
	} else {
		word(g, "KULDEEP_AUTH_ENABLED", models.ConfigValueUnused)
	}
	if set("KULDEEP_SECRET_KEY") {
		word(g, "KULDEEP_SECRET_KEY", models.ConfigValueSet)
	} else {
		word(g, "KULDEEP_SECRET_KEY", models.ConfigValueGenerated)
	}
	secret(g, "KULDEEP_SETUP_TOKEN")
	prevent, _ := strconv.ParseBool(env("KULDEEP_PREVENT_STORAGE_CONVERSION"))
	onOff(g, "KULDEEP_PREVENT_STORAGE_CONVERSION", prevent)
	openBrowser, _ := strconv.ParseBool(env("KULDEEP_OPEN_BROWSER"))
	onOff(g, "KULDEEP_OPEN_BROWSER", openBrowser)
	value(g, "KULDEEP_SHUTDOWN_TIMEOUT", in.shutdown.String())

	g = models.ConfigGroupNetwork
	if len(network.AllowedCIDRs) > 0 {
		value(g, "KULDEEP_ALLOWED_CIDRS", strings.Join(network.AllowedCIDRs, ", "))
	} else {
		word(g, "KULDEEP_ALLOWED_CIDRS", models.ConfigValueAnyNetwork)
	}
	if len(network.TrustedProxyCIDRs) > 0 {
		value(g, "KULDEEP_TRUSTED_PROXY_CIDRS", strings.Join(network.TrustedProxyCIDRs, ", "))
	} else {
		word(g, "KULDEEP_TRUSTED_PROXY_CIDRS", models.ConfigValueNone)
	}
	onOff(g, "KULDEEP_ALLOW_INSECURE_LAN", network.AllowInsecureLAN)
	onOff(g, "KULDEEP_ALLOW_UNAUTHENTICATED_REMOTE", network.AllowUnauthenticatedRemote)

	g = models.ConfigGroupCapacity
	managedNumber(g, "KULDEEP_SYNC_MAX_CONCURRENT", in.capacity.Workers)
	managedNumber(g, "KULDEEP_SYNC_MAX_PER_SERVER", in.capacity.PerServerLimit)
	managedNumber(g, "KULDEEP_IDLE_MAX", in.capacity.IdleLimit)
	managedNumber(g, "KULDEEP_IDLE_MAX_PER_SERVER", in.capacity.IdlePerServerLimit)
	if start, ceiling := imap.IdleMailboxStart(), imap.IdleMailboxCeiling(); start == ceiling {
		value(g, "KULDEEP_IDLE_MAX_PER_MAILBOX", strconv.Itoa(start))
	} else {
		value(g, "KULDEEP_IDLE_MAX_PER_MAILBOX", strconv.Itoa(start)+"–"+strconv.Itoa(ceiling))
	}
	managedNumber(g, "KULDEEP_USER_DB_MAX_OPEN", in.maxOpenStores)
	onOff(g, "KULDEEP_GMAIL_API_POLL", mail.GmailAPIPollEnabled())
	value(g, "KULDEEP_GMAIL_ACTIVE_POLL_INTERVAL_SECONDS", strconv.Itoa(int(mail.GmailAPIActivePollInterval()/time.Second)))

	g = models.ConfigGroupFeatures
	var avatars []string
	for name, on := range in.avatarProviders {
		if on {
			avatars = append(avatars, name)
		}
	}
	slices.Sort(avatars)
	if len(avatars) > 0 {
		value(g, "KULDEEP_AVATAR_PROVIDERS", strings.Join(avatars, ", "))
	} else {
		word(g, "KULDEEP_AVATAR_PROVIDERS", models.ConfigValueNone)
	}
	onOff(g, "KULDEEP_GOOGLE_FONTS", googlefonts.Enabled())
	onOff(g, "KULDEEP_OUTLOOK_WEBHOOKS", network.OutlookWebhooks)
	if network.OutlookWebhooks {
		value(g, "KULDEEP_OUTLOOK_WEBHOOK_URL", network.OutlookWebhookURL)
	} else {
		word(g, "KULDEEP_OUTLOOK_WEBHOOK_URL", models.ConfigValueUnused)
	}
	onOff(g, "KULDEEP_OUTLOOK_WEBHOOKS_SKIP_ALLOWED_CIDRS", network.OutlookWebhooksSkipAllowedCIDRs)
	// Kuldeep only takes the keys from the environment when both are set;
	// otherwise it keeps a pair of its own in the data folder.
	vapidFromEnv := set("KULDEEP_VAPID_PRIVATE_KEY") && set("KULDEEP_VAPID_PUBLIC_KEY")
	privateKey := models.ConfigSetting{Name: "KULDEEP_VAPID_PRIVATE_KEY", Group: g, Word: models.ConfigValueGenerated}
	if vapidFromEnv {
		privateKey.Word, privateKey.FromEnvironment = models.ConfigValueSet, true
	}
	list = append(list, models.ConfigSetting{Name: "KULDEEP_VAPID_PUBLIC_KEY", Group: g, Value: in.vapidPublicKey, FromEnvironment: vapidFromEnv}, privateKey)
	value(g, "KULDEEP_VAPID_SUBJECT", in.vapidSubject)

	g = models.ConfigGroupProviders
	plain(g, "KULDEEP_GOOGLE_LOGIN_CLIENT_ID")
	secret(g, "KULDEEP_GOOGLE_LOGIN_CLIENT_SECRET")
	plain(g, "KULDEEP_MICROSOFT_LOGIN_CLIENT_ID")
	secret(g, "KULDEEP_MICROSOFT_LOGIN_CLIENT_SECRET")
	if in.auth != nil && in.auth.MicrosoftLoginClient != nil {
		value(g, "KULDEEP_MICROSOFT_LOGIN_TENANT", in.auth.MicrosoftLoginTenant)
	} else {
		plain(g, "KULDEEP_MICROSOFT_LOGIN_TENANT")
	}
	plain(g, "KULDEEP_OIDC_LOGIN_CLIENT_ID")
	secret(g, "KULDEEP_OIDC_LOGIN_CLIENT_SECRET")
	plain(g, "KULDEEP_OIDC_LOGIN_ISSUER")
	if in.auth != nil && in.auth.OIDCLoginClient != nil {
		value(g, "KULDEEP_OIDC_LOGIN_NAME", in.auth.OIDCLoginName)
	} else {
		plain(g, "KULDEEP_OIDC_LOGIN_NAME")
	}
	plain(g, "GOOGLE_OAUTH_CLIENT_ID")
	secret(g, "GOOGLE_OAUTH_CLIENT_SECRET")
	switch {
	case in.mailbox != nil && in.mailbox.MicrosoftOff:
		word(g, "MICROSOFT_OAUTH_CLIENT_ID", models.ConfigValueOff)
	case set("MICROSOFT_OAUTH_CLIENT_ID"):
		value(g, "MICROSOFT_OAUTH_CLIENT_ID", env("MICROSOFT_OAUTH_CLIENT_ID"))
	default:
		word(g, "MICROSOFT_OAUTH_CLIENT_ID", models.ConfigValueNotSet)
	}
	secret(g, "MICROSOFT_OAUTH_CLIENT_SECRET")
	if in.mailbox != nil && in.mailbox.MicrosoftClient != nil {
		value(g, "MICROSOFT_OAUTH_TENANT", in.mailbox.MicrosoftTenant)
	} else {
		word(g, "MICROSOFT_OAUTH_TENANT", models.ConfigValueUnused)
	}

	g = models.ConfigGroupTroubleshooting
	if in.diagnostics.profilerAddr != "" {
		value(g, "KULDEEP_PPROF_ADDR", in.diagnostics.profilerAddr)
	} else {
		word(g, "KULDEEP_PPROF_ADDR", models.ConfigValueOff)
	}
	if in.diagnostics.slowQuery > 0 {
		value(g, "KULDEEP_SLOW_QUERY_MS", strconv.Itoa(int(in.diagnostics.slowQuery/time.Millisecond)))
	} else {
		word(g, "KULDEEP_SLOW_QUERY_MS", models.ConfigValueOff)
	}
	return list
}
