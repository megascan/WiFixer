package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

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

// runMonitorLoop is the main monitoring loop. It runs until ctx is cancelled.
func runMonitorLoop(ctx context.Context, log logger) {
	log.Info(1, "WiFixer monitor started")

	// Resolve the adapter instance ID once at startup
	instanceID, err := findAdapterInstanceID()
	if err != nil {
		log.Warning(1, fmt.Sprintf("Could not find adapter at startup (will retry): %v", err))
	} else {
		log.Info(1, fmt.Sprintf("Found adapter instance ID: %s", instanceID))
	}

	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Info(1, "WiFixer monitor stopping")
			return
		case <-ticker.C:
			// Step 1: Is there internet?
			if checkInternet() {
				continue // All good
			}

			// Step 2: No internet — check adapter health
			// Re-resolve instance ID if we don't have it
			if instanceID == "" {
				instanceID, err = findAdapterInstanceID()
				if err != nil {
					log.Warning(1, fmt.Sprintf("Adapter not found: %v — will retry next cycle", err))
					continue
				}
			}

			status, raw, err := getAdapterStatus()
			if err != nil {
				log.Warning(1, fmt.Sprintf("Could not query adapter status: %v", err))
			}

			switch status {
			case AdapterOK, AdapterDisconnected:
				// Adapter is fine, just no internet — not our problem
				continue
			case AdapterBroken, AdapterUnknown:
				log.Warning(1, fmt.Sprintf("Adapter broken (status: %s, raw: %d) — attempting fix", status, raw))

				if attemptFix(instanceID, log) {
					log.Info(1, "Adapter fixed successfully!")
					notifyUser("WiFixer", "Wi-Fixed!", log)
					// Instance ID may have changed after disable/enable cycle
					if newID, err := findAdapterInstanceID(); err == nil {
						instanceID = newID
					}
				} else {
					log.Error(1, fmt.Sprintf("Failed to fix adapter after %d attempts, backing off %v", maxFixAttempts, backoffDuration))
					// Back off before trying again
					select {
					case <-ctx.Done():
						return
					case <-time.After(backoffDuration):
					}
					// Re-resolve instance ID after backoff
					if newID, err := findAdapterInstanceID(); err == nil {
						instanceID = newID
					}
				}
			}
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
