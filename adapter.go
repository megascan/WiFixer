package main

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/yusufpapurcu/wmi"
)

// AdapterStatus represents the state of the WiFi adapter.
type AdapterStatus int

const (
	AdapterOK          AdapterStatus = iota // Adapter is present and functional
	AdapterDisconnected                     // Adapter present but no network
	AdapterBroken                           // Adapter is missing, disabled, or malfunctioning
	AdapterUnknown                          // Could not determine status
)

func (s AdapterStatus) String() string {
	switch s {
	case AdapterOK:
		return "OK"
	case AdapterDisconnected:
		return "Disconnected"
	case AdapterBroken:
		return "Broken"
	default:
		return "Unknown"
	}
}

// wmiAdapterID is a minimal struct for the instance ID query.
type wmiAdapterID struct {
	PNPDeviceID string
}

// wmiAdapterStatus — ConfigManagerErrorCode 43 means "Windows stopped this device".
type wmiAdapterStatus struct {
	NetConnectionStatus    uint16
	ConfigManagerErrorCode uint32
}

// findAdapterInstanceID queries WMI for the WiFi adapter and returns its PNP Device ID
// (which is the instance ID pnputil needs).
func findAdapterInstanceID() (string, error) {
	query := fmt.Sprintf(
		`SELECT PNPDeviceID FROM Win32_NetworkAdapter WHERE Name = '%s'`,
		strings.ReplaceAll(adapterName, "'", "\\'"),
	)

	var results []wmiAdapterID
	if err := wmi.Query(query, &results); err != nil {
		return "", fmt.Errorf("WMI query failed: %w", err)
	}

	if len(results) == 0 {
		return "", fmt.Errorf("adapter %q not found", adapterName)
	}

	id := results[0].PNPDeviceID
	if id == "" {
		return "", fmt.Errorf("adapter %q has empty PNPDeviceID", adapterName)
	}

	return id, nil
}

// getAdapterStatus queries WMI for the current state of the WiFi adapter.
//
// NetConnectionStatus values:
//
//	0 = Disconnected, 2 = Connected, 4 = Hardware Not Present,
//	5 = Hardware Disabled, 6 = Hardware Malfunction, 7 = Media Disconnected
//
// ConfigManagerErrorCode:
//
//	0 = working properly, 22 = disabled, 43 = stopped (reported problems)
//	Any non-zero value indicates a problem.
func getAdapterStatus() (AdapterStatus, uint16, error) {
	query := fmt.Sprintf(
		`SELECT NetConnectionStatus, ConfigManagerErrorCode FROM Win32_NetworkAdapter WHERE Name = '%s'`,
		strings.ReplaceAll(adapterName, "'", "\\'"),
	)

	var results []wmiAdapterStatus
	if err := wmi.Query(query, &results); err != nil {
		return AdapterUnknown, 0, fmt.Errorf("WMI query failed: %w", err)
	}

	if len(results) == 0 {
		return AdapterBroken, 0, nil
	}

	cmErr := results[0].ConfigManagerErrorCode
	status := results[0].NetConnectionStatus

	// ConfigManagerErrorCode != 0 means the device has a problem — always broken
	// This catches error 43 ("Windows has stopped this device") which shows as
	// NetConnectionStatus=0 but is actually a hardware failure.
	if cmErr != 0 {
		return AdapterBroken, status, nil
	}

	switch status {
	case 2: // Connected
		return AdapterOK, status, nil
	case 0, 7: // Disconnected or Media Disconnected — adapter works, just no network
		return AdapterDisconnected, status, nil
	case 1, 3, 8, 9, 10, 11, 12: // Transitional/auth states
		return AdapterDisconnected, status, nil
	case 4, 5, 6: // Hardware not present, disabled, or malfunction
		return AdapterBroken, status, nil
	default:
		return AdapterUnknown, status, nil
	}
}

// disableAdapter disables the network adapter via pnputil.
// Called directly (not through cmd.exe) to avoid & being interpreted as command separator.
func disableAdapter(instanceID string) error {
	cmd := exec.Command("pnputil.exe", "/disable-device", instanceID)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pnputil disable failed: %w\nOutput: %s", err, string(output))
	}
	return nil
}

// enableAdapter enables the network adapter via pnputil.
func enableAdapter(instanceID string) error {
	cmd := exec.Command("pnputil.exe", "/enable-device", instanceID)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pnputil enable failed: %w\nOutput: %s", err, string(output))
	}
	return nil
}
