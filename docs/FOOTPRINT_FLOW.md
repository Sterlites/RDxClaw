# RDxClaw Runtime Footprint & Execution Flow

This document traces RDxClaw's pure-Go (`CGO_ENABLED=0`) execution pipeline from sub-second boot through 3-Tier KV-cache prompt assembly, sub-millisecond episodic reasoning recall, deterministic business governance, and zero-downtime `SIGUSR2` upgrades—backed by measured benchmarks and heap telemetry.

---

## 1. End-to-End Runtime Flow (Mermaid)

```mermaid
flowchart TD
    Boot["Boot (<1s, CGO_ENABLED=0)"] --> Tier12["3-Tier Prompt Assembly\nTier 1 (Stable) + Tier 2 (Workspace)\n100% Byte-Identical Prefix Lock"]
    Tier12 --> Tier3["Tier 3 Volatile Injection\nHybrid BM25 + Episodic Recall\n(0.138 ms / 10k episodes, <=1000 tok)"]
    Tier3 --> LLM["LLM Inference\n(Multi-Provider + Quota Failover)"]
    LLM --> Route{"Tool Batch Classification"}
    Route -- "All Read-Only" --> ROPool["Concurrent Goroutine Pool\n(read_file, grep_search, web_fetch)\nVerifier Bypass: 102 ns / 0 allocs"]
    Route -- "Mutating / External" --> Verifier["Deterministic Business Verifier\n(231 ns / 0 allocs)\nSchema Check + Atomic Budget Caps"]
    Verifier -- "Schema Mismatch" --> Repair["1-Pass Auto-Repair\nTurn-Atomic Tool-Call/Result Preserved"]
    Verifier -- "High-Risk / External Write" --> HITL["HITL Approval Gate\nPersisted approvals.json + SSE APPROVAL_REQUIRED"]
    HITL -- "Operator Approve / Edit" --> ExecTool["Execute Tool / Idempotent Webhook\n(SHA-256 Idempotency-Key + Backoff)"]
    Verifier -- "Allowed" --> ExecTool
    ExecTool -- "Failed External Call" --> DLQ["Dead-Letter Queue\nworkspace/business/dlq.jsonl\n1-Click Replay"]
    ROPool --> Compact["Turn-Atomic Session Compaction\n+ Async Episode Distillation"]
    ExecTool --> Compact
    Repair --> Compact
    Compact --> Ledger["ROI & SLA Ledger (roi.jsonl)\n+ Skill Fitness (skill_fitness.json)\n+ Episodes (episodes.jsonl)"]
    Ledger --> SSE["Mission Control SSE Broadcast\n(/v1/events, 59 ns idle / 1.16 us active)"]
    Ledger --> Handoff["tableflip SIGUSR2 Graceful Handoff\nDrainAndWait + FlushAllState (Zero Data Loss)"]
```

---

## 2. Byte-Allocation & Concurrency Flow (ASCII)

```text
+-----------------------------------------------------------------------------+
|  BOOT (<1s, ~5ms CLI) -> Single Static Go Binary (CGO_ENABLED=0)            |
+-----------------------------------------------------------------------------+
                                      |
                                      v
+-----------------------------------------------------------------------------+
|  3-TIER PROMPT CACHE ASSEMBLY (pkg/agent/context.go)                        |
|  [Tier 1: Stable Rules + Sorted Tools + SOUL.md]  <-- 100% SHA-256 LOCKED   |
|  [Tier 2: Workspace Paths + AGENTS/IDENTITY.md ]  <-- 100% SHA-256 LOCKED   |
|  [Tier 3: Skills + Memory + Episodic Recall (<=1000 tok) + Timestamp]       |
+-----------------------------------------------------------------------------+
                                      |
              +-----------------------+-----------------------+
              |                                               |
              v                                               v
+-------------------------------+       +-------------------------------------+
| READ-ONLY TOOL POOL           |       | MUTATING / EXTERNAL TOOL GATE       |
| - Concurrent goroutines       |       | - Verifier: 231 ns/op, 0 allocs/op  |
| - Verifier bypass: 102 ns/op  |       | - Schema check -> 1-pass AutoRepair |
| - 0 B/op, 0 allocs/op         |       | - Atomic USD/Token budget ceilings  |
|                               |       | - HITL Gate -> SSE APPROVAL_REQUIRED|
|                               |       | - enterprise_webhook: SHA-256 key   |
|                               |       |   + bounded backoff + dlq.jsonl     |
+-------------------------------+       +-------------------------------------+
              |                                               |
              +-----------------------+-----------------------+
                                      |
                                      v
+-----------------------------------------------------------------------------+
|  POST-TURN PERSISTENCE & ZERO-DOWNTIME HANDOFF                              |
|  - Turn-Atomic Compaction (never splits assistant tool_calls / tool result) |
|  - Async Episode Distillation (non-blocking TTFT, WaitFlush on SIGUSR2)     |
|  - Bounded Ring Index (default 2048 entries, dense pooled float64 scoring)  |
|  - ROI/SLA JSONL Ledger + Skill Fitness JSON + Mission Control SSE Push     |
+-----------------------------------------------------------------------------+
```

---

## 3. Measured Before vs. After Performance & Footprint Table

All measurements captured on `linux/amd64` (Intel Xeon Platinum 8481C, Go 1.26.0, `CGO_ENABLED=0`).

### Binary Footprint (`CGO_ENABLED=0` Static Builds)
| Artifact | Baseline (Before) | New (After) | Delta |
| :--- | ---: | ---: | ---: |
| `linux/amd64` (`rdxclaw`) | `25,565,718 B` (24.38 MiB) | `25,819,351 B` (24.62 MiB) | **+253.6 KB (+0.99%)** |
| `linux/arm64` (`rdxclaw`) | — | `24,317,500 B` (23.19 MiB) | Pure-Go static cross-compile |
| `linux/riscv64` (`rdxclaw`) | — | `24,196,308 B` (23.08 MiB) | Pure-Go static cross-compile |

### Runtime Memory & Goroutine Leak Gate (100 Simulated Missions)
Measured via `TestFootprintAndGoroutineLeak_100Missions` (`go test -race -v ./pkg/agent`):

| Metric | Before 100 Missions | After 100 Missions + `FlushAllState()` + `GC` | Ceiling / Status |
| :--- | ---: | ---: | :--- |
| **`HeapAlloc`** | `1,812 KB` (1.77 MB) | `1,939 KB` (1.89 MB) | **+126 KB delta** (`< 10 MB` PASS) |
| **Active Goroutines** | `2` | `2` | **0 leaked goroutines** (PASS) |
| **Tier 1+2 Cache Prefix Hash** | Locked (SHA-256) | **100% byte-identical across 25 turns** | **PASS** |

### Microbenchmarks (`go test -bench=. -benchmem`)
| Benchmark | Before (`ns/op` / `B/op` / `allocs`) | After (`ns/op` / `B/op` / `allocs`) | Target / Result |
| :--- | :--- | :--- | :--- |
| `BenchmarkEpisodicRecall_10000Episodes` (`pkg/memory`) | *(new)* | **`137,703 ns/op` (0.138 ms)** · `1,308 B/op` · `9 allocs/op` | `< 2 ms` (**14.5x faster than target**) |
| `BenchmarkVerifier_ReadOnlyBypass` (`pkg/business`) | *(new)* | **`102.1 ns/op`** · `0 B/op` · `0 allocs/op` | `< 0.2 ms` (**Zero-alloc bypass**) |
| `BenchmarkVerifier_MutatingSchemaAndBudgetCheck` (`pkg/business`) | *(new)* | **`231.4 ns/op`** · `0 B/op` · `0 allocs/op` | `< 0.2 ms` (**860x faster than target**) |
| `BenchmarkBM25Search` (`pkg/knowledge`) | `44,950 ns/op` · `35,334 B/op` · `26 allocs` | `48,600 ns/op` · `35,334 B/op` · `26 allocs` | Stable |
| `BenchmarkGrepSearch` (`pkg/tools`) | `682,337 ns/op` · `40,207 B/op` · `477 allocs` | `675,657 ns/op` · `40,193 B/op` · `477 allocs` | Stable |
| `BenchmarkSSEBroadcast_WithClients` (`pkg/api`) | `1,156 ns/op` · `336 B/op` · `4 allocs` | `1,163 ns/op` · `336 B/op` · `4 allocs` | Stable |
