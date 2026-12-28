// Package poller reads the inverter in a loop and keeps the latest data.
package poller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/deye"
)

const (
	firstBackoff = 2 * time.Second
	slowRetry    = time.Minute
	// How long a doubtful lifetime counter is held back. Any wrong low value would look
	// like a counter reset and add the whole lifetime total to every increase() across it.
	counterHold = 5 * time.Minute
	// A lifetime counter cannot rise faster than a home connection delivers energy. The
	// slack covers short intervals and the counter's own steps.
	maxCounterKW    = 50
	counterSlackKWh = 1
)

// State is one consistent view of the inverter. It is never modified after it is published.
type State struct {
	Identity *deye.Identity
	Fast     []deye.Sample
	Slow     []deye.Sample
	FastAt   time.Time // zero until the first successful poll
	SlowAt   time.Time
}

// Observer is told how polling goes.
type Observer interface {
	PollDone(d time.Duration, err error)
	InvalidValue(series string)
}

// Config sets the pace.
type Config struct {
	Interval     time.Duration // between polls of the measurements
	SlowInterval time.Duration // between reads of identity and settings
	MaxBackoff   time.Duration // between attempts while the inverter does not answer
}

// Poller owns the connection to one inverter.
type Poller struct {
	cfg      Config
	reader   deye.RegisterReader
	observer Observer
	log      *slog.Logger
	state    atomic.Pointer[State]

	// Used only by Run.
	profile  *deye.Profile // nil until the inverter is identified; reset by any failure
	failures int           // since the last good poll
	slowDue  time.Time
	counters map[string]*counter
}

type counter struct {
	last  float64
	known bool      // last has been published
	at    time.Time // when last was read
	since time.Time // start of the current run of doubtful readings; zero if none
}

// New returns a poller; Run starts it.
func New(cfg Config, reader deye.RegisterReader, observer Observer, log *slog.Logger) *Poller {
	p := &Poller{cfg: cfg, reader: reader, observer: observer, log: log, counters: make(map[string]*counter)}
	p.state.Store(&State{})
	return p
}

// State returns the latest data. It is safe for concurrent use.
func (p *Poller) State() State { return *p.state.Load() }

// Run polls until ctx is cancelled, then returns nil. It returns an error only for an
// inverter that this exporter cannot decode.
func (p *Poller) Run(ctx context.Context) error {
	for {
		started := time.Now()
		err := p.poll(ctx)
		if ctx.Err() != nil {
			return nil
		}
		p.observer.PollDone(time.Since(started), err)
		if p.undecodable(err) {
			return err
		}

		var wait time.Duration
		if err != nil {
			wait = p.failed(err)
		} else {
			p.succeeded(ctx)
			wait = p.cfg.Interval - time.Since(started)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// undecodable reports whether err means a model this exporter does not support. Once
// identified, the inverter cannot turn into another model: that is garbage from a
// restart, and worth another try.
func (p *Poller) undecodable(err error) bool {
	var unsupported *deye.UnsupportedError
	return errors.As(err, &unsupported) && p.state.Load().Identity == nil
}

// failed records a failed poll and returns how long to wait before the next one.
func (p *Poller) failed(err error) time.Duration {
	p.profile = nil
	p.failures++
	wait := p.backoff(p.failures)
	p.log.Warn("reading the inverter failed", "error", err, "failures", p.failures, "retry_in", wait.Round(time.Millisecond).String())
	return wait
}

// succeeded records a good poll and refreshes the settings when they are due.
func (p *Poller) succeeded(ctx context.Context) {
	if p.failures > 0 {
		p.log.Info("the inverter answers again", "failures", p.failures)
		p.failures = 0
	}
	if !time.Now().Before(p.slowDue) {
		p.refreshSlow(ctx)
	}
}

// backoff doubles from firstBackoff to the maximum, with up to half taken off at random.
func (p *Poller) backoff(failures int) time.Duration {
	d := p.cfg.MaxBackoff
	if shift := failures - 1; shift < 16 {
		d = min(d, firstBackoff<<shift)
	}
	return d/2 + rand.N(d/2+1) //nolint:gosec // jitter needs no secure randomness
}

func (p *Poller) poll(ctx context.Context) error {
	if p.profile == nil {
		if err := p.identify(ctx); err != nil {
			return err
		}
	}
	regs, err := p.profile.Fast.Read(ctx, p.reader)
	if err != nil {
		return err
	}
	samples, err := p.decode(&p.profile.Fast, regs)
	if err != nil {
		return err
	}
	p.update(func(s *State) { s.Fast, s.FastAt = p.holdCounters(samples), time.Now() })
	return nil
}

func (p *Poller) identify(ctx context.Context) error {
	id, err := deye.ReadIdentity(ctx, p.reader)
	if err != nil {
		return err
	}
	profile, err := deye.SelectProfile(id)
	if err != nil {
		return err
	}
	previous := p.state.Load().Identity
	switch {
	case previous == nil:
		p.log.Info("inverter identified", "profile", profile.Name, "rated_watts", id.RatedWatts, "firmware", id.Firmware)
	case !maps.Equal(previous.Firmware, id.Firmware):
		p.log.Warn("inverter firmware changed; check the readings against its screen",
			"previous", previous.Firmware, "current", id.Firmware)
	}
	p.profile = profile
	p.update(func(s *State) { s.Identity = &id })
	return nil
}

// refreshSlow reads identity and settings. Measurements do not depend on them, so a
// failure is only logged and tried again later.
func (p *Poller) refreshSlow(ctx context.Context) {
	profile := p.profile
	err := p.identify(ctx)
	if err == nil {
		var regs deye.Registers
		if regs, err = profile.Slow.Read(ctx, p.reader); err == nil {
			var samples []deye.Sample
			if samples, err = p.decode(&profile.Slow, regs); err == nil {
				p.update(func(s *State) { s.Slow, s.SlowAt = samples, time.Now() })
			}
		}
	}
	if err != nil {
		p.profile = nil // identify again before the next measurements
		p.slowDue = time.Now().Add(slowRetry)
		if ctx.Err() == nil {
			p.log.Warn("reading the inverter settings failed", "error", err)
		}
		return
	}
	p.slowDue = time.Now().Add(p.cfg.SlowInterval)
}

func (p *Poller) decode(g *deye.Group, regs deye.Registers) ([]deye.Sample, error) {
	samples, invalid, err := g.Decode(regs)
	if err != nil {
		return nil, fmt.Errorf("decode registers: %w", err)
	}
	for _, f := range invalid {
		p.observer.InvalidValue(f.Series())
	}
	return samples, nil
}

// holdCounters leaves out lifetime counters that cannot be trusted yet.
func (p *Poller) holdCounters(samples []deye.Sample) []deye.Sample {
	now := time.Now()
	return slices.DeleteFunc(samples, func(s deye.Sample) bool {
		return s.Field.Counter && !p.acceptCounter(s, now)
	})
}

func (p *Poller) acceptCounter(s deye.Sample, now time.Time) bool {
	series := s.Field.Series()
	c := p.counters[series]
	if c == nil {
		c = &counter{}
		p.counters[series] = c
	}
	if c.accept(s.Value, now) {
		return true
	}
	if c.known {
		p.observer.InvalidValue(series)
	}
	return false
}

// accept reports whether v may be published. A counter that has counted never returns
// to 0. A first 0, another drop or an impossibly fast rise is real only if it lasts.
func (c *counter) accept(v float64, now time.Time) bool {
	doubtful := v == 0
	if c.known {
		limit := c.last + now.Sub(c.at).Hours()*maxCounterKW + counterSlackKWh
		doubtful = v < c.last || v > limit
	}
	if doubtful {
		if c.since.IsZero() {
			c.since = now
		}
		if (c.known && v == 0) || now.Sub(c.since) < counterHold {
			return false
		}
	}
	*c = counter{last: v, known: true, at: now}
	return true
}

// update publishes a changed copy of the state. Only Run calls it.
func (p *Poller) update(change func(*State)) {
	next := *p.state.Load()
	change(&next)
	p.state.Store(&next)
}
