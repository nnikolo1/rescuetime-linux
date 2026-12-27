package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func formatWindowOutput(windowName, windowClass string) string {
	if windowClass != "" {
		return fmt.Sprintf("Active Window: %s (%s)", windowName, windowClass)
	}
	return fmt.Sprintf("Active Window: %s", windowName)
}

// printActivitySummary prints a summary of tracked activities
func printActivitySummary(tracker *ActivityTracker) {
	fmt.Println("\n=== Activity Summary ===")

	summaries := tracker.GetActivitySummaries()
	if len(summaries) == 0 {
		fmt.Println("No activities tracked.")
		return
	}

	totalTime := time.Duration(0)
	for _, summary := range summaries {
		totalTime += summary.TotalDuration
	}

	fmt.Printf("Total tracking time: %v\n\n", totalTime.Round(time.Second))

	for appClass, summary := range summaries {
		percentage := float64(summary.TotalDuration) / float64(totalTime) * 100
		fmt.Printf("%s: %v (%.1f%%) - %d sessions\n",
			appClass,
			summary.TotalDuration.Round(time.Second),
			percentage,
			summary.SessionCount)
		fmt.Printf("  └─ %s\n\n", summary.ActivityDetails)
	}
}

// printLiveStats prints a compact top-5 apps by duration
func printLiveStats(tracker *ActivityTracker, startTime time.Time) {
	summaries := tracker.GetActivitySummaries()
	if len(summaries) == 0 {
		return
	}

	// Sort by duration (top 5)
	type entry struct {
		app      string
		duration time.Duration
	}
	var sorted []entry
	for app, s := range summaries {
		sorted = append(sorted, entry{app, s.TotalDuration})
	}
	// Simple insertion sort — at most ~20 apps
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j].duration > sorted[j-1].duration; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	if len(sorted) > 5 {
		sorted = sorted[:5]
	}

	elapsed := time.Since(startTime).Round(time.Second)
	fmt.Printf("\n--- Stats (uptime %v) ---\n", elapsed)
	for _, e := range sorted {
		fmt.Printf("  %s: %v\n", e.app, e.duration.Round(time.Second))
	}
	fmt.Println("---")
}

func getCurrentWindowInfo(backend WindowBackend) (string, error) {
	window, err := backend.GetActiveWindow()
	if err != nil {
		return "", err
	}
	if window == nil {
		return "No focused window", nil
	}
	return formatWindowOutput(window.Title, window.Class), nil
}

func main() {
	// Command line flags
	monitor := flag.Bool("monitor", false, "Continuously monitor for window changes")
	track := flag.Bool("track", false, "Monitor and track time spent in applications")
	submit := flag.Bool("submit", false, "Submit activity data to RescueTime API")
	dryRun := flag.Bool("dry-run", false, "Track and print the sessions that would be submitted, without sending or saving anything")
	quiet := flag.Bool("quiet", false, "Don't print each window change (for running as a service)")
	backendName := flag.String("backend", "", "Window backend: auto, gnome, hyprland, xdotool (default from config / RESCUE_TIME_BACKEND)")
	activateFlag := flag.Bool("activate", false, "Register this computer with RescueTime (asks for email/password) and save the native API keys to ~/.config/rescuetime-linux/.env")
	configPath := flag.String("config", "", "Config file path (default: ~/.config/rescuetime-linux/config.json)")

	// Stats flags
	stats := flag.Bool("stats", false, "Show periodic activity statistics")
	statsInterval := flag.Duration("stats-interval", 60*time.Second, "Interval for live stats display (e.g., 10s, 60s)")

	// These flags override config file values
	interval := flag.String("interval", "", "Polling interval (e.g., 100ms, 1s)")
	submissionInterval := flag.String("submission-interval", "", "Submission interval (e.g., 15m, 1h)")
	logLevel := flag.String("log-level", "", "Log level: debug, info, warn, error")
	logFile := flag.String("log-file", "", "Log file path")
	flag.Parse()

	// Load configuration: defaults < config file < CLI flags < environment
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading config: %v\n", err)
		os.Exit(1)
	}

	// Apply CLI flag overrides (only flags that were explicitly set)
	cliFlags := make(map[string]string)
	intervalSet := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "interval":
			cliFlags["interval"] = *interval
			intervalSet = true
		case "submission-interval":
			cliFlags["submission-interval"] = *submissionInterval
		case "log-level":
			cliFlags["log-level"] = *logLevel
		case "log-file":
			cliFlags["log-file"] = *logFile
		}
	})
	cfg.ApplyCLIFlags(cliFlags)

	// Set up structured logging (using final resolved config)
	level := parseLogLevel(cfg.LogLevel)
	cleanupLogger := setupLogger(level, cfg.LogFile)
	defer cleanupLogger()

	if *activateFlag {
		envPath := filepath.Join(configDir(), ".env")
		if err := runActivate(envPath); err != nil {
			fmt.Fprintf(os.Stderr, "Activation failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// .env holds secrets and optional RESCUE_TIME_* settings
	envFile := cfg.ResolveEnvFile()
	if envFile != "" {
		if err := loadEnvFile(envFile); err != nil {
			slog.Error("failed to load .env file", "path", envFile, "error", err)
			os.Exit(1)
		}
		slog.Debug("loaded env file", "path", envFile)
	}
	if err := cfg.ApplyEnv(os.Getenv); err != nil {
		slog.Error("invalid setting", "error", err)
		os.Exit(1)
	}
	if *backendName != "" {
		cfg.Backend = *backendName
	}

	backend, idle, err := SelectBackend(cfg.Backend)
	if err != nil {
		slog.Error("no window backend available", "error", err)
		os.Exit(1)
	}

	// GNOME gets pushed app switches; xdotool starts two processes per poll.
	// Both use a 5 s default to save CPU (an X11 switch is seen up to 5 s late).
	if (backend.Name() == "gnome" || backend.Name() == "xdotool") && !intervalSet && cfg.PollingInterval == DefaultConfig().PollingInterval {
		cfg.PollingInterval = Duration{5 * time.Second}
	}

	slog.Info("starting",
		"backend", backend.Name(),
		"session", os.Getenv("XDG_SESSION_TYPE"),
		"polling_interval", cfg.PollingInterval.Duration,
		"idle_threshold", cfg.IdleThreshold.Duration,
		"exclude_titles", cfg.ExcludeTitles,
		"ignore_apps", strings.Join(cfg.IgnoreApps, ","))
	if cfg.IdleThreshold.Duration <= 0 {
		idle = nil
	} else if idle == nil {
		slog.Info("idle/lock detection not available for this backend")
	}

	if !*monitor && !*track && !*dryRun {
		// Single execution mode
		currentInfo, err := getCurrentWindowInfo(backend)
		if err != nil {
			slog.Error("failed to get window info", "error", err)
			os.Exit(1)
		}
		fmt.Println(currentInfo)
		return
	}

	m := NewMonitor(backend, idle, cfg)
	m.quiet = *quiet

	switch {
	case *dryRun:
		if *submit {
			slog.Warn("-dry-run given: nothing will be submitted")
		}
		m.submitter = &DryRunSubmitter{
			Out:       os.Stdout,
			UseNative: os.Getenv("RESCUE_TIME_DATA_KEY") != "" || os.Getenv("RESCUE_TIME_ACCOUNT_KEY") != "",
		}
	case *submit:
		rs := NewRescueTimeSubmitter()
		if rs.APIKey == "" && !rs.UseNative {
			slog.Error("no RescueTime credentials: set RESCUE_TIME_API_KEY (or the native account/data keys) in the environment or .env",
				"env_file", envFile)
			os.Exit(1)
		}
		m.submitter = rs
	}

	// Dry runs neither read nor write the real queue, so they can't eat or
	// duplicate data the service would send.
	if !*dryRun {
		store, err := NewPersistenceStore(cfg.PersistencePath)
		if err != nil {
			slog.Warn("persistence disabled", "error", err)
		} else if err := store.Lock(); err != nil {
			slog.Error("cannot start", "error", err)
			os.Exit(1)
		} else {
			m.store = store
			m.Load()
		}
	}

	mode := "Tracking application usage"
	switch {
	case *dryRun:
		mode = "Dry run: tracking and printing what would be submitted"
	case *monitor && !*track:
		mode = "Monitoring window changes"
	}
	fmt.Printf("%s (polling every %v). Press Ctrl+C to stop.\n", mode, cfg.PollingInterval.Duration)
	if m.submitter != nil {
		slog.Info("submission enabled", "interval", cfg.SubmissionInterval.Duration, "dry_run", *dryRun)
	}

	m.Run(cfg.PollingInterval.Duration, cfg.SubmissionInterval.Duration, *stats, *statsInterval)

	if !*quiet {
		printActivitySummary(m.tracker)
	}
}
