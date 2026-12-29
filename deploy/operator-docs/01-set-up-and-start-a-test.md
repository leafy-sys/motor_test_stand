# Set up and start a test

Give a station a new test (TR number, unit ID, who is responsible) and start it cycling.

> [!NOTE]
> Starter draft. Replace this box with the SWI number, revision and where the official copy lives.

Every test gets its own **test ID** (like `MTS-2027-0012`) and its own record in **Results**.
A station only runs while it has a test open.

![Stations screen](images/overview.png)

## Before you start

- The unit is mounted and side-loaded for this test.
- The top bar shows **Pico A** and **Pico B** in green. A red badge means that
  group of stations can't run: see **Comms lost**.
- If the station still has an old test open, end it first: see **Pause, resume and end a test**.

## Set up the test

1. On **Stations**, tap the station's tile. Its page opens.
2. Check **Settings** on the right: **motor profile**, **on time**, **off time** and **target cycles**.
   Tap **Save settings** if you changed anything. These are saved with the test.
3. In **New test**, fill in:
   - **TR number**, **Unit ID**, **Engineer**, **Technician** (required)
   - **Project** and **Notes** (optional)

   Tap a field and the on-screen keyboard opens. **Next** moves to the next field, **Done** closes it.
   Names used before are offered as you type: pick them, so searches find every test by that person.
4. Same TR and people as the last unit on this station? Tap **Same as last test** and only type the new unit ID.
5. Tap **Create test**. The station shows **Ready** and its counts start from zero.

![New test form](images/new-test.png)

## Start

- One station: tap **Start** on its page.
- Several at once: on **Stations**, tap the small box in the corner of each tile, then
  **Start selected** and confirm. They switch on one second apart, so their inrush
  currents don't add up. Stations without a test are skipped.

Watch the first few cycles. During **ON**, the main current should be steady and the
start-winding current should drop to about zero shortly after switch-on.
