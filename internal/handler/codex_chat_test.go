package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kuldeep/internal/auth"
	"kuldeep/internal/codexchat"
	"kuldeep/internal/mailauth"
	"kuldeep/internal/providers"
	"kuldeep/internal/storage"
)

type chatPilotFake struct {
	inputs []codexchat.Input
	answer codexchat.Answer
	err    error
}

func (f *chatPilotFake) Status(context.Context) (codexchat.Account, error) {
	return codexchat.Account{ID: "pilot", Email: "pilot@example.com"}, f.err
}
func (f *chatPilotFake) Login(context.Context) (codexchat.SignIn, error) {
	return codexchat.SignIn{VerificationURL: "https://auth.openai.com/codex/device", UserCode: "PILOT-CODE"}, nil
}
func (f *chatPilotFake) Chat(_ context.Context, in codexchat.Input) (codexchat.Answer, error) {
	f.inputs = append(f.inputs, in)
	return f.answer, f.err
}

func TestChatFollowsUpOnlyInSelectedOwnedMailbox(t *testing.T) {
	h, db, _ := mcpTestServer(t)
	h.auth.Config().Mode = auth.ModePersonal
	if _, err := db.Write().Exec("INSERT OR REPLACE INTO auth_system_state(id,initialized,owner_user_id) VALUES (1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write().Exec(`UPDATE accounts SET provider='gmail'`); err != nil {
		t.Fatal(err)
	}
	fake := &chatPilotFake{answer: codexchat.Answer{Reply: "The reminder is for Friday."}}
	h.chatProvider = fake
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	call := func(method, path string, v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r = r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{ID: "owner"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	const path = "/assistant/victim-account"
	if page := call("GET", "/assistant", nil); !strings.Contains(page.Body.String(), `id="chat-prompt"`) || strings.Contains(page.Body.String(), "Choose a Gmail account") {
		t.Fatal("assistant should open directly into chat")
	}
	r := httptest.NewRequest("GET", "/assistant", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{ID: "attacker"})))
	if w.Code != 404 {
		t.Fatal("another local user can access owner subscription")
	}
	if w := call("GET", path, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "owner@example.com") {
		t.Fatalf("mailbox page %d", w.Code)
	}
	if w := call("POST", "/assistant/attacker-account", url.Values{"prompt": {"Hello"}}); w.Code != 404 {
		t.Fatalf("foreign account %d", w.Code)
	}
	for i, p := range []string{strings.Repeat("金", 12000), "Which day did you say?"} {
		w := call("POST", path, url.Values{"prompt": {p}, "revision": {[]string{"0", "1"}[i]}, "included_only": {"yes"}, "billing_account": {"pilot"}})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("turn %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if len(fake.inputs) != 2 || len(fake.inputs[1].History) != 2 || fake.inputs[1].History[1].Text != "The reminder is for Friday." {
		t.Fatalf("missing follow-up history: %+v", fake.inputs)
	}
	h.chatState.turn.Lock()
	busyRead := call("GET", path, nil)
	busyPost := call("POST", path, url.Values{"prompt": {"Unsent follow-up"}, "revision": {"1"}})
	h.chatState.turn.Unlock()
	if busyRead.Code != http.StatusOK || !strings.Contains(busyRead.Body.String(), "Which day did you say?") {
		t.Fatal("busy conversation did not open normally")
	}
	for _, want := range []string{`role="status"`, "Which day did you say?", "Unsent follow-up</textarea>", `name="revision" value="1"`} {
		if busyPost.Code != http.StatusConflict || !strings.Contains(busyPost.Body.String(), want) || len(fake.inputs) != 2 {
			t.Fatalf("busy submission missing %q or replayed a turn", want)
		}
	}
	stale := call("POST", path, url.Values{"prompt": {"Review <Friday>"}, "revision": {"1"}})
	if stale.Code != http.StatusConflict || len(fake.inputs) != 2 {
		t.Fatal("replayed stale turn")
	}
	for _, want := range []string{`name="revision" value="2"`, "Which day did you say?", "Review &lt;Friday&gt;</textarea>", `role="status"`} {
		if !strings.Contains(stale.Body.String(), want) {
			t.Fatalf("stale response missing %q", want)
		}
	}
	replay := call("POST", path, url.Values{"prompt": {"Which day did you say?"}, "revision": {"1"}})
	if replay.Code != http.StatusSeeOther || replay.Header().Get("Location") != path || len(fake.inputs) != 2 {
		t.Fatal("resubmitting a completed turn should reopen the current chat")
	}
	fake.err = codexchat.ErrPaused
	if w := call("POST", path, url.Values{"prompt": {"Keep this prompt"}, "revision": {"2"}, "included_only": {"yes"}, "billing_account": {"pilot"}}); w.Code != 200 || !strings.Contains(w.Body.String(), "Chat paused. Kuldeep could not confirm") {
		t.Fatal("missing pause notice")
	}
	if w := call("GET", path, nil); strings.Contains(w.Body.String(), `id="chat-prompt"`) || !strings.Contains(w.Body.String(), "Keep this prompt") {
		t.Fatal("paused chat must show the saved prompt and hide the composer")
	}
	fake.err = nil
	if w := call("POST", path, url.Values{"prompt": {"Keep this prompt"}, "revision": {"3"}, "included_only": {"yes"}, "billing_account": {"pilot"}}); w.Code != 303 || len(fake.inputs[3].History) != 4 {
		t.Fatal("resume did not use last completed conversation")
	}
	fake.answer.VerifiedAccount = codexchat.Account{ID: "pilot", Email: "verified@example.com"}
	inline := httptest.NewRequest("POST", "/assistant", strings.NewReader("prompt=Hello&revision=0&included_only=yes&billing_account=pilot"))
	inline.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	inline.Header.Set("X-Kuldeep-Chat", "inline")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, ownerRequest(inline))
	if response.Code != 200 || !strings.Contains(response.Body.String(), "verified@example.com") || !strings.Contains(response.Body.String(), `name="revision" value="1"`) {
		t.Fatal("inline turn should return the updated conversation without another status check or redirect")
	}
	fake.err = io.ErrUnexpectedEOF
	if w := call("GET", "/assistant", nil); strings.Contains(w.Body.String(), "Sign in with ChatGPT") || !strings.Contains(w.Body.String(), "Codex is unavailable") {
		t.Fatal("provider outage offered sign-in")
	}
	if w := call("POST", path, url.Values{"prompt": {"Try status refresh"}, "revision": {"4"}, "included_only": {"yes"}, "billing_account": {"pilot"}}); !strings.Contains(w.Body.String(), "Codex is unavailable") || strings.Contains(w.Body.String(), `name="billing_account"`) {
		t.Fatal("status failure rendered an unusable billing form")
	}
	fake.err = codexchat.ErrSignIn
	if w := call("GET", "/assistant", nil); !strings.Contains(w.Body.String(), "Sign in with ChatGPT") {
		t.Fatal("no sign-in action")
	}
	if w := call("GET", "/assistant/connect", nil); w.Code != 404 {
		t.Fatal("GET started device login")
	}
	if w := call("POST", "/assistant/connect", nil); !strings.Contains(w.Body.String(), "PILOT-CODE") {
		t.Fatal("sign-in instructions missing")
	}
}

func chatGmailFixture(t *testing.T, subject string, lostReply bool) (*Handler, func(string, map[string]any) (map[string]any, bool, string)) {
	t.Helper()
	h, db, _, call := mcpWriteSession(t, MCPScopeMailRead)
	h.auth.Config().Mode = auth.ModePersonal
	if _, err := db.Write().Exec("INSERT OR REPLACE INTO auth_system_state(id,initialized,owner_user_id) VALUES (1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write().Exec(`UPDATE accounts SET provider='gmail', provider_account_id='sub' WHERE id='victim-account'`); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(t.Context(), "owner", assistantGrantKey, `{"Revision":1,"Actions":{"draft":["victim-account"]}}`); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	h.mailboxAuth = mailauth.New(&mailauth.Config{}, db, testMailboxCredentialKey)
	if err := h.mailboxAuth.UpsertOAuthAccount(t.Context(), "victim-account", providers.OAuthGoogle, "sub", "fake-token", "fake-refresh", "Bearer", &expires, "https://mail.google.com/"); err != nil {
		t.Fatal(err)
	}
	var saves, searches atomic.Int32
	t.Cleanup(func() {
		if saved := saves.Load(); saved != 1 {
			t.Errorf("Gmail received %d draft creations, want one", saved)
		}
	})
	gmail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lostReply && r.Method == "GET" && r.URL.Path == "/users/me/messages" && r.URL.Query().Get("labelIds") == "DRAFT" && strings.HasPrefix(r.URL.Query().Get("q"), "rfc822msgid:") {
			if searches.Add(1) == 1 {
				io.WriteString(w, `{"messages":[]}`)
				return
			}
			io.WriteString(w, `{"messages":[{"id":"test-message"}]}`)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/users/me/drafts" {
			t.Errorf("unexpected Gmail operation %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var upload struct{ Message struct{ Raw string } }
		if err := json.NewDecoder(r.Body).Decode(&upload); err != nil {
			t.Error(err)
			return
		}
		raw, err := base64.RawURLEncoding.DecodeString(upload.Message.Raw)
		if err != nil {
			t.Error(err)
			return
		}
		msg, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Error(err)
			return
		}
		if msg.Header.Get("Subject") != subject || !strings.Contains(msg.Header.Get("From"), "owner@example.com") || r.Header.Get("Authorization") != "Bearer fake-token" {
			t.Error("incorrect Gmail draft or mailbox credential")
			return
		}
		saves.Add(1)
		if lostReply {
			io.WriteString(w, "{")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"test-draft","message":{"id":"test-message"}}`)
	}))
	t.Cleanup(gmail.Close)
	oldBase := gmailAPIBaseURL
	gmailAPIBaseURL = gmail.URL
	t.Cleanup(func() { gmailAPIBaseURL = oldBase })
	return h, call
}

func TestChatSavesDraftInSelectedGmail(t *testing.T) {
	h, call := chatGmailFixture(t, "Garden reminder", false)
	h.chatProvider = &chatPilotFake{answer: codexchat.Answer{Reply: "Here is the reminder.", Draft: &codexchat.Draft{Subject: "Garden reminder", Body: "Bring the flowers on Friday."}}}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	v := url.Values{"prompt": {"Draft a garden reminder"}, "revision": {"0"}, "included_only": {"yes"}, "billing_account": {"pilot"}}
	r := httptest.NewRequest("POST", "/assistant/victim-account", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r = r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{ID: "owner"}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatalf("draft turn %d %s", w.Code, w.Body.String())
	}
	_, bad, text := call("list_messages", map[string]any{"folder_id": "own-drafts"})
	if bad || !strings.Contains(text, "Garden reminder") {
		t.Fatalf("Drafts: %s", text)
	}
}

func TestSharedChatRecoversGmailDraftAfterLostReceipt(t *testing.T) {
	h, _ := chatGmailFixture(t, "Garden reminder", true)
	fake := &chatPilotFake{answer: codexchat.Answer{Reply: "Draft", Draft: &codexchat.Draft{Subject: "Garden reminder", Body: "Reminder."}}}
	h.chatProvider = fake
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	for i, revision := range []string{"0", "1", "2"} {
		v := url.Values{"prompt": {"Draft a reminder"}, "revision": {revision}, "included_only": {"yes"}, "billing_account": {"pilot"}}
		r := httptest.NewRequest("POST", "/assistant", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{ID: "owner"})))
		if w.Code != []int{200, 200, 303}[i] {
			t.Fatalf("attempt %d returned %d", i, w.Code)
		}
	}
	if len(fake.inputs) != 1 {
		t.Fatalf("generated %d times", len(fake.inputs))
	}
}

func TestAssistantSendsOnlyTheAddressedDraftInThisChat(t *testing.T) {
	h, _ := chatGmailFixture(t, "Garden reminder", false)
	fake := &chatPilotFake{answer: codexchat.Answer{Reply: "Draft", ConfirmedAccount: "pilot", Draft: &codexchat.Draft{To: "client@example.org", Subject: "Garden reminder", Body: "Visit on Friday."}}}
	h.chatProvider = fake
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	ask := func(prompt, rev string) {
		form := url.Values{"prompt": {prompt}, "revision": {rev}, "included_only": {"yes"}, "billing_account": {"pilot"}}
		r := httptest.NewRequest("POST", "/assistant/victim-account", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, ownerRequest(r))
		if w.Code != 303 {
			t.Fatalf("chat %s: %d", rev, w.Code)
		}
	}
	ask("Draft a garden reminder for client@example.org", "0")
	ask("send that draft", "1") // only draft permission so far
	if err := h.db.SaveAssistantGrants(t.Context(), "owner", storage.AssistantGrants{Revision: 1, Actions: map[string][]string{"send": {"victim-account"}}}); err != nil {
		t.Fatal(err)
	}
	var sends atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-token" {
			t.Error("wrong account")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /users/me/drafts":
			if !strings.HasPrefix(r.URL.Query().Get("q"), "rfc822msgid:") {
				t.Error("missing saved message ID")
			}
			io.WriteString(w, `{"drafts":[{"id":"draft-of-this-chat"}]}`)
		case "GET /users/me/drafts/draft-of-this-chat":
			raw := base64.RawURLEncoding.EncodeToString([]byte("From: owner@example.com\r\nTo: client@example.org\r\nSubject: Garden reminder\r\nContent-Type: text/plain\r\n\r\nVisit on Saturday."))
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "draft-of-this-chat", "message": map[string]string{"raw": raw}})
		case "POST /users/me/messages/send":
			var payload struct{ Raw string }
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			raw, _ := base64.RawURLEncoding.DecodeString(payload.Raw)
			msg, err := inspectAssistantMail(raw)
			if err != nil || msg.FromEmail != "owner@example.com" || len(msg.To) != 1 || msg.To[0].Address != "client@example.org" || msg.Subject != "Testing" || !strings.Contains(msg.TextBody, "The day is good.") {
				t.Errorf("incorrect direct mail %v: %v", msg, err)
			}
			sends.Add(1)
			io.WriteString(w, `{"id":"sent-direct"}`)
		case "POST /users/me/drafts/send":
			sends.Add(1)
			io.WriteString(w, `{"id":"sent"}`)
		default:
			t.Errorf("unexpected call: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer remote.Close()
	gmailAPIBaseURL = remote.URL
	ask("send that draft", "2")
	ask("send that draft", "3")
	if sends.Load() != 1 || len(fake.inputs) != 1 {
		t.Fatalf("got %d sends, %d model turns", sends.Load(), len(fake.inputs))
	}

	fake.answer = codexchat.Answer{ConfirmedAccount: "pilot", Preview: &codexchat.Preview{From: "owner@example.com", To: "client@example.org", Subject: "Testing", Body: "The day is good."}}
	ask("Send an email to client@example.org about today", "4")
	if sends.Load() != 1 {
		t.Fatal("preview sent mail")
	}
	ask("no send it , using the app itself.", "5")
	ask("send it", "6")
	if sends.Load() != 2 || len(fake.inputs) != 2 {
		t.Fatalf("got %d sends, %d turns", sends.Load(), len(fake.inputs))
	}
}

func TestAssistantRejectsAmbiguousSend(t *testing.T) {
	for _, cmd := range []string{"no send it", "don't send it", "send it?", "send it to someone else", "send it later", "do not send it", "send it and delete it", "send it if ready"} {
		if sendPreview.MatchString(cmd) {
			t.Error(cmd)
		}
	}
}
