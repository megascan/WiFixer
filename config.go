package main

import "time"

const (
	serviceName        = "WiFixer"
	serviceDisplayName = "WiFixer - WiFi Adapter Auto-Recovery"
	serviceDescription = "Automatically detects and fixes broken WiFi adapter by cycling disable/enable."

	// WiFi adapter name as shown in Device Manager
	adapterName = "Intel(R) Wi-Fi 6 AX201 160MHz"

	// Safety poll interval (backup — primary detection is event-driven)
	safetyPollInterval = 30 * time.Second

	// Delays during fix cycle
	disableWait = 2 * time.Second
	enableWait  = 3 * time.Second

	// How long to wait for network reconnection after adapter looks healthy
	networkReconnectTimeout = 20 * time.Second
	networkReconnectPoll    = 2 * time.Second

	// How many disable/enable cycles before backing off
	maxFixAttempts = 15

	// How long to wait after exhausting fix attempts before trying again
	backoffDuration = 15 * time.Second

	// Internet check timeout
	httpTimeout = 3 * time.Second

	// URL Windows itself uses for connectivity checks
	connectivityURL = "http://www.msftconnecttest.com/connecttest.txt"
)
