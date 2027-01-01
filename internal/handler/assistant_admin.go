package handler

import (
	"fmt"
	"kuldeep/internal/i18n"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"kuldeep/internal/auth"
	"kuldeep/internal/models"
)

// Administrative mutations have an explicit owner command. Neither a model
// response nor a stored rule can call a general-purpose route or mint a token.
var assistantAdminActions = map[string]string{
	"list rules": "rules", "label subject": "rules", "hold group": "rules", "release group": "rules",
	"list signatures": "settings", "use signature": "settings",
	"pause sync": "connections", "resume sync": "connections", "disconnect account": "connections", "confirm disconnect": "connections",
	"list connected apps": "apps", "revoke app": "apps", "list tokens": "tokens", "revoke token": "tokens",
}

func assistantAdminCommand(prompt string) (string, string) {
	cmd, arg, hasArgument := strings.Cut(prompt, ":")
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	if _, ok := assistantAdminActions[cmd]; !ok {
		return "", ""
	}
	switch cmd {
	case "hold group", "release group", "label subject", "use signature", "revoke app", "revoke token", "confirm disconnect":
	default:
		if hasArgument {
			return "", ""
		}
	}
	return cmd, strings.TrimSpace(arg)
}
func (h *Handler) runAssistantAdmin(r *http.Request, owner, id, cmd, arg string) (string, error) {
	ctx := r.Context()
	h.chatState.grants.Lock()
	defer h.chatState.grants.Unlock()
	grant := assistantAdminActions[cmd]
	scope := id
	if grant == "apps" || grant == "tokens" {
		scope = "*"
		if !h.mcpEnabled() {
			return "", errAssistantDenied
		}
	}
	if err := h.allowAssistant(ctx, owner, grant, scope); err != nil {
		return "", err
	}
	var lines []string
	switch cmd {
	case "hold group", "release group":
		if arg == "" || len(arg) > 200 {
			return i18n.T(ctx, "server.error.invalid_form") + " · " + cmd + ": …", nil
		}
		rule := "draft only"
		if cmd == "release group" {
			rule = ""
		}
		if err := h.db.SetSetting(ctx, owner, groupRuleKey(id, arg), rule); err != nil {
			return "", err
		}
		return i18n.T(ctx, "assistant.admin_saved"), nil
	case "list rules":
		rules, err := h.db.ListMailRules(ctx, owner)
		if err != nil {
			return "", err
		}
		for _, r := range rules {
			if r.WatchesAccount(id) {
				lines = append(lines, r.Name)
			}
		}
	case "label subject":
		subject, label, ok := strings.Cut(arg, " -> ")
		if !ok || strings.TrimSpace(subject) == "" || strings.TrimSpace(label) == "" {
			return i18n.T(ctx, "server.error.invalid_form") + " · label subject: … -> …", nil
		}
		rule := models.MailRule{Name: i18n.T(ctx, "rules.label") + " · " + subject, Enabled: true, AccountsChosen: true, AccountIDs: []string{id}, Conditions: []models.MailRuleCondition{{Field: models.MailRuleFieldSubject, Operator: models.MailRuleOpContains, Value: subject}}, Actions: []models.MailRuleAction{{Kind: models.MailRuleActionLabel, Label: label}}}
		if _, err := h.db.CreateAssistantMailRule(ctx, owner, rule, h.signatureGuard); err != nil {
			return "", err
		}
		return i18n.T(ctx, "assistant.admin_saved"), nil
	case "list signatures":
		sigs, err := h.db.ListSignatures(ctx, owner)
		if err != nil {
			return "", err
		}
		for _, s := range sigs {
			lines = append(lines, s.Name+" · "+s.ID)
		}
	case "use signature":
		sig, err := h.db.GetSignature(ctx, owner, arg)
		if err != nil {
			return "", err
		}
		settings, err := h.db.GetAccountSignatureSettings(ctx, owner, id)
		if err != nil {
			return "", err
		}
		settings.AccountID = id
		settings.NewEnabled = true
		settings.NewSignatureID = sig.ID
		if err := h.db.SaveAccountSignatureSettingsGuarded(ctx, owner, settings, h.signatureGuard); err != nil {
			return "", err
		}
		return i18n.T(ctx, "assistant.admin_saved"), nil
	case "pause sync", "resume sync":
		res, err := h.mcpInvoke(ctx, mcpRequest{Path: "/api/accounts/{id}/sync-paused", PathValues: map[string]string{"id": id}, Form: url.Values{"paused": {fmt.Sprint(cmd == "pause sync")}}})
		if err != nil {
			return "", err
		}
		if err := res.Err(); err != nil {
			return "", err
		}
		return i18n.T(ctx, "assistant.admin_saved"), nil
	case "disconnect account", "confirm disconnect":
		a, err := h.mcpOneAccount(ctx, owner, id)
		if err != nil {
			return "", err
		}
		if arg != "" && !strings.EqualFold(arg, a.Email) {
			return i18n.T(ctx, "assistant.disconnect_confirm", "command", "confirm disconnect: "+a.Email), nil
		}
		res, err := h.mcpInvoke(ctx, mcpRequest{Method: "DELETE", Path: "/api/accounts/{id}", PathValues: map[string]string{"id": id}})
		if err != nil {
			return "", err
		}
		if err := res.Err(); err != nil {
			return "", err
		}
		return i18n.T(ctx, "assistant.admin_saved"), nil
	case "list connected apps":
		apps, err := h.db.ListOAuthGrants(ctx, owner)
		if err != nil {
			return "", err
		}
		for _, a := range apps {
			lines = append(lines, a.ClientName+" · "+a.ID)
		}
	case "revoke app":
		if err := h.db.RevokeOAuthGrant(ctx, owner, arg, h.mcpAccessAudit(r, auth.AuthEventAIAppRevoked)); err != nil {
			return "", err
		}
		return i18n.T(ctx, "assistant.admin_saved"), nil
	case "list tokens":
		tokens, err := h.db.ListMCPTokens(ctx, owner)
		if err != nil {
			return "", err
		}
		for _, t := range tokens {
			lines = append(lines, t.Name+" · "+t.ID)
		}
	case "revoke token":
		if err := h.db.RevokeMCPToken(ctx, owner, arg, h.mcpAccessAudit(r, auth.AuthEventAITokenRevoked)); err != nil {
			return "", err
		}
		return i18n.T(ctx, "assistant.admin_saved"), nil
	}
	if len(lines) == 0 {
		return i18n.T(ctx, "mail.source.no_results"), nil
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n"), nil
}
