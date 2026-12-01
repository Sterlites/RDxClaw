#!/usr/bin/env bash
# RDxClaw One-Line Installer for Linux & macOS
# Usage: curl -fsSL https://raw.githubusercontent.com/Sterlites/RDxClaw/main/scripts/install.sh | bash
set -euo pipefail

REPO="Sterlites/RDxClaw"
INSTALL_DIR="${RDXCLAW_INSTALL_DIR:-$HOME/.local/bin}"
BIN_NAME="rdxclaw"

info()  { printf "\033[1;32m[RDxClaw]\033[0m %s\n" "$*"; }
warn()  { printf "\033[1;33m[RDxClaw]\033[0m %s\n" "$*"; }
error() { printf "\033[1;31m[RDxClaw]\033[0m %s\n" "$*" >&2; exit 1; }

# 1. Detect OS and Architecture
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  linux)  PLATFORM="linux" ;;
  darwin) PLATFORM="darwin" ;;
  *)      error "Unsupported OS: $OS. Use scripts/install.ps1 on Windows." ;;
esac

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64)   ARCH="amd64" ;;
  aarch64|arm64)  ARCH="arm64" ;;
  *)              error "Unsupported architecture: $ARCH_RAW" ;;
esac

mkdir -p "$INSTALL_DIR"
TARGET="$INSTALL_DIR/$BIN_NAME"
ASSET_NAME="${BIN_NAME}-${PLATFORM}-${ARCH}"

info "Detected platform: ${PLATFORM}/${ARCH}"

# 2. Try downloading latest pre-built GitHub release binary
DOWNLOAD_URL="https://github.com/${REPO}/releases/latest/download/${ASSET_NAME}"
info "Checking latest GitHub release (${ASSET_NAME})..."

DOWNLOADED=0
if command -v curl >/dev/null 2>&1; then
  if curl -fsSL "$DOWNLOAD_URL" -o "$TARGET.tmp" 2>/dev/null; then
    mv "$TARGET.tmp" "$TARGET"
    chmod +x "$TARGET"
    DOWNLOADED=1
    info "Downloaded pre-built binary to $TARGET"
  else
    rm -f "$TARGET.tmp"
  fi
elif command -v wget >/dev/null 2>&1; then
  if wget -qO "$TARGET.tmp" "$DOWNLOAD_URL" 2>/dev/null; then
    mv "$TARGET.tmp" "$TARGET"
    chmod +x "$TARGET"
    DOWNLOADED=1
    info "Downloaded pre-built binary to $TARGET"
  else
    rm -f "$TARGET.tmp"
  fi
fi

# 3. Fallback: build from source if Go is installed
if [ "$DOWNLOADED" -eq 0 ]; then
  warn "Pre-built release binary not available for ${PLATFORM}/${ARCH}; checking for Go toolchain..."
  if ! command -v go >/dev/null 2>&1; then
    error "No release binary found and Go is not installed. Install Go 1.25+ from https://go.dev/dl/ and re-run."
  fi
  if ! command -v git >/dev/null 2>&1; then
    error "git is required to build from source."
  fi

  TMP_SRC="$(mktemp -d)"
  trap 'rm -rf "$TMP_SRC"' EXIT
  info "Cloning ${REPO} and building from source..."
  git clone --depth 1 "https://github.com/${REPO}.git" "$TMP_SRC/RDxClaw"
  (
    cd "$TMP_SRC/RDxClaw"
    go generate ./...
    CGO_ENABLED=0 go build -ldflags "-s -w" -o "$TARGET" ./cmd/rdxclaw
  )
  chmod +x "$TARGET"
  info "Built and installed binary to $TARGET"
fi

# 4. Ensure INSTALL_DIR is on PATH
add_path_line="export PATH=\"\$PATH:${INSTALL_DIR}\""
case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    SHELL_RC=""
    if [ -n "${ZSH_VERSION:-}" ] || [ "${SHELL:-}" = "/bin/zsh" ] || [ "${SHELL:-}" = "/usr/bin/zsh" ]; then
      SHELL_RC="$HOME/.zshrc"
    elif [ -f "$HOME/.bashrc" ]; then
      SHELL_RC="$HOME/.bashrc"
    elif [ -f "$HOME/.profile" ]; then
      SHELL_RC="$HOME/.profile"
    fi

    if [ -n "$SHELL_RC" ]; then
      if ! grep -Fq "$INSTALL_DIR" "$SHELL_RC" 2>/dev/null; then
        printf "\n# Added by RDxClaw installer\n%s\n" "$add_path_line" >> "$SHELL_RC"
        info "Added ${INSTALL_DIR} to ${SHELL_RC}"
      fi
    fi
    export PATH="$PATH:$INSTALL_DIR"
    ;;
esac

info "Installed: $("$TARGET" version 2>/dev/null || echo "$TARGET")"

# 5. Launch interactive onboarding wizard if running in an interactive terminal
if [ "${RDXCLAW_SKIP_ONBOARD:-0}" != "1" ] && [ -t 0 ] && [ -t 1 ]; then
  info "Launching interactive onboarding wizard..."
  exec "$TARGET" onboard
else
  info "Run 'rdxclaw onboard' to complete setup!"
fi
