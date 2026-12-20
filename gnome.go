package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// D-Bus interface of the "Focused Window D-Bus" GNOME Shell extension
// (https://extensions.gnome.org/extension/5592/, uuid focused-window-dbus@flexagoon.com).
// Verified with gdbus introspect on GNOME Shell 50.1, extension version 12:
//
//	org.gnome.shell.extensions.FocusedWindow
//	  Get(out s window)            JSON object, or "{}" when nothing has focus
//	  signal FocusChanged(s window) emitted when the focused *app* changes
const (
	focusedWindowBusName = "org.gnome.Shell"
	focusedWindowPath    = "/org/gnome/shell/extensions/FocusedWindow"
	focusedWindowIface   = "org.gnome.shell.extensions.FocusedWindow"

	idleMonitorBusName = "org.gnome.Mutter.IdleMonitor"
	idleMonitorPath    = "/org/gnome/Mutter/IdleMonitor/Core"
	idleMonitorIface   = "org.gnome.Mutter.IdleMonitor"

	screenSaverBusName = "org.gnome.ScreenSaver"
	screenSaverPath    = "/org/gnome/ScreenSaver"
	screenSaverIface   = "org.gnome.ScreenSaver"

	dbusCallTimeout = 2 * time.Second
)

// metaWindowTypeDesktop is Meta.WindowType.DESKTOP (desktop icons layer).
const metaWindowTypeDesktop = 1

// ErrExtensionUnavailable means GNOME Shell answered but the extension's
// object isn't there: not installed, disabled, or broken by a GNOME update.
var ErrExtensionUnavailable = errors.New("Focused Window D-Bus GNOME extension is not available " +
	"(install focused-window-dbus@flexagoon.com, enable it, and log out and back in)")

// focusedWindowReply is the subset of the extension's JSON reply we use.
type focusedWindowReply struct {
	Title           string `json:"title"`
	WMClass         string `json:"wm_class"`
	WMClassInstance string `json:"wm_class_instance"`
	PID             int    `json:"pid"`
	WindowType      int    `json:"window_type"`
}

// parseFocusedWindow parses the extension's Get() reply. It returns
// (nil, nil) when nothing has focus or the focused window is the desktop.
func parseFocusedWindow(reply string) (*ActiveWindow, error) {
	var r focusedWindowReply
	if err := json.Unmarshal([]byte(reply), &r); err != nil {
		return nil, fmt.Errorf("unexpected reply from Focused Window extension: %v", err)
	}
	if r.WMClass == "" && r.WMClassInstance == "" && r.Title == "" {
		return nil, nil
	}
	if r.WindowType == metaWindowTypeDesktop {
		return nil, nil
	}
	return &ActiveWindow{Class: r.WMClass, Instance: r.WMClassInstance, Title: r.Title}, nil
}

// sessionBus is a lazily (re)connected private session bus connection
// shared by the GNOME backend and idle detector.
type sessionBus struct {
	mu   sync.Mutex
	conn *dbus.Conn
}

func (b *sessionBus) get() (*dbus.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil && b.conn.Connected() {
		return b.conn, nil
	}
	if b.conn != nil {
		b.conn.Close()
		b.conn = nil
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("cannot connect to D-Bus session bus: %w", err)
	}
	b.conn = conn
	return conn, nil
}

func (b *sessionBus) call(dest, path, method string, out any) error {
	conn, err := b.get()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbusCallTimeout)
	defer cancel()
	return conn.Object(dest, dbus.ObjectPath(path)).CallWithContext(ctx, method, 0).Store(out)
}

// isMissingObject reports whether a D-Bus error means the remote object or
// service does not exist (as opposed to a transient failure).
func isMissingObject(err error) bool {
	var dErr dbus.Error
	if errors.As(err, &dErr) {
		switch dErr.Name {
		case "org.freedesktop.DBus.Error.UnknownObject",
			"org.freedesktop.DBus.Error.UnknownMethod",
			"org.freedesktop.DBus.Error.UnknownInterface",
			"org.freedesktop.DBus.Error.ServiceUnknown":
			return true
		}
	}
	return false
}

// GnomeBackend reads the focused window from the Focused Window D-Bus
// extension and subscribes to its FocusChanged signal.
type GnomeBackend struct {
	bus     *sessionBus
	changes chan struct{}

	subMu      sync.Mutex
	subscribed *dbus.Conn
}

func NewGnomeBackend(bus *sessionBus) *GnomeBackend {
	return &GnomeBackend{bus: bus, changes: make(chan struct{}, 1)}
}

func (g *GnomeBackend) Name() string { return "gnome" }

func (g *GnomeBackend) Changes() <-chan struct{} { return g.changes }

func (g *GnomeBackend) GetActiveWindow() (*ActiveWindow, error) {
	if conn, err := g.bus.get(); err == nil {
		g.subscribe(conn)
	}
	var reply string
	err := g.bus.call(focusedWindowBusName, focusedWindowPath, focusedWindowIface+".Get", &reply)
	if err != nil {
		if isMissingObject(err) {
			return nil, fmt.Errorf("%w: %v", ErrExtensionUnavailable, err)
		}
		return nil, fmt.Errorf("focused window D-Bus call failed: %w", err)
	}
	return parseFocusedWindow(reply)
}

// subscribe listens for FocusChanged on conn (once per connection).
// Signals only wake the poll loop; the reply is re-read with Get().
func (g *GnomeBackend) subscribe(conn *dbus.Conn) {
	g.subMu.Lock()
	defer g.subMu.Unlock()
	if g.subscribed == conn {
		return
	}
	err := conn.AddMatchSignal(
		dbus.WithMatchObjectPath(focusedWindowPath),
		dbus.WithMatchInterface(focusedWindowIface),
		dbus.WithMatchMember("FocusChanged"),
	)
	if err != nil {
		slog.Debug("cannot subscribe to FocusChanged, polling only", "error", err)
		return
	}
	ch := make(chan *dbus.Signal, 16)
	conn.Signal(ch)
	g.subscribed = conn
	go func() {
		for range ch { // closed when the connection closes
			select {
			case g.changes <- struct{}{}:
			default: // a wake-up is already pending
			}
		}
	}()
}

// GnomeIdleDetector reads idle time from Mutter and lock state from
// GNOME's screensaver interface.
type GnomeIdleDetector struct {
	bus *sessionBus
}

func (d *GnomeIdleDetector) State() (IdleState, error) {
	var st IdleState
	var errs []error

	var idleMs uint64
	if err := d.bus.call(idleMonitorBusName, idleMonitorPath, idleMonitorIface+".GetIdletime", &idleMs); err != nil {
		errs = append(errs, fmt.Errorf("Mutter IdleMonitor: %w", err))
	} else {
		st.Idle = time.Duration(idleMs) * time.Millisecond
	}

	var locked bool
	if err := d.bus.call(screenSaverBusName, screenSaverPath, screenSaverIface+".GetActive", &locked); err != nil {
		errs = append(errs, fmt.Errorf("ScreenSaver: %w", err))
	} else {
		st.Locked = locked
	}
	return st, errors.Join(errs...)
}
