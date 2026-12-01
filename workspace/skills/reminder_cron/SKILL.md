---
name: reminder_cron
description: Schedule one-off reminders and recurring cron tasks with proactive notifications back to the user's active Telegram or WhatsApp chat.
---

# Reminder & Cron Scheduler (`reminder_cron`)

Use this skill when the user asks to be reminded about something later ("remind me in 20 minutes to call Alex") or wants a recurring autonomous check ("every weekday at 9am send me a briefing").

## Workflow
1. Parse the user's natural-language schedule into either:
   - A **one-off reminder** timestamp (`at_seconds` / `run_at`), or
   - A standard **5-field cron expression** (`minute hour day-of-month month day-of-week`, e.g. `0 9 * * 1-5`).
2. Call the `cron` tool with `action: "add"` (or `list` / `remove`) targeting the user's current channel and chat ID.
3. Confirm the exact scheduled time, timezone, and task ID back to the user in plain language.
