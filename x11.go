package main

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/screensaver"
	"github.com/jezek/xgb/xproto"
)

// wmClassRe matches xprop output: WM_CLASS(STRING) = "instance", "Class"
var wmClassRe = regexp.MustCompile(`=\s*"([^"]*)"(?:,\s*"([^"]*)")?`)

// parseWMClass returns instance and class from `xprop WM_CLASS` output
// (empty when the window has none).
func parseWMClass(out string) (instance, class string) {
	m := wmClassRe.FindStringSubmatch(out)
	if m == nil {
		return "", ""
	}
	return m[1], m[2]
}

// X11IdleDetector reads idle time from the X server's MIT-SCREEN-SAVER
// extension and the lock state from the screensaver's D-Bus service
// (light-locker and xfce4-screensaver answer as org.gnome.ScreenSaver).
type X11IdleDetector struct {
	bus  *sessionBus
	mu   sync.Mutex
	conn *xgb.Conn
	root xproto.Window
}

func (d *X11IdleDetector) idle() (time.Duration, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.conn == nil {
		conn, err := xgb.NewConn()
		if err != nil {
			return 0, err
		}
		if err := screensaver.Init(conn); err != nil {
			conn.Close()
			return 0, err
		}
		d.conn = conn
		d.root = xproto.Setup(conn).DefaultScreen(conn).Root
	}
	info, err := screensaver.QueryInfo(d.conn, xproto.Drawable(d.root)).Reply()
	if err != nil {
		d.conn.Close() // reconnect next time (X server restarted, session ended)
		d.conn = nil
		return 0, err
	}
	return time.Duration(info.MsSinceUserInput) * time.Millisecond, nil
}

func (d *X11IdleDetector) State() (IdleState, error) {
	var st IdleState
	var errs []error
	if idle, err := d.idle(); err != nil {
		errs = append(errs, fmt.Errorf("X11 MIT-SCREEN-SAVER: %w", err))
	} else {
		st.Idle = idle
	}
	var locked bool
	if err := d.bus.call(screenSaverBusName, screenSaverPath, screenSaverIface+".GetActive", &locked); err != nil {
		errs = append(errs, fmt.Errorf("ScreenSaver: %w", err))
	} else {
		st.Locked = locked
	}
	return st, errors.Join(errs...)
}

// xprop reads the WM_CLASS of a window.
func xpropWMClass(windowID string) (instance, class string, err error) {
	out, err := exec.Command("xprop", "-id", windowID, "WM_CLASS").Output()
	if err != nil {
		return "", "", fmt.Errorf("xprop WM_CLASS failed: %v", err)
	}
	instance, class = parseWMClass(strings.TrimSpace(string(out)))
	return instance, class, nil
}
