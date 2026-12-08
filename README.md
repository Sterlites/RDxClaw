<div align="center">
  <img src="assets/logo.png" alt="RDxClaw Logo" width="420">

  <h1>RDxClaw</h1>
  <p><strong>Your Lightweight, Private Personal AI Assistant — Native Telegram, WhatsApp &amp; Mission Control</strong></p>

  <p>
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.26+">
    <img src="https://img.shields.io/badge/RAM-%3C10MB-10b981?style=flat" alt="Less than 10MB RAM">
    <img src="https://img.shields.io/badge/Startup-%3C1s-f59e0b?style=flat" alt="Under 1s Startup">
    <img src="https://img.shields.io/badge/Security-Pairing_%2B_Sandbox-6366f1?style=flat" alt="Pairing and Sandbox Security">
    <a href="https://github.com/Sterlites/RDxClaw/stargazers"><img src="https://img.shields.io/github/stars/Sterlites/RDxClaw?style=flat&logo=github&color=f59e0b" alt="GitHub Stars"></a>
    <a href="https://discord.gg/R5Tu7p8SM2"><img src="https://img.shields.io/badge/Discord-Join_Community-5865F2?style=flat&logo=discord&logoColor=white" alt="Discord Community"></a>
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

### See RDxClaw in Action

<div align="center">

| Local BM25 & Episodic Memory | Autonomous Web & File Research | Proactive Cron & Reminders |
| :---: | :---: | :---: |
| <img src="assets/rdxclaw_memory.gif" width="260" alt="RDxClaw Episodic Memory Demo"> | <img src="assets/rdxclaw_search.gif" width="260" alt="RDxClaw Autonomous Search Demo"> | <img src="assets/rdxclaw_scedule.gif" width="260" alt="RDxClaw Proactive Scheduler Demo"> |
| <sub>0.138 ms recall across 10,000 episodes</sub> | <sub>Concurrent read-only goroutine pool</sub> | <sub>Pushes alerts to Telegram &amp; WhatsApp</sub> |

</div>

### Why Developers Star RDxClaw

| Capability | RDxClaw (Pure Go, `CGO_ENABLED=0`) | Typical Python / Node Agent Frameworks |
| :--- | :--- | :--- |
| **Memory Footprint (100 Missions)** | **1.94 MB Heap** (+126 KB delta, 0 leaks) | 500 MB – 2+ GB RAM |
| **Cold Boot Time** | **< 1 second** (~5 ms CLI) | 15 – 30+ seconds |
| **10,000-Episode Recall Latency** | **0.138 ms** (`1,308 B/op`, `9 allocs`) | 50 – 300+ ms (external vector DB) |
| **Policy Verifier Overhead** | **102 ns** read-only / **231 ns** mutating (`0 allocs`) | Heavy middleware / extra LLM calls |
| **Native Channels & Pairing** | **WhatsApp QR + Telegram** + 6-digit pairing lock | External plugins / webhook tunnels |
| **Governance & FinOps UI** | **Built-in Mission Control** (HITL, ROI, DLQ, SSE) | Paid SaaS add-on or separate frontend |
| **Deployment** | **Single static binary** (`amd64` / `arm64` / `riscv64`) | Docker + Python venv + Redis/Postgres |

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
| `GET /v1/providers/routing` | Required | Live multi-provider routing pool health, cooldowns, circuit breaker states, and failover history (keys masked). |
| `POST /v1/hooks/{trigger_id}` | HMAC / Bearer | Opt-in inbound webhook trigger executing in an isolated session (`202 Accepted`). |
| `GET /v1/hooks` | Required | Secret-free list of configured inbound triggers and recent run telemetry. |
| `GET /v1/mcp` | Required | Secret-free status of configured MCP servers, connection health, and discovered tools. |
| `GET /v1/agents` & `DELETE /v1/agents/{id}` | Required | List or terminate background swarm sub-agents. |
| `GET /v1/files`, `/v1/files/content`, `POST /v1/files/save` | Required | Sandboxed workspace file explorer and editor. |

---

## Episodic Reasoning Memory & Skill Fitness

RDxClaw includes a zero-CGO **Episodic Reasoning Memory** (`pkg/memory`) that learns from every completed, repaired, or failed turn without bloating RAM or invalidating LLM prompt caches:

- **Bounded Append-Only Ledger (`workspace/memory/episodes.jsonl`):** Stores structured episodes (`TaskIntent`, `ToolSkillChain`, `Outcome`, `RootCause`, `VerifiedLesson`, `LatencyMs`, `TokensUsed`, `Pinned`) alongside a fixed-capacity in-memory ring index (default `2048` entries, `<1.5 MB` heap ceiling).
- **Sub-Millisecond Hybrid Recall (`0.138 ms` across 10,000 episodes):** Combines dense pooled BM25 token scoring, 14-day recency decay, `Pinned` corporate rule boost, and `failed`/`repaired` warning priority.
- **Strict Tier-3 KV-Cache Lock:** Recalled lessons are injected **exclusively inside Tier 3 (Volatile Memory & Time)** under a configurable token ceiling (`reasoning_memory.max_tokens_tier3`, default `1000`–`1200`), keeping Tier 1 and Tier 2 100% byte-for-byte identical for maximum KV-cache reuse.
- **Procedural Skill Fitness (`workspace/memory/skill_fitness.json`):** Automatically tracks per-skill `invocations`, `successes`, `failures`, `avg_latency_ms`, and `fitness_score`, surfaced live in `GET /v1/skills` and Mission Control.
- **Zero-Loss Async Distillation:** Episode extraction runs asynchronously off the streaming critical path and flushes cleanly inside `AgentLoop.FlushAllState()` during `SIGUSR2` upgrades.

---

## Deterministic Business Value & Governance Engine

Built directly into the agent loop (`pkg/business` + `pkg/tools/enterprise_webhook.go`), the Business Engine brings enterprise reliability and FinOps governance with **zero overhead on read-only tools (`102 ns/op`, 0 allocs)**:

- **Pre-Execution Schema Validation & 1-Pass Auto-Repair (`231 ns/op`, 0 allocs):** Validates required parameters and JSON types before mutating/external tool calls; on mismatch, returns a deterministic error result (preserving Turn-Atomic tool-call/result pairing) so the agent self-repairs in 1 turn instead of failing external APIs.
- **Atomic Budget Guardrails:** Lock-free `sync/atomic` counters enforce `max_cost_usd_per_mission`, `max_tokens_per_mission`, and `max_subagent_budget_usd`.
- **Human-in-the-Loop (HITL) Approval Gate:** Configurable risk modes (`off`, `external_writes`, `strict`) suspend high-risk actions, persist pending approvals in `workspace/business/approvals.json` (surviving crashes/restarts), broadcast `APPROVAL_REQUIRED` over `/v1/events` SSE, and resume or abort upon operator decision.
- **Autonomous ROI & SLA Telemetry (`workspace/business/roi.jsonl`):** Tracks per-mission cost (USD), estimated prompt cache hit %, SLA compliance, auto-repairs, provider failovers, and estimated minutes/dollars saved.
- **Idempotent Enterprise Webhook Connector (`enterprise_webhook`):** Automatically computes deterministic SHA-256 `Idempotency-Key` headers, supports safe `dry_run` simulation, bounded exponential backoff, and Dead-Letter Queue (`workspace/business/dlq.jsonl`) capture with 1-click replay.

For full end-to-end execution diagrams and measured Before vs. After footprint tables (`amd64` / `arm64` / `riscv64`), see **[`docs/FOOTPRINT_FLOW.md`](docs/FOOTPRINT_FLOW.md)**.

---

## Mission Control Interactive Panels & API Reference

Every reasoning and business governance feature is live-controllable inside Mission Control:

- **// REASONING_MEM Tab:** Toggle Episodic Recall on/off, adjust the Tier-3 Token Budget slider, search/filter episodes by outcome, **Pin/Unpin**, **Edit**, **Delete**, **Prune Failed**, or click **+ ADD_CORPORATE_RULE**.
- **// BUSINESS_ROI Tab:** Monitor executive ROI & SLA cards, review the live **HITL Approval Queue** (with SSE alert banner + **APPROVE**, **EDIT & APPROVE**, **REJECT**), adjust **Governance & Budget Guardrails** live via `PUT /v1/business/config`, and run **Dry-Run / Live Webhook Tests** or **Replay / Purge** failed calls in the Dead-Letter Queue.
- **Enhanced Existing Views:** Skills Library displays live **Fitness Score %**, run count, and avg latency; Latency Telemetry shows **Episodic Recall (ms)**, **Verifier Gate (ms)**, and **`TIER-1/2_CACHE LOCK: INTACT`**; `Ctrl+Space` Command Palette adds quick actions for toggling memory, reviewing approvals, replaying DLQ webhooks, and pruning failed episodes.

### Copy-Pasteable API Examples
```bash
export API_KEY="your_RDXCLAW_SERVER_API_KEY"

# 1. Search & list episodic reasoning memory
curl -s -H "Authorization: Bearer $API_KEY"   "http://localhost:8080/v1/memory/episodes?outcome=repaired&limit=20"

# 2. Inject a pinned corporate rule
curl -s -X POST -H "Authorization: Bearer $API_KEY" -H "Content-Type: application/json"   -d '{"task_intent":"Billing Policy","verified_lesson":"Always run dry_run before live ERP webhooks","pinned":true}'   http://localhost:8080/v1/memory/episodes

# 3. Fetch live ROI, SLA & FinOps summary
curl -s -H "Authorization: Bearer $API_KEY" http://localhost:8080/v1/business/roi

# 4. Update live governance guardrails (HITL mode, budget cap, Tier-3 token cap)
curl -s -X PUT -H "Authorization: Bearer $API_KEY" -H "Content-Type: application/json"   -d '{"reasoning_memory_enabled":true,"reasoning_max_tokens":1200,"schema_verifier_enabled":true,"auto_repair_enabled":true,"hitl_mode":"external_writes","max_cost_usd_per_mission":2.5,"max_tokens_per_mission":200000,"sla_target_ms":15000,"human_baseline_minutes":12}'   http://localhost:8080/v1/business/config

# 5. Inspect & resolve a pending HITL approval
curl -s -H "Authorization: Bearer $API_KEY" "http://localhost:8080/v1/business/approvals?status=pending"
curl -s -X POST -H "Authorization: Bearer $API_KEY" -H "Content-Type: application/json"   -d '{"decision":"approve","note":"Verified payload"}'   http://localhost:8080/v1/business/approvals/<APPROVAL_ID>/resolve

# 6. Replay a failed webhook from the Dead-Letter Queue (DLQ)
curl -s -X POST -H "Authorization: Bearer $API_KEY"   http://localhost:8080/v1/business/dlq/<DLQ_ID>/replay
```

---

## Multi-Provider Routing & Automatic Failover

RDxClaw includes a zero-bloat **Multi-Provider Failover Router** (`pkg/providers/router.go`) designed for mixed free-tier and hosted LLM pools (NVIDIA, Groq, OpenRouter, Gemini, OpenAI, Anthropic, Ollama). When a provider or API key hits a rate limit, quota wall, outage, or revoked key mid-task, RDxClaw rotates to the next healthy endpoint **inside active tool-calling loops** without dropping conversation state or tool results.

- **Multi-Provider & Multi-Key Pools:** Configure multiple keys per provider (`providers.<name>.api_keys` or `RDXCLAW_PROVIDERS_<NAME>_API_KEYS`), ordered `agents.defaults.fallbacks` (with `priority`, `weight`, and `context_window`), or the compact `RDXCLAW_FALLBACKS` environment variable (`provider:model:key[:base];...` or JSON array). Single-provider setups remain 100% backward-compatible with zero wrapper overhead.
- **Intelligent Error Classification:** Rotates automatically on `429` rate limits, quota/credit exhaustion, `5xx`/timeout/network errors, `401/403` auth errors, and `404` model/endpoint mismatches. Fails fast on caller cancellation (`context.Canceled`) and `400` malformed requests; on `context_length_exceeded`, rotates **only** when another healthy fallback declares a strictly larger `context_window`.
- **Cooldowns, Circuit Breaking & Recovery Probes:** Honors upstream `Retry-After` headers (seconds or HTTP-date), applies capped exponential backoff (`cooldown_base_sec` → `cooldown_max_sec`), opens a circuit breaker on repeated consecutive failures or auth errors (`auth_cooldown_sec`), and automatically promotes endpoints to `half_open` recovery probes once cooldown windows expire.
- **Mission Control & API Observability:** Inspect pool health, cooldown timers, masked key fingerprints, and recent failover events via `GET /v1/providers/routing` or `GET /v1/status`, and stream live `PROVIDER_FAILOVER` events over `GET /v1/events` SSE (raw API keys are never exposed).
- **Zero-Touch CI/CD VPS Deployment:** For automated VPS deployments (`.github/workflows/deploy-vps.yml`), set `RDXCLAW_FALLBACKS` as an optional GitHub Actions Secret (compact `provider:model:key[:https://base];...` or JSON array). When configured, CI safely quotes and appends it to `~/.rdxclaw/env` for `systemd` `EnvironmentFile`; when unset, single-provider deployments run unchanged.

```bash
# Inspect live provider health, active endpoint, cooldowns & failover history
curl -s -H "Authorization: Bearer $API_KEY" http://localhost:8080/v1/providers/routing
```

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

## Build & Share a Skill in 60 Seconds

RDxClaw skills are simple Markdown files — no SDK boilerplate required. Drop a `SKILL.md` into `workspace/skills/my_skill/` and RDxClaw hot-reloads it live:

```markdown
---
name: daily_github_digest
description: Summarize new PRs, issues, and star growth every morning at 9am.
---
# Daily GitHub Digest
1. Fetch repository activity via `web_fetch`.
2. Summarize open PRs, new issues, and key takeaways in 5 bullet points.
3. Deliver the briefing to the user's active Telegram or WhatsApp chat.
```

Want to share your skill with the community? Check out **[`CONTRIBUTING.md`](CONTRIBUTING.md)** or submit it via our **Skill App Submission** issue template!

---

## Enterprise Roadmap & Upcoming Milestones

RDxClaw is evolving along a modular, strictly opt-in 3-phase Enterprise Roadmap while preserving **<10 MB idle RAM**, **pure Go (`CGO_ENABLED=0`)**, and single-binary simplicity:

- **Phase 1 — Connectivity & Event-Driven Work:** Opt-in **Inbound Event Triggers (`POST /v1/hooks/{trigger_id}`)** *(implemented)*, **Native Pure-Go MCP Client (`pkg/mcp`, `GET /v1/mcp`)** *(implemented)*, and Deterministic SOP Playbooks.
- **Phase 2 — Enterprise Trust & Governance:** Multi-User RBAC & Scoped Tokens, Outbound PII/Secret Redaction (DLP), and Tamper-Evident Audit Trails.
- **Phase 3 — Autonomous Digital Workforce:** Pure-Go Wasm Sandboxed Execution (`wazero`), Role-Based Swarm Digital Employees, and Live Knowledge Connectors.

See **[`docs/ROADMAP.md`](docs/ROADMAP.md)** for full milestone details and design invariants.

---

## Community, Security & Star History

- **Contributing:** Read [`CONTRIBUTING.md`](CONTRIBUTING.md) — PRs for new Skill Apps, adapters, and benchmarks are always welcome.
- **Security:** Read [`SECURITY.md`](SECURITY.md) for our sandboxing model and private vulnerability reporting.
- **Performance Proof:** Read [`docs/FOOTPRINT_FLOW.md`](docs/FOOTPRINT_FLOW.md) for full architecture diagrams and `go test -benchmem` numbers.

If RDxClaw saves you RAM, money, or engineering time, please **⭐ Star this repository** and **follow [@Sterlites](https://github.com/Sterlites)** to support upcoming Edge Voice, Vision, and Mesh Swarm releases!

[![Star History Chart](https://api.star-history.com/svg?repos=Sterlites/RDxClaw&type=Date)](https://star-history.com/#Sterlites/RDxClaw&Date)

---

<div align="center">
  <img src="assets/clawdchat-icon.png" width="48" height="48" alt="RDxClaw Icon">
  <p><strong>RDxClaw — Autonomous AI at the Edge.</strong> · <a href="https://discord.gg/R5Tu7p8SM2">Discord</a> · <a href="https://sterlites.com">Sterlites.com</a></p>
</div>
