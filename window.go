package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ActiveWindow represents the active window's essential properties.
type ActiveWindow struct {
	Class    string // WM_CLASS class (X11) or app id (Wayland)
	Instance string // WM_CLASS instance, if the backend knows it
	Title    string
}

// WindowBackend abstracts active window detection across compositors.
// GetActiveWindow returns (nil, nil) when no window has focus (desktop,
// overview, lock screen): that is "no activity", not an error.
type WindowBackend interface {
	GetActiveWindow() (*ActiveWindow, error)
	Name() string
}

// ChangeNotifier is implemented by backends that can push focus changes.
// A value on the channel means "poll now"; backends still get polled
// periodically for title changes.
type ChangeNotifier interface {
	Changes() <-chan struct{}
}

// IdleState is the user's presence as reported by the desktop.
type IdleState struct {
	Idle   time.Duration // time since last keyboard/mouse input
	Locked bool          // screen locked / screensaver active
}

// IdleDetector reports idle time and lock state. It may return a partial
// state together with an error (e.g. idle time known, lock state not).
type IdleDetector interface {
	State() (IdleState, error)
}

// HyprlandBackend gets the active window via hyprctl (Hyprland compositor).
type HyprlandBackend struct{}

type hyprctlWindow struct {
	Class string `json:"class"`
	Title string `json:"title"`
}

func (b *HyprlandBackend) GetActiveWindow() (*ActiveWindow, error) {
	cmd := exec.Command("hyprctl", "activewindow", "-j")
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get active window from hyprctl: %v", err)
	}

	var window hyprctlWindow
	err = json.Unmarshal(output, &window)
	if err != nil {
		return nil, fmt.Errorf("failed to parse hyprctl JSON output: %v", err)
	}
	if window.Class == "" && window.Title == "" {
		return nil, nil
	}

	return &ActiveWindow{Class: window.Class, Title: window.Title}, nil
}

func (b *HyprlandBackend) Name() string { return "hyprland" }

// XdotoolBackend gets the active window via xdotool and its class via xprop
// (X11/XWayland). xdotool has no portable class command.
type XdotoolBackend struct{}

func (b *XdotoolBackend) GetActiveWindow() (*ActiveWindow, error) {
	// Get window ID first to avoid race between class/title lookups
	idOut, err := exec.Command("xdotool", "getactivewindow").Output()
	if err != nil {
		return nil, fmt.Errorf("xdotool getactivewindow failed: %v", err)
	}
	windowID := strings.TrimSpace(string(idOut))

	instance, class, err := xpropWMClass(windowID)
	if err != nil {
		return nil, err
	}

	titleOut, err := exec.Command("xdotool", "getwindowname", windowID).Output()
	if err != nil {
		return nil, fmt.Errorf("xdotool getwindowname failed: %v", err)
	}

	title := strings.TrimSpace(string(titleOut))
	if class == "" && instance == "" && title == "" {
		return nil, nil
	}
	return &ActiveWindow{Class: class, Instance: instance, Title: title}, nil
}

func (b *XdotoolBackend) Name() string { return "xdotool" }

// detectBackendName picks a backend from the environment.
// Preference: GNOME (via the Focused Window D-Bus extension) when running
// GNOME, then Hyprland, then xdotool.
func detectBackendName(getenv func(string) string, has func(string) bool) (string, error) {
	desktop := strings.ToUpper(getenv("XDG_CURRENT_DESKTOP"))
	for _, d := range strings.Split(desktop, ":") {
		if d == "GNOME" {
			return "gnome", nil
		}
	}
	if getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" || has("hyprctl") {
		return "hyprland", nil
	}
	if getenv("DISPLAY") != "" && has("xdotool") && has("xprop") {
		return "xdotool", nil
	}
	return "", fmt.Errorf("no window backend found (XDG_CURRENT_DESKTOP=%q): "+
		"use GNOME with the Focused Window D-Bus extension, Hyprland, or install xdotool and xprop (X11)",
		getenv("XDG_CURRENT_DESKTOP"))
}

// SelectBackend returns the window backend (and idle detector, if the
// backend has one) for name: "gnome", "hyprland", "xdotool" or "auto"/"".
func SelectBackend(name string) (WindowBackend, IdleDetector, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == "auto" {
		hasCmd := func(c string) bool { _, err := exec.LookPath(c); return err == nil }
		detected, err := detectBackendName(os.Getenv, hasCmd)
		if err != nil {
			return nil, nil, err
		}
		name = detected
	}

	switch name {
	case "gnome":
		bus := &sessionBus{}
		return NewGnomeBackend(bus), &GnomeIdleDetector{bus: bus}, nil
	case "hyprland", "xdotool":
		if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
			return nil, nil, fmt.Errorf("no graphical display found (WAYLAND_DISPLAY and DISPLAY unset)")
		}
		if name == "hyprland" {
			return &HyprlandBackend{}, nil, nil
		}
		return &XdotoolBackend{}, &X11IdleDetector{bus: &sessionBus{}}, nil
	default:
		return nil, nil, fmt.Errorf("unknown backend %q (want auto, gnome, hyprland or xdotool)", name)
	}
}
