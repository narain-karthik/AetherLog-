/* -------------------------------------------------------------
 * EventFlow Frontend Controller (app.js)
 * Manages state, API queries, Chart.js, and interaction.
 * ------------------------------------------------------------- */

// API Base URL (Relative to host)
const API_BASE = "";

// App State
let state = {
    activeView: 'dashboard',
    selectedServer: '',
    servers: [],
    monitoredLogs: [],
    selectedLog: 'Application',
    events: [],
    stats: null,
    // Filters
    levels: [1, 2, 3, 4, 0], // Default: All levels selected
    search: '',
    eventId: '',
    provider: '',
    timeframe: '',
    // Pagination
    limit: 50,
    beforeRecordId: null,
    loadingMore: false,
    hasMore: true,
    // Charts
    distChart: null,
    overviewChart: null
};

// Initialize Application
document.addEventListener("DOMContentLoaded", () => {
    // Start Clock
    initClock();
    
    // Fetch servers list, logs list & stats
    fetchServers();
    fetchMonitoredLogs();
    fetchDashboardStats();
    fetchRecentIssues();

    // Default filters view levels checkbox alignment
    syncLevelButtons();

    // Periodically refresh servers status
    setInterval(fetchServers, 20000);
});

// Fetch servers list from API
async function fetchServers() {
    const listEl = document.getElementById("sidebar-servers-list");
    if (!listEl) return;
    try {
        const res = await fetch(`${API_BASE}/api/agents`);
        if (!res.ok) throw new Error("Failed to fetch servers");
        const servers = await res.json();
        
        state.servers = servers;
        if (!state.selectedServer && servers.length > 0) {
            state.selectedServer = servers[0].SystemName;
            // Trigger fetches with the selected server resolved
            fetchMonitoredLogs();
            fetchDashboardStats();
            fetchRecentIssues();
        }
        
        // Populate sidebar
        listEl.innerHTML = "";
        servers.forEach(server => {
            const li = document.createElement("li");
            if (server.SystemName === state.selectedServer) {
                li.className = "active";
            }
            
            let statusColor = "online";
            if (server.Status === "Critical") statusColor = "offline";
            else if (server.Status === "Warning") statusColor = "warning";
            else if (server.Status === "Offline") statusColor = "offline";
            
            li.onclick = () => selectServer(server.SystemName);
            
            li.innerHTML = `
                <span style="display: flex; align-items: center; gap: 8px;">
                    <span class="status-indicator ${statusColor}" style="width: 6px; height: 6px; display: inline-block;"></span>
                    ${server.SystemName}
                </span>
                <span class="log-badge">${server.IPAddress}</span>
            `;
            listEl.appendChild(li);
        });
    } catch (err) {
        console.error("Failed to fetch servers list: ", err);
    }
}

// Select active server context
function selectServer(serverName) {
    state.selectedServer = serverName;
    
    // Refresh servers list to update active highlight
    fetchServers();
    
    // Refresh logs, stats, and issues for the selected server
    fetchMonitoredLogs();
    fetchDashboardStats();
    fetchRecentIssues();
    
    // If active view is Event Viewer, reload logs
    if (state.activeView === 'viewer') {
        loadActiveLogEvents(false);
    }
}

// Clock widget
function initClock() {
    const timeEl = document.getElementById("current-time");
    const updateTime = () => {
        const now = new Date();
        timeEl.textContent = now.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
    };
    updateTime();
    setInterval(updateTime, 1000);
}

// Switch Views (Dashboard vs Event Viewer)
function switchView(viewName) {
    state.activeView = viewName;
    
    // Update navigation styles
    document.querySelectorAll(".nav-item").forEach(item => item.classList.remove("active"));
    document.getElementById(`nav-${viewName}`).classList.add("active");
    
    // Toggle content panes
    document.querySelectorAll(".content-view").forEach(pane => pane.classList.remove("active"));
    document.getElementById(`view-${viewName}`).classList.add("active");
    
    // Update Titles
    const pageTitle = document.getElementById("page-title");
    const pageSubtitle = document.getElementById("page-subtitle");
    
    if (viewName === 'dashboard') {
        pageTitle.textContent = "System Dashboard";
        pageSubtitle.textContent = "Overview of system health and active event logs";
        // Refresh dashboard data
        fetchDashboardStats();
        fetchRecentIssues();
    } else {
        pageTitle.textContent = "Event Viewer";
        pageSubtitle.textContent = "Browse and search Windows Event logs";
        // Query events for the selected log
        loadActiveLogEvents(false);
    }
    
    closeDetailDrawer();
}

// Fetch logs list from API
async function fetchMonitoredLogs() {
    const listEl = document.getElementById("sidebar-logs-list");
    try {
        const res = await fetch(`${API_BASE}/api/logs?system=${encodeURIComponent(state.selectedServer)}`);
        if (!res.ok) throw new Error("Failed to fetch logs");
        const logs = await res.json();
        
        state.monitoredLogs = logs;
        
        // Populate sidebar
        listEl.innerHTML = "";
        
        if (logs.length === 0) {
            listEl.innerHTML = `<li style="pointer-events: none; justify-content: center; color: var(--text-muted);">No active logs found</li>`;
            return;
        }

        logs.forEach(log => {
            const sizeMB = (log.FileSize / (1024 * 1024)).toFixed(1);
            const li = document.createElement("li");
            li.id = `sidebar-log-${log.LogName.replace(/[^a-zA-Z0-9]/g, '_')}`;
            li.innerHTML = `
                <span>${log.LogName}</span>
                <span class="log-badge">${formatCount(log.RecordCount)}</span>
            `;
            li.onclick = () => selectLog(log.LogName);
            listEl.appendChild(li);
        });

        // Highlight active log in sidebar
        updateSidebarActiveHighlight();
        
        // Update connection status
        document.getElementById("connection-status").textContent = "Connected to LocalHost";
    } catch (err) {
        console.error(err);
        listEl.innerHTML = `<li style="pointer-events: none; justify-content: center; color: var(--severity-critical);">Failed to load logs</li>`;
        document.getElementById("connection-status").textContent = "Connection Error";
        document.getElementById("connection-status").parentElement.previousElementSibling.className = "status-indicator offline";
    }
}

// Helper to format counts beautifully (e.g. 15.2k)
function formatCount(num) {
    if (num >= 1000000) return (num / 1000000).toFixed(1) + 'M';
    if (num >= 1000) return (num / 1000).toFixed(1) + 'k';
    return num;
}

// Helper to format bytes beautifully
function formatBytes(bytes) {
    if (bytes === 0) return '0 B';
    const k = 1024;
    const sizes = ['B', 'KB', 'MB', 'GB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return parseFloat((bytes / Math.pow(k, i)).toFixed(1)) + ' ' + sizes[i];
}

// Select specific log and load it
function selectLog(logName) {
    state.selectedLog = logName;
    updateSidebarActiveHighlight();
    
    // Set headers
    document.getElementById("active-log-name").textContent = logName;
    
    const activeLogInfo = state.monitoredLogs.find(l => l.LogName === logName);
    if (activeLogInfo) {
        document.getElementById("active-log-count").textContent = activeLogInfo.RecordCount.toLocaleString();
        document.getElementById("active-log-size").textContent = formatBytes(activeLogInfo.FileSize);
    } else {
        document.getElementById("active-log-count").textContent = "-";
        document.getElementById("active-log-size").textContent = "-";
    }
    
    // Switch view to viewer if not already there
    if (state.activeView !== 'viewer') {
        switchView('viewer');
    } else {
        loadActiveLogEvents(false);
    }
}

function updateSidebarActiveHighlight() {
    document.querySelectorAll(".monitored-logs-list li").forEach(li => li.classList.remove("active"));
    const activeLi = document.getElementById(`sidebar-log-${state.selectedLog.replace(/[^a-zA-Z0-9]/g, '_')}`);
    if (activeLi) activeLi.classList.add("active");
}

// Query Events for Selected Log
async function loadActiveLogEvents(append = false) {
    const tableBody = document.getElementById("event-table-body");
    const overlay = document.getElementById("table-state-el");
    const overlayMsg = document.getElementById("table-state-msg");
    const loadMoreBtn = document.getElementById("load-more-btn");
    
    if (!append) {
        tableBody.innerHTML = "";
        overlay.style.display = "flex";
        const spinner = overlay.querySelector(".spinner");
        if (spinner) spinner.style.display = "block";
        overlayMsg.textContent = "Retrieving event logs...";
        state.beforeRecordId = null;
        state.events = [];
    } else {
        state.loadingMore = true;
        loadMoreBtn.disabled = true;
        loadMoreBtn.innerHTML = `<i class="fa-solid fa-spinner fa-spin"></i> Loading...`;
    }

    try {
        // Construct query parameters
        const params = new URLSearchParams();
        params.append("system", state.selectedServer);
        params.append("log", state.selectedLog);
        params.append("limit", state.limit);
        
        if (state.levels.length > 0) {
            params.append("levels", state.levels.join(","));
        }
        if (state.search) {
            params.append("search", state.search);
        }
        if (state.eventId) {
            params.append("eventId", state.eventId);
        }
        if (state.provider) {
            params.append("provider", state.provider);
        }
        if (state.timeframe) {
            params.append("timeframe", state.timeframe);
        }
        if (state.beforeRecordId) {
            params.append("beforeRecordId", state.beforeRecordId);
        }

        const res = await fetch(`${API_BASE}/api/events?${params.toString()}`);
        if (!res.ok) throw new Error("Failed to fetch events from server");
        
        const newEvents = await res.json();
        
        if (append) {
            state.events = state.events.concat(newEvents);
        } else {
            state.events = newEvents;
        }

        // Render rows
        renderEventRows(newEvents, append);
        
        // Hide loader overlay
        overlay.style.display = "none";
        
        // Check if we have more pages
        if (newEvents.length === state.limit) {
            state.hasMore = true;
            loadMoreBtn.style.display = "inline-flex";
            loadMoreBtn.disabled = false;
            loadMoreBtn.innerHTML = `<i class="fa-solid fa-angles-down"></i> Load More Events`;
            // Track last record id for paging
            state.beforeRecordId = newEvents[newEvents.length - 1].RecordId;
        } else {
            state.hasMore = false;
            loadMoreBtn.style.display = "none";
        }
        
        // Update pagination info
        document.getElementById("pagination-info-text").textContent = `Showing ${state.events.length} events`;

        if (state.events.length === 0) {
            overlay.style.display = "flex";
            const spinner = overlay.querySelector(".spinner");
            if (spinner) spinner.style.display = "none";
            overlayMsg.innerHTML = `<i class="fa-solid fa-folder-open" style="font-size: 2rem; margin-bottom: 8px;"></i> No events match the active filters`;
        }

    } catch (err) {
        console.error(err);
        overlay.style.display = "flex";
        overlayMsg.innerHTML = `<i class="fa-solid fa-circle-exclamation" style="font-size: 2rem; color: var(--severity-critical); margin-bottom: 8px;"></i> Failed to query system events`;
        loadMoreBtn.style.display = "none";
    } finally {
        state.loadingMore = false;
    }
}

// Render event rows inside table body
function renderEventRows(eventList, append) {
    const tableBody = document.getElementById("event-table-body");
    
    eventList.forEach(event => {
        const tr = document.createElement("tr");
        tr.onclick = () => openDetailDrawer(event);
        
        // Determine badge style
        let badgeClass = "info";
        let levelText = event.LevelDisplayName || "Information";
        if (event.Level === 1) { badgeClass = "critical"; levelText = "Critical"; }
        else if (event.Level === 2) { badgeClass = "error"; levelText = "Error"; }
        else if (event.Level === 3) { badgeClass = "warning"; levelText = "Warning"; }
        
        // Clean summary message
        const summary = event.Message ? event.Message.split('\n')[0] : 'No message description available';
        const formattedDate = new Date(event.TimeCreated).toLocaleString();

        tr.innerHTML = `
            <td>${event.RecordId}</td>
            <td>${event.Id}</td>
            <td><span class="badge ${badgeClass}">${levelText}</span></td>
            <td>${event.ProviderName}</td>
            <td>${formattedDate}</td>
            <td title="${event.Message || ''}">${escapeHtml(summary)}</td>
        `;
        tableBody.appendChild(tr);
    });
}

function escapeHtml(text) {
    if (!text) return "";
    return text
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#039;");
}

// Pagination handler
function loadMoreEvents() {
    if (state.loadingMore || !state.hasMore) return;
    loadActiveLogEvents(true);
}

// Filter panel controls
function toggleLevelFilter(button) {
    button.classList.toggle("active");
    
    // Update state levels
    const levelStr = button.getAttribute("data-level");
    const levelsArr = levelStr.split(",").map(Number);
    
    if (button.classList.contains("active")) {
        levelsArr.forEach(l => {
            if (!state.levels.includes(l)) state.levels.push(l);
        });
    } else {
        state.levels = state.levels.filter(l => !levelsArr.includes(l));
    }
}

function syncLevelButtons() {
    document.querySelectorAll(".lvl-btn").forEach(btn => {
        const levelStr = btn.getAttribute("data-level");
        const levelsArr = levelStr.split(",").map(Number);
        
        const allPresent = levelsArr.every(l => state.levels.includes(l));
        if (allPresent) {
            btn.classList.add("active");
        } else {
            btn.classList.remove("active");
        }
    });
}

function applyFilters() {
    state.search = document.getElementById("event-search-input").value.trim();
    state.eventId = document.getElementById("event-id-input").value.trim();
    state.provider = document.getElementById("event-source-input").value.trim();
    state.timeframe = document.getElementById("event-timeframe-select").value;
    
    // Toggle search clear button
    const clearBtn = document.getElementById("clear-search-btn");
    if (state.search) {
        clearBtn.style.display = "block";
    } else {
        clearBtn.style.display = "none";
    }
    
    loadActiveLogEvents(false);
}

function handleSearchKey(event) {
    if (event.key === "Enter") {
        applyFilters();
    }
}

function clearSearch() {
    document.getElementById("event-search-input").value = "";
    document.getElementById("clear-search-btn").style.display = "none";
    state.search = "";
    loadActiveLogEvents(false);
}

function resetFilters() {
    document.getElementById("event-search-input").value = "";
    document.getElementById("event-id-input").value = "";
    document.getElementById("event-source-input").value = "";
    document.getElementById("event-timeframe-select").value = "";
    document.getElementById("clear-search-btn").style.display = "none";
    
    state.levels = [1, 2, 3, 4, 0]; // Reset to all levels
    state.search = "";
    state.eventId = "";
    state.provider = "";
    state.timeframe = "";
    
    syncLevelButtons();
    loadActiveLogEvents(false);
}

// Inspect / Detail Drawer Management
let activeDrawerTab = 'general';
let currentInspectedEvent = null;

function openDetailDrawer(event) {
    currentInspectedEvent = event;
    
    // Update drawer layout elements
    const drawer = document.getElementById("event-detail-drawer");
    const overlay = document.getElementById("drawer-overlay-el");
    
    drawer.classList.add("active");
    overlay.classList.add("active");
    
    // Set properties
    let badgeClass = "info";
    let levelText = event.LevelDisplayName || "Information";
    if (event.Level === 1) { badgeClass = "critical"; levelText = "Critical"; }
    else if (event.Level === 2) { badgeClass = "error"; levelText = "Error"; }
    else if (event.Level === 3) { badgeClass = "warning"; levelText = "Warning"; }
    
    const badgeEl = document.getElementById("detail-badge");
    badgeEl.className = `drawer-badge ${badgeClass}`;
    badgeEl.textContent = levelText;
    
    document.getElementById("detail-subtitle").textContent = `Record ID: ${event.RecordId}`;
    document.getElementById("prop-event-id").textContent = event.Id;
    document.getElementById("prop-source").textContent = event.ProviderName;
    document.getElementById("prop-log-name").textContent = state.selectedLog;
    document.getElementById("prop-level").textContent = `${levelText} (${event.Level})`;
    document.getElementById("prop-date").textContent = new Date(event.TimeCreated).toLocaleString();
    document.getElementById("prop-computer").textContent = state.selectedServer;
    document.getElementById("prop-message").textContent = event.Message || "No detailed description available.";
    
    // Reset tabs
    switchDrawerTab('general');
    
    // Prepare XML code
    document.getElementById("detail-xml-code").textContent = "Loading raw XML details from server...";
}

function closeDetailDrawer() {
    document.getElementById("event-detail-drawer").classList.remove("active");
    document.getElementById("drawer-overlay-el").classList.remove("active");
    currentInspectedEvent = null;
}

function switchDrawerTab(tabName) {
    activeDrawerTab = tabName;
    
    // Update tab header active class
    document.querySelectorAll(".drawer-tab").forEach(tab => {
        if (tab.getAttribute("data-tab") === tabName) {
            tab.classList.add("active");
        } else {
            tab.classList.remove("active");
        }
    });
    
    // Switch display panes
    document.querySelectorAll(".tab-pane").forEach(pane => {
        if (pane.id === `pane-${tabName}`) {
            pane.classList.add("active");
        } else {
            pane.classList.remove("active");
        }
    });
    
    // If switched to XML and it hasn't been fetched yet
    if (tabName === 'xml' && currentInspectedEvent) {
        fetchEventXml(currentInspectedEvent.RecordId);
    }
}

async function fetchEventXml(recordId) {
    try {
        const res = await fetch(`${API_BASE}/api/event/xml?system=${encodeURIComponent(state.selectedServer)}&log=${state.selectedLog}&recordId=${recordId}`);
        if (!res.ok) throw new Error("Failed to fetch event XML");
        const xmlText = await res.text();
        
        // Clean and format XML for readability
        document.getElementById("detail-xml-code").textContent = formatXmlString(xmlText);
    } catch (err) {
        console.error(err);
        document.getElementById("detail-xml-code").textContent = "Failed to load XML details: \n" + err.message;
    }
}

// Simple XML formatter helper
function formatXmlString(xml) {
    let formatted = '';
    let reg = /(>)(<)(\/*)/g;
    xml = xml.replace(reg, '$1\r\n$2$3');
    let pad = 0;
    xml.split('\r\n').forEach(node => {
        let indent = 0;
        if (node.match( /.+<\/\w[^>]*>$/ )) {
            indent = 0;
        } else if (node.match( /^<\/\w/ )) {
            if (pad !== 0) pad -= 1;
        } else if (node.match( /^<\w[^>]*[^\/]>$/ )) {
            indent = 1;
        } else {
            indent = 0;
        }

        let padding = '';
        for (let i = 0; i < pad; i++) {
            padding += '  ';
        }
        formatted += padding + node + '\r\n';
        pad += indent;
    });
    return formatted.trim();
}

function copyXmlToClipboard() {
    const xmlText = document.getElementById("detail-xml-code").textContent;
    navigator.clipboard.writeText(xmlText).then(() => {
        alert("Event XML copied to clipboard!");
    }).catch(err => {
        console.error("Could not copy XML: ", err);
    });
}

// Fetch Dashboard Stats and Render Charts
async function fetchDashboardStats() {
    try {
        const res = await fetch(`${API_BASE}/api/stats?system=${encodeURIComponent(state.selectedServer)}`);
        if (!res.ok) throw new Error("Failed to fetch stats");
        const stats = await res.json();
        
        state.stats = stats;
        
        // Aggregate totals for the cards
        let totalCritical = 0;
        let totalError = 0;
        let totalWarning = 0;
        let totalInfo = 0;
        
        stats.forEach(item => {
            totalCritical += item.Stats.Critical || 0;
            totalError += item.Stats.Error || 0;
            totalWarning += item.Stats.Warning || 0;
            totalInfo += item.Stats.Information || 0;
        });

        // Set card values
        document.getElementById("stat-critical").textContent = totalCritical.toLocaleString();
        document.getElementById("stat-error").textContent = totalError.toLocaleString();
        document.getElementById("stat-warning").textContent = totalWarning.toLocaleString();
        document.getElementById("stat-info").textContent = totalInfo.toLocaleString();
        
        // Update glow states for warning cards if errors exist
        animateCardGlows(totalCritical, totalError);

        // Render Charts
        renderDashboardCharts(stats);
    } catch (err) {
        console.error(err);
        // Set metrics to Error
        document.getElementById("stat-critical").textContent = "Err";
        document.getElementById("stat-error").textContent = "Err";
        document.getElementById("stat-warning").textContent = "Err";
        document.getElementById("stat-info").textContent = "Err";
    }
}

// Add animation pulse to cards with higher error counts
function animateCardGlows(criticals, errors) {
    const critCard = document.querySelector(".metric-card.critical");
    const errCard = document.querySelector(".metric-card.error");
    
    if (criticals > 0) {
        critCard.style.animation = "pulseGlow 2s infinite alternate";
    } else {
        critCard.style.animation = "none";
    }
    
    if (errors > 5) {
        errCard.style.animation = "pulseGlow 2.5s infinite alternate";
    } else {
        errCard.style.animation = "none";
    }
}

// Render Chart.js visual graphics
function renderDashboardCharts(statsData) {
    const isDark = document.body.classList.contains("dark-theme");
    const gridColor = isDark ? "rgba(255, 255, 255, 0.08)" : "rgba(0, 0, 0, 0.08)";
    const labelColor = isDark ? "#8e9bb0" : "#5f6368";

    // Chart 1: Distribution of logs
    const distCanvas = document.getElementById("distributionChart");
    if (state.distChart) state.distChart.destroy();
    
    // Prepare dataset
    const labels = statsData.map(d => d.Log);
    const criticals = statsData.map(d => d.Stats.Critical);
    const errors = statsData.map(d => d.Stats.Error);
    const warnings = statsData.map(d => d.Stats.Warning);
    
    state.distChart = new Chart(distCanvas, {
        type: 'bar',
        data: {
            labels: labels,
            datasets: [
                {
                    label: 'Critical',
                    data: criticals,
                    backgroundColor: '#ff3b30',
                    borderRadius: 6
                },
                {
                    label: 'Error',
                    data: errors,
                    backgroundColor: '#ff9500',
                    borderRadius: 6
                },
                {
                    label: 'Warning',
                    data: warnings,
                    backgroundColor: '#ffcc00',
                    borderRadius: 6
                }
            ]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            scales: {
                x: {
                    stacked: true,
                    grid: { display: false },
                    ticks: { color: labelColor, font: { family: 'Outfit' } }
                },
                y: {
                    stacked: true,
                    grid: { color: gridColor },
                    ticks: { color: labelColor, font: { family: 'Outfit' } }
                }
            },
            plugins: {
                legend: {
                    labels: { color: labelColor, font: { family: 'Outfit', weight: 'bold' } }
                }
            }
        }
    });

    // Chart 2: Overview of log size / count
    const overviewCanvas = document.getElementById("filesOverviewChart");
    if (state.overviewChart) state.overviewChart.destroy();

    const activeLogs = state.monitoredLogs.slice(0, 5);
    const logLabels = activeLogs.map(l => l.LogName);
    const logCounts = activeLogs.map(l => l.RecordCount);

    state.overviewChart = new Chart(overviewCanvas, {
        type: 'doughnut',
        data: {
            labels: logLabels,
            datasets: [{
                data: logCounts,
                backgroundColor: [
                    '#007aff',
                    '#8a2be2',
                    '#34c759',
                    '#ff9500',
                    '#ff3b30'
                ],
                borderWidth: isDark ? 2 : 1,
                borderColor: isDark ? '#0b0f19' : '#fff'
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: true,
            aspectRatio: 1.8,
            plugins: {
                legend: {
                    position: 'right',
                    labels: { color: labelColor, font: { family: 'Outfit' } }
                }
            },
            cutout: '65%'
        }
    });
}

// Fetch recent critical/error issues for Dashboard Feed
async function fetchRecentIssues() {
    const feedEl = document.getElementById("recent-issues-list");
    if (!state.selectedServer) return;
    try {
        let combined = [];
        const res = await fetch(`${API_BASE}/api/agent/detail?system=${encodeURIComponent(state.selectedServer)}`);
        if (res.ok) {
            const detail = await res.json();
            combined = detail.RecentIssues || [];
        }
        
        feedEl.innerHTML = "";
        if (combined.length === 0) {
            feedEl.innerHTML = `<div class="recent-event-loader">
                <i class="fa-solid fa-shield-halved" style="font-size: 1.5rem; color: var(--severity-success)"></i>
                <span>No critical or error issues recorded. Health looks good!</span>
            </div>`;
            return;
        }

        combined.forEach(event => {
            const date = new Date(event.TimeCreated);
            const timeStr = date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) + ' ' + date.toLocaleDateString();
            
            let itemClass = "error";
            let icon = "fa-triangle-exclamation";
            if (event.Level === 1) {
                itemClass = "critical";
                icon = "fa-circle-xmark";
            }

            const item = document.createElement("div");
            item.className = `recent-event-item ${itemClass}`;
            item.onclick = () => {
                // Select the source log in state and highlight it
                state.selectedLog = event.SourceLog || "System";
                updateSidebarActiveHighlight();
                openDetailDrawer(event);
            };

            item.innerHTML = `
                <div class="recent-event-left">
                    <div class="recent-event-meta">
                        <i class="fa-solid ${icon}"></i>
                        <span class="log-badge" style="margin-right: 6px;">${event.SourceLog || 'System'}</span>
                        <span class="source">${event.ProviderName}</span> &bull; ID ${event.Id}
                    </div>
                    <span class="recent-event-desc">${escapeHtml(event.Message)}</span>
                </div>
                <div class="recent-event-right">${timeStr}</div>
            `;
            feedEl.appendChild(item);
        });
    } catch (err) {
        console.error(err);
        feedEl.innerHTML = `<div style="text-align: center; color: var(--severity-critical); padding: 20px;">Failed to load system diagnostics feed.</div>`;
    }
}

// Export data (CSV or JSON)
function exportData(format) {
    if (state.events.length === 0) {
        alert("No event logs loaded in the table to export. Apply filters first!");
        return;
    }

    if (format === 'json') {
        const dataStr = "data:text/json;charset=utf-8," + encodeURIComponent(JSON.stringify(state.events, null, 2));
        const dlAnchor = document.createElement('a');
        dlAnchor.setAttribute("href", dataStr);
        dlAnchor.setAttribute("download", `${state.selectedLog}_export_${Date.now()}.json`);
        document.body.appendChild(dlAnchor);
        dlAnchor.click();
        dlAnchor.remove();
    } else if (format === 'csv') {
        // Build CSV columns
        const headers = ["RecordID", "EventID", "Level", "LevelName", "Source", "DateCreated", "Message"];
        const rows = state.events.map(e => [
            e.RecordId,
            e.Id,
            e.Level,
            e.LevelDisplayName || 'Information',
            e.ProviderName,
            e.TimeCreated,
            // Replace newlines and double quotes in message for CSV validity
            e.Message ? `"${e.Message.replace(/"/g, '""')}"` : '""'
        ]);
        
        let csvContent = "data:text/csv;charset=utf-8," 
            + headers.join(",") + "\n"
            + rows.map(r => r.join(",")).join("\n");
            
        const encodedUri = encodeURI(csvContent);
        const dlAnchor = document.createElement('a');
        dlAnchor.setAttribute("href", encodedUri);
        dlAnchor.setAttribute("download", `${state.selectedLog}_export_${Date.now()}.csv`);
        document.body.appendChild(dlAnchor);
        dlAnchor.click();
        dlAnchor.remove();
    }
}

// Toggle Theme (Dark/Light mode)
function toggleTheme() {
    const body = document.body;
    const themeIcon = document.getElementById("theme-icon");
    
    if (body.classList.contains("dark-theme")) {
        body.classList.replace("dark-theme", "light-theme");
        themeIcon.className = "fa-solid fa-moon";
    } else {
        body.classList.replace("light-theme", "dark-theme");
        themeIcon.className = "fa-solid fa-sun";
    }
    
    // Refresh chart colors
    if (state.stats) {
        renderDashboardCharts(state.stats);
    }
}

// Sidebar Log List filtering search
function toggleLogSearch() {
    const sc = document.getElementById("log-search-container");
    sc.classList.toggle("active");
    if (sc.classList.contains("active")) {
        document.getElementById("log-search-input").focus();
    }
}

function filterLogsList() {
    const query = document.getElementById("log-search-input").value.toLowerCase();
    document.querySelectorAll("#sidebar-logs-list li").forEach(li => {
        const text = li.querySelector("span").textContent.toLowerCase();
        if (text.includes(query)) {
            li.style.display = "flex";
        } else {
            li.style.display = "none";
        }
    });
}
