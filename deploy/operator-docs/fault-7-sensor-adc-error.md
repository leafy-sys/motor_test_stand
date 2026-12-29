# Sensor (ADC) error

The station controller couldn't read the current sensors, so it stopped the station.

## How the stand decides

Without current readings the stand can't protect the motor. A single glitch is ignored,
but if readings keep failing for a short time (at least 0.2 s), the station stops.

## What to check

This is usually a wiring or electronics problem inside the controller box, not a motor problem.

1. If **several stations in the same group** (1–6 or 7–12) show it, the controller box or its cable is the likely cause.
2. Clear the fault and try once more.
3. If it comes back, leave the stations stopped and report it.
