package main

import "testing"

func TestNormalizeAppName(t *testing.T) {
	cases := []struct{ class, instance, want string }{
		{"Google-chrome", "google-chrome", "google-chrome"},
		{"google-chrome", "", "google-chrome"},
		{"Code", "code", "code"},
		{"code-url-handler", "", "code"},
		{"org.gnome.Nautilus", "org.gnome.Nautilus", "nautilus"},
		{"org.gnome.Ptyxis", "", "ptyxis"},
		{"gnome-terminal-server", "", "gnome-terminal"},
		{"org.gnome.TextEditor", "", "gnome-text-editor"},
		{"org.gnome.Settings", "", "gnome-control-center"},
		{"firefox_firefox", "", "firefox"},
		{"firefox", "Navigator", "firefox"},
		{"org.mozilla.firefox", "", "firefox"},
		{"com.mitchellh.ghostty", "", "ghostty"},
		{"org.deskflow.deskflow", "", "deskflow"},
		{"crx_abcdefghijklmnop", "", "google-chrome"},
		{"chrome-mail.google.com__mail_u_0-Default", "", "google-chrome"},
		{"Slack", "slack", "slack"},
		{"", "gimp", "gimp"},
		{"", "", ""},
		{"gnome-shell", "", ""},
		{"Xfdesktop", "xfdesktop", ""},
		{"Xfce4-panel", "xfce4-panel", ""},
		{"Xfce4-terminal", "xfce4-terminal", "xfce4-terminal"},
		{"Ding", "", ""},
		{"Some App", "", "some-app"},
	}
	for _, c := range cases {
		if got := normalizeAppName(c.class, c.instance); got != c.want {
			t.Errorf("normalizeAppName(%q, %q) = %q, want %q", c.class, c.instance, got, c.want)
		}
	}
}
