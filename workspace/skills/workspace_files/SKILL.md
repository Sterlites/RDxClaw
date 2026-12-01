---
name: workspace_files
description: Safely create, read, edit, search, and organize files inside the sandboxed RDxClaw workspace.
---

# Workspace Files (`workspace_files`)

Use this skill for everyday file operations inside the user's sandboxed workspace (`~/.rdxclaw/workspace`).

## Tools & Safety Rules
- **Browse:** `list_dir` and `file_search` to locate files quickly.
- **Inspect:** `read_file` and `grep_search` (zero-allocation regex search) without loading huge files unnecessarily.
- **Modify:** `write_file` for new files, `edit_file` for surgical line-tolerant replacements, and `append_file` for logs/notes.
- **Sandbox Guarantee:** Never attempt path traversal (`../`) or symlink escapes outside the workspace; inform the user if a requested path is outside the allowed directory.
