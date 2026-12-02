# Security Policy

RDxClaw is designed as a security-first personal and enterprise AI runtime.

## Built-In Security Guarantees
- **Workspace Sandboxing:** All file tools, `grep_search`, shell `working_dir` overrides, inbound Telegram/WhatsApp attachments, and API file routes enforce symlink-aware workspace confinement.
- **Channel Pairing & Allowlists:** Unknown Telegram and WhatsApp senders are denied by default and must be explicitly approved via an expiring 6-digit pairing code (`rdxclaw pair <code>` or Mission Control).
- **Constant-Time Auth & XSS Hardening:** API keys are verified using `crypto/subtle.ConstantTimeCompare`, and all dynamic Mission Control UI values are escaped before DOM rendering.
- **Human-in-the-Loop (HITL) Governance:** Mutating and high-risk external actions can be gated behind persistent operator approvals (`off` | `external_writes` | `strict`).

## Reporting a Vulnerability
Please **do not** open a public GitHub issue for security vulnerabilities.

1. Use [GitHub Security Advisories](https://github.com/Sterlites/RDxClaw/security/advisories/new) to report privately.
2. Include reproduction steps, affected component/version, and any suggested mitigation.
3. We aim to acknowledge reports within 48 hours and release a fix as rapidly as possible.
