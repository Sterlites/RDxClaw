# RDxClaw Viral Launch & Community Growth Playbook

This playbook is engineered to maximize organic GitHub stars, developer trust, and community followers for **@Sterlites** across Hacker News, Reddit, X/Twitter, LinkedIn, Dev.to, and GitHub Explore.

---

## Step 1: 60-Second GitHub Repository Settings Optimization (Do First)

In **GitHub → Settings → General / About** on `Sterlites/RDxClaw`:
- **Description:** `Pure-Go autonomous AI agent (<10MB RAM, <1s boot) with native WhatsApp QR & Telegram, 0.14ms episodic memory, HITL approvals & Mission Control UI`
- **Website:** `https://sterlites.com`
- **Topics (copy-paste all 14):**
  `ai-agent`, `golang`, `llm`, `autonomous-agents`, `telegram-bot`, `whatsapp-bot`, `rag`, `bm25`, `self-hosted`, `edge-ai`, `raspberry-pi`, `ollama`, `mcp`, `open-source`
- **Social Preview Image:** Upload a clean 1280×640 banner featuring `assets/compare.jpg` or `assets/logo.png` + "<10MB RAM · Pure Go · WhatsApp & Telegram · Mission Control".
- **Pin on `@Sterlites` Profile:** Pin `Sterlites/RDxClaw` as the #1 pinned repository on your GitHub profile and add a brief bio linking to it.
- **Tag a Real Release (`v0.3.0`):** Once `scripts/release.workflow.yml` is copied to `.github/workflows/release.yml`, push tag `v0.3.0` so `scripts/install.sh` and `scripts/install.ps1` download instant pre-built static binaries with zero Go toolchain required.

---

## Step 2: Launch Day Distribution Schedule (Staggered Over 72 Hours)

Posting everywhere at once dilutes momentum. Stagger across 3 days so each wave pushes `RDxClaw` onto **GitHub Trending (Go & Overall)**:

| Day & Time (UTC) | Channel | Goal |
| :--- | :--- | :--- |
| **Day 1 — 13:30 UTC (Tue/Wed/Thu)** | **Hacker News (`Show HN`)** | High-signal technical stars + GitHub Trending spike |
| **Day 1 — 15:00 UTC** | **X / Twitter Thread** (with `assets/rdxclaw_memory.gif` + `assets/compare.jpg`) | Broad developer reach + retweets |
| **Day 2 — 14:00 UTC** | **Reddit (`r/LocalLLaMA`, `r/golang`, `r/selfhosted`)** | Deep community adoption + Ollama/edge users |
| **Day 3 — 13:00 UTC** | **Dev.to + LinkedIn** + **Awesome-List PRs** | Long-tail SEO & enterprise followers |

---

## Step 3: Ready-to-Post Copy (Tailored Per Platform)

### 1. Hacker News (`Show HN`)
- **Title:** `Show HN: RDxClaw – Pure-Go personal AI agent (<10MB RAM, WhatsApp/Telegram, HITL UI)`
- **URL:** `https://github.com/Sterlites/RDxClaw`
- **First Comment (post immediately after submitting):**
> Hey HN! I built RDxClaw because running Python/Node agent stacks on a $10 SBC or small VPS was eating >1GB RAM and taking 20–30s to cold-start.
>
> RDxClaw compiles to a single `CGO_ENABLED=0` static Go binary (`amd64` / `arm64` / `riscv64`) with zero external DBs or npm bundlers:
> - **Memory & Speed:** After 100 simulated missions + GC, `HeapAlloc` delta is **+126 KB** (`1.94 MB` total, 0 leaked goroutines). Hybrid BM25 + recency episodic recall across 10,000 episodes runs in **0.138 ms** (`1,308 B/op`, `9 allocs/op`).
> - **KV-Cache Lock:** 3-Tier prompt architecture keeps Tiers 1 & 2 100% SHA-256 byte-identical across turns; volatile episodic traces inject strictly into Tier 3 under a hard token budget.
> - **Native Consumer Channels + Security:** Zero-dependency Telegram long-polling and native WhatsApp QR-code linking (`whatsmeow` + pure-Go SQLite). Unknown senders are blocked by default and get a 6-digit pairing code you approve via `rdxclaw pair <code>` or the embedded Mission Control UI.
> - **Deterministic Business Guardrails:** Read-only tools run concurrently (`102 ns` verifier bypass, `0 allocs`). Mutating/external tools pass a `231 ns` schema/budget gate with 1-pass auto-repair, persistent HITL approvals over SSE, and idempotent SHA-256 webhooks with a DLQ.
>
> All benchmarks and memory flow diagrams are in `docs/FOOTPRINT_FLOW.md`. Would love technical feedback on the architecture, Go optimizations, or security model!

---

### 2. Reddit Posts (Native Angle Per Subreddit)

#### `r/golang`
- **Title:** `Built a pure-Go (CGO_ENABLED=0) AI agent runtime: 0.138ms 10k-episode recall, 102ns verifier bypass, +126KB heap over 100 missions`
- **Body:** Share the engineering details Go devs love: dense `sync.Pool` float64 slot scoring (dropping 10k recall from 4.95ms / 1.1MB to 0.138ms / 1.3KB / 9 allocs), zero-alloc `scanner.Bytes()` regex grep, `tableflip` `SIGUSR2` zero-downtime binary handoff, `go test -race` across 24 packages, and link to `docs/FOOTPRINT_FLOW.md`.

#### `r/LocalLLaMA`
- **Title:** `I built a <10MB RAM personal AI agent in Go that connects to Ollama, Telegram, and WhatsApp (QR link) with local BM25 memory`
- **Body:** Highlight 100% offline Ollama support (`qwen2.5:7b` etc.), 60-second one-line install + `rdxclaw onboard`, local BM25 RAG + episodic memory (no Pinecone/Chroma/Docker needed), 6-digit pairing code security so strangers can't touch your bot, and sending PDFs/CSVs over WhatsApp/Telegram. Attach `assets/rdxclaw_memory.gif`.

#### `r/selfhosted`
- **Title:** `RDxClaw: Self-hosted personal AI assistant in a single Go binary (<10MB RAM) with built-in Mission Control web UI, Telegram & WhatsApp`
- **Body:** Emphasize single static binary, zero external DB, `GET /healthz` + Prometheus `GET /metrics`, built-in web dashboard with Matrix/Zion/Neuromancer themes, proactive cron reminders, and strict workspace sandboxing. Attach `assets/compare.jpg`.

---

### 3. X / Twitter Launch Thread (6 Tweets)

- **Tweet 1 (Attach `assets/compare.jpg`):**
  > Most AI agent frameworks need >1GB RAM, Python venvs, Docker, and 30s to boot.
  >
  > I built **RDxClaw** in pure Go (`CGO_ENABLED=0`):
  > - 1.9 MB heap after 100 missions
  > - 0.138 ms recall across 10,000 episodes
  > - Native WhatsApp QR & Telegram
  > - Built-in Mission Control UI + HITL approvals
  >
  > Open-source (MIT) 🧵👇 https://github.com/Sterlites/RDxClaw

- **Tweet 2 (Attach `assets/rdxclaw_memory.gif`):**
  > 1/ Zero-bloat Episodic Reasoning Memory:
  > Every task distills verified lessons into a bounded JSONL ledger with a pooled dense BM25 index.
  >
  > Recalled lessons inject strictly into Tier 3 so your Tier 1 & 2 LLM prompt KV-cache stays 100% byte-identical.

- **Tweet 3:**
  > 2/ Message your agent from WhatsApp or Telegram — safely.
  > - Scan a QR code to link WhatsApp (pure-Go SQLite)
  > - Telegram long-polling with zero webhooks/ngrok
  > - Unknown senders are blocked by default & get a 6-digit pairing code (`rdxclaw pair <code>`)

- **Tweet 4:**
  > 3/ Built for real business automation, not toy demos:
  > - Deterministic schema verifier + 1-pass auto-repair (`231 ns/op`, 0 allocs)
  > - Atomic USD/token mission budget caps
  > - Live HITL approval queue over SSE
  > - Idempotent SHA-256 webhooks + Dead-Letter Queue replay

- **Tweet 5:**
  > 4/ Zero-friction 60-second install:
  > ```
  > curl -fsSL https://raw.githubusercontent.com/Sterlites/RDxClaw/main/scripts/install.sh | bash
  > ```
  > Works with OpenAI, Anthropic, Gemini, OpenRouter, or 100% free offline Ollama.

- **Tweet 6:**
  > 5/ Cross-compiles to `amd64`, `arm64`, and `riscv64` — runs on a $10 Raspberry Pi or production VPS with `SIGUSR2` zero-downtime upgrades.
  >
  > If you like lean systems engineering + practical AI agents, drop a ⭐ on GitHub and follow @Sterlites for Phase 5 (Edge Voice & Vision)!
  > https://github.com/Sterlites/RDxClaw

---

## Step 4: Awesome-List PRs (Permanent Organic Star Funnel)

Submit concise PRs adding RDxClaw to these high-traffic curated lists:
1. **`avelino/awesome-go`** (under *Artificial Intelligence*):
   `- [RDxClaw](https://github.com/Sterlites/RDxClaw) - High-performance pure-Go autonomous AI agent framework (<10MB RAM) with BM25 episodic memory, WhatsApp/Telegram adapters, HITL approvals, and embedded Mission Control UI.`
2. **`e2b-dev/awesome-ai-agents`** / **`kyrolabs/awesome-agents`**
3. **`awesome-selfhosted/awesome-selfhosted`** (under *AI / Personal Assistants*)
4. **`Shubhamsaboo/awesome-llm-apps`**

---

## Step 5: Retention Loop (Turn Visitors into Stars & Followers)
- Keep **3–5 "Good First Issue"** tickets open (e.g., *Add Spotify/Notion/Linear Skill App*, *Add Prometheus Grafana dashboard JSON*, *Add French/Spanish/Japanese onboarding translations*).
- Reply to every HN/Reddit/GitHub comment within 15 minutes during the first 6 hours of launch.
- Ship weekly changelog releases (`v0.3.0`, `v0.3.1`, ...) and share a 20-second GIF of each new feature on X/LinkedIn linking back to the repo.
