# Comms lost

The station controller stopped hearing from the touchscreen computer and switched its stations off.

## How the stand decides

Each group of six stations has its own controller (Pico A: stations 1–6, Pico B: 7–12),
connected to the touchscreen computer by USB. If a controller hears nothing for 5 seconds,
it stops every running station in its group. That way a crashed or frozen computer can't
leave motors running unwatched.

## What to check

1. **Top bar:** are **Pico A** and **Pico B** green now?
2. If one is red: check its **USB cable** at both ends and the USB hub.
3. If the screen itself froze or restarted, it will usually recover on its own within a minute.
   If not, restart the touchscreen computer (it starts the test program by itself).
4. When both badges are green again, clear the fault and restart the stations.

Cycle counts are kept on both sides and aren't lost by a comms fault.
