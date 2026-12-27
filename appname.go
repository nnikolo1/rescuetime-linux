package main

import "strings"

// appAliases maps lowercased WM_CLASS / app ids to the executable-style names
// RescueTime's desktop clients report, where the generic rules below would
// produce something less recognisable.
var appAliases = map[string]string{
	"gnome-terminal-server":      "gnome-terminal",
	"org.gnome.terminal":         "gnome-terminal",
	"org.gnome.console":          "kgx",
	"org.gnome.texteditor":       "gnome-text-editor",
	"org.gnome.settings":         "gnome-control-center",
	"gnome-control-center":       "gnome-control-center",
	"org.gnome.calculator":       "gnome-calculator",
	"org.gnome.systemmonitor":    "gnome-system-monitor",
	"org.gnome.software":         "gnome-software",
	"org.gnome.calendar":         "gnome-calendar",
	"org.gnome.extensions":       "gnome-extensions-app",
	"org.gnome.shell.extensions": "gnome-extensions-app",
	"code-url-handler":           "code",
	"code - insiders":            "code-insiders",
	"chromium-browser":           "chromium",
	"org.chromium.chromium":      "chromium",
	"brave-browser":              "brave",
	"org.mozilla.firefox":        "firefox",
	"org.mozilla.thunderbird":    "thunderbird",
	"libreoffice-writer":         "libreoffice",
	"libreoffice-calc":           "libreoffice",
	"libreoffice-impress":        "libreoffice",
	"libreoffice-startcenter":    "libreoffice",
	"soffice":                    "libreoffice",
	"jetbrains-idea":             "idea",
	"jetbrains-pycharm":          "pycharm",
	"jetbrains-goland":           "goland",
}

// ignoredShellClasses are "windows" that are part of the desktop itself, not apps.
var ignoredShellClasses = map[string]bool{
	"gnome-shell":         true,
	"ding":                true, // Desktop Icons NG (Ubuntu desktop icons)
	"xfdesktop":           true, // XFCE desktop
	"xfce4-panel":         true, // XFCE panel
	"com.rastersoft.ding": true,
}

// reverseDNSPrefixes are first labels that mark an app id like org.gnome.Nautilus.
var reverseDNSPrefixes = map[string]bool{
	"org": true, "com": true, "io": true, "net": true, "app": true, "dev": true,
	"de": true, "fr": true, "uk": true, "eu": true, "me": true, "info": true,
	"page": true, "xyz": true, "codes": true, "im": true,
}

// normalizeAppName maps a window's class / app id (falling back to the
// instance) to a stable app name, e.g. "Google-chrome" → "google-chrome",
// "org.gnome.Nautilus" → "nautilus", "firefox_firefox" (snap) → "firefox".
// It returns "" for desktop-shell windows that aren't app activity.
func normalizeAppName(class, instance string) string {
	name := strings.ToLower(strings.TrimSpace(class))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(instance))
	}
	if name == "" || ignoredShellClasses[name] {
		return ""
	}
	if alias, ok := appAliases[name]; ok {
		return alias
	}

	// Chrome/Chromium app windows and PWAs: "crx_<id>", "chrome-<site>-Default"
	if strings.HasPrefix(name, "crx_") || (strings.HasPrefix(name, "chrome-") && strings.HasSuffix(name, "-default")) {
		return "google-chrome"
	}

	// Snap apps: "<snap>_<app>", typically "firefox_firefox"
	if a, b, ok := strings.Cut(name, "_"); ok && a == b {
		name = a
	}

	// Reverse-DNS app ids: org.gnome.Nautilus → nautilus, com.mitchellh.ghostty → ghostty
	if parts := strings.Split(name, "."); len(parts) >= 3 && reverseDNSPrefixes[parts[0]] {
		name = parts[len(parts)-1]
		if alias, ok := appAliases[name]; ok {
			return alias
		}
	}

	return strings.ReplaceAll(name, " ", "-")
}
