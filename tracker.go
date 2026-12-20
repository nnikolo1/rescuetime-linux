package main

import (
	"sync"
	"time"
)

// ActivitySession represents a single continuous session with an application
type ActivitySession struct {
	StartTime   time.Time     `json:"start_time"`
	EndTime     time.Time     `json:"end_time"`
	AppClass    string        `json:"app_class"`
	WindowTitle string        `json:"window_title"`
	Duration    time.Duration `json:"duration"`
	Active      bool          `json:"active"` // true if session is currently ongoing
}

// ActivitySummary represents aggregated time spent in an application
type ActivitySummary struct {
	AppClass        string        `json:"app_class"`
	ActivityDetails string        `json:"activity_details"`
	TotalDuration   time.Duration `json:"total_duration"`
	SessionCount    int           `json:"session_count"`
	FirstSeen       time.Time     `json:"first_seen"`
	LastSeen        time.Time     `json:"last_seen"`
}

// ActivityTracker manages tracking of application usage sessions
type ActivityTracker struct {
	mu             sync.RWMutex
	currentSession *ActivitySession
	sessions       []ActivitySession
	mergeThreshold time.Duration // merge sessions shorter than this threshold
	minDuration    time.Duration // ignore sessions shorter than this

	// continuation is true when the current session was started by Checkpoint,
	// i.e. it continues a session that was already handed off. Such a session
	// is stored however short it is, so splitting never loses time.
	continuation bool

	// archived holds per-app totals of sessions removed by Drain, so the
	// exit summary and live stats still cover the whole run.
	archived map[string]ActivitySummary
}

// NewActivityTracker creates a new activity tracker with the given configuration
func NewActivityTracker(mergeThreshold, minDuration time.Duration) *ActivityTracker {
	return &ActivityTracker{
		sessions:       make([]ActivitySession, 0),
		mergeThreshold: mergeThreshold,
		minDuration:    minDuration,
		archived:       make(map[string]ActivitySummary),
	}
}

// StartSession begins tracking a new activity session
func (at *ActivityTracker) StartSession(appClass, windowTitle string) {
	at.StartSessionAt(time.Now(), appClass, windowTitle)
}

// StartSessionAt begins a new activity session at the given time,
// ending the current one (if any) at that time.
func (at *ActivityTracker) StartSessionAt(now time.Time, appClass, windowTitle string) {
	at.mu.Lock()
	defer at.mu.Unlock()

	// End the current session if one exists
	if at.currentSession != nil && at.currentSession.Active {
		at.endCurrentSessionUnsafe(now)
	}

	// Start new session
	at.currentSession = &ActivitySession{
		StartTime:   now,
		AppClass:    appClass,
		WindowTitle: windowTitle,
		Active:      true,
	}
	at.continuation = false
}

// endCurrentSessionUnsafe ends the current session (must be called with lock
// held). It reports whether the session was stored.
func (at *ActivityTracker) endCurrentSessionUnsafe(endTime time.Time) bool {
	if at.currentSession == nil || !at.currentSession.Active {
		return false
	}

	at.currentSession.EndTime = endTime
	at.currentSession.Duration = endTime.Sub(at.currentSession.StartTime)
	at.currentSession.Active = false

	// Only store sessions that meet minimum duration requirement
	// (continuations of an already-stored session are always kept)
	keep := at.currentSession.Duration >= at.minDuration ||
		(at.continuation && at.currentSession.Duration > 0)
	at.continuation = false
	if keep {
		// Check if we should merge with the last session
		if at.shouldMergeWithLastSession() {
			at.mergeWithLastSession()
		} else {
			// Store the session
			at.sessions = append(at.sessions, *at.currentSession)
		}
	}
	return keep
}

// EndCurrentSession ends the currently active session
func (at *ActivityTracker) EndCurrentSession() {
	at.EndCurrentSessionAt(time.Now())
}

// EndCurrentSessionAt ends the currently active session at the given time.
// Used to end a session at the moment the user went idle rather than when
// idleness was detected. A time before the session start is clamped to it.
func (at *ActivityTracker) EndCurrentSessionAt(t time.Time) {
	at.mu.Lock()
	defer at.mu.Unlock()
	if at.currentSession != nil && t.Before(at.currentSession.StartTime) {
		t = at.currentSession.StartTime
	}
	at.endCurrentSessionUnsafe(t)
}

// Checkpoint closes the current session at now and immediately continues it
// as a new session with the same app and title, so the time so far can be
// handed off (Drain) without waiting for the user to switch windows.
func (at *ActivityTracker) Checkpoint(now time.Time) {
	at.mu.Lock()
	defer at.mu.Unlock()
	if at.currentSession == nil || !at.currentSession.Active {
		return
	}
	app, title, start := at.currentSession.AppClass, at.currentSession.WindowTitle, at.currentSession.StartTime
	stored := at.endCurrentSessionUnsafe(now)
	at.currentSession = &ActivitySession{
		StartTime:   now,
		AppClass:    app,
		WindowTitle: title,
		Active:      true,
	}
	// Only a continuation of a stored piece bypasses the minimum duration;
	// otherwise the session is just restarted and judged as a whole later.
	if !stored {
		at.currentSession.StartTime = start
	}
	at.continuation = stored
}

// Drain removes and returns all completed sessions. Their totals are kept
// for summaries.
func (at *ActivityTracker) Drain() []ActivitySession {
	at.mu.Lock()
	defer at.mu.Unlock()
	out := at.sessions
	for _, s := range out {
		addToSummary(at.archived, s, s.Duration)
	}
	at.sessions = make([]ActivitySession, 0)
	return out
}

// SnapshotAt returns copies of the completed sessions plus the current
// session as if it ended at now, without changing the tracker. Used to
// persist in-progress data for crash recovery.
func (at *ActivityTracker) SnapshotAt(now time.Time) []ActivitySession {
	at.mu.RLock()
	defer at.mu.RUnlock()
	out := make([]ActivitySession, len(at.sessions), len(at.sessions)+1)
	copy(out, at.sessions)
	if c := at.currentSession; c != nil && c.Active && now.After(c.StartTime) {
		d := now.Sub(c.StartTime)
		if d >= at.minDuration || at.continuation {
			snap := *c
			snap.EndTime = now
			snap.Duration = d
			snap.Active = false
			out = append(out, snap)
		}
	}
	return out
}

// addToSummary adds a session's time to the per-app summary map.
func addToSummary(m map[string]ActivitySummary, s ActivitySession, d time.Duration) {
	summary, exists := m[s.AppClass]
	if !exists {
		summary = ActivitySummary{
			AppClass:        s.AppClass,
			ActivityDetails: s.WindowTitle,
			FirstSeen:       s.StartTime,
			LastSeen:        s.EndTime,
		}
	}
	summary.TotalDuration += d
	summary.SessionCount++
	if s.StartTime.Before(summary.FirstSeen) {
		summary.FirstSeen = s.StartTime
	}
	if !s.EndTime.Before(summary.LastSeen) {
		summary.LastSeen = s.EndTime
		summary.ActivityDetails = s.WindowTitle
	}
	m[s.AppClass] = summary
}

// shouldMergeWithLastSession checks if current session should be merged with the previous one
func (at *ActivityTracker) shouldMergeWithLastSession() bool {
	if len(at.sessions) == 0 || at.currentSession == nil {
		return false
	}

	lastSession := &at.sessions[len(at.sessions)-1]

	// Can only merge sessions of the same application
	if lastSession.AppClass != at.currentSession.AppClass {
		return false
	}

	// Check if the gap between sessions is within merge threshold
	gap := at.currentSession.StartTime.Sub(lastSession.EndTime)
	return gap <= at.mergeThreshold
}

// mergeWithLastSession merges current session with the last stored session
func (at *ActivityTracker) mergeWithLastSession() {
	if len(at.sessions) == 0 || at.currentSession == nil {
		return
	}

	lastSession := &at.sessions[len(at.sessions)-1]

	// Extend the last session to include the current session
	lastSession.EndTime = at.currentSession.EndTime
	lastSession.Duration = lastSession.EndTime.Sub(lastSession.StartTime)

	// Use the most recent window title
	lastSession.WindowTitle = at.currentSession.WindowTitle
}

// GetActivitySummaries aggregates sessions by application class, including
// drained sessions and the in-progress session.
func (at *ActivityTracker) GetActivitySummaries() map[string]ActivitySummary {
	at.mu.RLock()
	defer at.mu.RUnlock()

	summaries := make(map[string]ActivitySummary, len(at.archived))
	for k, v := range at.archived {
		summaries[k] = v
	}
	for _, session := range at.sessions {
		addToSummary(summaries, session, session.Duration)
	}
	if c := at.currentSession; c != nil && c.Active {
		now := time.Now()
		cur := *c
		cur.EndTime = now
		addToSummary(summaries, cur, now.Sub(c.StartTime))
	}
	return summaries
}

// ClearCompletedSessions removes all completed sessions, keeping only the current active session
func (at *ActivityTracker) ClearCompletedSessions() {
	at.mu.Lock()
	defer at.mu.Unlock()

	// Clear all stored sessions but keep the current active one
	at.sessions = make([]ActivitySession, 0)
}

// GetSessions returns a copy of all completed sessions
func (at *ActivityTracker) GetSessions() []ActivitySession {
	at.mu.RLock()
	defer at.mu.RUnlock()

	result := make([]ActivitySession, len(at.sessions))
	copy(result, at.sessions)
	return result
}

// LoadSessions merges persisted sessions into the tracker
func (at *ActivityTracker) LoadSessions(sessions []ActivitySession) {
	at.mu.Lock()
	defer at.mu.Unlock()

	at.sessions = append(sessions, at.sessions...)
}
