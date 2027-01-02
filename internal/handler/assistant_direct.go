package handler

import (
	"context"
	"errors"
	"net/mail"
	"regexp"
	"strings"

	"kuldeep/internal/codexchat"
	"kuldeep/internal/i18n"
	"kuldeep/internal/mail/message"
	"kuldeep/internal/models"
	"kuldeep/internal/views"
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

// A preview is a single visible message, never a command extracted from
// conversation text. Only the owner's next turn can authorize its delivery.
type chatPreview struct {
	AccountID string
	Mail      codexchat.Preview
}

var sendPreview = regexp.MustCompile(`(?i)^(?:(?:please +)?send (?:it|this|this email|this mail)(?: now)?|(?:no[, ]+)?send it *,? *using the app(?: itself)?)[.!]?$`)

func preparePreview(ctx context.Context, mailItem codexchat.Preview, accounts []views.ChatMailbox, id string) (*chatPreview, string) {
	to, err := mail.ParseAddress(mailItem.To)
	if err != nil || to.Address != mailItem.To || strings.ContainsAny(mailItem.Subject+mailItem.To, "\r\n") || strings.TrimSpace(mailItem.Subject) == "" || strings.TrimSpace(mailItem.Body) == "" {
		return nil, i18n.T(ctx, "assistant.specify_draft")
	}
	for _, m := range accounts {
		if id != "" && id != m.ID {
			continue
		}
		if !strings.EqualFold(mailItem.From, m.Email) && !(mailItem.From == "" && (id != "" || len(accounts) == 1)) {
			continue
		}
		mailItem.From = m.Email
		preview := &chatPreview{AccountID: m.ID, Mail: mailItem}
		text := i18n.T(ctx, "mail.sort.sender") + " · " + m.Email + "\n" + i18n.T(ctx, "mail.column.to") + " · " + mailItem.To + "\n" + i18n.T(ctx, "mail.column.subject") + " · " + mailItem.Subject + "\n\n" + mailItem.Body + "\n\n" + i18n.T(ctx, "assistant.preview")
		return preview, text
	}
	return nil, i18n.T(ctx, "assistant.target")
}

func (h *Handler) deliverPreview(ctx context.Context, owner string, accounts []views.ChatMailbox, id string, c *transcript, save func() error) (string, error) {
	p := c.Preview
	if p == nil || (id != "" && p.AccountID != id) {
		return i18n.T(ctx, "assistant.specify_draft"), nil
	}
	verified, _ := preparePreview(ctx, p.Mail, accounts, p.AccountID)
	if verified == nil {
		return i18n.T(ctx, "assistant.disconnected"), nil
	}
	h.chatState.grants.RLock()
	defer h.chatState.grants.RUnlock()
	if err := h.allowAssistant(ctx, owner, "send", p.AccountID); err != nil {
		return assistantActionError(ctx, err), nil
	}
	raw, err := message.BuildMIMEMessageForGraph(&message.OutgoingMessage{FromEmail: p.Mail.From, To: []*mail.Address{{Address: p.Mail.To}}, Subject: p.Mail.Subject, TextBody: p.Mail.Body, MessageID: c.PendingDraftID})
	if err != nil {
		return "", err
	}
	// Consume before handing off to Gmail. Never replay an uncertain delivery.
	c.Preview = nil
	if err := save(); err != nil {
		return "", err
	}
	receipt, token, err := h.sendGmailAPIRaw(ctx, &models.AccountConfig{AccountID: p.AccountID}, raw)
	if (err == nil && receipt != "") || (token != "" && gmailSheetSent(ctx, token, c.PendingDraftID)) {
		return i18n.T(ctx, "folder.sent") + " · " + p.Mail.From + " → " + p.Mail.To + " · " + p.Mail.Subject, nil
	}
	if token == "" {
		return i18n.T(ctx, "assistant.disconnected"), nil
	}
	return i18n.T(ctx, "assistant.inspect_sent"), nil
}
