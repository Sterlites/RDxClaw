---
name: system_status
description: Report RDxClaw health, memory footprint, active Telegram/WhatsApp channels, installed skills, and the Mission Control dashboard link.
---

# System Status (`system_status`)

Use this skill when the user asks "how are you doing?", "check status", "what channels are connected?", or "where is Mission Control?".

## What to Report
1. **Health & Runtime:** Query `/healthz` or `/v1/status` (or local runtime stats) for uptime, memory usage (`<10MB` target), and goroutine count.
2. **Active Channels:** Report connection state for Telegram and WhatsApp, plus any pending 6-digit pairing requests awaiting approval.
3. **Mission Control:** Provide the local dashboard URL (default `http://localhost:8080`) and remind the user they can approve pairings or scan the WhatsApp QR code there.
