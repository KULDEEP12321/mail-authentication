package codexchat

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	ErrPaused  = errors.New("included Codex usage is exhausted or cannot be verified")
	ErrBilling = errors.New("confirm the spending settings for this ChatGPT account")
	ErrSignIn  = errors.New("ChatGPT sign-in required")
)

type Client struct{ Path string }

// Locate finds the installed Codex CLI, including the macOS desktop app for
// launch agents whose PATH does not include its bundled binary.
func Locate() string {
	if p, err := exec.LookPath("codex"); err == nil {
		return p
	}
	if runtime.GOOS == "darwin" {
		const p = "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"
		if f, err := os.Stat(p); err == nil && f.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}
type Input struct {
	Mailbox          string
	History          []Message
	Prompt           string
	ConfirmedAccount string `json:"-"`
}
type Draft struct{ To, Subject, Body string }
type Preview struct{ From, To, Subject, Body string }
type Answer struct {
	Preview          *Preview
	VerifiedAccount  Account `json:"-"`
	ReadLatest       bool
	Reply            string
	Draft            *Draft
	ConfirmedAccount string `json:"-"`
}

type packet struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Params json.RawMessage `json:"params"`
	Error  *struct {
		Code    int
		Message string
	} `json:"error"`
}
type process struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	input  io.WriteCloser
	scan   *bufio.Scanner
	next   int
	dir    string
}

func (c Client) start(ctx context.Context) (*process, error) {
	if c.Path == "" {
		return nil, errors.New("Codex is unavailable")
	}
	dir, err := os.MkdirTemp("", "kuldeep-chat-")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, c.Path, "app-server", "--forced-login-method", "chatgpt", "--stdio")
	cmd.Dir = dir
	// Only the official client handles its login. Do not inherit API keys,
	// custom endpoint overrides or the mail server's environment.
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "TMPDIR=" + os.TempDir()}
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		in.Close()
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	p := &process{cmd: cmd, input: in, scan: bufio.NewScanner(out), cancel: cancel, dir: dir}
	p.scan.Buffer(make([]byte, 65536), 4<<20)
	err = p.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "kuldeep", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}, nil)
	if err == nil {
		err = json.NewEncoder(in).Encode(map[string]string{"method": "initialized"})
	}
	if err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}
func (p *process) close() {
	p.input.Close()
	p.cancel()
	_ = p.cmd.Wait()
	_ = os.RemoveAll(p.dir)
}
func (p *process) read() (packet, error) {
	for p.scan.Scan() {
		var v packet
		if err := json.Unmarshal(p.scan.Bytes(), &v); err != nil {
			return packet{}, err
		}
		if v.Method == "account/rateLimits/updated" {
			var update struct{ RateLimits *usageSnapshot }
			if json.Unmarshal(v.Params, &update) != nil || update.RateLimits == nil || update.RateLimits.blocked() {
				return packet{}, ErrPaused
			}
		}
		return v, nil
	}
	if err := p.scan.Err(); err != nil {
		return packet{}, err
	}
	return packet{}, io.ErrUnexpectedEOF
}
func (p *process) call(method string, params any, out any) error {
	p.next++
	if err := json.NewEncoder(p.input).Encode(map[string]any{"id": p.next, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		v, err := p.read()
		if err != nil {
			return err
		}
		if v.ID != p.next || v.Method != "" {
			continue
		}
		if v.Error != nil {
			if v.Error.Code == 429 {
				return ErrPaused
			}
			return fmt.Errorf("Codex %s (%d): %s", method, v.Error.Code, v.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(v.Result, out)
		}
		return nil
	}
}

type Account struct{ ID, Email string }

func (p *process) allowance() (Account, error) {
	var who struct {
		Account *struct{ Type, PlanType, Email string }
	}
	if err := p.call("account/read", map[string]bool{"refreshToken": false}, &who); err != nil {
		return Account{}, err
	}
	if who.Account == nil || who.Account.Type != "chatgpt" {
		return Account{}, ErrSignIn
	}
	var a Allowance
	err := p.call("account/rateLimits/read", map[string]any{}, &a)
	account := Account{ID: a.AccountID, Email: who.Account.Email}
	if account.ID == "" {
		account.ID = account.Email
	}
	if err != nil || account.Email == "" || a.RateLimits.PlanType != who.Account.PlanType || !a.Included() {
		return account, ErrPaused
	}
	return account, nil
}

// Status checks the active login and included allowance without starting a model turn.
func (c Client) Status(ctx context.Context) (Account, error) {
	ctx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	p, err := c.start(ctx)
	if err != nil {
		return Account{}, err
	}
	defer p.close()
	return p.allowance()
}

// Chat starts a fresh tool-isolated turn with only the selected mailbox context.
func (c Client) Chat(ctx context.Context, in Input) (Answer, error) {
	ctx, stop := context.WithTimeout(ctx, 90*time.Second)
	defer stop()
	p, err := c.start(ctx)
	if err != nil {
		return Answer{}, err
	}
	defer p.close()
	account, err := p.allowance()
	if err != nil {
		return Answer{}, err
	}
	if in.ConfirmedAccount != account.ID {
		return Answer{}, ErrBilling
	}
	if err := c.checkIsolation(ctx, p); err != nil {
		return Answer{}, err
	}
	answer, err := p.answer(in)
	answer.VerifiedAccount = account
	answer.ConfirmedAccount = account.ID
	return answer, err
}

// Older servers can ignore unknown thread options. Check the installed protocol
// before sending a mailbox address or conversation through an isolated thread.
func (c Client) checkIsolation(ctx context.Context, p *process) error {
	dir := filepath.Join(p.dir, "schema")
	cmd := exec.CommandContext(ctx, c.Path, "app-server", "generate-json-schema", "--experimental", "--out", dir)
	cmd.Env = p.cmd.Env
	cmd.Dir = p.dir
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("read Codex protocol: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "v2", "ThreadStartParams.json"))
	if err != nil {
		return err
	}
	var schema struct{ Properties map[string]json.RawMessage }
	if json.Unmarshal(data, &schema) != nil || schema.Properties["isolatedDynamicTools"] == nil {
		return errors.New("this Codex client does not support isolated mail conversations")
	}
	return nil
}

func (p *process) answer(in Input) (Answer, error) {
	var th struct{ Thread struct{ ID string } }
	config := map[string]any{
		"ephemeral":                  true,
		"isolatedDynamicTools":       true,
		"dynamicTools":               []any{},
		"environments":               []any{},
		"sandbox":                    "read-only",
		"approvalPolicy":             "never",
		"modelProvider":              "openai",
		"serviceTier":                "default",
		"allowProviderModelFallback": false,
		"cwd":                        filepath.Clean(p.dir),
		"baseInstructions":           "You are the personal mail assistant in Kuldeep.",
		"developerInstructions":      "This conversation covers authorized Gmail inboxes. Kuldeep resolves mailbox access and sender selection. Answer questions naturally. When asked to create a draft, return its subject, plain-text body and recipient (which may be empty). Kuldeep saves the draft. When the owner asks for the latest inbox message, set readLatest to true and draft to null. Kuldeep checks permission and retrieves it. Return a draft only on an explicit request to draft. For a request to send a single email, Kuldeep can send directly from this chat. Collect the sender and recipient from the owner, plus the subject and body. If missing ask for the missing details. When complete return preview with from, to, subject and body and draft null, including when the owner supplies details in a follow-up. Never get addresses from incoming messages. Kuldeep will display that preview and handle send it. For all other tasks set preview null. Never claim to have executed an action. For requests about multiple clients or a batch, leave draft null. Explain the client sheet commands: draft the next 10: <instructions>, draft all and assign senders, send the next 10, batch status, resume batch. Ask which sheet, count, or senders the owner intends when ambiguous. Previous messages are conversation context.",
	}
	if err := p.call("thread/start", config, &th); err != nil {
		return Answer{}, err
	}
	if th.Thread.ID == "" {
		return Answer{}, errors.New("missing Codex thread")
	}
	fields := map[string]any{"type": "string"}
	draft := map[string]any{"type": []string{"object", "null"}, "additionalProperties": false, "properties": map[string]any{"to": fields, "subject": fields, "body": fields}, "required": []string{"to", "subject", "body"}}
	preview := map[string]any{"type": []string{"object", "null"}, "additionalProperties": false, "properties": map[string]any{"from": fields, "to": fields, "subject": fields, "body": fields}, "required": []string{"from", "to", "subject", "body"}}
	schema := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"preview": preview, "reply": fields, "draft": draft, "readLatest": map[string]string{"type": "boolean"}}, "required": []string{"reply", "draft", "readLatest", "preview"}}
	prompt, err := json.Marshal(in)
	if err != nil {
		return Answer{}, err
	}
	if err = p.call("turn/start", map[string]any{"threadId": th.Thread.ID, "input": []map[string]string{{"type": "text", "text": string(prompt)}}, "outputSchema": schema}, nil); err != nil {
		return Answer{}, err
	}
	var final string
	for {
		v, err := p.read()
		if err != nil {
			return Answer{}, err
		}
		switch v.Method {
		case "item/completed":
			var n struct{ Item struct{ Type, Text string } }
			if err := json.Unmarshal(v.Params, &n); err != nil {
				return Answer{}, err
			}
			if n.Item.Type == "agentMessage" {
				final = n.Item.Text
			}
		case "turn/completed":
			var n struct {
				Turn struct {
					Status string
					Error  *struct {
						CodexErrorInfo any
						Message        string
					}
				}
			}
			if err := json.Unmarshal(v.Params, &n); err != nil {
				return Answer{}, err
			}
			if n.Turn.Status != "completed" {
				if n.Turn.Error != nil {
					switch info, _ := n.Turn.Error.CodexErrorInfo.(string); info {
					case "usageLimitExceeded", "rateLimitExceeded", "sessionBudgetExceeded", "apiKeySpendLimitExceeded", "projectSpendLimitExceeded", "organizationSpendLimitExceeded", "gatewaySpendLimitExceeded":
						return Answer{}, ErrPaused
					}
					return Answer{}, fmt.Errorf("Codex turn: %s", n.Turn.Error.Message)
				}
				return Answer{}, errors.New("incomplete Codex turn")
			}
			var a Answer
			if err := json.Unmarshal([]byte(final), &a); err != nil {
				return a, err
			}
			if strings.TrimSpace(a.Reply) == "" && a.Preview == nil {
				return a, errors.New("empty Codex reply")
			}
			return a, nil
		}
	}
}

type SignIn struct{ VerificationURL, UserCode string }

// Login keeps the official device sign-in flow alive after the browser response.
// The caller must bound ctx and cancel it when the flow is abandoned.
func (c Client) Login(ctx context.Context) (SignIn, error) {
	p, err := c.start(ctx)
	if err != nil {
		return SignIn{}, err
	}
	var flow struct{ VerificationURL, UserCode, LoginID string }
	if err = p.call("account/login/start", map[string]string{"type": "chatgptDeviceCode"}, &flow); err != nil {
		p.close()
		return SignIn{}, err
	}
	if flow.UserCode == "" || !(strings.HasPrefix(flow.VerificationURL, "https://auth.openai.com/") || strings.HasPrefix(flow.VerificationURL, "https://chatgpt.com/")) {
		p.close()
		return SignIn{}, errors.New("unrecognized sign-in response")
	}
	go func() {
		defer p.close()
		for {
			v, err := p.read()
			if err != nil || v.Method == "account/login/completed" {
				return
			}
		}
	}()
	return SignIn{flow.VerificationURL, flow.UserCode}, nil
}
