package main

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)


//go:embed web/*
var webFiles embed.FS

var psMutex sync.Mutex

type EventRecord struct {
	Id               int    `json:"Id"`
	RecordId         int64  `json:"RecordId"`
	Level            int    `json:"Level"`
	LevelDisplayName string `json:"LevelDisplayName"`
	TimeCreated      string `json:"TimeCreated"`
	ProviderName     string `json:"ProviderName"`
	Message          string `json:"Message"`
	SourceLog        string `json:"SourceLog"`
}

type AgentReport struct {
	SystemName   string        `json:"SystemName"`
	IPAddress    string        `json:"IPAddress"`
	Status       string        `json:"Status"` // "Online", "Warning", "Critical", "Offline"
	LastSeen     time.Time     `json:"LastSeen"`
	Logs         []LogInfo     `json:"Logs"`
	Stats        []LogStat     `json:"Stats"`
	RecentIssues []EventRecord `json:"RecentIssues"`
}

var (
	agentsMu sync.RWMutex
	agents   = make(map[string]AgentReport)
)

func getLocalIP() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}

	var bestIP string
	bestScore := -1

	for _, iface := range interfaces {
		// Interface must be up and not loopback
		if (iface.Flags & net.FlagUp) == 0 {
			continue
		}
		if (iface.Flags & net.FlagLoopback) != 0 {
			continue
		}

		name := strings.ToLower(iface.Name)
		
		// Skip obviously virtual or special-purpose interfaces
		if strings.Contains(name, "wsl") || 
		   strings.Contains(name, "virtual") || 
		   strings.Contains(name, "vethernet") || 
		   strings.Contains(name, "hyper-v") ||
		   strings.Contains(name, "vmware") || 
		   strings.Contains(name, "virtualbox") || 
		   strings.Contains(name, "bluetooth") ||
		   strings.Contains(name, "pseudo") ||
		   strings.Contains(name, "teredo") ||
		   strings.Contains(name, "isatap") {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP
			if ip.IsLoopback() || ip.To4() == nil {
				continue
			}

			// Score the interface based on name
			score := 0
			if strings.Contains(name, "ethernet") || strings.Contains(name, "eth") {
				score = 3
			} else if strings.Contains(name, "wi-fi") || strings.Contains(name, "wlan") || strings.Contains(name, "wireless") {
				score = 2
			} else if strings.Contains(name, "local area") {
				score = 1
			}

			if score > bestScore {
				bestScore = score
				bestIP = ip.String()
			}
		}
	}

	if bestIP != "" {
		return bestIP
	}

	// Fallback to any non-loopback IPv4 address
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, address := range addrs {
			if ipnet, ok := address.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
				if ipnet.IP.To4() != nil {
					return ipnet.IP.String()
				}
			}
		}
	}

	return "127.0.0.1"
}

func getHostname() string {
	name, err := os.Hostname()
	if err != nil {
		return "Unknown-Host"
	}
	return name
}

func getLocalRecentIssues() []EventRecord {
	// Query recent System errors
	systemScript := `
$ErrorActionPreference = 'SilentlyContinue'
$events = @(Get-WinEvent -LogName "System" -FilterXPath "*[System[(Level=1 or Level=2)]]" -MaxEvents 10 -ErrorAction SilentlyContinue)
if ($events.Count -eq 0) { "[]" } else {
    $events | ForEach-Object {
        [PSCustomObject]@{
            Id = $_.Id
            RecordId = $_.RecordId
            Level = $_.Level
            LevelDisplayName = $_.LevelDisplayName
            TimeCreated = $_.TimeCreated.ToString('o')
            ProviderName = $_.ProviderName
            Message = $_.Message
        }
    } | ConvertTo-Json
}
`
	outputSys, err := runPowerShell(systemScript)
	var sysEvents []EventRecord
	if err == nil && len(bytes.TrimSpace(outputSys)) > 0 {
		_ = json.Unmarshal(outputSys, &sysEvents)
		for i := range sysEvents {
			sysEvents[i].SourceLog = "System"
		}
	}

	// Query recent Application errors
	appScript := `
$ErrorActionPreference = 'SilentlyContinue'
$events = @(Get-WinEvent -LogName "Application" -FilterXPath "*[System[(Level=1 or Level=2)]]" -MaxEvents 10 -ErrorAction SilentlyContinue)
if ($events.Count -eq 0) { "[]" } else {
    $events | ForEach-Object {
        [PSCustomObject]@{
            Id = $_.Id
            RecordId = $_.RecordId
            Level = $_.Level
            LevelDisplayName = $_.LevelDisplayName
            TimeCreated = $_.TimeCreated.ToString('o')
            ProviderName = $_.ProviderName
            Message = $_.Message
        }
    } | ConvertTo-Json
}
`
	outputApp, err := runPowerShell(appScript)
	var appEvents []EventRecord
	if err == nil && len(bytes.TrimSpace(outputApp)) > 0 {
		_ = json.Unmarshal(outputApp, &appEvents)
		for i := range appEvents {
			appEvents[i].SourceLog = "Application"
		}
	}

	combined := append(sysEvents, appEvents...)
	sort.Slice(combined, func(i, j int) bool {
		return combined[i].TimeCreated > combined[j].TimeCreated
	})

	if len(combined) > 10 {
		return combined[:10]
	}
	return combined
}


type LogInfo struct {
	LogName     string `json:"LogName"`
	RecordCount int64  `json:"RecordCount"`
	FileSize    int64  `json:"FileSize"`
}

type LogCache struct {
	mu   sync.RWMutex
	logs []LogInfo
}

var cache = &LogCache{
	logs: []LogInfo{
		{LogName: "Application", RecordCount: 0, FileSize: 0},
		{LogName: "System", RecordCount: 0, FileSize: 0},
		{LogName: "Security", RecordCount: 0, FileSize: 0},
		{LogName: "Setup", RecordCount: 0, FileSize: 0},
		{LogName: "Windows PowerShell", RecordCount: 0, FileSize: 0},
		{LogName: "OpenSSH/Operational", RecordCount: 0, FileSize: 0},
		{LogName: "Microsoft-Windows-Diagnostics-Performance/Operational", RecordCount: 0, FileSize: 0},
	},
}


type StatCount struct {
	Critical    int `json:"Critical"`
	Error       int `json:"Error"`
	Warning     int `json:"Warning"`
	Information int `json:"Information"`
}

type LogStat struct {
	Log   string    `json:"Log"`
	Stats StatCount `json:"Stats"`
}

type StatsCache struct {
	mu    sync.RWMutex
	stats []LogStat
}

var statsCache = &StatsCache{
	stats: []LogStat{
		{Log: "Application", Stats: StatCount{}},
		{Log: "System", Stats: StatCount{}},
		{Log: "Security", Stats: StatCount{}},
		{Log: "Setup", Stats: StatCount{}},
		{Log: "Windows PowerShell", Stats: StatCount{}},
		{Log: "OpenSSH/Operational", Stats: StatCount{}},
		{Log: "Microsoft-Windows-Diagnostics-Performance/Operational", Stats: StatCount{}},
	},
}


func (c *StatsCache) Set(stats []LogStat) {
	c.mu.Lock()
	c.stats = stats
	c.mu.Unlock()
}

func (c *StatsCache) Get() []LogStat {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.stats
}

func (c *LogCache) Set(logs []LogInfo) {
	c.mu.Lock()
	c.logs = logs
	c.mu.Unlock()
}

func (c *LogCache) Get() []LogInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.logs
}

func runPowerShell(script string) ([]byte, error) {
	psMutex.Lock()
	defer psMutex.Unlock()

	encoded := toUTF16LEBase64(script)
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return nil, fmt.Errorf("powershell error: %w, stderr: %s", err, stderr.String())
	}
	return stdout.Bytes(), nil
}

func toUTF16LEBase64(s string) string {
	runes := []rune(s)
	encoded := make([]byte, len(runes)*2)
	for i, r := range runes {
		encoded[i*2] = byte(r & 0xFF)
		encoded[i*2+1] = byte(r >> 8)
	}
	return base64.StdEncoding.EncodeToString(encoded)
}

func escapePSSingleQuote(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func isValidLogName(name string) bool {
	// Accept letters, numbers, hyphens, underscores, slashes, periods, spaces, and brackets
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '/' || r == '.' || r == ' ' || r == '(' || r == ')') {
			return false
		}
	}
	return true
}

func updateLogCache() {
	script := `
$ErrorActionPreference = 'SilentlyContinue'
$logs = @('Application', 'System', 'Security', 'Setup', 'Windows PowerShell', 'OpenSSH/Operational', 'Microsoft-Windows-Diagnostics-Performance/Operational')
Get-WinEvent -ListLog $logs -ErrorAction SilentlyContinue | 
    Where-Object { $_.RecordCount -gt 0 } | 
    Select-Object LogName, RecordCount, FileSize | 
    ConvertTo-Json
`
	output, err := runPowerShell(script)
	if err != nil {
		log.Printf("[Cache] Failed to update log list cache: %v", err)
		return
	}

	if len(bytes.TrimSpace(output)) == 0 {
		return
	}

	var logs []LogInfo
	err = json.Unmarshal(output, &logs)
	if err != nil {
		// Check if it returned a single object instead of an array
		var singleLog LogInfo
		if err2 := json.Unmarshal(output, &singleLog); err2 == nil {
			logs = []LogInfo{singleLog}
		} else {
			log.Printf("[Cache] Failed to parse log list JSON: %v", err)
			return
		}
	}

	cache.Set(logs)
	log.Printf("[Cache] Updated log cache. %d active logs monitored.", len(logs))
}

func getLogsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	system := r.URL.Query().Get("system")
	if system == "" || system == "Local Machine" || system == getHostname() {
		json.NewEncoder(w).Encode(cache.Get())
		return
	}

	agentsMu.RLock()
	report, exists := agents[system]
	agentsMu.RUnlock()

	if !exists {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}
	json.NewEncoder(w).Encode(report.Logs)
}

func updateStatsCache() {
	script := `
$ErrorActionPreference = 'SilentlyContinue'
$logs = @('Application', 'System', 'Security', 'Setup', 'Windows PowerShell', 'OpenSSH/Operational', 'Microsoft-Windows-Diagnostics-Performance/Operational')
$levels = @{Critical=1; Error=2; Warning=3; Information=4}
$stats = foreach ($log in $logs) {
    $logStats = [ordered]@{};
    foreach ($levelName in @('Critical', 'Error', 'Warning', 'Information')) {
        $lvl = $levels[$levelName];
        $count = (Get-WinEvent -FilterXPath "*[System[Level=$lvl and TimeCreated[timediff(@SystemTime) <= 86400000]]]" -LogName $log -ErrorAction SilentlyContinue | Measure-Object).Count;
        $logStats[$levelName] = $count
    };
    [PSCustomObject]@{
        Log = $log
        Stats = $logStats
    }
};
$stats | ConvertTo-Json
`
	output, err := runPowerShell(script)
	if err != nil {
		log.Printf("[Cache] Failed to update stats cache: %v", err)
		return
	}

	if len(bytes.TrimSpace(output)) == 0 {
		return
	}

	var stats []LogStat
	err = json.Unmarshal(output, &stats)
	if err != nil {
		// Fallback to parse single object
		var singleStat LogStat
		if err2 := json.Unmarshal(output, &singleStat); err2 == nil {
			stats = []LogStat{singleStat}
		} else {
			log.Printf("[Cache] Failed to parse stats JSON: %v, output: %s", err, string(output))
			return
		}
	}

	statsCache.Set(stats)
	log.Printf("[Cache] Updated dashboard stats cache.")
}

func getStatsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")
	system := r.URL.Query().Get("system")
	if system == "" || system == "Local Machine" || system == getHostname() {
		json.NewEncoder(w).Encode(statsCache.Get())
		return
	}

	agentsMu.RLock()
	report, exists := agents[system]
	agentsMu.RUnlock()

	if !exists {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}
	json.NewEncoder(w).Encode(report.Stats)
}

func getEventsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	logName := r.URL.Query().Get("log")
	if logName == "" {
		logName = "Application"
	}
	if !isValidLogName(logName) {
		http.Error(w, "Invalid log name", http.StatusBadRequest)
		return
	}

	limitStr := r.URL.Query().Get("limit")
	limit := 100
	if limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
			limit = l
		}
	}

	search := r.URL.Query().Get("search")
	eventIDStr := r.URL.Query().Get("eventId")
	var eventID int
	if eventIDStr != "" {
		eventID, _ = strconv.Atoi(eventIDStr)
	}

	provider := r.URL.Query().Get("provider")
	beforeRecordIDStr := r.URL.Query().Get("beforeRecordId")
	var beforeRecordID int64
	if beforeRecordIDStr != "" {
		beforeRecordID, _ = strconv.ParseInt(beforeRecordIDStr, 10, 64)
	}

	timeframe := r.URL.Query().Get("timeframe")

	levelsStr := r.URL.Query().Get("levels")
	var levels []int
	if levelsStr != "" {
		for _, part := range strings.Split(levelsStr, ",") {
			if lvl, err := strconv.Atoi(part); err == nil {
				levels = append(levels, lvl)
			}
		}
	}

	// Build XPath query
	var conditions []string

	if len(levels) > 0 {
		var lvlConds []string
		for _, l := range levels {
			lvlConds = append(lvlConds, fmt.Sprintf("Level=%d", l))
		}
		conditions = append(conditions, fmt.Sprintf("(%s)", strings.Join(lvlConds, " or ")))
	}

	if eventID > 0 {
		conditions = append(conditions, fmt.Sprintf("EventID=%d", eventID))
	}

	if provider != "" {
		safeProvider := strings.ReplaceAll(provider, "'", "&apos;")
		conditions = append(conditions, fmt.Sprintf("Provider[@Name='%s']", safeProvider))
	}

	if beforeRecordID > 0 {
		conditions = append(conditions, fmt.Sprintf("EventRecordID < %d", beforeRecordID))
	}

	if timeframe != "" {
		var ms int64
		switch timeframe {
		case "1h":
			ms = 3600000
		case "24h":
			ms = 86400000
		case "7d":
			ms = 604800000
		}
		if ms > 0 {
			conditions = append(conditions, fmt.Sprintf("TimeCreated[timediff(@SystemTime) <= %d]", ms))
		}
	}

	xpath := "*"
	if len(conditions) > 0 {
		xpath = fmt.Sprintf("*[System[%s]]", strings.Join(conditions, " and "))
	}

	fetchLimit := limit
	searchFilterScript := ""
	if search != "" {
		fetchLimit = 1000 // Query a larger batch to find search matches
		escapedSearch := escapePSSingleQuote(search)
		searchFilterScript = fmt.Sprintf(`
$search = '%s'
if ($search) {
    $events = $events | Where-Object { $_.Message -like "*$search*" -or $_.ProviderName -like "*$search*" }
}
`, escapedSearch)
	}

	script := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
$events = @(Get-WinEvent -LogName "%s" -FilterXPath "%s" -MaxEvents %d -ErrorAction SilentlyContinue)
%s
if ($events.Count -eq 0) {
    "[]"
} else {
    $events | Select-Object -First %d | ForEach-Object {
        [PSCustomObject]@{
            Id = $_.Id
            RecordId = $_.RecordId
            Level = $_.Level
            LevelDisplayName = $_.LevelDisplayName
            TimeCreated = $_.TimeCreated.ToString('o')
            ProviderName = $_.ProviderName
            Message = $_.Message
        }
    } | ConvertTo-Json
}
`, escapePSSingleQuote(logName), escapePSSingleQuote(xpath), fetchLimit, searchFilterScript, limit)

	output, err := runPowerShell(script)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to query events: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(output)
}

func getEventXmlHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	logName := r.URL.Query().Get("log")
	recordIdStr := r.URL.Query().Get("recordId")

	if logName == "" || recordIdStr == "" {
		http.Error(w, "Missing log or recordId", http.StatusBadRequest)
		return
	}

	if !isValidLogName(logName) {
		http.Error(w, "Invalid log name", http.StatusBadRequest)
		return
	}

	recordId, err := strconv.ParseInt(recordIdStr, 10, 64)
	if err != nil || recordId <= 0 {
		http.Error(w, "Invalid recordId", http.StatusBadRequest)
		return
	}

	xpath := fmt.Sprintf("*[System[EventRecordID=%d]]", recordId)
	script := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
$event = Get-WinEvent -LogName "%s" -FilterXPath "%s" -MaxEvents 1 -ErrorAction SilentlyContinue
if ($event) {
    $event.ToXml()
} else {
    ""
}
`, escapePSSingleQuote(logName), xpath)

	output, err := runPowerShell(script)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to query event XML: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/xml")
	w.Write(output)
}

func updateLocalAgentReport() {
	recentIssues := getLocalRecentIssues()
	report := AgentReport{
		SystemName:   getHostname(),
		IPAddress:    getLocalIP(),
		Status:       "Online",
		LastSeen:     time.Now(),
		Logs:         cache.Get(),
		Stats:        statsCache.Get(),
		RecentIssues: recentIssues,
	}

	// Set status based on severity of stats
	var hasCritical, hasError bool
	for _, l := range report.Stats {
		if l.Stats.Critical > 0 {
			hasCritical = true
		}
		if l.Stats.Error > 0 {
			hasError = true
		}
	}
	if hasCritical {
		report.Status = "Critical"
	} else if hasError {
		report.Status = "Warning"
	} else {
		report.Status = "Online"
	}

	agentsMu.Lock()
	agents[getHostname()] = report
	agentsMu.Unlock()
}

func agentReportHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var report AgentReport
	err := json.NewDecoder(r.Body).Decode(&report)
	if err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	report.LastSeen = time.Now()
	var hasCritical, hasError bool
	for _, l := range report.Stats {
		if l.Stats.Critical > 0 {
			hasCritical = true
		}
		if l.Stats.Error > 0 {
			hasError = true
		}
	}
	if hasCritical {
		report.Status = "Critical"
	} else if hasError {
		report.Status = "Warning"
	} else {
		report.Status = "Online"
	}

	agentsMu.Lock()
	agents[report.SystemName] = report
	agentsMu.Unlock()

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Report received"))
}

type AgentInfo struct {
	SystemName string    `json:"SystemName"`
	IPAddress  string    `json:"IPAddress"`
	Status     string    `json:"Status"`
	LastSeen   time.Time `json:"LastSeen"`
}

func getAgentsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")

	agentsMu.RLock()
	defer agentsMu.RUnlock()

	var list []AgentInfo
	for _, a := range agents {
		status := a.Status
		if time.Since(a.LastSeen) > 3*time.Minute {
			status = "Offline"
		}
		list = append(list, AgentInfo{
			SystemName: a.SystemName,
			IPAddress:  a.IPAddress,
			Status:     status,
			LastSeen:   a.LastSeen,
		})
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].SystemName < list[j].SystemName
	})

	json.NewEncoder(w).Encode(list)
}

func getAgentDetailHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")

	system := r.URL.Query().Get("system")
	if system == "" || system == "Local Machine" {
		system = getHostname()
	}

	agentsMu.RLock()
	report, exists := agents[system]
	agentsMu.RUnlock()

	if !exists {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}

	json.NewEncoder(w).Encode(report)
}

func agentEventsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	system := r.URL.Query().Get("system")
	if system == "" || system == "Local Machine" || system == getHostname() {
		getEventsHandler(w, r)
		return
	}

	agentsMu.RLock()
	report, exists := agents[system]
	agentsMu.RUnlock()

	if !exists {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}

	query := r.URL.Query()
	query.Del("system")

	remoteURL := fmt.Sprintf("http://%s:8080/api/events?%s", report.IPAddress, query.Encode())

	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(remoteURL)
	if err != nil {
		http.Error(w, fmt.Sprintf("Agent is unreachable: %v", err), http.StatusGatewayTimeout)
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	bytesOut, _ := io.ReadAll(resp.Body)
	w.Write(bytesOut)
}

func agentEventXmlHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	system := r.URL.Query().Get("system")
	if system == "" || system == "Local Machine" || system == getHostname() {
		getEventXmlHandler(w, r)
		return
	}

	agentsMu.RLock()
	report, exists := agents[system]
	agentsMu.RUnlock()

	if !exists {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}

	query := r.URL.Query()
	query.Del("system")

	remoteURL := fmt.Sprintf("http://%s:8080/api/event/xml?%s", report.IPAddress, query.Encode())

	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(remoteURL)
	if err != nil {
		http.Error(w, fmt.Sprintf("Agent is unreachable: %v", err), http.StatusGatewayTimeout)
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(resp.StatusCode)
	bytesOut, _ := io.ReadAll(resp.Body)
	w.Write(bytesOut)
}

func runAgentWorker(serverURL string, interval time.Duration) {
	log.Printf("[Agent] Starting background heartbeat worker pushing to: %s", serverURL)
	pushReport(serverURL)

	ticker := time.NewTicker(interval)
	for range ticker.C {
		pushReport(serverURL)
	}
}

func pushReport(serverURL string) {
	recentIssues := getLocalRecentIssues()

	report := AgentReport{
		SystemName:   getHostname(),
		IPAddress:    getLocalIP(),
		Status:       "Online",
		LastSeen:     time.Now(),
		Logs:         cache.Get(),
		Stats:        statsCache.Get(),
		RecentIssues: recentIssues,
	}

	payload, err := json.Marshal(report)
	if err != nil {
		log.Printf("[Agent] Failed to marshal report payload: %v", err)
		return
	}

	url := fmt.Sprintf("%s/api/agent/report", strings.TrimSuffix(serverURL, "/"))
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(payload))
	if err != nil {
		log.Printf("[Agent] Failed to push heartbeat report: %v", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("[Agent] Server returned error status code: %d", resp.StatusCode)
	} else {
		log.Printf("[Agent] Pushed local telemetry heartbeat to server.")
	}
}

func main() {
	mode := flag.String("mode", "server", "Mode to run: 'server' or 'agent'")
	serverURL := flag.String("server", "http://localhost:8080", "Central server URL (agent mode only)")
	port := flag.Int("port", 8080, "Port to run the server/agent API on")
	flag.Parse()

	if *mode == "agent" {
		log.Printf("[Agent] Starting AetherLog Agent...")
		
		// Initialize local caches
		updateLogCache()
		updateStatsCache()

		// Start background local caches tickers
		go func() {
			logTicker := time.NewTicker(2 * time.Minute)
			statsTicker := time.NewTicker(1 * time.Minute)
			for {
				select {
				case <-logTicker.C:
					updateLogCache()
				case <-statsTicker.C:
					updateStatsCache()
				}
			}
		}()

		// Start heartbeat background pusher
		go runAgentWorker(*serverURL, 60*time.Second)

		// Serve local Agent API endpoints (for remote proxy queries)
		http.HandleFunc("/api/logs", getLogsHandler)
		http.HandleFunc("/api/stats", getStatsHandler)
		http.HandleFunc("/api/events", getEventsHandler)
		http.HandleFunc("/api/event/xml", getEventXmlHandler)

		fmt.Printf("\n======================================================\n")
		fmt.Printf("   🚀 AetherLog AGENT is running on port %d! \n", *port)
		fmt.Printf("   👉 Pushing updates to server: %s\n", *serverURL)
		fmt.Printf("======================================================\n\n")

		log.Fatal(http.ListenAndServe("0.0.0.0:"+strconv.Itoa(*port), nil))
		return
	}

	// Server Mode
	log.Printf("[Server] Starting AetherLog Central Dashboard Server...")

	// Initialize server local cache synchronously on start
	updateLogCache()
	updateStatsCache()
	updateLocalAgentReport()

	// Initialize background cache ticker updates
	go func() {
		logTicker := time.NewTicker(2 * time.Minute)
		statsTicker := time.NewTicker(1 * time.Minute)
		localUpdateTicker := time.NewTicker(1 * time.Minute)

		for {
			select {
			case <-logTicker.C:
				updateLogCache()
			case <-statsTicker.C:
				updateStatsCache()
			case <-localUpdateTicker.C:
				updateLocalAgentReport()
			}
		}
	}()

	// Serve Central Server API endpoints
	http.HandleFunc("/api/agent/report", agentReportHandler)
	http.HandleFunc("/api/agents", getAgentsHandler)
	http.HandleFunc("/api/agent/detail", getAgentDetailHandler)
	
	// Bind /api endpoints (with proxy intelligence built-in)
	http.HandleFunc("/api/logs", getLogsHandler)
	http.HandleFunc("/api/stats", getStatsHandler)
	http.HandleFunc("/api/events", agentEventsHandler)
	http.HandleFunc("/api/event/xml", agentEventXmlHandler)

	// Serve UI assets
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/" {
			path = "/web/index.html"
		} else {
			path = "/web" + path
		}

		data, err := webFiles.ReadFile(strings.TrimPrefix(path, "/"))
		if err != nil {
			http.NotFound(w, r)
			return
		}

		// Set proper Content-Type
		if strings.HasSuffix(path, ".css") {
			w.Header().Set("Content-Type", "text/css")
		} else if strings.HasSuffix(path, ".js") {
			w.Header().Set("Content-Type", "application/javascript")
		} else if strings.HasSuffix(path, ".html") {
			w.Header().Set("Content-Type", "text/html")
		} else if strings.HasSuffix(path, ".png") {
			w.Header().Set("Content-Type", "image/png")
		} else if strings.HasSuffix(path, ".svg") {
			w.Header().Set("Content-Type", "image/svg+xml")
		}

		w.Write(data)
	})

	fmt.Printf("\n======================================================\n")
	fmt.Printf("   🚀 AetherLog SERVER Dashboard is running! \n")
	fmt.Printf("   👉 Open in your browser: http://localhost:%d\n", *port)
	fmt.Printf("======================================================\n\n")

	log.Fatal(http.ListenAndServe("0.0.0.0:"+strconv.Itoa(*port), nil))
}
