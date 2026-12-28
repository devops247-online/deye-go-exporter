# How it works

```mermaid
flowchart LR
    inverter[Inverter] --- logger[Solarman logger :8899]
    logger --> solarman
    solarman --> deye
    deye --> poller
    poller -->|latest state| metrics
    metrics --> prometheus[Prometheus]
```

| Package | Does |
|---|---|
| `internal/modbus` | encodes and decodes function 0x03, the only one there is |
| `internal/solarman` | Solarman V5 framing, one TCP connection, reconnecting |
| `internal/deye` | what the registers mean: identity, blocks, scales, plausible ranges |
| `internal/poller` | the loop, backoff, lifetime counters; keeps the latest state |
| `internal/metrics` | turns the state into metrics on each scrape; health endpoints |
| `internal/config` | flags and environment variables |
| `internal/transporttest` | checks that every transport has to pass, and a fake device |

## One poll

1. After a start or a failure, read the identity: device type, rating, firmware. An unsupported
   model ends the process. An answer that makes no sense is retried, since a restarting inverter
   gives such answers.
2. Read the measurements in two requests, then the power unit once more. If anything fails, or the
   unit changed in between, the whole poll is discarded.
3. Decode, drop implausible values, hold back doubtful counters.
4. Publish the result as a new, immutable state. A scrape only reads the latest state, so it never
   waits for the inverter.
5. Every 5 minutes, read identity and settings as well. A failure there does not affect the
   measurements.

A failed poll is retried after about 2 seconds, then with growing pauses of up to a minute.

## Rules worth keeping

- **Read only.** No other Modbus function may be added. A write can change how a real battery is
  charged.
- **One client.** The poller owns the only connection. Nothing else reads the inverter.
- **Never guess the scale.** Register 54 gives the step of the power readings, 1 W or 10 W, and a
  firmware update can change it. It is read in every poll.
- **Leave out rather than mislead.** A missing series is visible in a graph; a wrong value stays in
  the history.
- **An outage is normal.** Zero grid voltage is a reading.
- **No serial numbers** in logs, errors or `-probe` output.

## Adding a transport

1. Write a package with a `ReadHolding` and a `Close` method, see `RegisterReader` in
   `internal/deye`. Build requests with `internal/modbus`.
2. Run `transporttest.Run` against it. It covers fragments, late replies, timeouts, disconnects and
   cancellation.
3. Add a case to `newReader` in `main.go` and to `parseTransport` in `internal/config`.

Decoding, polling and metrics do not change.

## Adding a model

1. Write a profile next to `internal/deye/profile_single_phase.go`.
2. Select it in `SelectProfile` by device type and rating.
3. Compare every value with the inverter's screen: registers of another model read without an error.
4. Describe new metrics in [metrics.md](metrics.md); a test checks that none is missing.
