package codexchat_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kuldeep/internal/codexchat"
)

// Use the test executable as an offline App Server. The real client starts it
// with the same command line and stdio protocol it uses for an installed CLI.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "app-server" {
		os.Exit(serveTestProtocol(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func serveTestProtocol(args []string) int {
	if len(args) == 4 && args[0] == "generate-json-schema" && args[1] == "--experimental" && args[2] == "--out" {
		dir := filepath.Join(args[3], "v2")
		if os.MkdirAll(dir, 0700) != nil || os.WriteFile(filepath.Join(dir, "ThreadStartParams.json"), []byte(`{"properties":{"isolatedDynamicTools":{"type":"boolean"}}}`), 0600) != nil {
			return 1
		}
		return 0
	}
	if strings.Join(args, " ") != "--forced-login-method chatgpt --stdio" || os.Getenv("OPENAI_API_KEY") != "" {
		return 1
	}
	input := bufio.NewScanner(os.Stdin)
	emit := func(s string) { fmt.Println(s) }
	for input.Scan() {
		var msg struct {
			ID     int
			Method string
			Params json.RawMessage
		}
		if json.Unmarshal(input.Bytes(), &msg) != nil {
			return 1
		}
		result := func(data string) { fmt.Printf("{\"id\":%d,\"result\":%s}\n", msg.ID, data) }
		switch msg.Method {
		case "initialize":
			result("{}")
		case "initialized":
		case "account/login/start":
			var grant struct{ Type string }
			if json.Unmarshal(msg.Params, &grant) != nil || grant.Type != "chatgptDeviceCode" {
				return 1
			}
			result(`{"loginId":"one","verificationUrl":"https://auth.openai.com/codex/device","userCode":"PILOT-CODE"}`)
			emit(`{"method":"account/login/completed","params":{"success":true,"loginId":"one"}}`)
		case "account/read":
			result(`{"account":{"type":"chatgpt","planType":"plus","email":"person@example.net"}}`)
		case "account/rateLimits/read":
			included := filepath.Base(os.Args[0]) != "exhausted"
			result(fmt.Sprintf(`{"accountId":"account-one","ordinaryUsageAllowed":%t,"rateLimits":{"individualLimit":{"limit":"0"},"planType":"plus","credits":{"hasCredits":false,"unlimited":false}}}`, included))
		case "thread/start":
			var cfg struct {
				Ephemeral, IsolatedDynamicTools, AllowProviderModelFallback bool
				ModelProvider                                               string
			}
			if json.Unmarshal(msg.Params, &cfg) != nil || !cfg.Ephemeral || !cfg.IsolatedDynamicTools || cfg.AllowProviderModelFallback || cfg.ModelProvider != "openai" {
				return 1
			}
			result(`{"thread":{"id":"thread-one"}}`)
		case "turn/start":
			if strings.Contains(string(msg.Params), "start limit") {
				fmt.Printf(`{"id":%d,"error":{"code":429,"message":"rate limited"}}`+"\n", msg.ID)
				continue
			}
			result("{}")
			switch {
			case strings.Contains(string(msg.Params), "rolling limit"):
				emit(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"secondary":{"usedPercent":100}}}}`)
			case strings.Contains(string(msg.Params), "terminal limit"):
				emit(`{"method":"turn/completed","params":{"turn":{"status":"failed","error":{"codexErrorInfo":"rateLimitExceeded"}}}}`)
			default:
				emit(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":25}}}}`)
				emit(`{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"{\"reply\":\"Friday\",\"draft\":null}"}}}`)
				emit(`{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`)
			}
		default:
			return 1
		}
	}
	return 0
}
func TestSubscriptionChatProtocol(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_API_KEY", "must-not-be-inherited")
	client := codexchat.Client{Path: exe}
	login, err := client.Login(t.Context())
	if err != nil || login.UserCode != "PILOT-CODE" || login.VerificationURL != "https://auth.openai.com/codex/device" {
		t.Fatalf("device sign-in = %+v, %v", login, err)
	}
	account, err := client.Status(t.Context())
	if err != nil || account.Email != "person@example.net" || account.ID != "account-one" {
		t.Fatalf("login status = %+v, %v", account, err)
	}
	for _, tt := range []struct {
		prompt, confirmed string
		want              error
	}{
		{"follow-up", "account-one", nil}, {"start limit", "account-one", codexchat.ErrPaused}, {"rolling limit", "account-one", codexchat.ErrPaused}, {"terminal limit", "account-one", codexchat.ErrPaused}, {"account switched", "previous-account", codexchat.ErrBilling},
	} {
		t.Run(tt.prompt, func(t *testing.T) {
			a, err := client.Chat(t.Context(), codexchat.Input{Prompt: tt.prompt, ConfirmedAccount: tt.confirmed})
			if !errors.Is(err, tt.want) || (err == nil && a.Reply != "Friday") {
				t.Fatalf("answer %+v, err %v", a, err)
			}
		})
	}
	exhausted := filepath.Join(t.TempDir(), "exhausted")
	if err := os.Link(exe, exhausted); err != nil {
		t.Fatal(err)
	}
	_, err = (codexchat.Client{Path: exhausted}).Chat(t.Context(), codexchat.Input{Prompt: "No allowance", ConfirmedAccount: "account-one"})
	if !errors.Is(err, codexchat.ErrPaused) {
		t.Fatalf("expected pause before starting a turn: %v", err)
	}
}
