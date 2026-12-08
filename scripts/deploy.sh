#!/bin/bash
set -e

APP_NAME="rdxclaw"
INSTALL_DIR="$HOME"
BINARY_PATH="$INSTALL_DIR/$APP_NAME"
BINARY_BAK="$BINARY_PATH.bak"
LOG_FILE="$INSTALL_DIR/$APP_NAME.log"
SERVICE_NAME="$APP_NAME.service"
SERVICE_PATH="/etc/systemd/system/$SERVICE_NAME"
CONFIG_DIR="$HOME/.rdxclaw"
ENV_FILE="$CONFIG_DIR/env"
ENV_BAK="$CONFIG_DIR/env.bak"
PORT="${RDXCLAW_PORT:-8080}"

echo "🚀 Starting Deployment for $APP_NAME"

# ─── 1. Back Up Current Working Binary & Env File ────────────────────────────
mkdir -p "$CONFIG_DIR"
HAD_PREV_BINARY=false
if [ -f "$BINARY_PATH" ]; then
    cp -p "$BINARY_PATH" "$BINARY_BAK"
    HAD_PREV_BINARY=true
    echo "💾 Backed up previous binary to $BINARY_BAK"
fi

# If CI already created env.bak before overwriting env, preserve it; otherwise back up now.
if [ -f "$ENV_FILE" ] && [ ! -f "$ENV_BAK" ]; then
    cp -p "$ENV_FILE" "$ENV_BAK"
    echo "💾 Backed up previous env file to $ENV_BAK"
fi

# ─── 2. Prepare New Binary (atomic mv avoids ETXTBSY "Text file busy") ─────────
if [ -f "/tmp/build/$APP_NAME-linux-amd64" ]; then
    echo "📦 Moving binary from /tmp/build..."
    mv -f "/tmp/build/$APP_NAME-linux-amd64" "$BINARY_PATH"
elif [ -f "/tmp/$APP_NAME-linux-amd64" ]; then
    echo "📦 Moving binary from /tmp..."
    mv -f "/tmp/$APP_NAME-linux-amd64" "$BINARY_PATH"
elif [ -f "/tmp/$APP_NAME" ]; then
    echo "📦 Moving binary from /tmp..."
    mv -f "/tmp/$APP_NAME" "$BINARY_PATH"
else
    echo "❌ No binary found in /tmp or /tmp/build"
    exit 1
fi
chmod +x "$BINARY_PATH"
echo "✅ Binary installed to $BINARY_PATH"

# ─── 3. Config Check & Auth Key Resolution ───────────────────────────────────
if [ ! -f "$CONFIG_DIR/config.json" ]; then
    echo "⚠️  No config.json found in $CONFIG_DIR"
    echo "Initializing default config..."
    "$BINARY_PATH" onboard --non-interactive <<< "3" || true
fi

# Resolve RDXCLAW_SERVER_API_KEY for authenticated smoke tests
AUTH_KEY="${RDXCLAW_SERVER_API_KEY:-}"
if [ -z "$AUTH_KEY" ] && [ -f "$ENV_FILE" ]; then
    AUTH_KEY=$(grep -E '^RDXCLAW_SERVER_API_KEY=' "$ENV_FILE" | tail -n 1 | cut -d'=' -f2- | sed 's/^["'\'']//; s/["'\'']$//')
fi
if [ -z "$AUTH_KEY" ] && [ -f "$ENV_FILE" ]; then
    AUTH_KEY=$(grep -E '^RDXCLAW_API_KEY=' "$ENV_FILE" | tail -n 1 | cut -d'=' -f2- | sed 's/^["'\'']//; s/["'\'']$//')
fi

# ─── 4. Service Management ───────────────────────────────────────────────────
use_systemd() {
    command -v systemctl >/dev/null 2>&1 || return 1
    systemctl --version >/dev/null 2>&1 || return 1

    if [ "$EUID" -eq 0 ]; then
        return 0
    fi

    if sudo -n systemctl status >/dev/null 2>&1; then
        return 0
    fi

    return 1
}

write_service_file() {
    local content="[Unit]
Description=RDxClaw Agent Service
After=network.target

[Service]
Type=simple
User=$USER
WorkingDirectory=$HOME
EnvironmentFile=-$HOME/.rdxclaw/env
ExecStart=$BINARY_PATH server --port $PORT
Restart=always
RestartSec=5
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target"

    if [ "$EUID" -eq 0 ]; then
        echo "$content" > "$SERVICE_PATH"
    else
        echo "$content" | sudo tee "$SERVICE_PATH" > /dev/null
    fi
}

run_systemctl() {
    if [ "$EUID" -eq 0 ]; then
        systemctl "$@"
    else
        sudo systemctl "$@"
    fi
}

print_recent_logs() {
    if [ "$USING_SYSTEMD" = true ]; then
        echo "--- Last 30 lines of journalctl -u $SERVICE_NAME ---"
        if [ "$EUID" -eq 0 ]; then
            journalctl -u "$SERVICE_NAME" --no-pager -n 30 || true
        else
            sudo journalctl -u "$SERVICE_NAME" --no-pager -n 30 || true
        fi
    else
        echo "--- Last 30 lines of log ($LOG_FILE) ---"
        tail -n 30 "$LOG_FILE" 2>/dev/null || true
    fi
}

stop_service() {
    if [ "$USING_SYSTEMD" = true ]; then
        run_systemctl stop "$SERVICE_NAME" || true
    else
        OLD_PID=$(pgrep -f "$APP_NAME server" 2>/dev/null || echo "")
        if [ -n "$OLD_PID" ]; then
            kill -TERM "$OLD_PID" 2>/dev/null || true
            sleep 2
            kill -9 "$OLD_PID" 2>/dev/null || true
        fi
    fi
}

restart_service() {
    if [ "$USING_SYSTEMD" = true ]; then
        run_systemctl restart "$SERVICE_NAME"
    else
        stop_service
        nohup "$BINARY_PATH" server --port "$PORT" > "$LOG_FILE" 2>&1 &
    fi
}

rollback() {
    local reason="$1"
    echo "❌ Post-deploy smoke test failed: $reason"

    # Capture logs from the failing deployment BEFORE stopping/restarting
    print_recent_logs

    echo "⏪ Initiating automatic atomic rollback..."
    stop_service

    if [ "$HAD_PREV_BINARY" = true ] && [ -f "$BINARY_BAK" ]; then
        # Copy to temp file and atomically mv -f into place to avoid ETXTBSY ("Text file busy")
        local restore_tmp="${BINARY_PATH}.restore.$$"
        cp -p "$BINARY_BAK" "$restore_tmp"
        chmod +x "$restore_tmp"
        mv -f "$restore_tmp" "$BINARY_PATH"
        echo "⏪ Restored previous binary from $BINARY_BAK"
    else
        echo "⚠️  No previous binary backup found at $BINARY_BAK"
    fi

    if [ -f "$ENV_BAK" ]; then
        local env_tmp="${ENV_FILE}.restore.$$"
        cp -p "$ENV_BAK" "$env_tmp"
        chmod 600 "$env_tmp"
        mv -f "$env_tmp" "$ENV_FILE"
        echo "⏪ Restored previous env file from $ENV_BAK"
    fi

    echo "🔄 Restarting $SERVICE_NAME with restored release..."
    restart_service || true
    sleep 2
    print_recent_logs

    exit 1
}

if use_systemd; then
    USING_SYSTEMD=true
    echo "⚙️  Setting up systemd service..."
    write_service_file
    run_systemctl daemon-reload
    run_systemctl enable "$SERVICE_NAME"

    # Restart cleanly when env file changed so systemd reloads EnvironmentFile;
    # otherwise use graceful SIGUSR2 binary handoff.
    ENV_CHANGED=false
    if [ -f "$ENV_FILE" ] && [ -f "$ENV_BAK" ] && ! cmp -s "$ENV_FILE" "$ENV_BAK"; then
        ENV_CHANGED=true
    fi

    PID=$(run_systemctl show -p MainPID --value "$SERVICE_NAME" 2>/dev/null || echo "0")
    if [ "$ENV_CHANGED" = true ]; then
        echo "🔄 Environment file changed — restarting $SERVICE_NAME to reload secrets..."
        run_systemctl restart "$SERVICE_NAME"
    elif [ -n "$PID" ] && [ "$PID" != "0" ]; then
        echo "🔄 Sending graceful upgrade signal (SIGUSR2) to PID $PID..."
        kill -USR2 "$PID" 2>/dev/null || true

        echo "⏳ Waiting for binary handoff..."
        MAX_HANDOFF_WAIT=15
        HANDOFF_COUNT=0
        while [ $HANDOFF_COUNT -lt $MAX_HANDOFF_WAIT ]; do
            NEW_PID=$(run_systemctl show -p MainPID --value "$SERVICE_NAME" 2>/dev/null || echo "0")
            if [ "$NEW_PID" != "$PID" ] && [ "$NEW_PID" != "0" ]; then
                echo "✅ Binary handoff complete (old PID: $PID → new PID: $NEW_PID)"
                break
            fi
            HANDOFF_COUNT=$((HANDOFF_COUNT+1))
            sleep 1
        done

        if [ $HANDOFF_COUNT -ge $MAX_HANDOFF_WAIT ]; then
            echo "⚠️  Handoff timeout — falling back to restart"
            run_systemctl restart "$SERVICE_NAME"
        fi
    else
        echo "⚠️  No running process found — starting fresh"
        run_systemctl start "$SERVICE_NAME"
    fi
    echo "✅ systemd service $SERVICE_NAME updated"
else
    USING_SYSTEMD=false
    echo "⚠️  Systemd unavailable or no sudo access — falling back to nohup..."
    OLD_PID=$(pgrep -f "$APP_NAME server" 2>/dev/null || echo "")
    if [ -n "$OLD_PID" ]; then
        echo "🔄 Sending graceful upgrade signal (SIGUSR2) to PID $OLD_PID..."
        kill -USR2 "$OLD_PID" 2>/dev/null || true
        sleep 5
        if kill -0 "$OLD_PID" 2>/dev/null; then
            echo "⚠️  Old process still running — force killing"
            kill -9 "$OLD_PID" 2>/dev/null || true
            sleep 1
        fi
    fi
    nohup "$BINARY_PATH" server --port "$PORT" > "$LOG_FILE" 2>&1 &
    NOHUP_PID=$!
    echo "✅ Process started in background (PID: $NOHUP_PID)"
fi

# ─── 5. Status Check ─────────────────────────────────────────────────────────
echo "📊 Status Check:"
sleep 2

if [ "$USING_SYSTEMD" = true ]; then
    run_systemctl status "$SERVICE_NAME" --no-pager || true
else
    ps aux | grep "$APP_NAME server" | grep -v grep || echo "⚠️  Process not found in ps"
fi

# ─── 6. Post-Deploy Smoke Tests (with Automatic Rollback) ────────────────────
AUTH_HEADER=()
if [ -n "$AUTH_KEY" ]; then
    AUTH_HEADER=(-H "Authorization: Bearer $AUTH_KEY")
fi

# Smoke Test 1: Authenticated GET /v1/status
echo "🔍 [Smoke 1/3] Checking GET /v1/status on port $PORT..."
MAX_RETRIES=6
RETRY_COUNT=0
STATUS_OK=false
LAST_STATUS_CODE="000"
LAST_STATUS_ERR=""
while [ $RETRY_COUNT -lt $MAX_RETRIES ]; do
    STATUS_EXIT=0
    STATUS_CODE=$(curl -sS -o /tmp/rdx_status.json -w "%{http_code}" --max-time 10 "${AUTH_HEADER[@]}" "http://localhost:$PORT/v1/status" 2>/tmp/rdx_status.err) || STATUS_EXIT=$?
    LAST_STATUS_CODE="${STATUS_CODE:-000}"
    LAST_STATUS_ERR=$(cat /tmp/rdx_status.err 2>/dev/null || true)
    if [ "$STATUS_EXIT" -eq 0 ] && [ "$LAST_STATUS_CODE" = "200" ] && grep -q '"status":"ok"' /tmp/rdx_status.json 2>/dev/null; then
        STATUS_OK=true
        echo "✅ [Smoke 1/3] /v1/status returned HTTP 200 (status=ok)"
        break
    fi
    RETRY_COUNT=$((RETRY_COUNT+1))
    echo "⏳ Waiting for service to initialize... ($RETRY_COUNT/$MAX_RETRIES, HTTP $LAST_STATUS_CODE, curl_exit=$STATUS_EXIT${LAST_STATUS_ERR:+, err=$LAST_STATUS_ERR})"
    sleep 5
done
rm -f /tmp/rdx_status.json /tmp/rdx_status.err

if [ "$STATUS_OK" != true ]; then
    rollback "GET /v1/status did not return HTTP 200 ok after $MAX_RETRIES attempts (last HTTP $LAST_STATUS_CODE, err: $LAST_STATUS_ERR)"
fi

# Smoke Test 2: GET /v1/providers/routing reports >= 1 healthy endpoint
echo "🔍 [Smoke 2/3] Verifying GET /v1/providers/routing reports >= 1 healthy endpoint..."
ROUTING_EXIT=0
ROUTING_CODE=$(curl -sS -o /tmp/rdx_routing.json -w "%{http_code}" --max-time 10 "${AUTH_HEADER[@]}" "http://localhost:$PORT/v1/providers/routing" 2>/tmp/rdx_routing.err) || ROUTING_EXIT=$?
ROUTING_ERR=$(cat /tmp/rdx_routing.err 2>/dev/null || true)
rm -f /tmp/rdx_routing.err
if [ "$ROUTING_EXIT" -ne 0 ] || [ "$ROUTING_CODE" != "200" ]; then
    rm -f /tmp/rdx_routing.json
    rollback "GET /v1/providers/routing failed (HTTP ${ROUTING_CODE:-000}, curl_exit=$ROUTING_EXIT, err: $ROUTING_ERR)"
fi
if ! grep -Eq '"healthy_endpoints":[[:space:]]*[1-9]' /tmp/rdx_routing.json; then
    ROUTING_BODY=$(cat /tmp/rdx_routing.json)
    rm -f /tmp/rdx_routing.json
    rollback "GET /v1/providers/routing reported 0 healthy endpoints: $ROUTING_BODY"
fi
rm -f /tmp/rdx_routing.json
echo "✅ [Smoke 2/3] Provider routing pool has >= 1 healthy endpoint"

# Smoke Test 3: End-to-end lightweight prompt through POST /v1/chat/completions
echo "🔍 [Smoke 3/3] Running end-to-end agent prompt via POST /v1/chat/completions (timeout 60s)..."
CHAT_PAYLOAD='{"messages":[{"role":"user","content":"Reply with OK"}],"stream":false,"session_key":"deploy-smoke-test"}'
CHAT_EXIT=0
CHAT_CODE=$(curl -sS -o /tmp/rdx_chat.json -w "%{http_code}" --max-time 60 \
    -X POST \
    -H "Content-Type: application/json" \
    "${AUTH_HEADER[@]}" \
    -d "$CHAT_PAYLOAD" \
    "http://localhost:$PORT/v1/chat/completions" 2>/tmp/rdx_chat.err) || CHAT_EXIT=$?
CHAT_ERR=$(cat /tmp/rdx_chat.err 2>/dev/null || true)
rm -f /tmp/rdx_chat.err

if [ "$CHAT_EXIT" -ne 0 ] || [ "$CHAT_CODE" != "200" ]; then
    CHAT_BODY=$(head -c 300 /tmp/rdx_chat.json 2>/dev/null || true)
    rm -f /tmp/rdx_chat.json
    rollback "POST /v1/chat/completions failed (HTTP ${CHAT_CODE:-000}, curl_exit=$CHAT_EXIT, curl_err='$CHAT_ERR', body='$CHAT_BODY')"
fi

# Verify non-empty assistant content in response
if ! grep -Eq '"content":[[:space:]]*"[^"]+"' /tmp/rdx_chat.json; then
    CHAT_BODY=$(head -c 300 /tmp/rdx_chat.json 2>/dev/null || true)
    rm -f /tmp/rdx_chat.json
    rollback "POST /v1/chat/completions returned empty content: $CHAT_BODY"
fi
rm -f /tmp/rdx_chat.json
echo "✅ [Smoke 3/3] End-to-end agent prompt succeeded (HTTP 200, non-empty response)"

echo "🎉 Deployment verified cleanly!"
exit 0