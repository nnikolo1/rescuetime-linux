package main

import (
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"
)

// Recorded from `gdbus call ... org.gnome.shell.extensions.FocusedWindow.Get`
// on GNOME Shell 50.1 with extension version 12.
const recordedPtyxisReply = `{"title":"◐ RescueTime time tracking on Ubuntu — claude --resume ","wm_class":"org.gnome.Ptyxis","wm_class_instance":"org.gnome.Ptyxis","pid":29114,"id":3096017017,"width":702,"height":539,"x":642,"y":287,"focus":true,"in_current_workspace":true,"moveable":true,"resizeable":true,"canclose":true,"canmaximize":true,"maximized":false,"canminimize":true,"display":{},"frame_type":0,"window_type":0,"layer":2,"monitor":0,"role":null,"area":{},"area_all":{},"area_cust":{}}`

func TestParseFocusedWindowRecorded(t *testing.T) {
	w, err := parseFocusedWindow(recordedPtyxisReply)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil {
		t.Fatal("expected a window")
	}
	if w.Class != "org.gnome.Ptyxis" || w.Instance != "org.gnome.Ptyxis" {
		t.Errorf("class/instance = %q/%q", w.Class, w.Instance)
	}
	if w.Title != "◐ RescueTime time tracking on Ubuntu — claude --resume " {
		t.Errorf("title = %q", w.Title)
	}
	if got := normalizeAppName(w.Class, w.Instance); got != "ptyxis" {
		t.Errorf("app = %q, want ptyxis", got)
	}
}

func TestParseFocusedWindowNoFocus(t *testing.T) {
	// The extension returns "{}" when no window has focus (desktop, overview).
	w, err := parseFocusedWindow("{}")
	if err != nil || w != nil {
		t.Fatalf("got %+v, %v; want nil, nil", w, err)
	}
}

func TestParseFocusedWindowDesktopType(t *testing.T) {
	w, err := parseFocusedWindow(`{"title":"Desktop Icons","wm_class":"Ding","window_type":1}`)
	if err != nil || w != nil {
		t.Fatalf("got %+v, %v; want nil, nil for desktop window", w, err)
	}
}

func TestParseFocusedWindowNullFields(t *testing.T) {
	w, err := parseFocusedWindow(`{"title":"Untitled","wm_class":null,"wm_class_instance":"gimp","window_type":0}`)
	if err != nil || w == nil {
		t.Fatalf("got %+v, %v", w, err)
	}
	if got := normalizeAppName(w.Class, w.Instance); got != "gimp" {
		t.Errorf("app = %q, want gimp (from instance)", got)
	}
}

func TestParseFocusedWindowGarbage(t *testing.T) {
	if _, err := parseFocusedWindow("not json"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestIsMissingObject(t *testing.T) {
	missing := dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}
	if !isMissingObject(missing) {
		t.Error("UnknownObject should count as missing extension")
	}
	if isMissingObject(dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply"}) {
		t.Error("NoReply is transient, not missing")
	}
	if isMissingObject(errors.New("boom")) {
		t.Error("plain error is not missing object")
	}
}

func TestParseWMClass(t *testing.T) {
	for out, want := range map[string][2]string{
		`WM_CLASS(STRING) = "ptyxis", "ptyxis"`:                 {"ptyxis", "ptyxis"},
		`WM_CLASS(STRING) = "xfce4-terminal", "Xfce4-terminal"`: {"xfce4-terminal", "Xfce4-terminal"},
		`WM_CLASS(STRING) = "solo"`:                             {"solo", ""},
		`WM_CLASS:  not found.`:                                 {"", ""},
	} {
		if i, c := parseWMClass(out); i != want[0] || c != want[1] {
			t.Errorf("parseWMClass(%q) = %q, %q; want %q", out, i, c, want)
		}
	}
}
