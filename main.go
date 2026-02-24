package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

func main() {
	// If running as a Windows service, just run the service handler
	isService, err := svc.IsWindowsService()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to detect service mode: %v\n", err)
		os.Exit(1)
	}

	if isService {
		if err := svc.Run(serviceName, &wifixerService{}); err != nil {
			fmt.Fprintf(os.Stderr, "Service failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// CLI mode
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "install":
		err = installService()
	case "uninstall":
		err = uninstallService()
	case "start":
		err = startService()
	case "stop":
		err = stopService()
	case "run":
		runInteractive()
		return
	case "notify":
		// Internal command: show a toast notification and exit.
		// Used by the service to display toasts in the user's session.
		title := "WiFixer"
		message := "Wi-Fixed!"
		if len(os.Args) >= 3 {
			title = os.Args[2]
		}
		if len(os.Args) >= 4 {
			message = os.Args[3]
		}
		if err := showToast(title, message); err != nil {
			fmt.Fprintf(os.Stderr, "Toast failed: %v\n", err)
			os.Exit(1)
		}
		return
	default:
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("WiFixer - WiFi Adapter Auto-Recovery")
	fmt.Println()
	fmt.Println("Usage: wifixer.exe <command>")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  install    Install as Windows service")
	fmt.Println("  uninstall  Remove Windows service")
	fmt.Println("  start      Start the service")
	fmt.Println("  stop       Stop the service")
	fmt.Println("  run        Run interactively (for debugging)")
}

func installService() error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("could not get executable path: %w", err)
	}

	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("could not connect to service manager: %w", err)
	}
	defer m.Disconnect()

	// Check if already installed
	s, err := m.OpenService(serviceName)
	if err == nil {
		s.Close()
		return fmt.Errorf("service %q already installed", serviceName)
	}

	s, err = m.CreateService(serviceName, exePath, mgr.Config{
		DisplayName:  serviceDisplayName,
		Description:  serviceDescription,
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
	})
	if err != nil {
		return fmt.Errorf("could not create service: %w", err)
	}
	defer s.Close()

	// Set recovery actions: restart the service on failure
	err = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 3600) // Reset failure count after 1 hour
	if err != nil {
		fmt.Printf("Warning: could not set recovery actions: %v\n", err)
	}

	// Install event log source
	if err := eventlog.InstallAsEventCreate(serviceName, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil {
		fmt.Printf("Warning: could not install event log source: %v\n", err)
	}

	fmt.Printf("Service %q installed successfully.\n", serviceName)
	fmt.Println("Run 'wifixer.exe start' to start it, or it will start on next boot.")
	return nil
}

func uninstallService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("could not connect to service manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("service %q not found: %w", serviceName, err)
	}
	defer s.Close()

	// Try to stop first
	_, _ = s.Control(svc.Stop)
	time.Sleep(2 * time.Second)

	if err := s.Delete(); err != nil {
		return fmt.Errorf("could not delete service: %w", err)
	}

	_ = eventlog.Remove(serviceName)

	fmt.Printf("Service %q uninstalled successfully.\n", serviceName)
	return nil
}

func startService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("could not connect to service manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("service %q not found: %w", serviceName, err)
	}
	defer s.Close()

	if err := s.Start(); err != nil {
		return fmt.Errorf("could not start service: %w", err)
	}

	fmt.Printf("Service %q started.\n", serviceName)
	return nil
}

func stopService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("could not connect to service manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("service %q not found: %w", serviceName, err)
	}
	defer s.Close()

	status, err := s.Control(svc.Stop)
	if err != nil {
		return fmt.Errorf("could not stop service: %w", err)
	}

	// Wait for it to actually stop
	timeout := time.Now().Add(15 * time.Second)
	for status.State != svc.Stopped {
		if time.Now().After(timeout) {
			return fmt.Errorf("timed out waiting for service to stop")
		}
		time.Sleep(500 * time.Millisecond)
		status, err = s.Query()
		if err != nil {
			return fmt.Errorf("could not query service status: %w", err)
		}
	}

	fmt.Printf("Service %q stopped.\n", serviceName)
	return nil
}

func runInteractive() {
	fmt.Println("WiFixer running in interactive mode. Press Ctrl+C to stop.")
	fmt.Println()

	log := &consoleLogger{}
	ctx, cancel := context.WithCancel(context.Background())

	// Handle Ctrl+C
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	go func() {
		<-sigCh
		fmt.Println("\nShutting down...")
		cancel()
	}()

	runMonitorLoop(ctx, log)
}
