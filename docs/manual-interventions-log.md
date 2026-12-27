# Manual interventions log

| When | Who | What | Why | Status |
|------|-----|------|-----|--------|
| 2026-12-19 | owner | Re-logged into GNOME after the Focused Window D-Bus extension was installed | GNOME Shell loads new extensions only at login (Wayland) | Done; not needed on XFCE |
| 2026-12-19 | owner | Ran `-activate` in a terminal (email + password) | The password must not pass through the assistant | Done; native API unusable anyway |
| 2026-12-19 | owner | Created a RescueTime API key and saved it in `~/.config/rescuetime-linux/.env` | Credential only the owner can create | Done |
| 2026-12-20 | owner | Set `git config --global user.name` / `user.email` | Commit identity is personal data | Done |
| 2026-12-27 | owner | `sudo apt install xdotool` | X11 backend needs it; install needs root | Done |
| 2026-12-27 | assistant | Installed `~/.config/autostart/rescuetime-linux.desktop` and restarted the service | XFCE doesn't start `graphical-session.target` | Done; automatic on later logins |
