# Find and export results

Search past and running tests, look at one in detail, and save the data as spreadsheet files.

> [!NOTE]
> Starter draft. Replace this box with the SWI number, revision and where the official copy lives.

## Find tests

1. Tap **Results** in the top bar.
2. Fill in any search fields: TR number, unit ID, project, engineer, technician, test ID,
   station, status, or a date range. Part of a value is enough: `1234` finds `TR-1234-A`.
3. Tap **Search**. The newest tests come first. Tap a row to open that test.

![Results screen](images/results.png)

## One test

The test page shows its details, the settings and limits it was set up with, its timeline
(start, pauses, setting changes, faults, end), every fault, and two charts:

- **Running current**: the main-winding current of every cycle after start-up (band = lowest
  to highest, line = average), the start-winding current, and the profile's limits as dashed
  red lines. A slow rise over the test is a motor getting worse.
- **Inrush**: the highest current at each start.

![Test page](images/test.png)

## Export

| File | One row per | Contains |
|---|---|---|
| tests.csv | test | test ID, station, TR, unit, project, people, status, dates, cycles, on hours, faults |
| faults.csv | trip | test ID, time, cycle, which fault, phase, main and start current |
| cycles.csv | cycle | test ID, cycle, time, average / lowest / highest running current, inrush peak, start-winding current |

The downloads contain **the tests the search found** (all tests if the search is empty).
On a test's page the downloads are for that test only, plus its timeline.

**At the stand:** plug a USB stick into the stand's USB hub; under **Save to USB stick** tap
**Save results here** and wait for the green **Saved to …** message. Then remove the stick.

**From an office PC:** open the stand's address in a browser, go to **Results** and use the
download buttons. Other PCs can search and download, but can't change anything on the stand.
