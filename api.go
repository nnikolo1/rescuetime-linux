package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// RescueTimePayload represents the data structure for RescueTime API (legacy offline time API)
type RescueTimePayload struct {
	StartTime       string `json:"start_time"`         // YYYY-MM-DD HH:MM:SS, local time
	EndTime         string `json:"end_time,omitempty"` // YYYY-MM-DD HH:MM:SS, local time
	Duration        int    `json:"duration,omitempty"` // minutes; unused when EndTime is set
	ActivityName    string `json:"activity_name"`      // application class
	ActivityDetails string `json:"activity_details"`   // window title/details
}

// UserClientEventPayload represents the native RescueTime user_client_events API format
type UserClientEventPayload struct {
	UserClientEvent UserClientEvent `json:"user_client_event"`
}

// UserClientEvent represents a single activity tracking event
type UserClientEvent struct {
	EventDescription string `json:"event_description"` // application class
	StartTime        string `json:"start_time"`        // RFC 3339 format: 2025-09-30T12:00:00Z
	EndTime          string `json:"end_time"`          // RFC 3339 format: 2025-09-30T12:01:00Z
	WindowTitle      string `json:"window_title"`      // window title
	Application      string `json:"application"`       // application class (redundant with event_description)
}

// loadEnvFile loads environment variables from a .env file
func loadEnvFile(filepath string) error {
	file, err := os.Open(filepath)
	if err != nil {
		return fmt.Errorf("failed to open .env file: %v", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Split on first '=' sign
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		// Strip optional surrounding quotes
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}

		// Real environment variables take precedence over the file
		if _, exists := os.LookupEnv(key); !exists {
			os.Setenv(key, value)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("error reading .env file: %v", err)
	}

	return nil
}

// sessionToUserClientEvent converts a session to the native API format
func sessionToUserClientEvent(s ActivitySession) UserClientEventPayload {
	return UserClientEventPayload{
		UserClientEvent: UserClientEvent{
			EventDescription: s.AppClass,
			StartTime:        s.StartTime.UTC().Format(time.RFC3339),
			EndTime:          s.EndTime.UTC().Format(time.RFC3339),
			WindowTitle:      s.WindowTitle,
			Application:      s.AppClass,
		},
	}
}

// submitToRescueTime submits activity data to RescueTime API with retry logic (legacy offline time API)
func submitToRescueTime(apiKey string, payload RescueTimePayload) error {
	const maxRetries = 3
	const baseDelay = 1 * time.Second

	var lastErr error

	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			// Exponential backoff: 1s, 2s, 4s
			delay := baseDelay * time.Duration(math.Pow(2, float64(attempt-1)))
			slog.Debug("retrying legacy API submission",
				"delay", delay, "attempt", attempt+1, "max_attempts", maxRetries)
			time.Sleep(delay)
		}

		// Convert payload to JSON
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("failed to marshal payload: %v", err)
		}

		// Create request
		url := fmt.Sprintf("https://www.rescuetime.com/anapi/offline_time_post?key=%s", apiKey)
		req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
		if err != nil {
			lastErr = fmt.Errorf("failed to create request: %v", err)
			continue
		}

		req.Header.Set("Content-Type", "application/json")

		// Send request
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("request failed: %v", err)
			continue
		}

		// Read response body
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		// Check response status
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			slog.Info("submitted to RescueTime (legacy)",
				"app", payload.ActivityName, "start", payload.StartTime,
				"end", payload.EndTime, "status", resp.StatusCode,
				"response", firstLine(string(body)))
			return nil
		}

		lastErr = fmt.Errorf("API returned status %d: %s", resp.StatusCode, firstLine(string(body)))

		// Don't retry on client errors (4xx)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return fmt.Errorf("%w: %v", errLegacyRejected, lastErr)
		}
	}

	return fmt.Errorf("failed after %d attempts: %v", maxRetries, lastErr)
}

// errLegacyRejected: the Offline Time API answered 4xx (bad request or key).
var errLegacyRejected = errors.New("Offline Time API rejected the request")

// errNativeUnauthorized: the native API rejected the credentials (both
// query-parameter and Bearer auth) or the request format (4xx, e.g.
// 422 "Invalid ClientEvent"). Retrying won't help until the code or keys change.
var errNativeUnauthorized = errors.New("native API rejected the request")

// submitUserClientEvent submits activity data to native RescueTime user_client_events API
func submitUserClientEvent(apiKey string, payload UserClientEventPayload) error {
	const maxRetries = 3
	const baseDelay = 1 * time.Second

	var lastErr error
	var tryBearerAuth bool

	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			// Exponential backoff: 1s, 2s, 4s
			delay := baseDelay * time.Duration(math.Pow(2, float64(attempt-1)))
			slog.Debug("retrying native API submission",
				"delay", delay, "attempt", attempt+1, "max_attempts", maxRetries)
			time.Sleep(delay)
		}

		// Convert payload to JSON
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("failed to marshal payload: %v", err)
		}

		var req *http.Request

		// Try Bearer token auth if query param auth failed with 401
		if tryBearerAuth {
			url := "https://api.rescuetime.com/api/resource/user_client_events"
			req, err = http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
			if err != nil {
				lastErr = fmt.Errorf("failed to create request: %v", err)
				continue
			}
			dataKey := os.Getenv("RESCUE_TIME_DATA_KEY")
			if dataKey == "" {
				dataKey = apiKey
			}
			req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", dataKey))

			accountKey := os.Getenv("RESCUE_TIME_ACCOUNT_KEY")
			if accountKey != "" {
				req.URL.RawQuery = fmt.Sprintf("key=%s", accountKey)
			}
		} else {
			authKey := os.Getenv("RESCUE_TIME_ACCOUNT_KEY")
			if authKey == "" {
				authKey = apiKey
			}
			url := fmt.Sprintf("https://api.rescuetime.com/api/resource/user_client_events?key=%s", authKey)
			req, err = http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
			if err != nil {
				lastErr = fmt.Errorf("failed to create request: %v", err)
				continue
			}
		}

		// Set headers matching the official app
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.Header.Set("User-Agent", "RescueTime/2.16.5.1 (Linux)")

		// Send request
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("request failed: %v", err)
			continue
		}

		// Read response body
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		// Check response status
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			authMethod := "query parameter"
			if tryBearerAuth {
				authMethod = "Bearer token"
			}
			slog.Info("submitted to RescueTime (native)",
				"auth", authMethod,
				"app", payload.UserClientEvent.Application,
				"start", payload.UserClientEvent.StartTime,
				"end", payload.UserClientEvent.EndTime)
			return nil
		}

		lastErr = fmt.Errorf("API returned status %d: %s", resp.StatusCode, string(body))

		// If we got 401 with query param auth, try Bearer token auth next
		if resp.StatusCode == 401 && !tryBearerAuth {
			slog.Warn("query parameter auth failed, trying Bearer token",
				"status", resp.StatusCode)
			tryBearerAuth = true
			continue
		}

		if resp.StatusCode == 401 {
			return fmt.Errorf("%w: HTTP 401", errNativeUnauthorized)
		}

		// Don't retry on other client errors (4xx)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return fmt.Errorf("%w: %v", errNativeUnauthorized, lastErr)
		}
	}

	return fmt.Errorf("failed after %d attempts: %v", maxRetries, lastErr)
}

// Submitter sends sessions somewhere. It returns, per input session,
// whether that session is done (sent, or deliberately discarded); sessions
// not done stay queued and are retried later.
type Submitter interface {
	Submit(sessions []ActivitySession) []bool
}

// RescueTimeSubmitter sends sessions to the native user_client_events API
// when account/data keys are set, falling back to the legacy Offline Time
// API (which needs RESCUE_TIME_API_KEY and RescueTime Premium).
type RescueTimeSubmitter struct {
	APIKey    string // legacy Offline Time API key (may be empty)
	UseNative bool   // account or data key present

	nativeOff atomic.Bool // set after the native API rejects the credentials

	// for tests
	sendNative func(UserClientEventPayload) error
	sendLegacy func(RescueTimePayload) error
}

func NewRescueTimeSubmitter() *RescueTimeSubmitter {
	apiKey := os.Getenv("RESCUE_TIME_API_KEY")
	rs := &RescueTimeSubmitter{
		APIKey:    apiKey,
		UseNative: os.Getenv("RESCUE_TIME_DATA_KEY") != "" || os.Getenv("RESCUE_TIME_ACCOUNT_KEY") != "",
	}
	rs.sendNative = func(p UserClientEventPayload) error { return submitUserClientEvent(apiKey, p) }
	rs.sendLegacy = func(p RescueTimePayload) error { return submitToRescueTime(apiKey, p) }
	return rs
}

// legacyGroup is a run of back-to-back sessions of one app, sent as one
// Offline Time entry with its real start and end time.
type legacyGroup struct {
	payload RescueTimePayload
	indexes []int
	start   time.Time
	end     time.Time
	tail    bool // ends at the batch's latest end: may continue in the next batch
}

const (
	// legacyJoinGap: sessions of the same app this close together are one
	// run (checkpointed pieces of one session are exactly contiguous).
	legacyJoinGap = 2 * time.Second
	// legacyMaxRun: the Offline Time API refuses entries over 4 hours.
	legacyMaxRun     = 4 * time.Hour
	legacyTimeFormat = "2006-01-02 15:04:05"
)

// groupForLegacy turns sessions into Offline Time entries placed where the
// time really happened. RescueTime keeps, per 5-minute block, only the
// seconds no other device logged, so placement decides what counts.
func groupForLegacy(sessions []ActivitySession, indexes []int) []legacyGroup {
	idx := append([]int(nil), indexes...)
	sort.SliceStable(idx, func(a, b int) bool {
		return sessions[idx[a]].StartTime.Before(sessions[idx[b]].StartTime)
	})
	var groups []legacyGroup
	var latest time.Time
	for _, i := range idx {
		s := sessions[i]
		end := s.StartTime.Add(s.Duration)
		if end.After(latest) {
			latest = end
		}
		if n := len(groups); n > 0 {
			g := &groups[n-1]
			gap := s.StartTime.Sub(g.end)
			if g.payload.ActivityName == s.AppClass && gap >= -legacyJoinGap && gap <= legacyJoinGap &&
				end.Sub(g.start) <= legacyMaxRun {
				g.indexes = append(g.indexes, i)
				if end.After(g.end) {
					g.end = end
				}
				if s.WindowTitle != "" {
					g.payload.ActivityDetails = s.WindowTitle
				}
				continue
			}
		}
		groups = append(groups, legacyGroup{
			payload: RescueTimePayload{ActivityName: s.AppClass, ActivityDetails: s.WindowTitle},
			indexes: []int{i},
			start:   s.StartTime,
			end:     end,
		})
	}
	for k := range groups {
		g := &groups[k]
		g.payload.StartTime = g.start.Local().Format(legacyTimeFormat)
		g.payload.EndTime = g.end.Local().Format(legacyTimeFormat)
		g.tail = !g.end.Before(latest.Add(-legacyJoinGap))
	}
	return groups
}

// legacyHoldTail bounds how long a short trailing run waits for its continuation.
const legacyHoldTail = 30 * time.Minute

func (rs *RescueTimeSubmitter) Submit(sessions []ActivitySession) []bool {
	done := make([]bool, len(sessions))
	if len(sessions) == 0 {
		return done
	}

	pending := make([]int, 0, len(sessions))
	for i := range sessions {
		pending = append(pending, i)
	}

	var nativeOK, legacyOK int

	if rs.UseNative && !rs.nativeOff.Load() {
		const maxConcurrent = 3
		sem := make(chan struct{}, maxConcurrent)
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, i := range pending {
			wg.Add(1)
			sem <- struct{}{}
			go func(i int) {
				defer wg.Done()
				defer func() { <-sem }()
				if rs.nativeOff.Load() {
					return
				}
				err := rs.sendNative(sessionToUserClientEvent(sessions[i]))
				mu.Lock()
				defer mu.Unlock()
				if errors.Is(err, errNativeUnauthorized) {
					if rs.nativeOff.CompareAndSwap(false, true) {
						slog.Warn("native API rejected the request; using the Offline Time API until restart",
							"error", err,
							"hint", "remove RESCUE_TIME_ACCOUNT_KEY/RESCUE_TIME_DATA_KEY from .env to skip the native API")
					}
					return
				}
				if err != nil {
					slog.Warn("native API failed", "app", sessions[i].AppClass, "error", err)
					return
				}
				done[i] = true
				nativeOK++
			}(i)
		}
		wg.Wait()
		pending = pending[:0]
		for i := range sessions {
			if !done[i] {
				pending = append(pending, i)
			}
		}
	}

	if len(pending) > 0 && rs.APIKey != "" {
		for _, g := range groupForLegacy(sessions, pending) {
			if g.tail && g.end.Sub(g.start) < time.Minute && time.Since(g.end) < legacyHoldTail {
				continue // short and may still grow: wait for the next batch
			}
			err := rs.sendLegacy(g.payload)
			if err != nil && errors.Is(err, errLegacyRejected) && g.end.Sub(g.start) < time.Minute {
				slog.Debug("Offline Time API refused a short entry; dropping it",
					"app", g.payload.ActivityName, "error", err)
				err = nil
			} else if err != nil {
				slog.Warn("legacy API failed", "app", g.payload.ActivityName, "error", err)
				continue
			} else {
				legacyOK += len(g.indexes)
			}
			for _, i := range g.indexes {
				done[i] = true
			}
		}
	}

	slog.Info("submission complete", "sessions", len(sessions),
		"native", nativeOK, "legacy", legacyOK, "not_sent", len(sessions)-nativeOK-legacyOK)
	return done
}

// DryRunSubmitter prints what would be sent and sends nothing.
type DryRunSubmitter struct {
	Out       io.Writer
	UseNative bool
}

func (d *DryRunSubmitter) Submit(sessions []ActivitySession) []bool {
	done := make([]bool, len(sessions))
	api := "legacy Offline Time API (offline_time_post)"
	if d.UseNative {
		api = "native API (user_client_events)"
	}
	var total time.Duration
	for _, s := range sessions {
		total += s.Duration
	}
	fmt.Fprintf(d.Out, "\n--- dry run %s: %d session(s), %v total, would go to the %s ---\n",
		time.Now().Format("15:04:05"), len(sessions), total.Round(time.Second), api)
	for i, s := range sessions {
		title := s.WindowTitle
		if len(title) > 70 {
			title = title[:67] + "..."
		}
		fmt.Fprintf(d.Out, "  %s–%s  %8v  %-22s %q\n",
			s.StartTime.Local().Format("15:04:05"), s.EndTime.Local().Format("15:04:05"),
			s.Duration.Round(time.Second), s.AppClass, title)
		done[i] = true
	}
	if len(sessions) > 0 {
		head := "  as Offline Time entries (back-to-back sessions joined, real times):"
		if d.UseNative {
			head = "  if the native API refuses them, as Offline Time entries:"
		}
		fmt.Fprintln(d.Out, head)
		idx := make([]int, len(sessions))
		for i := range idx {
			idx[i] = i
		}
		for _, g := range groupForLegacy(sessions, idx) {
			fmt.Fprintf(d.Out, "    %s – %s  %8v  %s\n", g.payload.StartTime, g.payload.EndTime[11:],
				g.end.Sub(g.start).Round(time.Second), g.payload.ActivityName)
		}
	}
	fmt.Fprintln(d.Out, "---")
	return done
}
