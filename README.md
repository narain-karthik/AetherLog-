# AetherLog 🚀
> **A Professional, Real-Time Distributed Windows Event Log Monitor & Dashboard**

AetherLog is a high-performance, single-executable web application designed to monitor and visualize Windows Event Logs. Built with a Go backend and a gorgeous, glassmorphic HTML5/CSS3 frontend, it provides system administrators with real-time insight into system health, log statistics, and warning indicators.

---

## 🌟 Key Features

*   **Premium Glassmorphic Dashboard**: Designed using modern styling tokens, backdrop blurs, glow states, and an interactive dark/light mode toggle.
*   **Dual-Chart Telemetry**: Real-time events distribution (last 24h) via Chart.js bar charts and circular doughnut charts summarizing log files.
*   **Performance-Optimized Querying**: Powered by background workers that query event logs every 60–120 seconds using thread-safe caching (`sync.RWMutex`), providing sub-millisecond page loads.
*   **Serialized PowerShell Bridge**: Execution is regulated by a global mutex to prevent process thrashing and CPU spikes.
*   **Deep Log Coverage**: Automatically monitors 7 critical Windows channels:
    *   `Application`
    *   `System`
    *   `Security`
    *   `Setup`
    *   `Windows PowerShell`
    *   `OpenSSH/Operational`
    *   `Microsoft-Windows-Diagnostics-Performance/Operational`
*   **Advanced Filtering & Exporting**: Custom XPath filtering, event ID searching, search indexing, and CSV/JSON export capabilities.

---

## 🛠️ Architecture (Push-Based Agent Architecture)

WinEvent Flow uses a firewall-friendly, push-based agent topology:

```mermaid
graph TD
    subgraph Windows Agent Nodes
        Agent1[Windows Server A - Agent Mode] -->|heartbeat POST /api/agent/report| Server
        Agent2[Windows Server B - Agent Mode] -->|heartbeat POST /api/agent/report| Server
    end
    subgraph Central Dashboard Server
        Server[Central Server Mode] -->|In-Memory Map Cache| LocalCache[(Agents State Store)]
        WebClient[Web Browser Console] -->|Query Server API /api/agents| Server
        WebClient -->|Get Log Stats /api/stats?system=...| Server
        Server -->|System Proxy Check| LocalCache
        Server -->|On-Demand Query Proxy| Agent1
    end
```

Remote agents collect their own log metrics and error events, pushing them to the central server every 60 seconds. The central server maintains a "last seen" cache state, and proxies granular query requests (like full event searches or XML inspection) back to the appropriate agent's port on-demand.

---

## 📁 File Structure

```text
Event Viwer/
├── main.go               # Dual-mode Go engine (Server / Agent)
├── eventviewer.exe       # Standalone compiled executable
├── web/                  # Front-end static assets (embedded inside the binary)
│   ├── index.html        # Glassmorphic layout structure
│   ├── style.css         # Modern styling rules and theme systems
│   └── app.js            # SPA state management, Chart.js logic, and API bindings
└── README.md             # Project documentation (this file)
```

---

## 🚀 Getting Started

### Prerequisites

*   **Operating System**: Windows 10 / 11 or Windows Server (2016+).
*   **Privileges**: Must run with **Administrator Access** to query restricted logs (e.g., Security, System).
*   **Go** (Optional): Go 1.20 or newer.

### Compiling from Source
```powershell
go build -o eventviewer.exe main.go
```

### Running as a Central Server
Run on the server node (binds port 8080 by default and serves the dashboard UI):
```powershell
.\eventviewer.exe -mode server -port 8080
```

### Running as a Remote Agent
Run on the remote machines you want to monitor (gathers telemetry and pushes to the server):
```powershell
.\eventviewer.exe -mode agent -server http://<server-ip-address>:8080 -port 8080
```

---

## 📈 API Endpoints

| Endpoint | Method | Mode | Description |
| :--- | :--- | :--- | :--- |
| `/api/agent/report` | `POST` | Server | Ingests JSON reports pushed from remote agents. |
| `/api/agents` | `GET` | Server | Returns list of all registered remote and local agents. |
| `/api/agent/detail` | `GET` | Server | Returns cached telemetry and recent issues for a given agent. |
| `/api/logs?system=...` | `GET` | Both | Returns active log files list and metadata. |
| `/api/stats?system=...` | `GET` | Both | Returns aggregated last 24h event statistics. |
| `/api/events?system=...`| `GET` | Both | Queries specific events (proxied if system is remote). |
| `/api/event/xml?system=...`| `GET` | Both | Retrieves full raw Event XML. |

---

## 🔧 Troubleshooting

### 1. No Data / Connection Offline
*   **Cause**: The application requires elevated rights to read system security channels.
*   **Solution**: Close the application, relaunch the terminal as **Administrator**, and run `.\eventviewer.exe` again.

### 2. Slow Response or PowerShell Memory Warnings (`OutOfMemoryException`)
*   **Cause**: Lingering or hung background PowerShell instances can consume the paging file on busy servers.
*   **Solution**: Run the following command in an administrator PowerShell window to terminate orphaned processes:
    ```powershell
    taskkill /F /IM powershell.exe
    ```
    The application's global sync mutex will safely resume telemetry gathering on the next background ticker interval.

### 3. Bind Error: "Only one usage of each socket address is normally permitted"
*   **Cause**: Another instance of `eventviewer.exe` is already running and listening on port `8080`.
*   **Solution**: Stop the background process using Task Manager or PowerShell before starting it in the foreground:
    ```powershell
    taskkill /F /IM eventviewer.exe
    ```

---

## 🔒 Security & Dynamic Networking Notes

*   **Intelligent IP Resolution**: The application automatically retrieves your system's actual network hostname (`os.Hostname`) and physical LAN IP address. It filters out all virtual adapters, loopbacks, and software subnets (e.g., WSL, Hyper-V vEthernet, VirtualBox, VMware, and Bluetooth adapters).
*   **Outbound-Only Ingest (Agent)**: Target servers only need outbound port access to the central server's port (e.g., `8080`), bypassing inbound firewall restrictions.
*   **0.0.0.0 Binding**: The server binds to `0.0.0.0` explicitly to listen on all interfaces, allowing remote agents to connect.
