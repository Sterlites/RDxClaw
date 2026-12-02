# Contributing to RDxClaw

Thank you for helping build the fastest, lightest autonomous AI agent framework in Go! Whether you are fixing a bug, adding a new Skill App, improving Mission Control, or optimizing allocations, your contribution is welcome.

---

## 2-Minute Local Setup

```bash
git clone https://github.com/Sterlites/RDxClaw.git
cd RDxClaw
make build
go test -race ./...
```

---

## High-Impact Ways to Contribute

1. **Submit a Skill App (`workspace/skills/<name>/SKILL.md`):**
   - Skills are portable Markdown playbooks. Add a folder under `workspace/skills/`, include YAML frontmatter (`name`, `description`), and open a PR!
2. **Optimize Latency or Allocations:**
   - RDxClaw targets **<10 MB RAM**, **<1s boot**, and **pure Go (`CGO_ENABLED=0`)**. Run `go test -bench=. -benchmem ./pkg/...` before and after your change and include the numbers in your PR.
3. **Improve Messaging Adapters & Tools:**
   - Enhance Telegram, WhatsApp, Discord, Slack, LINE, or add new sandboxed tools in `pkg/tools/`.
4. **Polish Mission Control UI:**
   - Pure Vanilla HTML/CSS/JS inside `pkg/api/web/` — zero npm/bundler bloat, theme-aware (`Matrix`, `Zion`, `Neuromancer`), and 100% XSS-escaped.

---

## Engineering Standards & PR Checklist

Before opening a Pull Request:
- [ ] **Pure Go (`CGO_ENABLED=0`):** No CGO bindings or heavy third-party dependencies.
- [ ] **Formatted:** Run `gofmt -s -w .` (or `make fmt`).
- [ ] **Static Analysis:** `go vet ./...` passes with 0 warnings.
- [ ] **Race-Free Tests:** `go test -race -count=1 ./...` passes 100%.
- [ ] **Cache & Security Invariants:** Keep Tier 1 & Tier 2 prompt prefixes immutable, enforce workspace sandboxing (`validatePath` / `validateWorkspacePath`), and escape all DOM injections in Mission Control.
- [ ] **Conventional Commits:** Use `feat(...)`, `fix(...)`, `perf(...)`, `docs(...)`, or `test(...)`.

Join the community on [Discord](https://discord.gg/R5Tu7p8SM2) if you want feedback on an idea before coding!
