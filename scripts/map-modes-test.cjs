// Exercise the same mode controls, style changes and persistence as the map.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const storage = new Map();
let name, confirm, terrain = false;
const ctx = vm.createContext({
  location: { origin: "" }, isDark: () => false, esc: String, ic: name => `[${name}]`, toast() {},
  askName: async () => name, modal: async () => confirm,
  fetch: async () => ({ json: async () => ({ available: terrain }) }),
  profileLocal: { getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v) },
});
vm.runInContext(fs.readFileSync("web/maplayers.js", "utf8"), ctx);

function setup(save) {
  const views = { save, event: () => false };
  const events = {}, label = {};
  const picker = { setAttribute(_, value) { label.textContent = value.split(" · ")[1]; } };
  const gallery = { matches: () => false, hidePopover() {}, addEventListener: (type, fn) => events["mode" + type] = fn };
  const panel = { hidden: true, querySelector: () => null, addEventListener: (type, fn) => events[type] = fn };
  const roads = { id: "roads", type: "line", "source-layer": "transportation", paint: { "line-opacity": .8 } };
  const service = { id: "ark-service", type: "circle", paint: {} };
  const poi = { id: "poi", type: "symbol", "source-layer": "poi", paint: {} };
  const style = new Map([[roads.id, roads], [service.id, service], [poi.id, poi]]);
  const map = {
    on() {}, getZoom: () => 6, getStyle: () => ({ layers: [...style.values()] }),
    getSource: id => id === "openmaptiles" ? {} : null, addSource() {},
    getLayer: id => style.get(id), addLayer: l => style.set(l.id, l), removeLayer: id => style.delete(id),
    getFilter: id => style.get(id).filter, setFilter: (id, f) => style.get(id).filter = f,
    getLayoutProperty: (id, p) => style.get(id)[p], setLayoutProperty: (id, p, v) => style.get(id)[p] = v,
    getPaintProperty: (id, p) => style.get(id).paint[p], setPaintProperty: (id, p, v) => style.get(id).paint[p] = v,
  };
  const layers = ctx.mapLayers({ map: () => map, own: x => x, panel, picker, gallery, views, reload() {},
    overlays: [{ id: "services", layers: [service.id], kinds: [["health"], ["store"], ["food"], ["toilet"]] }] });
  return { layers, picker, label, roads, service, style,
    showModes() { events.modebeforetoggle({ newState: "open" }); return gallery.innerHTML; },
    pick(preset) { events.modeclick({ target: { closest: () => ({ dataset: { preset }, hasAttribute: () => false }) } }); },
    click(dataset) { return events.click({ target: { closest: () => ({ dataset }) } }); },
    input(dataset, value) { events.input({ target: { dataset, value } }); } };
}

async function test() {
  let current = { fade: 65 };
  const ui = setup(v => current = v);
  assert.equal(ui.picker.disabled, true);
  ui.layers.useState(current);
  assert.equal(ui.picker.disabled, false);
  ui.layers.attach();
  assert.equal(ui.label.textContent, "Custom");
  assert.equal(current.fade, 65);
  ui.pick("Bike Navigation");
  assert.match(ui.showModes(), /data-preset="Bike Navigation" aria-pressed="true"/);
  assert.match(ui.picker.innerHTML, /\[bike\]/);
  assert.ok(ui.style.has("ark-hi-streets"));
  assert.ok(ui.style.has("ark-hi-trails"));
  ui.pick("Car Navigation");
  assert.ok(ui.style.has("ark-hi-roads"));
  assert.ok(!ui.style.has("ark-hi-trails"));
  assert.ok(JSON.stringify(ui.roads.filter).includes("path"));
  assert.equal(ui.layers.shown("lands"), true); // still probe uninstalled collections
  ui.layers.setAvailable("lands", true);
  assert.equal(ui.layers.shown("lands"), false);
  ui.pick("Land Rights");
  assert.equal(ui.layers.shown("lands"), true);
  assert.equal(current.ark.lands, "hi");
  assert.equal(ui.service.visibility, "none");
  terrain = true;
  await ui.layers.checkTerrain();
  ui.pick("Exploration");
  assert.equal(ui.roads.filter, undefined);
  assert.equal(ui.roads.paint["line-opacity"], .8);
  assert.equal(ui.service.visibility, "visible");
  ui.click({ l: "base.poi", v: "hi" });
  const saved = JSON.stringify(current);
  ui.layers.setSearching(true);
  assert.equal(ui.service.visibility, "none");
  assert.equal(ui.style.get("poi").visibility, "none");
  assert.ok(!ui.style.has("ark-hi-poi"));
  assert.equal(ui.roads.visibility, "visible");
  assert.equal(JSON.stringify(current), saved);
  ui.layers.setSearching(false);
  assert.equal(ui.service.visibility, "visible");
  assert.equal(ui.style.get("poi").visibility, "visible");
  assert.ok(ui.style.has("ark-hi-poi"));
  ui.layers.setSearching(true);
  ui.click({ l: "base.poi", v: "on" });
  assert.equal(ui.style.get("poi").visibility, "none");
  ui.click({ l: "ark.services", v: "off" });
  ui.layers.setSearching(false);
  assert.equal(ui.service.visibility, "none");
  assert.equal(ui.label.textContent, "Custom");
  ui.click({ l: "ark.services", v: "on" });
  assert.equal(ui.picker.value, "Exploration");
  ui.pick("Drinking Water");
  assert.equal(current.ark["drinking-water"], "hi");
  ui.pick("Health Care");
  assert.ok(!JSON.stringify(ui.service.filter).includes("health"));
  assert.ok(JSON.stringify(ui.service.filter).includes("food"));
  ui.pick("Backcountry Navigation");
  assert.equal(current.contours, "hi");
  ui.pick("Trail Navigation");
  assert.equal(current.contours, "on");
  assert.equal(current.ark.outdoors, "hi");
  ui.pick("Stores");
  assert.ok(JSON.stringify(ui.service.filter).includes("health"));
  ui.click({ l: "base.trails", v: "hi" });
  ui.input({ a: "fade" }, "55");
  ui.input({ color: "base.trails" }, "#112233");
  assert.equal(ui.label.textContent, "Custom");
  name = "stores";
  await ui.click({ a: "save-mode" });
  assert.ok(!storage.has("ark.mapModes"));
  name = "Errands";
  await ui.click({ a: "save-mode" });
  assert.match(ui.showModes(), /data-preset="Errands" aria-pressed="true"/);
  const snapshot = current;
  ui.input({ a: "fade" }, "35");
  assert.equal(ui.label.textContent, "Custom");
  confirm = false;
  await ui.click({ a: "save-mode" });
  ui.pick("Stores");
  assert.equal(current.base.trails, "off");
  assert.equal(current.colors["base.trails"], undefined);
  ui.pick(name);
  assert.deepEqual(current, snapshot);
  assert.ok(!storage.has("ark.mapLayers"));
  assert.equal(ui.style.get("ark-hi-trails").paint["line-color"], "#112233");

  // The Mac keeps independent layer copies per view, sharing named modes.
  let view;
  const mac = setup(v => view = v);
  mac.layers.useState(current);
  mac.layers.attach();
  assert.equal(mac.picker.value, name);
  mac.pick("Exploration");
  assert.equal(mac.roads.paint["line-opacity"], .8);
  mac.pick(name);
  const original = view;
  mac.input({ a: "fade" }, "40");
  confirm = true;
  await mac.click({ a: "save-mode" });
  mac.layers.useState(original);
  assert.equal(original.fade, 55);
  assert.equal(mac.label.textContent, "Custom");
  mac.pick(name);
  assert.equal(view.fade, 40);
  await mac.click({ a: "delete-mode" });
  assert.equal(view.fade, 40);
  assert.equal(mac.label.textContent, "Custom");
  assert.equal(storage.get("ark.mapModes"), "[]");
  mac.click({ a: "reset" });
  assert.equal(mac.picker.value, "Exploration");
}
test().catch(e => { console.error(e); process.exitCode = 1; });
