# Pause, resume and end a test

Pausing keeps the test open. Ending it closes its record for good.

> [!NOTE]
> Starter draft. Replace this box with the SWI number, revision and where the official copy lives.

## Pause and resume

Use **Pause** for anything that interrupts the test without finishing it: adjusting
the side-load, an inspection, end of a shift.

- One station: open it and tap **Pause**. The motor switches off; the test stays open and keeps its count.
- Everything: **Pause all** on the **Stations** screen.
- To continue: **Resume** on the station's page (or **Start selected** on the Stations screen).

The pause and resume times are kept in the test's timeline.

> [!IMPORTANT]
> **Pause** only stops the test. It does not isolate the motor from mains. Follow the
> site lockout procedure before touching a motor or the cabinet.

## End a test

1. Open the station's page and scroll to its test.
2. Tap **End test…**.
3. Choose why:
   - **Completed**: the test ran as planned.
   - **Unit failed**: the unit under test failed (pre-selected when the station is faulted).
   - **Aborted**: stopped for another reason (wrong unit, test cancelled, stand problem).
4. Add a short **Note** if useful, e.g. what failed.
5. Tap **End test** and confirm.

The test's record is closed with its final counts. The station then needs a **new test** to run again.

> [!CAUTION]
> Ending a test can't be undone.

**Reaching the target** ends the test by itself as **Completed**: the station shows a purple **Complete**.

## A fault doesn't end the test

When a station trips, its test stays open. Someone decides what it was:

- a nuisance trip or a stand problem: fix it, **Clear fault**, **Resume** (see **Clear a fault and restart**);
- the unit failed: **End test…** → **Unit failed**.

## Correcting a typo

The test's details (TR number, unit ID, names, project, notes) can be corrected while it's open:
change them in the test panel and tap **Save details**. The change is kept in the timeline.
