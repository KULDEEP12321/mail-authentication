<p align="center">
  <a href="./README.md">English</a> · <b>简体中文</b>
</p>

<p align="center">
  <img src="./assets/logo.svg" width="96" alt="Kuldeep 标志" />
</p>

<h1 align="center">Kuldeep</h1>

<p align="center">
  为你的邮件、联系人和日历打造的自托管之家。<br>
  <a href="./docs/setup.zh-CN.md">设置指南</a>
</p>


Kuldeep 是一个自托管的邮件、联系人和日历客户端，以单个 Go 二进制文件运行，并使用 SQLite 数据库。

## 快速一览

Kuldeep 包含邮件、联系人和日历。你的所有账户都汇集到同一个收件箱。输入地址时会自动补全联系人。会议邀请会直接显示在邮件中，并带有回复按钮，日程会直接进入你的日历。

### 功能

规则、签名、身份、一次性发件人、定时发送、翻译、标签、会话视图（也可以不分会话）、卡片或表格、多种布局（并排、堆叠，或者完全不要阅读窗格）、单击打开、拖放、右键菜单、选择模式、在单个文件夹或单个账户或全部范围内搜索、搜索命令、本地文件夹、创建和重命名文件夹、文件夹角色、文件夹图标和颜色、mbox 导入和导出、在账户之间移动邮件、配置文件导出、推送通知、标签页标题中的未读数、打印、一键清空回收站、发件人头像、默认屏蔽远程图片、通行密钥、身份验证器应用（TOTP）、三种主题、主题生成器、卡片布局编辑器、账户排序、英语、德语、西班牙语、意大利语、巴西葡萄牙语、罗马尼亚语、日语和简体中文（更多语言即将推出）、日期和时间格式、可安装的 Android 应用、联系人回收站、创建日历和通讯录、`.ics` 导入和导出、日历订阅、直接在邮件中回复会议邀请、Meet 和 Teams 链接、拖动日程、月视图和周视图、发布版本的“关于”页面提供更新检查。

### 键盘导航

用于在邮件之间移动的快捷键。
按 `?` 可切换键盘帮助（美式键盘布局为 `Shift+/`，德式键盘布局为 `Shift+ß`；macOS 同样适用）。

| 操作 | 快捷键 |
| --- | --- |
| 切换键盘帮助 | `?` |
| 下一封邮件 | `j` / `Down` |
| 上一封邮件 | `k` / `Up` |
| 打开邮件 | `Enter` / `o` |
| 搜索 | `/` |
| 写邮件 | `c` |
| 回复 | `r` |
| 全部回复 | `a` |
| 转发 | `f` |
| 归档 | `e` |
| 删除 | `Del` / `#` |
| 加星标 | `s` |
| 切换已读状态 | `u` |
| 全选已加载的邮件 | `Ctrl+A` / `Cmd+A` |
| 清除选择 | `Esc` |

在文本框中输入内容或有对话框打开时，这些快捷键不会生效。

### 支持的账户

| | 邮件 | 联系人 | 日历 | 新邮件 | 登录方式 |
| --- | --- | --- | --- | --- | --- |
| **Gmail** | Gmail API | Google People API | Google Calendar API | IDLE，外加定时检查 | 暂时需要你自己的 OAuth 应用 |
| **Outlook** | Microsoft Graph | Microsoft Graph | Microsoft Graph | Webhook，或 IDLE 外加定时检查 | Microsoft 应用注册 |
| **iCloud** | IMAP/SMTP | CardDAV | CalDAV | IDLE，外加定时检查 | App 专用密码 |
| **JMAP**（Fastmail、Stalwart…） | Kuldeep 的 JMAP 客户端 | Kuldeep 的 JMAP 客户端 | Kuldeep 的 JMAP 客户端，或 CalDAV | JMAP 推送（EventSource），外加定时检查 | 密码或 API 令牌 |
| **IMAP/SMTP** | [go-imap](https://github.com/emersion/go-imap) 和 [go-smtp](https://github.com/emersion/go-smtp) | CardDAV（如果你有服务器） | CalDAV（如果你有服务器） | IDLE，外加定时检查 | 密码 |

Outlook Webhook 默认关闭，需要设置 `KULDEEP_OUTLOOK_WEBHOOKS=true`，并且需要一个可以通过 HTTPS 访问的部署（[详情](./docs/setup.zh-CN.md#outlook-变更通知)）。没有 Webhook 时，Outlook 会像 IMAP 账户一样通过 IDLE 监视你选择的文件夹。如果 IMAP 服务器没有标记“已发送”或“回收站”文件夹，你可以自己选择。

> [!NOTE]
> 即使没有邮箱，你也可以把 CalDAV 或 CardDAV 服务器单独添加为一个账户，只用于日历或联系人。你还可以通过 `.ics` 链接订阅日历。订阅的日历是只读的，Kuldeep 会按你选择的频率刷新它，从每 15 分钟一次到每天一次不等。

### 按你的喜好定制

Kuldeep 有三种外观。经典（Classic）和极简（Minimal）是中规中矩的两种。Express 是复古风。如果都不合心意，主题生成器可以按你的品味做一个新的，你可以选择主色和次色、元素圆角等等。文件夹可以有自己的图标和颜色，邮件卡片也可以重新排列。Kuldeep 支持英语、德语、西班牙语、意大利语、巴西葡萄牙语、罗马尼亚语、日语和简体中文，更多语言正在路上。

在 Android 上，你可以把它安装为应用。

### 你的数据

邮箱可以导出为 mbox。你还可以通过配置文件导出，把整套设置迁移到另一个 Kuldeep。密码和令牌在磁盘上加密存储。远程图片在你允许之前会一直被屏蔽。登录方面支持通行密钥，以及身份验证器应用（TOTP）验证码。如果你使用 [Mailvelope](./docs/mailvelope.md)，加密邮件会在其中打开。

### 多人使用

有三种身份验证模式：

- **open**：完全不需要登录，适合只有你自己使用的机器
- **personal**（默认）：一个受保护的个人资料，包含你的所有账户
- **managed**：多个用户，每个用户都有自己的数据库，并提供管理面板。这个模式仍处于非常早期的开发阶段。它可以用，但管理面板的实用性还很初步

## 运行起来


**Docker。** 在示例 [`compose.yaml`](./compose.yaml) 中设置 `KULDEEP_BASE_URL`，然后从源码构建并启动：

```sh
docker compose up --build -d
docker compose logs kuldeep   # 显示首次运行的设置令牌
```

**Kubernetes。** 有一个用于单副本部署的 [Helm chart](./charts/kuldeep/README.md)（英文）。

**从源码构建。** 你需要 Go 1.27.5+、`templ`、`tailwindcss` 和 `task`：

```sh
task dev      # 带热重载的开发服务器，地址为 http://local.localhost:8090
task release  # 自包含的二进制文件，输出到 ./dist/kuldeep
```

其他内容，比如反向代理和 OAuth 客户端，请参阅 [docs/setup.zh-CN.md](./docs/setup.zh-CN.md) 和 [`.env.example`](./.env.example)。

请使用新的数据目录，并按照 `.env.example` 中的 `KULDEEP_*` 设置配置 Kuldeep。升级前请备份 Kuldeep 数据。

## 技术栈

- [templ](https://templ.guide/)：基于 Go 的视图，搭配 [shadcn-templ](https://github.com/axadrn/shadcn-templ) 组件和 [Lucide](https://lucide.dev/) 图标
- [HTMX](https://htmx.org/)：服务端驱动的交互
- [Tailwind CSS](https://tailwindcss.com/)：样式
- [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite)：存储
- [emersion](https://github.com/emersion) 的 Go 库：[go-imap](https://github.com/emersion/go-imap)、[go-smtp](https://github.com/emersion/go-smtp)、[go-message](https://github.com/emersion/go-message)、[go-sasl](https://github.com/emersion/go-sasl)、[go-vcard](https://github.com/emersion/go-vcard) 和 [go-ical](https://github.com/emersion/go-ical)，承担了邮件、联系人和日历的大部分工作
- [golang.org/x/oauth2](https://pkg.go.dev/golang.org/x/oauth2) 用于 OAuth，[go-webauthn](https://github.com/go-webauthn/webauthn) 用于通行密钥，[webpush-go](https://github.com/SherClockHolmes/webpush-go) 用于推送通知

Kuldeep 采用 [MIT 许可证](./LICENSE)。
