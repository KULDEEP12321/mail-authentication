package handler

import (
	"context"
	"errors"
	"net/mail"
	"strings"

	"kuldeep/internal/i18n"
)

// Sending only resolves a saved draft in this mailbox conversation. A model
// response, an address embedded in mail, or a bare count cannot select a draft.
func isDirectDraftSend(prompt string, d *assistantRow) bool {
	cmd := strings.TrimSuffix(strings.TrimSpace(prompt), ".")
	if strings.EqualFold(cmd, "send that draft") || strings.EqualFold(cmd, "send the last draft") {
		return true
	}
	name, ok := strings.CutPrefix(strings.ToLower(cmd), "send draft: ")
	return ok && d != nil && strings.EqualFold(strings.TrimSpace(name), d.Subject)
}

func (h *Handler) sendLastChatDraft(ctx context.Context, owner, id string, d *assistantRow, save func() error) (string, error) {
	if d == nil || d.AccountID != id || d.Email == "" {
		return i18n.T(ctx, "assistant.specify_draft"), nil
	}
	h.chatState.grants.RLock()
	defer h.chatState.grants.RUnlock()
	if err := h.allowAssistant(ctx, owner, "send", id); err != nil {
		return assistantActionError(ctx, err), nil
	}
	if d.State == "sent" {
		return i18n.T(ctx, "folder.sent") + " · " + d.Subject, nil
	}
	token, err := h.assistantGmailToken(ctx, id)
	if err != nil {
		return i18n.T(ctx, "assistant.disconnected"), nil
	}
	if d.State == "delivery unconfirmed" {
		if gmailSheetSent(ctx, token, d.MessageID) {
			d.State = "sent"
			return i18n.T(ctx, "folder.sent") + " · " + d.Subject, save()
		}
		return i18n.T(ctx, "assistant.inspect_sent"), nil
	}
	parsed, err := mail.ParseAddress(d.Email)
	if err != nil {
		return i18n.T(ctx, "assistant.specify_draft"), nil
	}
	d.Email = parsed.Address
	d.DraftID, err = gmailFindDraft(ctx, token, d.MessageID)
	if err != nil {
		return i18n.T(ctx, "assistant.check_draft"), nil
	}
	snapshot, err := gmailSheetSnapshot(ctx, token, d)
	if err != nil {
		var change *draftAddressChange
		if errors.As(err, &change) {
			return i18n.T(ctx, "assistant.check_address") + " " + change.field + " · " + change.latest, nil
		}
		if errors.Is(err, errAssistantAttachments) {
			return i18n.T(ctx, "assistant.check_file"), nil
		}
		return i18n.T(ctx, "assistant.check_draft"), nil
	}
	d.State = "delivery unconfirmed"
	if err := save(); err != nil {
		return "", err
	}
	if gmailSheetSend(ctx, token, d.DraftID, snapshot) == nil || gmailSheetSent(ctx, token, d.MessageID) {
		d.State = "sent"
		return i18n.T(ctx, "folder.sent") + " · " + d.Subject, save()
	}
	return i18n.T(ctx, "assistant.inspect_sent"), nil
}
