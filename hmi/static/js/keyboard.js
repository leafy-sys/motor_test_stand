// On-screen keyboard for the touchscreen. The kiosk has no physical
// keyboard, and Raspberry Pi OS's own on-screen keyboard may or may not
// appear in kiosk mode, so the page brings its own.
//
// It opens when a text, number, date or notes field is TAPPED (a touch, not
// a mouse click: on a PC with a real keyboard it never appears) and types
// into that field. inputmode="none" is set on touch so the system keyboard
// (if any) stays away and the two don't fight. "Done" closes it; tapping
// outside the field and the keyboard closes it too.
//
// Keys act on pointerdown with preventDefault(), so the field never loses
// focus (and the cursor position) while typing.

(() => {
  const FIELD = 'input[type="text"], input[type="number"], input[type="search"], input:not([type]), textarea';
  let target = null;
  let shift = false;

  const rows = [
    ["1", "2", "3", "4", "5", "6", "7", "8", "9", "0", "⌫"],
    ["q", "w", "e", "r", "t", "y", "u", "i", "o", "p", "-"],
    ["a", "s", "d", "f", "g", "h", "j", "k", "l", "/", "."],
    ["⇧", "z", "x", "c", "v", "b", "n", "m", ",", "#", "_"],
    ["Clear", "Space", "←", "→", "Next", "Done"],
  ];

  const kb = document.createElement("div");
  kb.className = "osk";
  kb.setAttribute("aria-hidden", "true");
  for (const r of rows) {
    const row = document.createElement("div");
    row.className = "osk-row";
    for (const k of r) {
      const b = document.createElement("button");
      b.type = "button";
      b.dataset.key = k;
      b.textContent = k === "Space" ? "space" : k;
      if (k.length > 1 && k !== "⌫") b.classList.add("osk-wide");
      if (k === "Space") b.classList.add("osk-space");
      if (k === "Done") b.classList.add("osk-done");
      row.appendChild(b);
    }
    kb.appendChild(row);
  }

  function setShift(on) {
    shift = on;
    kb.classList.toggle("osk-shift", on);
    kb.querySelectorAll("button").forEach((b) => {
      const k = b.dataset.key;
      if (k.length === 1 && /[a-z]/.test(k)) b.textContent = on ? k.toUpperCase() : k;
    });
  }

  function open(el) {
    target = el;
    if (!kb.isConnected) document.body.appendChild(kb);
    kb.classList.add("open");
    document.body.classList.add("osk-open");
    // Keep the field visible above the keyboard.
    setTimeout(() => el.scrollIntoView({ block: "center", behavior: "smooth" }), 50);
  }

  function close() {
    target = null;
    kb.classList.remove("open");
    document.body.classList.remove("osk-open");
    setShift(false);
  }

  // Number inputs don't support selection ranges: type at the end.
  function insert(text) {
    const el = target;
    if (el.type === "number") {
      if (!/[0-9.\-]/.test(text)) return;
      el.value = el.value + text;
    } else {
      const s = el.selectionStart ?? el.value.length, e = el.selectionEnd ?? s;
      if (el.maxLength > 0 && el.value.length - (e - s) + text.length > el.maxLength) return;
      el.setRangeText(text, s, e, "end");
    }
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function backspace() {
    const el = target;
    if (el.type === "number") {
      el.value = el.value.slice(0, -1);
    } else {
      let s = el.selectionStart, e = el.selectionEnd;
      if (s === e && s > 0) s--;
      el.setRangeText("", s, e, "end");
    }
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function move(d) {
    const el = target;
    if (el.type === "number") return;
    const p = Math.max(0, Math.min(el.value.length, el.selectionStart + d));
    el.setSelectionRange(p, p);
  }

  // Next: the following typeable field in the same form, keyboard stays.
  function next() {
    const form = target.form;
    const fields = [...(form ? form.elements : [])].filter((el) => el.matches(FIELD) && !el.disabled && !el.readOnly);
    const i = fields.indexOf(target);
    if (i >= 0 && i + 1 < fields.length) {
      const el = fields[i + 1];
      el.setAttribute("inputmode", "none");
      el.focus();
      open(el);
    } else {
      target.blur();
      close();
    }
  }

  kb.addEventListener("pointerdown", (e) => {
    const b = e.target.closest("button");
    e.preventDefault(); // keep focus in the field
    if (!b || !target) return;
    const k = b.dataset.key;
    switch (k) {
      case "⌫": backspace(); break;
      case "⇧": setShift(!shift); break;
      case "Space": insert(" "); break;
      case "Clear":
        target.value = "";
        target.dispatchEvent(new Event("input", { bubbles: true }));
        break;
      case "←": move(-1); break;
      case "→": move(1); break;
      case "Next": next(); break;
      case "Done": target.blur(); close(); break;
      default:
        insert(shift ? k.toUpperCase() : k);
        if (shift) setShift(false); // one capital, like a phone
    }
  });

  // Which kind of pointer touched the field decides whether to open.
  document.addEventListener("pointerdown", (e) => {
    if (kb.contains(e.target)) return;
    const el = e.target.closest(FIELD);
    if (el && e.pointerType === "touch" && !el.disabled && !el.readOnly &&
        !document.body.classList.contains("view-only")) {
      el.setAttribute("inputmode", "none");
      open(el);
    } else if (target && el !== target) {
      close();
    }
  }, true);

  // Leaving the page or swapping it out: close.
  document.addEventListener("htmx:beforeRequest", (e) => {
    if (target && !document.contains(target)) close();
  });
})();
