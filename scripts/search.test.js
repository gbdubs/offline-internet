const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

// Run the browser helper with a manual clock so requests can finish out of order.
function setup(options) {
  const timers = new Set(), calls = [], box = {};
  const ctx = vm.createContext({
    AbortController, URLSearchParams,
    setTimeout(fn) { timers.add(fn); return fn; },
    clearTimeout(fn) { timers.delete(fn); },
  });
  for (const file of ["units", "search", "coverage", "discovery"]) {
    vm.runInContext(fs.readFileSync("web/" + file + ".js", "utf8"), ctx);
  }
  const input = { form: {}, isConnected: true, minLength: -1, addEventListener(k, fn) { this[k] = fn; } };
  const load = (q, signal, live) => new Promise((resolve, reject) => calls.push({ q, signal, live, resolve, reject }));
  const cancel = ctx.liveSearch(input, box, load, value => box.textContent = value, options);
  return {
    ctx, calls, box, input, cancel,
    type(value) { input.value = value; input.input(); },
    submit() { input.form.onsubmit({ preventDefault() {} }); },
    tick() { for (const fn of timers) fn(); timers.clear(); },
  };
}
const flush = () => new Promise(resolve => setImmediate(resolve));

test("typing cancels immediately and only the latest response can paint", async () => {
  const s = setup();
  s.type("f"); s.type("fu"); s.tick();
  assert.deepEqual(s.calls.map(c => c.q), ["fu"]);
  s.type("fue");
  assert.ok(s.calls[0].signal.aborted);
  s.tick();
  s.type(" fuel "); s.tick();
  s.calls[2].resolve("current");
  await flush();
  s.calls[0].resolve("obsolete");
  s.calls[1].reject(new Error("late failure"));
  await flush();
  assert.equal(s.box.textContent, "current");
  assert.equal(s.calls[2].q, "fuel");
  assert.ok(s.calls[2].live);
});

test("submit skips the delay, clear and close discard outstanding work", async () => {
  const s = setup();
  s.input.minLength = 2;
  s.type("w"); s.tick();
  assert.match(s.box.textContent, /2 characters/);
  s.type("water"); s.submit(); s.tick();
  assert.equal(s.calls.length, 1);
  assert.equal(s.calls[0].live, false);
  s.type("");
  assert.ok(s.calls[0].signal.aborted);
  s.calls[0].resolve("old");
  await flush();
  assert.equal(s.box.textContent, "");
  s.type("water"); s.cancel(); s.tick();
  assert.equal(s.calls.length, 1);
});

test("clearing an inline filter reloads its first page and ignores detached results", async () => {
  const s = setup({ allowEmpty: true });
  s.type("");
  assert.equal(s.calls[0].q, "");
  s.calls[0].resolve("first page");
  await flush();
  assert.equal(s.box.textContent, "first page");
  s.type("x"); s.tick();
  s.input.isConnected = false;
  s.calls[1].resolve("detached");
  await flush();
  assert.notEqual(s.box.textContent, "detached");
});

test("location suggestions use the live index and require complete coordinates", async () => {
  const { ctx } = setup(), calls = [];
  ctx.api = async () => ({ cities: [["Denver", 39.74, -104.99, "US"]] });
  ctx.requestJSON = async (url, body, signal) => {
    calls.push({ params: new URL(url, "http://localhost").searchParams, signal });
    return { pins: [] };
  };
  const { signal } = new AbortController();
  const search = (q, live = true) => ctx.localLocations(q, [0, 0], "", signal, live);
  assert.equal((await search("40,")).length, 0);
  assert.equal((await search("40, -105"))[0].lon, -105);
  assert.equal((await search("den"))[0].title, "Denver, US");
  assert.equal(calls[1].signal, signal);
  assert.equal(calls[1].params.get("live"), "1");
  await search("den", false);
  assert.equal(calls[2].params.has("live"), false);
});

test("route preview samples the selected path including both endpoints", () => {
  const { ctx } = setup();
  const points = Array.from({ length: 1051 }, (_, i) => [40, -105 + i / 1000]);
  const sampled = ctx.previewPath(points);
  assert.equal(sampled.length, 200);
  assert.deepEqual(sampled[0], points[0]);
  assert.deepEqual(sampled.at(-1), points.at(-1));
});

test("Ask mode suppresses indexed suggestions and still accepts questions", async () => {
  let ai = false, question;
  const s = setup({ enabled: () => !ai, submit: q => { question = q; } });
  s.type("bakery");
  ai = true; s.tick();
  assert.equal(s.calls.length, 0);
  ai = false;
  s.type("bread"); s.tick();
  ai = true;
  s.calls[0].resolve("late library result");
  await flush();
  assert.notEqual(s.box.textContent, "late library result");
  s.type("How do I bake bread?"); s.tick();
  assert.equal(s.calls.length, 1);
  s.submit();
  assert.equal(question, "How do I bake bread?");
  ai = false;
  s.type("flour"); s.tick();
  assert.equal(s.calls[1].q, "flour");
});

test("search recognizes arithmetic and unit conversions without taking over library queries", () => {
  const { ctx } = setup();
  const calculate = q => ctx.searchCalculation(q, true);
  assert.equal(calculate("22 pounds in kg").text, "9.97903 kg");
  assert.equal(calculate("18 * 4").value, 72);
  assert.equal(calculate("100/4").value, 25);
  assert.equal(calculate("sqrt(16)").value, 4);
  for (const q of ["1984", "22 pounds in", "22 pounds in a bag", "22 lb", "2026-12-16", "1-800-555-0111", "title: 2+2", "2+"]) {
    assert.equal(calculate(q), null, q);
  }
  assert.equal(ctx.searchCalculation("22 lb", false).text, "22 lb");
});

test("Home and toolbar share the chosen mode while automatic calculations stay temporary", () => {
  const { ctx } = setup();
  const forms = ["tb-search", "sf"].map(id => ({
    id, dataset: {},
    input: { value: "", placeholder: "Search Ark", dataset: {}, setAttribute() {}, focus() {}, dispatchEvent() {}, addEventListener(k, fn) { this[k] = fn; } },
    ".search-action": { setAttribute() {} }, ".search-options": { setAttribute() {} },
  }));
  const [bar, home] = forms;
  const page = { addEventListener() {}, contains: () => true, children: Object.assign([], { namedItem: () => null }) };
  const copy = {}, elements = { "#tb-page": page, "#tb-search": bar, "#tq": bar.input, "#copy-address": copy };
  const classes = new Set();
  let saved = null, menu;
  Object.assign(ctx, {
    Event, window: { addEventListener() {} }, ic: name => name, esc: String,
    document: { body: { classList: { contains: k => classes.has(k), toggle: (k, on) => on ? classes.add(k) : classes.delete(k) } } },
    arkAddress: { format: () => "ark://home" }, parseHash() {}, bookmarks: { paint() {} },
    $: (sel, form) => form ? form[sel] : elements[sel] || {},
    $$: sel => sel === "#tb-search, #sf" ? forms : [],
    popMenu: (_, items) => { menu = items; },
    profileLocal: { getItem: () => saved, setItem: (_, value) => { saved = value; } },
  });
  vm.runInContext(fs.readFileSync("web/toolbar.js", "utf8"), ctx);
  const toolbar = ctx.setupToolbar();
  const type = value => { home.input.value = value; return toolbar.refreshSearchMode(home); };
  assert.equal(home.dataset.searchMode, "ask");
  type("   ");
  assert.equal(home[".search-action"].disabled, true);
  assert.equal(type("18 * 4").value, 72);
  assert.equal(home[".search-action"].disabled, false);
  assert.equal(home.dataset.searchMode, "calculate");
  assert.equal(bar.dataset.searchMode, "ask");
  type("bread");
  assert.equal(home.dataset.searchMode, "ask");
  type("18 * 4");
  home[".search-options"].onclick();
  assert.equal(menu.length, 3);
  menu.find(([label]) => label === "Search library")[1]();
  assert.equal(home.dataset.searchMode, "search");
  assert.equal(bar.dataset.searchMode, "search");
  assert.equal(type("18 * 5").value, 90);
  assert.equal(JSON.parse(saved).searchMode, "search");
  type("");
  assert.equal(home.dataset.searchMode, "search");
  assert.equal(home[".search-action"].disabled, true);
  toolbar.showAddress(true);
  assert.equal(bar.dataset.searchMode, "address");
  assert.equal(copy.hidden, false);
  assert.equal(bar[".search-action"].hidden, true);
  bar.input.value = "ark://settings";
  bar.input.input();
  toolbar.refreshSearchMode(bar);
  assert.equal(copy.hidden, true);
  assert.equal(bar[".search-action"].hidden, false);
  bar.input.blur();
  assert.equal(bar.input.value, "ark://home");
  assert.equal(copy.hidden, false);
  toolbar.showAddress(false);
  assert.equal(bar.dataset.searchMode, "search");
  assert.equal(bar[".search-action"].disabled, true);
});
