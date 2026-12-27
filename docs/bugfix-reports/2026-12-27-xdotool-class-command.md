# X11 backend could not read window classes

1. **Manifestation:** on XFCE/X11 the xdotool backend failed every poll: `xdotool: Unknown command: getwindowclassname`.
2. **Cause:** the backend (inherited from upstream) called `xdotool getwindowclassname`, which the installed xdotool (Ubuntu 26.04) doesn't have.
3. **Corrective action:** the class (and instance) now come from `xprop -id <window> WM_CLASS`; auto-detection requires both `xdotool` and `xprop`. Test: `TestParseWMClass`.
