# Inrush too high

The main-winding current at switch-on was higher than the motor profile allows.

> [!CAUTION]
> Isolate the station from mains (site lockout procedure) before touching the motor, its wiring or the side-load.

## How the stand decides

During the first part of each ON phase (the profile's *inrush window*) a motor normally
draws several times its running current. If the main current goes above the profile's
**max inrush** in that window, the station trips **at once**, with no delay: a locked
rotor shouldn't be given extra time.

## What to check

1. **Locked or dragging rotor.** With the station isolated, turn the shaft by hand. It should turn freely.
2. **Side-load.** Is the pneumatic side-load higher than this test calls for? Check the regulator setting.
3. **Wrong profile.** Is the station's motor profile the right one for this motor type?
4. **Many trips at once on different stations** point at a profile limit set too low, not at the motors.

Then clear the fault and restart (see **Clear a fault and restart**).
