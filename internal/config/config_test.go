package config

import (
	"errors"
	"flag"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func load(env map[string]string, args ...string) (Config, error) {
	return Load(args, func(name string) string { return env[name] })
}

func with(changes map[string]string) map[string]string {
	env := map[string]string{"DEYE_ADDR": "192.0.2.10", "DEYE_LOGGER_SERIAL": "1234567890"}
	for name, value := range changes {
		env[name] = value
	}
	return env
}

func TestDefaults(t *testing.T) {
	got, err := load(with(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Transport:    "solarman",
		Addr:         "192.0.2.10:8899",
		LoggerSerial: 1234567890,
		ModbusID:     1,
		PollInterval: 10 * time.Second,
		StaleAfter:   30 * time.Second,
		ListenAddr:   ":9105",
		LogLevel:     slog.LevelInfo,
	}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestEnvironment(t *testing.T) {
	got, err := load(with(map[string]string{
		"DEYE_TRANSPORT": "solarman", "DEYE_MODBUS_ID": "2", "DEYE_POLL_INTERVAL": "5s",
		"DEYE_STALE_AFTER": "1m", "DEYE_LISTEN_ADDR": "127.0.0.1:9000", "DEYE_LOG_LEVEL": "debug",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Transport: "solarman", Addr: "192.0.2.10:8899", LoggerSerial: 1234567890, ModbusID: 2,
		PollInterval: 5 * time.Second, StaleAfter: time.Minute, ListenAddr: "127.0.0.1:9000", LogLevel: slog.LevelDebug,
	}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestFlagsBeatEnvironment(t *testing.T) {
	got, err := load(with(map[string]string{"DEYE_POLL_INTERVAL": "5s"}),
		"-poll-interval", "15s", "-addr", "192.0.2.99:1234", "-probe")
	if err != nil {
		t.Fatal(err)
	}
	if got.PollInterval != 15*time.Second || got.Addr != "192.0.2.99:1234" || !got.Probe {
		t.Errorf("flags were not applied: %+v", got)
	}
}

func TestAddressPort(t *testing.T) {
	for in, want := range map[string]string{
		"logger.lan":         "logger.lan:8899",
		"logger.lan:1000":    "logger.lan:1000",
		"2001:db8::1":        "[2001:db8::1]:8899",
		"[2001:db8::1]":      "[2001:db8::1]:8899",
		"[2001:db8::1]:1000": "[2001:db8::1]:1000",
	} {
		got, err := load(with(map[string]string{"DEYE_ADDR": in}))
		if err != nil || got.Addr != want {
			t.Errorf("%s: got %q, %v, want %q", in, got.Addr, err, want)
		}
	}
}

func TestRejects(t *testing.T) {
	for _, tc := range []struct{ name, value, wantInError string }{
		{"DEYE_ADDR", "", "DEYE_ADDR"},
		{"DEYE_ADDR", "192.0.2.10:", "DEYE_ADDR"},
		{"DEYE_ADDR", "192.0.2.10:70000", "DEYE_ADDR"},
		{"DEYE_LOGGER_SERIAL", "", "DEYE_LOGGER_SERIAL"},
		{"DEYE_LOGGER_SERIAL", "0", "DEYE_LOGGER_SERIAL"},
		{"DEYE_LOGGER_SERIAL", "99999999999", "DEYE_LOGGER_SERIAL"},
		{"DEYE_TRANSPORT", "carrier-pigeon", "DEYE_TRANSPORT"},
		{"DEYE_TRANSPORT", "modbus-tcp", "not supported yet"},
		{"DEYE_MODBUS_ID", "0", "DEYE_MODBUS_ID"},
		{"DEYE_MODBUS_ID", "248", "DEYE_MODBUS_ID"},
		{"DEYE_POLL_INTERVAL", "10", "DEYE_POLL_INTERVAL"},
		{"DEYE_POLL_INTERVAL", "10ms", "DEYE_POLL_INTERVAL"},
		{"DEYE_STALE_AFTER", "10s", "DEYE_STALE_AFTER"},
		{"DEYE_STALE_AFTER", "soon", "DEYE_STALE_AFTER"},
		{"DEYE_LOG_LEVEL", "loud", "DEYE_LOG_LEVEL"},
	} {
		_, err := load(with(map[string]string{tc.name: tc.value}))
		if err == nil || !strings.Contains(err.Error(), tc.wantInError) {
			t.Errorf("%s=%q: got %v, want an error mentioning %q", tc.name, tc.value, err, tc.wantInError)
		}
	}
	if _, err := load(with(nil), "-poll-intervall", "5s"); err == nil {
		t.Error("an unknown flag was accepted")
	}
	if _, err := load(with(nil), "extra"); err == nil {
		t.Error("a stray argument was accepted")
	}
}

func TestSerialIsNotEchoedInErrors(t *testing.T) {
	_, err := load(with(map[string]string{"DEYE_LOGGER_SERIAL": "12345abc"}))
	if err == nil || strings.Contains(err.Error(), "12345") {
		t.Errorf("got %v, want an error without the value", err)
	}
}

func TestHelpIsNotASettingsError(t *testing.T) {
	if _, err := load(nil, "-help"); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("got %v, want flag.ErrHelp", err)
	}
}
