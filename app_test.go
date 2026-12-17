package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrepareImportedRulesAssignsUniqueIDs(t *testing.T) {
	rules := []Rule{
		{Name: "first", ListenPort: 8001, TargetHost: "localhost", TargetPort: 80},
		{Name: "second", ListenPort: 8002, TargetHost: "localhost", TargetPort: 80},
	}

	if err := prepareImportedRules(rules); err != nil {
		t.Fatalf("prepareImportedRules() error = %v", err)
	}
	if rules[0].ID == "" || rules[1].ID == "" {
		t.Fatal("prepareImportedRules() left an empty ID")
	}
	if rules[0].ID == rules[1].ID {
		t.Fatalf("prepareImportedRules() generated duplicate ID %q", rules[0].ID)
	}
	if rules[0].ListenHost != "127.0.0.1" {
		t.Fatalf("ListenHost = %q, want default host", rules[0].ListenHost)
	}
}

func TestPrepareImportedRulesRejectsDuplicateIDs(t *testing.T) {
	rules := []Rule{
		{ID: "duplicate", Name: "first", ListenPort: 8001, TargetHost: "localhost", TargetPort: 80},
		{ID: "duplicate", Name: "second", ListenPort: 8002, TargetHost: "localhost", TargetPort: 80},
	}

	if err := prepareImportedRules(rules); err == nil {
		t.Fatal("prepareImportedRules() accepted duplicate IDs")
	}
}

func TestAutoLaunchRegistrationLifecycle(t *testing.T) {
	home := t.TempDir()
	executable := filepath.Join(home, "TCP & Forwarder.app", "Contents", "MacOS", "tcpforwarder")
	app := NewApp()
	app.configPath = filepath.Join(home, "config.json")
	app.platform = "darwin"
	app.userHomeDir = func() (string, error) { return home, nil }
	app.executablePath = func() (string, error) { return executable, nil }

	initial := app.GetAutoLaunchState()
	if initial.Enabled || !initial.Available {
		t.Fatalf("initial auto-launch state = %+v", initial)
	}
	enabled, err := app.SetAutoLaunchEnabled(true)
	if err != nil {
		t.Fatal(err)
	}
	if !enabled.Enabled || !enabled.Available {
		t.Fatalf("enabled auto-launch state = %+v", enabled)
	}
	path := filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("TCP &amp; Forwarder.app")) || !bytes.Contains(data, []byte("<string>--autostart</string>")) {
		t.Fatalf("unexpected launch agent contents:\n%s", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0644 {
		t.Fatalf("launch agent permissions = %o, want 644", info.Mode().Perm())
	}

	disabled, err := app.SetAutoLaunchEnabled(false)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Enabled {
		t.Fatalf("disabled auto-launch state = %+v", disabled)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("launch agent still exists after disable: %v", err)
	}
	app.flushPendingLogSave()
}

func TestAutoLaunchRejectsDevelopmentExecutable(t *testing.T) {
	app := NewApp()
	home := t.TempDir()
	app.platform = "darwin"
	app.userHomeDir = func() (string, error) { return home, nil }
	app.executablePath = func() (string, error) { return "/tmp/tcpforwarder", nil }

	state := app.GetAutoLaunchState()
	if state.Available {
		t.Fatalf("development executable reported as available: %+v", state)
	}
	if _, err := app.SetAutoLaunchEnabled(true); err == nil {
		t.Fatal("SetAutoLaunchEnabled(true) accepted a development executable")
	}
}

func TestConfigLoadErrorPreservesOriginalFile(t *testing.T) {
	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	original := []byte(`{"rules":[broken]}`)
	if err := os.WriteFile(app.configPath, original, 0600); err != nil {
		t.Fatal(err)
	}

	loadErr := app.load()
	if loadErr == nil {
		t.Fatal("load() accepted invalid JSON")
	}
	app.handleConfigLoadError(loadErr)

	if _, err := os.Stat(app.configPath); !os.IsNotExist(err) {
		t.Fatalf("original config path still exists after preservation: %v", err)
	}
	backups, err := filepath.Glob(app.configPath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("backup files = %d, want 1", len(backups))
	}
	preserved, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(preserved, original) {
		t.Fatalf("preserved config = %q, want %q", preserved, original)
	}
	if err := app.save(); err != nil {
		t.Fatalf("save() after preserving corrupt config: %v", err)
	}
	if preservedAgain, err := os.ReadFile(backups[0]); err != nil || !bytes.Equal(preservedAgain, original) {
		t.Fatalf("backup changed after save: data=%q err=%v", preservedAgain, err)
	}
}

func TestLoadAssignsIDsBeforeAnyLogSave(t *testing.T) {
	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	data := []byte(`{"rules":[
		{"name":"a","listenPort":8101,"targetHost":"localhost","targetPort":80},
		{"name":"b","listenPort":8102,"targetHost":"localhost","targetPort":80},
		{"name":"c","listenPort":8103,"targetHost":"localhost","targetPort":80}
	]}`)
	if err := os.WriteFile(app.configPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := app.load(); err != nil {
		t.Fatal(err)
	}
	if len(app.rules) != 3 {
		t.Fatalf("loaded rules = %d, want 3", len(app.rules))
	}
	for id := range app.rules {
		if id == "" {
			t.Fatal("load() retained an empty rule ID")
		}
	}

	app.appendLog("", "info", "trigger persistence")
	app.flushPendingLogSave()
	persisted, err := os.ReadFile(app.configPath)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal(persisted, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Rules) != 3 {
		t.Fatalf("persisted rules = %d, want 3", len(payload.Rules))
	}
}

func TestSaveRuleReportsListenerStartFailure(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()

	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	state, err := app.SaveRule(Rule{
		Name:       "conflict",
		ListenHost: "127.0.0.1",
		ListenPort: occupied.Addr().(*net.TCPAddr).Port,
		TargetHost: "127.0.0.1",
		TargetPort: 80,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("SaveRule() should persist the rule while reporting the start failure: %v", err)
	}
	if state.OperationError == "" {
		t.Fatal("SaveRule() did not report the listener start failure")
	}
	if len(state.Rules) != 1 || state.Rules[0].Status != "error" {
		t.Fatalf("saved rule state = %+v, want one rule in error state", state.Rules)
	}
}

func TestStartRuleCannotResurrectDeletedRule(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	app.rules["test"] = Rule{ID: "test", Name: "test", ListenHost: "127.0.0.1", ListenPort: port, TargetHost: "localhost", TargetPort: 80, Enabled: true}
	listenerReady := make(chan struct{})
	releaseListener := make(chan struct{})
	app.listen = func(network, address string) (net.Listener, error) {
		listener, err := net.Listen(network, address)
		close(listenerReady)
		<-releaseListener
		return listener, err
	}
	startResult := make(chan error, 1)
	go func() { startResult <- app.startRule("test") }()
	<-listenerReady
	if _, err := app.DeleteRule("test"); err != nil {
		t.Fatal(err)
	}
	close(releaseListener)
	if err := <-startResult; err == nil {
		t.Fatal("startRule() succeeded after the rule was deleted")
	}
	app.mu.Lock()
	_, ruleExists := app.rules["test"]
	_, listenerExists := app.listeners["test"]
	app.mu.Unlock()
	if ruleExists || listenerExists {
		t.Fatalf("deleted rule was resurrected: rule=%v listener=%v", ruleExists, listenerExists)
	}
	available, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("deleted rule leaked its listener: %v", err)
	}
	_ = available.Close()
	app.flushPendingLogSave()
}

func TestMetadataOnlySaveKeepsEstablishedConnection(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := target.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	app, listenAddr := startTestRule(t, target.Addr().(*net.TCPAddr).Port)
	client, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := <-accepted
	defer server.Close()

	rule := app.GetState().Rules[0]
	rule.Notes = "metadata changed"
	state, err := app.SaveRule(rule)
	if err != nil {
		t.Fatal(err)
	}
	if state.Rules[0].Status != "running" {
		t.Fatalf("rule status = %q, want running", state.Rules[0].Status)
	}
	if _, err := server.Write([]byte("x")); err != nil {
		t.Fatalf("connection was closed by metadata-only save: %v", err)
	}
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1)
	if _, err := io.ReadFull(client, buffer); err != nil || string(buffer) != "x" {
		t.Fatalf("connection did not survive metadata-only save: data=%q err=%v", buffer, err)
	}
}

func TestStopRuleCancelsPendingDial(t *testing.T) {
	app, listenAddr := startTestRule(t, 65000)
	dialStarted := make(chan struct{})
	app.mu.Lock()
	app.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		close(dialStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	app.mu.Unlock()
	client, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	<-dialStarted

	started := time.Now()
	if err := app.stopRule("test"); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("stopRule() waited %s for a pending dial", elapsed)
	}
}

func TestDeleteMissingRuleReturnsError(t *testing.T) {
	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	if _, err := app.DeleteRule("does-not-exist"); err == nil {
		t.Fatal("DeleteRule() succeeded for a missing rule")
	}
}

func TestSetAllRulesEnabledStartsAndStopsEveryRule(t *testing.T) {
	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	probes := make([]net.Listener, 0, 2)
	for index, id := range []string{"first", "second"} {
		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		probes = append(probes, probe)
		port := probe.Addr().(*net.TCPAddr).Port
		app.rules[id] = Rule{
			ID:         id,
			Name:       id,
			ListenHost: "127.0.0.1",
			ListenPort: port,
			TargetHost: "127.0.0.1",
			TargetPort: 9000 + index,
		}
	}
	for _, probe := range probes {
		_ = probe.Close()
	}

	if err := app.setAllRulesEnabled(true); err != nil {
		t.Fatal(err)
	}
	state := app.GetState()
	if len(app.listeners) != 2 {
		t.Fatalf("running listeners = %d, want 2", len(app.listeners))
	}
	for _, rule := range state.Rules {
		if !rule.Enabled || rule.Status != "running" {
			t.Fatalf("rule was not started: %+v", rule)
		}
	}

	if err := app.setAllRulesEnabled(false); err != nil {
		t.Fatal(err)
	}
	state = app.GetState()
	if len(app.listeners) != 0 {
		t.Fatalf("running listeners = %d, want 0", len(app.listeners))
	}
	for _, rule := range state.Rules {
		if rule.Enabled || rule.Status != "stopped" {
			t.Fatalf("rule was not stopped: %+v", rule)
		}
	}
	app.flushPendingLogSave()
}

func TestSetRulesEnabledChangesOnlyGivenRules(t *testing.T) {
	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	app.listen = func(network, address string) (net.Listener, error) {
		if strings.HasSuffix(address, ":8003") {
			return nil, errors.New("address already in use")
		}
		return net.Listen(network, "127.0.0.1:0")
	}
	for index, id := range []string{"first", "second", "third"} {
		app.rules[id] = Rule{ID: id, Name: id, ListenHost: "127.0.0.1", ListenPort: 8001 + index, TargetHost: "127.0.0.1", TargetPort: 80, Status: "stopped"}
	}
	statuses := func(state AppState) string {
		var result []string
		for _, rule := range state.Rules {
			result = append(result, rule.ID+"="+rule.Status)
		}
		return strings.Join(result, " ")
	}

	state, err := app.SetRulesEnabled([]string{"first", "third", "missing"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := statuses(state), "first=running second=stopped third=error"; got != want {
		t.Fatalf("statuses = %q, want %q", got, want)
	}
	if want := "third: address already in use"; state.OperationError != want {
		t.Fatalf("OperationError = %q, want %q", state.OperationError, want)
	}

	state, err = app.SetRulesEnabled([]string{"first", "third"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := statuses(state), "first=stopped second=stopped third=stopped"; got != want {
		t.Fatalf("statuses = %q, want %q", got, want)
	}
	app.flushPendingLogSave()
}

func TestApplicationVersion(t *testing.T) {
	if got := applicationVersion(); got != "0.2.0" {
		t.Fatalf("applicationVersion() = %q, want %q", got, "0.2.0")
	}
}

func TestForwardAllowsResponseAfterClientCloseWrite(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := target.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		request, err := io.ReadAll(conn)
		if err == nil && string(request) != "request" {
			err = fmt.Errorf("request = %q, want %q", request, "request")
		}
		if err == nil {
			_, err = conn.Write([]byte("response"))
		}
		serverErr <- err
	}()

	app, listenAddr := startTestRule(t, target.Addr().(*net.TCPAddr).Port)
	defer app.stopRule("test")

	clientConn, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	client := clientConn.(*net.TCPConn)
	defer client.Close()
	if _, err := client.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	if err := client.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	response, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if string(response) != "response" {
		t.Fatalf("response = %q, want %q", response, "response")
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestStopRuleClosesEstablishedConnections(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := target.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	app, listenAddr := startTestRule(t, target.Addr().(*net.TCPAddr).Port)
	client, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := <-accepted
	defer server.Close()

	if err := app.stopRule("test"); err != nil {
		t.Fatal(err)
	}
	if err := server.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1)
	if _, err := server.Read(buffer); err == nil {
		t.Fatal("target connection remained open after stopping the rule")
	}
}

func TestConcurrentLogsLeaveValidLatestConfig(t *testing.T) {
	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	const count = 40
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			app.appendLog("", "info", "event")
		}()
	}
	wg.Wait()
	app.flushPendingLogSave()

	data, err := os.ReadFile(app.configPath)
	if err != nil {
		t.Fatal(err)
	}
	var state AppState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("saved config is invalid JSON: %v", err)
	}
	if len(state.Logs) != count {
		t.Fatalf("saved logs = %d, want %d", len(state.Logs), count)
	}
}

// flakyListener fails the first Accept calls with a temporary error.
type flakyListener struct {
	net.Listener
	failures atomic.Int32
}

func (l *flakyListener) Accept() (net.Conn, error) {
	if l.failures.Add(-1) >= 0 {
		return nil, errors.New("too many open files")
	}
	return l.Listener.Accept()
}

func TestAcceptLoopSurvivesTemporaryErrors(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		conn, err := target.Accept()
		if err == nil {
			_, _ = conn.Write([]byte("x"))
			_ = conn.Close()
		}
	}()

	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	var listenAddr string
	app.listen = func(network, address string) (net.Listener, error) {
		listener, err := net.Listen(network, "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		listenAddr = listener.Addr().String()
		flaky := &flakyListener{Listener: listener}
		flaky.failures.Store(3)
		return flaky, nil
	}
	app.rules["test"] = Rule{ID: "test", Name: "test", ListenHost: "127.0.0.1", ListenPort: 8080, TargetHost: "127.0.0.1", TargetPort: target.Addr().(*net.TCPAddr).Port, Enabled: true}
	if err := app.startRule("test"); err != nil {
		t.Fatal(err)
	}
	defer app.flushPendingLogSave()
	defer app.stopRule("test")

	client, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1)
	if _, err := io.ReadFull(client, buffer); err != nil {
		t.Fatalf("listener stopped forwarding after temporary accept errors: %v", err)
	}
	if got := countLogs(app, "Accept failed"); got != 1 {
		t.Fatalf("accept failure logs = %d, want 1 per outage", got)
	}
}

func TestStateCountsEstablishedConnections(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(conn, conn)
				_ = conn.Close()
			}()
		}
	}()

	app, listenAddr := startTestRule(t, target.Addr().(*net.TCPAddr).Port)
	waitForCount := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for app.GetState().Connections["test"] != want {
			if time.Now().After(deadline) {
				t.Fatalf("connections = %d, want %d", app.GetState().Connections["test"], want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitForCount(0)
	first, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	waitForCount(2)
	_ = first.Close()
	waitForCount(1)
	if err := app.stopRule("test"); err != nil {
		t.Fatal(err)
	}
	waitForCount(0)
}

func TestDialTimeoutIsLogged(t *testing.T) {
	app, listenAddr := startTestRule(t, 65000)
	if err := app.stopRule("test"); err != nil {
		t.Fatal(err)
	}
	app.dialTimeout = 10 * time.Millisecond
	app.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := app.startRule("test"); err != nil {
		t.Fatal(err)
	}

	client, err := net.Dial("tcp", listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	deadline := time.Now().Add(5 * time.Second)
	for countLogs(app, "Dial failed") == 0 {
		if time.Now().After(deadline) {
			t.Fatal("dial timeout was not logged")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestReplaceRulesStopsOldListenersAndPersists(t *testing.T) {
	app, listenAddr := startTestRule(t, 65000)
	if err := app.replaceRules([]Rule{{ID: "new", Name: "new", ListenHost: "127.0.0.1", ListenPort: 8080, TargetHost: "localhost", TargetPort: 80}}); err != nil {
		t.Fatal(err)
	}
	state := app.GetState()
	if len(state.Rules) != 1 || state.Rules[0].ID != "new" || state.Rules[0].Status != "stopped" {
		t.Fatalf("rules after replace = %+v", state.Rules)
	}
	released, err := net.Listen("tcp", listenAddr)
	if err != nil {
		t.Fatalf("replaced rule leaked its listener: %v", err)
	}
	_ = released.Close()

	reloaded := NewApp()
	reloaded.configPath = app.configPath
	if err := reloaded.load(); err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.rules["new"]; !ok || len(reloaded.rules) != 1 {
		t.Fatalf("persisted rules = %+v", reloaded.rules)
	}
}

func TestFailedRuleStartsOnceThePortIsFree(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()

	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	state, err := app.SaveRule(Rule{
		ID:         "test",
		Name:       "test",
		ListenHost: "127.0.0.1",
		ListenPort: occupied.Addr().(*net.TCPAddr).Port,
		TargetHost: "127.0.0.1",
		TargetPort: 80,
		Enabled:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.flushPendingLogSave()
	defer app.stopRule("test")
	logsBefore := len(state.Logs)

	app.retryFailedRules()
	state = app.GetState()
	if state.Rules[0].Status != "error" {
		t.Fatalf("status = %q while the port is in use, want error", state.Rules[0].Status)
	}
	if len(state.Logs) != logsBefore {
		t.Fatalf("retrying logged the same error again: %+v", state.Logs[logsBefore:])
	}

	_ = occupied.Close()
	stop := app.startRetrying(5 * time.Millisecond)
	defer stop()
	deadline := time.Now().Add(5 * time.Second)
	for app.GetState().Rules[0].Status != "running" {
		if time.Now().After(deadline) {
			t.Fatalf("rule did not recover: %+v", app.GetState().Rules[0])
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := app.GetState().Rules[0].Error; got != "" {
		t.Fatalf("recovered rule still reports %q", got)
	}
}

func TestRetryLeavesDisabledRulesAlone(t *testing.T) {
	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	app.rules["test"] = Rule{ID: "test", Name: "test", ListenHost: "127.0.0.1", ListenPort: 8080, TargetHost: "127.0.0.1", TargetPort: 80, Enabled: true, Status: "error", Error: "old"}
	app.listen = func(network, address string) (net.Listener, error) {
		// The user turns the rule off while the retry is in progress.
		if _, err := app.SetRuleEnabled("test", false); err != nil {
			t.Error(err)
		}
		return nil, errors.New("address unavailable")
	}
	app.retryFailedRules()
	rule := app.GetState().Rules[0]
	if rule.Status != "stopped" || rule.Error != "" {
		t.Fatalf("disabled rule was marked as failed: %+v", rule)
	}
	app.flushPendingLogSave()
}

func TestRevealConfigOpensConfigDirectory(t *testing.T) {
	app := NewApp()
	dir := filepath.Join(t.TempDir(), "Application Support", "tcpforwarder")
	app.configPath = filepath.Join(dir, "config.json")
	var opened string
	app.openPath = func(path string) error {
		opened = path
		return nil
	}
	if err := app.RevealConfig(); err != nil {
		t.Fatal(err)
	}
	if opened != dir {
		t.Fatalf("opened %q, want %q", opened, dir)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("config directory was not created: %v", err)
	}
}

func TestRulesWithSameNameHaveStableOrder(t *testing.T) {
	app := NewApp()
	for _, id := range []string{"c", "a", "d", "b"} {
		app.rules[id] = Rule{ID: id, Name: "same", Group: "same"}
	}
	for range 20 {
		var order string
		for _, rule := range app.GetState().Rules {
			order += rule.ID
		}
		if order != "abcd" {
			t.Fatalf("rule order = %q, want %q", order, "abcd")
		}
	}
}

func TestTrimLogsKeepsRecentErrors(t *testing.T) {
	build := func(level string, count int) []Log {
		logs := make([]Log, count)
		for i := range logs {
			logs[i] = Log{Level: level, Message: fmt.Sprintf("%s-%d", level, i)}
		}
		return logs
	}
	count := func(logs []Log, level string) int {
		total := 0
		for _, entry := range logs {
			if entry.Level == level {
				total++
			}
		}
		return total
	}

	tests := []struct {
		name       string
		logs       []Log
		wantErrors int
		wantInfos  int
		wantLast   string
	}{
		{"below the limit", append(build("error", 5), build("info", 10)...), 5, 10, "info-9"},
		{"old errors survive connections", append(build("error", 5), build("info", 500)...), 5, 195, "info-499"},
		{"errors are capped", append(build("error", 150), build("info", 500)...), 100, 100, "info-499"},
		{"only errors", build("error", 300), 200, 0, "error-299"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := trimLogs(test.logs)
			if errors, infos := count(got, "error"), count(got, "info"); errors != test.wantErrors || infos != test.wantInfos {
				t.Fatalf("kept %d errors and %d infos, want %d and %d", errors, infos, test.wantErrors, test.wantInfos)
			}
			if last := got[len(got)-1].Message; last != test.wantLast {
				t.Fatalf("last entry = %q, want %q", last, test.wantLast)
			}
		})
	}
}

func countLogs(app *App, prefix string) int {
	count := 0
	for _, entry := range app.GetState().Logs {
		if strings.HasPrefix(entry.Message, prefix) {
			count++
		}
	}
	return count
}

func startTestRule(t *testing.T, targetPort int) (*App, string) {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listenPort := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	app := NewApp()
	app.configPath = filepath.Join(t.TempDir(), "config.json")
	app.rules["test"] = Rule{
		ID:         "test",
		Name:       "test",
		ListenHost: "127.0.0.1",
		ListenPort: listenPort,
		TargetHost: "127.0.0.1",
		TargetPort: targetPort,
		Enabled:    true,
	}
	if err := app.startRule("test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = app.stopRule("test")
		app.flushPendingLogSave()
	})
	return app, net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort))
}
