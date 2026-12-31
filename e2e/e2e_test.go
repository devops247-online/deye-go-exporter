//go:build e2e

// Package e2e runs the container image with the Prometheus and Grafana of deploy/
// against a fake logger. It needs Docker: make e2e.
package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/solarman/solarmantest"
	"github.com/devops247-online/deye-go-exporter/internal/transporttest"
)

const (
	serial   = "1234567890"
	password = "e2e-only"
)

// An 8 kW inverter in the sun: 926 W on input 3, 300 W load, 85 % charge.
var inverter = map[uint16]uint16{
	0: 3, 3: 0x3241, 4: 0x4243, 13: 0x5389, 16: 0x3880, 17: 1,
	54: 1, 72: 1, 74: 1, 78: 1, 81: 1, 85: 1, 91: 1300, 96: 1005,
	150: 2275, 157: 2260, 178: 300, 182: 1200, 183: 5317, 184: 85, 188: 926, 194: 1,
}

// compose runs docker compose for a project of its own, so a stack that is already
// running on this machine, its volumes and its .env stay untouched.
func compose(t *testing.T, loggerPort string, args ...string) string {
	t.Helper()
	command := exec.Command("docker", append([]string{ //nolint:gosec // fixed arguments
		"compose", "-p", "deye-e2e", "--env-file", os.DevNull,
		"-f", "../deploy/compose.yaml", "-f", "compose.yaml",
	}, args...)...)
	command.Env = append(os.Environ(),
		"DEYE_ADDR=host.docker.internal:"+loggerPort,
		"DEYE_LOGGER_SERIAL="+serial,
		"GRAFANA_ADMIN_PASSWORD="+password,
	)
	var stderr strings.Builder
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		t.Fatalf("docker compose %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

func get(address string) (string, error) {
	response, err := (&http.Client{Timeout: 5 * time.Second}).Get(address)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err == nil && response.StatusCode != http.StatusOK {
		err = fmt.Errorf("%s: %s", response.Status, body)
	}
	return string(body), err
}

func eventually(t *testing.T, what string, check func() error) {
	t.Helper()
	var err error
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		if err = check(); err == nil {
			t.Log("ok:", what)
			return
		}
	}
	t.Fatalf("%s: %v", what, err)
}

type prometheus string

// query returns the values of an instant query.
func (p prometheus) query(expr string) ([]string, error) {
	body, err := get(string(p) + "/api/v1/query?query=" + url.QueryEscape(expr))
	if err != nil {
		return nil, err
	}
	var reply struct {
		Data struct {
			Result []struct{ Value [2]any }
		}
	}
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		return nil, err
	}
	var values []string
	for _, series := range reply.Data.Result {
		values = append(values, fmt.Sprint(series.Value[1]))
	}
	return values, nil
}

// has checks that a query gives exactly these values; none means no series.
func (p prometheus) has(expr string, want ...string) func() error {
	return func() error {
		got, err := p.query(expr)
		if err == nil && strings.Join(got, " ") != strings.Join(want, " ") {
			err = fmt.Errorf("%s = %v, want %v", expr, got, want)
		}
		return err
	}
}

func TestStack(t *testing.T) {
	registers, transport := transporttest.Registers(inverter), solarmantest.FakeLogger(1234567890)
	logger := transporttest.Start(t, transport, "0.0.0.0:0", registers) // containers have to reach it
	_, port, err := net.SplitHostPort(logger.Addr)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if t.Failed() {
			t.Log(compose(t, port, "logs", "--no-color", "--tail", "40"))
		}
		compose(t, port, "down", "--volumes")
	})
	up := []string{"up", "--detach"}
	if os.Getenv("E2E_IMAGE") == "" {
		up = append(up, "--build")
	}
	compose(t, port, up...)
	address := func(service, port string) string {
		return "http://" + compose(t, port, "port", service, port)
	}
	exporter, grafana := address("exporter", "9105"), address("grafana", "3000")
	prom := prometheus(address("prometheus", "9090"))

	eventually(t, "the exporter reads the inverter", func() error {
		page, err := get(exporter + "/metrics")
		if err == nil && !strings.Contains(page, "\n"+`deye_pv_power_watts{string="3"} 926`+"\n") {
			err = fmt.Errorf("no PV power on /metrics")
		}
		return err
	})
	if _, err := get(exporter + "/readyz"); err != nil {
		t.Errorf("/readyz: %v", err)
	}
	eventually(t, "Prometheus scrapes the exporter", prom.has(`up{job="deye"}`, "1"))
	eventually(t, "Prometheus stores the readings", prom.has(`deye_pv_power_watts{string="3"}`, "926"))
	eventually(t, "Prometheus stores the settings", prom.has(`count(deye_setting_info) > bool 0`, "1"))
	checkDashboard(t, grafana, prom)

	logger.Stop()
	eventually(t, "an outage of the logger shows", prom.has("deye_up", "0"))
	eventually(t, "old readings are gone", prom.has(`deye_pv_power_watts{string="3"}`))
	eventually(t, "the exporter is still scraped", prom.has(`up{job="deye"}`, "1"))
	transporttest.Start(t, transport, logger.Addr, registers)
	eventually(t, "the exporter recovers", prom.has(`deye_pv_power_watts{string="3"}`, "926"))
}

// checkDashboard reads the dashboard and the alerts from Grafana and runs every
// panel query. The tiles at the top must all have a value; some have one query for each
// direction of the power, of which only one gives a value.
func checkDashboard(t *testing.T, grafana string, prom prometheus) {
	t.Helper()
	login := strings.Replace(grafana, "http://", "http://admin:"+password+"@", 1)
	var reply struct {
		Dashboard struct {
			Panels []struct {
				Title, Type string
				Targets     []struct{ Expr string }
			}
		}
	}
	eventually(t, "Grafana has the dashboard", func() error {
		body, err := get(login + "/api/dashboards/uid/deye")
		if err != nil {
			return err
		}
		return json.Unmarshal([]byte(body), &reply)
	})
	queries := 0
	for _, panel := range reply.Dashboard.Panels {
		found := 0
		for _, target := range panel.Targets {
			queries++
			values, err := prom.query(target.Expr)
			if err != nil {
				t.Errorf("panel %q: %v", panel.Title, err)
			}
			found += len(values)
		}
		if panel.Type == "stat" && found == 0 {
			t.Errorf("tile %q has no value", panel.Title)
		}
	}
	if queries == 0 {
		t.Error("the dashboard has no queries")
	}

	if _, err := get(login + "/api/datasources/uid/prometheus/health"); err != nil {
		t.Errorf("Grafana cannot reach Prometheus: %v", err)
	}
	body, err := get(login + "/api/v1/provisioning/alert-rules")
	var rules []struct{ Title string }
	if err == nil {
		err = json.Unmarshal([]byte(body), &rules)
	}
	if err != nil || len(rules) != 3 {
		t.Errorf("Grafana has %d alert rules, want 3 (%v)", len(rules), err)
	}
}
