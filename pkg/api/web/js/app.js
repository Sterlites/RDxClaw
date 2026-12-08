const API_BASE = '/v1';
let API_KEY = localStorage.getItem('RDXCLAW_API_KEY') || '';

function setApiKey(key) {
  API_KEY = key;
  localStorage.setItem('RDXCLAW_API_KEY', key);
  document.getElementById('authOverlay').classList.remove('active');
  loadStatus();
}

function showAuth(isManual = false) {
  const overlay = document.getElementById('authOverlay');
  const title = document.getElementById('authTitle');
  const desc = document.getElementById('authDesc');
  const closeBtn = document.getElementById('closeAuthBtn');
  const submitBtn = document.getElementById('saveKeyBtn');
  const input = document.getElementById('apiKeyInput');

  if (isManual) {
    title.innerText = 'UPLINK_CONFIG';
    title.dataset.text = 'UPLINK_CONFIG';
    desc.innerText = 'Modify API authentication settings for Mission Control.';
    closeBtn.style.display = 'block';
    submitBtn.innerText = 'SYNC_CREDENTIALS';
    input.value = API_KEY;
  } else {
    title.innerText = 'ACCESS_RESTRICTED';
    title.dataset.text = 'ACCESS_RESTRICTED';
    desc.innerText = 'Mission Control requires a valid API Key to establish uplink.';
    closeBtn.style.display = 'none';
    submitBtn.innerText = 'ESTABLISH_UPLINK';
  }

  overlay.classList.add('active');
}

// --- Matrix Rain Canvas ---
const canvas = document.getElementById('matrixCanvas');
const ctx = canvas.getContext('2d');

let width, height, columns;
const fontSize = 32; // Double size
const chars = 'ｱｲｳｴｵｶｷｸｹｺｻｼｽｾｿﾀﾁﾂﾃﾄﾅﾆﾇﾈﾉﾊﾋﾌﾍﾎﾏﾐﾑﾒﾓﾔﾕﾖﾗﾘﾙﾚﾛﾜﾝ1234567890ABCDEF'.split('');
let drops = [];

function initMatrix() {
  width = canvas.width = window.innerWidth;
  height = canvas.height = window.innerHeight;
  columns = Math.floor(width / fontSize);
  drops = [];
  for (let i = 0; i < columns; i++) {
    drops[i] = Math.random() * -100;
  }
}

function drawMatrix() {
  ctx.fillStyle = 'rgba(0, 0, 0, 0.1)'; // More persistent trail
  ctx.fillRect(0, 0, width, height);

  ctx.fillStyle = '#00ff41';
  ctx.font = fontSize + 'px "Share Tech Mono"';

  for (let i = 0; i < drops.length; i++) {
    const text = chars[Math.floor(Math.random() * chars.length)];
    
    // Depth effect: some characters are brighter and larger
    const isBright = Math.random() > 0.95;
    ctx.fillStyle = isBright ? '#39ff14' : '#00ff41';
    ctx.font = (isBright ? fontSize + 4 : fontSize) + 'px "Share Tech Mono"';
    if (isBright) ctx.shadowBlur = 15;
    
    ctx.fillText(text, i * fontSize, drops[i] * fontSize);
    ctx.shadowBlur = 0;

    if (drops[i] * fontSize > height && Math.random() > 0.975) {
      drops[i] = 0;
    }
    drops[i]++;
  }
}

let matrixInterval;
function startMatrix() {
  if (window.innerWidth < 768) return; // Performance on mobile
  initMatrix();
  matrixInterval = setInterval(drawMatrix, 50);
}

window.addEventListener('resize', initMatrix);

// --- Navigation State ---
document.querySelectorAll('.nav-item').forEach(el => {
  el.addEventListener('click', (e) => {
    document.querySelectorAll('.nav-item').forEach(n => n.classList.remove('active'));
    el.classList.add('active');
    
    document.querySelectorAll('.section').forEach(s => s.classList.remove('active'));
    const target = document.getElementById(el.dataset.target);
    target.classList.add('active');
    document.getElementById('pageTitle').innerText = el.querySelector('span').innerText;

    // Load data based on tab
    if (el.dataset.target === 'dashboard') loadStatus();
    if (el.dataset.target === 'swarm') loadAgents();
    if (el.dataset.target === 'skills') loadSkills();
    if (el.dataset.target === 'docs') loadFiles();
    if (el.dataset.target === 'reasoning') loadReasoningMemory();
    if (el.dataset.target === 'business') loadBusinessCenter();
    if (el.dataset.target === 'sessions') loadSessions();
  });
});

// --- Boot & Random Glitch ---
function triggerBoot() {
  setTimeout(() => {
    document.body.classList.remove('booting');
  }, 1000);
}

function randomGlitch() {
  const cards = document.querySelectorAll('.card');
  if (cards.length === 0) return;
  
  setInterval(() => {
    if (Math.random() > 0.8) {
      const card = cards[Math.floor(Math.random() * cards.length)];
      card.classList.add('glitch');
      setTimeout(() => card.classList.remove('glitch'), 150);
    }
  }, 5000 + Math.random() * 5000);
}

// Initialization
let eventSource;
document.addEventListener('DOMContentLoaded', () => {
  startMatrix();
  triggerBoot();
  randomGlitch();
  
  loadStatus(); // Initial paint
  loadChannelsStatus(); // Live Telegram/WhatsApp & pairing status
  loadProviderRouting(); // Live LLM provider routing & failover health
  loadChatSessions(); // Persisted multi-chat sessions
  initEventSource(); // Real-time uplink
  startLocalClock(); // Local clock ticker independent of SSE
  
  // Auth Event Listeners
  document.getElementById('saveKeyBtn').onclick = () => {
    const val = document.getElementById('apiKeyInput').value.trim();
    if (val) setApiKey(val);
  };
  
  document.getElementById('authBtn').onclick = () => showAuth(true);
  document.getElementById('closeAuthBtn').onclick = () => {
    document.getElementById('authOverlay').classList.remove('active');
  };

  // Failsafe: Check for interrupted sessions on boot
  setTimeout(checkRecovery, 2000);

  // Drawer Listeners
  const drawer = document.getElementById('terminalDrawer');
  const drawerToggle = document.getElementById('drawerToggle');
  const closeDrawerBtn = document.getElementById('closeDrawerBtn');
  
  if (drawerToggle) {
    drawerToggle.onclick = () => {
        drawer.classList.add('active');
        drawerToggle.classList.add('hidden');
        document.getElementById('drawerInput').focus();
    };
  }

  if (closeDrawerBtn) {
    closeDrawerBtn.onclick = () => {
        drawer.classList.remove('active');
        drawerToggle.classList.remove('hidden');
    };
  }

  document.getElementById('drawerSendBtn').onclick = () => sendMessage('drawer');
  document.getElementById('drawerInput').onkeypress = (e) => {
    if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault();
        sendMessage('drawer');
    }
  };
});

function initEventSource() {
  if (eventSource) eventSource.close();
  
  const url = new URL(`${window.location.origin}${API_BASE}/events`);
  if (API_KEY) url.searchParams.set('api_key', API_KEY); // Or handle via cookie/header if possible
  
  eventSource = new EventSource(url.toString());
  
  eventSource.addEventListener('status', (e) => {
    try {
      const payload = JSON.parse(e.data);
      const data = payload.data;
      lastSseTime = Date.now();
      
      if (data.telemetry && data.telemetry.last_response) {
          renderPulse(data.telemetry.last_response.total_ms);
      }
      
      renderStatus(data);
      
      // Auto-refresh active tabs that depend on status
      const activeSection = document.querySelector('.section.active');
      if (activeSection && activeSection.id === 'swarm') loadAgents();
      if (activeSection && activeSection.id === 'sessions') loadSessions();
    } catch (err) {
      console.error("Failed to parse status event:", err);
    }
  });
  
  eventSource.addEventListener('APPROVAL_REQUIRED', (e) => {
    try {
      const payload = JSON.parse(e.data);
      const req = payload.data || {};
      const banner = document.getElementById('hitlAlertBanner');
      const txt = document.getElementById('hitlAlertText');
      if (banner && txt) {
        txt.textContent = `// APPROVAL_REQUIRED: ${req.tool_name || 'tool'} (${req.risk_level || 'high'}) — ${req.reason || ''}`;
        banner.style.display = 'flex';
      }
      showToast(`HITL APPROVAL REQUIRED: ${req.tool_name || 'action'}`, 'error');
      loadApprovals();
    } catch (err) { console.error(err); }
  });

  eventSource.addEventListener('APPROVAL_RESOLVED', () => { loadApprovals(); });
  eventSource.addEventListener('EPISODE_UPDATED', () => {
    const active = document.querySelector('.section.active');
    if (active && active.id === 'reasoning') loadReasoningMemory();
  });

  eventSource.addEventListener('PROVIDER_FAILOVER', (e) => {
    try {
      const payload = JSON.parse(e.data);
      const ev = payload.data || {};
      const fromId = ev.from_id || 'primary';
      const toId = ev.to_id || 'fallback';
      const reason = ev.reason || 'failover';
      showToast(`LLM FAILOVER: ${fromId} -> ${toId} (${reason})`, 'error');
      loadProviderRouting();
    } catch (err) {
      console.error("Failed to parse PROVIDER_FAILOVER event:", err);
    }
  });

  eventSource.addEventListener('TRIGGER_EVENT', (e) => {
    try {
      const payload = JSON.parse(e.data);
      const run = payload.data || {};
      const status = String(run.status || 'accepted');
      const tone = status === 'failed' ? 'error' : 'success';
      showToast(`HOOK ${run.trigger_id || 'event'}: ${status.toUpperCase()} (${run.session_key || ''})`, tone);
      const active = document.querySelector('.section.active');
      if (active && active.id === 'chat') loadChatSessions();
      if (active && active.id === 'sessions') loadSessions();
    } catch (err) {
      console.error("Failed to parse TRIGGER_EVENT:", err);
    }
  });

  eventSource.addEventListener('activity', (e) => {
    try {
      const payload = JSON.parse(e.data);
      addActivityItem(payload.data);
    } catch (err) {
      console.error("Failed to parse activity event:", err);
    }
  });

  eventSource.addEventListener('connected', (e) => {
    console.log("Mission Control Uplink Established:", JSON.parse(e.data));
    showToast('UPLINK_ESTABLISHED // SSE_CONNECTED', 'success');
  });

  eventSource.onerror = (err) => {
    console.warn("EventSource connection lost. Retrying...", err);
    showToast('UPLINK_LOST // RECONNECTING...', 'error');
  };
}

// --- Local Clock & Uptime Ticker ---
let serverUptimeBase = null; // The uptime string last received from server
let serverUptimeReceivedAt = null; // When we received it

function startLocalClock() {
  setInterval(() => {
    // Tick the system clock every second
    const clockEl = document.getElementById('systemClock');
    if (clockEl) {
      const now = new Date();
      const ms = now.getMilliseconds().toString().padStart(3, '0');
      clockEl.innerText = now.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' }) + ':' + ms;
    }

    // Interpolate uptime locally between SSE ticks
    if (serverUptimeBase && serverUptimeReceivedAt) {
      const elapsed = Math.floor((Date.now() - serverUptimeReceivedAt) / 1000);
      const baseSeconds = parseUptimeToSeconds(serverUptimeBase);
      const currentSeconds = baseSeconds + elapsed;
      const uptimeEl = document.getElementById('uptimeVal');
      if (uptimeEl) uptimeEl.innerHTML = `<span class="matrix-white">${formatSecondsToUptime(currentSeconds)}</span>`;
    }
  }, 200);
}

function parseUptimeToSeconds(str) {
  // Handles Go's time.Duration format like "1h2m3s", "5m30s", "45s"
  let total = 0;
  const h = str.match(/(\d+)h/);
  const m = str.match(/(\d+)m/);
  const s = str.match(/(\d+)s/);
  if (h) total += parseInt(h[1]) * 3600;
  if (m) total += parseInt(m[1]) * 60;
  if (s) total += parseInt(s[1]);
  return total;
}

function formatSecondsToUptime(sec) {
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return `${h}h${m}m${s}s`;
  if (m > 0) return `${m}m${s}s`;
  return `${s}s`;
}

// Visibility API
document.addEventListener('visibilitychange', () => {
  if (document.hidden) {
    clearInterval(matrixInterval);
  } else {
    initMatrix(); // Re-init in case canvas was resized while hidden
    matrixInterval = setInterval(drawMatrix, 50);
  }
});


const latencies = [];
const MAX_LATENCIES = 100;

function renderPulse(newLatency) {
    const canvas = document.getElementById('telemetryPulse');
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    const dpr = window.devicePixelRatio || 1;
    
    // Resize if needed
    const rect = canvas.parentElement.getBoundingClientRect();
    if (rect.width > 0 && (canvas.width !== rect.width * dpr || canvas.height !== rect.height * dpr)) {
        canvas.width = rect.width * dpr;
        canvas.height = rect.height * dpr;
        canvas.style.width = rect.width + 'px';
        canvas.style.height = rect.height + 'px';
    }

    // If offline (no data), simulate a subtle heartbeat
    const val = newLatency ?? (20 + Math.random() * 5);
    latencies.push(val);
    if (latencies.length > MAX_LATENCIES) latencies.shift();

    ctx.clearRect(0, 0, canvas.width, canvas.height);
    ctx.setTransform(1, 0, 0, 1, 0, 0); // Reset transform before scaling
    ctx.scale(dpr, dpr);
    
    const baseLine = rect.height - 10;
    const step = rect.width / (MAX_LATENCIES - 1);
    const maxVal = Math.max(...latencies, 500);

    // Draw background grid
    ctx.strokeStyle = 'rgba(0, 255, 65, 0.05)';
    ctx.lineWidth = 0.5;
    for(let i=0; i<rect.width; i+=40) {
        ctx.beginPath(); ctx.moveTo(i, 0); ctx.lineTo(i, rect.height); ctx.stroke();
    }

    ctx.beginPath();
    // Get color from CSS var if possible
    ctx.strokeStyle = getComputedStyle(document.body).getPropertyValue('--matrix-green').trim() || '#00ff41';
    ctx.lineWidth = 2;
    ctx.lineJoin = 'round';
    
    latencies.forEach((v, i) => {
        const x = i * step;
        const h = (v / maxVal) * (rect.height - 20);
        const y = baseLine - h;
        if (i === 0) ctx.moveTo(x, y);
        else ctx.lineTo(x, y);
    });
    ctx.stroke();

    // Fill under curve
    if (latencies.length > 1) {
        ctx.lineTo((latencies.length - 1) * step, baseLine);
        ctx.lineTo(0, baseLine);
        ctx.fillStyle = 'rgba(0, 255, 65, 0.05)';
        ctx.fill();
    }

    if (!newLatency) {
        ctx.fillStyle = 'rgba(255, 0, 65, 0.6)';
        ctx.font = '9px Share Tech Mono';
        ctx.fillText('WARNING: LINK_OFFLINE // RUNNING_SCAN_LOOP', 10, 15);
    }
    
    ctx.setTransform(1,0,0,1,0,0);
}

let lastSseTime = 0;

// Global pulse loop for when SSE is quiet
setInterval(() => {
    if (Date.now() - lastSseTime > 5000) renderPulse(null);
}, 200);

function showToast(message, type = 'info') {
    const container = document.getElementById('toastContainer');
    if (!container) return;

    const toast = document.createElement('div');
    toast.className = `toast ${type}`;
    toast.innerHTML = `
        <div class="toast-content">
            <span class="toast-icon">></span>
            <span class="toast-msg">${escapeHTML(String(message).toUpperCase())}</span>
        </div>
    `;

    container.appendChild(toast);
    setTimeout(() => {
        toast.classList.add('out');
        setTimeout(() => toast.remove(), 500);
    }, 4000);
}

// Override alert with toast
window.alert = (msg) => showToast(msg, 'error');

async function fetchJSON(endpoint, options = {}) {
  try {
    const headers = options.headers || {};
    if (API_KEY) {
      headers['Authorization'] = `Bearer ${API_KEY}`;
    }

    const res = await fetch(`${API_BASE}${endpoint}`, {
      ...options,
      headers: headers,
      cache: 'no-store'
    });

    if (res.status === 401) {
      showAuth();
      throw new Error("UNAUTHORIZED: API Key required.");
    }

    if (!res.ok) throw new Error(`HTTP error! status: ${res.status}`);
    return await res.json();
  } catch (err) {
    console.error(`Error fetching ${endpoint}:`, err);
    return null;
  }
}

async function loadStatus() {
  const data = await fetchJSON(`/status?session_key=${SESSION_ID}`);
  if (data) renderStatus(data);
}

function renderStatus(data) {
  if (data && data.routing) {
    renderProviderRouting(data.routing);
  }

  // Real-time Clock
  const clockEl = document.getElementById('systemClock');
  if (clockEl) {
    const now = new Date();
    const ms = now.getMilliseconds().toString().padStart(3, '0');
    clockEl.innerText = now.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' }) + ':' + ms;
  }

  // Numerical values with extra glow
  const updateVal = (id, val) => {
    const el = document.getElementById(id);
    if (el) el.innerHTML = `<span class="matrix-white">${escapeHTML(String(val))}</span>`;
  };

  const formatDuration = (ms) => {
    if (ms === undefined || ms === null) return '--';
    if (ms < 1000) return `${ms}ms`;
    return `${(ms / 1000).toFixed(2)}s`;
  };

  // Capture server uptime for local interpolation
  if (data.uptime) {
    serverUptimeBase = data.uptime;
    serverUptimeReceivedAt = Date.now();
  }
  updateVal('uptimeVal', data.uptime || '00:00:00');
  updateVal('versionVal', data.version || 'v1.0.0');
  
  const sidebarVer = document.getElementById('sidebarVersion');
  if (sidebarVer) sidebarVer.innerText = `ZION_OS // ${data.version || 'v2.0.0'}`;
  
  updateVal('modelVal', (data.agent?.model || 'CORE_BRAIN').split('/').pop());
  updateVal('agentsVal', data.active_agents || '0');
  updateVal('skillsVal', data.skills?.total || '0');

  const counter = document.getElementById('onlineCounter');
  if (counter) counter.innerText = data.active_agents || '0';
  
  if (data.system) {
    updateVal('memoryVal', data.system.memory_usage || '32MB');
    updateVal('goroutinesVal', data.system.goroutines || '12');
    updateVal('threadsVal', data.system.threads || '--');
    updateVal('heapVal', data.system.heap_objects ? (data.system.heap_objects / 1000).toFixed(1) + 'K' : '--');
    updateVal('loadVal', ((data.system.cpu_load || 0.4) * 100).toFixed(0) + '%');
  }

  if (data.workspace) {
    updateVal('filesVal', data.workspace.total_files || '0');
    updateVal('storageVal', data.workspace.size || '0 KB');
  }

  // Render Activity Feed
  if (data.recent_events && data.recent_events.length > 0) {
    const activityList = document.getElementById('activityList');
    if (activityList) {
      activityList.innerHTML = '';
      data.recent_events.forEach(ev => addActivityItem(ev, false));
    }
  }
  // Latency Telemetry
  if (data.telemetry) {
    const tel = data.telemetry;
    
    // Last Response
    if (tel.last_response) {
      updateVal('lastTotalLatency', formatDuration(tel.last_response.total_ms));
      updateVal('lastTurns', tel.last_response.iteration_count);
      updateVal('lastStartup', formatDuration(tel.last_response.startup_ms));
      updateVal('lastContext', formatDuration(tel.last_response.context_build_ms));
      updateVal('lastLLM', formatDuration(tel.last_response.llm_calls_ms));
      updateVal('lastTools', formatDuration(tel.last_response.tool_exec_ms));
      updateVal('lastPrep', formatDuration(tel.last_response.response_prepare_ms));
      updateVal('lastRecall', tel.last_response.episodic_recall_ms !== undefined ? `${Number(tel.last_response.episodic_recall_ms).toFixed(2)}ms` : '<1ms');
      updateVal('lastVerifier', tel.last_response.verifier_gate_ms !== undefined ? `${Number(tel.last_response.verifier_gate_ms).toFixed(2)}ms` : '<0.2ms');
      
      renderLatencyVisualizer(tel.last_response);
      renderPulse(tel.last_response.total_ms);
    }
    
    // Session Averages
    if (tel.session_averages && tel.session_averages.count > 0) {
      updateVal('sessTotalLatency', formatDuration(Math.round(tel.session_averages.total_ms)));
      updateVal('sessTurns', tel.session_averages.average_iterations.toFixed(1));
      updateVal('sessStartup', formatDuration(Math.round(tel.session_averages.startup_ms)));
      updateVal('sessContext', formatDuration(Math.round(tel.session_averages.context_build_ms)));
      updateVal('sessLLM', formatDuration(Math.round(tel.session_averages.llm_calls_ms)));
      updateVal('sessTools', formatDuration(Math.round(tel.session_averages.tool_exec_ms)));
      updateVal('sessPrep', formatDuration(Math.round(tel.session_averages.response_prepare_ms)));
    }
    
    // Global Averages
    if (tel.overall_averages && tel.overall_averages.count > 0) {
      updateVal('globalTotalLatency', formatDuration(Math.round(tel.overall_averages.total_ms)));
      updateVal('globalTurns', tel.overall_averages.average_iterations.toFixed(1));
      updateVal('globalStartup', formatDuration(Math.round(tel.overall_averages.startup_ms)));
      updateVal('globalContext', formatDuration(Math.round(tel.overall_averages.context_build_ms)));
      updateVal('globalLLM', formatDuration(Math.round(tel.overall_averages.llm_calls_ms)));
      updateVal('globalTools', formatDuration(Math.round(tel.overall_averages.tool_exec_ms)));
      updateVal('globalPrep', formatDuration(Math.round(tel.overall_averages.response_prepare_ms)));
    }
  }
}

function addActivityItem(ev, prepend = true) {
  const activityList = document.getElementById('activityList');
  if (!activityList) return;

  // Remove empty state if present
  const empty = activityList.querySelector('.empty-state');
  if (empty) empty.remove();

  const item = document.createElement('div');
  const safeType = String(ev.type || 'info').toLowerCase().replace(/[^a-z0-9_-]/g, '');
  const safeSourceClass = String(ev.source || 'system').toLowerCase().replace(/[^a-z0-9_-]/g, '');
  const statusClass = `event-${safeType}`;
  item.className = `activity-item ${statusClass}`;
  
  const time = new Date(ev.timestamp || Date.now()).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  
  item.innerHTML = `
    <div class="activity-icon icon-${safeSourceClass}">//</div>
    <div class="activity-content">
      <div class="activity-meta">
        <span class="activity-source">[ ${escapeHTML(String(ev.source || 'SYSTEM'))} ]</span>
        <span class="activity-time">${escapeHTML(time)}</span>
      </div>
      <div class="activity-msg">${escapeHTML(String(ev.message || ''))}</div>
    </div>
  `;

  if (prepend && activityList.firstChild) {
    activityList.insertBefore(item, activityList.firstChild);
    // Keep only last 50
    if (activityList.children.length > 50) {
      activityList.lastChild.remove();
    }
  } else {
    activityList.appendChild(item);
  }
}

function renderLatencyVisualizer(stats) {
    const container = document.getElementById('latencyVisualizer');
    if (!container) return;
    container.innerHTML = '';
    
    const total = Math.max(stats.total_ms, 1);
    const pStartup = (stats.startup_ms / total) * 100;
    const pContext = (stats.context_build_ms / total) * 100;
    const pLLM = (stats.llm_calls_ms / total) * 100;
    const pTools = (stats.tool_exec_ms / total) * 100;
    const pPrep = (stats.response_prepare_ms / total) * 100;
    
    const addSegment = (p, label, colorClass) => {
        if (p <= 0.1) return; // Ignore tiny segments
        const bar = document.createElement('div');
        bar.className = `bar-segment ${colorClass}`;
        bar.style.width = `${p}%`;
        bar.dataset.label = label;
        container.appendChild(bar);
    };

    addSegment(pStartup, `START: ${stats.startup_ms}ms`, 'bar-startup');
    addSegment(pContext, `CTX: ${stats.context_build_ms}ms`, 'bar-context');
    addSegment(pLLM, `LLM: ${stats.llm_calls_ms}ms`, 'bar-llm');
    addSegment(pTools, `TOOLS: ${stats.tool_exec_ms}ms`, 'bar-tools');
    addSegment(pPrep, `PREP: ${stats.response_prepare_ms}ms`, 'bar-prep');
}


function renderLoadingBar(percent) {
  const blocks = Math.round(percent / 10);
  const empty = 10 - blocks;
  return '█'.repeat(blocks) + '░'.repeat(empty);
}

async function loadAgents() {
  const data = await fetchJSON('/agents');
  const tbody = document.getElementById('agentsTableBody');
  tbody.innerHTML = '';
  
  if (!data || !data.agents || data.agents.length === 0) {
    tbody.innerHTML = `<tr><td colspan="5" class="empty-state">No swarm agents are currently active.</td></tr>`;
    return;
  }

  data.agents.forEach(agent => {
    const tr = document.createElement('tr');
    const id = agent.id || agent.ID || 'unknown';
    const task = agent.task || agent.Task || 'Idle';
    const status = (agent.status || agent.Status || 'Running').toUpperCase();
    const created = agent.created || agent.Created || Date.now();
    
    // Matrix style ID
    const displayId = `[AG-${id.substring(0,4).toUpperCase()}]`;
    const isRunning = status === 'RUNNING' || status === 'ACTIVE';
    
    const isPrimary = agent.is_primary || agent.IsPrimary || false;
    
    tr.innerHTML = `
      <td><span class="agent-id">${escapeHTML(displayId)}</span></td>
      <td><span class="${isRunning ? 'typing' : ''}">${escapeHTML(String(task))}</span></td>
      <td>
        <div style="font-size: 0.7rem; color: var(--matrix-dim); margin-bottom: 4px;">
          ${renderLoadingBar(isRunning ? 100 : 0)} ${escapeHTML(String(status))}
        </div>
      </td>
      <td>${Math.round((Date.now() - created)/60000)} MINS</td>
      <td class="agent-action-cell"></td>
    `;
    const actionCell = tr.querySelector('.agent-action-cell');
    const btn = document.createElement('button');
    if (isPrimary) {
      btn.className = 'primary disabled';
      btn.disabled = true;
      btn.textContent = 'CORE';
    } else {
      btn.className = 'danger';
      btn.textContent = 'TERMINATE';
      btn.addEventListener('click', () => killAgent(id));
    }
    actionCell.appendChild(btn);
    tbody.appendChild(tr);
  });
}


async function killAgent(id) {
  if (!confirm(`Are you sure you want to terminate agent ${id}?`)) return;
  await fetchJSON(`/agents/${id}`, { method: 'DELETE' });
  loadAgents();
}

async function loadSkills() {
  const data = await fetchJSON('/skills');
  const tbody = document.getElementById('skillsTableBody');
  tbody.innerHTML = '';
  
  if (!data || !data.skills || data.skills.length === 0) {
    tbody.innerHTML = `<tr><td colspan="4" class="empty-state">No builtin skills found.</td></tr>`;
    return;
  }

  data.skills.forEach(skill => {
    const tr = document.createElement('tr');
    // Handle both lowercase (from JSON tags) and uppercase (Go field names)
    const name = skill.name || skill.Name || 'undefined';
    const desc = skill.description || skill.Description || 'undefined';
    const source = skill.source || skill.Source || 'undefined';
    const caps = skill.capabilities || skill.Capabilities || 'None';
    const inv = skill.invocations || 0;
    const fitBadge = inv > 0
      ? `<div style="margin-top:4px; font-size:0.75rem; color:var(--matrix-lime);">FITNESS: ${Number(skill.fitness_score || 0).toFixed(0)}% · ${inv} runs · ${Number(skill.avg_latency_ms || 0).toFixed(0)}ms</div>`
      : '';

    tr.innerHTML = `
      <td><strong>${escapeHTML(String(name))}</strong><div class="skill-desc">${escapeHTML(String(desc))}</div>${fitBadge}</td>
      <td><span class="badge badge-info">${escapeHTML(String(source))}</span></td>
      <td>${escapeHTML(String(caps))}</td>
      <td class="skill-action-cell"></td>
    `;
    const skillBtn = document.createElement('button');
    skillBtn.textContent = 'Run Test';
    skillBtn.addEventListener('click', () => executeSkill(name));
    tr.querySelector('.skill-action-cell').appendChild(skillBtn);
    tbody.appendChild(tr);
  });
}

async function executeSkill(skillName) {
  const input = prompt(`Enter test payload for ${skillName}:`, "Ping");
  if (!input) return;

  const loader = document.getElementById('chatLoader');
  if (loader) loader.classList.add('active');

  try {
    const headers = { 'Content-Type': 'application/json' };
    if (API_KEY) headers['Authorization'] = `Bearer ${API_KEY}`;

    const res = await fetch(`${API_BASE}/skills/${skillName}/execute`, {
      method: 'POST',
      headers: headers,
      body: JSON.stringify({ 
        input: input,
        session_key: SESSION_ID
      })
    });

    if (res.status === 401) {
      showAuth();
      return;
    }
    const data = await res.json();
    
    // Use correct casing from Go JSON tags
    const resultText = data.result || data.error || "Skill returned empty response";
    
    // Integrate with Chat Terminal for comprehensive visibility
    chatMessages.push({ role: 'user', content: `[Manual Skill Test: ${skillName}]\nInput: ${input}`, timestamp: new Date() });
    chatMessages.push({ role: 'assistant', content: resultText, timestamp: new Date(), telemetry: data.duration });
    renderChat();

    // Still show alert if user isn't looking at the chat
    const activeSection = document.querySelector('.section.active').id;
    if (activeSection !== 'chat') {
      alert(`Skill Execution: ${skillName}\n\n${resultText}`);
    }

  } catch (err) {
    console.error("Skill execution error:", err);
    alert("Skill execution failed. See console for details.");
  } finally {
    if (loader) loader.classList.remove('active');
    loadStatus(); // Instant refresh of activity feed
  }
}

const treeFolderStates = {};

async function loadFiles() {
  const data = await fetchJSON('/files');
  const fileList = document.getElementById('fileList');
  if (!data || !data.files) {
    fileList.innerHTML = '<li class="file-item">Failed to load files</li>';
    return;
  }

  // Preserve active selection if possible
  const activePath = document.querySelector('.tree-item.active')?.dataset.path;
  
  fileList.innerHTML = '';
  
  // Build Nested Tree Structure
  const root = { name: 'root', type: 'folder', children: {}, open: true };
  
  data.files.forEach(file => {
    const parts = file.rel_path.split(/[\\\/]/);
    let current = root;
    let currentPath = '';
    
    parts.forEach((part, index) => {
      currentPath = currentPath ? currentPath + '/' + part : part;
      const isLast = index === parts.length - 1;
      if (isLast) {
        current.children[part] = { ...file, type: 'file', name: part };
      } else {
        if (!current.children[part]) {
          let initialOpen = treeFolderStates[currentPath] !== undefined ? treeFolderStates[currentPath] : false;
          current.children[part] = { name: part, type: 'folder', children: {}, open: initialOpen, path: currentPath };
        }
        current = current.children[part];
      }
    });
  });

  // Recursive Render Function
  function renderTree(node, container, level = 0) {
    const sortedKeys = Object.keys(node.children).sort((a, b) => {
      const nodeA = node.children[a];
      const nodeB = node.children[b];
      if (nodeA.type !== nodeB.type) return nodeA.type === 'folder' ? -1 : 1;
      return a.localeCompare(b);
    });

    sortedKeys.forEach(key => {
      const item = node.children[key];
      const itemEl = document.createElement('div');
      itemEl.className = `tree-item ${item.type}-item`;
      itemEl.style.paddingLeft = `${level * 15}px`;

      if (item.type === 'folder') {
        itemEl.innerHTML = `
          <span class="folder-toggle">${item.open ? '▼' : '▶'}</span>
          <span class="folder-icon">📁</span>
          <span class="folder-name">${escapeHTML(String(item.name))}</span>
        `;
        
        const childrenContainer = document.createElement('div');
        childrenContainer.className = 'folder-children';
        if (!item.open) childrenContainer.style.display = 'none';

        itemEl.onclick = (e) => {
          e.stopPropagation();
          item.open = !item.open;
          if (item.path) treeFolderStates[item.path] = item.open;
          itemEl.querySelector('.folder-toggle').innerText = item.open ? '▼' : '▶';
          childrenContainer.style.display = item.open ? 'block' : 'none';
        };

        container.appendChild(itemEl);
        container.appendChild(childrenContainer);
        renderTree(item, childrenContainer, level + 1);
      } else {
        itemEl.innerHTML = `
          <span class="file-icon">📄</span>
          <span class="file-name">${escapeHTML(String(item.name))}</span>
        `;
        if (item.path === activePath) itemEl.classList.add('active');
        itemEl.dataset.path = item.path;
        itemEl.onclick = (e) => {
          e.stopPropagation();
          loadFileContent(item.path, itemEl);
        };
        container.appendChild(itemEl);
      }
    });
  }

  renderTree(root, fileList);

  if (data.files.length === 0) {
    fileList.innerHTML = '<div class="tree-item">No markdown files found.</div>';
  }
}

let currentlyEditingPath = '';

async function loadFileContent(path, el) {
  // Reset UI
  cancelEdit();
  
  document.querySelectorAll('.tree-item').forEach(item => item.classList.remove('active'));
  if (el) el.classList.add('active');

  document.getElementById('fileContent').innerText = '// PULLING_DATA_FROM_GRID...';
  document.getElementById('docsControls').style.display = 'none';
  
  const data = await fetchJSON(`/files/content?path=${encodeURIComponent(path)}`);
  if (!data || data.content === undefined) {
    document.getElementById('fileContent').innerText = 'Failed to load file content.';
    return;
  }

  currentlyEditingPath = path;
  document.getElementById('currentFileName').innerText = data.name;
  
  // Syntax Highlight if it's Go or MD
  let content = data.content;
  if (data.name.endsWith('.go') || data.name.endsWith('.md')) {
      document.getElementById('fileContent').innerHTML = highlightCode(content, data.name.split('.').pop());
  } else {
      document.getElementById('fileContent').innerText = content;
  }
  
  document.getElementById('fileEditor').value = data.content;
  document.getElementById('docsControls').style.display = 'flex';
  
  const viewer = document.querySelector('.viewer-content');
  viewer.scrollTop = 0;
}

function highlightCode(code, lang) {
    // Ultra-light regex highlighter
    let h = code
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;");

    if (lang === 'go') {
        const keywords = /\b(package|import|func|type|struct|interface|return|var|const|if|else|for|range|chan|go|select|case|default|map|chan|defer)\b/g;
        const types = /\b(string|int|int64|float64|bool|error|any|interface|Map|Server|AgentLoop|MessageBus)\b/g;
        const comments = /(\/\/.*$|\/\*[\s\S]*?\*\/)/gm;
        const strings = /("[^"]*"|'[^']*')/g;

        h = h.replace(comments, '<span class="c-comment">$1</span>');
        h = h.replace(strings, '<span class="c-string">$1</span>');
        h = h.replace(keywords, '<span class="c-keyword">$1</span>');
        h = h.replace(types, '<span class="c-type">$1</span>');
    } else if (lang === 'md') {
        h = h.replace(/^#+ (.*)$/gm, '<span class="md-h">$0</span>');
        h = h.replace(/`([^`]+)`/g, '<span class="md-code">$1</span>');
        h = h.replace(/\[([^\]]+)\]\(([^)]+)\)/g, '<span class="md-link">$1</span>');
        h = h.replace(/^\- (.*)$/gm, '<span class="md-list">$0</span>');
    }
    return h;
}

function startEdit() {
  document.getElementById('editBtn').style.display = 'none';
  document.getElementById('saveControls').style.display = 'flex';
  document.getElementById('fileContent').style.display = 'none';
  document.getElementById('editArea').style.display = 'block';
}

function cancelEdit() {
  document.getElementById('editBtn').style.display = 'block';
  document.getElementById('saveControls').style.display = 'none';
  document.getElementById('fileContent').style.display = 'block';
  document.getElementById('editArea').style.display = 'none';
}

async function saveFile() {
  const content = document.getElementById('fileEditor').value;
  const originalSaveText = document.getElementById('saveBtn').innerText;
  
  document.getElementById('saveBtn').innerText = 'UPLOADING_DATA...';
  document.getElementById('saveBtn').disabled = true;

  try {
    const headers = { 'Content-Type': 'application/json' };
    if (API_KEY) headers['Authorization'] = `Bearer ${API_KEY}`;

    const res = await fetch(`${API_BASE}/files/save`, {
      method: 'POST',
      headers: headers,
      body: JSON.stringify({
        path: currentlyEditingPath,
        content: content
      })
    });

    if (res.status === 401) {
      showAuth();
      return;
    }
    const data = await res.json();
    
    if (data.success) {
      document.getElementById('fileContent').innerText = content;
      cancelEdit();
      // Record in activity feed via loadStatus
      loadStatus();
    } else {
      alert("FAIL: MISSION_CONTROL could not sync with VPS.");
    }
  } catch (err) {
    console.error("Save error:", err);
    alert("CONNECTION_LOST: Check SSH tunnel.");
  } finally {
    document.getElementById('saveBtn').innerText = originalSaveText;
    document.getElementById('saveBtn').disabled = false;
  }
}

// Attach Edit listeners
document.addEventListener('DOMContentLoaded', () => {
    const editBtn = document.getElementById('editBtn');
    if (editBtn) editBtn.onclick = startEdit;
    
    const cancelBtn = document.getElementById('cancelBtn');
    if (cancelBtn) cancelBtn.onclick = cancelEdit;
    
    const saveBtn = document.getElementById('saveBtn');
    if (saveBtn) saveBtn.onclick = saveFile;
});

// --- Chat functionality ---
let chatMessages = [
  { 
    role: 'assistant', 
    content: 'Hello, Commander. RDxClaw is ready for input. How can I assist?',
    timestamp: new Date()
  }
];

const MAX_TOOL_UI_PREVIEW = 2000;

function formatByteSize(len) {
  if (len >= 1024) {
    const kb = len / 1024;
    return kb >= 10 ? `${Math.round(kb)}KB` : `${kb.toFixed(1).replace(/\.0$/, '')}KB`;
  }
  return `${len}B`;
}

function classifyToolChunk(rawText) {
  const text = String(rawText || '').trim();
  if (!text) return null;

  // 1. JSON tool output (e.g. web_fetch returning {url, status, extractor, length, text})
  if ((text.startsWith('{') && text.endsWith('}')) || (text.startsWith('[') && text.endsWith(']'))) {
    try {
      const parsed = JSON.parse(text);
      if (parsed && typeof parsed === 'object') {
        let toolName = parsed.tool || parsed.name || 'tool_output';
        let status = 'OK';
        if (parsed.url && (parsed.extractor || parsed.text !== undefined)) {
          toolName = 'web_fetch';
          status = parsed.status ? `${parsed.status} ${parsed.status >= 200 && parsed.status < 300 ? 'OK' : 'ERR'}` : '200 OK';
        } else if (parsed.error) {
          status = 'ERROR';
        } else if (typeof parsed.status === 'number') {
          status = `${parsed.status} ${parsed.status >= 200 && parsed.status < 300 ? 'OK' : 'ERR'}`;
        }
        const preview = text.length > MAX_TOOL_UI_PREVIEW
          ? text.slice(0, MAX_TOOL_UI_PREVIEW) + '\n... [truncated to 2,000 chars]'
          : text;
        return {
          toolName: String(toolName),
          status: String(status),
          sizeLabel: formatByteSize(text.length),
          preview
        };
      }
    } catch (_) {
      // Fall through to text heuristics
    }
  }

  // 2. Explicit tool output prefixes (e.g., "Fetched from ...", "[tool: ...]", "Tool result: ...")
  const fetchMatch = text.match(/^Fetched from\s+\S+/i);
  const bracketMatch = text.match(/^\[(?:tool|tool_result):\s*([^\]\s]+)\]/i);
  if (fetchMatch || bracketMatch || text.length > 600) {
    let toolName = 'tool_output';
    let status = 'OK';
    if (fetchMatch) {
      toolName = 'web_fetch';
      status = '200 OK';
    } else if (bracketMatch) {
      toolName = bracketMatch[1];
    }
    if (/\b(error|failed|exception)\b/i.test(text.slice(0, 120))) {
      status = 'ERROR';
    }
    const preview = text.length > MAX_TOOL_UI_PREVIEW
      ? text.slice(0, MAX_TOOL_UI_PREVIEW) + '\n... [truncated to 2,000 chars]'
      : text;
    return {
      toolName,
      status,
      sizeLabel: formatByteSize(text.length),
      preview
    };
  }

  return null;
}

function renderToolOutputsHTML(toolOutputs) {
  if (!Array.isArray(toolOutputs) || toolOutputs.length === 0) return '';
  return `<div class="tool-outputs-stack">${toolOutputs.map(t => `
    <details class="tool-output-collapse">
      <summary class="tool-output-summary">
        <span class="tool-output-badge">TOOL</span>
        <span class="tool-output-label">${escapeHTML(String(t.toolName))} (${escapeHTML(String(t.status))}, ${escapeHTML(String(t.sizeLabel))}) — click to expand</span>
      </summary>
      <pre class="tool-output-preview">${escapeHTML(String(t.preview || ''))}</pre>
    </details>
  `).join('')}</div>`;
}

function renderChat() {
  const containers = [
    document.getElementById('chatMessages'),
    document.getElementById('drawerMessages')
  ];

  containers.forEach(container => {
    if (!container) return;
    container.innerHTML = '';
    
    chatMessages.forEach((msg, idx) => {
        const div = document.createElement('div');
        div.className = `msg ${msg.role}`;
        
        const time = msg.timestamp ? new Date(msg.timestamp).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '';
        const isLast = idx === chatMessages.length - 1;
        const isAgent = msg.role === 'assistant' || msg.role === 'agent';
        const toolsHTML = isAgent ? renderToolOutputsHTML(msg.toolOutputs) : '';
        const contentStr = String(msg.content || '');
        const bubbleHTML = contentStr
          ? `<div class="msg-bubble ${isLast && isAgent ? 'typing' : ''}">${escapeHTML(contentStr)}</div>`
          : (toolsHTML ? '' : `<div class="msg-bubble ${isLast && isAgent ? 'typing' : ''}"></div>`);
        
        div.innerHTML = `
          <div class="msg-meta">
            <span class="msg-role">${isAgent ? '[ AGENT_UPLINK ]' : '[ COMMANDER ]'}</span>
            <span class="msg-time">${escapeHTML(time)}${msg.telemetry ? ` // LATENCY: ${escapeHTML(String(msg.telemetry))}ms` : ''}</span>
          </div>
          ${toolsHTML}
          ${bubbleHTML}
        `;
        container.appendChild(div);
    });
    container.scrollTop = container.scrollHeight;
  });
}


let activeSessionKey = localStorage.getItem('rdxclaw_active_session') || ('mc-' + Date.now());
let chatSessions = [];

async function sendMessage(source = 'main') {
  const inputId = source === 'drawer' ? 'drawerInput' : 'chatInput';
  const inputEl = document.getElementById(inputId);
  const text = inputEl.value.trim();
  if (!text) return;

  // Add user msg
  chatMessages.push({ role: 'user', content: text, timestamp: new Date() });
  inputEl.value = '';
  renderChat();

  const loader = document.getElementById('chatLoader');
  if (loader) loader.classList.add('active');
  const startTime = Date.now();

  try {
    const headers = { 'Content-Type': 'application/json' };
    if (API_KEY) headers['Authorization'] = `Bearer ${API_KEY}`;

    const res = await fetch(`${API_BASE}/chat/completions`, {
      method: 'POST',
      headers: headers,
      body: JSON.stringify({
        messages: chatMessages.slice(-20), // Send last 20 messages for context
        channel: 'mission-control',
        session_key: activeSessionKey,
        stream: true
      })
    });

    if (res.status === 401) {
      showAuth();
      throw new Error("UNAUTHORIZED");
    }
    
    if (!res.ok) {
      const errorText = await res.text();
      throw new Error(`HTTP error ${res.status}: ${errorText}`);
    }

    const reader = res.body.getReader();
    const decoder = new TextDecoder('utf-8');
    
    const assistantMsg = { role: 'assistant', content: '', toolOutputs: [], timestamp: new Date() };
    chatMessages.push(assistantMsg);
    renderChat();

    let done = false;
    let buffer = '';
    while (!done) {
      const { value, done: streamDone } = await reader.read();
      done = streamDone;
      if (value) {
        buffer += decoder.decode(value, { stream: true });
        let newlineIdx;
        while ((newlineIdx = buffer.indexOf('\n')) >= 0) {
          const line = buffer.slice(0, newlineIdx).trim();
          buffer = buffer.slice(newlineIdx + 1);
          
          if (line.startsWith('data: ')) {
            const dataStr = line.slice(6);
            if (dataStr === '[DONE]') {
              done = true; // stop parsing
              break;
            }
            try {
              const data = JSON.parse(dataStr);
              if (data.choices && data.choices.length > 0) {
                const choice = data.choices[0];
                const msg = choice.message;
                
                if (msg && msg.content) {
                  // If it's the final stop message or an intermediate piece
                  if (choice.finish_reason === 'stop' || choice.finish_reason === 'error') {
                    // Final response
                    if (assistantMsg.content) {
                      assistantMsg.content += '\n\n---\n\n' + msg.content;
                    } else {
                      assistantMsg.content = msg.content;
                    }
                  } else {
                    // Collapse raw/large intermediate tool outputs instead of flooding the terminal inline
                    const toolChunk = classifyToolChunk(msg.content);
                    if (toolChunk) {
                      assistantMsg.toolOutputs.push(toolChunk);
                    } else if (assistantMsg.content && !assistantMsg.content.endsWith(msg.content)) {
                      assistantMsg.content += '\n\n> ' + msg.content.replace(/\n/g, '\n> ');
                    } else if (!assistantMsg.content) {
                      assistantMsg.content = '> ' + msg.content.replace(/\n/g, '\n> ');
                    }
                  }
                  renderChat();
                }
              }
            } catch (e) {
              console.error("Stream parse error:", e, dataStr);
            }
          }
        }
      }
    }

    assistantMsg.telemetry = Date.now() - startTime;
    assistantMsg.timestamp = new Date();

  } catch (err) {
    chatMessages.push({ role: 'assistant', content: `Connection failed: ${err.message}` });
  }

  if (loader) loader.classList.remove('active');
  renderChat();
  loadChatSessions();
}

async function loadSessions() {
  const data = await fetchJSON('/sessions');
  const tbody = document.getElementById('sessionsTableBody');
  if (!tbody) return;
  tbody.innerHTML = '';
  
  if (!data || !data.sessions || data.sessions.length === 0) {
    tbody.innerHTML = `<tr><td colspan="5" class="empty-state">No recorded missions found in workspace/sessions.</td></tr>`;
    return;
  }

  // Sort by last update descending
  const sorted = data.sessions.sort((a, b) => new Date(b.last_update) - new Date(a.last_update));

  sorted.forEach(sess => {
    const tr = document.createElement('tr');
    const statusClass = sess.status === 'interrupted' ? 'interrupted' : (sess.status === 'active' ? 'active' : 'completed');
    
    tr.innerHTML = `
      <td><span class="agent-id">[ ${escapeHTML(String(sess.key))} ]</span></td>
      <td>${escapeHTML(String(sess.turn_count))} TURNS</td>
      <td>${escapeHTML(new Date(sess.last_update).toLocaleString())}</td>
      <td><span class="status-tag ${statusClass}">${escapeHTML(String(sess.status || '').toUpperCase())}</span></td>
      <td class="session-action-cell"></td>
    `;
    const sessCell = tr.querySelector('.session-action-cell');
    if (sess.status === 'interrupted') {
      const resumeBtn = document.createElement('button');
      resumeBtn.className = 'btn-matrix btn-small';
      resumeBtn.textContent = 'RESUME';
      resumeBtn.addEventListener('click', () => resumeSession(sess.key));
      sessCell.appendChild(resumeBtn);
    }
    const logsBtn = document.createElement('button');
    logsBtn.className = 'btn-matrix btn-small';
    logsBtn.textContent = 'LOGS';
    logsBtn.addEventListener('click', () => viewSessionLogs(sess.key));
    sessCell.appendChild(logsBtn);
    tbody.appendChild(tr);
  });
}

async function resumeSession(key) {
  const res = await fetchJSON('/sessions/resume', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ session_key: key })
  });
  
  if (res && res.success) {
    document.getElementById('recoveryOverlay').classList.remove('active');
    // Switch to chat tab to see the resumed output
    document.querySelector('[data-target="chat"]').click();
  } else {
    alert("FAILED_TO_RESUME: Context synchronization error.");
  }
}

async function checkRecovery() {
  const data = await fetchJSON('/sessions');
  if (!data || !data.sessions) return;
  
  const interrupted = data.sessions.find(s => s.status === 'interrupted');
  if (interrupted) {
    const overlay = document.getElementById('recoveryOverlay');
    const info = document.getElementById('recoveryInfo');
    
    info.innerHTML = `
      <div class="recovery-meta"><span>MISSION_KEY:</span><span>${escapeHTML(String(interrupted.key))}</span></div>
      <div class="recovery-meta"><span>LAST_TURN:</span><span>${escapeHTML(String(interrupted.turn_count))}</span></div>
      <div class="recovery-meta"><span>TIME_STAMP:</span><span>${escapeHTML(new Date(interrupted.last_update).toLocaleTimeString())}</span></div>
    `;
    
    document.getElementById('resumeSessionBtn').onclick = () => resumeSession(interrupted.key);
    document.getElementById('discardRecoveryBtn').onclick = () => overlay.classList.remove('active');
    
    overlay.classList.add('active');
  }
}

function viewSessionLogs(key) {
  document.querySelector('[data-target="chat"]')?.click();
  selectChatSession(key);
}

document.getElementById('chatInput').addEventListener('keypress', function (e) {
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault();
    sendMessage();
  }
});

function escapeHTML(str) {
  return String(str).replace(/[&<>'"]/g, 
    tag => ({
      '&': '&amp;',
      '<': '&lt;',
      '>': '&gt;',
      "'": '&#39;',
      '"': '&quot;'
    }[tag] || tag)
  );
}

// Initial render
renderChat();


async function loadChannelsStatus() {
  const data = await fetchJSON('/channels');
  const statusList = document.getElementById('channelsStatusList');
  const qrBox = document.getElementById('whatsappQrBox');
  const qrPayload = document.getElementById('whatsappQrPayload');
  const pairingsList = document.getElementById('pendingPairingsList');
  if (!data || !statusList) return;

  statusList.innerHTML = '';
  let activeQR = '';
  (data.channels || []).forEach(ch => {
    const badge = document.createElement('div');
    badge.className = 'status-badge';
    const stateLabel = ch.connected ? 'CONNECTED' : (ch.enabled ? 'UNLINKED' : 'DISABLED');
    badge.innerHTML = `<span class="status-dot"></span> ${escapeHTML(String(ch.name).toUpperCase())}: <strong>${escapeHTML(stateLabel)}</strong> (${escapeHTML(String(ch.details || ''))})`;
    statusList.appendChild(badge);
    if (ch.name === 'whatsapp' && ch.qr_code) {
      activeQR = ch.qr_code;
    }
  });

  if (qrBox && qrPayload) {
    if (activeQR) {
      qrBox.style.display = 'block';
      qrPayload.textContent = activeQR;
    } else {
      qrBox.style.display = 'none';
    }
  }

  if (pairingsList) {
    const pending = data.pending_pairings || [];
    if (pending.length === 0) {
      pairingsList.innerHTML = '<span class="empty-state">No pending pairing codes.</span>';
      return;
    }
    pairingsList.innerHTML = '';
    pending.forEach(req => {
      const row = document.createElement('div');
      row.style.display = 'flex';
      row.style.alignItems = 'center';
      row.style.gap = '10px';
      row.style.marginBottom = '6px';

      const info = document.createElement('span');
      info.textContent = `[${req.channel.toUpperCase()}] Code ${req.code} — ${req.sender_name || req.sender_id}`;
      row.appendChild(info);

      const approveBtn = document.createElement('button');
      approveBtn.className = 'btn-matrix btn-small';
      approveBtn.textContent = 'APPROVE';
      approveBtn.addEventListener('click', () => handlePairingAction(req.code, 'approve'));
      row.appendChild(approveBtn);

      const rejectBtn = document.createElement('button');
      rejectBtn.className = 'btn-matrix btn-danger btn-small';
      rejectBtn.textContent = 'REJECT';
      rejectBtn.addEventListener('click', () => handlePairingAction(req.code, 'reject'));
      row.appendChild(rejectBtn);

      pairingsList.appendChild(row);
    });
  }
}

async function handlePairingAction(code, action) {
  const res = await fetchJSON(`/pairing/${encodeURIComponent(code)}/${action}`, { method: 'POST' });
  if (res) {
    showToast(`PAIRING ${code}: ${action.toUpperCase()}D`, 'success');
    loadChannelsStatus();
  }
}


// --- Reasoning Memory & Business Value Center ---

async function loadReasoningMemory() {
  const q = document.getElementById('memSearchInput')?.value || '';
  const outcome = document.getElementById('memOutcomeFilter')?.value || 'all';
  const data = await fetchJSON(`/memory/episodes?q=${encodeURIComponent(q)}&outcome=${encodeURIComponent(outcome)}`);
  const tbody = document.getElementById('episodesTableBody');
  if (!data || !tbody) return;

  const toggle = document.getElementById('memEnabledToggle');
  const slider = document.getElementById('memTokenSlider');
  const sliderVal = document.getElementById('memTokenVal');
  if (toggle) toggle.checked = Boolean(data.enabled);
  if (slider && data.token_budget) {
    slider.value = data.token_budget;
    if (sliderVal) sliderVal.textContent = String(data.token_budget);
  }

  tbody.innerHTML = '';
  const list = data.episodes || [];
  if (list.length === 0) {
    tbody.innerHTML = '<tr><td colspan="4" class="empty-state">No reasoning episodes match this filter.</td></tr>';
    return;
  }

  list.forEach(ep => {
    const tr = document.createElement('tr');
    const chain = (ep.tool_skill_chain || []).join(' -> ');
    tr.innerHTML = `
      <td><strong>${escapeHTML(String(ep.task_intent || ''))}</strong>${chain ? `<div style="font-size:0.75rem; color:var(--matrix-dim);">${escapeHTML(chain)}</div>` : ''}</td>
      <td><span class="badge">${escapeHTML(String(ep.outcome || 'success').toUpperCase())}</span>${ep.pinned ? ' <span class="badge">PINNED</span>' : ''}</td>
      <td>${escapeHTML(String(ep.verified_lesson || ''))}</td>
      <td class="ep-actions"></td>
    `;
    const cell = tr.querySelector('.ep-actions');

    const pinBtn = document.createElement('button');
    pinBtn.className = 'btn-matrix btn-small';
    pinBtn.textContent = ep.pinned ? 'UNPIN' : 'PIN';
    pinBtn.addEventListener('click', async () => {
      await fetchJSON(`/memory/episodes/${encodeURIComponent(ep.id)}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ pinned: !ep.pinned })
      });
      loadReasoningMemory();
    });
    cell.appendChild(pinBtn);

    const editBtn = document.createElement('button');
    editBtn.className = 'btn-matrix btn-small';
    editBtn.textContent = 'EDIT';
    editBtn.addEventListener('click', async () => {
      const updated = prompt('Edit verified lesson:', ep.verified_lesson || '');
      if (updated !== null && updated.trim() !== '') {
        await fetchJSON(`/memory/episodes/${encodeURIComponent(ep.id)}`, {
          method: 'PATCH',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ verified_lesson: updated.trim() })
        });
        loadReasoningMemory();
      }
    });
    cell.appendChild(editBtn);

    const delBtn = document.createElement('button');
    delBtn.className = 'btn-matrix btn-danger btn-small';
    delBtn.textContent = 'DEL';
    delBtn.addEventListener('click', async () => {
      await fetchJSON(`/memory/episodes/${encodeURIComponent(ep.id)}`, { method: 'DELETE' });
      loadReasoningMemory();
    });
    cell.appendChild(delBtn);

    tbody.appendChild(tr);
  });
}

async function loadBusinessCenter() {
  await Promise.all([loadROI(), loadBusinessConfig(), loadApprovals(), loadDLQ()]);
}

async function loadROI() {
  const roi = await fetchJSON('/business/roi');
  if (!roi) return;
  const setT = (id, v) => { const el = document.getElementById(id); if (el) el.textContent = v; };
  setT('roiValueSaved', `$${Number(roi.total_value_saved_usd || 0).toFixed(2)}`);
  setT('roiTokenCost', `$${Number(roi.total_cost_usd || 0).toFixed(4)}`);
  setT('roiCacheEff', `${Number(roi.avg_cache_efficiency_pct || 0).toFixed(1)}%`);
  setT('roiSlaPct', `${Number(roi.sla_compliance_pct || 100).toFixed(1)}%`);
  setT('roiAutoRepairs', String(roi.total_auto_repairs || 0));
  setT('roiFailovers', String(roi.total_provider_failovers || 0));
}

async function loadBusinessConfig() {
  const cfg = await fetchJSON('/business/config');
  if (!cfg) return;
  const setChk = (id, v) => { const el = document.getElementById(id); if (el) el.checked = Boolean(v); };
  const setVal = (id, v) => { const el = document.getElementById(id); if (el && v !== undefined) el.value = String(v); };
  setChk('memEnabledToggle', cfg.reasoning_memory_enabled);
  setVal('memTokenSlider', cfg.reasoning_max_tokens);
  const tv = document.getElementById('memTokenVal');
  if (tv && cfg.reasoning_max_tokens) tv.textContent = String(cfg.reasoning_max_tokens);
  setChk('cfgSchemaVerifier', cfg.schema_verifier_enabled);
  setChk('cfgAutoRepair', cfg.auto_repair_enabled);
  setVal('cfgHitlMode', cfg.hitl_mode || 'external_writes');
  setVal('cfgMaxCostUsd', cfg.max_cost_usd_per_mission);
  setVal('cfgMaxTokens', cfg.max_tokens_per_mission);
  setVal('cfgSlaTargetMs', cfg.sla_target_ms);
  setVal('cfgBaselineMin', cfg.human_baseline_minutes);
}

async function saveBusinessConfig() {
  const payload = {
    reasoning_memory_enabled: Boolean(document.getElementById('memEnabledToggle')?.checked),
    reasoning_max_tokens: parseInt(document.getElementById('memTokenSlider')?.value || '1000', 10),
    schema_verifier_enabled: Boolean(document.getElementById('cfgSchemaVerifier')?.checked),
    auto_repair_enabled: Boolean(document.getElementById('cfgAutoRepair')?.checked),
    hitl_mode: document.getElementById('cfgHitlMode')?.value || 'external_writes',
    max_cost_usd_per_mission: parseFloat(document.getElementById('cfgMaxCostUsd')?.value || '2.5'),
    max_tokens_per_mission: parseInt(document.getElementById('cfgMaxTokens')?.value || '200000', 10),
    sla_target_ms: parseInt(document.getElementById('cfgSlaTargetMs')?.value || '15000', 10),
    human_baseline_minutes: parseFloat(document.getElementById('cfgBaselineMin')?.value || '12'),
    human_hourly_rate_usd: 75.0
  };
  const res = await fetchJSON('/business/config', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (res) showToast('GUARDRAILS_UPDATED_LIVE', 'success');
}

async function loadApprovals() {
  const data = await fetchJSON('/business/approvals?status=pending');
  const box = document.getElementById('hitlApprovalsList');
  const banner = document.getElementById('hitlAlertBanner');
  if (!data || !box) return;
  const list = data.approvals || [];
  if (list.length === 0) {
    box.innerHTML = '<span class="empty-state">No pending high-risk tool approvals.</span>';
    if (banner) banner.style.display = 'none';
    return;
  }
  box.innerHTML = '';
  list.forEach(req => {
    const card = document.createElement('div');
    card.style.border = '1px solid rgba(0,255,65,0.25)';
    card.style.padding = '10px';
    card.style.marginBottom = '8px';

    const hdr = document.createElement('div');
    hdr.textContent = `[${String(req.risk_level || 'high').toUpperCase()}] ${req.tool_name} — ${req.reason}`;
    card.appendChild(hdr);

    const pre = document.createElement('pre');
    pre.style.fontSize = '0.75rem';
    pre.textContent = JSON.stringify(req.arguments || {}, null, 2);
    card.appendChild(pre);

    const actions = document.createElement('div');
    actions.style.display = 'flex';
    actions.style.gap = '8px';

    const approveBtn = document.createElement('button');
    approveBtn.className = 'btn-matrix btn-small';
    approveBtn.textContent = 'APPROVE';
    approveBtn.addEventListener('click', () => resolveApproval(req.id, 'approve', null));
    actions.appendChild(approveBtn);

    const editApproveBtn = document.createElement('button');
    editApproveBtn.className = 'btn-matrix btn-small';
    editApproveBtn.textContent = 'EDIT & APPROVE';
    editApproveBtn.addEventListener('click', () => {
      const edited = prompt('Modified JSON arguments:', JSON.stringify(req.arguments || {}));
      if (edited) {
        try {
          resolveApproval(req.id, 'approve', JSON.parse(edited));
        } catch (e) { showToast('INVALID_JSON_PAYLOAD', 'error'); }
      }
    });
    actions.appendChild(editApproveBtn);

    const rejectBtn = document.createElement('button');
    rejectBtn.className = 'btn-matrix btn-danger btn-small';
    rejectBtn.textContent = 'REJECT';
    rejectBtn.addEventListener('click', () => resolveApproval(req.id, 'reject', null));
    actions.appendChild(rejectBtn);

    card.appendChild(actions);
    box.appendChild(card);
  });
}

async function resolveApproval(id, decision, modifiedArgs) {
  const body = { decision, note: 'Mission Control operator' };
  if (modifiedArgs) body.modified_args = modifiedArgs;
  const res = await fetchJSON(`/business/approvals/${encodeURIComponent(id)}/resolve`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  });
  if (res) {
    showToast(`APPROVAL_${decision.toUpperCase()}D`, 'success');
    loadApprovals();
  }
}

async function loadDLQ() {
  const data = await fetchJSON('/business/dlq');
  const box = document.getElementById('dlqList');
  if (!data || !box) return;
  const list = data.entries || [];
  if (list.length === 0) {
    box.innerHTML = '<span class="empty-state">Dead-Letter Queue is empty.</span>';
    return;
  }
  box.innerHTML = '';
  list.forEach(item => {
    const row = document.createElement('div');
    row.style.display = 'flex';
    row.style.justifyContent = 'space-between';
    row.style.alignItems = 'center';
    row.style.padding = '6px 0';
    row.style.borderBottom = '1px solid rgba(0,255,65,0.1)';

    const txt = document.createElement('span');
    txt.textContent = `[HTTP ${item.status_code}] ${item.method} ${item.url} (key: ${String(item.idempotency_key || '').slice(0, 12)}...)`;
    row.appendChild(txt);

    const btns = document.createElement('div');
    btns.style.display = 'flex';
    btns.style.gap = '6px';

    const replayBtn = document.createElement('button');
    replayBtn.className = 'btn-matrix btn-small';
    replayBtn.textContent = 'REPLAY';
    replayBtn.addEventListener('click', async () => {
      const r = await fetchJSON(`/business/dlq/${encodeURIComponent(item.id)}/replay`, { method: 'POST' });
      if (r) { showToast('DLQ_REPLAY_SUCCEEDED', 'success'); loadDLQ(); }
    });
    btns.appendChild(replayBtn);

    const delBtn = document.createElement('button');
    delBtn.className = 'btn-matrix btn-danger btn-small';
    delBtn.textContent = 'PURGE';
    delBtn.addEventListener('click', async () => {
      await fetchJSON(`/business/dlq/${encodeURIComponent(item.id)}`, { method: 'DELETE' });
      loadDLQ();
    });
    btns.appendChild(delBtn);

    row.appendChild(btns);
    box.appendChild(row);
  });
}

async function runWebhookTest(dryRun) {
  const url = document.getElementById('whTestUrl')?.value?.trim();
  const rawPayload = document.getElementById('whTestPayload')?.value || '{}';
  const outEl = document.getElementById('whTestOutput');
  if (!url) { showToast('ENTER_WEBHOOK_URL', 'error'); return; }
  let payloadObj = {};
  try { payloadObj = JSON.parse(rawPayload); } catch (e) { showToast('INVALID_JSON', 'error'); return; }
  const res = await fetchJSON('/business/webhook/test', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ url, payload: payloadObj, dry_run: dryRun })
  });
  if (outEl) outEl.textContent = res ? JSON.stringify(res, null, 2) : 'Webhook request failed (check DLQ).';
  loadDLQ();
}

document.addEventListener('DOMContentLoaded', () => {
  document.getElementById('memRefreshBtn')?.addEventListener('click', loadReasoningMemory);
  document.getElementById('memOutcomeFilter')?.addEventListener('change', loadReasoningMemory);
  document.getElementById('memEnabledToggle')?.addEventListener('change', saveBusinessConfig);
  document.getElementById('memTokenSlider')?.addEventListener('input', (e) => {
    const v = document.getElementById('memTokenVal');
    if (v) v.textContent = e.target.value;
  });
  document.getElementById('memTokenSlider')?.addEventListener('change', saveBusinessConfig);
  document.getElementById('memPruneFailedBtn')?.addEventListener('click', async () => {
    const r = await fetchJSON('/memory/episodes/prune-failed', { method: 'POST' });
    if (r) { showToast(`PRUNED_${r.pruned}_FAILED_EPISODES`, 'success'); loadReasoningMemory(); }
  });
  document.getElementById('addCorporateRuleBtn')?.addEventListener('click', async () => {
    const intent = document.getElementById('newRuleIntent')?.value?.trim() || 'Corporate Rule';
    const lesson = document.getElementById('newRuleLesson')?.value?.trim();
    const pinned = Boolean(document.getElementById('newRulePinned')?.checked);
    if (!lesson) { showToast('LESSON_REQUIRED', 'error'); return; }
    const created = await fetchJSON('/memory/episodes', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ task_intent: intent, verified_lesson: lesson, pinned, outcome: 'success' })
    });
    if (created) {
      document.getElementById('newRuleLesson').value = '';
      showToast('CORPORATE_RULE_ADDED', 'success');
      loadReasoningMemory();
    }
  });
  document.getElementById('saveBusinessCfgBtn')?.addEventListener('click', saveBusinessConfig);
  document.getElementById('whDryRunBtn')?.addEventListener('click', () => runWebhookTest(true));
  document.getElementById('whLiveSendBtn')?.addEventListener('click', () => runWebhookTest(false));
  document.getElementById('hitlAlertOpenBtn')?.addEventListener('click', () => {
    document.querySelector('[data-target="business"]')?.click();
  });
});


// --- Multi-Chat Session Management ---
function setActiveSession(key, title) {
  activeSessionKey = key;
  try { localStorage.setItem('rdxclaw_active_session', key); } catch (_) {}
  const titleEl = document.getElementById('activeChatTitle');
  const keyBadge = document.getElementById('activeChatKeyBadge');
  if (titleEl) titleEl.textContent = title || key;
  if (keyBadge) keyBadge.textContent = `[ ${key} ]`;
  const drawerTitle = document.querySelector('#terminalDrawer .drawer-title');
  if (drawerTitle) drawerTitle.textContent = `// TERMINAL: ${title || key}`;
  renderChatSessionsSidebar();
}

function hydrateSessionMessages(messages) {
  const hydrated = [];
  if (!Array.isArray(messages) || messages.length === 0) {
    return [{
      role: 'assistant',
      content: 'Uplink established. Ready for instructions in this isolated session.',
      toolOutputs: [],
      timestamp: new Date()
    }];
  }
  for (const m of messages) {
    if (!m || !m.role || m.role === 'system') continue;
    if (m.role === 'tool') {
      const toolChunk = classifyToolChunk(m.content || '') || {
        toolName: 'tool_result',
        status: 'OK',
        sizeLabel: formatByteSize(String(m.content || '').length),
        preview: String(m.content || '').slice(0, MAX_TOOL_UI_PREVIEW)
      };
      let target = hydrated.length > 0 && hydrated[hydrated.length - 1].role === 'assistant'
        ? hydrated[hydrated.length - 1]
        : null;
      if (!target) {
        target = { role: 'assistant', content: '', toolOutputs: [], timestamp: new Date() };
        hydrated.push(target);
      }
      if (!Array.isArray(target.toolOutputs)) target.toolOutputs = [];
      target.toolOutputs.push(toolChunk);
      continue;
    }
    hydrated.push({
      role: m.role === 'user' ? 'user' : 'assistant',
      content: String(m.content || ''),
      toolOutputs: [],
      timestamp: new Date()
    });
  }
  return hydrated.length > 0 ? hydrated : [{
    role: 'assistant',
    content: 'Session ready. Send a message to begin.',
    toolOutputs: [],
    timestamp: new Date()
  }];
}

async function loadChatSessions() {
  const data = await fetchJSON('/sessions');
  if (!data || !Array.isArray(data.sessions)) return;
  chatSessions = data.sessions.slice().sort((a, b) => new Date(b.last_update) - new Date(a.last_update));

  const existing = chatSessions.find(s => s.key === activeSessionKey);
  if (existing) {
    const titleEl = document.getElementById('activeChatTitle');
    const keyBadge = document.getElementById('activeChatKeyBadge');
    if (titleEl) titleEl.textContent = existing.title || existing.preview || existing.key;
    if (keyBadge) keyBadge.textContent = `[ ${existing.key} ]`;
  } else if (chatSessions.length > 0 && chatMessages.length <= 1) {
    await selectChatSession(chatSessions[0].key);
    return;
  } else {
    setActiveSession(activeSessionKey, 'NEW_SESSION');
    return;
  }
  renderChatSessionsSidebar();
}

function renderChatSessionsSidebar() {
  const listEl = document.getElementById('chatSessionList');
  if (!listEl) return;
  const filterVal = (document.getElementById('chatSessionFilter')?.value || '').trim().toLowerCase();
  listEl.innerHTML = '';

  const filtered = chatSessions.filter(s => {
    if (!filterVal) return true;
    return (s.title || '').toLowerCase().includes(filterVal) ||
           (s.preview || '').toLowerCase().includes(filterVal) ||
           (s.key || '').toLowerCase().includes(filterVal);
  });

  if (filtered.length === 0) {
    listEl.innerHTML = '<li class="empty-state" style="padding:10px;">No chat sessions yet. Click + NEW to start one.</li>';
    return;
  }

  filtered.forEach(sess => {
    const li = document.createElement('li');
    li.className = 'chat-session-item' + (sess.key === activeSessionKey ? ' active' : '');
    const displayTitle = sess.title || sess.preview || sess.key;
    const updatedStr = sess.last_update ? new Date(sess.last_update).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '';

    li.innerHTML = `
      <div class="chat-session-item-top">
        <span class="chat-session-item-title" title="${escapeHTML(displayTitle)}">${escapeHTML(displayTitle)}</span>
        <div class="chat-session-item-actions">
          <button class="btn-matrix chat-icon-btn chat-rename-btn" title="Rename">✎</button>
          <button class="btn-matrix btn-danger chat-icon-btn chat-delete-btn" title="Delete">×</button>
        </div>
      </div>
      <div class="chat-session-item-meta">
        <span>${escapeHTML(String(sess.turn_count || 0))} msgs</span>
        <span>${escapeHTML(updatedStr)}</span>
      </div>
    `;

    li.addEventListener('click', (e) => {
      if (e.target.closest('.chat-icon-btn')) return;
      selectChatSession(sess.key);
    });
    li.querySelector('.chat-rename-btn')?.addEventListener('click', (e) => {
      e.stopPropagation();
      renameChatSession(sess.key, sess.title || '');
    });
    li.querySelector('.chat-delete-btn')?.addEventListener('click', (e) => {
      e.stopPropagation();
      deleteChatSession(sess.key);
    });
    listEl.appendChild(li);
  });
}

async function selectChatSession(key) {
  const detail = await fetchJSON(`/sessions/${encodeURIComponent(key)}`);
  if (!detail) return;
  chatMessages = hydrateSessionMessages(detail.messages);
  setActiveSession(detail.key, detail.title || detail.key);
  renderChat();
}

async function createNewChatSession(initialTitle) {
  let title = initialTitle;
  if (title === undefined) {
    const input = prompt('Name for new chat session (optional):', '');
    if (input === null) return;
    title = input.trim();
  }
  const created = await fetchJSON('/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title: title || '' })
  });
  if (!created || !created.key) return;
  chatMessages = hydrateSessionMessages([]);
  setActiveSession(created.key, created.title || created.key);
  renderChat();
  showToast(`NEW CHAT CREATED: ${created.title || created.key}`, 'success');
  await loadChatSessions();
}

async function renameChatSession(key, currentTitle) {
  const nextTitle = prompt('Rename chat session:', currentTitle || '');
  if (nextTitle === null) return;
  const updated = await fetchJSON(`/sessions/${encodeURIComponent(key)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title: nextTitle.trim() })
  });
  if (!updated) return;
  if (key === activeSessionKey) {
    setActiveSession(key, updated.title || key);
  }
  showToast('SESSION_RENAMED', 'success');
  await loadChatSessions();
}

async function deleteChatSession(key) {
  if (!confirm(`Delete chat session "${key}" and its persisted history?`)) return;
  const res = await fetchJSON(`/sessions/${encodeURIComponent(key)}`, { method: 'DELETE' });
  if (!res || !res.deleted) return;
  showToast(`SESSION_DELETED: ${key}`, 'success');
  chatSessions = chatSessions.filter(s => s.key !== key);
  if (key === activeSessionKey) {
    if (chatSessions.length > 0) {
      await selectChatSession(chatSessions[0].key);
    } else {
      const freshKey = 'mc-' + Date.now();
      chatMessages = hydrateSessionMessages([]);
      setActiveSession(freshKey, 'NEW_SESSION');
      renderChat();
    }
  }
  await loadChatSessions();
}

// --- Live Provider Routing & Failover Observability ---
async function loadProviderRouting() {
  const snap = await fetchJSON('/providers/routing');
  if (snap) renderProviderRouting(snap);
}

function renderProviderRouting(snap) {
  if (!snap) return;
  const endpoints = Array.isArray(snap.endpoints) ? snap.endpoints : [];
  const failovers = Array.isArray(snap.recent_failovers) ? snap.recent_failovers : [];
  const total = snap.total_endpoints || endpoints.length;
  const healthy = typeof snap.healthy_endpoints === 'number' ? snap.healthy_endpoints : 0;
  const activeProv = snap.active_provider || (endpoints[0] && endpoints[0].provider) || '--';
  const activeModel = snap.active_model || (endpoints[0] && endpoints[0].model) || '--';

  const pill = document.getElementById('topbarProviderBadge');
  const pillText = document.getElementById('topbarProviderText');
  if (pill && pillText) {
    pillText.textContent = `LLM: ${activeProv} / ${activeModel} (${healthy}/${total})`;
    pill.classList.remove('state-degraded', 'state-down');
    if (total > 0 && healthy === 0) {
      pill.classList.add('state-down');
    } else if (total > 0 && healthy < total) {
      pill.classList.add('state-degraded');
    }
  }

  const activeVal = document.getElementById('routingActiveVal');
  const stratVal = document.getElementById('routingStrategyVal');
  const healthyVal = document.getElementById('routingHealthyVal');
  const failVal = document.getElementById('routingFailoversVal');
  if (activeVal) activeVal.textContent = `${activeProv} / ${activeModel}`;
  if (stratVal) stratVal.textContent = String(snap.strategy || 'single').toUpperCase();
  if (healthyVal) healthyVal.textContent = `${healthy} / ${total}`;
  if (failVal) failVal.textContent = String(snap.total_failovers || 0);

  const tbody = document.getElementById('routingEndpointsBody');
  if (tbody) {
    tbody.innerHTML = '';
    if (endpoints.length === 0) {
      tbody.innerHTML = '<tr><td colspan="6" class="empty-state">No LLM endpoints registered.</td></tr>';
    } else {
      endpoints.forEach(ep => {
        const state = String(ep.state || 'healthy').toLowerCase();
        const cdSec = Number(ep.cooldown_remaining_sec || 0);
        let stateText = state.toUpperCase();
        if ((state === 'cooldown' || state === 'open') && cdSec > 0) {
          stateText = `${stateText} (${cdSec}s)`;
        }
        const isActive = ep.id && ep.id === snap.active_endpoint_id;
        const tr = document.createElement('tr');
        tr.innerHTML = `
          <td><span class="agent-id">${escapeHTML(String(ep.id || ''))}</span>${isActive ? ' <span class="badge">ACTIVE</span>' : ''}</td>
          <td><strong>${escapeHTML(String(ep.provider || ''))}</strong><div style="font-size:0.74rem; color:var(--matrix-dim);">${escapeHTML(String(ep.model || ''))}</div></td>
          <td><code>${escapeHTML(String(ep.key_masked || '(none)'))}</code></td>
          <td><span class="routing-state-badge state-${escapeHTML(state)}">${escapeHTML(stateText)}</span></td>
          <td>${escapeHTML(String(ep.total_requests || 0))} / ${escapeHTML(String(ep.total_failures || 0))}</td>
          <td style="font-size:0.76rem; color:var(--matrix-dim); max-width:260px; word-break:break-word;">${escapeHTML(String(ep.last_error || '—'))}</td>
        `;
        tbody.appendChild(tr);
      });
    }
  }

  const feedEl = document.getElementById('routingFailoversList');
  if (feedEl) {
    if (failovers.length === 0) {
      feedEl.className = 'failover-feed empty-state';
      feedEl.textContent = 'No failovers recorded — primary endpoint healthy.';
    } else {
      feedEl.className = 'failover-feed';
      feedEl.innerHTML = failovers.slice().reverse().slice(0, 12).map(ev => {
        const ts = ev.timestamp ? new Date(ev.timestamp).toLocaleTimeString() : '';
        const codeStr = ev.status_code ? ` HTTP ${ev.status_code}` : '';
        const cdStr = ev.cooldown_sec ? ` · cooldown ${ev.cooldown_sec}s` : '';
        return `
          <div class="failover-feed-item">
            <span><strong>${escapeHTML(String(ev.from_id || ''))}</strong> → <strong>${escapeHTML(String(ev.to_id || ''))}</strong> (${escapeHTML(String(ev.reason || ''))}${escapeHTML(codeStr)}${escapeHTML(cdStr)})</span>
            <span style="color:var(--matrix-dim);">${escapeHTML(ts)}</span>
          </div>
        `;
      }).join('');
    }
  }
}

document.addEventListener('DOMContentLoaded', () => {
  document.getElementById('newChatBtn')?.addEventListener('click', () => createNewChatSession());
  document.getElementById('chatSessionFilter')?.addEventListener('input', renderChatSessionsSidebar);
  document.getElementById('renameActiveChatBtn')?.addEventListener('click', () => {
    const cur = chatSessions.find(s => s.key === activeSessionKey);
    renameChatSession(activeSessionKey, cur ? cur.title : '');
  });
  document.getElementById('deleteActiveChatBtn')?.addEventListener('click', () => deleteChatSession(activeSessionKey));
  document.getElementById('refreshRoutingBtn')?.addEventListener('click', loadProviderRouting);
  document.getElementById('topbarProviderBadge')?.addEventListener('click', () => {
    document.querySelector('[data-target="dashboard"]')?.click();
    loadProviderRouting();
    document.getElementById('providerRoutingCard')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  });
});
