<div align="center">
  <img src="assets/logo.png" alt="RDxClaw Logo" width="420">

  <h1>RDxClaw</h1>
  <p><strong>Your Lightweight, Private AI Worker — From a $10 Raspberry Pi to Cloud Servers</strong></p>

  <p>
    <img src="https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.25+">
    <img src="https://img.shields.io/badge/RAM-%3C10MB-10b981?style=flat" alt="Less than 10MB RAM">
    <img src="https://img.shields.io/badge/Startup-%3C1s-f59e0b?style=flat" alt="Under 1s Startup">
    <img src="https://img.shields.io/badge/Security-Workspace_Sandbox-6366f1?style=flat" alt="Workspace Sandbox">
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat" alt="MIT License"></a>
    <a href="https://sterlites.com"><img src="https://img.shields.io/badge/Website-Sterlites.com-0ea5e9?style=flat&logo=google-chrome&logoColor=white" alt="Sterlites Website"></a>
  </p>

  <p>
    <a href="#what-is-rdxclaw">What Is RDxClaw?</a> •
    <a href="#5-minute-quick-start">Quick Start</a> •
    <a href="#mission-control-dashboard">Mission Control</a> •
    <a href="#core-capabilities">Capabilities</a> •
    <a href="#cli-and-api-reference">CLI &amp; API</a> •
    <a href="#troubleshooting-faq">FAQ</a>
  </p>
</div>

---

## What Is RDxClaw?

If you have ever used ChatGPT or Claude, you know a chatbot can **answer questions** — but it cannot actually **do the work** on your computer or server.

**RDxClaw** is an **autonomous AI agent framework** written in Go. Instead of just chatting, RDxClaw gives an AI model safe, controlled hands to complete real tasks for you:

- **Read, search, and edit files** inside a strictly sandboxed workspace folder.
- **Remember your private documents** using a built-in local search engine (no external vector database or cloud upload needed).
- **Delegate complex work to a team of background sub-agents** (a "Swarm") with built-in timeouts and cancellation controls.
- **Connect to your favorite apps** — chat with your agent from the terminal, the built-in **Mission Control** web dashboard, Telegram, Discord, Slack, WhatsApp, LINE, or any app via an OpenAI-compatible REST API.

Because RDxClaw compiles into a **single Go binary** using **<10MB of RAM** and starting in **under 1 second**, it runs comfortably on a $10 single-board computer, an everyday laptop, or a production cloud server.

### Who Is RDxClaw For?
- **Newcomers & Solo Builders:** Launch a private AI assistant with a visual web dashboard in under 5 minutes — no Python virtual environments or heavy Docker stacks required.
- **Developers & DevOps Teams:** Automate codebase searches, multi-file edits, scheduled cron tasks, and CI/CD webhooks with Prometheus `/metrics` and `/healthz` probes out of the box.
- **Businesses & Edge Operators:** Deploy private, multi-provider AI workers with automatic quota failover and local document retrieval (BM25 RAG) so sensitive files never leave your machine.

---

## 5-Minute Quick Start

### Prerequisites
1. **Go 1.25+** — [Download Go](https://go.dev/dl/) (verify with `go version`).
2. **An AI Provider API Key** — from [OpenAI](https://platform.openai.com/api-keys), [Anthropic](https://console.anthropic.com/), [Google Gemini](https://aistudio.google.com/apikey), [Groq](https://console.groq.com/), [OpenRouter](https://openrouter.ai/keys), **or run 100% free & offline with [Ollama](https://ollama.com/)**.

### Step 1: Download & Build
```bash
git clone https://github.com/Sterlites/RDxClaw.git
cd RDxClaw
make build
```
This compiles the `rdxclaw` binary into `./build/rdxclaw`.

### Step 2: Configure Your Keys
Copy the included example environment file:
```bash
cp .env.example .env
```
Open `.env` in any text editor and fill in three things:
```env
# 1. Choose a password to protect your Mission Control dashboard & API
RDXCLAW_SERVER_API_KEY="pick-a-strong-password-here"

# 2. Pick your AI provider and model (openai, anthropic, gemini, groq, openrouter, vllm, ollama)
RDXCLAW_PROVIDER="openai"
RDXCLAW_MODEL="gpt-4o"

# 3. Uncomment and paste the API key for your chosen provider
RDXCLAW_OPENAI_API_KEY="sk-your-key-here"
```
> [!TIP]
> Prefer an interactive setup wizard? Run `./build/rdxclaw onboard` to generate `~/.rdxclaw/config.json` and initialize your workspace automatically.

### Step 3: Pick How You Want to Run RDxClaw

#### Option A — Open Mission Control (Recommended for Beginners)
Start the web dashboard and API server:
```bash
./build/rdxclaw server --port 8080
```
1. Open your browser to **`http://localhost:8080`**.
2. When prompted with **ACCESS_RESTRICTED**, enter the exact `RDXCLAW_SERVER_API_KEY` password you set in Step 2.
3. Click **// TERMINAL** (or the bottom-right chat button) and give your agent its first task!

#### Option B — Chat Directly in Your Terminal
Run a single one-off command:
```bash
./build/rdxclaw agent -m "List the files in my workspace and summarize what is here."
```
Or start an interactive terminal session:
```bash
./build/rdxclaw agent
```

#### Option C — Run with Docker
```bash
docker compose --profile gateway up -d
```

---

## Core Capabilities

RDxClaw is organized around four practical building blocks:

### 1. Skill Apps (Reusable Playbooks)
Skills are lightweight Markdown packages (`SKILL.md`) that teach your agent step-by-step procedures (e.g., summarizing reports, managing GitHub PRs, or controlling edge hardware).
- Browse built-in skills: `./build/rdxclaw skills list-builtin`
- Install a community skill: `./build/rdxclaw skills install https://example.com/skill.zip`
- Self-learning: The agent can save new workflows it discovers via the built-in `learn_skill` tool.

### 2. Private Corporate Memory (Local BM25 RAG)
Give your agent instant search across your company docs, notes, and PDFs without paying for an external vector database.
- Uses a zero-dependency, high-speed **BM25 search engine** stored locally in your workspace.
- Ask the agent to index a document using the `knowledge` tool (`action: "ingest"`), then query it naturally in chat.

### 3. Swarm Orchestration (Background Sub-Agents)
For big or slow tasks, your primary agent can spin up autonomous background workers while you keep chatting.
- **Tools:** `spawn_agent` (async with optional `timeout_seconds`), `delegate_task` (sync), and `swarm` (`list`, `status`, `kill`, `kill_all`).
- **CLI:** Run `./build/rdxclaw swarm list` to inspect running agents or manage them visually in Mission Control.

### 4. Headless API & Webhooks
Turn RDxClaw into a background automation microservice for Zapier, Make, Shopify, Slack, or internal apps.
- Drop-in OpenAI-compatible `POST /v1/chat/completions` (streaming & non-streaming).
- Catch-all webhook ingestion at `POST /v1/webhooks/{path}`.
- Production observability via `GET /healthz` and Prometheus `GET /metrics`.

<div align="center">

| Full-Stack Engineering | Private Knowledge Memory | Autonomous Research |
| :---: | :---: | :---: |
| <img src="assets/rdxclaw_code.png" width="260" alt="Full-Stack Engineering"> | <img src="assets/rdxclaw_memory.png" width="260" alt="Private Knowledge Memory"> | <img src="assets/rdxclaw_search.png" width="260" alt="Autonomous Research"> |
| <sub>Search • Edit • Verify</sub> | <sub>Local BM25 • Zero Cloud Lock-In</sub> | <sub>Fetch • Filter • Summarize</sub> |

</div>

---

## Mission Control Dashboard

Mission Control is RDxClaw's built-in web interface served directly from the single Go binary — no separate frontend build step required. Everything updates in real time over **Server-Sent Events (SSE)** with zero polling.

| Section | What You Can Do There |
| :--- | :--- |
| **// DASHBOARD** | Monitor live uptime, active agents, RAM usage, goroutines, heap objects, workspace size, and 3-panel latency telemetry (Last / Session / Global). |
| **// SWARM_MGMT** | Watch background sub-agents run in real time and terminate stuck tasks with one click. |
| **// SKILLS_LIB** | Browse installed skills and run quick test payloads directly from the browser. |
| **// TERMINAL** | Full streaming chat console with live intermediate reasoning steps and per-response latency. |
| **// MEMORY_DOCS** | Browse, syntax-highlight (Go & Markdown), and live-edit your workspace memory files. |
| **// MISSION_LOGS** | View saved sessions, turn counts, and resume interrupted missions with one click. |

**Power-User Shortcuts:**
- Press **`Ctrl + Space`** (or **`Cmd + Space`**) to open the **Command Palette** for instant navigation, file search, bulk agent termination, and theme switching (**Matrix**, **Zion**, **Neuromancer**).
- Click the **bottom-right chat icon** to open the **Global Terminal Drawer** from any tab.

---

## Why Go? Efficiency & Architecture

Traditional Python/Node.js agent frameworks often require >1GB of RAM and 30+ seconds to boot. RDxClaw is engineered in pure Go for instant startup and minimal memory overhead:

<p align="center">
  <img src="assets/compare.jpg" alt="RDxClaw vs Traditional Frameworks Comparison" width="760">
</p>

| Metric | RDxClaw (Go) | Traditional Agent Stacks (Python / JS) |
| :--- | :--- | :--- |
| **Memory Footprint** | **< 10 MB RAM** | > 1 GB RAM |
| **Cold Startup** | **< 1 second** (~5 ms CLI boot) | 15 – 30+ seconds |
| **Packaging** | **Single static binary** | Virtualenvs / `node_modules` / containers |
| **Minimum Hardware** | **$10 Edge SBC / Raspberry Pi** | $600+ Workstation / Cloud VM |

### System Architecture & Workspace Layout

<p align="center">
  <img src="assets/arch.jpg" alt="RDxClaw System Architecture" width="760">
</p>

RDxClaw keeps all of your agent's data organized inside a single workspace folder (default `~/.rdxclaw/workspace/`):
- `memory/` — Long-term Markdown notes (`MEMORY.md`, heartbeat checklists).
- `knowledge/` — Local BM25 search indexes for private RAG.
- `sessions/` — Per-turn checkpointed conversation histories for crash recovery.
- `skills/` — Installed `SKILL.md` capability packages.
- `swarm/` — Persistent background sub-agent task state.

---

## CLI and API Reference

### Essential CLI Commands
| Command | Purpose |
| :--- | :--- |
| `rdxclaw onboard` | Run the interactive setup wizard and create `~/.rdxclaw/config.json`. |
| `rdxclaw server --port 8080` | Start Mission Control web UI and the REST/SSE API server. |
| `rdxclaw agent -m "Prompt"` | Run a single prompt from the command line (omit `-m` for interactive chat). |
| `rdxclaw gateway` | Run RDxClaw connected to messaging channels (Telegram, Discord, Slack, WhatsApp, LINE). |
| `rdxclaw skills list-builtin` | List built-in skills (`list`, `install`, `remove`, `search`, `show` also supported). |
| `rdxclaw swarm list` | List background swarm agents (`kill <id>` to stop one). |
| `rdxclaw cron` | Manage scheduled recurring agent jobs. |
| `rdxclaw status` | Show current configuration and system status. |
| `rdxclaw version` | Print binary version and build metadata. |

### REST API Endpoints
Protected endpoints require `Authorization: Bearer <RDXCLAW_SERVER_API_KEY>` (or `?api_key=...` for SSE `EventSource`).

| Method & Path | Auth | Description |
| :--- | :---: | :--- |
| `GET /health` & `GET /ready` | Public | Simple liveness/readiness check (`{"status":"ok"}`). |
| `GET /healthz` | Public | Structured diagnostic check (workspace, agent loop, swarm, sessions, uptime). |
| `GET /metrics` | Required | Zero-dependency Prometheus metrics (`memory`, `goroutines`, `http_requests`, `sse_clients`, `swarm_agents`, `sessions`). |
| `POST /v1/chat/completions` | Required | OpenAI-compatible chat endpoint (`stream: true` for SSE streaming). |
| `GET /v1/events` | Required | Live SSE stream pushing real-time status, telemetry, and activity events. |
| `GET /v1/agents` & `DELETE /v1/agents/{id}` | Required | List active swarm agents or terminate a running sub-agent. |
| `GET /v1/skills` & `POST /v1/skills/{skill}/execute` | Required | List installed skills or execute a skill with input. |
| `GET /v1/files`, `/v1/files/content`, `POST /v1/files/save` | Required | Browse, read, and edit workspace Markdown files (sandbox-enforced). |
| `GET /v1/sessions` & `POST /v1/sessions/resume` | Required | List mission logs and resume interrupted sessions. |
| `POST /v1/webhooks/{path}` | Required | Ingest external webhook events directly into the agent loop. |

---

## Security & Enterprise Reliability

- **Strict Workspace Sandboxing:** When `restrict_to_workspace: true` (the default), all file tools, shell `working_dir` overrides, `grep_search`, and API file endpoints resolve symlinks and block `../` or sibling-directory escapes.
- **Hardened Web & API Layer:** Constant-time API key verification (`crypto/subtle`), per-IP token-bucket rate limiting, CORS controls, and full DOM/XSS escaping across Mission Control.
- **3-Tier Prompt Caching & Turn-Atomic Compaction:** Keeps system identity prefixes stable for high KV-cache reuse and compacts long histories without ever splitting tool-call/result pairs or corrupting UTF-8 characters.
- **Concurrent Read-Only Tool Execution:** Batches parallel read-only tool calls (`read_file`, `list_dir`, `grep_search`, `file_search`, `web_search`, `web_fetch`) across goroutines to cut round-trip latency.
- **Zero-Downtime Upgrades & Live Hot-Reload:** Supports graceful binary handoff (`SIGUSR2` via `tableflip`) and automatic config/skill reloading via `fsnotify`.

### Automatic Multi-API Quota Fallback
If your primary API key runs out of credits or hits a quota limit, RDxClaw can automatically rotate to backup providers mid-task without losing session context. Add a `fallbacks` array under `agents.defaults` in `~/.rdxclaw/config.json`:

```json
{
  "agents": {
    "defaults": {
      "provider": "openai",
      "model": "gpt-4o",
      "fallbacks": [
        {
          "provider": "anthropic",
          "model": "claude-3-5-sonnet",
          "api_key": "sk-ant-..."
        },
        {
          "provider": "gemini",
          "model": "gemini-2.5-pro",
          "api_key": "AIza..."
        }
      ]
    }
  }
}
```

---

## Troubleshooting FAQ

<details>
<summary><strong>Mission Control shows "ACCESS_RESTRICTED" or rejects my password</strong></summary>

Make sure `RDXCLAW_SERVER_API_KEY` is set in your `.env` file (or exported in your shell) **before** running `rdxclaw server`. Enter that exact password into the Mission Control prompt (or click the padlock icon in the top-right bar to update it).
</details>

<details>
<summary><strong>How do I run RDxClaw 100% free and offline?</strong></summary>

Install [Ollama](https://ollama.com/), pull a local model (for example `ollama pull qwen2.5:7b`), and set your `.env` or `~/.rdxclaw/config.json` provider to `ollama` with `api_base: "http://localhost:11434/v1"`. No external API key is needed.
</details>

<details>
<summary><strong>The agent says "access denied: path is outside the workspace"</strong></summary>

This is the workspace sandbox protecting your machine. By default, RDxClaw only allows file and shell operations inside `~/.rdxclaw/workspace` (or the directory configured under `agents.defaults.workspace`). Place files you want the agent to work on inside that folder, or change `workspace` in `~/.rdxclaw/config.json`.
</details>

<details>
<summary><strong><code>make build</code> fails with a Go version error</strong></summary>

RDxClaw requires **Go 1.25.7 or newer** (see `go.mod`). Check your version with `go version` and install the latest Go toolchain from [go.dev/dl](https://go.dev/dl/).
</details>

---

## Roadmap & Community

Contributions and Pull Requests are welcome!

- [x] **Phases 1–4:** Enterprise Core, Skill App Standard, Corporate Memory (BM25), Swarm Orchestration
- [x] **Phase 4.5:** Mission Control Dashboard, SSE Uplink, Failsafe Recovery, Security & Performance Hardening
- [ ] **Phase 5:** Edge Voice Intelligence (TTS / STT)
- [ ] **Phase 6:** Computer Vision & Edge AI
- [ ] **Phase 7:** Multi-Node Mesh Swarm Networks

Join the community on [Discord](https://discord.gg/R5Tu7p8SM2) or visit [sterlites.com](https://sterlites.com).

<div align="center">
  <br>
  <img src="assets/clawdchat-icon.png" width="48" height="48" alt="RDxClaw Icon">
  <p><strong>RDxClaw — Autonomous AI at the Edge.</strong></p>
</div>
