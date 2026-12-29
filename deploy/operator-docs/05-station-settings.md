# Station settings

What each setting on a station's page does, and when it can be changed.

> [!NOTE]
> Starter draft. Replace this box with the SWI number, revision and where the official copy lives.

![Station settings](images/station.png)

| Setting | What it does | Change it |
|---|---|---|
| **In use** | The station has a unit installed and takes part in tests | Only with no test open |
| **Motor profile** | The current limits that trip the station, per motor type | While paused |
| **On time / Off time** | Seconds ON, seconds OFF, per cycle | Any time, takes effect at once |
| **Target cycles** | The test ends as Completed after this many cycles. **0** = no limit | Any time |

Tap **Save settings** after a change. A change during a test is written into that test's
timeline, so the results show when it happened.

Profiles (the limits themselves) are on the **Motor profiles** screen. Changing a profile
changes it for every station that uses it, at once, and is noted in every open test that uses it.
