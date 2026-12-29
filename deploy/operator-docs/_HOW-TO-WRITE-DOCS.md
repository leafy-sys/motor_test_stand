# Writing docs for the stand's Docs tab

Files whose name starts with `_` (like this one) are not shown on the stand.

## Getting docs onto the stand

1. Keep the master copy in a folder named **`motor-stand-docs`** (on your PC, a share, or the stick itself).
2. Copy that folder to the top level of a USB stick.
3. At the stand: **Docs** → **Update docs from a USB stick** → **Load docs from this stick** → OK.

The stick's folder **replaces** everything in the Docs tab: a file you delete from
the folder disappears from the stand too. If loading fails halfway, the old docs stay.
Other PCs on the network can read the docs but can't load new ones.

## File names

| File name | Shows up as |
|---|---|
| `01-start-a-test.md` | under **How to**, sorted by name, so the number sets the order |
| `06-daily-checks.pdf` | a PDF, title from the name: "Daily checks" |
| `fault-3-no-current-while-on.md` | under **Faults: what to check**, and linked from the fault box when station trips with fault 3 |
| `images/...` | pictures used by the docs |
| `_anything.md` | not shown |

Fault numbers:

| # | Fault |
|---|---|
| 1 | Inrush too high |
| 2 | Running current too high |
| 3 | No current while ON |
| 4 | Start switch stuck closed |
| 5 | Current while OFF (SSR shorted?) |
| 6 | Comms lost |
| 7 | Sensor (ADC) error |
| 8 | Controller reset while running |

## Markdown in 2 minutes

Markdown is plain text. Any text editor works (Notepad, VS Code, Obsidian, Typora).

```
# Title of the doc            ← first line: becomes the title in the list
One sentence on what this is for.   ← shown under the title in the list

## Section heading

1. Numbered step. Steps get big round numbers on the screen.
2. **Bold** for buttons and labels on the screen, e.g. tap **Start**.
   1. Indent 3 spaces for sub-steps.

- Bullet point

| Column | Column |
|---|---|
| table  | cell   |

![What the picture shows](images/my-photo.jpg)

> [!CAUTION]
> Red box: danger to people. Isolate from mains first.

> [!WARNING]
> Orange box: could damage equipment or ruin a test.

> [!IMPORTANT]
> Purple box: easy to miss, matters.

> [!NOTE]
> Blue box: background information.
```

## Tips

- Photos: landscape, cropped to what matters, under ~1 MB each (resize phone photos).
  They're shown at most screen-width on the 10" screen.
- PDFs work, but Markdown reads better on the touchscreen (bigger text, no zooming).
- Put the official SWI number and revision near the top, so nobody mistakes an old
  convenience copy for the controlled one.
- Raw HTML in a Markdown file is ignored.
