package scheduler

import (
	"sync"
	"time"

	"github.com/arcticexpress/coldchain/internal/app"
)

// Scheduler runs the periodic housekeeping tasks that keep the workflow moving:
// releasing overdue bookings, flagging pre-cooling non-compliance, and
// reassigning delayed voyages. Each tick delegates to the application service.
type Scheduler struct {
	service  *app.Service
	tick     time.Duration
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// New creates a scheduler that fires every tick.
func New(svc *app.Service, tick time.Duration) *Scheduler {
	return &Scheduler{service: svc, tick: tick, stop: make(chan struct{})}
}

// Start launches the background loop.
func (s *Scheduler) Start() {
	s.wg.Add(1)
	go s.loop()
}

func (s *Scheduler) loop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.RunOnce()
		}
	}
}

// RunOnce performs a single housekeeping pass. It is exported so tests and
// callers can drive the scheduler deterministically.
func (s *Scheduler) RunOnce() {
	_, _ = s.service.ReleaseOverdueBookings()
	_ = s.service.CheckPreCoolingCompliance()
	_, _ = s.service.ReassignDelayedBookings()
}

// Stop signals the loop to exit and waits for it to drain. It is safe to call
// repeatedly and concurrently: the stop channel is closed exactly once, and
// subsequent calls return immediately once the loop has drained.
func (s *Scheduler) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
	s.wg.Wait()
}
