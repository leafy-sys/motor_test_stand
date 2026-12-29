# Controller reset while running

The station controller restarted in the middle of a test.

## How the stand decides

A controller restarts after a power dip, a USB cable problem or an internal watchdog reset.
After a restart every output stays off until the stand is set up again, so the motor is safe.
The touchscreen sees the running station come back stopped and records this fault, so the
interruption isn't missed in the results.

## What to check

1. **USB cable** of that controller (Pico A: stations 1–6, Pico B: 7–12) at both ends.
2. Did the stand lose power, or was a cable bumped?
3. Clear the fault and restart. The cycle count continues.
4. If it happens again without an obvious cause, report it with the time from the fault box.
