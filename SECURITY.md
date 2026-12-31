# Security

## Reporting a vulnerability

Share suspected vulnerabilities privately with the maintainer of your Kuldeep distribution. Include the affected version and the steps needed to reproduce the issue.

## supported versions

Kuldeep is pre-1.0. Security fixes go into the latest release only, so please upgrade before reporting.

## how Kuldeep protects your data

**Stored credentials.** IMAP, SMTP, CardDAV, and CalDAV passwords and OAuth tokens for Gmail and Outlook are encrypted with AES-256-GCM. Each one is bound to the user, account, and service it belongs to, so a value copied into another row won't decrypt there. The key is `data/secret.key`, generated on first start, or `KULDEEP_SECRET_KEY` if you set it.

**Kuldeep logins.** Passwords are hashed with Argon2id and checked against a list of common passwords. Login attempts are throttled. MFA is available with passkeys (WebAuthn) or TOTP, and in managed mode admins can require it. Session cookies are `HttpOnly` and `SameSite`, and state-changing requests are protected against CSRF.

**Reading mail.** Message bodies are rendered in a sandboxed iframe under a strict Content Security Policy: scripts in the message don't run, forms can't submit, and nothing loads from outside Kuldeep. Remote images are blocked by default. When you allow them, Kuldeep downloads them on the server and serves them from its own address, so the sender doesn't see your browser. Contact photos that are web addresses are loaded the same way. Links to attachments and inline images are signed and only work for their own message.

**Outgoing connections.** Kuldeep refuses to connect to private network addresses unless an admin approves them. This stops a malicious account or calendar URL from reaching other services on your network.

**Separation between users.** In managed mode, each user's mail, contacts, and calendar live in their own SQLite database. A Kuldeep login session is never accepted as a mailbox credential, and connecting a mailbox never signs anyone into Kuldeep.

## what Kuldeep doesn't protect against

- **Open mode has no login.** Kuldeep runs in `personal` mode by default, which asks you to sign in. Open mode only applies if you set `KULDEEP_AUTH_MODE=open`, or the older `KULDEEP_AUTH_ENABLED=false` without a `KULDEEP_AUTH_MODE`. It's meant for local use only: anyone who can reach the port can read your mail. Use `personal` or `managed` mode for anything reachable from another machine.
- **Access to the data directory.** By default, `secret.key` sits next to the databases. Anyone who can read `data/` can decrypt your stored credentials. Set `KULDEEP_SECRET_KEY` to keep the key out of that directory, and protect your backups as carefully as the server.
- **A compromised server.** Kuldeep needs to decrypt your credentials to sync mail, so someone with control of the running process or host can get them too.
- **Plain HTTP.** Serve Kuldeep over HTTPS through a reverse proxy. `KULDEEP_ALLOW_INSECURE_LAN=true` sends session cookies unencrypted on your local network. Only use it if you trust that network.

## disclosure

Kuldeep has had no independent security audit.

Deployment advice (reverse proxy, trusted proxies, allowed networks) is in [docs/setup.md](./docs/setup.md#deployment-precautions).
