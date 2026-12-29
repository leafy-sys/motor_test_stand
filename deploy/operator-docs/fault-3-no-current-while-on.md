# No current while ON

The station's output was ON, but the motor drew less than the profile's **min running** current.

> [!CAUTION]
> Isolate the station from mains (site lockout procedure) before touching the motor or its wiring.

## How the stand decides

After the inrush window, an ON motor must draw at least **min running**. Less than that for
the trip delay means the motor isn't getting power or isn't connected.

## What to check

1. **Thermal protector.** These motors have a built-in thermal protector that opens when
   the motor is too hot. Feel the housing (carefully). If it's hot, let it cool. Depending on
   the motor, the protector closes again by itself or has a reset button. If it trips often,
   check that the off time isn't too short for this motor.
2. **Fuse** for that station.
3. **Wiring** to the motor: loose terminal, unplugged connector.
4. **Open winding** in the motor (motor failure: record it).
5. **SSR failed open.** If the SSR's input LED lights during ON but the motor never runs, the
   SSR may be faulty. Report it.

> [!TIP]
> A protector trip after many hours often *is* the test result. Note the cycle count in the fault box.
