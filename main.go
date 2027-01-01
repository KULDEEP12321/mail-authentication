package main

import (
	"context"
	"fmt"
	"io"
	"kuldeep/internal/adminclient"
	"kuldeep/internal/auditoperator"
	"kuldeep/internal/auth"
	"kuldeep/internal/authoperator"
	"kuldeep/internal/handler"
	"kuldeep/internal/server"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serverExit := 0
	exitCode := runApplication(ctx, os.Args[1:], os.Stdout, os.Stderr, func() {
		if err := handler.CheckBrowserAssets(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			serverExit = 1
			return
		}
		if auth.LoadConfig("").AuthenticationMode() == auth.ModeManaged {
			if err := server.RunManaged(ctx, os.Stdout, os.Stderr); err != nil {
				fmt.Fprintf(os.Stderr, "Kuldeep startup or shutdown failed: %v\n", err)
				serverExit = 1
			}
		} else if err := server.RunShared(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "Kuldeep startup or shutdown failed: %v\n", err)
			serverExit = 1
		}
	})
	if exitCode == 0 {
		exitCode = serverExit
	}
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

const usage = `Usage:
  kuldeep                 start the server
  kuldeep help            show this help
  kuldeep healthcheck     probe the local /healthz endpoint (container HEALTHCHECK)

Authentication:
  kuldeep auth status
  kuldeep auth users list
  kuldeep auth setup-token rotate
  kuldeep auth invite create --name <name> --username <username> [--expires-in <duration>]
  kuldeep auth recover (--user-id <id> | --username <name>) --confirm <same value>
  kuldeep auth sessions revoke (--user-id <id> | --username <name>) --confirm <same value>

Administration, through the admin API (kuldeep admin users --help for its settings):
  kuldeep admin users list|show|disable|enable|invite
  kuldeep admin groups list
  kuldeep admin groups members add|remove <group ID> <ID or username>...

Administration, on this server's database:
  kuldeep admin audit verify
  kuldeep admin audit export [--format csv|jsonl] [--since <time>] [--until <time>] [--action <action>]

Storage:
  kuldeep storage inspect [--db PATH]
  kuldeep storage migrate [--db PATH] --to PATH [--working-dir PATH] [--retry]
  kuldeep storage compress [--dir PATH] [--dry-run]
`

func runApplication(ctx context.Context, args []string, stdout, stderr io.Writer, serve func()) int {
	if len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		_, _ = io.WriteString(stdout, usage)
		return 0
	}
	if handled, exitCode := runAuthCommand(ctx, args, stdout, stderr); handled {
		return exitCode
	}
	if len(args) > 0 && args[0] == "admin" && adminclient.IsCommand(args[1:]) {
		return adminclient.Run(ctx, args[1:], os.Getenv, nil, os.Stdin, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "admin" {
		databasePath := server.ConfiguredDatabasePath()
		return auditoperator.Run(ctx, args[1:], databasePath, func() ([]byte, error) {
			return server.LoadExistingSecretKey(databasePath)
		}, stdout, stderr)
	}
	if handled, exitCode := server.RunStorageCommand(ctx, args, stdout, stderr); handled {
		return exitCode
	}
	if len(args) == 1 && args[0] == "healthcheck" {
		if err := server.ProbeHealth(os.Getenv("KULDEEP_ADDR")); err != nil {
			_, _ = fmt.Fprintf(stderr, "kuldeep: unhealthy: %v\n", err)
			return 1
		}
		return 0
	}
	if len(args) != 0 {
		_, _ = fmt.Fprintf(stderr, "kuldeep: unknown command %q\n\n", strings.Join(args, " "))
		_, _ = io.WriteString(stderr, usage)
		return 2
	}
	serve()
	return 0
}

func runAuthCommand(ctx context.Context, args []string, stdout, stderr io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != "auth" {
		return false, 0
	}
	return true, authoperator.Run(ctx, args[1:], server.ConfiguredDatabasePath(), stdout, stderr)
}
