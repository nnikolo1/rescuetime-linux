# Shutdown waited 60 s when the queue held only stale sessions

1. **Manifestation:** `TestInProgressSessionNotDoubleCounted` started failing on 2026-12-27 after hanging 60 s ("submitted 30m0s in total, want exactly 2000s").
2. **Cause:** `Monitor.Shutdown` called `StartSubmit` and then waited for a result. `StartSubmit` prunes sessions older than 7 days first; when that emptied the queue no submission started, so Shutdown waited out its 60 s deadline. The test exposed it because its base time was a fixed date (2026-12-19) that became older than 7 days.
3. **Corrective action:** Shutdown now waits only if a submission is actually in flight (`m.submitting`). The test clock `t0` is now yesterday 10:00 local. Regression test: `TestShutdownWithStaleQueueDoesNotWait`.
