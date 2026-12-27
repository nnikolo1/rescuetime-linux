package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	maxErrorBackoff = time.Minute
	persistInterval = time.Minute
	queueMaxAge     = 7 * 24 * time.Hour // unsent sessions older than this are dropped
	queueMaxLen     = 20000
	shutdownTimeout = 60 * time.Second
)

// failureLog logs the first failure of a kind as an error and the recovery
// as info; repeats in between go to debug so a broken backend can't flood
// the journal.
type failureLog struct {
	failing bool
	since   time.Time
}

func (f *failureLog) fail(now time.Time, msg string, err error) {
	if !f.failing {
		f.failing, f.since = true, now
		slog.Error(msg, "error", err)
		return
	}
	slog.Debug(msg, "error", err)
}

func (f *failureLog) ok(now time.Time, msg string) {
	if f.failing {
		slog.Info(msg, "after", now.Sub(f.since).Round(time.Second))
		f.failing = false
	}
}

// awayStatus decides whether the user is away. since is when they were last
// active (so idle time isn't counted).
func awayStatus(st IdleState, threshold time.Duration, now time.Time) (away bool, since time.Time, reason string) {
	switch {
	case st.Locked:
		return true, now.Add(-st.Idle), "screen locked"
	case threshold > 0 && st.Idle >= threshold:
		return true, now.Add(-st.Idle), "idle"
	}
	return false, time.Time{}, ""
}

// Monitor turns window/idle observations into sessions and hands completed
// sessions to a persistent queue that is submitted periodically.
type Monitor struct {
	backend       WindowBackend
	idle          IdleDetector // nil: no idle detection
	idleThreshold time.Duration
	tracker       *ActivityTracker
	cleaner       *TitleCleaner
	excludeTitles bool
	ignore        map[string]bool
	store         *PersistenceStore // nil: nothing persisted (dry run)
	submitter     Submitter         // nil: no submission
	mergeGap      time.Duration
	quiet         bool

	// current window state
	hasCurrent bool
	curApp     string
	curTitle   string
	away       bool

	winErr, idleErr failureLog

	// queue of completed sessions waiting to be submitted
	queue      []ActivitySession
	inflight   []ActivitySession
	submitting bool
	results    chan []bool
}

func NewMonitor(backend WindowBackend, idle IdleDetector, cfg Config) *Monitor {
	m := &Monitor{
		backend:       backend,
		idle:          idle,
		idleThreshold: cfg.IdleThreshold.Duration,
		tracker:       NewActivityTracker(cfg.MergeThreshold.Duration, cfg.MinDuration.Duration),
		cleaner:       NewTitleCleaner(),
		excludeTitles: cfg.ExcludeTitles,
		ignore:        map[string]bool{},
		mergeGap:      cfg.MergeThreshold.Duration,
		results:       make(chan []bool, 1),
	}
	for _, a := range cfg.IgnoreApps {
		m.ignore[strings.ToLower(strings.TrimSpace(a))] = true
	}
	return m
}

// classify maps a window to (app, title) or ok=false for "no activity".
func (m *Monitor) classify(w *ActiveWindow) (app, title string, ok bool) {
	if w == nil {
		return "", "", false
	}
	app = normalizeAppName(w.Class, w.Instance)
	if app == "" {
		return "", "", false
	}
	if m.ignore[app] || m.ignore[strings.ToLower(w.Class)] {
		return "", "", false
	}
	if !m.excludeTitles {
		title = m.cleaner.Clean(app, w.Title)
	}
	return app, title, true
}

func (m *Monitor) endCurrent(t time.Time) {
	if m.hasCurrent {
		m.tracker.EndCurrentSessionAt(t)
		m.hasCurrent = false
		m.curApp, m.curTitle = "", ""
	}
}

// Poll observes idle state and the focused window once. It returns the
// window backend's error, if any, so the caller can back off.
func (m *Monitor) Poll(now time.Time) error {
	if m.idle != nil {
		st, err := m.idle.State()
		if err != nil {
			m.idleErr.fail(now, "idle/lock detection failed; time is counted as active", err)
		} else {
			m.idleErr.ok(now, "idle/lock detection recovered")
		}
		if away, since, reason := awayStatus(st, m.idleThreshold, now); away {
			if !m.away {
				m.away = true
				slog.Info("away: pausing tracking", "reason", reason, "since", since.Format("15:04:05"))
				m.endCurrent(since)
			}
			return nil
		}
		if m.away {
			m.away = false
			slog.Info("back: resuming tracking")
		}
	}

	w, err := m.backend.GetActiveWindow()
	if err != nil {
		m.winErr.fail(now, "cannot read the focused window; not tracking until it works again", err)
		m.endCurrent(now)
		return err
	}
	m.winErr.ok(now, "focused window detection recovered")

	app, title, ok := m.classify(w)
	if !ok {
		if m.hasCurrent {
			slog.Debug("no tracked window in focus")
		}
		m.endCurrent(now)
		return nil
	}
	if m.hasCurrent && app == m.curApp && title == m.curTitle {
		return nil
	}

	m.tracker.StartSessionAt(now, app, title)
	m.hasCurrent, m.curApp, m.curTitle = true, app, title
	if m.quiet {
		slog.Debug("window changed", "app", app, "title", title)
	} else {
		fmt.Printf("%s [%s]\n", formatWindowOutput(title, app), now.Format("15:04:05"))
	}
	return nil
}

// enqueue appends sessions to the queue, merging with the last queued
// session the same way the tracker merges (same app, small gap).
func (m *Monitor) enqueue(sessions ...ActivitySession) {
	for _, s := range sessions {
		if n := len(m.queue); n > 0 {
			last := &m.queue[n-1]
			gap := s.StartTime.Sub(last.EndTime)
			if last.AppClass == s.AppClass && gap >= 0 && gap <= m.mergeGap {
				last.EndTime = s.EndTime
				last.Duration = last.EndTime.Sub(last.StartTime)
				last.WindowTitle = s.WindowTitle
				continue
			}
		}
		s.Active = false
		m.queue = append(m.queue, s)
	}
}

// pruneQueue drops sessions too old to be worth sending and caps the size.
func (m *Monitor) pruneQueue(now time.Time) {
	kept := m.queue[:0]
	dropped := 0
	for _, s := range m.queue {
		if now.Sub(s.EndTime) > queueMaxAge {
			dropped++
			continue
		}
		kept = append(kept, s)
	}
	m.queue = kept
	if over := len(m.queue) - queueMaxLen; over > 0 {
		m.queue = m.queue[over:]
		dropped += over
	}
	if dropped > 0 {
		slog.Warn("dropped old unsent sessions", "count", dropped)
	}
}

// Load puts sessions persisted by a previous run into the queue.
func (m *Monitor) Load() {
	if m.store == nil {
		return
	}
	saved, err := m.store.LoadSessions()
	if err != nil {
		slog.Warn("failed to load saved sessions", "error", err)
		return
	}
	sort.Slice(saved, func(i, j int) bool { return saved[i].StartTime.Before(saved[j].StartTime) })
	m.enqueue(saved...)
}

// Save writes everything not yet confirmed as submitted (in-flight, queued,
// tracked, and the in-progress session up to now) to disk.
func (m *Monitor) Save(now time.Time) {
	if m.store == nil {
		return
	}
	all := make([]ActivitySession, 0, len(m.inflight)+len(m.queue)+8)
	all = append(all, m.inflight...)
	all = append(all, m.queue...)
	all = append(all, m.tracker.SnapshotAt(now)...)
	if len(all) == 0 {
		if err := m.store.Clear(); err != nil {
			slog.Warn("failed to clear saved sessions", "error", err)
		}
		return
	}
	sort.Slice(all, func(i, j int) bool { return all[i].StartTime.Before(all[j].StartTime) })
	if err := m.store.SaveSessions(all); err != nil {
		slog.Warn("failed to save sessions", "error", err)
	}
}

// collect moves completed tracker sessions (including the in-progress one
// up to now) into the queue.
func (m *Monitor) collect(now time.Time) {
	m.tracker.Checkpoint(now)
	m.enqueue(m.tracker.Drain()...)
	m.pruneQueue(now)
}

// StartSubmit hands the queue to the submitter in the background.
func (m *Monitor) StartSubmit(now time.Time) {
	m.collect(now)
	if m.submitter == nil || m.submitting || len(m.queue) == 0 {
		m.Save(now)
		return
	}
	m.inflight, m.queue = m.queue, nil
	m.submitting = true
	m.Save(now)
	batch := append([]ActivitySession(nil), m.inflight...)
	go func() { m.results <- m.submitter.Submit(batch) }()
}

// FinishSubmit re-queues sessions that weren't sent and persists the result.
func (m *Monitor) FinishSubmit(done []bool, now time.Time) {
	var failed []ActivitySession
	for i, s := range m.inflight {
		if i >= len(done) || !done[i] {
			failed = append(failed, s)
		}
	}
	if len(failed) > 0 {
		slog.Info("keeping unsent sessions for the next attempt", "count", len(failed))
	}
	m.queue = append(failed, m.queue...)
	m.inflight = nil
	m.submitting = false
	m.Save(now)
}

// Shutdown ends tracking, makes a last submission attempt (bounded in time)
// and persists whatever is left.
func (m *Monitor) Shutdown(now time.Time) {
	if !m.away {
		m.endCurrent(now)
	}
	m.enqueue(m.tracker.Drain()...)

	if m.submitter != nil {
		deadline := time.After(shutdownTimeout)
		if m.submitting {
			select {
			case done := <-m.results:
				m.FinishSubmit(done, time.Now())
			case <-deadline:
				slog.Warn("submission still running at shutdown; sessions kept for next run")
				m.Save(time.Now())
				return
			}
		}
		if len(m.queue) > 0 {
			m.StartSubmit(time.Now())
		}
		if m.submitting { // StartSubmit may have pruned the queue to nothing
			select {
			case done := <-m.results:
				m.FinishSubmit(done, time.Now())
			case <-deadline:
				slog.Warn("final submission timed out; sessions kept for next run")
			}
		}
	}
	m.Save(time.Now())
}

// Run is the main loop. It returns after SIGINT/SIGTERM.
func (m *Monitor) Run(pollInterval, submitInterval time.Duration, showStats bool, statsInterval time.Duration) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	pollTimer := time.NewTimer(0)
	defer pollTimer.Stop()
	delay := pollInterval

	var changes <-chan struct{}
	if n, ok := m.backend.(ChangeNotifier); ok {
		changes = n.Changes()
	}

	persistTicker := time.NewTicker(persistInterval)
	defer persistTicker.Stop()

	var submitChan <-chan time.Time
	if m.submitter != nil {
		t := time.NewTicker(submitInterval)
		defer t.Stop()
		submitChan = t.C
	}

	var statsChan <-chan time.Time
	startTime := time.Now()
	if showStats {
		t := time.NewTicker(statsInterval)
		defer t.Stop()
		statsChan = t.C
	}

	for {
		select {
		case sig := <-sigChan:
			slog.Info("shutting down", "signal", sig.String())
			m.Shutdown(time.Now())
			return

		case <-pollTimer.C:
			if err := m.Poll(time.Now()); err != nil {
				delay = min(max(delay*2, pollInterval), maxErrorBackoff)
			} else {
				delay = pollInterval
			}
			pollTimer.Reset(delay)

		case <-changes:
			if delay == pollInterval { // not backing off
				m.Poll(time.Now())
			}

		case <-persistTicker.C:
			m.Save(time.Now())

		case <-submitChan:
			m.StartSubmit(time.Now())

		case done := <-m.results:
			m.FinishSubmit(done, time.Now())

		case <-statsChan:
			printLiveStats(m.tracker, startTime)
		}
	}
}
