package handler

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"kuldeep/internal/codexchat"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"kuldeep/internal/auth"
	"kuldeep/internal/mailauth"
	"kuldeep/internal/providers"
)

func TestAssistantHundredClientBatch(t *testing.T) {
	h, db, _ := mcpTestServer(t)
	h.auth.Config().Mode = auth.ModePersonal
	if _, err := db.Write().Exec("INSERT OR REPLACE INTO auth_system_state(id,initialized,owner_user_id) VALUES (1,1,'owner')"); err != nil {
		t.Fatal(err)
	}
	fake := &chatPilotFake{}
	h.chatProvider = fake
	h.mailboxAuth = mailauth.New(&mailauth.Config{}, db, testMailboxCredentialKey)
	type gmailDraft struct {
		ID      string `json:"id"`
		Message struct {
			Raw string `json:"raw"`
		} `json:"message"`
	}
	drafts := map[string]gmailDraft{}
	submissions := map[string]int{}
	sentChecks := 0
	firstHandoff := make(chan struct{})
	finishHandoff := make(chan struct{})
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer token-")
		switch {
		case r.Method == "POST" && r.URL.Path == "/users/me/drafts":
			var d gmailDraft
			if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
				t.Error(err)
				return
			}
			n := len(drafts)
			d.ID = strconv.Itoa(n + 1)
			if token != strconv.Itoa(n%10) {
				t.Errorf("row %d used wrong Gmail", n+1)
			}
			drafts[d.ID] = d
			if d.ID == "7" {
				io.WriteString(w, "{")
				return
			}
			_ = json.NewEncoder(w).Encode(d)
		case r.Method == "GET" && r.URL.Path == "/users/me/drafts":
			if token != "6" || r.URL.Query().Get("q") == "" {
				t.Error("wrong draft recovery lookup")
			}
			io.WriteString(w, `{"drafts":[{"id":"7"}]}`)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/users/me/drafts/"):
			id := strings.TrimPrefix(r.URL.Path, "/users/me/drafts/")
			d := drafts[id]
			raw, _ := base64.RawURLEncoding.DecodeString(d.Message.Raw)
			if id == "2" {
				raw = append([]byte("Cc: outside@example.org\r\n"), raw...)
			}
			if id == "5" {
				raw = append([]byte("Content-Disposition: attachment; filename=plan.txt\r\n"), raw...)
			}
			if id == "3" {
				raw = []byte(strings.Replace(string(raw), "Original wording", "Updated wording", 1))
			}
			d.Message.Raw = base64.RawURLEncoding.EncodeToString(raw)
			_ = json.NewEncoder(w).Encode(d)
		case r.Method == "POST" && r.URL.Path == "/users/me/drafts/send":
			var d gmailDraft
			_ = json.NewDecoder(r.Body).Decode(&d)
			submissions[d.ID]++
			if d.ID == "11" {
				close(firstHandoff)
				<-finishHandoff
			}
			if d.ID == "2" || d.ID == "9" || d.ID == "10" {
				t.Errorf("sent held row %s", d.ID)
			}
			if d.ID == "3" {
				raw, _ := base64.RawURLEncoding.DecodeString(d.Message.Raw)
				if !strings.Contains(string(raw), "Updated wording") {
					t.Error("lost current draft wording")
				}
			}
			if d.ID == "4" {
				io.WriteString(w, "{")
				return
			}
			fmt.Fprintf(w, `{"id":"sent-%s"}`, d.ID)
		case r.Method == "GET" && r.URL.Path == "/users/me/messages" && r.URL.Query().Get("labelIds") == "INBOX" && (token == "0" || token == "1"):
			io.WriteString(w, `{"messages":[{"id":"most-recent"}]}`)
		case r.Method == "GET" && r.URL.Path == "/users/me/messages/most-recent" && (token == "0" || token == "1"):
			if token == "1" {
				io.WriteString(w, `{"internalDate":"123","snippet":"Later meeting"}`)
				return
			}
			io.WriteString(w, `{"snippet":"Meeting moved to Friday","payload":{"headers":[{"name":"Subject","value":"Update from Alex"}]}}`)
		case r.Method == "GET" && r.URL.Path == "/users/me/messages" && r.URL.Query().Get("labelIds") == "SENT":
			sentChecks++
			if sentChecks == 1 {
				io.WriteString(w, `{"messages":[]}`)
			} else {
				io.WriteString(w, `{"messages":[{"id":"reconciled"}]}`)
			}
		default:
			t.Errorf("unexpected Gmail call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer google.Close()
	base := gmailAPIBaseURL
	gmailAPIBaseURL = google.URL
	defer func() { gmailAPIBaseURL = base }()
	form := url.Values{}
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("pilot-%d", i)
		email := fmt.Sprintf("sales%d@example.com", i)
		if _, err := db.Write().Exec(`INSERT INTO accounts(id,user_id,provider,provider_account_id,email_address,display_name,imap_host,imap_port,imap_tls_mode,smtp_host,smtp_port,smtp_tls_mode,username) VALUES(?,'owner','gmail',?,?,?,'',993,'tls','',465,'tls',?)`, id, id, email, email, email); err != nil {
			t.Fatal(err)
		}
		expires := time.Now().Add(time.Hour)
		if err := h.mailboxAuth.UpsertOAuthAccount(t.Context(), id, providers.OAuthGoogle, id, "token-"+strconv.Itoa(i), "fake-refresh", "Bearer", &expires, "https://mail.google.com/"); err != nil {
			t.Fatal(err)
		}
		for _, a := range []string{"draft", "send", "rules"} {
			form.Add(a, id)
		}
	}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	call := func(path string, v url.Values) *httptest.ResponseRecorder {
		method := "GET"
		if v != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, ownerRequest(r))
		return w
	}
	if w := call("/assistant/permissions", form); w.Code != 303 {
		t.Fatalf("permissions %d", w.Code)
	}
	var csv strings.Builder
	csv.WriteString("email,sender,subject,body,group\n")
	for i := 0; i < 100; i++ {
		group := "client"
		if i == 8 || i == 9 {
			group = "leads"
		}
		fmt.Fprintf(&csv, "client%d@example.org,sales%d@example.com,Follow up,Original wording,%s\n", i+1, i%10, group)
	}
	if w := call("/assistant/sheet", url.Values{"csv": {csv.String()}}); w.Code != 303 {
		t.Fatalf("import %d %s", w.Code, w.Body.String())
	}
	ask := func(id, prompt string) {
		path := strings.TrimSuffix("/assistant/"+id, "/")
		page := call(path, nil)
		field := func(name string) string {
			m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
			if m == nil {
				t.Fatalf("missing %s", name)
			}
			return m[1]
		}
		w := call(path, url.Values{"prompt": {prompt}, "revision": {field("revision")}, "sheet_id": {field("sheet_id")}, "included_only": {"yes"}, "billing_account": {"pilot"}})
		if w.Code != 303 {
			t.Fatalf("chat %q: %d", prompt, w.Code)
		}
	}
	fake.answer = codexchat.Answer{ReadLatest: true, ConfirmedAccount: "pilot"}
	ask("pilot-0", "Open my latest mail.")
	if !strings.Contains(call("/assistant/pilot-0", nil).Body.String(), "Open Permissions to allow") {
		t.Fatal("missing read permission was not reported")
	}
	form.Set("version", "1")
	form.Set("read", "pilot-0")
	form.Add("read", "pilot-1")
	if w := call("/assistant/permissions", form); w.Code != 303 {
		t.Fatal("read permission")
	}
	ask("pilot-0", "Open my latest mail.")
	if !strings.Contains(call("/assistant/pilot-0", nil).Body.String(), "Meeting moved to Friday") {
		t.Fatal("latest mail was not retrieved")
	}
	ask("", "Open my latest mail.")
	if body := call("/assistant", nil).Body.String(); !strings.Contains(body, "Later meeting") || !strings.Contains(body, "sales1@example.com") {
		t.Fatal("shared chat did not find latest authorized inbox")
	}
	ask("", "sales0@example.com: Open my latest mail.")
	body := call("/assistant", nil).Body.String()
	if strings.LastIndex(body, "Meeting moved to Friday") <= strings.LastIndex(body, "Later meeting") {
		t.Fatal("named inbox did not narrow the read")
	}
	if fake.inputs[len(fake.inputs)-1].Mailbox != "sales0@example.com" {
		t.Fatal("named account missing from chat context")
	}
	fake.answer = codexchat.Answer{ConfirmedAccount: "pilot", Draft: &codexchat.Draft{Subject: "Follow up", Body: "Hello"}}
	for _, tc := range []struct{ prompt, notice string }{
		{"Draft a follow-up", "Which account should save this draft?"},
		{"i want you to draft a mail to client@example.org", "Which account should save this draft?"},
		{"missing@example.com: draft a follow-up", "Open Permissions"},
		{"sales0@example.com: send the next 10", "Sheet commands use"},
		{"disconnect account", "Start this command"},
	} {
		page := call("/assistant", nil)
		rev := regexp.MustCompile(`name="revision" value="([0-9]+)"`).FindStringSubmatch(page.Body.String())[1]
		before := len(fake.inputs)
		response := call("/assistant", url.Values{"prompt": {tc.prompt}, "revision": {rev}, "included_only": {"yes"}, "billing_account": {"pilot"}})
		if strings.HasPrefix(tc.notice, "Which") && (len(fake.inputs) != before || !strings.Contains(response.Body.String(), `data-draft-sender="sales0@example.com"`)) {
			t.Fatal("ambiguous draft must offer authorized senders before calling Codex")
		}
		if response.Code != 200 || !strings.Contains(response.Body.String(), tc.notice) || len(drafts) != 0 || len(submissions) != 0 {
			t.Fatalf("unsafe or unclear response to %q", tc.prompt)
		}
	}
	ask("", "draft all")
	h.chatState.worker.Lock()
	h.chatState.worker.Unlock()
	if len(drafts) != 100 || len(submissions) != 0 {
		t.Fatalf("drafts %d, sends %d", len(drafts), len(submissions))
	}
	ask("pilot-8", "hold group: leads")
	ask("pilot-9", "hold group: leads")
	ask("pilot-1", "send the next 10")
	if len(submissions) != 5 || submissions["11"] != 0 || sentChecks != 1 {
		t.Fatalf("first send %v, checks %d", submissions, sentChecks)
	}
	page := call("/assistant/sheet", nil).Body.String()
	for _, want := range []string{"delivery unconfirmed", "Draft-only group: leads", "changed sender or recipients", "changed attachments"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing row outcome %s", want)
		}
	}
	// Opening another conversation must continue where the first left off.
	h = New(db, h.accountStore, h.syncer, h.blobStore, h.auth, "", h.mailboxAuth)
	h.chatProvider = fake
	mux = http.NewServeMux()
	h.RegisterRoutes(mux)
	finished := make(chan struct{})
	go func() { defer close(finished); ask("pilot-6", "send the next 10") }()
	select {
	case <-firstHandoff:
	case <-time.After(15 * time.Second):
		t.Fatal("second send did not start")
	}
	form.Set("version", "2")
	form["send"] = form["send"][:9]
	// The in-flight Gmail request can finish, then the owner revokes the tenth sender.
	go func() { time.Sleep(15 * time.Millisecond); close(finishHandoff) }()
	if w := call("/assistant/permissions", form); w.Code != 303 {
		t.Fatal("could not revoke sending")
	}
	<-finished
	h.chatState.worker.Lock()
	h.chatState.worker.Unlock()
	if len(submissions) != 14 || submissions["4"] != 1 || submissions["20"] != 0 || submissions["19"] != 1 {
		t.Fatalf("resume: %v", submissions)
	}
	// Simulate a process stopping after Gmail accepted row four, before its
	// receipt reached SQLite. Resuming must search Sent without another POST.
	sheetID, err := db.GetSetting(t.Context(), "owner", activeSheetKey)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := h.readSheet(t.Context(), "owner", sheetID)
	if err != nil {
		t.Fatal(err)
	}
	rec.Job = &sheetJob{Mode: "send", Indexes: []int{3}, RequestID: "interrupted"}
	if err := h.saveSheet(t.Context(), "owner", &rec); err != nil {
		t.Fatal(err)
	}
	h = New(db, h.accountStore, h.syncer, h.blobStore, h.auth, "", h.mailboxAuth)
	h.chatProvider = fake
	mux = http.NewServeMux()
	h.RegisterRoutes(mux)
	ask("pilot-6", "resume batch")
	ask("pilot-6", "check unconfirmed drafts")
	rec, err = h.readSheet(t.Context(), "owner", sheetID)
	if err != nil || rec.Rows[3].State != "sent" || rec.Rows[6].DraftID != "7" || submissions["4"] != 1 || len(drafts) != 100 {
		t.Fatalf("recovery: %v, send state %s, draft state %s", err, rec.Rows[3].State, rec.Rows[6].State)
	}

}
