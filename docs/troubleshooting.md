# Troubleshooting

Start with the log and with `-probe`, which reads the inverter once and shows every register:

```sh
docker logs deye-go-exporter
docker run --rm -e DEYE_ADDR=... -e DEYE_LOGGER_SERIAL=... ghcr.io/devops247-online/deye-go-exporter:<version> -probe
```

Stop the running exporter before you use `-probe`: the logger should have one client at a time.

## `deye_up` is 0

The exporter keeps trying, first after a few seconds and then about once a minute. The reason is in
the log, in the message `reading the inverter failed`.

| Error | Likely cause |
|---|---|
| `connection refused`, `no route to host`, `i/o timeout` while connecting | wrong address, the logger is off or on another network. Give it a fixed address in your router |
| `the logger has another serial number` | `DEYE_LOGGER_SERIAL` is wrong; often it is the inverter's number instead of the logger's |
| `i/o timeout` while reading | wrong logger serial number, or another program is talking to the logger |
| `no answer from the inverter` | the logger works, the inverter does not answer it: check that it is on, and `DEYE_MODBUS_ID` |
| `EOF`, `connection reset` now and then | another client on port 8899 |
| `the inverter does not identify itself` | it is restarting; if this stays, the model is unknown to the exporter |
| `unsupported inverter` | the model is known, but its registers are different. The exporter stops |

During an outage the exporter works only if the logger, the router and its own host still have power.

## Some series are missing

| Series | Reason |
|---|---|
| everything except `deye_up` and the exporter's own metrics | see above |
| a `*_kwh_total` right after a start or an inverter restart | a doubtful value is held back for 5 minutes, see [Metrics](metrics.md#values-that-are-left-out) |
| `deye_grid_ct_power_watts{ct="external"}` | the inverter warns that its external meter does not answer |
| `deye_bms_*_voltage_limit_volts` | the BMS reports no limit |
| settings and Time of Use | the settings could not be read for 15 minutes; the log says why |
| any other | the value was implausible; see `deye_invalid_values_total` |

## Values look wrong

Compare with the inverter's screen, and check that voltage times current is close to power:

```promql
deye_battery_voltage_volts * deye_battery_current_amperes - deye_battery_power_watts
```

- **Ten times too high or too low** after a firmware update: a register scale has changed. Please
  report it with the `-probe` output and the versions in `deye_firmware_info`.
- **The parts do not add up to the watt.** Solar + grid + battery and house load differ by the
  inverter's own consumption and by conversion losses, often more than 100 W. The dashboard shows
  the difference as "Inverter losses", in watts and as a share of all incoming power.
- **`*_today_kwh` restarts at an odd time.** The inverter's clock is off.

## Reporting a problem

Include the `-probe` output, the exporter version (`-version`), the inverter model and what its
screen shows. `-probe` hides the inverter's serial number. Remove your logger's serial number and
your addresses from anything else.
