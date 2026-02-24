package main

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
	"gopkg.in/toast.v1"
)

// showToast displays a Windows toast notification in the current session.
func showToast(title, message string) error {
	notification := toast.Notification{
		AppID:   "WiFixer",
		Title:   title,
		Message: message,
		Audio:   toast.Default,
	}
	return notification.Push()
}

// notifyUser sends a toast notification visible to the logged-in user.
// When running as a service (session 0), it spawns wifixer.exe in the user's
// console session so the toast actually appears on their desktop.
func notifyUser(title, message string, log logger) {
	// Try direct toast first (works in interactive mode)
	if err := showToast(title, message); err != nil {
		log.Warning(1, fmt.Sprintf("Direct toast failed (expected from service): %v", err))
	}

	// Also spawn in user session (works from service)
	if err := notifyInUserSession(title, message); err != nil {
		log.Warning(1, fmt.Sprintf("User session notification failed: %v", err))
	}
}

var (
	modWtsapi32              = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSQueryUserToken    = modWtsapi32.NewProc("WTSQueryUserToken")
	modKernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procGetActiveConsoleSSID = modKernel32.NewProc("WTSGetActiveConsoleSessionId")
)

// notifyInUserSession spawns "wifixer.exe notify <title> <message>" in the active
// console user's session so the toast is visible on their desktop.
func notifyInUserSession(title, message string) error {
	sessionID, _, _ := procGetActiveConsoleSSID.Call()
	if sessionID == 0xFFFFFFFF {
		return fmt.Errorf("no active console session")
	}

	var token windows.Token
	r1, _, err := procWTSQueryUserToken.Call(sessionID, uintptr(unsafe.Pointer(&token)))
	if r1 == 0 {
		return fmt.Errorf("WTSQueryUserToken failed: %w", err)
	}
	defer token.Close()

	// Duplicate token for CreateProcessAsUser
	var dupToken windows.Token
	if err := windows.DuplicateTokenEx(
		token,
		windows.MAXIMUM_ALLOWED,
		nil,
		windows.SecurityImpersonation,
		windows.TokenPrimary,
		&dupToken,
	); err != nil {
		return fmt.Errorf("DuplicateTokenEx failed: %w", err)
	}
	defer dupToken.Close()

	exePath, err2 := os.Executable()
	if err2 != nil {
		return fmt.Errorf("could not get executable path: %w", err2)
	}

	cmdLine := fmt.Sprintf(`"%s" notify "%s" "%s"`, exePath, title, message)
	cmdLinePtr, err2 := windows.UTF16PtrFromString(cmdLine)
	if err2 != nil {
		return err2
	}

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop, _ = windows.UTF16PtrFromString("winsta0\\default")
	var pi windows.ProcessInformation

	if err := windows.CreateProcessAsUser(
		dupToken,
		nil,
		cmdLinePtr,
		nil, nil,
		false,
		windows.CREATE_NO_WINDOW,
		nil,
		nil,
		&si,
		&pi,
	); err != nil {
		return fmt.Errorf("CreateProcessAsUser failed: %w", err)
	}

	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}
