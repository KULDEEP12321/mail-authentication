package handler

import (
	"context"
	"regexp"
	"strings"
	"sync"

	"kuldeep/internal/i18n"
	"kuldeep/internal/views"
)

// Only the owner's command can narrow the conversation to a named mailbox.
func parseChatScope(prompt string, accounts []views.ChatMailbox) ([]views.ChatMailbox, string) {
	prefix, rest, found := strings.Cut(prompt, ":")
	prefix = strings.TrimSpace(prefix)
	if !found || !strings.Contains(prefix, "@") || strings.ContainsAny(prefix, " \t\n") {
		return accounts, prompt
	}
	for _, m := range accounts {
		if strings.EqualFold(prefix, m.Email) && strings.TrimSpace(rest) != "" {
			return []views.ChatMailbox{m}, strings.TrimSpace(rest)
		}
	}
	return nil, ""
}

// A prefixed command must never dispatch an entire sheet. Account removal
// also needs an explicit address so a grant edit cannot retarget confirmation.
func (h *Handler) resolveChatScope(ctx context.Context, owner, prompt string, data *views.ChatPageData) (string, string, string) {
	accounts, command := parseChatScope(prompt, data.Accounts)
	if command == "" {
		return "", "", "assistant.permission_needed"
	}
	named := command != prompt
	if named && isSheetCommand(command) {
		return "", "", "assistant.sheet_scope"
	}
	if named {
		data.Email = accounts[0].Email
	}
	data.Accounts = accounts
	cmd, _ := assistantAdminCommand(command)
	action := assistantAdminActions[cmd]
	if action == "" || action == "apps" || action == "tokens" {
		return command, "", ""
	}
	if !named && (cmd == "disconnect account" || cmd == "confirm disconnect") {
		return "", "", "assistant.target"
	}
	target, notice := h.chatTarget(ctx, owner, action, accounts, "")
	data.Email = target.Email
	return command, target.ID, notice
}

var senderPhrase = regexp.MustCompile("(?i)\\b(?:from|using)\\s+<?([^\\s<>]+@[^\\s<>]+)")

// Ask before generating an obvious single draft. Other phrasings still
// pass through chatTarget before a provider draft can be saved.
var singleDraft = regexp.MustCompile(`(?i)^(?:(?:please|can you|could you|i want you to)\s+)*(?:draft (?:a|an|one|me|the)\s+|(?:create|write|save) (?:a|an|one) (?:unsent )?draft\b)`)

func (h *Handler) draftChoices(ctx context.Context, owner string, data *views.ChatPageData) bool {
	grants, err := h.db.AssistantGrants(ctx, owner)
	if err != nil {
		return false
	}
	for _, m := range data.Accounts {
		if grants.Allows("draft", m.ID) {
			data.DraftSenders = append(data.DraftSenders, m)
		}
	}
	return len(data.DraftSenders) > 1
}

func (h *Handler) chatTarget(ctx context.Context, owner, action string, accounts []views.ChatMailbox, command string) (views.ChatMailbox, string) {
	var target views.ChatMailbox
	grants, err := h.db.AssistantGrants(ctx, owner)
	if err != nil {
		return target, "assistant.unavailable"
	}
	senders := senderPhrase.FindAllStringSubmatch(command, -1)
	if len(senders) > 1 {
		return target, "assistant.target"
	}
	for _, m := range accounts {
		if !grants.Allows(action, m.ID) {
			continue
		}
		if len(senders) == 1 && !strings.EqualFold(m.Email, strings.TrimRight(senders[0][1], ".,;:!?")) {
			continue
		}
		if target.ID != "" {
			return views.ChatMailbox{}, "assistant.target"
		}
		target = m
	}
	if target.ID == "" {
		return target, "assistant.permission_needed"
	}
	return target, ""
}

type inboxResult struct {
	received int64
	text     string
}

func (h *Handler) latestInScope(ctx context.Context, owner, id string, accounts []views.ChatMailbox) (string, error) {
	grants, err := h.db.AssistantGrants(ctx, owner)
	if err != nil {
		return "", err
	}
	var inboxes []views.ChatMailbox
	for _, m := range accounts {
		if (id == "" || m.ID == id) && grants.Allows("read", m.ID) {
			inboxes = append(inboxes, m)
		}
	}
	if len(inboxes) == 0 {
		return "", errAssistantDenied
	}
	results := make([]inboxResult, len(inboxes))
	var workers sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i, m := range inboxes {
		slots <- struct{}{}
		workers.Go(func() {
			defer func() { <-slots }()
			result, e := h.assistantLatest(ctx, owner, m.ID)
			if e != nil {
				result = inboxResult{-1, m.Email + " · " + assistantActionError(ctx, e)}
			} else if result.text != "" {
				result.text = m.Email + "\n" + result.text
			}
			results[i] = result
		})
	}
	workers.Wait()
	var latest inboxResult
	var lines []string
	for _, result := range results {
		if result.received < 0 {
			lines = append(lines, result.text)
			continue
		}
		if result.text != "" && (latest.text == "" || result.received > latest.received) {
			latest = result
		}
	}
	if latest.text != "" {
		lines = append(lines, latest.text)
	}
	if len(lines) == 0 {
		return i18n.T(ctx, "mail.empty.description"), nil
	}
	return strings.Join(lines, "\n\n"), nil
}
