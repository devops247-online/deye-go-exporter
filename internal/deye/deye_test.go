package deye

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

// fakeReader serves registers from a map; missing ones read as 0.
type fakeReader struct {
	values Registers
	fail   map[uint16]error // by start register
}

func (f fakeReader) ReadHolding(_ context.Context, start, count uint16) ([]uint16, error) {
	if err := f.fail[start]; err != nil {
		return nil, err
	}
	out := make([]uint16, count)
	for i := range count {
		out[i] = f.values[start+i]
	}
	return out, nil
}

func (fakeReader) Close() error { return nil }

func neg(v int16) uint16 { return uint16(v) } //nolint:gosec // two's complement on purpose

var fastRegisters = Registers{
	54: 1,
	70: 70, 71: 31, 72: 3885, 73: 0, 74: 0x0001, 75: 0x0001, // 65537
	76: 90, 77: 1, 78: 0x0002, 79: 4998, 80: 0x0001, // 65538, split around the frequency
	81: 1, 82: 0, 84: 42, 85: 3654, 86: 0, 91: 1400, 96: 1005, 97: 0,
	101: 0, 102: 0x8000, 103: 1, 104: 2, 105: 3, 106: 4,
	108: 20, 109: 3012, 110: 25, 111: 15, 112: 0, 113: 2987, 114: 31,
	150: 2275, 157: 2264, 160: 250, 164: neg(-310), 166: 12, 167: neg(-22), 169: neg(-150), 170: 49,
	175: neg(-909), 178: 931, 182: 1243, 183: 5319, 184: 90,
	186: 753, 187: 0, 188: 926, 190: neg(-436), 191: neg(-820), 192: 5001, 194: 1,
}

var fastValues = map[string]float64{
	`deye_battery_charge_today_kwh`:           7,
	`deye_battery_discharge_today_kwh`:        3.1,
	`deye_battery_charge_kwh_total`:           388.5,
	`deye_battery_discharge_kwh_total`:        6553.7,
	`deye_grid_import_today_kwh`:              9,
	`deye_grid_export_today_kwh`:              0.1,
	`deye_grid_import_kwh_total`:              6553.8,
	`deye_grid_export_kwh_total`:              0.1,
	`deye_load_today_kwh`:                     4.2,
	`deye_load_kwh_total`:                     365.4,
	`deye_pv_today_kwh`:                       2,
	`deye_pv_kwh_total`:                       100.5,
	`deye_ac_temperature_celsius`:             40,
	`deye_alarm_bits{register="101"}`:         0,
	`deye_alarm_bits{register="102"}`:         32768,
	`deye_alarm_bits{register="103"}`:         1,
	`deye_alarm_bits{register="104"}`:         2,
	`deye_alarm_bits{register="105"}`:         3,
	`deye_alarm_bits{register="106"}`:         4,
	`deye_pv_voltage_volts{string="1"}`:       301.2,
	`deye_pv_voltage_volts{string="2"}`:       1.5,
	`deye_pv_voltage_volts{string="3"}`:       298.7,
	`deye_pv_current_amperes{string="1"}`:     2.5,
	`deye_pv_current_amperes{string="2"}`:     0,
	`deye_pv_current_amperes{string="3"}`:     3.1,
	`deye_pv_power_watts{string="1"}`:         753,
	`deye_pv_power_watts{string="2"}`:         0,
	`deye_pv_power_watts{string="3"}`:         926,
	`deye_grid_voltage_volts`:                 227.5,
	`deye_grid_frequency_hertz`:               49.98,
	`deye_grid_current_amperes`:               2.5,
	`deye_grid_power_watts`:                   -150,
	`deye_grid_ct_power_watts{ct="internal"}`: -22,
	`deye_grid_ct_power_watts{ct="external"}`: 49,
	`deye_load_voltage_volts`:                 226.4,
	`deye_load_frequency_hertz`:               50.01,
	`deye_load_power_watts`:                   931,
	`deye_inverter_current_amperes`:           -3.1,
	`deye_inverter_power_watts`:               -909,
	`deye_generator_port_power_watts`:         12,
	`deye_grid_connected`:                     1,
	`deye_battery_temperature_celsius`:        24.3,
	`deye_battery_voltage_volts`:              53.19,
	`deye_battery_soc_percent`:                90,
	`deye_battery_power_watts`:                -436,
	`deye_battery_current_amperes`:            -8.2,
}

func decode(t *testing.T, g *Group, values Registers) (map[string]float64, []string) {
	t.Helper()
	regs, err := g.Read(t.Context(), fakeReader{values: values})
	if err != nil {
		t.Fatal(err)
	}
	samples, invalid, err := g.Decode(regs)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]float64)
	for _, s := range samples {
		got[s.Field.Series()] = s.Value
	}
	var bad []string
	for _, f := range invalid {
		bad = append(bad, f.Series())
	}
	return got, bad
}

func compare(t *testing.T, got, want map[string]float64) {
	t.Helper()
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if value, ok := got[name]; !ok || value != want[name] {
			t.Errorf("%s = %v (present: %v), want %v", name, value, ok, want[name])
		}
	}
	for name, value := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected series %s = %v", name, value)
		}
	}
}

func with(base, changes Registers) Registers {
	out := maps.Clone(base)
	maps.Copy(out, changes)
	return out
}

func TestDecodeFast(t *testing.T) {
	got, invalid := decode(t, &singlePhase.Fast, fastRegisters)
	compare(t, got, fastValues)
	if len(invalid) > 0 {
		t.Errorf("dropped %v", invalid)
	}
}

func TestUnitRegister(t *testing.T) {
	got, _ := decode(t, &singlePhase.Fast, with(fastRegisters, Registers{54: 0}))
	compare(t, got, fastValues)

	want := maps.Clone(fastValues)
	want[`deye_grid_power_watts`] = -1500
	want[`deye_grid_ct_power_watts{ct="internal"}`] = -220
	want[`deye_grid_ct_power_watts{ct="external"}`] = 490
	want[`deye_load_power_watts`] = 9310
	want[`deye_battery_current_amperes`] = -82
	got, _ = decode(t, &singlePhase.Fast, with(fastRegisters, Registers{54: 10}))
	compare(t, got, want)

	if _, _, err := singlePhase.Fast.Decode(allRegisters(&singlePhase.Fast, Registers{54: 7})); err == nil {
		t.Error("unit 7 was accepted, want an error")
	}
}

// steppingReader changes the power unit once the measurements have been read.
type steppingReader struct{ fakeReader }

func (r steppingReader) ReadHolding(ctx context.Context, start, count uint16) ([]uint16, error) {
	out, err := r.fakeReader.ReadHolding(ctx, start, count)
	if start == 150 {
		r.values[unitRegister] = 10
	}
	return out, err
}

func TestUnitChangeDuringAReadFailsIt(t *testing.T) {
	r := steppingReader{fakeReader{values: maps.Clone(fastRegisters)}}
	if _, err := singlePhase.Fast.Read(t.Context(), r); err == nil {
		t.Error("registers read under two power units were accepted")
	}
	if _, err := singlePhase.Fast.Read(t.Context(), r); err != nil {
		t.Errorf("the next read failed too: %v", err)
	}
}

func allRegisters(g *Group, values Registers) Registers {
	out := make(Registers)
	for _, b := range g.Blocks {
		for r := b.Start; r < b.Start+b.Count; r++ {
			out[r] = values[r]
		}
	}
	return out
}

func TestZeroGridIsValid(t *testing.T) {
	got, invalid := decode(t, &singlePhase.Fast, with(fastRegisters, Registers{79: 0, 150: 0}))
	for _, name := range []string{"deye_grid_voltage_volts", "deye_grid_frequency_hertz"} {
		if value, ok := got[name]; !ok || value != 0 {
			t.Errorf("%s = %v (present: %v), want 0", name, value, ok)
		}
	}
	if len(invalid) > 0 {
		t.Errorf("dropped %v", invalid)
	}
}

// Grid present, but the inverter has not connected to it.
func TestGridRelayOpen(t *testing.T) {
	got, _ := decode(t, &singlePhase.Fast, with(fastRegisters, Registers{194: 0}))
	if value, ok := got["deye_grid_connected"]; !ok || value != 0 || got["deye_grid_voltage_volts"] != 227.5 {
		t.Errorf("connected = %v (present: %v) at %v V, want 0 at 227.5 V", value, ok, got["deye_grid_voltage_volts"])
	}
}

// Warning W04: the external meter does not answer, and its power reads a constant 0.
func TestExternalPowerIsAbsentWhileTheMeterIsSilent(t *testing.T) {
	want := maps.Clone(fastValues)
	delete(want, `deye_grid_ct_power_watts{ct="external"}`)
	want[`deye_alarm_bits{register="101"}`] = 8
	got, invalid := decode(t, &singlePhase.Fast, with(fastRegisters, Registers{101: 8, 170: 0}))
	compare(t, got, want)
	if len(invalid) > 0 {
		t.Errorf("dropped %v", invalid)
	}
}

func TestImplausibleDropped(t *testing.T) {
	got, invalid := decode(t, &singlePhase.Fast, with(fastRegisters, Registers{184: 250}))
	if !slices.Equal(invalid, []string{"deye_battery_soc_percent"}) {
		t.Errorf("invalid = %v, want only the SOC", invalid)
	}
	if len(got) != len(fastValues)-1 {
		t.Errorf("%d series left, want %d", len(got), len(fastValues)-1)
	}
}

func TestDecodeReportsMissingRegister(t *testing.T) {
	if _, _, err := singlePhase.Fast.Decode(Registers{54: 1}); err == nil {
		t.Error("want an error")
	}
}

func TestDecodeSlow(t *testing.T) {
	regs := Registers{
		204: 942, 210: 80, 211: 120, 217: 11, 218: 30, 219: 15, 248: 0x00FF,
		250: 0, 251: 700, 252: 900, 253: 1300, 254: 1730, 255: 2300,
		256: 10, 257: 8000, 258: 8000, 259: 8000, 260: 8000, 261: 10,
		268: 0x1262, 269: 35, 270: 35, 271: 35, 272: 73, 273: 98,
		274: 1, 275: 0, 276: 2, 277: 0, 278: 0, 279: 3,
		312: 5650, 313: 4600, 314: 188, 315: 593,
		200: 1, 213: 1, 235: 0, 244: 2, 247: 1, 286: 0, 326: 0x2600,
	}
	want := map[string]float64{
		`deye_battery_capacity_ampere_hours`:                       942,
		`deye_battery_max_charge_current_amperes`:                  80,
		`deye_battery_max_discharge_current_amperes`:               120,
		`deye_battery_soc_threshold_percent{threshold="shutdown"}`: 11,
		`deye_battery_soc_threshold_percent{threshold="restart"}`:  30,
		`deye_battery_soc_threshold_percent{threshold="low"}`:      15,
		`deye_tou_enabled`:                         1,
		`deye_tou_slot_start_seconds{slot="1"}`:    0,
		`deye_tou_slot_start_seconds{slot="2"}`:    25200,
		`deye_tou_slot_start_seconds{slot="3"}`:    32400,
		`deye_tou_slot_start_seconds{slot="4"}`:    46800,
		`deye_tou_slot_start_seconds{slot="5"}`:    63000,
		`deye_tou_slot_start_seconds{slot="6"}`:    82800,
		`deye_tou_slot_power_watts{slot="1"}`:      10,
		`deye_tou_slot_power_watts{slot="2"}`:      8000,
		`deye_tou_slot_power_watts{slot="3"}`:      8000,
		`deye_tou_slot_power_watts{slot="4"}`:      8000,
		`deye_tou_slot_power_watts{slot="5"}`:      8000,
		`deye_tou_slot_power_watts{slot="6"}`:      10,
		`deye_tou_slot_soc_percent{slot="1"}`:      98,
		`deye_tou_slot_soc_percent{slot="2"}`:      35,
		`deye_tou_slot_soc_percent{slot="3"}`:      35,
		`deye_tou_slot_soc_percent{slot="4"}`:      35,
		`deye_tou_slot_soc_percent{slot="5"}`:      73,
		`deye_tou_slot_soc_percent{slot="6"}`:      98,
		`deye_tou_slot_grid_charge{slot="1"}`:      1,
		`deye_tou_slot_grid_charge{slot="2"}`:      0,
		`deye_tou_slot_grid_charge{slot="3"}`:      0,
		`deye_tou_slot_grid_charge{slot="4"}`:      0,
		`deye_tou_slot_grid_charge{slot="5"}`:      0,
		`deye_tou_slot_grid_charge{slot="6"}`:      1,
		`deye_bms_charge_voltage_limit_volts`:      56.5,
		`deye_bms_discharge_voltage_limit_volts`:   46,
		`deye_bms_charge_current_limit_amperes`:    188,
		`deye_bms_discharge_current_limit_amperes`: 593,

		`deye_setting_info{setting="battery_type",value="lithium"}`:        1,
		`deye_setting_info{setting="battery_control",value="percentage"}`:  1,
		`deye_setting_info{setting="generator_port",value="generator"}`:    1,
		`deye_setting_info{setting="work_mode",value="zero_export_to_ct"}`: 1,
		`deye_setting_info{setting="solar_sell",value="on"}`:               1,
		`deye_setting_info{setting="grid_type",value="single_phase"}`:      1,
		`deye_setting_info{setting="external_meter",value="off"}`:          1,
	}
	got, invalid := decode(t, &singlePhase.Slow, regs)
	compare(t, got, want)
	if len(invalid) > 0 {
		t.Errorf("dropped %v", invalid)
	}

	// A BMS that reports no limit answers 0: absent, but not an error.
	delete(want, `deye_bms_discharge_voltage_limit_volts`)
	got, invalid = decode(t, &singlePhase.Slow, with(regs, Registers{313: 0}))
	compare(t, got, want)
	if len(invalid) > 0 {
		t.Errorf("dropped %v", invalid)
	}

	// A mode without a known name is still recorded, as its number.
	got, _ = decode(t, &singlePhase.Slow, with(regs, Registers{244: 7, 326: 0x2601}))
	for _, series := range []string{`deye_setting_info{setting="work_mode",value="7"}`, `deye_setting_info{setting="external_meter",value="on"}`} {
		if got[series] != 1 {
			t.Errorf("%s is missing", series)
		}
	}

	_, invalid = decode(t, &singlePhase.Slow, with(regs, Registers{251: 760, 252: 2400}))
	if !slices.Equal(invalid, []string{`deye_tou_slot_start_seconds{slot="2"}`, `deye_tou_slot_start_seconds{slot="3"}`}) {
		t.Errorf("invalid = %v, want the two impossible times", invalid)
	}
}

func TestGroupReadFailsAsAWhole(t *testing.T) {
	broken := errors.New("broken")
	_, err := singlePhase.Fast.Read(t.Context(), fakeReader{fail: map[uint16]error{150: broken}})
	if !errors.Is(err, broken) {
		t.Errorf("got %v, want the read error", err)
	}
}

func TestCatalog(t *testing.T) {
	type shape struct {
		help, labels string
		counter      bool
	}
	shapes := make(map[string]shape)
	series := make(map[string]bool)
	for _, g := range []*Group{&singlePhase.Fast, &singlePhase.Slow} {
		readable := allRegisters(g, nil)
		for i := range g.Fields {
			f := &g.Fields[i]
			if series[f.Series()] {
				t.Errorf("duplicate series %s", f.Series())
			}
			series[f.Series()] = true
			for _, r := range f.Regs {
				if _, ok := readable[r]; !ok {
					t.Errorf("%s: register %d is not read by its group", f.Name, r)
				}
			}
			var names []string
			for _, l := range f.Labels {
				names = append(names, l.Name)
			}
			s := shape{f.Help, strings.Join(names, ","), f.Counter}
			if known, ok := shapes[f.Name]; ok && known != s {
				t.Errorf("%s: help, labels or kind differ between its series", f.Name)
			}
			shapes[f.Name] = s
			if f.Counter != strings.HasSuffix(f.Name, "_total") {
				t.Errorf("%s: only counters end in _total", f.Name)
			}
			if f.Help == "" || f.Max <= f.Min {
				t.Errorf("%s: needs help text and a plausible range", f.Name)
			}
		}
	}
}

var identityRegisters = Registers{0: 3, 10: 0x0102, 11: 0x1516, 13: 0x5389, 14: 0xC384, 16: 0x3880, 17: 1}

func TestReadIdentity(t *testing.T) {
	got, err := ReadIdentity(t.Context(), fakeReader{values: identityRegisters})
	if err != nil {
		t.Fatal(err)
	}
	if got.DeviceType != 3 || got.RatedWatts != 8000 {
		t.Errorf("got type %d, %v W, want 3, 8000 W", got.DeviceType, got.RatedWatts)
	}
	want := map[string]string{
		"control_board": "0x5389", "control_board_3": "0x1516", "comm_board": "0xC384", "comm_board_2": "0x0102",
	}
	if !maps.Equal(got.Firmware, want) {
		t.Errorf("firmware = %v, want %v (an unset version is left out)", got.Firmware, want)
	}
}

func TestSelectProfile(t *testing.T) {
	for _, tc := range []struct {
		name        string
		deviceType  uint16
		watts       float64
		ok          bool
		unsupported bool // otherwise ErrNotReady
	}{
		{"8 kW", 3, 8000, true, false},
		{"alternative type", 0x300, 8000, true, false},
		{"12 kW", 3, 12000, false, true},
		{"three-phase", 6, 8000, false, true},
		{"type 0", 0, 8000, false, false},
		{"garbage type", 0x1234, 8000, false, false},
		{"no rating", 3, 0, false, false},
		{"garbage rating", 3, 400e6, false, false},
	} {
		profile, err := SelectProfile(Identity{DeviceType: tc.deviceType, RatedWatts: tc.watts})
		var unsupported *UnsupportedError
		switch {
		case tc.ok:
			if err != nil || profile == nil {
				t.Errorf("%s: got %v, want a profile", tc.name, err)
			}
		case tc.unsupported:
			if !errors.As(err, &unsupported) {
				t.Errorf("%s: got %v, want an UnsupportedError", tc.name, err)
			}
		case !errors.Is(err, ErrNotReady):
			t.Errorf("%s: got %v, want ErrNotReady", tc.name, err)
		}
	}
}
