package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"kuldeep/internal/auth"
	"kuldeep/internal/codexchat"
	"kuldeep/internal/i18n"
	"kuldeep/internal/mail/message"
	"kuldeep/internal/providers"
	"kuldeep/internal/views"
)

type chatProvider interface {
	Status(context.Context) (codexchat.Account, error)
	Login(context.Context) (codexchat.SignIn, error)
	Chat(context.Context, codexchat.Input) (codexchat.Answer, error)
}
type chatRuntime struct {
	worker      sync.Mutex
	grants      sync.RWMutex
	turn        sync.Mutex
	login       sync.Mutex
	cancelLogin context.CancelFunc
}
type transcript struct {
	Preview                 *chatPreview
	LastWasDraft            bool
	Revision                int
	Messages                []codexchat.Message
	ConfirmToken            string
	LastDraft               *assistantRow
	Pending, PendingDraftID string
	DraftAttempt            *codexchat.Draft
	DraftAccount            string
	ConfirmedAccount        string
}

func (h *Handler) registerChatRoutes(mux *http.ServeMux) {
	if h.chatState == nil {
		h.chatState = &chatRuntime{}
	}
	if h.chatProvider == nil {
		h.chatProvider = codexchat.Client{Path: codexchat.Locate()}
	}
	for _, pattern := range []string{"GET /assistant", "POST /assistant", "GET /assistant/sheet", "POST /assistant/sheet", "GET /assistant/permissions", "POST /assistant/permissions", "POST /assistant/connect", "GET /assistant/{account}", "POST /assistant/{account}"} {
		mux.HandleFunc(pattern, h.handleChat)
	}
}
func (h *Handler) personalChat() bool {
	return h.auth != nil && h.auth.IsEnabled() && h.auth.IsPersonal() && h.userStorage == nil
}

func (h *Handler) handleChat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	if !h.personalChat() || auth.UserFromContext(ctx) == nil {
		http.NotFound(w, r)
		return
	}
	owner := h.userID(ctx)
	state, err := h.auth.SetupState(ctx)
	if err != nil {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
		return
	}
	if !state.Initialized || state.OwnerUserID != owner {
		http.NotFound(w, r)
		return
	}
	data := views.ChatPageData{Settings: h.db.GetUISettings(ctx, owner)}
	responseStatus := http.StatusOK
	render := func() {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(responseStatus)
		if err := views.ChatPage(data).Render(ctx, w); err != nil {
			log.Printf("render mail assistant: %v", err)
		}
	}
	if r.Method == "POST" {
		limit := int64(128 << 10)
		if r.URL.Path == "/assistant/sheet" {
			limit = sheetLimit + (64 << 10)
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if err := r.ParseForm(); err != nil {
			http.Error(w, i18n.T(ctx, "server.error.invalid_form"), 400)
			return
		}
	}
	if r.Pattern == "POST /assistant/connect" {
		h.startChatLogin(&data)
		render()
		return
	}
	accounts, err := h.mcpAccounts(ctx, owner, "")
	if err != nil {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
		return
	}
	id := r.PathValue("account")
	for _, a := range accounts {
		if a.Provider == providers.ProviderGmail {
			data.Accounts = append(data.Accounts, views.ChatMailbox{ID: a.ID, Name: a.Name, Email: a.Email})
			if a.ID == id {
				data.Email = a.Email
				data.Name = a.Name
			}
		}
	}
	if r.URL.Path == "/assistant/sheet" {
		h.assistantSheetPage(w, r, owner, data)
		return
	}
	if r.URL.Path == "/assistant/permissions" {
		h.assistantPermissions(w, r, owner, data)
		return
	}
	if id != "" && data.Email == "" {
		http.NotFound(w, r)
		return
	}
	readStatus := func() {
		var statusErr error
		data.Subscription, statusErr = h.chatProvider.Status(ctx)
		switch {
		case errors.Is(statusErr, codexchat.ErrSignIn):
			data.NeedLogin = true
		case errors.Is(statusErr, codexchat.ErrPaused):
			if data.Notice == "" || data.Notice == "assistant.stale" {
				data.Notice = "assistant.limit"
			}
		case statusErr != nil:
			data.Notice = "assistant.unavailable"
		}
	}
	if r.Method == http.MethodGet {
		readStatus()
	}
	data.Path = "/assistant"
	if id != "" {
		data.Path += "/" + url.PathEscape(id)
	}
	busy := false
	if r.Method == http.MethodPost {
		if h.chatState.turn.TryLock() {
			defer h.chatState.turn.Unlock()
		} else {
			busy = true
		}
	}
	key := "assistant_conversation_" + id
	raw, err := h.db.GetSetting(ctx, owner, key)
	var c transcript
	if err != nil || (raw != "" && json.Unmarshal([]byte(raw), &c) != nil) {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
		return
	}
	save := func() error {
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return h.db.SetSetting(ctx, owner, key, string(b))
	}
	show := func(prompt string) {
		if r.Method == http.MethodPost && data.Subscription.ID == "" {
			readStatus()
		}

		data.Prompt = prompt
		data.Confirmed = c.ConfirmedAccount != "" && c.ConfirmedAccount == data.Subscription.ID
		data.SheetID, _ = h.db.GetSetting(ctx, owner, activeSheetKey)
		if data.SheetID != "" {
			if sheet, e := h.readSheet(ctx, owner, data.SheetID); e == nil {
				data.SheetName = sheet.Name
				if data.SheetName == "" {
					data.SheetName = i18n.T(ctx, "assistant.sheet")
				}
				data.SheetName += " · " + strconv.Itoa(len(sheet.Rows)) + " · " + data.SheetID[:min(8, len(data.SheetID))]
			}
		}
		data.Revision = strconv.Itoa(c.Revision)
		if busy {
			data.Revision = r.PostForm.Get("revision")
			data.Notice = "assistant.busy"
		}
		data.Messages = c.Messages
		if data.Notice == "assistant.sender" {
			data.Messages = append(data.Messages, codexchat.Message{Role: "user", Text: prompt})
		}
		render()
	}
	if r.Method == "GET" {
		show(c.Pending)
		return
	}
	prompt := strings.TrimSpace(r.PostForm.Get("prompt"))
	if busy {
		responseStatus = http.StatusConflict
		show(prompt)
		return
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || rev != c.Revision {
		// A browser can replay a completed submission when the user goes back.
		if n := len(c.Messages); err == nil && rev < c.Revision && n >= 2 &&
			c.Messages[n-2].Role == "user" && c.Messages[n-2].Text == prompt {
			http.Redirect(w, r, data.Path, http.StatusSeeOther)
			return
		}
		responseStatus = http.StatusConflict
		data.Notice = "assistant.stale"
		show(prompt)
		return
	}
	confirmBilling := r.PostForm.Get("included_only") == "yes"
	if c.ConfirmedAccount == "" && !confirmBilling {
		data.Notice = "assistant.billing"
		show(c.Pending)
		return
	}
	// HTML textarea maxlength counts UTF-16 code units.
	promptUnits := 0
	for _, char := range prompt {
		promptUnits += utf16.RuneLen(char)
	}
	if prompt == "" || promptUnits > 12000 {
		http.Error(w, i18n.T(ctx, "server.error.invalid_form"), 400)
		return
	}
	if c.Pending != prompt || c.PendingDraftID == "" {
		c.ConfirmToken = ""
		c.DraftAttempt = nil
		c.PendingDraftID = message.NewMessageID()
	}
	// An unrelated or failed follow-up must not leave "send it" pointing
	// to an older message. Named draft commands are handled separately.
	_, nextCommand := parseChatScope(prompt, data.Accounts)
	if !sendPreview.MatchString(nextCommand) {
		c.Preview = nil
		c.LastWasDraft = false
	}
	c.Pending = prompt

	c.Revision++
	if err := save(); err != nil {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
		return
	}
	confirmed := c.ConfirmedAccount
	if confirmBilling {
		confirmed = r.PostForm.Get("billing_account")
	}
	command := prompt
	if id == "" {
		var notice string
		command, id, notice = h.resolveChatScope(ctx, owner, prompt, &data)
		if notice != "" {
			data.Notice = notice
			show(prompt)
			return
		}
	}
	if cmd, arg := assistantAdminCommand(command); cmd == "disconnect account" || cmd == "confirm disconnect" || cmd == "revoke token" || cmd == "revoke app" {
		action := assistantAdminActions[cmd]
		scope := id
		if action == "apps" || action == "tokens" {
			scope = "*"
		}
		if e := h.allowAssistant(ctx, owner, action, scope); e != nil {
			data.Notice = "assistant.permission_needed"
			show(prompt)
			return
		}
		if c.ConfirmToken == "" || c.ConfirmToken != r.PostForm.Get("confirm_action") {
			if e := h.checkChatAccount(ctx, confirmed); e != nil {
				data.Notice = "assistant.limit"
				show(prompt)
				return
			}
			c.ConfirmedAccount = confirmed
			c.ConfirmToken = message.NewMessageID()
			if e := save(); e != nil {
				http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
				return
			}
			data.ConfirmToken = c.ConfirmToken
			data.ConfirmPrompt = prompt
			switch cmd {
			case "revoke app":
				data.ConfirmInfo = i18n.T(ctx, "settings.mcp.revoke_app_detail", "app", arg)
			case "revoke token":
				data.ConfirmInfo = i18n.T(ctx, "settings.mcp.revoke_token_detail")
			default:
				data.ConfirmInfo = i18n.T(ctx, "settings.account.delete_before") + data.Email + i18n.T(ctx, "settings.account.delete_after")
			}
			show(prompt)
			return
		}
		c.ConfirmToken = ""
		if e := save(); e != nil {
			http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
			return
		}
	}
	var answer codexchat.Answer
	recovering := c.DraftAttempt != nil
	if recovering {
		if id == "" {
			id = c.DraftAccount
		}
		for _, m := range data.Accounts {
			if m.ID == id {
				data.Email = m.Email
			}
		}
		// A previous request may already have committed at Gmail. A negative
		// search can be stale, so never replay the create for this request.
		if err := h.allowAssistant(ctx, owner, "draft", id); err != nil {
			data.Notice = "assistant.permission_needed"
			show(c.Pending)
			return
		}
		found, lookupErr := h.chatDraftExists(ctx, id, c.PendingDraftID)
		if lookupErr != nil || !found {
			data.Notice = "assistant.draft_failed"
			show(c.Pending)
			return
		}
		answer = codexchat.Answer{Draft: c.DraftAttempt, ConfirmedAccount: c.ConfirmedAccount}
	} else if sendPreview.MatchString(command) && !c.LastWasDraft {
		answer.VerifiedAccount, err = h.chatProvider.Status(ctx)
		if err == nil && (confirmed == "" || confirmed != answer.VerifiedAccount.ID) {
			err = codexchat.ErrBilling
		}
		if err == nil {
			answer.Reply, err = h.deliverPreview(ctx, owner, data.Accounts, id, &c, save)
			answer.ConfirmedAccount = confirmed
		}
	} else if isDirectDraftSend(command, c.LastDraft) || (c.LastWasDraft && sendPreview.MatchString(command)) {
		if id == "" && c.LastDraft != nil {
			for _, m := range data.Accounts {
				if m.ID == c.LastDraft.AccountID {
					id = m.ID
				}
			}
		}
		if err = h.checkChatAccount(ctx, confirmed); err == nil {
			var reply string
			reply, err = h.sendLastChatDraft(ctx, owner, id, c.LastDraft, save)
			answer = codexchat.Answer{Reply: reply, ConfirmedAccount: confirmed}
		}
	} else if result, handled, opErr := h.assistantOperation(r, owner, id, command, confirmed, c.PendingDraftID); handled {
		answer, err = result, opErr
	} else {
		if id == "" && len(data.Accounts) > 1 && singleDraft.MatchString(command) && !senderPhrase.MatchString(command) && h.draftChoices(ctx, owner, &data) {
			data.Notice = "assistant.sender"
			show(prompt)
			return
		}
		answer, err = h.chatProvider.Chat(ctx, codexchat.Input{
			Mailbox: data.Email, History: c.Messages, Prompt: command, ConfirmedAccount: confirmed,
		})
	}
	if err != nil {
		switch {
		case errors.Is(err, codexchat.ErrBilling):
			c.ConfirmedAccount = ""
			if err := save(); err != nil {
				http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
				return
			}
			data.Notice = "assistant.billing"
		case errors.Is(err, codexchat.ErrPaused):
			data.Notice = "assistant.paused"
		case errors.Is(err, codexchat.ErrSignIn):
			data.NeedLogin = true
		default:
			data.Notice = "assistant.unavailable"
			log.Printf("mail assistant provider: %v", err)
		}
		show(c.Pending)
		return
	}
	// Reuse this turn's verified identity only to render its response.
	// Each subsequent turn still performs its own live allowance check.
	data.Subscription = answer.VerifiedAccount
	c.ConfirmedAccount = answer.ConfirmedAccount
	c.LastWasDraft = false
	if answer.Preview != nil && !answer.ReadLatest {
		answer.Draft = nil
		c.Preview, answer.Reply = preparePreview(ctx, *answer.Preview, data.Accounts, id)
	}
	if answer.ReadLatest {
		answer.Draft = nil
		answer.Reply, err = h.latestInScope(ctx, owner, id, data.Accounts)
		if err != nil {
			answer.Reply = assistantActionError(ctx, err)
		}
	}
	if d := answer.Draft; d != nil {
		if id == "" {
			target, notice := h.chatTarget(ctx, owner, "draft", data.Accounts, command)
			if notice == "assistant.target" && !senderPhrase.MatchString(command) && h.draftChoices(ctx, owner, &data) {
				notice = "assistant.sender"
			}
			if notice != "" {
				data.Notice = notice
				show(prompt)
				return
			}
			id, data.Email = target.ID, target.Email
		}
		h.chatState.grants.RLock()
		defer h.chatState.grants.RUnlock()
		if err := h.allowAssistant(ctx, owner, "draft", id); err != nil {
			data.Notice = "assistant.permission_needed"
			show(c.Pending)
			return
		}
		if !recovering {
			c.DraftAccount = id
			c.DraftAttempt = d
			if err := save(); err != nil {
				http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
				return
			}
			scope := withMCPPolicy(ctx, mcpPolicyFrom([]string{mcpOwnMailboxKey(id)}))
			input := mcpComposeIn{AccountID: id, From: data.Email, Subject: d.Subject, Body: d.Body}
			if d.To != "" {
				input.To = []string{d.To}
			}
			receipt, draftErr := h.mcpCompose(scope, owner, input, url.Values{"draft_id": {c.PendingDraftID}}, "", true)
			if draftErr != nil || receipt.DraftID == "" {
				data.Notice = "assistant.draft_failed"
				show(c.Pending)
				return
			}
		}
		c.LastWasDraft = true
		c.LastDraft = &assistantRow{AccountID: id, Sender: data.Email, Email: d.To, Subject: d.Subject, MessageID: c.PendingDraftID, State: "drafted"}
		answer.Reply = i18n.T(ctx, "assistant.saved") + " · " + d.Subject
		if data.Path == "/assistant" {
			answer.Reply += "\n" + i18n.T(ctx, "mail.sort.sender") + " · " + data.Email
		}
		if d.To != "" {
			answer.Reply += "\n" + d.To
		}
		answer.Reply += "\n" + d.Body
	}
	c.Messages = append(c.Messages, codexchat.Message{Role: "user", Text: prompt}, codexchat.Message{Role: "assistant", Text: answer.Reply})
	if len(c.Messages) > 40 {
		c.Messages = c.Messages[len(c.Messages)-40:]
	}
	c.DraftAttempt = nil
	c.Pending = ""
	c.PendingDraftID = ""
	if err := save(); err != nil {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
		return
	}
	if r.Header.Get("X-Kuldeep-Chat") == "inline" {
		show("")
		return
	}
	http.Redirect(w, r, data.Path, http.StatusSeeOther)
}

func (h *Handler) startChatLogin(data *views.ChatPageData) {
	h.chatState.login.Lock()
	defer h.chatState.login.Unlock()
	if h.chatState.cancelLogin != nil {
		h.chatState.cancelLogin()
	}
	flowCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	login, err := h.chatProvider.Login(flowCtx)
	if err != nil {
		cancel()
		data.Notice = "assistant.unavailable"
	} else {
		h.chatState.cancelLogin = cancel
		data.Login = login
	}
}

func (h *Handler) chatDraftExists(ctx context.Context, accountID, messageID string) (bool, error) {
	if h.mailCredentials() == nil {
		return false, errors.New("missing Gmail credentials")
	}
	token, err := h.mailCredentials().GetOAuthTokenForAccount(ctx, accountID)
	if err != nil {
		return false, err
	}
	query := url.Values{"q": {"rfc822msgid:" + strings.Trim(messageID, "<>")}, "labelIds": {"DRAFT"}, "maxResults": {"1"}}
	var result struct{ Messages []struct{ ID string } }
	err = doGoogleJSON(ctx, http.MethodGet, gmailAPIBaseURL+"/users/me/messages?"+query.Encode(), token, nil, &result)
	return len(result.Messages) > 0 && result.Messages[0].ID != "", err
}
