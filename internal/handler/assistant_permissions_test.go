package handler

import (
	"errors"
	"html"
	"kuldeep/internal/storage"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"kuldeep/internal/auth"
)

func TestAssistantOwnerGrants(t *testing.T) {
	h, db, _ := mcpTestServer(t)
	h.auth.Config().Mode = auth.ModePersonal
	if _, err := db.Write().Exec("INSERT OR REPLACE INTO auth_system_state(id,initialized,owner_user_id) VALUES (1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write().Exec("UPDATE accounts SET provider='gmail'"); err != nil {
		t.Fatal(err)
	}
	h.chatProvider = &chatPilotFake{}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	call := func(user string, form url.Values) *httptest.ResponseRecorder {
		method := "GET"
		if form != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/assistant/permissions", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{ID: user})))
		return w
	}
	if w := call("owner", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "owner@example.com") {
		t.Fatalf("owner cannot choose permissions: %d", w.Code)
	}
	form := url.Values{"read": {"victim-account"}}
	if w := call("attacker", form); w.Code != 404 {
		t.Fatalf("foreign user changed grant: %d", w.Code)
	}
	if w := call("owner", url.Values{"read": {"attacker-account"}}); w.Code != 400 {
		t.Fatalf("accepted foreign mailbox: %d", w.Code)
	}
	if w := call("owner", form); w.Code != 303 {
		t.Fatalf("save grants: %d", w.Code)
	}
	if w := call("owner", nil); !strings.Contains(w.Body.String(), `aria-checked="true"`) {
		t.Fatal("grant was lost")
	}
	if w := call("owner", url.Values{"version": {"1"}}); w.Code != 303 {
		t.Fatal("unable to revoke grant")
	}
	if w := call("owner", nil); strings.Contains(w.Body.String(), `aria-checked="true"`) {
		t.Fatal("revoked grant is still checked")
	}
}

func TestAssistantSheetRequiresOwnerAndRemembersImport(t *testing.T) {
	h, db, _ := mcpTestServer(t)
	h.auth.Config().Mode = auth.ModePersonal
	if _, err := db.Write().Exec("INSERT OR REPLACE INTO auth_system_state(id,initialized,owner_user_id) VALUES (1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	call := func(method, user string, values url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/assistant/sheet", strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(auth.ContextWithUser(r.Context(), &auth.User{ID: user})))
		return w
	}
	v := url.Values{"csv": {"email,sender,name\nalex@example.org,owner@example.com,Alex\n"}}
	if w := call("POST", "attacker", v); w.Code != 404 {
		t.Fatalf("foreign upload: %d", w.Code)
	}
	if w := call("POST", "owner", v); w.Code != 303 {
		t.Fatalf("import: %d", w.Code)
	}
	if w := call("GET", "owner", nil); !strings.Contains(w.Body.String(), "alex@example.org") {
		t.Fatal("imported row missing")
	}
}

func TestAssistantConfirmsTokenRevocationInsideChat(t *testing.T) {
	h, db, _ := mcpTestServer(t)
	h.auth.Config().Mode = auth.ModePersonal
	if _, err := db.Write().Exec("INSERT OR REPLACE INTO auth_system_state(id,initialized,owner_user_id) VALUES(1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write().Exec("UPDATE accounts SET provider='gmail'"); err != nil {
		t.Fatal(err)
	}
	token, _, err := db.CreateMCPToken(t.Context(), storage.MCPTokenInput{UserID: "owner", Name: "Sample app", Kind: "oauth", Scopes: []string{"mail.read"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAssistantGrants(t.Context(), "owner", storage.AssistantGrants{Actions: map[string][]string{"tokens": {"*"}}}); err != nil {
		t.Fatal(err)
	}
	h.chatProvider = &chatPilotFake{}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	ask := func(command, revision, confirm string) *httptest.ResponseRecorder {
		v := url.Values{"prompt": {command}, "revision": {revision}, "included_only": {"yes"}, "billing_account": {"pilot"}, "confirm_action": {confirm}}
		r := httptest.NewRequest("POST", "/assistant/victim-account", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, ownerRequest(r))
		return w
	}
	cmd := "revoke token: " + token.ID
	w := ask(cmd, "0", "")
	field := regexp.MustCompile(`name="confirm_action" value="([^"]+)"`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || field == nil {
		t.Fatalf("no confirmation dialog: %d", w.Code)
	}
	list, err := db.ListMCPTokens(t.Context(), "owner")
	if err != nil || len(list) != 1 || list[0].RevokedAt != nil {
		t.Fatal("token was revoked before confirmation")
	}
	if w := ask(cmd, "1", html.UnescapeString(field[1])); w.Code != 303 {
		t.Fatalf("confirmed release: %d", w.Code)
	}
	list, err = db.ListMCPTokens(t.Context(), "owner")
	if err != nil || len(list) != 1 || list[0].RevokedAt == nil {
		t.Fatal("token remained active after confirmation")
	}
}

func TestAssistantAdminUsesIndependentMailboxAndAppGrants(t *testing.T) {
	h, db, _ := mcpTestServer(t)
	ctx := t.Context()
	if _, err := db.Write().Exec("UPDATE accounts SET provider='gmail'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write().Exec("INSERT INTO signatures(id,user_id,name,text_body) VALUES('signature-1','owner','Customer support','Thanks')"); err != nil {
		t.Fatal(err)
	}
	r := ownerRequest(httptest.NewRequest("POST", "/assistant/victim-account", nil))
	for _, cmd := range []string{"use signature", "pause sync", "disconnect account", "revoke app", "revoke token"} {
		if _, err := h.runAssistantAdmin(r, "owner", "victim-account", cmd, "signature-1"); !errors.Is(err, errAssistantDenied) {
			t.Fatalf("%s before grant: %v", cmd, err)
		}
	}
	if err := db.SaveAssistantGrants(ctx, "owner", storage.AssistantGrants{Actions: map[string][]string{"settings": {"victim-account"}, "connections": {"victim-account"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runAssistantAdmin(r, "owner", "victim-account", "use signature", "signature-1"); err != nil {
		t.Fatal(err)
	}
	config, err := db.GetAccountSignatureSettings(ctx, "owner", "victim-account")
	if err != nil || !config.NewEnabled || config.NewSignatureID != "signature-1" {
		t.Fatal("signature not saved")
	}
	if _, err := h.runAssistantAdmin(r, "owner", "victim-account", "pause sync", ""); err != nil {
		t.Fatal(err)
	}
	if paused, err := db.AccountSyncPaused(ctx, "victim-account"); err != nil || !paused {
		t.Fatal("mailbox still syncing")
	}
	if _, err := h.runAssistantAdmin(r, "owner", "victim-account", "list connected apps", ""); !errors.Is(err, errAssistantDenied) {
		t.Fatal("mailbox grant allowed app administration")
	}
}
