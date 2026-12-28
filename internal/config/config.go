// Package config reads the exporter settings from flags and DEYE_* variables.
package config

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// TransportSolarman reaches the inverter through a Solarman V5 logger.
const TransportSolarman = "solarman"

const minPollInterval = time.Second

// Config holds validated settings.
type Config struct {
	Transport    string
	Addr         string // host:port
	LoggerSerial uint32
	ModbusID     byte
	PollInterval time.Duration
	StaleAfter   time.Duration
	ListenAddr   string
	LogLevel     slog.Level
	Probe        bool // print one reading and exit
	Version      bool // print the version and exit; nothing else is set
}

type setting struct{ flag, env, fallback, usage string }

var settings = []setting{
	{"transport", "DEYE_TRANSPORT", TransportSolarman, "how to reach the inverter"},
	{"addr", "DEYE_ADDR", "", "logger address, host[:port] (required)"},
	{"logger-serial", "DEYE_LOGGER_SERIAL", "", "serial number of the logger, not of the inverter (required)"},
	{"modbus-id", "DEYE_MODBUS_ID", "1", "Modbus ID of the inverter"},
	{"poll-interval", "DEYE_POLL_INTERVAL", "10s", "time between readings"},
	{"stale-after", "DEYE_STALE_AFTER", "30s", "age at which readings are no longer published"},
	{"listen-addr", "DEYE_LISTEN_ADDR", ":9105", "HTTP listen address"},
	{"log-level", "DEYE_LOG_LEVEL", "info", "debug, info, warn or error"},
}

// Load merges flags, environment and defaults, in that order of precedence.
func Load(args []string, getenv func(string) string) (Config, error) {
	var output bytes.Buffer
	flags := flag.NewFlagSet("deye-go-exporter", flag.ContinueOnError)
	flags.SetOutput(&output)
	fromFlags := defineSettings(flags)
	probe := flags.Bool("probe", false, "read the inverter once, print registers and values, exit")
	version := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = output.WriteTo(os.Stderr)
		}
		return Config{}, err
	}
	if flags.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *version {
		return Config{Version: true}, nil
	}

	values := make(map[string]string, len(settings))
	for _, s := range settings {
		values[s.env] = cmp.Or(*fromFlags[s.env], getenv(s.env), s.fallback)
	}
	cfg, err := parse(values)
	cfg.Probe = *probe
	return cfg, err
}

// defineSettings adds a flag for every setting and returns their values by variable name.
func defineSettings(flags *flag.FlagSet) map[string]*string {
	values := make(map[string]*string, len(settings))
	for _, s := range settings {
		usage := s.usage + "; env " + s.env
		if s.fallback != "" {
			usage += ", default " + s.fallback
		}
		values[s.env] = flags.String(s.flag, "", usage)
	}
	return values
}

func parse(values map[string]string) (Config, error) {
	cfg := Config{ListenAddr: values["DEYE_LISTEN_ADDR"]}
	for _, step := range []func(*Config, map[string]string) error{
		parseTransport, parseModbusID, parseTimes, parseLogLevel,
	} {
		if err := step(&cfg, values); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// parseTransport reads the transport and the settings that depend on it.
func parseTransport(cfg *Config, values map[string]string) error {
	cfg.Transport = values["DEYE_TRANSPORT"]
	switch cfg.Transport {
	case TransportSolarman:
		if err := parseAddr(cfg, values, "8899"); err != nil {
			return err
		}
		return parseLoggerSerial(cfg, values)
	case "modbus-tcp":
		return errors.New("DEYE_TRANSPORT: modbus-tcp is not supported yet, use solarman")
	default:
		return fmt.Errorf("DEYE_TRANSPORT: unknown transport %q, use solarman", cfg.Transport)
	}
}

func parseAddr(cfg *Config, values map[string]string, defaultPort string) error {
	addr, err := withPort(values["DEYE_ADDR"], defaultPort)
	if err != nil {
		return fmt.Errorf("DEYE_ADDR: %w", err)
	}
	cfg.Addr = addr
	return nil
}

func parseLoggerSerial(cfg *Config, values map[string]string) error {
	// The parse error would repeat the serial, so it is left out.
	serial, err := strconv.ParseUint(values["DEYE_LOGGER_SERIAL"], 10, 32)
	if err != nil || serial == 0 {
		return errors.New("DEYE_LOGGER_SERIAL: set it to the serial number of the logger, digits only")
	}
	cfg.LoggerSerial = uint32(serial)
	return nil
}

func parseModbusID(cfg *Config, values map[string]string) error {
	id, err := strconv.ParseUint(values["DEYE_MODBUS_ID"], 10, 8)
	if err != nil || id < 1 || id > 247 {
		return fmt.Errorf("DEYE_MODBUS_ID: %q is not a number from 1 to 247", values["DEYE_MODBUS_ID"])
	}
	cfg.ModbusID = byte(id)
	return nil
}

func parseTimes(cfg *Config, values map[string]string) (err error) {
	if cfg.PollInterval, err = time.ParseDuration(values["DEYE_POLL_INTERVAL"]); err != nil {
		return fmt.Errorf("DEYE_POLL_INTERVAL: %w", err)
	}
	if cfg.PollInterval < minPollInterval {
		return fmt.Errorf("DEYE_POLL_INTERVAL: %s is below the minimum of %s", cfg.PollInterval, minPollInterval)
	}
	if cfg.StaleAfter, err = time.ParseDuration(values["DEYE_STALE_AFTER"]); err != nil {
		return fmt.Errorf("DEYE_STALE_AFTER: %w", err)
	}
	if cfg.StaleAfter <= cfg.PollInterval {
		return fmt.Errorf("DEYE_STALE_AFTER: %s must exceed the poll interval of %s", cfg.StaleAfter, cfg.PollInterval)
	}
	return nil
}

func parseLogLevel(cfg *Config, values map[string]string) error {
	if err := cfg.LogLevel.UnmarshalText([]byte(values["DEYE_LOG_LEVEL"])); err != nil {
		return fmt.Errorf("DEYE_LOG_LEVEL: %w", err)
	}
	return nil
}

func withPort(addr, defaultPort string) (string, error) {
	if addr == "" {
		return "", errors.New("set it to the address of the logger")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = strings.Trim(addr, "[]"), defaultPort
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 || host == "" {
		return "", fmt.Errorf("%q is not host[:port]", addr)
	}
	return net.JoinHostPort(host, port), nil
}
