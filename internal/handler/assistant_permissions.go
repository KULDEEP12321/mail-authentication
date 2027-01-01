package handler

import (
	"context"

	"errors"
	"net/http"
	"slices"
	"strconv"

	"kuldeep/internal/i18n"
	"kuldeep/internal/providers"
	"kuldeep/internal/storage"
	"kuldeep/internal/views"
)

const assistantGrantKey = storage.AssistantGrantKey

var errAssistantDenied = errors.New("Permission required. Open Permissions in the assistant to grant this action for this mailbox.")

var assistantActions = []views.ChatAction{
	{Name: "read", Label: "settings.mcp.scope.mail.read"},
	{Name: "draft", Label: "compose.save_draft"},
	{Name: "send", Label: "settings.mcp.scope.mail.send"},
	{Name: "rules", Label: "rules.title"},
	{Name: "settings", Label: "settings.signatures.signature"},
	{Name: "connections", Label: "settings.accounts.title"},
	{Name: "apps", Label: "settings.mcp.apps", Global: true},
	{Name: "tokens", Label: "settings.mcp.tokens", Global: true},
}

func (h *Handler) allowAssistant(ctx context.Context, owner, action, id string) error {
	g, err := h.db.AssistantGrants(ctx, owner)
	if err != nil {
		return err
	}
	if !g.Allows(action, id) {
		return errAssistantDenied
	}
	if id != "*" {
		a, err := h.mcpOneAccount(ctx, owner, id)
		if err != nil || a.Provider != providers.ProviderGmail {
			return errAssistantDenied
		}
	}
	return nil
}
func (h *Handler) assistantPermissions(w http.ResponseWriter, r *http.Request, owner string, data views.ChatPageData) {
	h.chatState.grants.Lock()
	defer h.chatState.grants.Unlock()
	g, err := h.db.AssistantGrants(r.Context(), owner)
	if err != nil {
		http.Error(w, i18n.T(r.Context(), "js.common.try_again"), 503)
		return
	}
	if r.Method == "POST" {
		if r.PostForm.Get("version") != strconv.Itoa(g.Revision) && !(g.Revision == 0 && r.PostForm.Get("version") == "") {
			http.Redirect(w, r, "/assistant/permissions?changed=1", http.StatusSeeOther)
			return
		}
		g.Actions = map[string][]string{}
		for _, a := range assistantActions {
			for _, id := range r.PostForm[a.Name] {
				valid := a.Global && id == "*"
				for _, m := range data.Accounts {
					if !a.Global && id == m.ID {
						valid = true
						break
					}
				}
				if !valid {
					http.Error(w, i18n.T(r.Context(), "server.error.invalid_form"), 400)
					return
				}
				if !slices.Contains(g.Actions[a.Name], id) {
					g.Actions[a.Name] = append(g.Actions[a.Name], id)
				}
			}
		}
		err = h.db.SaveAssistantGrants(r.Context(), owner, g)
		if errors.Is(err, storage.ErrAssistantGrantsChanged) {
			http.Redirect(w, r, "/assistant/permissions?changed=1", http.StatusSeeOther)
			return
		}
		if err != nil {
			http.Error(w, i18n.T(r.Context(), "js.common.try_again"), 503)
			return
		}
		http.Redirect(w, r, "/assistant/permissions", http.StatusSeeOther)
		return
	}
	if r.URL.Query().Get("changed") == "1" {
		data.Notice = "assistant.permissions_changed"
	}
	data.Permissions = true
	data.Actions = assistantActions
	data.Grants = g.Actions
	data.Revision = strconv.Itoa(g.Revision)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := views.ChatPage(data).Render(r.Context(), w); err != nil {
		return
	}
}

func assistantActionError(ctx context.Context, err error) string {
	if errors.Is(err, errAssistantDenied) {
		return i18n.T(ctx, "assistant.permission_needed")
	}
	return i18n.T(ctx, "js.common.try_again")
}
