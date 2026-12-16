package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type Rule struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Group      string `json:"group"`
	ListenHost string `json:"listenHost"`
	ListenPort int    `json:"listenPort"`
	TargetHost string `json:"targetHost"`
	TargetPort int    `json:"targetPort"`
	Enabled    bool   `json:"enabled"`
	Notes      string `json:"notes"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
	Status     string `json:"status"`
	Error      string `json:"error"`
}

type AppState struct {
	Rules []Rule `json:"rules"`
	Logs  []Log  `json:"logs"`
	// Connections holds the number of established connections by rule ID.
	Connections    map[string]int `json:"connections"`
	OperationError string         `json:"operationError,omitempty"`
}

type Log struct {
	Time    string `json:"time"`
	RuleID  string `json:"ruleId"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

type AutoLaunchState struct {
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Message   string `json:"message"`
}

const launchAgentLabel = "com.yutat23.tcpforwarder"

const (
	dialTimeout      = 10 * time.Second
	minAcceptBackoff = 5 * time.Millisecond
	maxAcceptBackoff = time.Second
	// retryInterval is how often rules that failed to start are tried again.
	retryInterval = 10 * time.Second
	// emitInterval limits how often activity alone refreshes the UI.
	emitInterval = 100 * time.Millisecond
	maxLogs      = 200
	// maxErrorLogs is how many errors are kept when newer events push them out.
	maxErrorLogs = 100
)

type listenerHandle struct {
	listener net.Listener
	stop     chan struct{}
	done     chan struct{}
}

type connectionHandle struct {
	incoming net.Conn
	outgoing net.Conn
	cancel   context.CancelFunc
	done     chan struct{}
}

type App struct {
	ctx        context.Context
	configPath string

	mu                     sync.Mutex
	startMu                sync.Mutex
	saveMu                 sync.Mutex
	logSaveMu              sync.Mutex
	stopRetrying           func()
	logSaveTimer           *time.Timer
	logSaveGeneration      uint64
	emitMu                 sync.Mutex
	emitTimerMu            sync.Mutex
	emitTimer              *time.Timer
	configWriteBlocked     bool
	configWriteBlockReason error
	listen                 func(network, address string) (net.Listener, error)
	dial                   func(ctx context.Context, network, address string) (net.Conn, error)
	dialTimeout            time.Duration
	openPath               func(path string) error
	platform               string
	executablePath         func() (string, error)
	userHomeDir            func() (string, error)
	rules                  map[string]Rule
	listeners              map[string]*listenerHandle
	connections            map[string]map[*connectionHandle]struct{}
	logs                   []Log
}

func NewApp() *App {
	return &App{
		rules:          map[string]Rule{},
		listeners:      map[string]*listenerHandle{},
		connections:    map[string]map[*connectionHandle]struct{}{},
		logs:           []Log{},
		listen:         net.Listen,
		dial:           (&net.Dialer{}).DialContext,
		dialTimeout:    dialTimeout,
		openPath:       openInFinder,
		platform:       goruntime.GOOS,
		executablePath: os.Executable,
		userHomeDir:    os.UserHomeDir,
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.configPath = defaultConfigPath()
	if err := a.load(); err != nil {
		a.handleConfigLoadError(err)
	}
	a.startEnabledRules()
	a.stopRetrying = a.startRetrying(retryInterval)
}

func (a *App) domReady(ctx context.Context) {
	a.initTray()
}

func (a *App) shutdown(ctx context.Context) {
	a.destroyTray()
	if a.stopRetrying != nil {
		a.stopRetrying()
	}
	a.mu.Lock()
	ids := make([]string, 0, len(a.listeners))
	for id := range a.listeners {
		ids = append(ids, id)
	}
	a.mu.Unlock()
	for _, id := range ids {
		_ = a.stopRule(id)
	}
	a.cancelPendingEmit()
	a.flushPendingLogSave()
}

func (a *App) GetState() AppState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return AppState{
		Rules:       a.sortedRulesLocked(),
		Logs:        append([]Log(nil), a.logs...),
		Connections: a.connectionCountsLocked(),
	}
}

func (a *App) connectionCountsLocked() map[string]int {
	counts := make(map[string]int, len(a.connections))
	for id, connections := range a.connections {
		for connection := range connections {
			// The target is still being dialed until outgoing is set.
			if connection.outgoing != nil {
				counts[id]++
			}
		}
	}
	return counts
}

func (a *App) SaveRule(rule Rule) (AppState, error) {
	now := time.Now().Format(time.RFC3339)
	rule.Name = strings.TrimSpace(rule.Name)
	rule.Group = strings.TrimSpace(rule.Group)
	rule.ListenHost = normalizeHost(rule.ListenHost, "127.0.0.1")
	rule.TargetHost = normalizeHost(rule.TargetHost, "")
	rule.Notes = strings.TrimSpace(rule.Notes)

	if rule.ID == "" {
		rule.ID = newID()
		rule.CreatedAt = now
	}
	if rule.CreatedAt == "" {
		rule.CreatedAt = now
	}
	rule.UpdatedAt = now
	rule.Status = "stopped"
	rule.Error = ""

	if err := validateRule(rule); err != nil {
		return a.GetState(), err
	}

	a.mu.Lock()
	_, isRunning := a.listeners[rule.ID]
	previous, existed := a.rules[rule.ID]
	forwardingChanged := !existed || !sameForwardingEndpoints(previous, rule)
	if isRunning && rule.Enabled && !forwardingChanged {
		rule.Status = previous.Status
		rule.Error = previous.Error
	}
	a.rules[rule.ID] = rule
	a.mu.Unlock()

	if isRunning && (!rule.Enabled || forwardingChanged) {
		_ = a.stopRule(rule.ID)
	}
	var startErr error
	if rule.Enabled && (!isRunning || forwardingChanged) {
		if err := a.startRule(rule.ID); err != nil {
			startErr = err
			a.setRuleError(rule.ID, err)
		}
	}
	if err := a.save(); err != nil {
		if startErr != nil {
			return a.GetState(), fmt.Errorf("failed to start listener: %v; failed to save config: %w", startErr, err)
		}
		return a.GetState(), err
	}
	a.emitState()
	state := a.GetState()
	if startErr != nil {
		state.OperationError = startErr.Error()
	}
	return state, nil
}

func (a *App) DeleteRule(id string) (AppState, error) {
	if strings.TrimSpace(id) == "" {
		return a.GetState(), errors.New("rule id is required")
	}
	// Remove the rule before stopping it so that a concurrent start cannot
	// register a new listener for it.
	a.mu.Lock()
	_, exists := a.rules[id]
	delete(a.rules, id)
	a.mu.Unlock()
	if !exists {
		return a.GetState(), errors.New("rule not found")
	}
	_ = a.stopRule(id)
	if err := a.save(); err != nil {
		return a.GetState(), err
	}
	a.appendLog(id, "info", "Rule deleted")
	a.emitState()
	return a.GetState(), nil
}

func (a *App) SetRuleEnabled(id string, enabled bool) (AppState, error) {
	a.mu.Lock()
	rule, ok := a.rules[id]
	if !ok {
		a.mu.Unlock()
		return a.GetState(), errors.New("rule not found")
	}
	rule.Enabled = enabled
	rule.UpdatedAt = time.Now().Format(time.RFC3339)
	a.rules[id] = rule
	a.mu.Unlock()

	var operationErr error
	if enabled {
		operationErr = a.startRule(id)
	} else {
		operationErr = a.stopRule(id)
	}
	if operationErr != nil {
		a.setRuleError(id, operationErr)
	}
	if err := a.save(); err != nil {
		return a.GetState(), err
	}
	a.emitState()
	state := a.GetState()
	if operationErr != nil {
		state.OperationError = operationErr.Error()
	}
	return state, nil
}

// SetRulesEnabled starts or stops several rules at once. IDs that no longer
// exist are ignored.
func (a *App) SetRulesEnabled(ids []string, enabled bool) (AppState, error) {
	failures, err := a.setRulesEnabled(ids, enabled)
	a.emitState()
	state := a.GetState()
	state.OperationError = strings.Join(failures, "; ")
	return state, err
}

func (a *App) setAllRulesEnabled(enabled bool) error {
	a.mu.Lock()
	rules := a.sortedRulesLocked()
	a.mu.Unlock()
	ids := make([]string, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}

	failures, err := a.setRulesEnabled(ids, enabled)
	if err != nil {
		failures = append(failures, "save: "+err.Error())
	}
	if len(failures) > 0 {
		a.emitState()
		return errors.New(strings.Join(failures, "; "))
	}
	a.appendLog("", "info", map[bool]string{true: "Started all rules", false: "Stopped all rules"}[enabled])
	a.emitState()
	return nil
}

// setRulesEnabled returns the rules that could not be started or stopped, and
// an error if the result could not be saved.
func (a *App) setRulesEnabled(ids []string, enabled bool) (failures []string, err error) {
	now := time.Now().Format(time.RFC3339)
	a.mu.Lock()
	rules := make([]Rule, 0, len(ids))
	for _, id := range ids {
		rule, ok := a.rules[id]
		if !ok {
			continue
		}
		rule.Enabled = enabled
		rule.UpdatedAt = now
		a.rules[id] = rule
		rules = append(rules, rule)
	}
	a.mu.Unlock()

	for _, rule := range rules {
		var operationErr error
		if enabled {
			operationErr = a.startRule(rule.ID)
		} else {
			operationErr = a.stopRule(rule.ID)
		}
		if operationErr != nil {
			a.setRuleError(rule.ID, operationErr)
			failures = append(failures, rule.Name+": "+operationErr.Error())
		}
	}
	return failures, a.save()
}

func (a *App) ExportConfig() (string, error) {
	a.mu.Lock()
	rules := a.sortedRulesLocked()
	a.mu.Unlock()
	data, err := json.MarshalIndent(struct {
		Rules []Rule `json:"rules"`
	}{Rules: rules}, "", "  ")
	if err != nil {
		return "", err
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		DefaultFilename: "tcpforwarder-rules.json",
		Title:           "Export tcpforwarder rules",
		Filters: []runtime.FileFilter{{
			DisplayName: "JSON",
			Pattern:     "*.json",
		}},
	})
	if err != nil || path == "" {
		return path, err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", err
	}
	a.appendLog("", "info", "Exported rules to "+path)
	return path, nil
}

func (a *App) ImportConfig() (AppState, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Import tcpforwarder rules",
		Filters: []runtime.FileFilter{{
			DisplayName: "JSON",
			Pattern:     "*.json",
		}},
	})
	if err != nil {
		return a.GetState(), err
	}
	if path == "" {
		return a.GetState(), errors.New("import cancelled")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return a.GetState(), err
	}
	var payload struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return a.GetState(), err
	}
	if len(payload.Rules) == 0 {
		return a.GetState(), errors.New("no rules found in selected file")
	}

	if err := prepareImportedRules(payload.Rules); err != nil {
		return a.GetState(), err
	}

	a.mu.Lock()
	existing := len(a.rules)
	a.mu.Unlock()
	if existing > 0 {
		confirmed, err := a.Confirm(
			"Replace all rules?",
			fmt.Sprintf("Importing replaces all current rules (%d) with the rules in the selected file (%d). Active connections will be closed.", existing, len(payload.Rules)),
			"Replace",
		)
		if err != nil {
			return a.GetState(), err
		}
		if !confirmed {
			return a.GetState(), errors.New("import cancelled")
		}
	}

	if err := a.replaceRules(payload.Rules); err != nil {
		return a.GetState(), err
	}
	a.appendLog("", "info", "Imported rules from "+path)
	a.emitState()
	return a.GetState(), nil
}

// replaceRules stops every listener and swaps in rules that have already been
// validated by prepareImportedRules.
func (a *App) replaceRules(rules []Rule) error {
	// Swap the rules in the same step that collects the old listeners so that a
	// concurrent start cannot leave a listener behind for a replaced rule.
	a.mu.Lock()
	ids := make([]string, 0, len(a.listeners))
	for id := range a.listeners {
		ids = append(ids, id)
	}
	a.rules = map[string]Rule{}
	for _, rule := range rules {
		rule.Status = "stopped"
		rule.Error = ""
		a.rules[rule.ID] = rule
	}
	a.mu.Unlock()
	for _, id := range ids {
		_ = a.stopRule(id)
	}
	a.startEnabledRules()
	return a.save()
}

// Confirm shows a native confirmation dialog. The macOS WebView does not
// implement window.confirm(), which always returns false there.
func (a *App) Confirm(title, message, action string) (bool, error) {
	selected, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		Buttons:       []string{action, "Cancel"},
		DefaultButton: action,
		CancelButton:  "Cancel",
	})
	if err != nil {
		return false, err
	}
	// Windows ignores custom buttons and always answers Yes or No.
	return selected == action || selected == "Yes", nil
}

func (a *App) RevealConfig() error {
	dir := filepath.Dir(a.configPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return a.openPath(dir)
}

// openInFinder is used instead of runtime.BrowserOpenURL, which silently
// rejects file:// URLs.
func openInFinder(path string) error {
	if goruntime.GOOS != "darwin" {
		return errors.New("opening the config folder is available only on macOS: " + path)
	}
	if output, err := exec.Command("/usr/bin/open", path).CombinedOutput(); err != nil {
		return fmt.Errorf("failed to open %s: %w: %s", path, err, bytes.TrimSpace(output))
	}
	return nil
}

func (a *App) GetAutoLaunchState() AutoLaunchState {
	path, err := a.launchAgentPath()
	if err != nil {
		return AutoLaunchState{Message: err.Error()}
	}
	executable, executableErr := a.packagedExecutablePath()
	available := executableErr == nil
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		message := "Starts tcpforwarder in the background the next time you log in."
		if executableErr != nil {
			message = executableErr.Error()
		}
		return AutoLaunchState{Available: available, Message: message}
	}
	if err != nil {
		return AutoLaunchState{Available: available, Message: "Failed to read login item: " + err.Error()}
	}
	if !isManagedLaunchAgent(data) {
		return AutoLaunchState{Available: false, Message: "The login item file is not managed by tcpforwarder."}
	}
	enabled := available && bytes.Equal(data, launchAgentContents(executable))
	message := "Starts tcpforwarder in the background the next time you log in."
	if !enabled {
		message = "The login item points to a different app location. Turn it on again to update it."
	}
	return AutoLaunchState{Enabled: enabled, Available: available, Message: message}
}

func (a *App) SetAutoLaunchEnabled(enabled bool) (AutoLaunchState, error) {
	path, err := a.launchAgentPath()
	if err != nil {
		return a.GetAutoLaunchState(), err
	}
	if !enabled {
		data, readErr := os.ReadFile(path)
		if errors.Is(readErr, os.ErrNotExist) {
			return a.GetAutoLaunchState(), nil
		}
		if readErr != nil {
			return a.GetAutoLaunchState(), readErr
		}
		if !isManagedLaunchAgent(data) {
			return a.GetAutoLaunchState(), errors.New("refusing to remove a login item not managed by tcpforwarder")
		}
		if err := os.Remove(path); err != nil {
			return a.GetAutoLaunchState(), err
		}
		a.appendLog("", "info", "Disabled launch at login")
		return a.GetAutoLaunchState(), nil
	}

	executable, err := a.packagedExecutablePath()
	if err != nil {
		return a.GetAutoLaunchState(), err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return a.GetAutoLaunchState(), err
	}
	if err := writeFileAtomically(path, launchAgentContents(executable), 0644); err != nil {
		return a.GetAutoLaunchState(), err
	}
	a.appendLog("", "info", "Enabled launch at login")
	return a.GetAutoLaunchState(), nil
}

func (a *App) launchAgentPath() (string, error) {
	if a.platform != "darwin" {
		return "", errors.New("launch at login is available only on macOS")
	}
	home, err := a.userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist"), nil
}

func (a *App) packagedExecutablePath() (string, error) {
	if a.platform != "darwin" {
		return "", errors.New("launch at login is available only on macOS")
	}
	executable, err := a.executablePath()
	if err != nil {
		return "", err
	}
	if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
		executable = resolved
	}
	executable = filepath.Clean(executable)
	marker := ".app" + string(filepath.Separator) + "Contents" + string(filepath.Separator) + "MacOS" + string(filepath.Separator)
	markerIndex := strings.LastIndex(executable, marker)
	if markerIndex < 1 || strings.Contains(executable[markerIndex+len(marker):], string(filepath.Separator)) {
		return "", errors.New("launch at login can be enabled from the packaged tcpforwarder.app")
	}
	return executable, nil
}

func launchAgentContents(executable string) []byte {
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, []byte(executable))
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + launchAgentLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + escaped.String() + `</string>
    <string>--autostart</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>ProcessType</key>
  <string>Interactive</string>
  <key>LimitLoadToSessionType</key>
  <string>Aqua</string>
</dict>
</plist>
`)
}

func isManagedLaunchAgent(data []byte) bool {
	return bytes.Contains(data, []byte("<string>"+launchAgentLabel+"</string>"))
}

func (a *App) startEnabledRules() {
	a.mu.Lock()
	ids := make([]string, 0, len(a.rules))
	for id, rule := range a.rules {
		if rule.Enabled {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		if err := a.startRule(id); err != nil {
			a.setRuleError(id, err)
		}
	}
}

// startRetrying periodically retries failed rules until the returned function is
// called. This recovers rules whose port was in use or whose listen address was
// not available yet, for example right after login.
func (a *App) startRetrying(interval time.Duration) (stop func()) {
	quit := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				a.retryFailedRules()
			}
		}
	}()
	return func() {
		close(quit)
		<-done
	}
}

func (a *App) retryFailedRules() {
	a.mu.Lock()
	rules := a.sortedRulesLocked()
	a.mu.Unlock()
	for _, rule := range rules {
		if !rule.Enabled || rule.Status != "error" {
			continue
		}
		err := a.startRule(rule.ID)
		if err == nil {
			continue
		}
		// Report only a new reason, and leave the rule alone if it was disabled
		// or edited in the meantime.
		a.mu.Lock()
		latest, ok := a.rules[rule.ID]
		changed := ok && latest.Enabled && latest.Status == "error" && latest.Error != err.Error()
		if changed {
			latest.Error = err.Error()
			a.rules[rule.ID] = latest
		}
		a.mu.Unlock()
		if changed {
			a.appendLog(rule.ID, "error", err.Error())
		}
	}
}

func (a *App) startRule(id string) error {
	a.startMu.Lock()
	defer a.startMu.Unlock()

	for {
		a.mu.Lock()
		if _, ok := a.listeners[id]; ok {
			a.mu.Unlock()
			return nil
		}
		rule, ok := a.rules[id]
		a.mu.Unlock()
		if !ok {
			return errors.New("rule not found")
		}
		if !rule.Enabled {
			return nil
		}
		if err := validateRule(rule); err != nil {
			return err
		}

		addr := net.JoinHostPort(rule.ListenHost, strconv.Itoa(rule.ListenPort))
		ln, err := a.listen("tcp", addr)
		if err != nil {
			return err
		}
		handle := &listenerHandle{listener: ln, stop: make(chan struct{}), done: make(chan struct{})}

		a.mu.Lock()
		latest, exists := a.rules[id]
		if !exists || !latest.Enabled {
			a.mu.Unlock()
			_ = ln.Close()
			if !exists {
				return errors.New("rule not found")
			}
			return nil
		}
		if !sameForwardingEndpoints(rule, latest) {
			a.mu.Unlock()
			_ = ln.Close()
			continue
		}
		if _, exists := a.listeners[id]; exists {
			a.mu.Unlock()
			_ = ln.Close()
			return nil
		}
		latest.Status = "running"
		latest.Error = ""
		a.rules[id] = latest
		a.listeners[id] = handle
		a.mu.Unlock()
		a.appendLog(id, "info", "Listening on "+addr+" -> "+net.JoinHostPort(latest.TargetHost, strconv.Itoa(latest.TargetPort)))

		go a.acceptLoop(id, handle)
		return nil
	}
}

func (a *App) stopRule(id string) error {
	a.mu.Lock()
	handle, ok := a.listeners[id]
	if ok {
		delete(a.listeners, id)
	}
	connections := make([]*connectionHandle, 0, len(a.connections[id]))
	for connection := range a.connections[id] {
		connections = append(connections, connection)
	}
	delete(a.connections, id)
	rule, hasRule := a.rules[id]
	if hasRule {
		rule.Status = "stopped"
		rule.Error = ""
		a.rules[id] = rule
	}
	a.mu.Unlock()
	for _, connection := range connections {
		connection.cancel()
		_ = connection.incoming.Close()
		if connection.outgoing != nil {
			_ = connection.outgoing.Close()
		}
	}
	if ok {
		close(handle.stop)
		_ = handle.listener.Close()
		<-handle.done
	}
	for _, connection := range connections {
		<-connection.done
	}
	if ok {
		a.appendLog(id, "info", "Stopped listener")
	}
	return nil
}

func (a *App) acceptLoop(ruleID string, handle *listenerHandle) {
	defer close(handle.done)
	var backoff time.Duration
	for {
		conn, err := handle.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// Errors such as running out of file descriptors are temporary. Keep
			// the listener alive instead of leaving a rule that only looks running.
			if backoff == 0 {
				a.appendLog(ruleID, "error", "Accept failed, retrying: "+err.Error())
				backoff = minAcceptBackoff
			} else {
				backoff = min(backoff*2, maxAcceptBackoff)
			}
			select {
			case <-handle.stop:
				return
			case <-time.After(backoff):
			}
			continue
		}
		backoff = 0
		go a.forward(ruleID, handle, conn)
	}
}

func (a *App) forward(ruleID string, listener *listenerHandle, incoming net.Conn) {
	defer incoming.Close()
	dialCtx, cancel := context.WithTimeout(context.Background(), a.dialTimeout)
	connection := &connectionHandle{incoming: incoming, cancel: cancel, done: make(chan struct{})}

	a.mu.Lock()
	rule, ok := a.rules[ruleID]
	dial := a.dial
	if ok && a.listeners[ruleID] == listener {
		if a.connections[ruleID] == nil {
			a.connections[ruleID] = map[*connectionHandle]struct{}{}
		}
		a.connections[ruleID][connection] = struct{}{}
	} else {
		ok = false
	}
	a.mu.Unlock()
	if !ok {
		cancel()
		return
	}
	defer func() {
		cancel()
		a.mu.Lock()
		delete(a.connections[ruleID], connection)
		if len(a.connections[ruleID]) == 0 {
			delete(a.connections, ruleID)
		}
		a.mu.Unlock()
		a.scheduleEmit()
		close(connection.done)
	}()

	targetAddr := net.JoinHostPort(rule.TargetHost, strconv.Itoa(rule.TargetPort))
	outgoing, err := dial(dialCtx, "tcp", targetAddr)
	if err != nil {
		// Stopping the rule cancels the dial; a timeout is a real failure.
		if !errors.Is(dialCtx.Err(), context.Canceled) {
			a.appendLog(ruleID, "error", "Dial failed: "+err.Error())
		}
		return
	}
	defer outgoing.Close()

	a.mu.Lock()
	if a.listeners[ruleID] != listener {
		a.mu.Unlock()
		return
	}
	connection.outgoing = outgoing
	a.mu.Unlock()

	a.appendLog(ruleID, "info", "Connected "+incoming.RemoteAddr().String()+" -> "+targetAddr)
	errc := make(chan error, 2)
	go proxyCopy(errc, outgoing, incoming)
	go proxyCopy(errc, incoming, outgoing)
	<-errc
	<-errc
}

func proxyCopy(errc chan<- error, dst net.Conn, src net.Conn) {
	_, err := io.Copy(dst, src)
	if err != nil {
		_ = dst.Close()
		_ = src.Close()
	} else if tcp, ok := dst.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	} else {
		_ = dst.Close()
	}
	errc <- err
}

func (a *App) load() error {
	data, err := os.ReadFile(a.configPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var payload struct {
		Rules []Rule `json:"rules"`
		Logs  []Log  `json:"logs"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}
	if err := prepareImportedRules(payload.Rules); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, rule := range payload.Rules {
		rule.Status = "stopped"
		rule.Error = ""
		a.rules[rule.ID] = rule
	}
	if len(payload.Logs) > 0 {
		a.logs = trimLogs(payload.Logs)
	}
	return nil
}

func (a *App) handleConfigLoadError(loadErr error) {
	backupPath := a.configPath + ".corrupt-" + time.Now().Format("20060102T150405.000000000")
	if err := os.Rename(a.configPath, backupPath); err != nil {
		a.mu.Lock()
		a.configWriteBlocked = true
		a.configWriteBlockReason = fmt.Errorf("failed to preserve unreadable config: %w", err)
		a.mu.Unlock()
		a.appendLogWithoutSave("", "error", "Failed to load config: "+loadErr.Error()+"; writes disabled because the original file could not be preserved: "+err.Error())
		return
	}
	a.appendLogWithoutSave("", "error", "Failed to load config: "+loadErr.Error()+"; original preserved at "+backupPath)
}

func (a *App) save() error {
	a.cancelPendingLogSave()
	a.saveMu.Lock()
	defer a.saveMu.Unlock()

	a.mu.Lock()
	if a.configWriteBlocked {
		err := a.configWriteBlockReason
		a.mu.Unlock()
		return err
	}
	payload := struct {
		Rules []Rule `json:"rules"`
		Logs  []Log  `json:"logs"`
	}{
		Rules: a.sortedRulesLocked(),
		Logs:  append([]Log(nil), a.logs...),
	}
	a.mu.Unlock()

	dir := filepath.Dir(a.configPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomically(a.configPath, data, 0600)
}

func writeFileAtomically(path string, data []byte, mode os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".tcpforwarder-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(mode); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

func (a *App) setRuleError(id string, err error) {
	a.mu.Lock()
	rule, ok := a.rules[id]
	if ok {
		rule.Status = "error"
		rule.Error = err.Error()
		a.rules[id] = rule
	}
	a.mu.Unlock()
	a.appendLog(id, "error", err.Error())
}

func (a *App) appendLog(ruleID, level, message string) {
	a.addLog(ruleID, level, message)
	a.scheduleEmit()
	a.scheduleLogSave()
}

func (a *App) appendLogWithoutSave(ruleID, level, message string) {
	a.addLog(ruleID, level, message)
	a.emitState()
}

func (a *App) addLog(ruleID, level, message string) {
	a.mu.Lock()
	a.logs = trimLogs(append(a.logs, Log{
		Time:    time.Now().Format(time.RFC3339),
		RuleID:  ruleID,
		Level:   level,
		Message: message,
	}))
	a.mu.Unlock()
}

// trimLogs drops the oldest entries beyond maxLogs, keeping the latest
// maxErrorLogs errors so that routine connection events do not push them out.
func trimLogs(logs []Log) []Log {
	excess := len(logs) - maxLogs
	if excess <= 0 {
		return logs
	}
	errorCount := 0
	for _, entry := range logs {
		if entry.Level == "error" {
			errorCount++
		}
	}
	kept := make([]Log, 0, maxLogs)
	for _, entry := range logs {
		isError := entry.Level == "error"
		if excess > 0 && (!isError || errorCount > maxErrorLogs) {
			excess--
			if isError {
				errorCount--
			}
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

func (a *App) scheduleLogSave() {
	a.logSaveMu.Lock()
	a.logSaveGeneration++
	generation := a.logSaveGeneration
	if a.logSaveTimer != nil {
		a.logSaveTimer.Stop()
	}
	a.logSaveTimer = time.AfterFunc(time.Second, func() {
		a.logSaveMu.Lock()
		if generation != a.logSaveGeneration {
			a.logSaveMu.Unlock()
			return
		}
		a.logSaveTimer = nil
		a.logSaveMu.Unlock()
		a.persistPendingLogs()
	})
	a.logSaveMu.Unlock()
}

func (a *App) cancelPendingLogSave() bool {
	a.logSaveMu.Lock()
	defer a.logSaveMu.Unlock()
	a.logSaveGeneration++
	if a.logSaveTimer == nil {
		return false
	}
	a.logSaveTimer.Stop()
	a.logSaveTimer = nil
	return true
}

func (a *App) flushPendingLogSave() {
	if a.cancelPendingLogSave() {
		a.persistPendingLogs()
	}
}

func (a *App) persistPendingLogs() {
	if err := a.save(); err != nil {
		a.addLog("", "error", "Failed to save activity log: "+err.Error())
		a.emitState()
	}
}

// scheduleEmit coalesces UI updates so that a burst of connections does not
// send the whole state to the WebView once per log entry.
func (a *App) scheduleEmit() {
	a.emitTimerMu.Lock()
	defer a.emitTimerMu.Unlock()
	if a.emitTimer != nil {
		return
	}
	a.emitTimer = time.AfterFunc(emitInterval, func() {
		a.emitTimerMu.Lock()
		a.emitTimer = nil
		a.emitTimerMu.Unlock()
		a.emitState()
	})
}

func (a *App) cancelPendingEmit() {
	a.emitTimerMu.Lock()
	defer a.emitTimerMu.Unlock()
	if a.emitTimer != nil {
		a.emitTimer.Stop()
		a.emitTimer = nil
	}
}

func (a *App) emitState() {
	// Keep snapshots in order so an older state never overwrites a newer one.
	a.emitMu.Lock()
	defer a.emitMu.Unlock()
	a.updateTray()
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, "state:update", a.GetState())
}

func (a *App) sortedRulesLocked() []Rule {
	rules := make([]Rule, 0, len(a.rules))
	for _, rule := range a.rules {
		rules = append(rules, rule)
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Group != rules[j].Group {
			return rules[i].Group < rules[j].Group
		}
		if rules[i].Name != rules[j].Name {
			return rules[i].Name < rules[j].Name
		}
		return rules[i].ID < rules[j].ID
	})
	return rules
}

func validateRule(rule Rule) error {
	if strings.TrimSpace(rule.Name) == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(rule.TargetHost) == "" {
		return errors.New("target host is required")
	}
	if rule.ListenPort < 1 || rule.ListenPort > 65535 {
		return errors.New("listen port must be between 1 and 65535")
	}
	if rule.TargetPort < 1 || rule.TargetPort > 65535 {
		return errors.New("target port must be between 1 and 65535")
	}
	return nil
}

func sameForwardingEndpoints(left, right Rule) bool {
	return left.ListenHost == right.ListenHost &&
		left.ListenPort == right.ListenPort &&
		left.TargetHost == right.TargetHost &&
		left.TargetPort == right.TargetPort
}

func prepareImportedRules(rules []Rule) error {
	seen := make(map[string]struct{}, len(rules))
	for i := range rules {
		rule := &rules[i]
		rule.Name = strings.TrimSpace(rule.Name)
		rule.Group = strings.TrimSpace(rule.Group)
		rule.ListenHost = normalizeHost(rule.ListenHost, "127.0.0.1")
		rule.TargetHost = normalizeHost(rule.TargetHost, "")
		rule.Notes = strings.TrimSpace(rule.Notes)
		if rule.ID == "" {
			rule.ID = newID()
		}
		if _, exists := seen[rule.ID]; exists {
			return fmt.Errorf("duplicate rule id: %s", rule.ID)
		}
		seen[rule.ID] = struct{}{}
		if err := validateRule(*rule); err != nil {
			return fmt.Errorf("%s: %w", rule.Name, err)
		}
	}
	return nil
}

func normalizeHost(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func defaultConfigPath() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "tcpforwarder", "config.json")
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}
