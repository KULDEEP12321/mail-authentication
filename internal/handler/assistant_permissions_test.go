package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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
