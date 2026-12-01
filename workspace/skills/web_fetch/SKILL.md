---
name: web_fetch
description: Search the web and extract clean HTML-to-Markdown content from articles, docs, and web pages using built-in web_search and web_fetch tools.
---

# Web Fetch & Search

Use this skill whenever the user asks to look up current information, verify facts online, or read and summarize a web URL.

## Workflow
1. **Search first** when the user asks an open question without a URL: call `web_search` with a concise, targeted query.
2. **Fetch primary pages** via `web_fetch` to extract clean Markdown text from the top result URLs.
3. **Synthesize concisely** with inline links `[Title](URL)` pointing directly to the fetched sources.
4. Never fabricate URLs or extrapolate figures that were not present in the fetched content.
