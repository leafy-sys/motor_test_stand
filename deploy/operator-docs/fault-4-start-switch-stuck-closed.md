# Start switch stuck closed

The start winding kept drawing current after the motor should have been up to speed.

> [!CAUTION]
> Isolate the station from mains (site lockout procedure) before touching the motor.

## How the stand decides

These motors start on a start winding that a centrifugal switch disconnects once the motor
reaches speed. After the profile's *start-switch window*, the start-winding current must be
near zero. If it isn't, the start winding is still connected, and it overheats quickly.

## What to check

1. **Motor not reaching speed:** side-load too high, rotor dragging, bearings.
2. **Centrifugal switch welded or stuck:** a motor failure. Record the cycle count from the fault box.
3. **Wrong profile:** start-switch window too short for this motor type.
