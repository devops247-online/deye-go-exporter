package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/config"
	"github.com/devops247-online/deye-go-exporter/internal/solarman/solarmantest"
	"github.com/devops247-online/deye-go-exporter/internal/transporttest"
)

const testSerial = "1234567890"

var inverter = map[uint16]uint16{
	0: 3, 3: 0x3241, 4: 0x4243, 13: 0x5389, 16: 0x3880, 17: 1,
	54: 1, 72: 1, 74: 1, 78: 1, 81: 1, 85: 1, 91: 1300, 96: 1005, 182: 1200, 184: 90, 188: 926,
	312: 5650, 313: 4600,
}

type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

func environment(addr string) func(string) string {
	return func(name string) string {
		return map[string]string{
			"DEYE_ADDR": addr, "DEYE_LOGGER_SERIAL": testSerial, "DEYE_LISTEN_ADDR": "127.0.0.1:0",
			"DEYE_POLL_INTERVAL": "1s", "DEYE_STALE_AFTER": "2s", "DEYE_LOG_LEVEL": "debug",
		}[name]
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func listenAddr(log string) string {
	for line := range strings.Lines(log) {
		var entry struct{ Msg, Addr string }
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == "listening" {
			return entry.Addr
		}
	}
	return ""
}

func TestExporterEndToEnd(t *testing.T) {
	logger := transporttest.Start(t, solarmantest.FakeLogger(1234567890), "", transporttest.Registers(inverter))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &output{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, environment(logger.Addr), out) }()

	eventually(t, "the HTTP server", func() bool { return listenAddr(out.String()) != "" })
	scrape := func(want string) func() bool {
		return func() bool {
			response, err := http.Get(fmt.Sprintf("http://%s/metrics", listenAddr(out.String())))
			if err != nil {
				return false
			}
			defer func() { _ = response.Body.Close() }()
			body, _ := io.ReadAll(response.Body)
			return strings.Contains(string(body), "\n"+want)
		}
	}
	eventually(t, "the first reading", scrape(`deye_pv_power_watts{string="3"} 926`))
	eventually(t, "the settings", scrape("deye_setting_info"))
	checkDocumented(t, listenAddr(out.String()))
	logger.Stop()
	eventually(t, "the outage to show", scrape("deye_up 0"))
	transporttest.Start(t, solarmantest.FakeLogger(1234567890), logger.Addr, transporttest.Registers(inverter))
	eventually(t, "recovery", scrape("deye_up 1"))

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("run did not stop")
	}
	if strings.Contains(out.String(), testSerial) {
		t.Error("the log contains the logger serial")
	}
}

func TestStartsWithoutLogger(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &output{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, environment("127.0.0.1:1"), out) }()
	eventually(t, "the HTTP server", func() bool { return listenAddr(out.String()) != "" })
	cancel()
	if err := <-done; err != nil {
		t.Errorf("run returned %v, want nil", err)
	}
}

func TestUnsupportedInverterStopsTheExporter(t *testing.T) {
	logger := transporttest.Start(t, solarmantest.FakeLogger(1234567890), "", transporttest.Registers(map[uint16]uint16{0: 6, 16: 0x3880, 17: 1}))
	err := run(t.Context(), nil, environment(logger.Addr), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unsupported inverter") {
		t.Errorf("got %v, want an unsupported inverter error", err)
	}
}

func TestProbe(t *testing.T) {
	logger := transporttest.Start(t, solarmantest.FakeLogger(1234567890), "", transporttest.Registers(inverter))
	out := &output{}
	if err := run(t.Context(), []string{"-probe"}, environment(logger.Addr), out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"rated power: 8000 W", "  188     926  0x039E", `deye_pv_power_watts{string="3"} 926`, "    3  hidden"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, secret := range []string{"0x3241", "0x4243", testSerial} {
		if strings.Contains(out.String(), secret) {
			t.Errorf("output reveals a serial number: %q", secret)
		}
	}
}

func TestVersionFlagNeedsNoSettings(t *testing.T) {
	out := &output{}
	if err := run(t.Context(), []string{"-version"}, func(string) string { return "" }, out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "deye-go-exporter ") {
		t.Errorf("got %q", out)
	}
}

func TestUnknownTransportIsNotTreatedAsSolarman(t *testing.T) {
	if _, err := newReader(config.Config{Transport: "modbus-tcp"}); err == nil {
		t.Error("want an error for a transport without a client")
	}
}

func TestVersionFallsBackToBuildInfo(t *testing.T) {
	for _, tc := range []struct{ linked, module, want string }{
		{"v1.2.3", "v9.9.9", "v1.2.3"},
		{"dev", "v1.2.3", "v1.2.3"},
		{"dev", "(devel)", "dev"},
		{"dev", "", "dev"},
	} {
		if got := pickVersion(tc.linked, tc.module); got != tc.want {
			t.Errorf("linked %q, module %q: got %q, want %q", tc.linked, tc.module, got, tc.want)
		}
	}
}

// checkDocumented compares the metrics on a page with docs/metrics.md, in both directions.
func checkDocumented(t *testing.T, addr string) {
	t.Helper()
	response, err := http.Get(fmt.Sprintf("http://%s/metrics", addr))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	page, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("docs/metrics.md")
	if err != nil {
		t.Fatal(err)
	}
	published, documented := make(map[string]bool), make(map[string]bool)
	for _, match := range regexp.MustCompile(`(?m)^# TYPE (deye_\w+)`).FindAllStringSubmatch(string(page), -1) {
		published[match[1]] = true
	}
	for _, match := range regexp.MustCompile("`(deye_\\w+)").FindAllStringSubmatch(string(doc), -1) {
		documented[match[1]] = true
	}
	for name := range published {
		if !documented[name] {
			t.Errorf("%s is missing from docs/metrics.md", name)
		}
	}
	published["deye_invalid_values_total"] = true // appears only when there is something to report
	for name := range documented {
		if !published[name] {
			t.Errorf("docs/metrics.md describes %s, which is not published", name)
		}
	}
}
