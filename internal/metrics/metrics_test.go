package metrics

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/deye"
	"github.com/devops247-online/deye-go-exporter/internal/poller"
)

var (
	soc    = &deye.Field{Name: "deye_battery_soc_percent", Help: "Battery state of charge."}
	energy = &deye.Field{Name: "deye_pv_kwh_total", Help: "Lifetime solar energy.", Counter: true}
	pv1    = &deye.Field{Name: "deye_pv_power_watts", Help: "Power of a PV input.", Labels: []deye.Label{{Name: "string", Value: "1"}}}
	pv3    = &deye.Field{Name: "deye_pv_power_watts", Help: "Power of a PV input.", Labels: []deye.Label{{Name: "string", Value: "3"}}}
	tou    = &deye.Field{Name: "deye_tou_enabled", Help: "Whether the Time of Use schedule is on."}
)

func fullState() poller.State {
	return poller.State{
		Identity: &deye.Identity{DeviceType: 3, RatedWatts: 8000, Firmware: map[string]string{"control_board": "0x5389"}},
		Fast:     []deye.Sample{{Field: soc, Value: 90}, {Field: energy, Value: 100.5}, {Field: pv1, Value: 753}, {Field: pv3, Value: 926}},
		Slow:     []deye.Sample{{Field: tou, Value: 1}},
		FastAt:   time.Now(),
		SlowAt:   time.Now(),
	}
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Code, w.Body.String()
}

func newMetrics(state *poller.State) *Metrics {
	return New(func() poller.State { return *state }, 30*time.Second, BuildInfo{Version: "v1.2.3", GoVersion: "go1.27.5"})
}

const golden = `# HELP deye_battery_soc_percent Battery state of charge.
# TYPE deye_battery_soc_percent gauge
deye_battery_soc_percent 90
# HELP deye_device_info Inverter identity; always 1.
# TYPE deye_device_info gauge
deye_device_info{rated_power_watts="8000",type="0x0003"} 1
# HELP deye_exporter_build_info Version of the exporter; always 1.
# TYPE deye_exporter_build_info gauge
deye_exporter_build_info{goversion="go1.27.5",version="v1.2.3"} 1
# HELP deye_firmware_info Inverter firmware version by component, as the raw register; always 1.
# TYPE deye_firmware_info gauge
deye_firmware_info{component="control_board",version="0x5389"} 1
# HELP deye_invalid_values_total Readings dropped as implausible, by series.
# TYPE deye_invalid_values_total counter
deye_invalid_values_total{field="deye_battery_soc_percent"} 1
# HELP deye_last_success_timestamp_seconds Time of the last successful poll.
# TYPE deye_last_success_timestamp_seconds gauge
deye_last_success_timestamp_seconds 9.466848e+08
# HELP deye_poll_duration_seconds Time spent reading the measurements once.
# TYPE deye_poll_duration_seconds histogram
deye_poll_duration_seconds_bucket{le="0.1"} 0
deye_poll_duration_seconds_bucket{le="0.25"} 0
deye_poll_duration_seconds_bucket{le="0.5"} 1
deye_poll_duration_seconds_bucket{le="1"} 1
deye_poll_duration_seconds_bucket{le="2.5"} 1
deye_poll_duration_seconds_bucket{le="5"} 2
deye_poll_duration_seconds_bucket{le="10"} 2
deye_poll_duration_seconds_bucket{le="+Inf"} 2
deye_poll_duration_seconds_sum 3.5
deye_poll_duration_seconds_count 2
# HELP deye_polls_total Polls of the inverter by result.
# TYPE deye_polls_total counter
deye_polls_total{result="error"} 1
deye_polls_total{result="success"} 1
# HELP deye_pv_kwh_total Lifetime solar energy.
# TYPE deye_pv_kwh_total counter
deye_pv_kwh_total 100.5
# HELP deye_pv_power_watts Power of a PV input.
# TYPE deye_pv_power_watts gauge
deye_pv_power_watts{string="1"} 753
deye_pv_power_watts{string="3"} 926
# HELP deye_tou_enabled Whether the Time of Use schedule is on.
# TYPE deye_tou_enabled gauge
deye_tou_enabled 1
# HELP deye_up Whether fresh inverter data is available.
# TYPE deye_up gauge
deye_up 1
`

func TestMetricsText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := fullState()
		m := newMetrics(&state)
		m.PollDone(500*time.Millisecond, nil)
		m.PollDone(3*time.Second, errors.New("broken"))
		m.InvalidValue("deye_battery_soc_percent")
		code, got := get(t, Handler(m), "/metrics")
		if code != http.StatusOK {
			t.Fatalf("status %d: %s", code, got)
		}
		if got != golden {
			t.Errorf("got:\n%s\nwant:\n%s", got, golden)
		}
	})
}

func check(t *testing.T, h http.Handler, present, absent []string) {
	t.Helper()
	code, body := get(t, h, "/metrics")
	if code != http.StatusOK {
		t.Fatalf("/metrics returned %d: %s", code, body)
	}
	for _, s := range present {
		if !strings.Contains(body, "\n"+s) {
			t.Errorf("%q is missing", s)
		}
	}
	for _, s := range absent {
		if strings.Contains(body, "\n"+s) {
			t.Errorf("%q must not be published", s)
		}
	}
}

func TestStaleDataDisappears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := fullState()
		h := Handler(newMetrics(&state))

		time.Sleep(29 * time.Second)
		check(t, h, []string{"deye_up 1", "deye_battery_soc_percent 90"}, nil)
		if code, _ := get(t, h, "/readyz"); code != http.StatusOK {
			t.Errorf("/readyz = %d with fresh data, want 200", code)
		}

		time.Sleep(time.Second)
		check(t, h,
			[]string{"deye_up 0", "deye_tou_enabled 1", "deye_device_info{", "deye_last_success_timestamp_seconds "},
			[]string{"deye_battery_soc_percent", "deye_pv_kwh_total", "deye_pv_power_watts"})
		if code, _ := get(t, h, "/readyz"); code != http.StatusServiceUnavailable {
			t.Errorf("/readyz = %d with stale data, want 503", code)
		}

		time.Sleep(15 * time.Minute)
		check(t, h, []string{"deye_up 0"}, []string{"deye_tou_enabled", "deye_device_info", "deye_firmware_info"})
	})
}

func TestBeforeTheFirstPoll(t *testing.T) {
	h := Handler(newMetrics(&poller.State{}))
	check(t, h, []string{"deye_up 0", `deye_polls_total{result="error"} 0`},
		[]string{"deye_last_success_timestamp_seconds", "deye_device_info"})
	if code, _ := get(t, h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Errorf("/readyz = %d, want 503", code)
	}
	if code, _ := get(t, h, "/healthz"); code != http.StatusOK {
		t.Errorf("/healthz = %d, want 200", code)
	}
}
