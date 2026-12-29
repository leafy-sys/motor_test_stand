# Current while OFF (SSR shorted?)

Current was flowing while the station's output was OFF.

> [!CAUTION]
> **The stand may not be able to switch this motor off.** The most likely cause is a failed
> (shorted) solid-state relay: the motor can be powered even though the screen says it's stopped.
> Isolate the station from mains now, following the site lockout procedure.

## How the stand decides

Whenever the output is off (OFF phase, stopped, faulted, finished), the main and start current
must be near zero. Any current above the profile's **max off** limit trips this fault.

## What to check

1. **Is the motor turning or humming?** If yes, the SSR is conducting. Isolate the station and report it. Don't restart.
2. If the motor is still and the current reading stays above zero: possible **sensor or wiring problem**. Report it.

Clearing the fault won't help while the cause is still there: it trips again straight away.
