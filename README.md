<div align="center">
  <img src="assets/logo.png" alt="RDxClaw Logo" width="420">

  <h1>RDxClaw</h1>
  <p><strong>Your Lightweight, Private Personal AI Assistant — Native Telegram, WhatsApp &amp; Mission Control</strong></p>

  <p>
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.26+">
    <img src="https://img.shields.io/badge/RAM-%3C10MB-10b981?style=flat" alt="Less than 10MB RAM">
    <img src="https://img.shields.io/badge/Startup-%3C1s-f59e0b?style=flat" alt="Under 1s Startup">
    <img src="https://img.shields.io/badge/Security-Pairing_%2B_Sandbox-6366f1?style=flat" alt="Pairing and Sandbox Security">
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat" alt="MIT License"></a>
    <a href="https://sterlites.com"><img src="https://img.shields.io/badge/Website-Sterlites.com-0ea5e9?style=flat&logo=google-chrome&logoColor=white" alt="Sterlites Website"></a>
  </p>

  <p>
    <a href="#60-second-quickstart">60-Second Quickstart</a> •
    <a href="#what-is-rdxclaw">What Is RDxClaw?</a> •
    <a href="#telegram-and-whatsapp-setup">Telegram &amp; WhatsApp</a> •
    <a href="#mission-control-dashboard">Mission Control</a> •
    <a href="#default-skill-pack-and-scheduler">Skills &amp; Scheduler</a> •
    <a href="#cli-and-api-reference">CLI &amp; API</a>
  </p>
</div>

---

## 60-Second Quickstart

### 1. Install with One Command
**Linux / macOS:**
```bash
curl -fsSL https://raw.githubusercontent.com/Sterlites/RDxClaw/main/scripts/install.sh | bash
```

**Windows (PowerShell):**
```powershell
irm https://raw.githubusercontent.com/Sterlites/RDxClaw/main/scripts/install.ps1 | iex
```

Both installers automatically detect your OS/CPU, download the static release binary (or build from source if Go is installed), add `rdxclaw` to your `PATH`, and launch the interactive setup wizard.

### 2. Guided Onboarding (`rdxclaw onboard` / `rdxclaw init`)
The interactive wizard walks you through:
1. Choosing an AI provider (**OpenAI**, **Anthropic**, **Google Gemini**, **OpenRouter**, or free offline **Ollama**) and running a **live test ping** to verify your API key.
2. Optionally enabling **Telegram** (zero-dependency long-polling) and/or **WhatsApp** (native QR-code linking).
3. Generating your documented `~/.rdxclaw/config.yaml` and workspace templates (`SOUL.md`, `USER.md`, `HEARTBEAT.md`).

### 3. Start Chatting
```bash
# Open the Mission Control visual dashboard (http://localhost:8080)
rdxclaw server --port 8080

# Or start the Telegram & WhatsApp messaging gateway
rdxclaw gateway

# Or chat directly in your terminal
rdxclaw agent -m "Summarize my workspace files and set a 9am daily reminder"
```

---

## What Is RDxClaw?

Unlike a standard web chatbot that can only *talk*, **RDxClaw** is a private, autonomous personal AI assistant that can safely **do real work** for you:

- **Message it from Telegram or WhatsApp** — send questions, PDFs, CSVs, or photos right from your phone.
- **Stay private by default** — unknown strangers can never talk to your agent; they receive a 6-digit pairing code that only you can approve via `rdxclaw pair <code>` or Mission Control.
- **Proactive reminders & recurring tasks** — ask your agent to remind you later or send daily morning briefings directly to your active chat.
- **Local Corporate Memory (BM25 RAG)** — search and recall your own documents locally without external vector databases.
- **Runs anywhere** — compiles into a single static Go binary using **<10MB RAM** and booting in **under 1 second** (from a $10 Raspberry Pi to cloud servers).

---

## Telegram and WhatsApp Setup

### Telegram (Zero-Dependency Long-Polling)
No public IP, ngrok, or webhooks needed:
1. Open Telegram, message **`@BotFather`**, run `/newbot`, and copy your bot token.
2. Paste the token during `rdxclaw onboard` (or set `channels.telegram.token` in `~/.rdxclaw/config.yaml`).
3. Message your bot on Telegram — if your user ID isn't in `allowed_users`, it replies with a **6-digit pairing code**.
4. Approve yourself once:
   ```bash
   rdxclaw pair 123456
   ```
   Supports text, typing indicators, Markdown replies, document/photo attachments (saved safely in `workspace/inbox/telegram/`), and slash commands (`/start`, `/status`, `/skills`, `/reset`).

### WhatsApp (Native QR-Code Linking via `whatsmeow`)
Link your personal WhatsApp directly with pure-Go SQLite persistence (`~/.rdxclaw/whatsapp.db`):
1. Enable WhatsApp during `rdxclaw onboard`.
2. Start `rdxclaw gateway` (or open **Mission Control** at `http://localhost:8080`) to view the live WhatsApp QR code.
3. On your phone, open **WhatsApp → Linked Devices → Link a Device** and scan the QR code.
4. Approve new contacts via `rdxclaw pair <code>` or one-click **APPROVE** in Mission Control.

---

## Default Skill Pack and Scheduler

RDxClaw ships with a persistent proactive scheduler (`internal/scheduler`) and **5 bundled default skills** in the Skill App standard:

| Bundled Skill | What It Does |
| :--- | :--- |
| **`web_fetch`** | Searches the web (`web_search`) and extracts clean HTML-to-Markdown from articles and docs (`web_fetch`). |
| **`doc_reader`** | Reads and summarizes PDF, CSV, Markdown, and text attachments sent over WhatsApp/Telegram (`workspace/inbox/`). |
| **`reminder_cron`** | Natural-language scheduling for one-off reminders and recurring 5-field cron tasks with proactive chat alerts. |
| **`workspace_files`** | Safe, sandboxed file creation, editing, listing, and zero-allocation `grep_search`. |
| **`system_status`** | Reports `/healthz` checks, `/metrics` memory/goroutines, active Telegram/WhatsApp channels, and Mission Control link. |

<div align="center">

| Full-Stack Engineering | Private Knowledge Memory | Autonomous Research |
| :---: | :---: | :---: |
| <img src="assets/rdxclaw_code.png" width="260" alt="Full-Stack Engineering"> | <img src="assets/rdxclaw_memory.png" width="260" alt="Private Knowledge Memory"> | <img src="assets/rdxclaw_search.png" width="260" alt="Autonomous Research"> |
| <sub>Search • Edit • Verify</sub> | <sub>Local BM25 • Zero Cloud Lock-In</sub> | <sub>Fetch • Filter • Summarize</sub> |

</div>

---

## Mission Control Dashboard

Mission Control is RDxClaw's built-in web interface served directly from the single Go binary with live **Server-Sent Events (SSE)**:

- **Live Channels & Pairing Card:** Monitor Telegram & WhatsApp connection status, view the WhatsApp QR payload when unlinked, and approve or reject pending 6-digit pairing codes with one click.
- **Dashboard & Latency Telemetry:** Real-time uptime, RAM, goroutines, heap objects, and 3-panel latency breakdown (Last / Session / Global).
- **Swarm Mgmt, Skills Lib, Terminal, Memory Docs & Mission Logs:** Manage background sub-agents, test skills, chat with streaming thoughts, edit workspace Markdown files, and resume interrupted sessions.
- **Shortcuts:** `Ctrl + Space` opens the Command Palette (navigation, file search, bulk agent control, and **Matrix / Zion / Neuromancer** themes).

---

## Architecture & Performance

<p align="center">
  <img src="assets/compare.jpg" alt="RDxClaw vs Traditional Frameworks Comparison" width="760">
</p>

<p align="center">
  <img src="assets/arch.jpg" alt="RDxClaw System Architecture" width="760">
</p>

All user state lives cleanly inside `~/.rdxclaw/`:
- `config.yaml` (or `config.json`) — Provider keys, fallbacks, and channel settings.
- `pairing.json` — Approved allowlists and active 6-digit pairing codes.
- `whatsapp.db` — Local SQLite session store for WhatsApp (`whatsmeow`).
- `workspace/` — Sandboxed agent workspace (`SOUL.md`, `USER.md`, `HEARTBEAT.md`, `inbox/`, `memory/`, `knowledge/`, `sessions/`, `skills/`, `scheduler/`).

---

## CLI and API Reference

### Essential CLI Commands
| Command | Purpose |
| :--- | :--- |
| `rdxclaw onboard` / `rdxclaw init` | Run the interactive setup wizard (provider ping, Telegram/WhatsApp, `config.yaml`). |
| `rdxclaw pair <code>` | Approve a pending 6-digit Telegram/WhatsApp pairing code (`rdxclaw pair list` to view pending). |
| `rdxclaw server --port 8080` | Start Mission Control web UI and the REST/SSE API server. |
| `rdxclaw gateway` | Start messaging adapters (Telegram, WhatsApp, Discord, Slack, LINE) and proactive scheduler. |
| `rdxclaw agent -m "Prompt"` | Run a single prompt in the terminal (omit `-m` for interactive mode). |
| `rdxclaw skills list-builtin` | Inspect or install Skill App packages (`list`, `install`, `remove`, `search`, `show`). |
| `rdxclaw swarm list` | Monitor or stop background swarm agents (`kill <id>`). |
| `rdxclaw cron` | Manage scheduled reminders and recurring cron jobs. |
| `rdxclaw status` / `rdxclaw version` | Show system status or binary build metadata. |

### REST API Endpoints
Protected endpoints require `Authorization: Bearer <RDXCLAW_SERVER_API_KEY>` (constant-time verified).

| Method & Path | Auth | Description |
| :--- | :---: | :--- |
| `GET /health`, `/ready`, `/healthz` | Public | Liveness, readiness, and structured component diagnostics. |
| `GET /metrics` | Required | Zero-dependency Prometheus metrics (`memory`, `goroutines`, `http_requests`, `sse_clients`, `swarm_agents`, `sessions`). |
| `GET /v1/channels` | Required | Live Telegram/WhatsApp connection status, WhatsApp QR code, and pending pairing codes. |
| `POST /v1/pairing/{code}/approve` & `/reject` | Required | Approve or reject a 6-digit pairing request from Mission Control. |
| `POST /v1/chat/completions` | Required | OpenAI-compatible chat endpoint (streaming & non-streaming). |
| `GET /v1/events` | Required | Live SSE stream for status, telemetry, and activity events. |
| `GET /v1/agents` & `DELETE /v1/agents/{id}` | Required | List or terminate background swarm sub-agents. |
| `GET /v1/files`, `/v1/files/content`, `POST /v1/files/save` | Required | Sandboxed workspace file explorer and editor. |

---

## Building from Source & Security

```bash
git clone https://github.com/Sterlites/RDxClaw.git
cd RDxClaw
make build
go test -race ./...
```

- **Strict Workspace Sandboxing:** All file tools, attachment downloads, `grep_search`, shell `working_dir`, and API file routes enforce symlink-aware workspace confinement.
- **Hardened Web & Auth:** Constant-time API key checks (`crypto/subtle`), per-IP rate limiting, and full XSS escaping in Mission Control.
- **Multi-API Quota Fallback:** Configure `agents.defaults.fallbacks` in `config.yaml` for automatic mid-task provider rotation on rate limits or quota exhaustion.

---

<div align="center">
  <img src="assets/clawdchat-icon.png" width="48" height="48" alt="RDxClaw Icon">
  <p><strong>RDxClaw — Autonomous AI at the Edge.</strong> · <a href="https://discord.gg/R5Tu7p8SM2">Discord</a> · <a href="https://sterlites.com">Sterlites.com</a></p>
</div>
