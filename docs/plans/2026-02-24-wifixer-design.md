# WiFixer Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Go Windows Service that auto-fixes a broken WiFi adapter by cycling disable/enable.

**Architecture:** Polling loop checks internet connectivity, then adapter health via WMI. If adapter is broken, cycles pnputil disable/enable. Runs as Windows Service via `golang.org/x/sys/windows/svc`.

**Tech Stack:** Go 1.25, golang.org/x/sys/windows (svc + eventlog), github.com/yusufpapurcu/wmi

**WiFi Adapter Instance ID:** `PCI\VEN_8086&DEV_51F1&SUBSYS_00748086&REV_01\3&11583659&0&A3`

---

### Task 1: Project Setup

**Files:**
- Create: `go.mod`
- Create: `config.go`

**Step 1: Init Go module and install deps**
```bash
cd C:/Users/strange/Documents/GitHub/WiFixer
go mod init github.com/megascan/wifixer
go get golang.org/x/sys/windows
go get github.com/yusufpapurcu/wmi
```

**Step 2: Create config.go with constants**

**Step 3: Commit**

---

### Task 2: Adapter Control (adapter.go)

**Files:**
- Create: `adapter.go`

Functions:
- `findAdapterInstanceID() (string, error)` — WMI query to find PNPDeviceID by adapter name
- `getAdapterStatus() (AdapterStatus, error)` — WMI query for NetConnectionStatus
- `disableAdapter(instanceID string) error` — exec pnputil /disable-device
- `enableAdapter(instanceID string) error` — exec pnputil /enable-device

Note: pnputil must be called via `cmd.exe /c pnputil ...` since the service runs as SYSTEM.

**Step 1: Write adapter.go**
**Step 2: Commit**

---

### Task 3: Monitor Logic (monitor.go)

**Files:**
- Create: `monitor.go`

Functions:
- `checkInternet() bool` — HTTP GET to msftconnecttest with 2s timeout
- `runMonitorLoop(ctx context.Context, elog *eventlog.Log)` — main polling loop

Logic:
1. Check internet → ok → sleep
2. No internet → get adapter status
3. Adapter healthy (status 0,2,7) → sleep (just no wifi network)
4. Adapter broken (status 4,5,6, missing, or error querying) → fix loop
5. Fix: disable → 2s → enable → 5s → recheck → repeat up to maxAttempts
6. After max attempts, backoff 60s

**Step 1: Write monitor.go**
**Step 2: Commit**

---

### Task 4: Windows Service (service.go)

**Files:**
- Create: `service.go`

Implements `svc.Handler` interface. Execute method:
- Reports StartPending → starts monitor goroutine → reports Running
- Listens for Stop/Shutdown → cancels context → reports StopPending

**Step 1: Write service.go**
**Step 2: Commit**

---

### Task 5: CLI Entrypoint (main.go)

**Files:**
- Create: `main.go`

Commands:
- `install` — creates Windows service via svc/mgr
- `uninstall` — stops + deletes service
- `start` — starts the service
- `stop` — stops the service
- `run` — runs interactively (debug mode, logs to stdout)
- No args + IsWindowsService → runs as service

**Step 1: Write main.go**
**Step 2: Build and verify: `go build -o wifixer.exe .`**
**Step 3: Commit**

---

### Task 6: Build and Test

**Step 1: `go build -o wifixer.exe .`**
**Step 2: Test interactive mode: `wifixer.exe run`**
**Step 3: Test install: `wifixer.exe install` (elevated)**
**Step 4: Test start: `wifixer.exe start`**
**Step 5: Verify in services.msc**
