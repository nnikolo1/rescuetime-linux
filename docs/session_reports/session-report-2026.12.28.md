# Session report 2026-12-28

- 08:08 Owner asked why highlighting no longer copies in a new terminal window. Found: the window is Ptyxis (no copy-on-select); Clipman is installed but not running or configured. Answered; no change made.
- 08:1x Owner said yes to Clipman. `xfce4-panel --add=clipman` added nothing (two panels: it asks which one). Instead: started `xfce4-clipman` (notification-area icon); user autostart override `~/.config/autostart/xfce4-clipman-plugin-autostart.desktop` with `Hidden=false` (Ubuntu ships `Hidden=true`); xfconf `xfce4-panel:/plugins/clipman/settings/add-primary-clipboard` before: unset, after: `true`.
- 08:15 Owner chose the local merge: master fast-forwarded to xfce-x11 (116732f, tests pass) and pushed.
