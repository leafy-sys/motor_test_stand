# Clear a fault and restart

What to do when a station's tile turns red.

> [!NOTE]
> Starter draft. Replace this box with the SWI number, revision and where the official copy lives.

When a station trips, its output switches off at once and it stays off until someone
clears the fault. The test stays open and keeps its cycle count.

## Steps

1. Tap the red tile. The fault box says what tripped, when, at which cycle, and the
   currents at that moment.
2. Tap **What to check →** for that fault and follow it. Fix the cause first.
3. Decide:
   - **The unit failed**: don't clear. Scroll to the test, **End test…** → **Unit failed**.
     Add a note on what failed.
   - **Anything else** (nuisance trip, wiring, stand problem now fixed): tap **Clear fault**,
     then **Resume**. Counting continues from where it stopped.

> [!WARNING]
> If the same fault comes back right after a restart, don't keep clearing it.
> Leave the station paused and report it.

Every fault is kept with the test and shows in **Results** and in the faults CSV.
