// Package metrics publishes the poller state over HTTP.
package metrics

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/devops247-online/deye-go-exporter/internal/deye"
	"github.com/devops247-online/deye-go-exporter/internal/poller"
)

// slowStaleAfter covers three reads of the settings.
const slowStaleAfter = 15 * time.Minute

// BuildInfo identifies the running exporter.
type BuildInfo struct{ Version, GoVersion string }

// Metrics renders the poller state on every scrape and counts polls. It is a
// prometheus.Collector and a poller.Observer.
type Metrics struct {
	state      func() poller.State
	staleAfter time.Duration
	build      BuildInfo

	polls    *prometheus.CounterVec
	invalid  *prometheus.CounterVec
	duration prometheus.Histogram
}

// New returns metrics over state. Measurements older than staleAfter are not published.
func New(state func() poller.State, staleAfter time.Duration, build BuildInfo) *Metrics {
	m := &Metrics{
		state:      state,
		staleAfter: staleAfter,
		build:      build,
		polls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "deye_polls_total", Help: "Polls of the inverter by result.",
		}, []string{"result"}),
		invalid: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "deye_invalid_values_total", Help: "Readings dropped as implausible, by series.",
		}, []string{"field"}),
		duration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "deye_poll_duration_seconds", Help: "Time spent reading the measurements once.",
			Buckets: []float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		}),
	}
	m.polls.WithLabelValues("success")
	m.polls.WithLabelValues("error")
	return m
}

// PollDone implements poller.Observer.
func (m *Metrics) PollDone(d time.Duration, err error) {
	result := "success"
	if err != nil {
		result = "error"
	}
	m.polls.WithLabelValues(result).Inc()
	m.duration.Observe(d.Seconds())
}

// InvalidValue implements poller.Observer.
func (m *Metrics) InvalidValue(series string) { m.invalid.WithLabelValues(series).Inc() }

// Ready reports whether fresh measurements are available.
func (m *Metrics) Ready() bool { return fresh(m.state().FastAt, m.staleAfter) }

func fresh(at time.Time, limit time.Duration) bool {
	return !at.IsZero() && time.Since(at) < limit
}

// Describe implements prometheus.Collector. It sends nothing: which series exist
// depends on the state.
func (m *Metrics) Describe(chan<- *prometheus.Desc) {}

// Collect implements prometheus.Collector.
func (m *Metrics) Collect(ch chan<- prometheus.Metric) {
	m.polls.Collect(ch)
	m.invalid.Collect(ch)
	m.duration.Collect(ch)

	gauge := func(name, help string, value float64, labels ...deye.Label) {
		send(ch, &deye.Field{Name: name, Help: help, Labels: labels}, value)
	}
	gauge("deye_exporter_build_info", "Version of the exporter; always 1.", 1,
		deye.Label{Name: "version", Value: m.build.Version}, deye.Label{Name: "goversion", Value: m.build.GoVersion})

	state := m.state()
	up := 0.0
	if fresh(state.FastAt, m.staleAfter) {
		up = 1
		for _, s := range state.Fast {
			send(ch, s.Field, s.Value)
		}
	}
	gauge("deye_up", "Whether fresh inverter data is available.", up)
	if !state.FastAt.IsZero() {
		gauge("deye_last_success_timestamp_seconds", "Time of the last successful poll.", float64(state.FastAt.Unix()))
	}
	if fresh(state.SlowAt, slowStaleAfter) {
		for _, s := range state.Slow {
			send(ch, s.Field, s.Value)
		}
	}
	if id := state.Identity; id != nil && fresh(state.FastAt, slowStaleAfter) {
		gauge("deye_device_info", "Inverter identity; always 1.", 1,
			deye.Label{Name: "type", Value: fmt.Sprintf("0x%04X", id.DeviceType)},
			deye.Label{Name: "rated_power_watts", Value: strconv.FormatFloat(id.RatedWatts, 'f', -1, 64)})
		for component, version := range id.Firmware {
			gauge("deye_firmware_info", "Inverter firmware version by component, as the raw register; always 1.", 1,
				deye.Label{Name: "component", Value: component}, deye.Label{Name: "version", Value: version})
		}
	}
}

func send(ch chan<- prometheus.Metric, f *deye.Field, value float64) {
	names, values := make([]string, len(f.Labels)), make([]string, len(f.Labels))
	for i, l := range f.Labels {
		names[i], values[i] = l.Name, l.Value
	}
	kind := prometheus.GaugeValue
	if f.Counter {
		kind = prometheus.CounterValue
	}
	ch <- prometheus.MustNewConstMetric(prometheus.NewDesc(f.Name, f.Help, names, nil), kind, value, values...)
}

// Handler serves /metrics, /healthz and /readyz.
func Handler(m *Metrics, extra ...prometheus.Collector) http.Handler {
	registry := prometheus.NewRegistry()
	registry.MustRegister(m)
	registry.MustRegister(extra...)

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	// Alive means the process answers. A power cut is no reason to restart it.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !m.Ready() {
			http.Error(w, "no fresh inverter data", http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprintln(w, "ready")
	})
	return mux
}
