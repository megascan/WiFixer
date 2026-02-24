package main

import (
	"context"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

type wifixerService struct{}

func (s *wifixerService) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown

	changes <- svc.Status{State: svc.StartPending}

	elog, err := eventlog.Open(serviceName)
	if err != nil {
		return true, 1
	}
	defer elog.Close()

	log := &eventLogger{elog: elog}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start monitor in background
	done := make(chan struct{})
	go func() {
		runMonitorLoop(ctx, log)
		close(done)
	}()

	changes <- svc.Status{State: svc.Running, Accepts: accepted}

	for {
		c := <-r
		switch c.Cmd {
		case svc.Interrogate:
			changes <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			elog.Info(1, "Service stop requested")
			changes <- svc.Status{State: svc.StopPending}
			cancel()
			<-done
			return false, 0
		}
	}
}
