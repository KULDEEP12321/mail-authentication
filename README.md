<p align="center">
  <b>English</b> · <a href="./README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <img src="./assets/logo.svg" width="96" alt="Kuldeep logo" />
</p>

<h1 align="center">Kuldeep</h1>

<p align="center">
  A self-hosted home for your mail, contacts, and calendar.<br>
  <a href="./docs/setup.md">Setup guide</a>
</p>


Kuldeep is a self-hosted mail, contacts, and calendar client. It runs as a single Go binary with a SQLite database.

## a quick tour

Kuldeep does mail, contacts and calendar. All your accounts land in one inbox. Contacts fill in as you type an address. Meeting invites show up in the email with buttons to answer them, and the event goes straight into your calendar.

### features

Rules, signatures, identities, a one-time From, scheduled send, translation, labels, threads (or no threads), cards or a table, multiple layouts (side by side, stacked, no reading pane at all), single-click open, drag and drop, right-click menus, a selection mode, search in one folder or one account or everywhere, search commands, Local folders, creating and renaming folders, folder roles, folder icons and colors, mbox import and export, moving mail between accounts, profile export, push notifications, the unread count in the tab title, printing, empty Trash in one click, sender pictures, blocked remote images, passkeys, authenticator apps (TOTP), three themes, a theme builder, a card layout editor, account ordering, English, German, Spanish, Italian, Brazilian Portuguese, Romanian, Japanese (日本語) and Simplified Chinese (简体中文, with more languages to come), date and time formats, an installable Android app, a contacts Trash, creating calendars and address books, `.ics` import and export, calendar subscriptions, RSVP from the email, Meet and Teams links, dragging events around, month and week views, and an About page with update checks for published builds.

### Keyboard navigation

Shortcuts for moving through mail.
Press `?` to toggle keyboard help (`Shift+/` on US keyboards or `Shift+ß` on German keyboards, including macOS).

| Action | Shortcut |
| --- | --- |
| Toggle keyboard help | `?` |
| Next email | `j` / `Down` |
| Previous email | `k` / `Up` |
| Open email | `Enter` / `o` |
| Search | `/` |
| Compose | `c` |
| Reply | `r` |
| Reply all | `a` |
| Forward | `f` |
| Archive | `e` |
| Delete | `Del` / `#` |
| Star | `s` |
| Toggle read | `u` |
| Select all loaded | `Ctrl+A` / `Cmd+A` |
| Clear selection | `Esc` |

Shortcuts are inactive while typing in a text field or while a dialog is open.

### supported accounts

| | Mail | Contacts | Calendar | New mail | Signing in |
| --- | --- | --- | --- | --- | --- |
| **Gmail** | Gmail API | Google People API | Google Calendar API | IDLE, plus scheduled checks | your own OAuth app, for now |
| **Outlook** | Microsoft Graph | Microsoft Graph | Microsoft Graph | webhooks, or IDLE plus scheduled checks | Microsoft app registration |
| **iCloud** | IMAP/SMTP | CardDAV | CalDAV | IDLE, plus scheduled checks | app-specific password |
| **JMAP** (Fastmail, Stalwart…) | Kuldeep's JMAP client | Kuldeep's JMAP client | Kuldeep's JMAP client, or CalDAV | JMAP push (EventSource), plus scheduled checks | password or API token |
| **IMAP/SMTP** | [go-imap](https://github.com/emersion/go-imap) and [go-smtp](https://github.com/emersion/go-smtp) | CardDAV, if you have a server | CalDAV, if you have a server | IDLE, plus scheduled checks | password |

Outlook webhooks are off until you set `KULDEEP_OUTLOOK_WEBHOOKS=true`, and they need an install reachable over HTTPS ([details](./docs/setup.md#outlook-change-notifications)). Without them, Outlook watches the folders you choose with IDLE, the way IMAP accounts do. IMAP servers that don't mark their Sent or Trash folders let you pick them yourself.

For [shared mailboxes](./docs/shared-mailboxes.md), open **Settings → Accounts → ⋮ → Shared mailboxes**. IMAP and JMAP can find them during sync. With a Microsoft 365 work or school account, allow shared mail and add each address you use. Kuldeep checks these mailboxes periodically and can show them in Unified Inbox.

> [!NOTE]
> Without a mailbox, you can still add a CalDAV or CardDAV server as an account of its own, for calendars or contacts only. You can also subscribe to a calendar by its `.ics` link. It's read-only, and Kuldeep refreshes it as often as you choose, from every 15 minutes to once a day.

### make it yours

Kuldeep has three looks. Classic and Minimal use modern controls. Express has a retro appearance. If none of them fit, the theme builder makes a new one to fit your taste, choosing primary and secondary colors, elements radius, and more. Folders can get their own icons and colors, and the mail cards can be rearranged. Kuldeep is in English, German, Spanish, Italian, Brazilian Portuguese, Romanian, Japanese (日本語) and Simplified Chinese, and more languages are on the way.

On Android you can install it as an app.

### your data

Mailboxes export as mbox. You can also move a whole setup to another Kuldeep with a profile export. Passwords and tokens are encrypted on disk. Remote images stay blocked until you allow them. For sign-in there are passkeys and authenticator app codes (TOTP). Encrypted mail opens in [Mailvelope](./docs/mailvelope.md) if you use it.

### for more than one person

There are three auth modes:

- **open**: no login at all, for a machine only you use
- **personal** (the default): one protected profile with all your accounts
- **managed**: several users, each with their own database and an admin panel. This mode is very much WiP. It does work but the usefulness of the admin panel is still green


## getting it running


**Docker.** Set `KULDEEP_BASE_URL` in the example [`compose.yaml`](./compose.yaml), then build and start from this checkout:

```sh
docker compose up --build -d
docker compose logs kuldeep   # shows the first-run setup token
```

**Kubernetes.** There's a [Helm chart](./charts/kuldeep/README.md) for a single-replica install.

**From source.** You need Go 1.27.5+, `templ`, `tailwindcss`, and `task`:

```sh
task dev      # dev server with hot reload, at http://local.localhost:8090
task release  # self-contained binary at ./dist/kuldeep
```

Everything else, like reverse proxies and OAuth clients, is in [docs/setup.md](./docs/setup.md) and [`.env.example`](./.env.example).

Start with a fresh data directory and configure this checkout using the `KULDEEP_*` settings in `.env.example`. Back up your Kuldeep data before subsequent upgrades.

## the stack

- [templ](https://templ.guide/) for Go-based views, with [shadcn-templ](https://github.com/axadrn/shadcn-templ) components and [Lucide](https://lucide.dev/) icons
- [HTMX](https://htmx.org/) for server-driven interactions
- [Tailwind CSS](https://tailwindcss.com/) for styling
- [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) for storage
- [emersion](https://github.com/emersion)'s Go libraries, [go-imap](https://github.com/emersion/go-imap), [go-smtp](https://github.com/emersion/go-smtp), [go-message](https://github.com/emersion/go-message), [go-sasl](https://github.com/emersion/go-sasl), [go-vcard](https://github.com/emersion/go-vcard), and [go-ical](https://github.com/emersion/go-ical), which carry much of the mail, contact, and calendar work
- [golang.org/x/oauth2](https://pkg.go.dev/golang.org/x/oauth2) for OAuth, [go-webauthn](https://github.com/go-webauthn/webauthn) for passkeys, and [webpush-go](https://github.com/SherClockHolmes/webpush-go) for push notifications

Kuldeep is [MIT licensed](./LICENSE).
