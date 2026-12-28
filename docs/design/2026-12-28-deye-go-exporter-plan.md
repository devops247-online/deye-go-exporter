# deye-go-exporter: implementation plan

**Goal:** a read-only Prometheus exporter for a single-phase Deye hybrid inverter behind
a Solarman V5 logger, ready to accept a Modbus TCP transport later.

**Architecture:** a transport reads holding registers, `deye` turns them into samples, a
single poll loop publishes immutable state, and a collector renders that state on scrape.

**Tech stack:** Go 1.27, `prometheus/client_golang`, otherwise the standard library.

**Spec:** [2026-12-28-deye-go-exporter-design.md](2026-12-28-deye-go-exporter-design.md).
Register addresses, scales, metric names and defaults live there and are not repeated.

## Global constraints

- Module `github.com/devops247-online/deye-go-exporter`; `CGO_ENABLED=0`; MIT.
- Modbus function 0x03 only. No other function code may appear in non-test code.
- No code copied from the unlicensed reference exporter.
- No real address, serial or password in the repository or in log output. Tests use
  `192.0.2.0/24` and serial `1234567890`.
- Actions pinned by commit SHA, images by tag and digest, tools by exact version.
- Dependencies, direct and transitive (`go get -u ./... && go mod tidy`), the Go toolchain,
  actions, tools and images are at their latest stable release when added, and are checked
  again before v0.1.0. No rc or beta.
- No known vulnerability with an available fix may remain: `govulncheck`, `grype`, `trivy`
  and `osv-scanner` on the module, `trivy` on the built image. One without a fix is reported
  to the owner, not silenced. Dependabot keeps this true after the release.
- English comments; commit messages of at most two lines. No push without an explicit order.
- Every task: failing test first, `go vet ./...` and `go test -race ./...` clean, one commit.

## Review focus

Conditions the design implies but does not spell out. Each has a named test below.

1. The logger answers with a valid V5 frame that carries no Modbus reply (inverter off or
   busy): an error, never a panic. Task 2.
2. Lifetime counters read 0 while the inverter restarts: not a counter reset. Task 5.
3. Register 54 changes from 1 to 10 between polls: no tenfold step in power. Task 4.
4. Grid voltage reads 0 V during an outage: published, not dropped. Task 4.
5. The device type reads 0 or garbage after a reconnect: retry, do not exit. Task 5.

## Tasks

### Task 1: module and `internal/modbus`

Files: `go.mod`, `LICENSE`, `.gitignore`, `.golangci.yml`, `Makefile` (from `vth`, renamed);
`internal/modbus/modbus.go`, `modbus_test.go`.

Produces:

```go
const MaxRegisters = 125
func ReadRequest(start, count uint16) ([]byte, error)          // 5-byte PDU
func ParseReadReply(pdu []byte, count uint16) ([]uint16, error)
type ExceptionError struct{ Code byte }                         // Error() names the code
```

- [ ] `TestReadRequest`: `(150, 42)` gives `03 00 96 00 2A`; count 0, count 126 and
  a range past 65535 are errors.
- [ ] `TestParseReadReply`: `03 04 00 01 FF FE` with count 2 gives `[1, 65534]`; a wrong
  function, wrong byte count, truncated and empty PDU are errors; `83 02` is an
  `ExceptionError{2}` through `errors.As`.
- [ ] Add `scripts/security-scan.sh` from `vth` with its tools at their latest versions.
- [ ] Implement, commit `feat(modbus): add read-only PDU codec`.

### Task 2: `internal/solarman`

Files: `internal/solarman/frame.go`, `client.go`, tests; `internal/transporttest/transporttest.go`.

Consumes Task 1. Produces:

```go
type Config struct { Addr string; Serial uint32; Unit byte; Timeout time.Duration }
func New(cfg Config) *Client
func (c *Client) ReadHolding(ctx context.Context, start, count uint16) ([]uint16, error)
func (c *Client) Close() error
```

Frame: `A5`, payload length u16, control u16, sequence u16, serial u32 (all little endian),
payload, checksum, `15`. The checksum is the byte sum of everything between the start
marker and itself. Request control 0x4510, payload = `02` + 14 zero bytes + RTU frame.
Reply control 0x1510, payload = 14 header bytes + RTU frame. The reply echoes only the low
byte of the request sequence. RTU CRC is Modbus CRC16, low byte first.

- [ ] `TestCRC`: `01 03 00 00 00 01` gives bytes `84 0A`.
- [ ] `TestFrameRoundTrip`, `TestFrameRejects`: bad checksum, end marker, serial, length
  above 1024.
- [ ] `transporttest.Run(t, newServer)`: the shared suite. A transport supplies a fake
  server whose replies are scripted. Cases: read, fragmented reply, late reply to an earlier
  request, exception, corrupt reply, disconnect then recovery on the next call, timeout,
  context cancelled during a read returns within 100 ms.
- [ ] Solarman-only tests: heartbeat (0x4710) and foreign sequence are skipped;
  `TestReplyWithoutModbusPayload` (payloads of 0, 14 and 16 bytes) is an error; the fake
  logger fails the test on any function other than 0x03.
- [ ] Implement. Cancellation uses `context.AfterFunc` to set a past deadline. Every
  error except `ExceptionError` closes the connection. Errors never contain the serial.
- [ ] Commit `feat(solarman): add read-only V5 client`.

### Task 3: `internal/config`

Produces `func Load(args []string, getenv func(string) string) (Config, error)` with one
field per variable in the design, plus `Probe bool` (flag `-probe` only).

- [ ] Tests: defaults; flag beats environment; `DEYE_ADDR` gets port 8899 when it has none,
  IPv6 included; missing address or serial, unknown transport, and stale-after not above
  the poll interval are errors naming the variable; `modbus-tcp` says it is not supported yet.
- [ ] Implement, commit `feat(config): add environment and flag configuration`.

### Task 4: `internal/deye`

Files: `reader.go`, `field.go`, `decode.go`, `identity.go`, `profile_single_phase.go`, tests.

Produces:

```go
type RegisterReader interface {
    ReadHolding(ctx context.Context, start, count uint16) ([]uint16, error)
    Close() error
}
type Registers map[uint16]uint16
type Block struct{ Start, Count uint16 }
type Label struct{ Name, Value string }
type Field struct {
    Name, Help string; Counter bool; Labels []Label
    Regs []uint16            // low word first
    Signed bool; Mask uint16; HHMM bool
    Offset, Scale float64
    ScaleUnit10 float64      // used when register 54 reads 10; 0 = Scale always applies
    Min, Max float64         // plausible range, inclusive
}
type Sample struct{ Field *Field; Value float64 }
type Group struct{ Blocks []Block; Fields []Field }
func (g *Group) Read(ctx context.Context, r RegisterReader) (Registers, error)
func (g *Group) Decode(regs Registers) (ok []Sample, invalid []*Field, err error)
type Profile struct{ Name string; Fast, Slow Group }
type Identity struct{ DeviceType uint16; RatedWatts float64; Firmware map[string]string }
func ReadIdentity(ctx context.Context, r RegisterReader) (Identity, error)
func SelectProfile(id Identity) (*Profile, error)
var ErrNotReady error                    // type 0 or implausible rating: retry
type UnsupportedError struct{ Identity } // recognised but unsupported: fatal
```

- [ ] Catalog tests: every field's registers lie inside its group's blocks; series are
  unique; one name has one label set, one kind and one help text; counters end in `_total`.
- [ ] `TestDecodeFast` with a full synthetic register set: expected value of every fast
  series, including negative battery power, the 78/80 split counter and PV3.
- [ ] `TestUnitRegister`: the same raw values with register 54 at 1, 0, 10; 7 is an error.
  Only 167, 169, 170, 178 and 191 change.
- [ ] `TestZeroGridIsValid`: 0 V and 0 Hz are published. `TestImplausibleDropped`: SOC 250
  lands in `invalid`, the rest in `ok`.
- [ ] `TestDecodeSlow`: 2300 becomes 82800 s, 0 becomes 0; SOC uses the low byte; grid
  charge uses bit 0.
- [ ] `TestSelectProfile`: 3 and 0x300 at 8 kW pass; 12 kW and type 6 are
  `UnsupportedError`; type 0 is `ErrNotReady`.
- [ ] Implement, commit `feat(deye): add single-phase register profile`.

### Task 5: `internal/poller`

Produces:

```go
type State struct {                       // immutable once published
    Identity *deye.Identity
    Fast, Slow []deye.Sample
    FastAt, SlowAt time.Time
}
type Observer interface { PollDone(d time.Duration, err error); InvalidValue(field string) }
type Config struct{ Interval, SlowInterval, MaxBackoff time.Duration }
func New(cfg Config, r deye.RegisterReader, o Observer, log *slog.Logger) *Poller
func (p *Poller) Run(ctx context.Context) error   // nil on cancel; UnsupportedError otherwise
func (p *Poller) State() State
```

All tests use `testing/synctest` and a scripted fake reader.

- [ ] Identity comes first; an unreachable reader is retried with backoff up to 60 s, jitter
  included, and the loop recovers.
- [ ] Failure of either fast block keeps the previous state and reports an error.
- [ ] A slow-group failure leaves the fast data and the poll result alone.
- [ ] Identity is read again after a failed poll before new values are published; type 0 at
  that point retries, `UnsupportedError` ends `Run`; a firmware change is logged once.
- [ ] `TestCounterDoesNotGoBack`: a lifetime counter below its last value is dropped and
  counted as invalid, then accepted after 30 consecutive lower readings.
- [ ] Cancelling the context ends `Run` during a read, a backoff and an idle wait.
- [ ] Implement, commit `feat(poller): add poll loop with backoff`.

### Task 6: `internal/metrics`, HTTP and `main.go`

Produces `metrics.New(state func() poller.State, staleAfter time.Duration, build BuildInfo)`,
which is a `prometheus.Collector` and a `poller.Observer`, and `metrics.Handler(...)` serving
`/metrics`, `/healthz`, `/readyz`.

- [ ] Golden test of the full `/metrics` text for one state.
- [ ] Stale fast data: no inverter series, `deye_up 0`, slow series still present until
  15 min; before the first poll `/metrics` is 200 and `/readyz` is 503.
- [ ] `/healthz` stays 200 with no data.
- [ ] End-to-end: `run(ctx, args, getenv, stdout)` against the fake logger, scrape, stop the
  logger, see `deye_up 0`, restart it, see recovery, cancel, clean exit.
- [ ] `-probe`: connect once, print identity, raw registers 0-23, 54-114, 150-192 and the
  decoded samples, then exit. Registers 3-7 (inverter serial) are masked.
- [ ] Commit `feat: serve metrics and wire the exporter`.

### Task 7: first live check (stage 1 and 2 of the design)

- [ ] Record the reference exporter's values, `docker stop deye-exporter`, run `-probe`,
  run the exporter for 10 minutes, compare with the design's tolerances, then
  `docker start deye-exporter`. Address and serial come from the shell environment only.
- [ ] Write `docs/migration.md` (old metric to new) and `README.md`; commit.

### Task 8: PV3 in daylight (stage 3)

- [ ] With sun on the panels run `-probe`; the owner reads the inverter screen at the same
  time. PV3 voltage within 2 %, power within 10 %. If PV3 reads 0 while the screen shows
  power, stop and revise the PV part of the design with the owner.

### Task 9: image, CI and release files

- [ ] `Dockerfile` (cross-compile, `scratch`, user 65532, base pinned by digest),
  `.goreleaser.yaml` (archives only), `.svu.yml`.
- [ ] `.github/workflows/ci.yml`, `cut-release.yml`, `release.yml` from `vth` without Homebrew,
  plus an image scan and an image job (`packages: write`, linux/amd64 and linux/arm64, provenance);
  `.github/dependabot.yml`.
- [ ] `docker build` and `goreleaser release --snapshot --clean` succeed locally; the image
  answers `/healthz`; commit.

### Task 10: sample stack (stage 4)

- [ ] `deploy/`: compose file, Prometheus scrape config, Grafana data source, dashboard
  (power flow, PV by string, battery, grid, energy, exporter health) and the three alerts.
- [ ] Check with a fake logger: the dashboard fills; 0 V, SOC 15 % and a stopped logger each
  fire their alert; commit.
- [ ] Owner acceptance: unplug the logger and watch recovery; 24-hour run without a hang.

GitHub repository, push and v0.1.0 follow only on the owner's explicit order.
