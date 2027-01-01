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
	turn        sync.Mutex
	login       sync.Mutex
	cancelLogin context.CancelFunc
}
type transcript struct {
	Revision                int
	Messages                []codexchat.Message
	Pending, PendingDraftID string
	ConfirmedAccount        string
}

func (h *Handler) registerChatRoutes(mux *http.ServeMux) {
	if h.chatState == nil {
		h.chatState = &chatRuntime{}
	}
	if h.chatProvider == nil {
		h.chatProvider = codexchat.Client{Path: codexchat.Locate()}
	}
	for _, pattern := range []string{"GET /assistant", "POST /assistant/connect", "GET /assistant/{account}", "POST /assistant/{account}"} {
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
	render := func() {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := views.ChatPage(data).Render(ctx, w); err != nil {
			log.Printf("render mail assistant: %v", err)
		}
	}
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 48<<10)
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
	if id != "" && data.Email == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		var statusErr error
		data.Subscription, statusErr = h.chatProvider.Status(ctx)
		switch {
		case errors.Is(statusErr, codexchat.ErrSignIn):
			data.NeedLogin = true
		case errors.Is(statusErr, codexchat.ErrPaused):
			data.Notice = "assistant.limit"
		case statusErr != nil:
			data.Notice = "assistant.unavailable"
		}
	}
	if id == "" {
		render()
		return
	}
	data.Path = "/assistant/" + url.PathEscape(id)
	if !h.chatState.turn.TryLock() {
		http.Error(w, i18n.T(ctx, "assistant.busy"), http.StatusConflict)
		return
	}
	defer h.chatState.turn.Unlock()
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
	show := func() {
		if r.Method == http.MethodPost {
			data.Subscription, _ = h.chatProvider.Status(ctx)
		}

		data.Prompt = c.Pending
		data.Confirmed = c.ConfirmedAccount != "" && c.ConfirmedAccount == data.Subscription.ID
		data.Revision = strconv.Itoa(c.Revision)
		data.Messages = c.Messages
		render()
	}
	if r.Method == "GET" {
		show()
		return
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || rev != c.Revision {
		http.Error(w, i18n.T(ctx, "assistant.stale"), 409)
		return
	}
	confirmBilling := r.PostForm.Get("included_only") == "yes"
	if c.ConfirmedAccount == "" && !confirmBilling {
		data.Notice = "assistant.billing"
		show()
		return
	}
	prompt := strings.TrimSpace(r.PostForm.Get("prompt"))
	if prompt == "" || len(prompt) > 12000 {
		http.Error(w, i18n.T(ctx, "server.error.invalid_form"), 400)
		return
	}
	if c.Pending != prompt || c.PendingDraftID == "" {
		c.PendingDraftID = message.NewMessageID()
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
	answer, err := h.chatProvider.Chat(ctx, codexchat.Input{
		Mailbox: data.Email, History: c.Messages, Prompt: prompt, ConfirmedAccount: confirmed,
	})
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
		show()
		return
	}
	c.ConfirmedAccount = answer.ConfirmedAccount
	if d := answer.Draft; d != nil {
		scope := withMCPPolicy(ctx, mcpPolicyFrom([]string{mcpOwnMailboxKey(id)}))
		input := mcpComposeIn{AccountID: id, From: data.Email, Subject: d.Subject, Body: d.Body}
		if d.To != "" {
			input.To = []string{d.To}
		}
		receipt, draftErr := h.mcpCompose(scope, owner, input, url.Values{"draft_id": {c.PendingDraftID}}, "", true)
		if draftErr != nil || receipt.DraftID == "" {
			data.Notice = "assistant.draft_failed"
			show()
			return
		}
		answer.Reply = i18n.T(ctx, "assistant.saved") + " · " + d.Subject
		if d.To != "" {
			answer.Reply += "\n" + d.To
		}
		answer.Reply += "\n" + d.Body
	}
	c.Messages = append(c.Messages, codexchat.Message{Role: "user", Text: prompt}, codexchat.Message{Role: "assistant", Text: answer.Reply})
	if len(c.Messages) > 40 {
		c.Messages = c.Messages[len(c.Messages)-40:]
	}
	c.Pending = ""
	c.PendingDraftID = ""
	if err := save(); err != nil {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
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
