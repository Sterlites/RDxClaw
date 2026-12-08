# RDxClaw Enterprise Roadmap

RDxClaw is built around three non-negotiable engineering invariants: **<10 MB idle RAM**, **pure Go (`CGO_ENABLED=0`)**, and **single-binary simplicity**. Every enterprise capability below is designed as a **strictly opt-in, modular subsystem**—single-user, single-provider, and edge deployments incur zero overhead when enterprise modules are not configured.

Milestones are organized into three progressive phases without rigid calendar dates so contributors and operators can adopt, test, and evolve each layer independently.

---

## Phase 1: Connectivity & Event-Driven Work

Connect RDxClaw to external business systems and structured workflows without heavy middleware or external message brokers.

- **Inbound Event Triggers (Webhooks)** — *Implemented (`pkg/triggers`, `POST /v1/hooks/{trigger_id}`)*
  - Opt-in HTTP webhook triggers with constant-time HMAC-SHA256 signature verification (compatible with GitHub, Stripe, Sentry, Jira, and custom apps) or bearer-token fallback, payload size caps, and per-trigger rate limits.
  - Each event runs asynchronously (`202 Accepted`) inside an isolated persisted session (`SessionManager`) protected by RDxClaw's Schema Verifier, HITL Approval Gate, Budget Caps, and Multi-Provider Failover.
- **Native Pure-Go MCP Client** — *Implemented (`pkg/mcp`, `GET /v1/mcp`)*
  - Zero-CGO Model Context Protocol client supporting both local `stdio` and remote HTTP/SSE MCP servers, registering discovered tools directly into RDxClaw's concurrent tool registry with read-only vs. mutating classification.
- **Deterministic SOP Playbooks** — *Planned*
  - Declarative Markdown/YAML Standard Operating Procedures that constrain multi-step business runs to explicit stages, typed input/output schemas, and resumable checkpoints.

---

## Phase 2: Enterprise Trust & Governance

Add team-grade access control, outbound data protection, and verifiable compliance telemetry.

- **Multi-User RBAC & Scoped API Tokens** — *Planned*
  - Role-based access control (`viewer`, `operator`, `admin`) and scoped bearer tokens restricting which channels, triggers, skills, or Mission Control actions each principal can invoke.
- **Outbound PII & Secret Redaction (DLP)** — *Planned*
  - Fast, zero-dependency pattern and entropy scanner intercepting outbound LLM prompts, tool arguments, and webhook payloads to mask API keys, credentials, and regulated PII before data leaves the host.
- **Tamper-Evident Audit Trails** — *Planned*
  - Append-only, SHA-256 hash-chained JSONL audit log capturing every tool call, HITL approval decision, trigger invocation, and configuration change for offline integrity verification.

---

## Phase 3: Autonomous Digital Workforce

Scale from a single personal/team agent to a governed fleet of specialized, sandboxed digital workers.

- **Pure-Go Wasm Sandboxed Execution (`wazero`)** — *Planned*
  - Execute untrusted skill scripts and data transforms inside a pure-Go WebAssembly sandbox (`CGO_ENABLED=0`) with explicit CPU, memory, and filesystem capability grants.
- **Role-Based Swarm Digital Employees** — *Planned*
  - Named sub-agent personas (e.g., *Triage Engineer*, *FinOps Analyst*, *Compliance Reviewer*) with dedicated tool allowlists, per-role USD/token budgets, and isolated memory namespaces.
- **Live Knowledge Connectors** — *Planned*
  - Incremental, low-memory sync adapters feeding RDxClaw's local BM25 Corporate Memory index from Git repositories, Google Drive, Notion, and Confluence without external vector databases.

---

## Contributing & Guiding Principles

1. **Opt-In by Default:** Unconfigured features must add zero startup latency, zero goroutines, and zero behavior change.
2. **Clean Package Isolation:** New enterprise capabilities live in dedicated `pkg/` modules wired through narrow interfaces so they can be evolved or disabled without touching `AgentLoop` internals.
3. **Race-Free & Verifiable:** Every milestone ships with `-race` unit/integration tests and passes `make fmt`, `go vet ./...`, `go test -race ./...`, and `make build`.
