# Blind spots

| When | Area | Unverified | Why left | How/when to find out | Status |
|------|------|-----------|----------|----------------------|--------|
| 2026-12-27 | XFCE autostart | The service restarts by itself at the next XFCE login | Needs a real logout/login | Owner logs out and in; check `journalctl --user -u rescuetime-linux` | Open |
| 2026-12-27 | X11 lock | light-locker's `GetActive` returns true while the screen is locked | Needs a real lock | Lock the screen during a dry run | Open |
| 2026-12-20 | Offline Time | Whether entries under ~30 s are ever counted by RescueTime | Their 5-min blocks were already full | Compare reports with the service log over a few days | Open |
| 2026-12-19 | Deskflow | Input sharing may credit time here while the cursor is on the other computer | Owner hasn't said how they use it | Ask the owner / compare reports | Open |
