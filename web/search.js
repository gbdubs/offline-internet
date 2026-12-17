"use strict";

// Filters that move into the results controls. Keep this non-global so testing
// the same draft on input, focus and submit always gives the same answer.
const OPERATOR_RE = /(^|\s)(-?)(in|source|from|not|type|kind|is|cat|category|sort|match|scope|lang|language):("[^"]*"|\S+)/i;

// Only switch on recognizable syntax. A short topic could be either a search
// or a prompt, and words like "who" and "how" also start names and titles.
function typedSearchMode(q, preferred, canAsk) {
  // Only ark: addresses can be opened here. Look up other URLs literally.
  if (/^https?:\/\/\S+$/i.test(q)) return "search";
  if (OPERATOR_RE.test(q) || /(?:^|\s)-?(?:title|intitle):\S/i.test(q)) return "search";
  if (/^["“]\S/.test(q)) return "search";
  if (canAsk && (/[?？؟]$/.test(q) ||
      /^(how|what|when|where|why|who|which)\s+(do|does|did|is|are|was|were|can|could|should|would|will)\s+\S/i.test(q) ||
      /^how\s+(to|many|much|long|far)\s+\S/i.test(q) ||
      /^(can|could|should|would|do)\s+(i|we|you)\s+\S/i.test(q))) return "ask";
  if (/(?:^|\s)(?:[-=]\p{L}|\p{L}+\*(?:\s|$))/u.test(q)) return "search";
  return preferred;
}

// Require a real operation before taking over keyword search. Bare numbers,
// measurements and hyphenated dates or IDs are common library queries.
function searchCalculation(q, automatic) {
  if (!q) return null;
  if (automatic && (!/[\d()+*/^%×÷−→]/.test(q) || /[:=#]|\s\/\//.test(q) || /^\d+(?:-\d+){2,}$/.test(q))) return null;
  try {
    const result = arkUnits.evaluate(q, { strict: automatic });
    if (!automatic || result.steps.length || /^\d+\/\d+$/.test(q)) return result;
  } catch {}
  return null;
}

// Cancel on the keystroke, before the next debounce interval starts. A lookup
// may finish even after cancellation (e.g. a shared, cached atlas download).
function liveSearch(input, box, load, show, { delay = 120, reset, allowEmpty = false, submit, enabled } = {}) {
  let timer, controller;
  function cancel() {
    clearTimeout(timer);
    controller?.abort();
  }
  function update(live) {
    cancel();
    const q = input.value.trim();
    reset?.();
    if (input.readOnly || (enabled && !enabled()) || (!q && !allowEmpty)) { box.textContent = ""; return; }
    if (q.length < input.minLength) { box.textContent = `Type at least ${input.minLength} characters.`; return; }
    box.textContent = "Searching…";
    const run = async () => {
      if (!input.isConnected || (enabled && !enabled())) return;
      controller = new AbortController();
      const { signal } = controller;
      const current = () => !signal.aborted && (!enabled || enabled()) && input.isConnected && !input.readOnly && input.value.trim() === q;
      try {
        const result = await load(q, signal, live);
        if (current()) show(result, q, live);
      } catch (err) {
        if (current()) { box.hidden = false; box.textContent = err.message; }
      }
    };
    if (live && q) timer = setTimeout(run, delay);
    else run();
  }
  input.addEventListener("input", () => update(true));
  if (input.form) input.form.onsubmit = e => {
    e.preventDefault();
    cancel();
    if (submit) submit(input.value.trim());
    else update(false);
  };
  return cancel;
}
