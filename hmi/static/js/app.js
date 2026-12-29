// The only hand-written JavaScript. Everything else is HTMX attributes.

// − / + buttons next to number inputs (the touchscreen has no keyboard).
// One listener on the document handles every stepper ("event delegation"),
// so it also works for buttons HTMX adds later.
document.addEventListener("click", (e) => {
  const btn = e.target.closest("[data-step]");
  if (!btn) return;
  const input = btn.parentElement.querySelector("input");
  const step = Number(btn.dataset.step);
  const min = input.min === "" ? -Infinity : Number(input.min);
  input.value = Math.max(min, (Number(input.value) || 0) + step);
});

// ---- Tile selection (overview) ----
// The selection lives in the browser, not on the server: it's one
// operator's pointing, not stand state. sessionStorage keeps it while
// moving between pages in this tab. The board is replaced every second,
// so after each swap the "selected" classes are put back (applySelection).

const KEY = "selectedStations";

function selectedIds() {
  return JSON.parse(sessionStorage.getItem(KEY) || "[]");
}

function setSelected(ids) {
  sessionStorage.setItem(KEY, JSON.stringify([...new Set(ids)].sort((a, b) => a - b)));
  applySelection();
}

function clearSelection() {
  setSelected([]);
}

function selectAllStations() {
  const ids = [...document.querySelectorAll("[data-select]")].map((b) => Number(b.dataset.select));
  setSelected(ids);
}

function applySelection() {
  const ids = new Set(selectedIds());
  document.querySelectorAll(".tile[data-station]").forEach((t) => {
    t.classList.toggle("selected", ids.has(Number(t.dataset.station)));
  });
  const btn = document.getElementById("start-selected");
  if (btn) {
    btn.disabled = ids.size === 0;
    btn.textContent = ids.size ? `Start selected (${ids.size})` : "Start selected";
  }
}

document.addEventListener("click", (e) => {
  const box = e.target.closest("[data-select]");
  if (!box) return;
  e.preventDefault(); // don't follow the tile link underneath
  const id = Number(box.dataset.select);
  const ids = selectedIds();
  setSelected(ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]);
});

// htmx:afterSettle fires after every swap, including the 1 s board poll.
document.addEventListener("htmx:afterSettle", applySelection);
document.addEventListener("DOMContentLoaded", applySelection);

// ---- Messages from the server ----
// A response header `HX-Trigger: {"flash": "text"}` fires a "flash" event;
// show its text in the #flash box for a few seconds.
document.addEventListener("flash", (e) => {
  const box = document.getElementById("flash");
  if (!box) return;
  const div = document.createElement("div");
  div.className = "flash flash-info";
  div.textContent = e.detail.value; // textContent: never interpreted as HTML
  box.replaceChildren(div);
  setTimeout(() => div.remove(), 6000);
});

// ---- Don't swap a polled panel out from under a finger ----
// The board and the station status replace themselves every second. A
// click only fires if the element under the finger at release is the one
// that was pressed, so a refresh landing mid-tap swallowed the tap
// (Stop / Clear fault had to be pressed twice). While a pointer is down,
// and briefly after it's released (touch fires the click a little after
// pointerup), poll responses are dropped. The next poll, a second later,
// brings the panel up to date. Button responses (POSTs) always swap.
let pointerIsDown = false;
let holdUntil = 0;
const HOLD_AFTER_RELEASE_MS = 400;

document.addEventListener("pointerdown", () => (pointerIsDown = true), true);
for (const t of ["pointerup", "pointercancel"]) {
  document.addEventListener(t, () => {
    pointerIsDown = false;
    holdUntil = performance.now() + HOLD_AFTER_RELEASE_MS;
  }, true);
}

function isPoll(e) {
  const trig = e.detail.elt?.getAttribute?.("hx-trigger") || "";
  return e.detail.requestConfig?.verb === "get" && trig.includes("every");
}

document.addEventListener("htmx:beforeSwap", (e) => {
  if (isPoll(e) && (pointerIsDown || performance.now() < holdUntil)) {
    e.detail.shouldSwap = false;
  }
});

// ---- View only (another PC: see viewonly.go) ----
// CSS hides the buttons; this greys out the form fields too, after the
// first load and after every HTMX swap. If a request still gets through
// and the server answers 403, say why instead of silently doing nothing
// (HTMX doesn't swap error responses).
function lockViewOnly() {
  if (!document.body.classList.contains("view-only")) return;
  document.querySelectorAll("main input, main select, main textarea").forEach((el) => (el.disabled = true));
}
document.addEventListener("DOMContentLoaded", lockViewOnly);
document.addEventListener("htmx:afterSettle", lockViewOnly);
document.addEventListener("htmx:responseError", (e) => {
  if (e.detail.xhr.status !== 403) return;
  document.dispatchEvent(new CustomEvent("flash", { detail: { value: e.detail.xhr.responseText } }));
});

// ---- New test: "Same as last test" ----
// Copies the last test's engineer, technician, TR number and project into
// the form; the unit ID is left for the new unit.
function sameAsLast(btn) {
  const f = btn.closest("form");
  const set = (name, v) => { if (v) f.elements[name].value = v; };
  set("engineer", btn.dataset.engineer);
  set("technician", btn.dataset.technician);
  set("tr", btn.dataset.tr);
  set("project", btn.dataset.project);
  f.elements.unit.focus();
}

// Clock in the top bar (the Pi's own clock: the browser runs on the Pi).
function tick() {
  const el = document.getElementById("clock");
  if (el) el.textContent = new Date().toLocaleTimeString();
}
tick();
setInterval(tick, 1000);
