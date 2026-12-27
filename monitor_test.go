package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeBackend struct {
	win *ActiveWindow
	err error
}

func (f *fakeBackend) GetActiveWindow() (*ActiveWindow, error) { return f.win, f.err }
func (f *fakeBackend) Name() string                            { return "fake" }

type fakeIdle struct{ st IdleState }

func (f *fakeIdle) State() (IdleState, error) { return f.st, nil }

// recordingSubmitter records batches and fails apps listed in failApps.
type recordingSubmitter struct {
	batches  [][]ActivitySession
	failApps map[string]bool
}

func (r *recordingSubmitter) Submit(s []ActivitySession) []bool {
	r.batches = append(r.batches, append([]ActivitySession(nil), s...))
	done := make([]bool, len(s))
	for i := range s {
		done[i] = !r.failApps[s[i].AppClass]
	}
	return done
}

// t0 is yesterday 10:00 local: recent enough not to be pruned as stale.
var t0 = func() time.Time {
	y, mo, d := time.Now().AddDate(0, 0, -1).Date()
	return time.Date(y, mo, d, 10, 0, 0, 0, time.Local)
}()

func at(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func win(class, title string) *ActiveWindow { return &ActiveWindow{Class: class, Title: title} }

func newTestMonitor(b WindowBackend, idle IdleDetector) *Monitor {
	cfg := DefaultConfig()
	m := NewMonitor(b, idle, cfg)
	m.quiet = true
	return m
}

// submitNow runs one synchronous submission cycle.
func submitNow(m *Monitor, now time.Time) {
	m.StartSubmit(now)
	if m.submitting {
		m.FinishSubmit(<-m.results, now)
	}
}

func TestAwayStatus(t *testing.T) {
	th := 180 * time.Second
	now := at(1000)
	if away, _, _ := awayStatus(IdleState{Idle: 179 * time.Second}, th, now); away {
		t.Error("179s idle should not be away")
	}
	away, since, reason := awayStatus(IdleState{Idle: 180 * time.Second}, th, now)
	if !away || reason != "idle" || !since.Equal(at(820)) {
		t.Errorf("180s idle: away=%v since=%v reason=%q", away, since, reason)
	}
	away, since, reason = awayStatus(IdleState{Idle: 2 * time.Second, Locked: true}, th, now)
	if !away || reason != "screen locked" || !since.Equal(at(998)) {
		t.Errorf("locked: away=%v since=%v reason=%q", away, since, reason)
	}
	if away, _, _ := awayStatus(IdleState{Idle: time.Hour}, 0, now); away {
		t.Error("threshold 0 disables idle detection")
	}
}

func TestIdleEndsSessionAtLastActivity(t *testing.T) {
	b := &fakeBackend{win: win("Code", "main.go")}
	idle := &fakeIdle{}
	m := newTestMonitor(b, idle)

	m.Poll(at(0))
	idle.st = IdleState{Idle: 200 * time.Second}
	m.Poll(at(500)) // detected at 500s, last input at 300s
	idle.st = IdleState{Idle: time.Second}
	m.Poll(at(900)) // back

	m.Shutdown(at(960))
	if len(m.queue) != 2 {
		t.Fatalf("queue = %+v, want 2 sessions", m.queue)
	}
	if d := m.queue[0].Duration; d != 300*time.Second {
		t.Errorf("first session %v, want 5m0s (idle time excluded)", d)
	}
	if !m.queue[1].StartTime.Equal(at(900)) || m.queue[1].Duration != 60*time.Second {
		t.Errorf("second session %+v, want 60s from 900s", m.queue[1])
	}
}

func TestLockEndsSession(t *testing.T) {
	b := &fakeBackend{win: win("Google-chrome", "Inbox")}
	idle := &fakeIdle{}
	m := newTestMonitor(b, idle)

	m.Poll(at(0))
	idle.st = IdleState{Locked: true, Idle: 5 * time.Second}
	m.Poll(at(120))
	m.Poll(at(600)) // still locked: nothing new
	m.Shutdown(at(700))

	if len(m.queue) != 1 || m.queue[0].Duration != 115*time.Second {
		t.Fatalf("queue = %+v, want one 115s session", m.queue)
	}
	if m.queue[0].AppClass != "google-chrome" {
		t.Errorf("app = %q", m.queue[0].AppClass)
	}
}

func TestNoFocusedWindowIsNoActivity(t *testing.T) {
	b := &fakeBackend{win: win("Code", "a")}
	m := newTestMonitor(b, nil)
	m.Poll(at(0))
	b.win = nil
	m.Poll(at(60))
	b.win = win("Code", "a")
	m.Poll(at(300))
	m.Shutdown(at(360))

	var total time.Duration
	for _, s := range m.queue {
		total += s.Duration
	}
	if total != 120*time.Second {
		t.Errorf("total %v, want 2m0s (gap without focus not counted); queue %+v", total, m.queue)
	}
}

func TestBackendErrorStopsCountingAndRecovers(t *testing.T) {
	b := &fakeBackend{win: win("Code", "a")}
	m := newTestMonitor(b, nil)
	m.Poll(at(0))
	b.win, b.err = nil, ErrExtensionUnavailable
	if err := m.Poll(at(60)); err == nil {
		t.Fatal("expected error from Poll")
	}
	if !m.winErr.failing {
		t.Error("failure not recorded")
	}
	m.Poll(at(70)) // repeated failure: logged at debug only
	b.win, b.err = win("Code", "a"), nil
	if err := m.Poll(at(200)); err != nil {
		t.Fatal(err)
	}
	if m.winErr.failing {
		t.Error("recovery not recorded")
	}
	m.Shutdown(at(260))
	var total time.Duration
	for _, s := range m.queue {
		total += s.Duration
	}
	if total != 120*time.Second {
		t.Errorf("total %v, want 2m0s", total)
	}
}

func TestPrivacyIgnoreAndExcludeTitles(t *testing.T) {
	b := &fakeBackend{win: win("Slack", "secret channel")}
	cfg := DefaultConfig()
	cfg.IgnoreApps = []string{"slack"}
	cfg.ExcludeTitles = true
	m := NewMonitor(b, nil, cfg)
	m.quiet = true

	m.Poll(at(0))
	b.win = win("Code", "secret.go")
	m.Poll(at(60))
	m.Shutdown(at(120))

	if len(m.queue) != 1 {
		t.Fatalf("queue = %+v, want only code", m.queue)
	}
	if m.queue[0].AppClass != "code" || m.queue[0].WindowTitle != "" {
		t.Errorf("got %+v, want app code with empty title", m.queue[0])
	}
}

func TestFailedSubmissionsAreKeptAndRetried(t *testing.T) {
	b := &fakeBackend{win: win("Code", "a")}
	m := newTestMonitor(b, nil)
	sub := &recordingSubmitter{failApps: map[string]bool{"code": true}}
	m.submitter = sub

	m.Poll(at(0))
	b.win = win("Google-chrome", "x")
	m.Poll(at(120))
	submitNow(m, at(240)) // code fails, chrome (in progress, checkpointed) succeeds

	if len(m.queue) != 1 || m.queue[0].AppClass != "code" {
		t.Fatalf("after first submit queue = %+v, want code kept", m.queue)
	}

	sub.failApps = nil
	submitNow(m, at(360))
	last := sub.batches[len(sub.batches)-1]
	if len(m.queue) != 0 {
		t.Errorf("queue not empty: %+v", m.queue)
	}
	// second batch: the retried code session plus chrome's continuation
	if len(last) != 2 || last[0].AppClass != "code" || last[1].AppClass != "google-chrome" {
		t.Errorf("second batch = %+v", last)
	}
	if !last[1].StartTime.Equal(at(240)) || last[1].Duration != 120*time.Second {
		t.Errorf("continuation = %+v, want 240s..360s", last[1])
	}
}

func TestInProgressSessionNotDoubleCounted(t *testing.T) {
	b := &fakeBackend{win: win("Code", "a")}
	m := newTestMonitor(b, nil)
	sub := &recordingSubmitter{}
	m.submitter = sub

	m.Poll(at(0))
	submitNow(m, at(900))
	submitNow(m, at(1800))
	m.Shutdown(at(2000))

	var total time.Duration
	for _, batch := range sub.batches {
		for _, s := range batch {
			total += s.Duration
		}
	}
	if total != 2000*time.Second {
		t.Errorf("submitted %v in total, want exactly 2000s", total)
	}
}

func TestShutdownWithStaleQueueDoesNotWait(t *testing.T) {
	m := newTestMonitor(&fakeBackend{}, nil)
	m.submitter = &recordingSubmitter{}
	old := time.Now().Add(-8 * 24 * time.Hour)
	m.queue = []ActivitySession{{StartTime: old, EndTime: old.Add(time.Minute), Duration: time.Minute, AppClass: "code"}}
	start := time.Now()
	m.Shutdown(time.Now())
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Shutdown waited %v with nothing to send", d)
	}
}

func TestSaveAndLoadQueue(t *testing.T) {
	dir := t.TempDir()
	store, err := NewPersistenceStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBackend{win: win("Code", "a")}
	m := newTestMonitor(b, nil)
	m.store = store
	m.Poll(at(0))
	m.Save(at(90)) // simulated crash right after: in-progress session saved

	m2 := newTestMonitor(b, nil)
	m2.store = store
	m2.Load()
	if len(m2.queue) != 1 || m2.queue[0].Duration != 90*time.Second || m2.queue[0].AppClass != "code" {
		t.Fatalf("loaded queue = %+v", m2.queue)
	}
}

func TestStoreLockExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	a, _ := NewPersistenceStore(path)
	b, _ := NewPersistenceStore(path)
	if err := a.Lock(); err != nil {
		t.Fatal(err)
	}
	if err := b.Lock(); err == nil {
		t.Fatal("second lock should fail")
	}
}

func TestDryRunPrintsSessions(t *testing.T) {
	var buf bytes.Buffer
	d := &DryRunSubmitter{Out: &buf}
	done := d.Submit([]ActivitySession{
		{StartTime: at(0), EndTime: at(150), Duration: 150 * time.Second, AppClass: "code", WindowTitle: "main.go"},
	})
	if len(done) != 1 || !done[0] {
		t.Error("dry run should mark sessions done")
	}
	out := buf.String()
	for _, want := range []string{"code", "main.go", "2m30s", "offline_time_post", "10:00:00 – 10:02:30"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestRescueTimeSubmitterNativeThenLegacyFallback(t *testing.T) {
	var native, legacy []string
	var mu sync.Mutex
	rs := &RescueTimeSubmitter{APIKey: "k", UseNative: true}
	rs.sendNative = func(p UserClientEventPayload) error {
		mu.Lock()
		defer mu.Unlock()
		native = append(native, p.UserClientEvent.Application)
		if p.UserClientEvent.Application == "slack" {
			return errors.New("500")
		}
		return nil
	}
	rs.sendLegacy = func(p RescueTimePayload) error {
		legacy = append(legacy, p.ActivityName)
		return nil
	}
	done := rs.Submit([]ActivitySession{
		{StartTime: at(0), EndTime: at(300), Duration: 300 * time.Second, AppClass: "code"},
		{StartTime: at(300), EndTime: at(600), Duration: 300 * time.Second, AppClass: "slack"},
	})
	if !done[0] || !done[1] {
		t.Errorf("done = %v", done)
	}
	if len(native) != 2 || len(legacy) != 1 || legacy[0] != "slack" {
		t.Errorf("native=%v legacy=%v", native, legacy)
	}
}

func TestLegacyEntriesUseRealTimes(t *testing.T) {
	var sent []RescueTimePayload
	rs := &RescueTimeSubmitter{APIKey: "k"}
	rs.sendLegacy = func(p RescueTimePayload) error { sent = append(sent, p); return nil }
	base := time.Now().Add(-20 * time.Minute).Truncate(time.Second)
	s := func(off, dur int, app, title string) ActivitySession {
		st := base.Add(time.Duration(off) * time.Second)
		return ActivitySession{StartTime: st, EndTime: st.Add(time.Duration(dur) * time.Second),
			Duration: time.Duration(dur) * time.Second, AppClass: app, WindowTitle: title}
	}
	f := func(off int) string {
		return base.Add(time.Duration(off) * time.Second).Local().Format(legacyTimeFormat)
	}
	done := rs.Submit([]ActivitySession{
		s(600, 30, "code", "c"),    // trailing and short: held for the next batch
		s(0, 100, "code", "a"),     // out of order on purpose
		s(100, 200, "code", "b"),   // contiguous checkpoint piece: joined
		s(300, 20, "nautilus", ""), // short but finished: sent with its real times
		s(400, 120, "code", "d"),   // same app after a gap: separate entry
	})
	want := []RescueTimePayload{
		{StartTime: f(0), EndTime: f(300), ActivityName: "code", ActivityDetails: "b"},
		{StartTime: f(300), EndTime: f(320), ActivityName: "nautilus"},
		{StartTime: f(400), EndTime: f(520), ActivityName: "code", ActivityDetails: "d"},
	}
	if len(sent) != len(want) {
		t.Fatalf("sent = %+v", sent)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, sent[i], want[i])
		}
	}
	if done[0] || !done[1] || !done[2] || !done[3] || !done[4] {
		t.Errorf("done = %v", done)
	}
	if b, _ := json.Marshal(sent[0]); strings.Contains(string(b), "duration") {
		t.Errorf("payload should use end_time, not duration: %s", b)
	}
}

func TestLegacySplitsAtFourHoursAndDropsRefusedShortEntries(t *testing.T) {
	var sent []RescueTimePayload
	rs := &RescueTimeSubmitter{APIKey: "k"}
	rs.sendLegacy = func(p RescueTimePayload) error {
		sent = append(sent, p)
		if p.ActivityName == "tiny" {
			return fmt.Errorf("%w: 400", errLegacyRejected)
		}
		return nil
	}
	base := time.Now().Add(-6 * time.Hour).Truncate(time.Second)
	var sess []ActivitySession
	for i := 0; i < 5; i++ { // 5 contiguous hours of code
		st := base.Add(time.Duration(i) * time.Hour)
		sess = append(sess, ActivitySession{StartTime: st, EndTime: st.Add(time.Hour), Duration: time.Hour, AppClass: "code"})
	}
	st := base.Add(5*time.Hour + time.Minute)
	sess = append(sess, ActivitySession{StartTime: st, EndTime: st.Add(15 * time.Second), Duration: 15 * time.Second, AppClass: "tiny"})
	done := rs.Submit(sess)
	if len(sent) != 3 {
		t.Fatalf("sent = %+v", sent)
	}
	for i, d := range done {
		if !d {
			t.Errorf("session %d not done", i)
		}
	}
}

func TestTrackerCheckpointKeepsShortContinuation(t *testing.T) {
	tr := NewActivityTracker(30*time.Second, 10*time.Second)
	tr.StartSessionAt(at(0), "code", "a")
	tr.Checkpoint(at(100))
	first := tr.Drain()
	tr.EndCurrentSessionAt(at(103)) // 3s continuation, below min duration
	rest := tr.Drain()
	if len(first) != 1 || first[0].Duration != 100*time.Second {
		t.Fatalf("first = %+v", first)
	}
	if len(rest) != 1 || rest[0].Duration != 3*time.Second {
		t.Fatalf("continuation lost: %+v", rest)
	}
	if got := tr.GetActivitySummaries()["code"].TotalDuration; got != 103*time.Second {
		t.Errorf("summary total %v, want 1m43s", got)
	}
}

func TestTrackerCheckpointRightAfterStartDoesNotKeepFragment(t *testing.T) {
	// A checkpoint 0s into a session must not let a 1s remainder through
	// (seen in a live dry run: a 1s "deskflow" session was submitted).
	tr := NewActivityTracker(30*time.Second, 10*time.Second)
	tr.StartSessionAt(at(0), "deskflow", "Deskflow")
	tr.Checkpoint(at(0))
	tr.StartSessionAt(at(1), "code", "a")
	if got := tr.Drain(); len(got) != 0 {
		t.Fatalf("got %+v, want nothing (1s total is below min duration)", got)
	}
	// ...but a short session that grows past the minimum across a checkpoint is kept whole
	tr.Checkpoint(at(5))
	tr.EndCurrentSessionAt(at(20))
	got := tr.Drain()
	if len(got) != 1 || !got[0].StartTime.Equal(at(1)) || got[0].Duration != 19*time.Second {
		t.Fatalf("got %+v, want one 19s session from 1s", got)
	}
}

func TestDetectBackendName(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	none := func(string) bool { return false }
	all := func(string) bool { return true }

	if n, _ := detectBackendName(env(map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}), all); n != "gnome" {
		t.Errorf("ubuntu:GNOME → %q", n)
	}
	if n, _ := detectBackendName(env(map[string]string{"XDG_CURRENT_DESKTOP": "Hyprland", "HYPRLAND_INSTANCE_SIGNATURE": "x"}), none); n != "hyprland" {
		t.Errorf("Hyprland → %q", n)
	}
	if n, _ := detectBackendName(env(map[string]string{"XDG_CURRENT_DESKTOP": "XFCE", "DISPLAY": ":0"}), func(c string) bool { return c == "xdotool" || c == "xprop" }); n != "xdotool" {
		t.Errorf("XFCE → %q", n)
	}
	if _, err := detectBackendName(env(map[string]string{"XDG_CURRENT_DESKTOP": "KDE"}), none); err == nil {
		t.Error("KDE without tools should fail")
	}
}

func TestApplyEnv(t *testing.T) {
	cfg := DefaultConfig()
	err := cfg.ApplyEnv(func(k string) string {
		return map[string]string{
			"RESCUE_TIME_IDLE_THRESHOLD": "300",
			"RESCUE_TIME_EXCLUDE_TITLES": "yes",
			"RESCUE_TIME_IGNORE_APPS":    " slack, signal ,,",
			"RESCUE_TIME_BACKEND":        "gnome",
		}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IdleThreshold.Duration != 5*time.Minute || !cfg.ExcludeTitles || cfg.Backend != "gnome" ||
		strings.Join(cfg.IgnoreApps, "|") != "slack|signal" {
		t.Errorf("cfg = %+v", cfg)
	}
	if err := cfg.ApplyEnv(func(k string) string {
		if k == "RESCUE_TIME_EXCLUDE_TITLES" {
			return "maybe"
		}
		return ""
	}); err == nil {
		t.Error("invalid bool should error")
	}
}

func TestParseActivationResponse(t *testing.T) {
	k, err := parseActivationResponse("c:\n- 0\n- RT:ok\naccount_key: abc123\nkey: DATA_xyz\n")
	if err != nil || k.AccountKey != "abc123" || k.DataKey != "DATA_xyz" {
		t.Errorf("yaml-like: %+v %v", k, err)
	}
	k, err = parseActivationResponse(`{"account_key":"a1","data_key":"d1"}`)
	if err != nil || k.AccountKey != "a1" || k.DataKey != "d1" {
		t.Errorf("json: %+v %v", k, err)
	}
	if _, err := parseActivationResponse("c:\n- 1\n- RT:error\n"); err == nil {
		t.Error("RT:error should fail")
	}
}

func TestUpdateEnvFileKeepsOtherLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte("# comment\nRESCUE_TIME_API_KEY=legacy\nRESCUE_TIME_ACCOUNT_KEY=old\n"), 0644)
	if err := updateEnvFile(path, map[string]string{"RESCUE_TIME_ACCOUNT_KEY": "new", "RESCUE_TIME_DATA_KEY": "dk"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	want := "# comment\nRESCUE_TIME_API_KEY=legacy\nRESCUE_TIME_ACCOUNT_KEY=new\nRESCUE_TIME_DATA_KEY=dk\n"
	if string(data) != want {
		t.Errorf("got %q", data)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestNativeUnauthorizedFallsBackAndStaysOff(t *testing.T) {
	var nativeCalls int32
	var legacy int
	rs := &RescueTimeSubmitter{APIKey: "k", UseNative: true}
	rs.sendNative = func(UserClientEventPayload) error {
		atomic.AddInt32(&nativeCalls, 1)
		return errNativeUnauthorized
	}
	rs.sendLegacy = func(RescueTimePayload) error { legacy++; return nil }
	sess := []ActivitySession{{StartTime: at(0), EndTime: at(300), Duration: 300 * time.Second, AppClass: "code"}}
	if done := rs.Submit(sess); !done[0] || legacy != 1 {
		t.Fatalf("first: done=%v legacy=%d", done, legacy)
	}
	calls := atomic.LoadInt32(&nativeCalls)
	if done := rs.Submit(sess); !done[0] || legacy != 2 {
		t.Fatalf("second: done=%v legacy=%d", done, legacy)
	}
	if atomic.LoadInt32(&nativeCalls) != calls {
		t.Error("native API should not be tried again after a 401")
	}
}
