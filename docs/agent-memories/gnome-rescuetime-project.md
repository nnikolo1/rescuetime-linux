---
name: gnome-rescuetime-project
description: "Goal and hard constraints for the GNOME Wayland port of rescuetime-linux (BRIEF.md) on the user's Ubuntu 26.04 mini PC"
metadata:
  node_type: memory
  type: project
  modified: 2026-12-19T17:19:09.333Z
---

User wants this Ubuntu 26.04 / GNOME 50 Wayland mini PC's app usage counted in their RescueTime account, run unattended as a systemd user service. Spec is BRIEF.md in the repo (written with Claude Web).

Constraints from the user:
- Ask before calling RescueTime `/activate` (registers a device) and before the first real (non-dry-run) submission.
- Never commit `.env` or keys.
- Websites are covered by the RescueTime Chrome extension; this tool only needs app + title.

State as of 2026-12-27: the user now uses **XFCE on X11** (lightdm), not GNOME — decided by the user. XFCE never starts graphical-session.target, so the unit needs the autostart entry (contrib/rescuetime-linux-autostart.desktop); the X11 backend uses xdotool + xprop, idle from the MIT-SCREEN-SAVER extension (light-locker's GetSessionIdleTime always returns 0), lock from light-locker on org.gnome.ScreenSaver. Work committed on branches gnome-wayland and xfce-x11 of the user's fork (origin nnikolo1/rescuetime-linux).

State as of 2026-12-19: GNOME backend, idle/lock, queue, dry-run, systemd unit (contrib/), tests and README done but not committed. Focused Window D-Bus extension (focused-window-dbus@flexagoon.com v12) installed by Claude with the user's permission. This PC is a Deskflow *server* (shares its keyboard/mouse with another computer), which can make idle detection credit time here while the user works on the other machine.

**Why:** these were stated up front as non-negotiable.
**How to apply:** check this before any submit/activate step; see [[deskflow-idle-caveat]] if accuracy questions come up.

## Offline Time API behaviour (verified 2026-12-20)
- Legacy offline_time_post works with the user's key (201 + JSON "Offline Time posted for …", per-5-min logs). Shows as "<Name> (offline)", Uncategorized.
- It only FILLS GAPS: any 5-min bucket time already logged by another device wins; overlapping offline time is dropped silently (the 1-min ptyxis entry on 12-19 22:16 vanished because claude.ai+Terminal filled that bucket).
- Test entry "Rescuetime-linux test (offline)" 2026-12-20 10:52 (5 min) was sent with the user's OK; user may delete it.
