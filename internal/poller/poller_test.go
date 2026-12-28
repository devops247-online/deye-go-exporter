package poller

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/devops247-online/deye-go-exporter/internal/deye"
)

var errDown = errors.New("logger is down")

// handover orders what a test does while the poller sleeps before the poller's next step.
var handover sync.Mutex

func takeOver() { handover.Lock(); handover.Unlock() } //nolint:staticcheck // only the ordering matters

// device is a scripted inverter. Tests change it only while the poller is asleep.
type device struct {
	values map[uint16]uint16
	fail   map[uint16]error // by start register
	down   bool
	hang   bool
	reads  map[uint16]int // by start register
}

func newDevice() *device {
	return &device{
		values: map[uint16]uint16{0: 3, 13: 0x5389, 16: 0x3880, 17: 1, 54: 1, 96: 1000, 182: 1200, 91: 1300, 184: 90},
		fail:   map[uint16]error{},
		reads:  map[uint16]int{},
	}
}

func (d *device) ReadHolding(ctx context.Context, start, count uint16) ([]uint16, error) {
	takeOver()
	d.reads[start]++
	if d.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if d.down {
		return nil, errDown
	}
	if err := d.fail[start]; err != nil {
		return nil, err
	}
	out := make([]uint16, count)
	for i := range count {
		out[i] = d.values[start+i]
	}
	return out, nil
}

func (*device) Close() error { return nil }

type recorder struct {
	good, bad int
	invalid   map[string]int
}

func (r *recorder) PollDone(_ time.Duration, err error) {
	takeOver()
	if err != nil {
		r.bad++
	} else {
		r.good++
	}
}
func (r *recorder) InvalidValue(series string) { r.invalid[series]++ }

type fixture struct {
	*Poller
	device *device
	seen   *recorder
	log    *bytes.Buffer
	stop   context.CancelFunc
	done   chan error
}

var testConfig = Config{Interval: 10 * time.Second, SlowInterval: 5 * time.Minute, MaxBackoff: time.Minute}

// start runs a poller inside a synctest bubble and waits for its first poll.
func start(t *testing.T, d *device) *fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	f := &fixture{device: d, seen: &recorder{invalid: map[string]int{}}, log: &bytes.Buffer{}, stop: cancel, done: make(chan error, 1)}
	f.Poller = New(testConfig, d, f.seen, slog.New(slog.NewTextHandler(f.log, nil)))
	go func() { f.done <- f.Run(ctx) }()
	t.Cleanup(cancel)
	synctest.Wait()
	return f
}

func pass(d time.Duration) {
	takeOver()
	time.Sleep(d)
	synctest.Wait()
}

func value(samples []deye.Sample, series string) (float64, bool) {
	for _, s := range samples {
		if s.Field.Series() == series {
			return s.Value, true
		}
	}
	return 0, false
}

func wantSOC(t *testing.T, f *fixture, want float64) {
	t.Helper()
	if got, ok := value(f.State().Fast, "deye_battery_soc_percent"); !ok || got != want {
		t.Errorf("SOC = %v (present: %v), want %v", got, ok, want)
	}
}

func TestPublishesAndRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		wantSOC(t, f, 90)
		s := f.State()
		if s.Identity == nil || s.Identity.RatedWatts != 8000 || !s.FastAt.Equal(time.Now()) || !s.SlowAt.Equal(time.Now()) || len(s.Slow) == 0 {
			t.Errorf("incomplete first state: %+v", s)
		}
		f.device.values[184] = 80
		pass(10 * time.Second)
		wantSOC(t, f, 80)
		if f.seen.good != 2 || f.seen.bad != 0 {
			t.Errorf("polls: %d good, %d bad, want 2 and 0", f.seen.good, f.seen.bad)
		}
	})
}

func TestSlowGroupHasItsOwnInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		pass(4 * time.Minute)
		if n := f.device.reads[200]; n != 1 {
			t.Errorf("settings read %d times in 4 minutes, want 1", n)
		}
		pass(70 * time.Second)
		if n := f.device.reads[200]; n != 2 {
			t.Errorf("settings read %d times in 5 minutes, want 2", n)
		}
	})
}

func TestUnreachableAtStartIsRetriedWithBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDevice()
		d.down = true
		f := start(t, d)
		if !f.State().FastAt.IsZero() {
			t.Error("a state was published without data")
		}
		pass(10 * time.Minute)
		early := f.seen.bad
		pass(time.Hour)
		// At most one minute, at least half of it with jitter.
		if n := f.seen.bad - early; n < 59 || n > 121 {
			t.Errorf("%d attempts in an hour, want one every 30 to 60 s", n)
		}
		d.down = false
		pass(time.Minute)
		wantSOC(t, f, 90)
		attempts := f.seen.good
		pass(time.Minute)
		if n := f.seen.good - attempts; n != 6 {
			t.Errorf("%d polls in the minute after recovery, want 6", n)
		}
	})
}

func TestShortFailureRecoversBeforeDataExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.down = true
		pass(10 * time.Second)
		f.device.down = false
		pass(5 * time.Second)
		if f.seen.bad != 1 || f.seen.good != 2 {
			t.Errorf("polls: %d good, %d bad, want a quick retry after one failure", f.seen.good, f.seen.bad)
		}
	})
}

func TestRecoveryResetsTheBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.down = true
		pass(10 * time.Minute)
		f.device.down = false
		pass(time.Minute)
		// One more short failure must be retried within seconds, not a minute.
		bad, good := f.seen.bad, f.seen.good
		f.device.down = true
		for f.seen.bad == bad {
			pass(time.Second)
		}
		f.device.down = false
		pass(3 * time.Second)
		if f.seen.bad != bad+1 || f.seen.good == good {
			t.Errorf("%d failures and %d good polls, want a quick recovery from one failure", f.seen.bad-bad, f.seen.good-good)
		}
	})
}

func TestPartialFailureKeepsPreviousState(t *testing.T) {
	for _, block := range []uint16{54, 150} {
		synctest.Test(t, func(t *testing.T) {
			f := start(t, newDevice())
			before := f.State()
			f.device.values[184] = 10
			f.device.fail[block] = errDown
			pass(10 * time.Second)
			wantSOC(t, f, 90)
			if !f.State().FastAt.Equal(before.FastAt) || f.seen.bad == 0 {
				t.Errorf("block %d: a failed poll refreshed the data", block)
			}
		})
	}
}

func TestUnknownPowerUnitFailsThePoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.values[54], f.device.values[184] = 7, 10
		pass(10 * time.Second)
		wantSOC(t, f, 90)
		if f.seen.bad != 1 {
			t.Errorf("%d failed polls, want 1", f.seen.bad)
		}
	})
}

func TestImplausibleValueIsCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDevice()
		d.values[184] = 250
		f := start(t, d)
		if got, ok := value(f.State().Fast, "deye_battery_soc_percent"); ok {
			t.Errorf("SOC published as %v", got)
		}
		if f.seen.invalid["deye_battery_soc_percent"] != 1 || f.seen.good != 1 {
			t.Errorf("invalid = %v after %d good polls, want the SOC once in one poll", f.seen.invalid, f.seen.good)
		}
	})
}

func TestSlowFailureDoesNotAffectMeasurements(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDevice()
		d.fail[312] = errDown
		f := start(t, d)
		pass(5 * time.Minute)
		wantSOC(t, f, 90)
		if f.seen.bad != 0 {
			t.Errorf("%d failed polls, want 0", f.seen.bad)
		}
		if !f.State().SlowAt.IsZero() {
			t.Error("partial settings were published")
		}
		if n := d.reads[312]; n < 4 || n > 7 {
			t.Errorf("settings tried %d times in 5 minutes, want about once a minute", n)
		}
		delete(d.fail, 312)
		pass(time.Minute)
		if f.State().SlowAt.IsZero() {
			t.Error("settings did not recover")
		}
	})
}

func TestIdentityIsCheckedAgainAfterFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.down = true
		pass(10 * time.Second)
		// The inverter is back, but still starting: it answers with nonsense.
		f.device.down = false
		f.device.values[0], f.device.values[184] = 0, 1
		pass(2 * time.Minute)
		wantSOC(t, f, 90)
		// Then it runs, with new firmware.
		maps.Copy(f.device.values, map[uint16]uint16{0: 3, 13: 0x5400, 184: 70})
		pass(time.Minute)
		wantSOC(t, f, 70)
		if got := f.State().Identity.Firmware["control_board"]; got != "0x5400" {
			t.Errorf("firmware = %s, want 0x5400", got)
		}
		pass(20 * time.Minute)
		if n := strings.Count(f.log.String(), "firmware changed"); n != 1 {
			t.Errorf("firmware change logged %d times, want once", n)
		}
	})
}

func TestFirmwareChangeIsNoticedWithoutFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.values[13] = 0x5400
		pass(6 * time.Minute)
		if got := f.State().Identity.Firmware["control_board"]; got != "0x5400" {
			t.Errorf("firmware = %s, want 0x5400", got)
		}
	})
}

func TestUnsupportedInverterEndsRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDevice()
		d.values[0] = 6
		f := start(t, d)
		var unsupported *deye.UnsupportedError
		select {
		case err := <-f.done:
			if !errors.As(err, &unsupported) {
				t.Errorf("got %v, want an UnsupportedError", err)
			}
		default:
			t.Error("Run did not end")
		}
	})
}

func TestCounterDoesNotGoBack(t *testing.T) {
	const pv = "deye_pv_kwh_total"
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.values[96] = 0
		pass(10 * time.Second)
		if got, ok := value(f.State().Fast, pv); ok {
			t.Errorf("counter went back to %v", got)
		}
		wantSOC(t, f, 90)
		if f.seen.invalid[pv] != 1 {
			t.Errorf("invalid values = %v, want one for the counter", f.seen.invalid)
		}

		f.device.values[96] = 1001
		pass(10 * time.Second)
		if got, _ := value(f.State().Fast, pv); got != 100.1 {
			t.Errorf("counter = %v, want 100.1", got)
		}

		// A lasting drop is a real one, for example a replaced inverter.
		f.device.values[96] = 5
		pass(5 * time.Minute)
		if got, ok := value(f.State().Fast, pv); ok {
			t.Errorf("lower value %v accepted too early", got)
		}
		pass(10 * time.Second)
		if got, _ := value(f.State().Fast, pv); got != 0.5 {
			t.Errorf("counter = %v, want 0.5 after 5 minutes", got)
		}
	})
}

func TestCounterDoesNotJump(t *testing.T) {
	const pv = "deye_pv_kwh_total"
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.values[97] = 1 // the high word: 6553.6 kWh more
		pass(10 * time.Second)
		if got, ok := value(f.State().Fast, pv); ok {
			t.Errorf("counter jumped to %v", got)
		}
		if f.seen.invalid[pv] != 1 {
			t.Errorf("invalid values = %v, want one for the counter", f.seen.invalid)
		}
		f.device.values[97], f.device.values[96] = 0, 1001
		pass(10 * time.Second)
		if got, _ := value(f.State().Fast, pv); got != 100.1 {
			t.Errorf("counter = %v, want 100.1 right after the glitch", got)
		}

		// Energy counted while the inverter could not be reached is real.
		f.device.down = true
		pass(10 * time.Hour)
		f.device.down = false
		f.device.values[96] = 1501
		pass(time.Minute)
		if got, _ := value(f.State().Fast, pv); got != 150.1 {
			t.Errorf("counter = %v, want 150.1 after ten hours", got)
		}

		// A lasting jump is real too, for example a new scale.
		f.device.values[96] = 15010
		pass(4 * time.Minute)
		if got, ok := value(f.State().Fast, pv); ok {
			t.Errorf("jump to %v accepted too early", got)
		}
		pass(2 * time.Minute)
		if got, _ := value(f.State().Fast, pv); got != 1501 {
			t.Errorf("counter = %v, want 1501", got)
		}
	})
}

func TestCounterNeverDropsToZero(t *testing.T) {
	const pv = "deye_pv_kwh_total"
	synctest.Test(t, func(t *testing.T) {
		f := start(t, newDevice())
		f.device.values[96] = 0
		for range 60 {
			pass(time.Minute)
			if got, ok := value(f.State().Fast, pv); ok {
				t.Fatalf("counter published as %v while the inverter reports 0", got)
			}
		}
	})
}

func TestCounterStartingAtZeroIsHeldBack(t *testing.T) {
	const pv, export = "deye_pv_kwh_total", "deye_grid_export_kwh_total"
	synctest.Test(t, func(t *testing.T) {
		d := newDevice()
		d.values[96] = 0 // still booting
		f := start(t, d)
		if got, ok := value(f.State().Fast, pv); ok {
			t.Errorf("first reading %v was published", got)
		}
		d.values[96] = 1000
		pass(10 * time.Second)
		if got, _ := value(f.State().Fast, pv); got != 100 {
			t.Errorf("counter = %v, want 100", got)
		}
		// A site that never exports has a real 0, which must appear in the end.
		pass(5 * time.Minute)
		if got, ok := value(f.State().Fast, export); !ok || got != 0 {
			t.Errorf("export = %v (present: %v), want 0", got, ok)
		}
		if len(f.seen.invalid) != 0 {
			t.Errorf("invalid values = %v, want none", f.seen.invalid)
		}
	})
}

func TestGarbageIdentityAfterAGoodOneIsRetried(t *testing.T) {
	for name, garbage := range map[string]map[uint16]uint16{
		"another known type": {0: 2},
		"another rating":     {17: 2},
	} {
		synctest.Test(t, func(t *testing.T) {
			f := start(t, newDevice())
			good := maps.Clone(f.device.values)
			f.device.down = true
			pass(10 * time.Second)
			f.device.down = false
			maps.Copy(f.device.values, garbage)
			pass(2 * time.Minute)
			select {
			case err := <-f.done:
				t.Fatalf("%s: Run ended with %v", name, err)
			default:
			}
			maps.Copy(f.device.values, good)
			f.device.values[184] = 70
			pass(time.Minute)
			wantSOC(t, f, 70)
		})
	}
}

func TestCancelEndsRun(t *testing.T) {
	for name, prepare := range map[string]func(*device){
		"idle":    func(*device) {},
		"backoff": func(d *device) { d.down = true },
		"reading": func(d *device) { d.hang = true },
	} {
		synctest.Test(t, func(t *testing.T) {
			d := newDevice()
			prepare(d)
			f := start(t, d)
			failures := f.seen.bad
			f.stop()
			synctest.Wait()
			select {
			case err := <-f.done:
				if err != nil {
					t.Errorf("%s: got %v, want nil", name, err)
				}
			default:
				t.Errorf("%s: Run did not end", name)
			}
			if f.seen.bad != failures {
				t.Errorf("%s: shutdown was counted as a failed poll", name)
			}
		})
	}
}
