package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"kuldeep/internal/i18n"
	"net/http"
	"net/mail"
	"net/url"
	"strings"

	gomail "github.com/emersion/go-message/mail"
	"kuldeep/internal/mail/message"
)

var errAssistantEnvelope = errors.New("changed sender or recipients")
var errAssistantAttachments = errors.New("changed attachments")

// inspectAssistantMail accepts only text parts when checking a sheet draft.
// Sheet drafts start with no attachments, so any file requires review.
func inspectAssistantMail(raw []byte) (*message.OutgoingMessage, error) {
	reader, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	from, err := reader.Header.AddressList("From")
	if err != nil || len(from) != 1 {
		return nil, errAssistantEnvelope
	}
	out := &message.OutgoingMessage{FromEmail: from[0].Address, FromName: from[0].Name}
	out.Subject, err = reader.Header.Subject()
	if err != nil {
		return nil, err
	}
	for name, dest := range map[string]*[]*mail.Address{"To": &out.To, "Cc": &out.CC, "Bcc": &out.Bcc} {
		if reader.Header.Has(name) {
			*dest, err = reader.Header.AddressList(name)
			if err != nil {
				return nil, err
			}
		}
	}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		head, ok := part.Header.(*gomail.InlineHeader)
		if !ok {
			return nil, errAssistantAttachments
		}
		mt, params, err := head.ContentType()
		if err != nil || params["name"] != "" || head.Get("Content-ID") != "" {
			return nil, errAssistantAttachments
		}
		disposition, attrs, _ := head.ContentDisposition()
		if disposition == "attachment" || attrs["filename"] != "" {
			return nil, errAssistantAttachments
		}
		body, err := io.ReadAll(io.LimitReader(part.Body, sheetLimit+1))
		if err != nil || len(body) > sheetLimit {
			return nil, errors.New("Review the size of the edited draft.")
		}
		switch mt {
		case "text/plain":
			out.TextBody += string(body)
		case "text/html":
			out.HTMLBody += string(body)
		default:
			return nil, errAssistantAttachments
		}
	}
	return out, nil
}
func (h *Handler) assistantGmailToken(ctx context.Context, id string) (string, error) {
	if h.mailCredentials() == nil {
		return "", errors.New("Gmail is disconnected.")
	}
	return h.mailCredentials().GetOAuthTokenForAccount(ctx, id)
}

type assistantGmailPart struct {
	MimeType, Filename string
	Headers            []struct{ Name, Value string }
	Body               struct{ Data string }
	Parts              []assistantGmailPart
}

func (p assistantGmailPart) bodyText() string {
	if p.Filename != "" {
		return ""
	}
	if p.MimeType == "text/plain" || p.MimeType == "text/html" {
		raw, err := decodeGmailRaw(p.Body.Data)
		if err != nil {
			return ""
		}
		if p.MimeType == "text/html" {
			return message.TextFromHTML(raw)
		}
		return string(raw)
	}
	for _, part := range p.Parts {
		if part.MimeType == "text/plain" {
			if text := part.bodyText(); text != "" {
				return text
			}
		}
	}
	for _, part := range p.Parts {
		if text := part.bodyText(); text != "" {
			return text
		}
	}
	return ""
}
func (h *Handler) assistantLatest(ctx context.Context, owner, id string) (string, error) {
	h.chatState.grants.RLock()
	defer h.chatState.grants.RUnlock()
	if err := h.allowAssistant(ctx, owner, "read", id); err != nil {
		return "", err
	}
	token, err := h.assistantGmailToken(ctx, id)
	if err != nil {
		return "", err
	}
	var list struct{ Messages []struct{ ID string } }
	base := gmailAPIBaseURL + "/users/me/messages"
	if err := doGoogleJSON(ctx, http.MethodGet, base+"?labelIds=INBOX&maxResults=1", token, nil, &list); err != nil {
		return "", err
	}
	if len(list.Messages) == 0 {
		return i18n.T(ctx, "mail.empty.description"), nil
	}
	var m struct {
		Snippet string
		Payload assistantGmailPart
	}
	uri := base + "/" + url.PathEscape(list.Messages[0].ID) + "?format=full"
	if err := doGoogleJSONWithLimit(ctx, http.MethodGet, uri, token, nil, &m, 8<<20); err != nil {
		return "", err
	}
	headers := map[string]string{}
	for _, v := range m.Payload.Headers {
		headers[strings.ToLower(v.Name)] = v.Value
	}
	body := m.Payload.bodyText()
	if body == "" {
		body = m.Snippet
	}
	if runes := []rune(body); len(runes) > 6000 {
		body = string(runes[:6000]) + "…"
	}
	return fmt.Sprintf("%s\n%s · %s\n%s", headers["subject"], headers["from"], headers["date"], body), nil
}
func gmailSheetCreate(ctx context.Context, token string, row *assistantRow, subject, body string) (string, error) {
	msg := &message.OutgoingMessage{FromEmail: row.Sender, To: []*mail.Address{{Address: row.Email, Name: row.Name}}, Subject: subject, TextBody: body, MessageID: row.MessageID}
	raw, err := message.BuildMIMEMessageForGraph(msg)
	if err != nil {
		return "", err
	}
	var created gmailAPIDraftResponse
	err = doGoogleJSON(ctx, http.MethodPost, gmailAPIBaseURL+"/users/me/drafts", token, map[string]any{"message": map[string]string{"raw": base64.RawURLEncoding.EncodeToString(raw)}}, &created)
	if err == nil && created.ID == "" {
		err = errors.New("Missing Gmail draft receipt.")
	}
	return created.ID, err
}
func gmailSheetSnapshot(ctx context.Context, token string, row *assistantRow) ([]byte, error) {
	var d gmailAPIDraftResponse
	err := doGoogleJSONWithLimit(ctx, http.MethodGet, gmailAPIBaseURL+"/users/me/drafts/"+url.PathEscape(row.DraftID)+"?format=raw", token, nil, &d, 4<<20)
	if err != nil || d.ID != row.DraftID {
		return nil, errors.New("Could not verify the current Gmail draft.")
	}
	raw, err := decodeGmailRaw(d.Message.Raw)
	if err != nil {
		return nil, err
	}
	msg, err := inspectAssistantMail(raw)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(msg.FromEmail, row.Sender) || len(msg.To) != 1 || !strings.EqualFold(msg.To[0].Address, row.Email) || len(msg.CC)+len(msg.Bcc) != 0 {
		return nil, errAssistantEnvelope
	}
	msg.MessageID = row.MessageID
	return message.BuildMIMEMessageForGraph(msg)
}
func gmailSheetSend(ctx context.Context, token, draftID string, snapshot []byte) error {
	var receipt struct{ ID string }
	err := doGoogleJSON(ctx, http.MethodPost, gmailAPIBaseURL+"/users/me/drafts/send", token, map[string]any{"id": draftID, "message": map[string]string{"raw": base64.RawURLEncoding.EncodeToString(snapshot)}}, &receipt)
	if err == nil && receipt.ID == "" {
		err = errors.New("Missing Gmail send receipt.")
	}
	return err
}
func gmailSheetSent(ctx context.Context, token, msgID string) bool {
	q := url.Values{"q": {"rfc822msgid:" + strings.Trim(msgID, "<>")}, "labelIds": {"SENT"}, "maxResults": {"1"}}
	var list struct{ Messages []struct{ ID string } }
	return doGoogleJSON(ctx, http.MethodGet, gmailAPIBaseURL+"/users/me/messages?"+q.Encode(), token, nil, &list) == nil && len(list.Messages) > 0 && list.Messages[0].ID != ""
}
