// Map layers: what a map shows and how. Each group of the base map's
// features (roads, rail, water, buildings…) and each of Ark's own layers can
// be hidden, shown or highlighted; some can be narrowed to the kinds wanted;
// the base map can be faded so highlights stand out; and with the elevation
// source installed, shaded relief, contour lines and 3D terrain. Each of those
// drawn in one color can have its color changed, and those that cover areas
// (shaded relief, contour lines, public lands) can be made more see-through.
// These settings belong to the map view chosen at the top of the
// panel, which also lists the maps people make that it shows (web/mapfiles.js).
"use strict";

// Groups of the base map, by the OpenMapTiles layers and classes they draw.
// minzoom is where the map's tiles first hold any of a group: further out the
// panel says to zoom in, since showing or highlighting it would draw nothing.
const MAP_BASE_GROUPS = [
  { id: "highways", title: "Highways", layers: ["transportation", "transportation_name"], classes: ["motorway", "trunk", "link"], color: "#e03131", hi: "line", width: 5 },
  { id: "roads", title: "Main roads", layers: ["transportation", "transportation_name"], classes: ["primary", "secondary", "tertiary"], color: "#f76707", hi: "line", width: 4, minzoom: 7 },
  { id: "streets", title: "Streets", layers: ["transportation", "transportation_name"], classes: ["minor", "service", "street", "street_limited", "raceway", "busway", "bus_guideway"], color: "#e8a200", hi: "line", width: 2.5, minzoom: 12 },
  { id: "trails", title: "Trails and tracks", layers: ["transportation", "transportation_name"], classes: ["path", "pedestrian", "track", "bridleway"], color: "#c2255c", hi: "line", width: 2.5, ark: ["ark-trails", "ark-trail-names"], minzoom: 12 },
  { id: "rail", title: "Rail lines", layers: ["transportation", "transportation_name"], classes: ["rail", "transit"], color: "#7048e8", hi: "line", width: 3.5, minzoom: 8 },
  { id: "ferries", title: "Ferries", layers: ["transportation", "transportation_name"], classes: ["ferry"], color: "#1971c2", hi: "line", width: 2.5 },
  { id: "water", title: "Water", layers: ["water", "waterway", "water_name"], color: "#1c7ed6", hi: "fill", lines: "waterway" },
  { id: "landcover", title: "Woods and fields", layers: ["landcover"], color: "#2f9e44", hi: "fill" },
  { id: "parks", title: "Parks", layers: ["park"], color: "#37b24d", hi: "fill" },
  { id: "landuse", title: "Towns and land use", layers: ["landuse"], color: "#868e96", hi: "fill" },
  { id: "buildings", title: "Buildings", layers: ["building", "housenumber"], color: "#d6336c", hi: "fill", minzoom: 14 },
  { id: "boundaries", title: "Borders", layers: ["boundary"], color: "#ae3ec9", hi: "line", width: 2.5 },
  { id: "airports", title: "Airports", layers: ["aeroway", "aerodrome_label"], color: "#e64980", hi: "fill", lines: "aeroway", dots: "aerodrome_label", minzoom: 8 },
  { id: "places", title: "Town and city names", layers: ["place"], color: "#3b5bdb", hi: "dot" },
  { id: "poi", title: "Shops and landmarks", layers: ["poi"], color: "#0c8599", hi: "dot", minzoom: 12 },
];

// A mode replaces the base map and collection settings in any view. Omitted
// settings take their normal defaults, even after a heavily customized mode.
const MAP_MODES = [
  { name: "Exploration", art: "streets", icon: "compass", layers: {} },
  { name: "Bike Navigation", art: "bike", icon: "bike", layers: {
    base: { trails: "hi", streets: "hi", poi: "off", airports: "off" },
    ark: { articles: "off", lands: "off", outdoors: "off", "drinking-water": "hi" },
    kinds: { "services.store": false, "services.health": false }, contours: "off",
  } },
  { name: "Trail Navigation", art: "hills", icon: "hike", layers: {
    base: { trails: "hi", buildings: "off", poi: "off", airports: "off" },
    ark: { outdoors: "hi", services: "off", articles: "off", lands: "off" },
  } },
  { name: "Car Navigation", art: "roads", icon: "car", layers: {
    base: { highways: "hi", roads: "hi", trails: "off", poi: "off" },
    ark: { outdoors: "off", articles: "off", lands: "off", "drinking-water": "off" },
    relief: "off", contours: "off",
  } },
  { name: "Stores", art: "shops", icon: "store", layers: {
    base: { trails: "off" }, fade: 75, relief: "off", contours: "off",
    ark: { services: "hi", outdoors: "off", articles: "off", lands: "off", "drinking-water": "off" },
    kinds: { "services.health": false, "services.toilet": false },
  } },
  { name: "Land Rights", art: "land", icon: "polygon", layers: {
    base: { boundaries: "hi", poi: "off", parks: "off" }, fade: 60, relief: "off", contours: "off",
    ark: { lands: "hi", outdoors: "off", services: "off", articles: "off", "drinking-water": "off" },
  } },
  { name: "Backcountry Navigation", art: "mountains", icon: "mountain", layers: {
    base: { trails: "hi", water: "hi", buildings: "off", poi: "off", airports: "off" },
    ark: { services: "off", articles: "off" }, relief: "hi", contours: "hi", opacity: { "ark.lands": 55 },
  } },
  { name: "Drinking Water", art: "river", icon: "droplet", layers: {
    base: { poi: "off" }, fade: 75, contours: "off",
    ark: { "drinking-water": "hi", outdoors: "off", services: "off", articles: "off", lands: "off" },
  } },
  { name: "Health Care", art: "health", icon: "medical", layers: {
    base: { poi: "off", trails: "off" }, fade: 75, relief: "off", contours: "off",
    ark: { services: "hi", outdoors: "off", articles: "off", lands: "off", "drinking-water": "off" },
    kinds: { "services.food": false, "services.store": false, "services.toilet": false },
  } },
];

function mapLayers({ map: viewer, own, panel, picker, gallery, overlays, reload, views }) {
  // Wait for attach before changing the style, so we remember the original
  // filters and colors even when the view loads first.
  let attached = false, searching = false;
  const map = () => attached ? viewer() : null;
  const KEY = "ark.mapLayers";
  const blank = () => ({ base: {}, ark: {}, kinds: {}, colors: {}, opacity: {}, fade: 100, labels: true, relief: "on", contours: "on", terrain3d: false });
  const clean = from => {
    const st = { ...blank(), ...JSON.parse(JSON.stringify(from || {})) };
    for (const k of ["base", "ark", "kinds"]) if (typeof st[k] !== "object" || !st[k]) st[k] = {};
    st.colors = Object.fromEntries(Object.entries(st.colors || {}).filter(([, v]) => /^#[0-9a-f]{6}$/i.test(v)));
    st.opacity = Object.fromEntries(Object.entries(st.opacity || {}).filter(([, v]) => v >= 10 && v <= 100));
    return st;
  };
  let state = blank();
  try { state = clean(JSON.parse(profileLocal.getItem(KEY) || "{}")); } catch {}
  function save() {
    views.save(JSON.parse(JSON.stringify(state)));
    updateMode();
  }
  // Ark's earlier one-button toggles carry over. They go where the state was
  // kept before views, and the first view takes them from there.
  for (const [k, id] of [["ark.mapOutdoors", "outdoors"], ["ark.mapArticles", "articles"], ["ark.mapLands", "lands"]]) {
    if (profileLocal.getItem(k) === null) continue;
    if (profileLocal.getItem(k) === "off" && !state.ark[id]) state.ark[id] = "off";
    profileLocal.removeItem(k);
    profileLocal.setItem(KEY, JSON.stringify(state));
  }
  const available = new Set(["outdoors", "services", "drinking-water"]);
  let terrain = null; // { maxZoom } once the elevation source is known to be installed
  const open = new Set(); // overlays whose kinds are listed

  // Named snapshots are shared across views in this browser profile. Keep the
  // actual settings in each view so replacing or deleting a mode can't change it.
  const modesKey = "ark.mapModes";
  let saved = [];
  try {
    saved = JSON.parse(profileLocal.getItem(modesKey) || "[]").filter(m =>
      typeof m?.name === "string" && m.name && m.layers && typeof m.layers === "object");
  } catch {}
  function storeModes(next) {
    try { profileLocal.setItem(modesKey, JSON.stringify(next)); }
    catch { toast("Could not save map modes in this browser."); return false; }
    saved = next;
    return true;
  }
  const findMode = name => MAP_MODES.find(m => m.name === name) || saved.find(m => m.name === name);
  const options = modes => modes.map(m => `<option value="${esc(m.name)}">${esc(m.name)}</option>`).join("");
  function modeOptions() {
    return `<option value="" disabled>Custom</option><optgroup label="Map modes">${options(MAP_MODES)}</optgroup>` +
      (saved.length ? `<optgroup label="Saved modes">${options(saved)}</optgroup>` : "");
  }
  // The artwork describes a preset, independent of the installed tile sets.
  function thumbnail(preset) {
    const builtIn = MAP_MODES.includes(preset);
    return `<span class="mode-art ${builtIn ? preset.art : "custom"}">${ic(builtIn ? preset.icon : "layers")}</span>`;
  }
  function modeTiles(modes, active) {
    return modes.map(m => `<button data-preset="${esc(m.name)}" aria-pressed="${m.name === active}">
      ${thumbnail(m)}<span>${esc(m.name)}</span>${m.name === active ? ic("check","sm") : ""}</button>`).join("");
  }
  function showModes() {
    gallery.innerHTML = `<div class="map-head"><b>Map modes</b>
      <button class="map-x" aria-label="Close map modes">${ic("x","sm")}</button></div>
      <div class="mode-grid">${modeTiles(MAP_MODES, picker.value)}</div>
      ${saved.length ? `<b class="map-h">Saved modes</b><div class="mode-grid">${modeTiles(saved, picker.value)}</div>` : ""}
      <div class="row wrap"><button class="btn small" data-customize>${ic("sliders","sm")}Layers</button>
      <button class="btn small" data-save>${ic("plus","sm")}Save current mode</button></div>`;
  }
  function updateMode() {
    // Edits (including live sliders) leave the named snapshot untouched.
    const { mode, ...settings } = state;
    const preset = findMode(mode || "Exploration");
    const name = preset && JSON.stringify(settings) === JSON.stringify(clean(preset.layers)) ? preset.name : "";
    picker.value = name;
    picker.innerHTML = thumbnail(name ? preset : null) + `<span>${esc(name || "Custom")}</span>`;
    picker.title = `Map mode · ${name || "Custom"}`;
    picker.setAttribute("aria-label", picker.title);
    if (gallery.matches(":popover-open")) showModes();
    const select = panel.querySelector("[data-a=mode]");
    if (select) {
      select.value = name;
      panel.querySelector("[data-a=delete-mode]").hidden = !saved.includes(preset) || !name;
    }
  }
  function chooseMode(name) {
    const preset = findMode(name);
    if (!preset) return;
    change(() => { state = { ...clean(preset.layers), mode: name }; }, { refetch: true });
    if (name === "Land Rights") toast(available.has("lands")
      ? "Public land boundaries are approximate. Check access with the land manager."
      : "Add Public lands in Get Content to see land boundaries. Check access with the land manager.", 6000);
  }
  async function saveMode() {
    const name = await askName("Save layers as a map mode");
    if (!name) return;
    if (name.length > 120) return toast("Use a mode name of 120 characters or fewer.");
    const same = m => m.name.toLowerCase() === name.toLowerCase();
    if (name.toLowerCase() === "custom" || MAP_MODES.some(same)) return toast("Choose a different name for your mode.");
    const old = saved.find(same);
    if (old && await modal({ title: `Replace “${old.name}”?`, body: "Save the current layers over this mode. Other views will keep their settings.", ok: "Replace" }) !== true) return;
    const { mode, ...settings } = state;
    const snapshot = { name, layers: clean(settings) };
    if (!storeModes(old ? saved.map(m => m === old ? snapshot : m) : [...saved, snapshot])) return;
    state.mode = name;
    save(); render();
    toast("Map mode saved");
  }
  async function deleteMode() {
    const name = picker.value;
    if (!saved.some(m => m.name === name)) return;
    if (await modal({ title: `Delete “${name}”?`, body: "Your current layers and views will stay as they are.", ok: "Delete", danger: true }) !== true) return;
    if (!storeModes(saved.filter(m => m.name !== name))) return;
    delete state.mode;
    save(); render();
  }
  picker.disabled = true;
  gallery.addEventListener("beforetoggle", e => {
    if (e.newState === "open") showModes();
  });
  gallery.addEventListener("click", e => {
    const b = e.target.closest("button");
    if (!b) return;
    gallery.hidePopover();
    if (b.hasAttribute("data-save")) return saveMode();
    if (b.hasAttribute("data-customize")) {
      if (panel.hidden) panel.parentElement.querySelector("#tlay").click();
      return;
    }
    if (b.dataset.preset) chooseMode(b.dataset.preset);
  });
  updateMode();

  const baseOf = id => state.base[id] || "on";
  const arkOf = id => state.ark[id] || "on";
  const kindOn = (o, k) => state.kinds[`${o}.${k}`] !== false;
  // A color may be a function, for one that differs in dark mode. A color
  // chosen in the panel is used in both.
  const hue = c => typeof c === "function" ? c() : c;
  const colorOf = (key, c) => state.colors[key] || hue(c);
  // How strongly a layer that covers areas shows, from 0.1 to 1.
  const opacityOf = key => (state.opacity[key] || 100) / 100;

  // --- the style ---
  // What each base layer looked like, to undo hiding, filtering and fading.
  let orig = new Map();
  const isArk = id => id.startsWith("ark-");
  const baseLayers = m => m.getStyle().layers.filter(l => !isArk(l.id));
  const OPACITY = { fill: ["fill-opacity"], line: ["line-opacity"], symbol: ["text-opacity", "icon-opacity"], circle: ["circle-opacity"], raster: ["raster-opacity"], background: [], "fill-extrusion": ["fill-extrusion-opacity"], hillshade: [] };
  function remember(m, l) {
    if (orig.has(l.id)) return orig.get(l.id);
    const o = { filter: m.getFilter(l.id), visibility: m.getLayoutProperty(l.id, "visibility") || "visible", paint: {} };
    for (const p of OPACITY[l.type] || []) o.paint[p] = m.getPaintProperty(l.id, p);
    orig.set(l.id, o);
    return o;
  }
  // Old-style filters (["==", "class", "rail"]) can't be mixed with expressions.
  const legacy = f => Array.isArray(f) && (["all", "any", "none"].includes(f[0]) ? f.slice(1).every(legacy) : typeof f[1] === "string" && !Array.isArray(f[1]));
  function without(f, values, property = "class") {
    if (!values.length) return f;
    const exclude = legacy(f) ? ["!in", property, ...values] : ["!", ["in", ["get", property], ["literal", values]]];
    return f ? ["all", f, exclude] : exclude;
  }
  const set = (fn, ...a) => { try { fn(...a); } catch (e) { console.warn("map layers:", e.message); } };
  // The first base layer drawn above a test: where Ark's own drawing goes.
  const firstOf = (m, test) => baseLayers(m).find(test)?.id;
  // An opacity times k. One that changes with zoom has each of its stops scaled,
  // since a zoom curve can't be wrapped in arithmetic.
  function scale(v, k) {
    if (k === 1) return v;
    if (v == null) return k;
    if (typeof v === "number") return v * k;
    if (Array.isArray(v) && v[0] === "interpolate") return v.map((x, i) => i >= 4 && i % 2 === 0 ? scale(x, k) : x);
    if (Array.isArray(v) && v[0] === "step") return v.map((x, i) => i >= 2 && i % 2 === 0 ? scale(x, k) : x);
    return ["*", v, k];
  }
  // A hex color with an alpha, for hillshading, which has no opacity of its own.
  const withAlpha = (hex, k) => k === 1 ? hex : `rgba(${[1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16)).join(",")},${k})`;

  const hiColor = new Map(); // the color each highlight was drawn in
  function applyBase(m) {
    const hiddenClasses = {}, hiddenLayers = new Set();
    if (searching) hiddenLayers.add("poi");
    for (const g of MAP_BASE_GROUPS) {
      if (baseOf(g.id) !== "off") continue;
      for (const sl of g.layers) {
        if (g.classes) (hiddenClasses[sl] ||= []).push(...g.classes);
        else hiddenLayers.add(sl);
      }
    }
    const fade = Math.max(10, Math.min(100, +state.fade || 100)) / 100;
    for (const l of baseLayers(m)) {
      const o = remember(m, l), sl = l["source-layer"] || "";
      const hidden = hiddenLayers.has(sl) || (!state.labels && l.type === "symbol");
      set(m.setLayoutProperty.bind(m), l.id, "visibility", hidden ? "none" : o.visibility);
      // The drinking-water overlay owns this POI, including its base-map fallback.
      const f = without(o.filter, hiddenClasses[sl] || []);
      const filter = sl === "poi" ? without(f, ["drinking_water"], "subclass") : f;
      if (JSON.stringify(m.getFilter(l.id)) !== JSON.stringify(filter)) set(m.setFilter.bind(m), l.id, filter);
      for (const p of Object.keys(o.paint)) {
        const v = o.paint[p];
        set(m.setPaintProperty.bind(m), l.id, p, scale(v, fade));
      }
    }
    // Highlights: the group drawn again over the base map, bold and bright.
    const under = firstOf(m, l => l.type === "symbol");
    for (const g of MAP_BASE_GROUPS) {
      const ids = [`ark-hi-${g.id}`, `ark-hi-${g.id}-line`, `ark-hi-${g.id}-glow`, `ark-hi-${g.id}-dot`];
      const on = baseOf(g.id) === "hi" && !(searching && g.id === "poi"), color = colorOf(`base.${g.id}`, g.color);
      if (on && m.getLayer(ids[0]) && hiColor.get(g.id) === color) continue;
      for (const id of ids) if (m.getLayer(id)) m.removeLayer(id);
      if (!on || !m.getSource("openmaptiles")) continue;
      hiColor.set(g.id, color);
      const src = { source: "openmaptiles" }, cls = g.classes ? ["in", ["get", "class"], ["literal", g.classes]] : null;
      const lines = ["match", ["geometry-type"], ["LineString", "MultiLineString"], true, false], polys = ["match", ["geometry-type"], ["Polygon", "MultiPolygon"], true, false];
      const w = g.width || 2.5, width = k => ["interpolate", ["linear"], ["zoom"], 5, w * k * 0.35, 10, w * k * 0.75, 16, w * k * 1.7];
      if (g.hi === "line") {
        const f = cls ? ["all", lines, cls] : lines;
        set(m.addLayer.bind(m), own({ id: ids[2], type: "line", ...src, "source-layer": g.layers[0], filter: f, layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": color, "line-width": width(2.4), "line-opacity": 0.2, "line-blur": 1.5 } }), under);
        set(m.addLayer.bind(m), own({ id: ids[0], type: "line", ...src, "source-layer": g.layers[0], filter: f, layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": color, "line-width": width(1) } }), under);
      } else if (g.hi === "fill") {
        set(m.addLayer.bind(m), own({ id: ids[0], type: "fill", ...src, "source-layer": g.layers[0], filter: polys, paint: { "fill-color": color, "fill-opacity": 0.5, "fill-outline-color": color } }), under);
        if (g.lines) set(m.addLayer.bind(m), own({ id: ids[1], type: "line", ...src, "source-layer": g.lines, filter: lines, layout: { "line-cap": "round" }, paint: { "line-color": color, "line-width": width(1) } }), under);
        // Points for when the areas are too small to see, or not in the tiles yet.
        if (g.dots) set(m.addLayer.bind(m), own({ id: ids[3], type: "circle", ...src, "source-layer": g.dots, paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 6, 5, 14, 8], "circle-color": color, "circle-stroke-color": "#fff", "circle-stroke-width": 1.5 } }));
      } else {
        set(m.addLayer.bind(m), own({ id: ids[0], type: "circle", ...src, "source-layer": g.layers[0], ...(g.id === "poi" ? { filter: without(null, ["drinking_water"], "subclass") } : {}),
          paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 5, 3, 14, 6], "circle-color": color, "circle-stroke-color": "#fff", "circle-stroke-width": 1.5 } }));
      }
    }
    // Ark's own drawing that belongs to a base group, such as trails.
    for (const g of MAP_BASE_GROUPS) for (const id of g.ark || []) if (m.getLayer(id)) set(m.setLayoutProperty.bind(m), id, "visibility", baseOf(g.id) === "off" ? "none" : "visible");
  }

  // Ark's layers: shown, hidden or highlighted, and narrowed to the kinds wanted.
  // An overlay's paint lists the color properties of its layers: one color, or
  // with kinds, a color for each kind. Chosen colors replace the style's own.
  const arkOrig = new Map();
  // The color expression for an overlay with a chosen color, or null to keep the style's.
  function colorsOf(o) {
    if (!o.kinds) return state.colors[`ark.${o.id}`] || null;
    if (!o.kinds.some(([k]) => state.colors[`ark.${o.id}.${k}`])) return null;
    return ["match", ["get", o.kindProp || "group"], ...o.kinds.flatMap(([k, , c]) => [k, colorOf(`ark.${o.id}.${k}`, c)]), hue(o.color)];
  }
  function applyArk(m) {
    for (const o of overlays) {
      const v = available.has(o.id) ? arkOf(o.id) : "on";
      const muted = searching && ["services", "outdoors", "drinking-water", "articles"].includes(o.id);
      if (o.symbols) o.symbols(m, Object.fromEntries(o.kinds.map(([k, , c]) => [k, colorOf(`ark.${o.id}.${k}`, c)])), v === "hi");
      const hidden = (o.kinds || []).filter(([k]) => !kindOn(o.id, k)).map(([k]) => k);
      for (const id of o.layers) {
        if (!m.getLayer(id)) continue;
        const fades = o.fade ? OPACITY[m.getLayer(id).type] || [] : [];
        if (!arkOrig.has(id)) arkOrig.set(id, { filter: m.getFilter(id), paint: Object.fromEntries([...Object.keys(o.hi?.[id] || {}), ...(o.paint?.[id] || []), ...fades].map(p => [p, m.getPaintProperty(id, p)])) });
        const a = arkOrig.get(id);
        set(m.setLayoutProperty.bind(m), id, "visibility", muted || v === "off" ? "none" : "visible");
        if (o.kinds && (!o.kindLayers || o.kindLayers.includes(id))) {
          const f = hidden.length ? ["!", ["in", ["get", o.kindProp || "group"], ["literal", hidden]]] : null;
          set(m.setFilter.bind(m), id, f ? (a.filter ? ["all", a.filter, f] : f) : a.filter);
        }
        for (const [p, hv] of Object.entries(o.hi?.[id] || {})) if (!fades.includes(p)) set(m.setPaintProperty.bind(m), id, p, v === "hi" ? hv : a.paint[p]);
        for (const p of fades) { const hv = o.hi?.[id]?.[p]; set(m.setPaintProperty.bind(m), id, p, scale(v === "hi" && hv !== undefined ? hv : a.paint[p], opacityOf(`ark.${o.id}`))); }
        const color = colorsOf(o);
        for (const p of o.paint?.[id] || []) set(m.setPaintProperty.bind(m), id, p, color || a.paint[p]);
      }
    }
  }

  // --- elevation ---
  const tileURL = `${location.origin}/api/terrain/tiles/{z}/{x}/{y}`;
  const RELIEF_ZOOM = 5, CONTOUR_ZOOM = 8; // relief tiles, and contour lines, start here
  const metric = () => typeof usesMiles !== "undefined" && !usesMiles;
  const contourInk = () => colorOf("contours", () => isDark() ? "#c9a27a" : "#9a6b3c");
  function applyTerrain(m) {
    if (!terrain) return;
    const dark = isDark(), dem = { type: "raster-dem", tiles: [tileURL], tileSize: 256, encoding: "terrarium", minzoom: RELIEF_ZOOM, maxzoom: terrain.maxZoom || 10 };
    if (!m.getSource("ark-dem")) { set(m.addSource.bind(m), "ark-dem", own(dem)); set(m.addSource.bind(m), "ark-dem3d", own(dem)); }
    if (!m.getSource("ark-contours")) set(m.addSource.bind(m), "ark-contours", own({ type: "geojson", data: { type: "FeatureCollection", features: [] } }));
    const relief = state.relief, contours = state.contours;
    if (!m.getLayer("ark-relief")) {
      set(m.addLayer.bind(m), own({ id: "ark-relief", type: "hillshade", source: "ark-dem" }),
        firstOf(m, l => ["water", "waterway", "transportation", "building"].includes(l["source-layer"])));
    }
    const shade = opacityOf("relief");
    for (const [p, c] of [["hillshade-shadow-color", dark ? "#000000" : "#3d3020"], ["hillshade-highlight-color", dark ? "#5a5a5a" : "#ffffff"], ["hillshade-accent-color", dark ? "#000000" : "#5b4a33"]])
      set(m.setPaintProperty.bind(m), "ark-relief", p, withAlpha(c, shade));
    set(m.setLayoutProperty.bind(m), "ark-relief", "visibility", relief === "off" ? "none" : "visible");
    set(m.setPaintProperty.bind(m), "ark-relief", "hillshade-exaggeration", relief === "hi" ? 0.75 : 0.35);
    const ink = contourInk();
    if (!m.getLayer("ark-contour")) {
      const under = firstOf(m, l => l["source-layer"] === "transportation");
      set(m.addLayer.bind(m), own({ id: "ark-contour", type: "line", source: "ark-contours", layout: { "line-join": "round" },
        paint: { "line-color": ink, "line-width": ["case", ["get", "index"], 1.1, 0.55], "line-opacity": ["case", ["get", "index"], 0.75, 0.5] } }), under);
      set(m.addLayer.bind(m), own({ id: "ark-contour-label", type: "symbol", source: "ark-contours", minzoom: 10.5, filter: ["get", "index"],
        layout: { "symbol-placement": "line", "text-field": ["concat", ["to-string", ["get", "level"]], ["get", "unit"]], "text-font": textFontOf(m), "text-size": 10, "symbol-spacing": 350, "text-max-angle": 30 },
        paint: { "text-color": ink, "text-halo-color": dark ? "#1d1c1a" : "#ffffff", "text-halo-width": 1.5 } }), firstOf(m, l => l.type === "symbol"));
    }
    for (const id of ["ark-contour", "ark-contour-label"]) set(m.setLayoutProperty.bind(m), id, "visibility", contours === "off" ? "none" : "visible");
    set(m.setPaintProperty.bind(m), "ark-contour", "line-color", ink);
    set(m.setPaintProperty.bind(m), "ark-contour-label", "text-color", ink);
    set(m.setPaintProperty.bind(m), "ark-contour", "line-width", contours === "hi" ? ["case", ["get", "index"], 2, 1.1] : ["case", ["get", "index"], 1.1, 0.55]);
    const lines = opacityOf("contours");
    set(m.setPaintProperty.bind(m), "ark-contour", "line-opacity", contours === "hi" ? 0.95 * lines : ["case", ["get", "index"], 0.75 * lines, 0.5 * lines]);
    set(m.setPaintProperty.bind(m), "ark-contour-label", "text-opacity", lines);
    if (typeof m.setTerrain === "function") {
      const want = !!state.terrain3d, has = !!m.getTerrain?.();
      if (want && !has) { set(m.setTerrain.bind(m), own({ source: "ark-dem3d", exaggeration: 1.4 })); if (m.getPitch() < 30) m.easeTo({ pitch: 60, duration: 800 }); }
      if (!want && has) { set(m.setTerrain.bind(m), null); m.easeTo({ pitch: 0, duration: 600 }); }
    }
  }
  function textFontOf(m) {
    for (const l of m.getStyle().layers) if (l.type === "symbol" && Array.isArray(l.layout?.["text-font"])) return l.layout["text-font"];
    return ["Noto Sans Regular"];
  }
  let contourRun = 0;
  async function loadContours() {
    const m = map(); if (!m || !terrain) return;
    const id = ++contourRun;
    const data = f => { try { m.getSource("ark-contours")?.setData(own({ type: "FeatureCollection", features: f })); } catch {} };
    if (state.contours === "off" || m.getZoom() < CONTOUR_ZOOM) { data([]); return; }
    const b = m.getBounds();
    const r = await fetch(`/api/terrain/contours?${new URLSearchParams({ bbox: [Math.max(b.getSouth(), -85), Math.max(b.getWest(), -180), Math.min(b.getNorth(), 85), Math.min(b.getEast(), 180)].map(x => x.toFixed(4)).join(","), zoom: m.getZoom().toFixed(1), units: metric() ? "m" : "ft" })}`).then(x => x.json()).catch(() => null);
    if (id !== contourRun || !r) return;
    const unit = metric() ? " m" : " ft";
    data((r.features || []).map(f => ({ ...f, properties: { ...f.properties, unit, level: f.properties.level.toLocaleString() } })));
  }
  async function checkTerrain() {
    const r = await fetch("/api/terrain").then(x => x.json()).catch(() => null);
    const had = !!terrain;
    terrain = r?.available ? r : null;
    if (!!terrain !== had) { if (map()) applyTerrain(map()); loadContours(); render(); }
  }

  // --- everything at once ---
  function attach() {
    attached = true;
    const m = map(); if (!m) return;
    orig = new Map(); arkOrig.clear();
    if (!m._arkLayersZoom) { m._arkLayersZoom = true; m.on("zoomend", () => { if (farKey() !== shownFar) render(); }); }
    apply(); render(); // the swatches follow a change of theme
    loadContours();
  }
  function apply() {
    const m = map(); if (!m) return;
    applyBase(m); applyArk(m); applyTerrain(m);
  }
  function change(fn, { refetch = false } = {}) {
    fn(); save(); apply(); render();
    if (refetch && map()) reload();
  }

  // --- the panel ---
  const SEG = [["off", "Hide"], ["on", "Show"], ["hi", "Highlight"]];
  const seg = (key, value) => `<div class="ml-seg" role="group">${SEG.map(([v, t]) => `<button type="button" data-l="${esc(key)}" data-v="${v}" class="${value === v ? "on" : ""}" aria-pressed="${value === v}">${t}</button>`).join("")}</div>`;
  // A swatch; given a key, it is a color picker.
  const sw = (color, title, key) => key ? `<input type="color" class="mm-sw ml-color" data-color="${esc(key)}" value="${esc(colorOf(key, color))}" title="Change the color of ${esc(title)}" aria-label="Color of ${esc(title)}">`
    : `<span class="mm-sw" style="background:${esc(hue(color))}"></span>`;
  const row = (key, title, color, value, extra = "", pick = "") => `<div class="ml-row ${value === "off" ? "is-off" : ""}">${sw(color, title, pick)}<span class="grow">${esc(title)}</span>${extra}${seg(key, value)}</div>`;
  // "Zoom in" beside a layer that is wanted but has nothing to draw this far out.
  const tooFar = (min, value) => !!min && value !== "off" && (map()?.getZoom() ?? 99) < min;
  const far = (min, value) => tooFar(min, value) ? `<span class="ml-far muted small" title="Shows from zoom ${min}; the map is at zoom ${Math.floor(map().getZoom())}">zoom in</span>` : "";
  const farKey = () => [tooFar(RELIEF_ZOOM, state.relief), tooFar(CONTOUR_ZOOM, state.contours), ...MAP_BASE_GROUPS.map(g => tooFar(g.minzoom, baseOf(g.id)))].join();
  let shownFar = "";
  // How see-through a layer that covers areas is; not offered while it is hidden.
  const opacityRow = (key, title, value) => {
    if (value === "off") return "";
    const n = Math.round(opacityOf(key) * 100);
    return `<label class="ml-range ml-opacity"><span class="muted small">Opacity</span><input type="range" min="10" max="100" step="5" value="${n}" data-opacity="${esc(key)}" aria-label="How strongly ${esc(title)} shows"><span class="muted small">${n}%</span></label>`;
  };
  function render() {
    if (panel.hidden) return;
    const arkRows = overlays.filter(o => available.has(o.id)).map(o => {
      const v = arkOf(o.id), kinds = o.kinds || [];
      const more = kinds.length ? `<button class="map-x" data-k="${esc(o.id)}" title="Choose which kinds" aria-label="Choose which kinds" aria-expanded="${open.has(o.id)}">${ic("sliders", "sm")}</button>` : "";
      const list = kinds.length && open.has(o.id) ? `<div class="ml-kinds">${kinds.map(([k, t, c]) => `<label class="check small"><input type="checkbox" data-kind="${esc(o.id)}.${esc(k)}" ${kindOn(o.id, k) ? "checked" : ""}>${sw(c, t, o.paint && `ark.${o.id}.${k}`)}<span>${esc(t)}</span></label>`).join("")}</div>` : "";
      return row(`ark.${o.id}`, o.title, o.color, v, more, o.paint && !kinds.length ? `ark.${o.id}` : "") + (o.fade ? opacityRow(`ark.${o.id}`, o.title, v) : "") + list;
    }).join("");
    shownFar = farKey();
    const scroll = panel.querySelector(".ml-body")?.scrollTop || 0; // redrawing keeps the place in the list
    panel.innerHTML = `<div class="map-head"><b>Layers</b><span class="grow"></span><button class="btn small" data-a="reset" title="Show the base map and Ark's layers as they were">Reset</button><button class="map-x" data-a="close" aria-label="Close">${ic("x", "sm")}</button></div>
      <div class="ml-mode">
        <label class="small" for="ml-mode">Mode</label><select id="ml-mode" data-a="mode" ${picker.disabled ? "disabled" : ""}>${modeOptions()}</select>
        <button class="btn small" data-a="save-mode" title="Save current layers as a mode">Save as…</button>
        <button class="map-x" data-a="delete-mode" aria-label="Delete mode" title="Delete mode" hidden>${ic("trash", "sm")}</button>
      </div>
      <div class="map-body ml-body">
        ${views.bar()}${views.section(seg, far)}
        <div class="ml-sec">Look</div>
        <label class="ml-range"><span>Base map</span><input type="range" min="10" max="100" step="5" value="${+state.fade || 100}" data-a="fade" aria-label="How strongly the base map shows"><span class="muted small" id="ml-fade">${+state.fade || 100}%</span></label>
        <label class="check small"><input type="checkbox" data-a="labels" ${state.labels ? "checked" : ""}><span>Map labels</span></label>
        ${terrain && typeof map()?.setTerrain === "function" ? `<label class="check small"><input type="checkbox" data-a="terrain3d" ${state.terrain3d ? "checked" : ""}><span>3D terrain <span class="muted">(drag with the right button or Control to tilt)</span></span></label>` : ""}
        <div class="ml-sec">Elevation</div>
        ${terrain ? row("relief", "Shaded relief", "#8c6a43", state.relief, far(RELIEF_ZOOM, state.relief)) + opacityRow("relief", "Shaded relief", state.relief)
          + row("contours", `Contour lines (${metric() ? "meters" : "feet"})`, contourInk(), state.contours, far(CONTOUR_ZOOM, state.contours), "contours") + opacityRow("contours", "Contour lines", state.contours)
          : `<p class="muted small">Add <b>Elevation and contour lines</b> in the <a href="#/library">Library</a> for shaded relief, contour lines, the height of any point and the climb along a path.</p>`}
        ${arkRows ? `<div class="ml-sec">From your collections</div>${arkRows}` : ""}
        <div class="ml-sec">Base map</div>
        ${MAP_BASE_GROUPS.map(g => row(`base.${g.id}`, g.title, g.color, baseOf(g.id), far(g.minzoom, baseOf(g.id)), `base.${g.id}`)).join("")}
      </div>`;
    updateMode();
    const body = panel.querySelector(".ml-body"); if (body) body.scrollTop = scroll;
  }
  panel.addEventListener("click", e => {
    if (views.event(e)) return;
    const b = e.target.closest("[data-l], [data-a], [data-k]"); if (!b) return;
    if (b.dataset.a === "close") { panel.hidden = true; panel.dispatchEvent(new Event("ark-close")); return; }
    if (b.dataset.a === "reset") return change(() => { state = blank(); }, { refetch: true });
    if (b.dataset.a === "save-mode") return saveMode();
    if (b.dataset.a === "delete-mode") return deleteMode();
    if (b.dataset.k) { open.has(b.dataset.k) ? open.delete(b.dataset.k) : open.add(b.dataset.k); return render(); }
    if (!b.dataset.l) return;
    const [kind, id] = b.dataset.l.includes(".") ? b.dataset.l.split(".") : [b.dataset.l, ""], v = b.dataset.v;
    if (kind === "base" || kind === "ark") change(() => {
      if (v === "on") delete state[kind][id]; else state[kind][id] = v;
    }, { refetch: kind === "ark" });
    else if (kind === "relief") change(() => { state.relief = v; });
    else if (kind === "contours") change(() => { state.contours = v; }, { refetch: true });
  });
  panel.addEventListener("input", e => {
    if (views.event(e)) return;
    const key = e.target.dataset.color;
    if (key) { state.colors[key] = e.target.value; save(); apply(); return; }
    const op = e.target.dataset.opacity;
    if (op) {
      state.opacity[op] = +e.target.value; save();
      const m = map(); if (m) op.startsWith("ark.") ? applyArk(m) : applyTerrain(m);
      e.target.nextElementSibling.textContent = `${e.target.value}%`;
      return;
    }
    if (e.target.dataset.a !== "fade") return;
    state.fade = +e.target.value; save(); if (map()) applyBase(map());
    const n = panel.querySelector("#ml-fade"); if (n) n.textContent = `${state.fade}%`;
  });
  panel.addEventListener("change", e => {
    if (views.event(e)) return;
    const t = e.target;
    if (t.dataset.a === "mode") return chooseMode(t.value);
    if (t.dataset.a === "labels") change(() => { state.labels = t.checked; });
    if (t.dataset.a === "terrain3d") change(() => { state.terrain3d = t.checked; });
    if (t.dataset.kind) change(() => { if (t.checked) delete state.kinds[t.dataset.kind]; else state.kinds[t.dataset.kind] = false; }, { refetch: true });
  });

  checkTerrain();
  return {
    attach, render, loadContours, checkTerrain,
    // Search pins temporarily replace background points of interest.
    // Keep the view settings intact, including edits made during a search.
    setSearching(on) {
      if (searching === on) return;
      searching = on;
      const m = map();
      if (m) { applyBase(m); applyArk(m); }
    },
    // The view changed: show the map as it says.
    useState(from) { state = clean(from); picker.disabled = false; updateMode(); if (map()) { apply(); reload(); } render(); },
    shown: id => !available.has(id) || arkOf(id) !== "off",
    setAvailable(id, yes) { if (available.has(id) === !!yes) return; yes ? available.add(id) : available.delete(id); apply(); render(); },
    terrain: () => terrain,
    contoursShown: () => !!terrain && state.contours !== "off",
  };
}
