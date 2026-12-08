(function() {
    const palette = document.getElementById('commandPalette');
    const input = document.getElementById('paletteInput');
    const results = document.getElementById('paletteResults');
    let selectedIndex = -1;
    let filteredItems = [];

    const ACTIONS = [
        { id: 'nav-dashboard', text: 'GO TO DASHBOARD', type: 'NAV', action: () => document.querySelector('[data-target="dashboard"]').click() },
        { id: 'nav-swarm', text: 'GO TO SWARM MGMT', type: 'NAV', action: () => document.querySelector('[data-target="swarm"]').click() },
        { id: 'nav-skills', text: 'GO TO SKILLS LIB', type: 'NAV', action: () => document.querySelector('[data-target="skills"]').click() },
        { id: 'nav-terminal', text: 'GO TO TERMINAL', type: 'NAV', action: () => document.querySelector('[data-target="chat"]').click() },
        { id: 'cmd-new-chat', text: 'NEW CHAT SESSION', type: 'CMD', action: () => {
            document.querySelector('[data-target="chat"]').click();
            if (typeof createNewChatSession === 'function') createNewChatSession();
        }},
        { id: 'nav-routing', text: 'VIEW PROVIDER ROUTING HEALTH', type: 'NAV', action: () => {
            document.querySelector('[data-target="dashboard"]').click();
            if (typeof loadProviderRouting === 'function') loadProviderRouting();
            document.getElementById('providerRoutingCard')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
        }},
        { id: 'nav-docs', text: 'GO TO MEMORY DOCS', type: 'NAV', action: () => document.querySelector('[data-target="docs"]').click() },
        { id: 'ui-drawer', text: 'TOGGLE GLOBAL DRAWER', type: 'UI', action: () => document.getElementById('drawerToggle').click() },
        { id: 'theme-matrix', text: 'SET THEME: MATRIX', type: 'THEME', action: () => setTheme('matrix') },
        { id: 'theme-zion', text: 'SET THEME: ZION', type: 'THEME', action: () => setTheme('zion') },
        { id: 'theme-neuromancer', text: 'SET THEME: NEUROMANCER', type: 'THEME', action: () => setTheme('neuromancer') },
        { id: 'cmd-terminate', text: 'TERMINATE ALL AGENTS', type: 'CMD', action: async () => {
            if(confirm('TERMINATE ALL ACTIVE AGENTS?')) {
                const data = await fetchJSON('/agents');
                if (data && data.agents) {
                    for (const a of data.agents) {
                       if (!a.is_primary) await fetchJSON(`/agents/${encodeURIComponent(a.id)}`, { method: 'DELETE' });
                    }
                    showToast('ALL SUB-AGENTS TERMINATED', 'success');
                    loadAgents();
                }
            }
        }},
        { id: 'nav-reasoning', text: 'OPEN REASONING MEMORY', type: 'NAV', action: () => document.querySelector('[data-target="reasoning"]').click() },
        { id: 'nav-business', text: 'OPEN BUSINESS ROI & GOVERNANCE', type: 'NAV', action: () => document.querySelector('[data-target="business"]').click() },
        { id: 'cmd-toggle-memory', text: 'TOGGLE REASONING MEMORY', type: 'CMD', action: () => {
            const t = document.getElementById('memEnabledToggle');
            if (t) { t.checked = !t.checked; saveBusinessConfig(); }
        }},
        { id: 'cmd-review-approvals', text: 'REVIEW PENDING APPROVALS', type: 'CMD', action: () => {
            document.querySelector('[data-target="business"]').click();
            loadApprovals();
        }},
        { id: 'cmd-replay-dlq', text: 'REPLAY ALL DLQ WEBHOOKS', type: 'CMD', action: async () => {
            const d = await fetchJSON('/business/dlq');
            if (d && d.entries) {
                for (const item of d.entries) {
                    await fetchJSON(`/business/dlq/${encodeURIComponent(item.id)}/replay`, { method: 'POST' });
                }
                showToast('DLQ_REPLAY_BATCH_COMPLETE', 'success');
                loadDLQ();
            }
        }},
        { id: 'cmd-prune-memory', text: 'PRUNE EPISODIC MEMORY (FAILED)', type: 'CMD', action: async () => {
            const r = await fetchJSON('/memory/episodes/prune-failed', { method: 'POST' });
            if (r) { showToast(`PRUNED_${r.pruned}_FAILED_EPISODES`, 'success'); loadReasoningMemory(); }
        }},
        { id: 'cmd-guardrails', text: 'CONFIGURE BUDGET GUARDRAILS', type: 'CMD', action: () => document.querySelector('[data-target="business"]').click() },
        { id: 'cmd-reload', text: 'RELOAD MISSION CONTROL', type: 'CMD', action: () => window.location.reload() }
    ];

    window.addEventListener('keydown', (e) => {
        if ((e.ctrlKey || e.metaKey) && e.key === ' ') {
            e.preventDefault();
            togglePalette();
        }
        if (e.key === 'Escape' && palette.classList.contains('active')) {
            togglePalette();
        }
    });

    function togglePalette() {
        palette.classList.toggle('active');
        if (palette.classList.contains('active')) {
            input.value = '';
            input.focus();
            renderResults('');
        }
    }

    input.addEventListener('input', (e) => {
        renderResults(e.target.value);
    });

    input.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowDown') {
            e.preventDefault();
            selectedIndex = Math.min(selectedIndex + 1, filteredItems.length - 1);
            updateSelection();
        } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            selectedIndex = Math.max(selectedIndex - 1, 0);
            updateSelection();
        } else if (e.key === 'Enter') {
            e.preventDefault();
            if (selectedIndex >= 0) executeItem(filteredItems[selectedIndex]);
        }
    });

    async function renderResults(query) {
        const q = query.toLowerCase();

        // Combine static actions with dynamic results if needed
        filteredItems = ACTIONS.filter(item => item.text.toLowerCase().includes(q));

        // Add dynamic file search if in docs tab or as global
        if (q.length > 1) {
            try {
                const fileData = await fetchJSON('/files');
                if (fileData && fileData.files) {
                    const matches = fileData.files
                        .filter(f => f.name.toLowerCase().includes(q))
                        .map(f => ({
                            id: `file-${f.path}`,
                            text: `OPEN: ${f.name}`,
                            type: 'FILE',
                            action: () => {
                                document.querySelector('[data-target="docs"]').click();
                                loadFileContent(f.path);
                            }
                        }));
                    filteredItems = [...filteredItems, ...matches];
                }
            } catch (err) { /* ignore */ }
        }

        results.innerHTML = '';
        filteredItems.forEach((item) => {
            const el = document.createElement('div');
            el.className = 'palette-item';

            const textSpan = document.createElement('span');
            textSpan.className = 'palette-text';
            textSpan.textContent = item.text;

            const typeSpan = document.createElement('span');
            typeSpan.className = 'palette-type';
            typeSpan.textContent = item.type;

            el.appendChild(textSpan);
            el.appendChild(typeSpan);
            el.onclick = () => executeItem(item);
            results.appendChild(el);
        });

        selectedIndex = filteredItems.length > 0 ? 0 : -1;
        updateSelection();
    }

    function updateSelection() {
        const items = results.querySelectorAll('.palette-item');
        items.forEach((item, i) => {
            item.classList.toggle('selected', i === selectedIndex);
            if (i === selectedIndex) item.scrollIntoView({ block: 'nearest' });
        });
    }

    function executeItem(item) {
        if (item && item.action) {
            item.action();
            togglePalette();
        }
    }

    function setTheme(theme) {
        document.body.className = 'matrix-theme';
        if (theme !== 'matrix') document.body.classList.add(`${theme}-theme`);
        localStorage.setItem('rdx_theme', theme);
        showToast(`THEME_UPDATED: ${theme.toUpperCase()}`, 'success');
    }

    // Load persisted theme
    const savedTheme = localStorage.getItem('rdx_theme');
    if (savedTheme) {
        setTheme(savedTheme);
    }
})();
