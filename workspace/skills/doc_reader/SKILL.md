---
name: doc_reader
description: Extract, inspect, and summarize PDF, CSV, Markdown, and plain-text documents sent over WhatsApp, Telegram, or stored in the workspace inbox.
---

# Document Reader (`doc_reader`)

Use this skill when the user sends a file attachment over Telegram or WhatsApp (saved automatically to `workspace/inbox/<channel>/`) or asks to analyze a document in the workspace.

## Supported Formats
- **Markdown & Text (`.md`, `.txt`, `.json`, `.log`):** Read directly with `read_file` or search with `grep_search`.
- **CSV & Tabular Data (`.csv`, `.tsv`):** Inspect headers and key rows with `read_file` and compute totals/breakdowns.
- **PDF Files (`.pdf`):** Extract text cleanly inside the sandboxed workspace (e.g. `pdftotext` or Python `pypdf` if available) and summarize key sections, dates, and action items.

## Guidelines
- Always verify the file resides inside the sandboxed workspace (`inbox/` or user-specified workspace path).
- Offer to index important documents into local BM25 Corporate Memory via the `knowledge` tool (`action: "ingest"`).
