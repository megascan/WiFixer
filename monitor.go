package main

import (
	"context"
	"fmt"
	"net/http"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/eventlog"
)

// logger abstracts logging so monitor works in both service and interactive mode.
type logger interface {
	Info(eid uint32, msg string) error
	Warning(eid uint32, msg string) error
	Error(eid uint32, msg string) error
}

// checkInternet does a quick HTTP GET to verify internet connectivity.
func checkInternet() bool {
	client := &http.Client{Timeout: httpTimeout}
	resp, err := client.Get(connectivityURL)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// attemptFix tries to fix the adapter by cycling disable/enable.
// Returns true if internet comes back.
func attemptFix(instanceID string, log logger) bool {
	for attempt := 1; attempt <= maxFixAttempts; attempt++ {
		log.Warning(1, fmt.Sprintf("Fix attempt %d/%d: disabling adapter", attempt, maxFixAttempts))

		if err := disableAdapter(instanceID); err != nil {
			log.Error(1, fmt.Sprintf("Failed to disable adapter: %v", err))
			time.Sleep(disableWait)
			continue
		}

		time.Sleep(disableWait)

		log.Info(1, fmt.Sprintf("Fix attempt %d/%d: enabling adapter", attempt, maxFixAttempts))

		if err := enableAdapter(instanceID); err != nil {
			log.Error(1, fmt.Sprintf("Failed to enable adapter: %v", err))
			time.Sleep(enableWait)
			continue
		}

		time.Sleep(enableWait)

		if checkInternet() {
			log.Info(1, fmt.Sprintf("Fix succeeded on attempt %d", attempt))
			return true
		}

		// Check adapter status — maybe it needs more cycles
		status, raw, _ := getAdapterStatus()
		log.Warning(1, fmt.Sprintf("Attempt %d: internet still down, adapter status: %s (raw: %d)", attempt, status, raw))
	}

	return false
}

// interfaceChangeCallback is called by Windows when any network interface changes state.
// Must match PIPINTERFACE_CHANGE_CALLBACK signature. Dispatches to a channel.
var ifaceChangeCh chan struct{}

func interfaceChangeCallback(callerContext uintptr, row *windows.MibIpInterfaceRow, notificationType uint32) uintptr {
	// Non-blocking send — if channel is full, the safety poll will catch it
	select {
	case ifaceChangeCh <- struct{}{}:
	default:
	}
	return 0
}

// runMonitorLoop is the main monitoring loop. It runs until ctx is cancelled.
// Uses Windows NotifyIpInterfaceChange for instant detection + safety poll as backup.
func runMonitorLoop(ctx context.Context, log logger) {
	log.Info(1, "WiFixer monitor started")

	// Resolve the adapter instance ID once at startup
	instanceID, err := findAdapterInstanceID()
	if err != nil {
		log.Warning(1, fmt.Sprintf("Could not find adapter at startup (will retry): %v", err))
	} else {
		log.Info(1, fmt.Sprintf("Found adapter instance ID: %s", instanceID))
	}

	// Set up event-driven interface change notifications
	ifaceChangeCh = make(chan struct{}, 1)
	cb := windows.NewCallback(interfaceChangeCallback)
	var notifyHandle windows.Handle

	err = windows.NotifyIpInterfaceChange(
		windows.AF_UNSPEC,
		cb,
		unsafe.Pointer(nil),
		false,
		&notifyHandle,
	)
	if err != nil {
		log.Warning(1, fmt.Sprintf("NotifyIpInterfaceChange failed, falling back to polling only: %v", err))
	} else {
		log.Info(1, "Registered for network interface change events")
		defer func() {
			if err := windows.CancelMibChangeNotify2(notifyHandle); err != nil {
				log.Warning(1, fmt.Sprintf("CancelMibChangeNotify2 failed: %v", err))
			}
		}()
	}

	// Safety poll as backup — 30s
	ticker := time.NewTicker(safetyPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Info(1, "WiFixer monitor stopping")
			return

		case <-ifaceChangeCh:
			// Interface changed — wait a moment for things to settle, then check
			time.Sleep(2 * time.Second)
			handleCheck(&instanceID, log)

		case <-ticker.C:
			handleCheck(&instanceID, log)
		}
	}
}

// handleCheck runs the internet + adapter health check and fix logic.
func handleCheck(instanceID *string, log logger) {
	// Step 1: Is there internet?
	if checkInternet() {
		return // All good
	}

	// Step 2: No internet — check adapter health
	// Re-resolve instance ID every time since adapter may have vanished
	id, findErr := findAdapterInstanceID()
	if findErr != nil {
		// Adapter completely gone from WMI — definitely broken
		log.Warning(1, fmt.Sprintf("Adapter vanished from system: %v", findErr))
		notifyUser("WiFixer", "Interruption detected — fixing WiFi adapter...", log)

		// We still need an instance ID for pnputil. Use the last known one,
		// or try the hardcoded PNP ID as fallback.
		if *instanceID == "" {
			log.Error(1, "No known instance ID to attempt fix")
			return
		}
		log.Warning(1, fmt.Sprintf("Using last known instance ID: %s", *instanceID))
		doFix(instanceID, log)
		return
	}
	*instanceID = id

	status, raw, err := getAdapterStatus()
	if err != nil {
		log.Warning(1, fmt.Sprintf("Could not query adapter status: %v", err))
	}

	switch status {
	case AdapterOK:
		// Adapter connected — just a momentary internet blip, not our problem
		return
	case AdapterDisconnected:
		// Adapter present but disconnected — could be transient.
		// Wait a bit and recheck before declaring it broken.
		log.Info(1, fmt.Sprintf("No internet, adapter disconnected (raw: %d) — rechecking in 5s", raw))
		time.Sleep(5 * time.Second)
		if checkInternet() {
			return // Recovered on its own
		}
		// Still no internet after wait — try fixing
		log.Warning(1, "Still no internet after recheck — attempting fix")
		notifyUser("WiFixer", "Interruption detected — fixing WiFi adapter...", log)
		doFix(instanceID, log)
	case AdapterBroken, AdapterUnknown:
		log.Warning(1, fmt.Sprintf("Adapter broken (status: %s, raw: %d)", status, raw))
		notifyUser("WiFixer", "Interruption detected — fixing WiFi adapter...", log)
		doFix(instanceID, log)
	}
}

// doFix runs the disable/enable fix cycle and sends the result notification.
func doFix(instanceID *string, log logger) {
	if attemptFix(*instanceID, log) {
		log.Info(1, "Adapter fixed successfully!")
		notifyUser("WiFixer", "Wi-Fixed! \u2714", log)
		if newID, err := findAdapterInstanceID(); err == nil {
			*instanceID = newID
		}
	} else {
		log.Error(1, fmt.Sprintf("Failed to fix after %d attempts, backing off %v", maxFixAttempts, backoffDuration))
		notifyUser("WiFixer", fmt.Sprintf("Fix failed after %d attempts. Retrying in %v...", maxFixAttempts, backoffDuration), log)
		time.Sleep(backoffDuration)
		if newID, err := findAdapterInstanceID(); err == nil {
			*instanceID = newID
		}
	}
}

// eventLogger wraps Windows Event Log.
type eventLogger struct {
	elog *eventlog.Log
}

func (e *eventLogger) Info(eid uint32, msg string) error {
	return e.elog.Info(eid, msg)
}

func (e *eventLogger) Warning(eid uint32, msg string) error {
	return e.elog.Warning(eid, msg)
}

func (e *eventLogger) Error(eid uint32, msg string) error {
	return e.elog.Error(eid, msg)
}

// consoleLogger prints to stdout for interactive/debug mode.
type consoleLogger struct{}

func (c *consoleLogger) Info(_ uint32, msg string) error {
	fmt.Printf("[INFO]  %s\n", msg)
	return nil
}

func (c *consoleLogger) Warning(_ uint32, msg string) error {
	fmt.Printf("[WARN]  %s\n", msg)
	return nil
}

func (c *consoleLogger) Error(_ uint32, msg string) error {
	fmt.Printf("[ERROR] %s\n", msg)
	return nil
}
