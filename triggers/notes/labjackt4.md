## LabJackT4 (Modbus TCP or USB)

Implements both interfaces. Pure-Go Modbus driver — no SDK or system library required.
Two links carry the same Modbus TCP frames:

- **Ethernet:** `NewLabJackT4(host)`, port 502, via `github.com/goburrow/modbus`.
- **USB (Linux only):** `NewLabJackT4USB(path)`, through usbfs ioctls as in
  the FT232H driver (`labjackt4_usb_linux.go`). `path` is
  `/dev/bus/usb/BBB/DDD`; `""` opens the first T4 `LabJackT4USBDevices()`
  finds. In a device spec, `labjackt4` with no host (or `labjackt4:usb`).

**Wiring (T4 digital lines are DIO4–DIO19 only):**
- **outputs** DIO4–DIO11 = FIO4–FIO7 (screw terminals) + EIO0–EIO3 (DB15)
- **inputs** DIO12–DIO19 = EIO4–EIO7 + CIO0–CIO3 (DB15)

`DIO0–DIO3` are **not usable**: on the T4 they are the dedicated analog inputs
AIN0–AIN3. `DIO4–DIO11` are *flexible I/O* that **power up as analog inputs**
and silently ignore digital writes until `DIO_ANALOG_ENABLE` is cleared —
`NewLabJackT4` does that at open.

```go
box, err := triggers.NewLabJackT4("192.168.1.100",
    triggers.WithT4PollInterval(5*time.Millisecond), // optional
    triggers.WithT4Timeout(1*time.Second),            // optional
    triggers.WithT4UnitID(1),                         // optional
    triggers.WithT4OutputBase(4),                     // optional, DIO of output line 0
    triggers.WithT4InputBase(12),                     // optional, DIO of input line 0
)
if err != nil { log.Fatal(err) }
defer box.Close()

box.Send(0b00000001)              // output line 0 (FIO4) HIGH
box.Pulse(0, 5*time.Millisecond)  // FIO4: HIGH for 5 ms, then LOW

_ = box.DrainInputs(ctx)
mask, rt, _ := box.WaitForInput(ctx)
```

**Internal protocol:** Modbus TCP frames, on port 502 or on the USB bulk endpoints.
Only the 32-bit DIO bitmask registers are used (2 Modbus registers each,
big-endian): FC16 (`WriteMultipleRegisters`) for output, FC3
(`ReadHoldingRegisters`) for input. Bit N of every value = DIO N.

| Register | Address | Type | Description |
|----------|---------|------|-------------|
| `DIO_STATE` | 2800 | UINT32 | level of every DIO (0 = LOW, 1 = HIGH) |
| `DIO_DIRECTION` | 2850 | UINT32 | 0 = input, 1 = output |
| `DIO_ANALOG_ENABLE` | 2880 | UINT32 | T4 only: 1 = analog, 0 = digital |
| `DIO_INHIBIT` | 2900 | UINT32 | 1 = ignore writes to that DIO |

Open sequence (order matters — `DIO_INHIBIT` filters the other three writes):
inhibit everything except the 16 owned lines → `DIO_ANALOG_ENABLE = 0` (digital)
→ `DIO_DIRECTION` = output mask → `DIO_STATE = 0` → narrow the inhibit mask to
the outputs alone, so a later `Send` cannot disturb the input lines.

The per-bank 16-bit registers (`FIO_STATE` 2500, `EIO_STATE` 2501,
`FIO_DIRECTION` **2600**, `EIO_DIRECTION` **2601** — note: *not* 2504/2505,
which do not exist and return Modbus exception 2) are unused; their upper 8
bits are inhibit bits.

### USB link

The T4 enumerates as `0cd5:0004` with one vendor-specific interface (class
255) and four 64-byte bulk endpoints. The full Modbus TCP frame, MBAP header
included, goes out on **0x01** and the reply comes back on **0x82**;
0x03/0x83 are for streaming and unused. goburrow's TCP handler is kept only as
the packager (transaction ID, unit ID, reply checks) and the USB transport
replaces its socket (`modbus.NewClient2`).

- **Late replies:** the transport discards any reply whose transaction ID is
  not the request's. A read that timed out would otherwise leave its reply
  queued, and every later read would return the previous request's answer.
- **Access:** the user needs read/write access to the node (LabJack's udev
  rule, or one for `idVendor "0cd5"`). `EBUSY` on claim means another program,
  e.g. LJM or Kipling, holds the device.
- **64-bit only**, like the FT232H code: the ioctl structures are laid out for
  a 64-bit kernel, and `openT4USB` refuses otherwise.
- **Identify the unit** with `SerialNumber()` (register 60028): the usbfs path
  changes on every replug. The device-spec opener puts it in the description.

Measured 2026-12-15 on the development desktop (Linux 7.0, x86-64, normal
priority, nothing wired to the T4), T4 serial 440024737: `Send` round trip
(write DIO_STATE and wait for the reply), n = 1000: min 74 µs, p50 81 µs,
p99 209 µs, max 269 µs. That is the host-side call duration, not the time
to the edge on the pin, which has not been measured.
