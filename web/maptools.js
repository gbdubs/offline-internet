// Map tools: trails and outdoor overlay, quick markers and paths that can
// follow trails and roads, the maps people make (web/mapfiles.js, edited in
// web/mapedit.js) drawn as the map view says, and a USB GPS receiver.
// Everything is drawn with the map viewer's own engine; nothing is added to it.
"use strict";

const MAP_COLORS = ["#d9480f", "#1f6fd1", "#1b8a4b", "#9b3fc4", "#c2277a", "#0f8b8d", "#5b6472", "#b8860b"];
// Colors of Ark's map drawing that change in dark mode, shared by the map and
// the swatches in its Layers panel.
const tone = (light, dark) => () => isDark() ? dark : light;
const TONE = { article: tone("#3451b2", "#9db4ff"), land: tone("#7a5230", "#d9b38c"), store: tone("#0f7173", "#3fb8b9"), food: tone("#2b8a3e", "#69c97a"), health: tone("#c92a2a", "#ff8787") };
const FOLLOW_MODES = [["straight", "Straight lines"], ["trail", "Follow trails"], ["walk", "Follow streets on foot"], ["drive", "Follow roads by car"], ["bike", "Cycle"]];
// How far around a closure reaches, in meters: one road, or an area such as a fire.
const closedSizes = () => usesMiles
  ? [[30, "Just this road"], [400, "0.25 mile around"], [800, "0.5 mile around"], [1600, "1 mile around"], [3200, "2 miles around"], [8000, "5 miles around"], [16000, "10 miles around"]]
  : [[30, "Just this road"], [250, "250 m around"], [500, "500 m around"], [1000, "1 km around"], [3000, "3 km around"], [10000, "10 km around"], [20000, "20 km around"]];
const CLOSED_COLOR = "#c92a2a";
// The size last chosen, as the nearest that the list offers in these units.
const closedSize = () => {
  const want = +profileLocal.getItem("ark.mapClosedSize") || 30;
  return closedSizes().reduce((a, b) => Math.abs(b[0] - want) < Math.abs(a[0] - want) ? b : a)[0];
};
const closedLabel = m => m <= 40 ? "Closed road" : `Closed ${(closedSizes().find(s => s[0] === m)?.[1] || `${fmtDistance(m / 1000)} around`)}`;

function haversineKm(a, b) {
  const r = Math.PI / 180, x = Math.sin((b[0] - a[0]) * r / 2) ** 2 + Math.cos(a[0] * r) * Math.cos(b[0] * r) * Math.sin((b[1] - a[1]) * r / 2) ** 2;
  return 12742 * Math.asin(Math.min(1, Math.sqrt(x)));
}
// Shared by the overview, street maps, directions, GPS and radio profiles.
function fmtMeters(m) {
  return usesMiles ? `${Math.round(m / 0.3048).toLocaleString()} ft` : `${Math.round(m).toLocaleString()} m`;
}
function fmtDistance(km) {
  if (km < 0.1) return fmtMeters(km * 1000);
  const v = usesMiles ? km / 1.609344 : km;
  return `${v < 10 ? v.toFixed(1) : Math.round(v).toLocaleString()} ${usesMiles ? "mi" : "km"}`;
}
function fmtSpeed(kmh) {
  return usesMiles ? `${Math.round(kmh / 1.609344)} mph` : `${Math.round(kmh)} km/h`;
}
function fmtMinutes(minutes) {
  if (!minutes) return "";
  minutes = Math.max(1, Math.round(minutes));
  const h = Math.floor(minutes / 60), m = minutes % 60;
  return h ? `${h} h${m ? ` ${m} min` : ""}` : `${m} min`;
}
const lineOf = pts => ({ type: "LineString", coordinates: pts.map(p => [p[1], p[0]]) });
const ptOf = p => ({ type: "Point", coordinates: [p[1], p[0]] });
const polyOf = pts => ({ type: "Polygon", coordinates: [[...pts, pts[0]].map(p => [p[1], p[0]])] });
function circleOf(center, meters) {
  const out = [], lat = center[0] * Math.PI / 180;
  for (let i = 0; i <= 48; i++) {
    const a = i / 48 * 2 * Math.PI, dy = meters * Math.cos(a) / 111320, dx = meters * Math.sin(a) / (111320 * Math.cos(lat));
    out.push([center[1] + dx, center[0] + dy]);
  }
  return { type: "Polygon", coordinates: [out] };
}

// Round each scale independently and keep its length proportional to the
// distance across the full ruler at the center of the current view.
function mapScaleBars(meters) {
  if (!Number.isFinite(meters) || meters <= 0) return [];
  function bar(unit, size) {
    const limit = meters / size, base = 10 ** Math.floor(Math.log10(limit));
    const value = [5, 2, 1].find(n => n * base <= limit) * base;
    return { label: +value.toPrecision(2) + " " + unit, fraction: value / limit };
  }
  const metric = meters >= 1000 ? bar("km", 1000) : bar("m", 1);
  const imperial = meters >= 1609.344 ? bar("mi", 1609.344) : bar("ft", 0.3048);
  return usesMiles ? [imperial, metric] : [metric, imperial];
}

function mapScale(frame, map) {
  const doc = frame.contentDocument, key = document.createElement("div");
  key.className = "map-scale";
  key.innerHTML = `<div role="group" aria-label="Map scale"><span></span><span></span></div>
    <button popovertarget="map-credits" aria-label="Map credits and licensing" title="Map credits and licensing">${ic("info","sm")}</button>
    <div id="map-credits" popover role="region" aria-label="Map credits and licensing"></div>`;
  frame.after(key);
  const rows = key.querySelectorAll("span"), credits = key.querySelector("#map-credits");
  const attribution = doc.querySelector(".maplibregl-ctrl-attrib");
  const source = attribution?.querySelector(".maplibregl-ctrl-attrib-inner");
  if (source && credits.showPopover) {
    // Leave the original control in the viewer so it can update its sources
    // when layers change. Only carry text and web links into Ark.
    attribution.style.display = "none";
    credits.addEventListener("beforetoggle", e => {
      if (e.newState !== "open") return;
      function credit(node) {
        if (node.nodeType === 3) return esc(node.textContent);
        if (node.tagName === "A" && /^https?:/.test(node.href)) return `<a href="${esc(node.href)}">${esc(node.textContent)}</a>`;
        return Array.from(node.childNodes, credit).join("");
      }
      credits.innerHTML = credit(source);
    });
    const dismiss = () => { if (credits.matches(":popover-open")) credits.hidePopover(); };
    doc.addEventListener("pointerdown", dismiss, true);
    map.on("movestart", dismiss);
  } else key.querySelector("button").remove();
  const width = 90;
  let x, y;
  function resize() {
    x = frame.clientWidth / 2;
    y = frame.clientHeight / 2;
    update();
  }
  function update() {
    const a = map.unproject([x - width / 2, y]), b = map.unproject([x + width / 2, y]);
    const bars = mapScaleBars(a.distanceTo(b));
    bars.forEach(({ label, fraction }, i) => {
      if (rows[i].textContent !== label) rows[i].textContent = label;
      rows[i].style.setProperty("--length", Math.round(width * fraction) + "px");
    });
  }
  map.on("move", update);
  map.on("resize", resize);
  resize();
}

function waterAccessText(details) {
  return ({ public: "Mapped public access", permissive: "Permissive access (owner can withdraw it)", historical: "Former public outlet" })[details?.access] || "Public access unknown";
}

function mapTools({ view, book, host, nearby }) {
  // The maps people make: the list, folders and views, and what is drawn on
  // each map shown, kept until the map changes.
  const lib = { maps: [], folders: [], views: { active: "", views: [] }, shown: {}, icons: [] };
  const mapCache = new Map();
  let editing = null;
  let navigation = null, routeRun = 0;
  let tool = null, back = null, draft = null, gps = null, gpsTimer = 0, follow = false, recording = null, firstFix = true;
  host.insertAdjacentHTML("beforeend", `<div class="map-tools" role="toolbar" aria-label="Map tools">
      <button id="tgps" title="Where am I? (USB GPS receiver)" aria-label="Where am I">${ic("locate")}</button>
      <button id="tlay" title="Layers: choose what the map shows, highlight it, or fade the rest" aria-label="Layers">${ic("layers")}</button>
      <button id="tmark" title="Add a marker" aria-label="Add a marker">${ic("pin-plus")}</button>
      <button id="tpath" title="Draw a path or route" aria-label="Draw a path">${ic("route")}</button>
      <button id="tclose" title="Mark a road or area closed. Routes go around it." aria-label="Mark a road closed">${ic("block")}</button>
      <button id="tmine" title="Your maps: make, edit and choose which show" aria-label="Your maps">${ic("folder")}</button></div>
    <button class="map-mode" popovertarget="map-modes" disabled></button>
    <section id="map-modes" popover aria-label="Map modes"></section>
    <div class="map-mine" id="tpanel" data-resize="left" data-resize-key="map-mine" data-resize-min="260" data-resize-max="70%" data-resize-label="Drag to change the width of Your maps" hidden></div>
    <div class="map-edit" id="tedit" data-resize="right" data-resize-key="map-edit" data-resize-min="280" data-resize-max="70%" data-resize-label="Drag to change the width of the editor" hidden></div>
    <div class="map-mine map-layers" id="tlayers" data-resize="left" data-resize-key="map-layers" data-resize-min="280" data-resize-max="70%" data-resize-label="Drag to change the width of Layers" hidden></div>
    <div class="map-bottom"><div class="map-gps" id="tgpsbox" hidden></div><div class="map-draw" id="tdraw" hidden></div><div class="map-draw map-profile" id="tprof" hidden></div><div class="map-draw map-place" id="tplace" hidden></div><div class="map-draw" id="tedbar" hidden></div></div>`);
  const $t = s => host.querySelector(s);
  const btn = { gps: $t("#tgps"), lay: $t("#tlay"), mark: $t("#tmark"), path: $t("#tpath"), close: $t("#tclose"), mine: $t("#tmine") };
  const panel = $t("#tpanel"), editPanel = $t("#tedit"), editBar = $t("#tedbar"), bar = $t("#tdraw"), gpsBox = $t("#tgpsbox"), placeCard = $t("#tplace"), profBox = $t("#tprof"), layPanel = $t("#tlayers");
  const map = () => view.map();
  // The viewer runs in its own frame, and its workers only accept that frame's objects.
  const own = x => { const w = map()?.getContainer().ownerDocument.defaultView; return w ? w.JSON.parse(JSON.stringify(x)) : x; };

  // --- layers inside the viewer ---
  function textFont(m) {
    for (const l of m.getStyle().layers) if (l.type === "symbol" && Array.isArray(l.layout?.["text-font"])) return l.layout["text-font"];
    return ["Noto Sans Regular"];
  }
  const drinkingWaterTypes = ["Drinking water", "Bottle filler", "Mapped drinking water"];
  const waterInk = () => isDark() ? "#65cbd8" : "#086c7f";
  let waterAvailable = false;
  const allowedWaterAccess = key => ["in", ["coalesce", ["get", key], ""], ["literal", ["", "yes", "public", "designated", "permissive"]]];
  const baseWaterFilter = () => waterAvailable ? ["==", ["literal", 0], 1] : ["all",
    ["==", ["get", "subclass"], "drinking_water"],
    ["in", ["coalesce", ["get", "drinking_water"], ""], ["literal", ["", "yes"]]],
    ...["access", "foot", "drinking_water:access"].map(allowedWaterAccess),
    ...["access", "foot", "drinking_water"].map(key => ["!", ["has", key + ":conditional"]])];
  function addLayers() {
    const m = map();
    if (!m || m.getSource("ark-user")) return;
    const dark = isDark(), font = textFont(m), halo = dark ? "#1d1c1a" : "#ffffff", ink = dark ? "#f2efe8" : "#2a2824";
    const trail = dark ? "#ff9f6b" : "#b23a12";
    if (m.getSource("openmaptiles")) {
      const vis = "visible";
      m.addLayer(own({ id: "ark-trails", type: "line", source: "openmaptiles", "source-layer": "transportation", minzoom: 11,
        filter: ["match", ["get", "class"], ["path", "track"], true, false], layout: { visibility: vis, "line-cap": "round" },
        paint: { "line-color": ["match", ["get", "class"], "track", dark ? "#d9b38c" : "#8a5a2b", trail], "line-dasharray": [2, 1.4],
          "line-width": ["interpolate", ["linear"], ["zoom"], 11, 0.9, 14, 1.8, 17, 3], "line-opacity": ["interpolate", ["linear"], ["zoom"], 11, 0.18, 14, 0.36, 17, 0.85] } }));
      m.addLayer(own({ id: "ark-trail-names", type: "symbol", source: "openmaptiles", "source-layer": "transportation_name", minzoom: 12.5,
        filter: ["match", ["get", "class"], ["path", "track"], true, false],
        layout: { visibility: vis, "symbol-placement": "line", "text-field": ["get", "name"], "text-font": font, "text-size": 11, "symbol-spacing": 300 },
        paint: { "text-color": trail, "text-halo-color": halo, "text-halo-width": 1.6 } }));
      m.addLayer(own({ id: "ark-peaks", type: "circle", source: "openmaptiles", "source-layer": "mountain_peak", minzoom: 9,
        filter: ["match", ["get", "class"], ["peak", "volcano"], true, false], layout: { visibility: vis },
        paint: { "circle-radius": 3, "circle-color": dark ? "#e0c9a6" : "#6b4a2b", "circle-stroke-color": halo, "circle-stroke-width": 1 } }));
      m.addLayer(own({ id: "ark-peak-names", type: "symbol", source: "openmaptiles", "source-layer": "mountain_peak", minzoom: 10,
        filter: ["match", ["get", "class"], ["peak", "volcano"], true, false],
        layout: { visibility: vis, "text-field": ["case", ["has", "ele_ft"], ["concat", ["get", "name"], "\n", ["to-string", ["get", "ele_ft"]], " ft"], ["get", "name"]],
          "text-font": font, "text-size": 11, "text-offset": [0, 0.9], "text-anchor": "top" },
        paint: { "text-color": dark ? "#e0c9a6" : "#5a3d22", "text-halo-color": halo, "text-halo-width": 1.4 } }));
      const outdoor = ["camp_site", "caravan_site", "shelter", "wilderness_hut", "alpine_hut", "spring", "water_point", "toilets", "viewpoint", "waterfall", "hot_spring"];
      const color = ["match", ["get", "subclass"], ["spring", "water_point", "waterfall", "hot_spring"], "#1f6fd1", ["camp_site", "caravan_site"], "#1b8a4b",
        ["shelter", "wilderness_hut", "alpine_hut"], "#8a5a2b", "viewpoint", "#9b3fc4", "#5b6472"];
      m.addLayer(own({ id: "ark-outdoor", type: "circle", source: "openmaptiles", "source-layer": "poi", minzoom: 12,
        filter: ["match", ["get", "subclass"], outdoor, true, false], layout: { visibility: vis },
        paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 12, 2.5, 16, 5], "circle-color": color, "circle-stroke-color": halo, "circle-stroke-width": 1.2 } }));
      m.addLayer(own({ id: "ark-outdoor-names", type: "symbol", source: "openmaptiles", "source-layer": "poi", minzoom: 14,
        filter: ["match", ["get", "subclass"], outdoor, true, false],
        layout: { visibility: vis, "text-font": font, "text-size": 10.5, "text-offset": [0, 0.8], "text-anchor": "top", "text-optional": true,
          "text-field": ["coalesce", ["get", "name"], ["match", ["get", "subclass"], "water_point", "Water point", "spring", "Spring", "toilets", "Toilet", "shelter", "Shelter", ["camp_site"], "Campsite", ""]] },
        paint: { "text-color": color, "text-halo-color": halo, "text-halo-width": 1.4 } }));
    }
    for (const id of ["ark-user", "ark-closed", "ark-draft", "ark-gps", "ark-places", "ark-articles", "ark-lands", "ark-edit"]) m.addSource(id, own({ type: "geojson", data: { type: "FeatureCollection", features: [] } }));
    // Public lands: a light wash with an outline, colored by who manages them.
    // Wilderness, drawn over the land it lies in, gets a dashed outline.
    const landVis = "visible";
    const landColor = ["match", ["get", "group"], "forest", "#2f8f46", "park", "#1b6e5a", "blm", "#c79a1b", "refuge", "#2a7fb8", "wild", "#7a3fb0",
      "state", "#4f9d69", "tribe", "#9a6a3c", "closed", "#9a4b4b", "local", "#6aa84f", "#6f7b6a"];
    m.addLayer(own({ id: "ark-lands-fill", type: "fill", source: "ark-lands", filter: ["all", ["==", ["geometry-type"], "Polygon"], ["!=", ["get", "group"], "wild"]],
      layout: { visibility: landVis }, paint: { "fill-color": landColor, "fill-opacity": dark ? 0.16 : 0.13 } }));
    m.addLayer(own({ id: "ark-lands-line", type: "line", source: "ark-lands", filter: ["==", ["geometry-type"], "Polygon"], layout: { visibility: landVis, "line-join": "round" },
      paint: { "line-color": landColor, "line-width": ["interpolate", ["linear"], ["zoom"], 5, 0.6, 12, 1.6], "line-opacity": 0.8,
        "line-dasharray": ["case", ["==", ["get", "group"], "wild"], ["literal", [2, 1.5]], ["literal", [1, 0]]] } }));
    m.addLayer(own({ id: "ark-lands-name", type: "symbol", source: "ark-lands", minzoom: 6, filter: ["==", ["geometry-type"], "Point"],
      layout: { visibility: landVis, "text-field": ["get", "label"], "text-font": font, "text-size": ["interpolate", ["linear"], ["zoom"], 6, 10, 12, 12], "text-optional": true,
        "text-max-width": 9, "symbol-sort-key": ["-", 0, ["get", "acres"]], "text-letter-spacing": 0.02 },
      paint: { "text-color": landColor, "text-halo-color": halo, "text-halo-width": 1.6, "text-opacity": 0.9 } }));
    // Places from installed places sets, colored by what they are.
    const placeColor = ["match", ["get", "group"], "water", "#1f6fd1", "land", TONE.land(), "camp", "#1b8a4b", "hut", "#c2410c", "trail", "#b23a12", "climb", "#9b3fc4",
      "store", TONE.store(), "food", TONE.food(), "health", TONE.health(), "toilet", "#c2277a", "#5b6472"];
    // Stores and restrooms show whether or not the outdoors are.
    const service = ["in", ["get", "group"], ["literal", SERVICE_GROUPS]];
    const drinking = ["==", ["get", "group"], "drinking-water"];
    const outdoors = ["!", ["any", service, drinking]];
    m.addLayer(own({ id: "ark-places-dot", type: "circle", source: "ark-places", filter: outdoors, layout: { "circle-sort-key": ["get", "rank"] },
      paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 8, 2.5, 14, 5], "circle-color": placeColor, "circle-stroke-color": halo, "circle-stroke-width": 1.2 } }));
    m.addLayer(own({ id: "ark-places-name", type: "symbol", source: "ark-places", minzoom: 9, filter: outdoors, layout: {
      "text-field": ["get", "name"], "text-font": font, "text-size": 10.5, "text-offset": [0, 0.75], "text-anchor": "top", "text-optional": true, "symbol-sort-key": ["-", 0, ["get", "rank"]] },
      paint: { "text-color": placeColor, "text-halo-color": halo, "text-halo-width": 1.5 } }));
    // One collision box for the sign and its optional label. MapLibre keeps
    // higher-ranked places and reveals the others as the user zooms in.
    m.addLayer(own({ id: "ark-services-name", type: "symbol", source: "ark-places", filter: service,
      layout: { "icon-image": ["concat", "ark-service-", ["get", "sign"]], "icon-padding": 13,
        "icon-size": zr(12, 0.76, 16, 1.05),
        "text-field": ["step", ["zoom"], "", 15, ["get", "name"]], "text-font": font, "text-size": 11,
        "text-offset": [0, 1.1], "text-anchor": "top", "text-optional": true, "symbol-sort-key": ["-", 0, ["get", "rank"]] },
      paint: { "text-color": placeColor, "text-halo-color": halo, "text-halo-width": 1.5 } }));
    const waterDot = { "circle-radius": ["interpolate", ["linear"], ["zoom"], 11, 4, 16, 6], "circle-color": waterInk(),
      "circle-stroke-color": halo, "circle-stroke-width": 1.5 };
    m.addLayer(own({ id: "ark-water-dot", type: "circle", source: "ark-places", filter: drinking, minzoom: 11, paint: waterDot }));
    m.addLayer(own({ id: "ark-water-name", type: "symbol", source: "ark-places", filter: drinking, minzoom: 13, layout: {
      "text-field": ["get", "name"], "text-font": font, "text-size": 11, "text-offset": [0, 0.9], "text-anchor": "top", "text-optional": true },
      paint: { "text-color": waterInk(), "text-halo-color": halo, "text-halo-width": 1.5 } }));
    if (m.getSource("openmaptiles")) {
      m.addLayer(own({ id: "ark-water-base", type: "circle", source: "openmaptiles", "source-layer": "poi", minzoom: 12,
        filter: baseWaterFilter(), paint: { ...waterDot, "circle-opacity": 0.68 } }));
    }
    // Places that have an article: towns, landmarks, mountains, from installed encyclopedias.
    const artColor = TONE.article();
    m.addLayer(own({ id: "ark-articles-dot", type: "circle", source: "ark-articles",
      paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 4, 3, 14, 5.5], "circle-color": artColor, "circle-stroke-color": halo, "circle-stroke-width": 1.5 } }));
    m.addLayer(own({ id: "ark-articles-name", type: "symbol", source: "ark-articles", minzoom: 8, layout: {
      "text-field": ["get", "name"], "text-font": font, "text-size": 11, "text-offset": [0, 0.8], "text-anchor": "top", "text-optional": true, "symbol-sort-key": ["-", 0, ["get", "rank"]] },
      paint: { "text-color": artColor, "text-halo-color": halo, "text-halo-width": 1.6 } }));
    m.addLayer(own({ id: "ark-gps-area", type: "fill", source: "ark-gps", filter: ["==", ["geometry-type"], "Polygon"], paint: { "fill-color": "#1f6fd1", "fill-opacity": 0.13 } }));
    m.addLayer(own({ id: "ark-gps-track", type: "line", source: "ark-gps", filter: ["==", ["geometry-type"], "LineString"], paint: { "line-color": "#1f6fd1", "line-width": 3, "line-opacity": 0.7 } }));
    m.addLayer(own({ id: "ark-gps-dot", type: "circle", source: "ark-gps", filter: ["==", ["geometry-type"], "Point"], paint: { "circle-radius": 7, "circle-color": "#1f6fd1", "circle-stroke-color": "#fff", "circle-stroke-width": 2.5 } }));
    // Roads and areas marked closed: a red wash and dashed edge, and a dot to click.
    const op = k => ["*", k, ["coalesce", ["get", "op"], 1]];
    m.addLayer(own({ id: "ark-closed-fill", type: "fill", source: "ark-closed", filter: ["==", ["geometry-type"], "Polygon"], paint: { "fill-color": CLOSED_COLOR, "fill-opacity": op(dark ? 0.2 : 0.14) } }));
    m.addLayer(own({ id: "ark-closed-line", type: "line", source: "ark-closed", filter: ["==", ["geometry-type"], "Polygon"],
      paint: { "line-color": CLOSED_COLOR, "line-width": 2, "line-dasharray": [2, 1.5], "line-opacity": op(0.9) } }));
    m.addLayer(own({ id: "ark-closed-dot", type: "circle", source: "ark-closed", filter: ["==", ["geometry-type"], "Point"],
      paint: { "circle-radius": ["case", ["==", ["get", "sel"], 1], 9, 7], "circle-color": CLOSED_COLOR, "circle-stroke-color": "#fff", "circle-stroke-width": 2.5, "circle-opacity": op(1), "circle-stroke-opacity": op(1) } }));
    m.addLayer(own({ id: "ark-closed-name", type: "symbol", source: "ark-closed", filter: ["==", ["geometry-type"], "Point"], minzoom: 9,
      layout: { "text-field": ["get", "title"], "text-font": font, "text-size": 12, "text-offset": [0, 1.1], "text-anchor": "top", "text-optional": true },
      paint: { "text-color": dark ? "#ff8787" : CLOSED_COLOR, "text-halo-color": halo, "text-halo-width": 1.8, "text-opacity": op(1) } }));
    // The maps people make. Each feature carries how it looks: its color,
    // width, line style, fill and icon, and from the view, how strongly it
    // shows (op) and whether it is highlighted (hi).
    const poly = ["match", ["geometry-type"], ["Polygon", "MultiPolygon"], true, false], notPoint = ["!=", ["get", "kind"], "point"];
    const wz = (lo, hi) => ["interpolate", ["linear"], ["zoom"], 6, ["*", ["get", "w"], ["case", ["==", ["get", "hi"], 1], lo * 1.6, lo]], 16, ["*", ["get", "w"], ["case", ["==", ["get", "hi"], 1], hi * 1.6, hi]]];
    m.addLayer(own({ id: "ark-u-fill", type: "fill", source: "ark-user", filter: poly, paint: { "fill-color": ["get", "color"], "fill-opacity": ["get", "fill"] } }));
    m.addLayer(own({ id: "ark-u-glow", type: "line", source: "ark-user", filter: ["all", notPoint, ["==", ["get", "hi"], 1]], layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-color": ["get", "color"], "line-width": wz(2.6, 4.4), "line-opacity": ["*", 0.28, ["get", "op"]], "line-blur": 2 } }));
    m.addLayer(own({ id: "ark-u-casing", type: "line", source: "ark-user", filter: ["==", ["get", "kind"], "track"], layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-color": halo, "line-width": wz(1.25, 1.75), "line-opacity": ["*", 0.85, ["get", "op"]] } }));
    for (const [suffix, dash] of [["", ""], ["-dash", "dash"], ["-dot", "dot"]]) {
      m.addLayer(own({ id: `ark-u-line${suffix}`, type: "line", source: "ark-user", filter: ["all", notPoint, ["==", ["get", "dash"], dash]],
        layout: { "line-cap": dash === "dash" ? "butt" : "round", "line-join": "round" },
        paint: { "line-color": ["get", "color"], "line-width": wz(0.75, 1.2), "line-opacity": ["*", 0.92, ["get", "op"]], ...(dash ? { "line-dasharray": dash === "dash" ? [3, 2] : [0.01, 2] } : {}) } }));
    }
    m.addLayer(own({ id: "ark-u-line-name", type: "symbol", source: "ark-user", filter: ["match", ["get", "kind"], ["line", "track"], true, false], minzoom: 10,
      layout: { "symbol-placement": "line", "text-field": ["get", "title"], "text-font": font, "text-size": 12, "symbol-spacing": 400 },
      paint: { "text-color": ["get", "color"], "text-halo-color": halo, "text-halo-width": 2, "text-opacity": ["get", "op"] } }));
    // An area's name sits on one point inside it; labeling the shape itself names it once per tile.
    m.addLayer(own({ id: "ark-u-area-name", type: "symbol", source: "ark-user", filter: ["==", ["get", "kind"], "area-name"], minzoom: 8,
      layout: { "text-field": ["get", "title"], "text-font": font, "text-size": 12, "text-optional": true, "text-max-width": 10 },
      paint: { "text-color": ink, "text-halo-color": halo, "text-halo-width": 2, "text-opacity": ["get", "op"] } }));
    m.addLayer(own({ id: "ark-u-point", type: "circle", source: "ark-user", filter: ["==", ["get", "kind"], "point"],
      paint: { "circle-radius": ["case", ["==", ["get", "hi"], 1], 13, 11], "circle-color": ["get", "color"], "circle-stroke-color": ["case", ["==", ["get", "sel"], 1], ink, "#ffffff"],
        "circle-stroke-width": ["case", ["==", ["get", "sel"], 1], 3, 2], "circle-opacity": ["get", "op"], "circle-stroke-opacity": ["get", "op"] } }));
    m.addLayer(own({ id: "ark-u-icon", type: "symbol", source: "ark-user", filter: ["==", ["get", "kind"], "point"],
      layout: { "icon-image": ["concat", "ark-ic-", ["get", "icon"]], "icon-size": ["case", ["==", ["get", "hi"], 1], 1.15, 1], "icon-allow-overlap": true, "icon-ignore-placement": true },
      paint: { "icon-opacity": ["get", "op"] } }));
    m.addLayer(own({ id: "ark-u-point-name", type: "symbol", source: "ark-user", filter: ["==", ["get", "kind"], "point"],
      layout: { "text-field": ["get", "title"], "text-font": font, "text-size": 12, "text-offset": [0, 1.35], "text-anchor": "top", "text-optional": true },
      paint: { "text-color": ink, "text-halo-color": halo, "text-halo-width": 1.8, "text-opacity": ["get", "op"] } }));
    // The editor's handles: points to drag, points between to add one, the
    // line being drawn, and where the pointer snaps.
    const accent = "#d9480f";
    m.addLayer(own({ id: "ark-edit-fill", type: "fill", source: "ark-edit", filter: ["==", ["get", "h"], "pa"], paint: { "fill-color": accent, "fill-opacity": 0.12 } }));
    m.addLayer(own({ id: "ark-edit-line", type: "line", source: "ark-edit", filter: ["match", ["get", "h"], ["p", "t"], true, false], layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-color": accent, "line-width": ["case", ["==", ["get", "h"], "t"], 3.5, 2], "line-dasharray": ["literal", [2, 1.5]] } }));
    m.addLayer(own({ id: "ark-edit-mid", type: "circle", source: "ark-edit", filter: ["==", ["get", "h"], "m"],
      paint: { "circle-radius": 4.5, "circle-color": "#ffffff", "circle-stroke-color": accent, "circle-stroke-width": 1.5, "circle-opacity": 0.85 } }));
    m.addLayer(own({ id: "ark-edit-vtx", type: "circle", source: "ark-edit", filter: ["match", ["get", "h"], ["v", "d"], true, false],
      paint: { "circle-radius": ["case", ["==", ["get", "on"], 1], 8, 6], "circle-color": ["case", ["==", ["get", "on"], 1], accent, "#ffffff"], "circle-stroke-color": accent, "circle-stroke-width": 2.5 } }));
    m.addLayer(own({ id: "ark-edit-snap", type: "circle", source: "ark-edit", filter: ["==", ["get", "h"], "s"],
      paint: { "circle-radius": 10, "circle-opacity": 0, "circle-stroke-color": ["match", ["get", "how"], "map", "#1f6fd1", accent], "circle-stroke-width": 2.5 } }));
    addIcons(m);
    // Outline only connected route segments so a gap remains visibly dashed.
    m.addLayer(own({ id: "ark-route-border", type: "line", source: "ark-draft",
      filter: ["all", ["==", ["geometry-type"], "LineString"], ["==", ["get", "route"], true], ["==", ["get", "gap"], false]],
      layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": dark ? "#20385e" : "#164682", "line-width": 9 } }));
    m.addLayer(own({ id: "ark-draft-line", type: "line", source: "ark-draft", filter: ["==", ["geometry-type"], "LineString"], layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-color": ["coalesce", ["get", "color"], "#d9480f"], "line-width": ["case", ["has", "route"], 6, 4], "line-dasharray": ["case", ["get", "gap"], ["literal", [1, 1.5]], ["literal", [1, 0]]] } }));
    m.addLayer(own({ id: "ark-draft-point", type: "circle", source: "ark-draft", filter: ["==", ["geometry-type"], "Point"],
      paint: { "circle-radius": 5, "circle-color": "#fff", "circle-stroke-color": "#d9480f", "circle-stroke-width": 2.5 } }));
    m.addSource("ark-probe", own({ type: "geojson", data: { type: "FeatureCollection", features: [] } }));
    m.addLayer(own({ id: "ark-probe", type: "circle", source: "ark-probe", paint: { "circle-radius": 6, "circle-color": "#d9480f", "circle-stroke-color": "#fff", "circle-stroke-width": 2.5 } }));
    layers.attach();
    drawItems(); drawDraft(); drawGPS();
    if (navigation) navigation.redraw(); else { loadPlaces(); loadArticles(); loadLands(); }
    if (!m._arkPlaces) { m._arkPlaces = true; m.on("moveend", () => { if (navigation) return; clearTimeout(placesTimer); placesTimer = setTimeout(() => { loadPlaces(); loadArticles(); loadLands(); layers.loadContours(); if (Object.values(lib.shown).some(x => x.minZoom)) drawItems(); }, 250); }); }
  }
  // Fetches the places in view; the server decides which matter at this zoom.
  let placesTimer = 0, placesRun = 0;
  const PLACE_GROUPS = { water: "Spring Public spring Historic spring Hot spring Lake Reservoir Stream Waterfall Rapids Swamp Glacier", land: "Peak Range Ridge Cliff Rock pillar Arch Crater Lava field Valley Canyon Pass Basin Flat Bench Plain Arroyo Slope",
    camp: "Campground Camping area Dispersed camping", hut: "Hut Cabin Fire lookout", trail: "Trail Trailhead Mountain bike trail Mountain bike area Off-road route Off-road area", climb: "Climbing area",
    food: "Grocery Convenience store Coffee General store Fast food Restaurant Liquor store Farmers market Specialty food Food store Butcher Bakery Seafood market Produce market Water store",
    health: "Clinic Pharmacy Hospital Emergency room Urgent care Community health center",
    store: "Gas station Hardware Electronics Phone store Outdoor store Auto parts Car repair Farm supply Bank Post office Lodging Library Propane Pet store Veterinarian EV charging Clothing Bus station Laundry",
    toilet: "Toilet" };
  const serviceSigns = { store: ["store", "fuel", "book"], food: ["cart", "dining", "coffee"], health: ["medical"], toilet: ["restroom"] };
  const SERVICE_GROUPS = Object.keys(serviceSigns);
  const groupOf = t => drinkingWaterTypes.includes(t) ? "drinking-water" : Object.keys(PLACE_GROUPS).find(g => ` ${PLACE_GROUPS[g]} `.includes(` ${t} `)) || "other";
  async function loadPlaces() {
    const m = map(); if (!m) return;
    const id = ++placesRun;
    if (m.getZoom() < 8) { setData("ark-places", []); return; }
    const b = m.getBounds();
    const r = await fetch(`/api/places/view?${new URLSearchParams({ bbox: [b.getSouth(), b.getWest(), b.getNorth(), b.getEast()].map(x => x.toFixed(5)).join(","), zoom: m.getZoom().toFixed(1) })}`).then(x => x.json()).catch(() => null);
    if (id !== placesRun || !r?.places) return;
    waterAvailable = !!r.drinkingWater;
    if (m.getLayer("ark-water-base")) m.setFilter("ark-water-base", own(baseWaterFilter()));
    setData("ark-places", r.places.map(p => {
      const group = groupOf(p.type), signs = serviceSigns[group], icon = mapCategoryIcon(p.type);
      const sign = signs?.includes(icon) ? icon : signs?.[0];
      return { type: "Feature", properties: { name: p.name, type: p.type, source: p.source, lat: p.lat, lon: p.lon, group, sign, rank: p.rank || 0,
        ...(p.water ? { water: JSON.stringify(p.water) } : {}) }, geometry: ptOf([p.lat, p.lon]) };
    }));
  }
  // Articles about places in view. The button shows only when an installed
  // encyclopedia has places with coordinates.
  let articlesRun = 0;
  const shortTitle = t => t.replace(/ \([^)]*\)$/, "").replace(/, [^,]+$/, "");
  async function loadArticles() {
    const m = map(); if (!m) return;
    const id = ++articlesRun;
    if (!layers.shown("articles")) { setData("ark-articles", []); return; }
    const b = m.getBounds();
    const r = await fetch(`/api/map/articles?${new URLSearchParams({ bbox: [Math.max(b.getSouth(), -85), Math.max(b.getWest(), -180), Math.min(b.getNorth(), 85), Math.min(b.getEast(), 180)].map(x => x.toFixed(5)).join(","), zoom: m.getZoom().toFixed(1) })}`).then(x => x.json()).catch(() => null);
    if (id !== articlesRun || !r) return;
    layers.setAvailable("articles", r.available);
    setData("ark-articles", (r.articles || []).map(a => ({ type: "Feature", properties: { name: shortTitle(a.title), title: a.title, link: a.link, source: a.source, lat: a.lat, lon: a.lon, rank: a.rank || 0 }, geometry: ptOf([a.lat, a.lon]) })));
  }

  // Public lands in view. The button shows only when a lands file is installed.
  let landsRun = 0, landsAvailable = false;
  const LAND_GROUPS = { forest: ["National Forest", "National Grassland", "Forest Service land"], park: ["National Park", "National Monument", "National Recreation Area", "National Seashore", "National Lakeshore", "National Park Service land"],
    blm: ["BLM land", "National Conservation Area"], refuge: ["National Wildlife Refuge", "Fish and Wildlife Service land"], wild: ["Wilderness"],
    state: ["State Park", "State Forest", "State Wildlife Area", "State Recreation Area", "State Conservation Area", "State Trust Land", "State land"],
    tribe: ["Tribal land"], closed: ["Military land"], local: ["Local Park", "Local Recreation Area", "Local Conservation Area", "County land", "Regional park"] };
  const landGroup = k => Object.keys(LAND_GROUPS).find(g => LAND_GROUPS[g].includes(k)) || "other";
  // Big areas are named by what they are: "BLM land" says more than a field office's name.
  const landLabel = (name, kind) => kind === "BLM land" ? "BLM land" : name;
  async function loadLands() {
    const m = map(); if (!m) return;
    const id = ++landsRun;
    if (!layers.shown("lands")) { setData("ark-lands", []); return; }
    const b = m.getBounds();
    const r = await fetch(`/api/lands/view?${new URLSearchParams({ bbox: [Math.max(b.getSouth(), -85), Math.max(b.getWest(), -180), Math.min(b.getNorth(), 85), Math.min(b.getEast(), 180)].map(x => x.toFixed(4)).join(","), zoom: m.getZoom().toFixed(1) })}`).then(x => x.json()).catch(() => null);
    if (id !== landsRun || !r) return;
    landsAvailable = !!r.available;
    layers.setAvailable("lands", r.available);
    setData("ark-lands", (r.features || []).map(f => ({ ...f, properties: { ...f.properties, group: landGroup(f.properties.kind), label: landLabel(f.properties.name, f.properties.kind) } })));
  }
  // What public land a point is in, innermost first: "Indian Peaks Wilderness,
  // in Arapaho National Forest".
  const landsAt = (lat, lon) => fetch(`/api/lands/at?${new URLSearchParams({ lat, lon })}`).then(x => x.json()).then(r => r.areas || []).catch(() => []);
  function landNote(areas) {
    if (!areas.length) return "";
    const [first, ...rest] = areas;
    const rules = areas.some(a => a.kind === "Wilderness") ? " No motor vehicles or bicycles in wilderness." : "";
    return `${first.kind === first.name ? first.name : `${first.name} (${first.kind})`}${rest.length ? `, in ${rest.map(a => a.name).join(", in ")}` : ""}. ${first.access}.${rules}`;
  }

  // The card for something clicked on the map: a place from a places set, a
  // place with an article, or a name the map itself shows. It finds and
  // previews the article about it when there is one.
  let cardRun = 0;
  function showPlace(p) {
    const run = ++cardRun;
    if (p && options.pick([p.lat, p.lon], p.name === "Dropped pin" ? "" : p.name)) return;
    view.setSpot(p && !p.numbered ? { ...p, title: p.name } : null);
    if (!p) { placeCard.hidden = true; placeCard._p = null; return; }
    if (!options.visible() && !$t("#mfloat").hidden && !tool) $t("#mpanel").before(placeCard);
    else $t(".map-bottom").append(placeCard);
    placeCard.hidden = false;
    placeCard.scrollTop = 0;
    placeCard._p = p;
    renderCard(p);
    describe(p, run);
    elevationOf(p, run);
  }
  // The ground's height, when the elevation source is installed.
  async function elevationOf(p, run) {
    if (!layers.terrain() || p.elev !== undefined) return;
    const r = await getJSON(`/api/terrain/at?${new URLSearchParams({ lat: p.lat, lon: p.lon })}`);
    if (run !== cardRun) return;
    p.elev = r?.known ? fmtMeters(r.meters) : "";
    renderCard(p);
  }
  // A click away from labels drops a pin at the actual position.
  function pointCard(at) {
    showPlace({ name: "Dropped pin", type: "", source: "", lat: +at.lat.toFixed(5), lon: +at.lng.toFixed(5) });
  }
  function waterInfo(p) {
    const d = p.water;
    if (!d && !drinkingWaterTypes.includes(p.type) && !["Spring", "Hot spring", "Water point"].includes(p.type)) return [];
    const notes = [];
    if (d?.note) {
      notes.push(waterAccessText(d), d.note);
    } else if (d) {
      notes.push(`© OpenStreetMap contributors · Snapshot ${d.date || "date unknown"}`);
      notes.push(waterAccessText(d));
      if (d.bottle === "yes") notes.push("Bottle filling mapped");
      if (d.bottle === "no") notes.push("Mapped without bottle filling");
      if (d.seasonal && d.seasonal !== "no") notes.push(d.seasonal === "yes" ? "Seasonal" : `Seasonal · ${d.seasonal}`);
      if (d.fee) notes.push(({ yes: "Fee listed", no: "No fee listed" })[d.fee] || `Fee · ${d.fee}`);
      if (d.hours) notes.push(`Mapped hours · ${d.hours}`);
      if (d.wheelchair) notes.push(`Wheelchair access · ${d.wheelchair}`);
    } else if (p.type === "Mapped drinking water") {
      notes.push("Base map · Public access and snapshot date unknown");
    }
    notes.push("Check local advisories and signs before drinking. Contamination and outages can affect mapped sources.");
    return notes;
  }
  function renderCard(p) {
    const a = p.article;
    const address = arkAddress.format({ route: "maps", params: new URLSearchParams({ book, lat: p.lat, lon: p.lon, label: p.name, zoom: 15 }) });
    p.address = address;
    placeCard.innerHTML = `<div class="place-heading"><div class="grow"><h3>${esc(p.name)}</h3>
      <div class="small muted">${esc([...new Set([p.type, p.near, p.source].filter(Boolean))].join(" · "))}</div></div>
      <button class="map-x" data-p="close" aria-label="Close place details">${ic("x", "sm")}</button></div>
      <div class="map-gps-acts">${options.visible() ? `<button class="btn small primary" data-p="stop">${ic("plus", "sm")}Add stop</button>` :
        `<button class="btn small primary" data-p="route">${ic("directions", "sm")}Directions</button>
         <button class="btn small" data-p="from">${ic("flag","sm")}Start here</button>`}
        <button class="btn small" data-p="bookmark">${ic("bookmark","sm")}Bookmark</button></div>
      <div class="row wrap small"><button class="linkish" data-p="copy" title="Copy coordinates">${ic("copy", "sm")} ${esc(fmtCoords(p))}</button>
        ${p.elev ? `<span>Elevation ${esc(p.elev)}</span>` : ""}</div>
      ${p.land ? `<p class="small map-place-land">${esc(p.land)}</p>` : ""}
      ${waterInfo(p).map(s => `<div class="small map-place-land">${esc(s)}</div>`).join("")}
      ${a ? `<a class="place-article" href="${esc(resultHref(a))}">
        ${a.image ? `<img class="map-place-img" src="${esc(a.image)}" alt="">` : ""}
        <b>${ic("book","sm")} ${a.chain ? "About " + esc(shortTitle(a.title)) : "Read article"}</b>
        ${a.snippet ? `<span class="map-place-lead">${esc(a.snippet)}</span>` : ""}</a>` : p.looking ? '<span class="small muted">Looking for an article…</span>' : ""}
      ${!options.visible() ? `<div class="place-near small"><b>Search nearby</b><div class="row wrap">${["Gas", "Coffee", "Groceries", "Restroom"].map(q => `<button class="chip" data-p="near" data-near="${esc(q)}">${ic(mapCategoryIcon(q),"sm")}${esc(q)}</button>`).join("")}</div></div>` : ""}
      <div class="map-gps-acts"><button class="btn small" data-p="save">${ic("pin-plus","sm")}Save marker</button>
        <button class="btn small" data-p="link">${ic("link","sm")}Copy link</button>
        <a class="btn small" href="#/search?${esc(new URLSearchParams({ q:p.name }))}">${ic("library","sm")}Library</a></div>`;
  }
  const getJSON = u => fetch(u).then(x => x.ok ? x.json() : null).catch(() => null);
  async function describe(p, run) {
    if (!p.article && p.about) {
      p.looking = true; renderCard(p);
      const ask = chain => getJSON(`/api/map/about?${new URLSearchParams({ name: p.name, book, lat: p.lat, lon: p.lon, chain: chain ? "1" : "" })}`);
      let r = await ask(p.about.chain);
      if (!r?.article && p.about.thenChain && run === cardRun) r = await ask(true);
      if (run !== cardRun) return;
      p.looking = false;
      if (r?.article) p.article = { ...r.article, chain: !!(p.about.chain || p.about.thenChain) && !r.article.lat };
      renderCard(p);
    }
    const a = p.article;
    if (!a || a.snippet !== undefined) return;
    const peek = await getJSON(`/api/find/peek?${new URLSearchParams({ link: a.link, lead: "1" })}`);
    if (run !== cardRun) return;
    a.snippet = peek?.snippet || ""; a.image = peek?.image || "";
    renderCard(p);
  }
  // What a places-set point is worth looking up: chains by name, landmarks
  // near where they are, and not "Coffee" or "Restroom".
  function aboutPlace(p) {
    const g = groupOf(p.type);
    if (["toilet", "drinking-water"].includes(g) || p.name === p.type) return null;
    return { chain: ["store", "food", "health"].includes(g) && !["Library", "Hospital", "Farmers market"].includes(p.type) };
  }
  // A label drawn by the map itself: a town, a peak, a park, a shop.
  const MAP_LAYERS = new Set(["place", "poi", "mountain_peak", "water_name", "park", "aerodrome_label", "waterway"]);
  const words = s => String(s || "").replace(/_/g, " ").replace(/^./, c => c.toUpperCase());
  function mapThing(m, box, at) {
    const layers = m.getStyle().layers.filter(l => l.type === "symbol" && !l.id.startsWith("ark-")).map(l => l.id);
    const f = m.queryRenderedFeatures(box, { layers }).find(f => MAP_LAYERS.has(f.sourceLayer) && (f.properties["name:en"] || f.properties.name || f.properties.name_en));
    if (!f) return null;
    const pr = f.properties, pt = f.geometry?.type === "Point" ? f.geometry.coordinates : [at.lng, at.lat];
    const kind = f.sourceLayer === "mountain_peak" ? words(pr.class || "Peak") : words(pr.subclass && pr.subclass !== pr.class ? pr.subclass : pr.class || f.sourceLayer);
    return { name: pr["name:en"] || pr.name_en || pr.name, type: kind, source: "Map", lat: +pt[1].toFixed(5), lon: +pt[0].toFixed(5), about: { chain: false, thenChain: f.sourceLayer === "poi" } };
  }
  placeCard.addEventListener("click", async e => {
    const a = e.target.closest("[data-p]")?.dataset.p, p = placeCard._p; if (!a || !p) return;
    if (a === "close") showPlace(null);
    if (a === "copy" && await copyText(fmtCoords(p))) flashCopied(e.target.closest("button"));
    if (a === "link" && await copyText(p.address)) flashCopied(e.target.closest("button"));
    if (a === "near") nearby(e.target.closest("button").dataset.near, { lat: p.lat, lon: p.lon, zoom: 14 });
    if (a === "bookmark") {
      await api("/api/saved/bookmarks", { id: "", link: p.address, title: p.name, section: p.near || "", fraction: 0, page: 0, note: "" });
      toast("Bookmark saved");
    }
    if (a === "route" || a === "from") routeTo({ lat: p.lat, lon: p.lon, title: p.name }, a === "from");
    if (a === "stop") { showPlace(null); options.insert([p.lat, p.lon], p.name); }
    if (a === "save") { showPlace(null); saveFeature({ kind: "point", title: p.name, note: [[p.type, p.source].filter(Boolean).join(" · "), ...waterInfo(p)].filter(Boolean).join("\n"), points: [[p.lat, p.lon]] }); }
  });
  function setData(id, features) { try { map()?.getSource(id)?.setData(own({ type: "FeatureCollection", features })); } catch {} }
  // Rasterize the same SVG signs as the controls, at twice display size.
  let iconSyms = null;
  const iconsReady = fetch("/icons.svg").then(r => r.text()).then(t => { iconSyms = new DOMParser().parseFromString(t, "image/svg+xml"); }).catch(() => {});
  const signColors = new Map();
  function addIcon(m, id, name, color) {
    const sym = iconSyms.getElementById(`i-${name}`), exists = m.hasImage(id);
    if (!sym || (exists && (!color || signColors.get(id) === color))) return;
    const px = color ? 48 : 30;
    const c = document.createElement("canvas"); c.width = c.height = px;
    const g = c.getContext("2d");
    g.strokeStyle = "#fff"; g.lineCap = "round"; g.lineJoin = "round";
    if (color) {
      g.beginPath(); g.arc(24, 24, 22, 0, 2 * Math.PI);
      g.lineWidth = 2.5; g.fillStyle = color; g.fill(); g.stroke();
      const [r, green, b] = color.slice(1).match(/../g).map(x => parseInt(x, 16));
      if (r * 0.299 + green * 0.587 + b * 0.114 > 143) g.strokeStyle = "#16222a";
      g.translate(8, 8);
    }
    g.scale((color ? 32 : px) / 24, (color ? 32 : px) / 24); g.lineWidth = 2.2;
    for (const el of sym.children) {
      const a = n => +el.getAttribute(n) || 0;
      let p;
      if (el.tagName === "path") p = new Path2D(el.getAttribute("d"));
      else if (el.tagName === "circle") { p = new Path2D(); p.arc(a("cx"), a("cy"), a("r"), 0, 2 * Math.PI); }
      else if (el.tagName === "rect") { p = new Path2D(); p.roundRect ? p.roundRect(a("x"), a("y"), a("width"), a("height"), a("rx")) : p.rect(a("x"), a("y"), a("width"), a("height")); }
      if (p) g.stroke(p);
    }
    const image = { width: px, height: px, data: g.getImageData(0, 0, px, px).data };
    try {
      if (exists) m.updateImage(id, image);
      else m.addImage(id, image, { pixelRatio: 2 });
      if (color) signColors.set(id, color);
    } catch (e) { console.warn("map icon:", e.message); }
  }
  function addIcons(m) {
    if (!iconSyms) { iconsReady.then(() => { if (iconSyms && map() === m) { addIcons(m); drawItems(); } }); return; }
    for (const name of lib.icons.length ? lib.icons : ["pin"]) addIcon(m, `ark-ic-${name}`, name);
  }
  function serviceIcons(m, colors, highlighted) {
    if (!iconSyms) {
      iconsReady.then(() => { if (iconSyms && map() === m) serviceIcons(m, colors, highlighted); });
      return;
    }
    for (const [group, signs] of Object.entries(serviceSigns)) {
      for (const name of signs) addIcon(m, `ark-service-${name}`, name, colors[group]);
    }
    m.setLayoutProperty("ark-services-name", "icon-size", own(highlighted ? 1.2 : zr(12, 0.76, 16, 1.05)));
  }
  // Everything the view shows from the maps people make, and while editing,
  // the map being edited at full strength over the others.
  function drawItems() {
    const z = map()?.getZoom() ?? 0, user = [], closed = [], ed = editing, selId = ed?.selected();
    const put = (mapId, f, s, dim) => {
      if (f.hidden || !f.points?.length) return;
      const op = ((s.opacity || 100) / 100) * dim, hi = s.mode === "hi" || f.id === selId ? 1 : 0, sel = f.id === selId ? 1 : 0;
      const title = s.noLabels ? "" : f.title || "";
      if (f.kind === "closed") {
        closed.push({ type: "Feature", properties: { id: f.id, map: mapId, op, sel }, geometry: circleOf(f.points[0], f.meters || 30) },
          { type: "Feature", properties: { id: f.id, map: mapId, title, op, sel }, geometry: ptOf(f.points[0]) });
        return;
      }
      if ((f.kind === "area" && f.points.length < 3) || (f.kind !== "point" && f.points.length < 2)) return;
      const geometry = f.kind === "point" ? ptOf(f.points[0]) : f.kind === "area" ? polyOf(f.points) : lineOf(f.points);
      user.push({ type: "Feature", geometry, properties: { id: f.id, map: mapId, kind: f.kind, title, color: f.color || MAP_COLORS[0], op, hi, sel,
        w: f.width || { line: 3, track: 4, area: 2 }[f.kind] || 3, dash: f.dash || "", fill: ((f.fill ?? 25) / 100) * op, icon: f.icon || "pin" } });
      if (f.kind === "area" && title) {
        const c = f.points.reduce((a, p) => [a[0] + p[0] / f.points.length, a[1] + p[1] / f.points.length], [0, 0]);
        user.push({ type: "Feature", geometry: ptOf(c), properties: { id: f.id, map: mapId, kind: "area-name", title, op, hi: 0, sel: 0, dash: "none" } });
      }
    };
    for (const [id, s] of Object.entries(lib.shown)) {
      if (id === ed?.id || (s.minZoom && z < s.minZoom)) continue;
      for (const f of mapCache.get(id)?.features || []) put(id, f, s, ed ? 0.55 : 1);
    }
    if (ed) for (const f of ed.features()) put(ed.id, f, { mode: "on" }, 1);
    // Points last, so they sit on top of lines and areas.
    user.sort((a, b) => (a.properties.kind === "point") - (b.properties.kind === "point"));
    setData("ark-user", user); setData("ark-closed", closed);
  }
  // Routes go around the closures that show. When they change, the path being
  // drawn is worked out again.
  let closedSig = null;
  function noteClosures() {
    const list = [];
    for (const [id, s] of Object.entries(lib.shown)) if (!s.openClosures) for (const f of mapCache.get(id)?.features || []) if (f.kind === "closed" && !f.hidden) list.push([f.id, f.points, f.meters]);
    const sig = JSON.stringify(list);
    if (closedSig !== null && sig !== closedSig && tool === "path" && draft?.waypoints.length > 1) { navigation?.end(); reroute(); }
    closedSig = sig;
  }

  // --- the maps people make ---
  const mapColor = id => mapCache.get(id)?.features.find(f => f.color && f.kind !== "closed")?.color || MAP_COLORS[[...id].reduce((n, c) => n + c.charCodeAt(0), 0) % MAP_COLORS.length];
  function cache(m) { mapCache.set(m.id, { updated: m.updated, name: m.name, features: m.features || [] }); }
  async function fetchMap(id) {
    const m = await api(`/api/maps/map?${new URLSearchParams({ id })}`).catch(e => (toast(e.message, 4000), null));
    if (m) cache(m);
    return m;
  }
  // Fetches what is drawn on each map shown that changed, then draws them all.
  async function refreshShown({ closures = true } = {}) {
    await Promise.all(Object.keys(lib.shown).map(async id => {
      const info = lib.maps.find(m => m.id === id);
      if (info && mapCache.get(id)?.updated !== info.updated) await fetchMap(id);
    }));
    drawItems();
    if (closures) noteClosures();
  }
  async function load() {
    const r = await api("/api/maps").catch(() => null);
    if (!r) return;
    const firstLoad = !lib.views.views.length;
    Object.assign(lib, { maps: r.maps || [], folders: r.folders || [], views: r.views, icons: r.icons || [] });
    lib.shown = files.computeShown();
    if (firstLoad) {
      // The base map's look moves into the view the first time, from where it was kept before views.
      const v = files.active();
      if (v && !v.layers) { const old = profileLocal.getItem("ark.mapLayers"); if (old) { try { v.layers = JSON.parse(old); files.saveViews(); } catch {} } }
      layers.useState(v?.layers || null);
      const m = map(); if (m) addIcons(m);
    }
    await refreshShown();
    files.render(); layers.render();
  }
  // saveFeature saves something drawn with the quick tools, asking for its
  // name and which map it goes on.
  async function saveFeature(f) {
    let out = null;
    const isPoint = f.kind === "point", closedF = f.kind === "closed";
    const editable = lib.maps.filter(m => !m.source);
    const target = editable.find(m => m.id === profileLocal.getItem("ark.mapTarget")) || editable.find(m => lib.shown[m.id]) || null;
    const asked = modal({ title: isPoint ? "Save point" : "Save track", ok: "Save",
      body: `<label class="fld">Name<input id="mi-t" value="${esc(f.title || "")}" maxlength="200"></label>
        <label class="fld">Note<textarea id="mi-n" rows="2" maxlength="4000">${esc(f.note || "")}</textarea></label>
        <label class="fld">Map<select id="mi-m">${editable.map(m => `<option value="${esc(m.id)}" ${m === target ? "selected" : ""}>${esc(m.name)}</option>`).join("")}<option value="+" ${target ? "" : "selected"}>New map…</option></select></label>
        <input id="mi-nm" placeholder="Name of the new map" value="${target ? "" : "My map"}" ${target ? "hidden" : ""}>
        ${closedF ? "" : `<div class="map-swatches">${MAP_COLORS.map(c => `<label><input type="radio" name="mi-c" value="${c}" ${c === (f.color || MAP_COLORS[0]) ? "checked" : ""}><span style="background:${c}"></span></label>`).join("")}</div>`}`,
      onOk: r => { out = { title: $("#mi-t", r).value, note: $("#mi-n", r).value, map: $("#mi-m", r).value, newMap: $("#mi-nm", r).value.trim(), color: $("input[name=mi-c]:checked", r)?.value }; } });
    $("#mi-t")?.focus();
    if (await asked !== true || !out) return null;
    const feature = { ...f, title: out.title, note: out.note, color: out.color || f.color };
    if (isPoint && !feature.icon) feature.icon = "pin";
    return addToMap(feature, out.map === "+" ? null : out.map, out.newMap || "My map");
  }
  // addToMap puts a feature on a map (a new one when mapId is null) and shows it.
  async function addToMap(feature, mapId, newName = "My map") {
    if (editing && editing.id === mapId) { editing.addFeature(feature); toast("Added to the map you're editing"); return { id: mapId }; }
    const cur = mapId ? await fetchMap(mapId) : { name: newName, features: [] };
    if (!cur) return null;
    const saved = await api("/api/maps/map", { ...cur, features: [...(cur.features || []), feature] }).catch(e => (toast(e.message, 5000), null));
    if (!saved) return null;
    cache(saved);
    profileLocal.setItem("ark.mapTarget", saved.id);
    toast(`Saved to “${saved.name}”`);
    await load();
    files.ensureShown(saved.id);
    return saved;
  }
  function fitTo(points) {
    const m = map(); if (!m || !points?.length) return;
    if (points.length === 1) { m.flyTo({ center: [points[0][1], points[0][0]], zoom: Math.max(m.getZoom(), 14), duration: 700 }); return; }
    const lats = points.map(p => p[0]), lons = points.map(p => p[1]);
    m.fitBounds([[Math.min(...lons), Math.min(...lats)], [Math.max(...lons), Math.max(...lats)]], { padding: { top: 80, bottom: 120, left: editing ? Math.min(editPanel.offsetWidth + 40, 420) : 80, right: 80 }, maxZoom: 15, duration: 700 });
  }
  const fitBox = b => { if (b?.length === 4) fitTo(b[0] === b[2] && b[1] === b[3] ? [[b[0], b[1]]] : [[b[0], b[1]], [b[2], b[3]]]); };
  // What of the maps people make is under a point on the screen.
  const USER_LAYERS = ["ark-u-point", "ark-closed-dot", "ark-u-line", "ark-u-line-dash", "ark-u-line-dot", "ark-u-fill"];
  function featureAt(pt) {
    const m = map(); if (!m) return null;
    const box = [[pt.x - 5, pt.y - 5], [pt.x + 5, pt.y + 5]];
    const hit = m.queryRenderedFeatures(box, { layers: USER_LAYERS.filter(id => m.getLayer(id)) })
      .sort((a, b) => USER_LAYERS.indexOf(a.layer.id) - USER_LAYERS.indexOf(b.layer.id))[0];
    if (!hit) return null;
    const { id, map: mapId } = hit.properties;
    const list = editing?.id === mapId ? editing.features() : mapCache.get(mapId)?.features || [];
    const f = list.find(x => x.id === id);
    return f ? { ...f, map: mapId } : null;
  }
  // The card for something on one of the maps people make.
  function featureCard(f) {
    view.setSpot(null);
    const run = ++cardRun, info = lib.maps.find(m => m.id === f.map);
    $t(".map-bottom").append(placeCard);
    placeCard.hidden = false; placeCard._p = null;
    const meta = typeof featureMeta === "function" ? featureMeta(f) : "";
    placeCard.innerHTML = `<div class="grow"><b>${esc(f.title || (f.kind === "closed" ? closedLabel(f.meters) : `Untitled ${f.kind}`))}</b><div class="small muted">${esc([({ point: "Point", line: "Line", track: "Track", area: "Area", closed: "Closed" })[f.kind], meta, info ? `on ${info.name}` : ""].filter(Boolean).join(" · "))}</div>
      ${f.kind === "closed" ? `<p class="small map-place-land">Routes go around it while this map shows. Hide it or the map to route through.</p>` : ""}${f.note ? `<p class="map-place-lead">${esc(f.note)}</p>` : ""}</div>
      <div class="map-gps-acts">${!info?.source ? `<button class="btn small" data-f="edit">${ic("pencil", "sm")}Edit</button>` : ""}${f.kind === "point" ? `<button class="btn small" data-f="route">${ic("route", "sm")}${options.visible() ? "Add stop" : "Directions"}</button>` : ""}
        ${(f.kind === "line" || f.kind === "track") && layers.terrain() ? `<button class="btn small" data-f="profile">${ic("elevation", "sm")}Elevation</button>` : ""}${f.kind === "point" ? `<button class="btn small" data-f="copy">${ic("copy", "sm")}Copy coordinates</button>` : ""}
        ${f.kind === "closed" && !info?.source ? `<button class="btn small" data-f="reopen">Reopen</button>` : ""}<button class="map-x" data-f="close" aria-label="Close">${ic("x", "sm")}</button></div>`;
    placeCard.onclick = async e => {
      const a = e.target.closest("[data-f]")?.dataset.f; if (!a || run !== cardRun) return;
      placeCard.onclick = null;
      if (a !== "copy") showPlace(null);
      if (a === "edit") openEditor(f.map, { select: f.id });
      if (a === "route" && options.visible()) options.insert(f.points[0], f.title);
      else if (a === "route") routeTo({ lat: f.points[0][0], lon: f.points[0][1], title: f.title });
      if (a === "profile") { fitTo(f.points); showProfile(f.points, f.title); }
      if (a === "copy" && await copyText(fmtCoords({ lat: f.points[0][0], lon: f.points[0][1] }))) flashCopied(e.target.closest("button"));
      if (a === "reopen") {
        const m = await fetchMap(f.map); if (!m) return;
        const saved = await api("/api/maps/map", { ...m, features: m.features.filter(x => x.id !== f.id) }).catch(err => (toast(err.message), null));
        if (saved) { cache(saved); toast("Reopened. Routes can use it again."); load(); }
      }
    };
  }
  // Marks a road or area closed where the map was clicked, on the map last
  // saved to. A single road is snapped to the nearest road, so the closure sits on it.
  async function markClosed(p) {
    const meters = closedSize();
    let at = p;
    if (meters <= 40) {
      const s = await fetch(`/api/map/snap?${new URLSearchParams({ book, mode: "drive", lat: p[0], lon: p[1] })}`).then(x => x.json()).catch(() => null);
      if (s?.found && s.meters < 100) at = [s.lat, s.lon];
    }
    const shown = lib.maps.filter(m => !m.source && lib.shown[m.id]);
    const target = shown.find(m => m.id === profileLocal.getItem("ark.mapTarget")) || shown[0];
    const saved = await addToMap({ kind: "closed", title: "", points: [at], meters }, target?.id || null, "Closures");
    if (!saved) return;
    toast(`Marked closed on “${saved.name}”. Routes go around it. Click its red dot to change or reopen it.`, 5000);
    if (back === "path") { back = null; setTool("path", true); } else setTool(null);
  }
  function modalClick() {}

  // --- editing a map ---
  let opening = false;
  async function openEditor(id, opts = {}) {
    if (opening || editing?.id === id) return;
    opening = true;
    try { await startEditor(id, opts); } finally { opening = false; }
  }
  async function startEditor(id, opts) {
    if (editing) await editing.close();
    if (editing) return; // still editing, after a failed save
    const data = await fetchMap(id);
    if (!data) return;
    if (data.source) return toast("Use Make an editable copy in Your maps to edit this file.");
    await view.ready;
    setTool(null); showPlace(null);
    panel.hidden = true; btn.mine.classList.remove("on");
    host.classList.add("editing");
    editing = mapEditor(ctx, data, opts);
    drawItems();
    // Go to the map when none of it is in sight.
    const b = data.bounds, m = map();
    if (!opts.select && b?.length === 4 && m && !m.getBounds().intersects?.([[b[1], b[0]], [b[3], b[2]]]) && !m.getBounds().contains([(b[1] + b[3]) / 2, (b[0] + b[2]) / 2])) fitBox(b);
    const h = new URLSearchParams(location.hash.split("?")[1] || ""); h.set("edit", id);
    history.replaceState(null, "", `#/maps?${h}`);
  }
  function editorClosed(id) {
    editing = null;
    host.classList.remove("editing");
    const h = new URLSearchParams(location.hash.split("?")[1] || ""); h.delete("edit");
    history.replaceState(null, "", `#/maps?${h}`);
    load().then(() => files.ensureShown(id));
  }

  // --- elevation profile of a path ---
  let profRun = 0, prof = null, profDraft = false;
  async function showProfile(points, title, ofDraft = false) {
    const run = ++profRun;
    profDraft = ofDraft;
    if (!points || points.length < 2) { profBox.hidden = true; prof = null; setData("ark-probe", []); return; }
    profBox.hidden = false;
    profBox.innerHTML = `<span class="small muted grow">Measuring the climb…</span><button class="map-x" data-pr="close" aria-label="Close">${ic("x", "sm")}</button>`;
    const r = await api("/api/terrain/profile", { path: points }).catch(() => null);
    if (run !== profRun) return;
    const pr = r?.profile;
    if (!pr?.points?.length) { profBox.innerHTML = `<span class="small grow">No elevation is known along this path.</span><button class="map-x" data-pr="close" aria-label="Close">${ic("x", "sm")}</button>`; return; }
    // Distances along the path, to find where a point of the chart is on the map.
    const along = [0];
    for (let i = 1; i < points.length; i++) along.push(along[i - 1] + haversineKm(points[i - 1], points[i]) * 1000);
    prof = { points, along, pr };
    const W = 600, H = 120, pad = 2, lo = pr.low, hi = Math.max(pr.high, pr.low + 10), len = Math.max(pr.length, 1);
    const x = d => pad + (d / len) * (W - 2 * pad), y = h => H - pad - ((h - lo) / (hi - lo)) * (H - 2 * pad - 14);
    const line = pr.points.map(([d, h], i) => `${i ? "L" : "M"}${x(d).toFixed(1)} ${y(h).toFixed(1)}`).join("");
    const grade = pr.length ? Math.round((pr.gain + pr.loss) / pr.length * 1000) / 10 : 0;
    profBox.innerHTML = `<div class="prof-head"><b>${esc(title || "Elevation")}</b><span class="small muted">${esc(fmtDistance(pr.length / 1000))} · climbs <b>${esc(fmtMeters(pr.gain))}</b> · descends <b>${esc(fmtMeters(pr.loss))}</b> · ${esc(fmtMeters(pr.low))} to ${esc(fmtMeters(pr.high))}${grade ? ` · ${grade}% average grade` : ""}${pr.covered ? "" : " · elevation not known for all of it"}</span>
        <span class="grow"></span><button class="map-x" data-pr="close" aria-label="Close">${ic("x", "sm")}</button></div>
      <div class="prof-chart"><svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="Elevation along the path"><path class="prof-area" d="${line}L${x(len).toFixed(1)} ${H}L${x(0).toFixed(1)} ${H}Z"/><path class="prof-line" d="${line}" vector-effect="non-scaling-stroke"/><line class="prof-cursor" x1="0" x2="0" y1="0" y2="${H}" vector-effect="non-scaling-stroke" visibility="hidden"/></svg>
        <span class="prof-y hi">${esc(fmtMeters(pr.high))}</span><span class="prof-y lo">${esc(fmtMeters(pr.low))}</span><span class="prof-tip small" hidden></span></div>`;
  }
  // Where on the map a distance along the profiled path falls.
  function probeAt(d) {
    const { points, along } = prof;
    let i = along.findIndex(a => a >= d);
    if (i <= 0) return points[i < 0 ? points.length - 1 : 0];
    const f = (d - along[i - 1]) / Math.max(along[i] - along[i - 1], 1e-9);
    return [points[i - 1][0] + (points[i][0] - points[i - 1][0]) * f, points[i - 1][1] + (points[i][1] - points[i - 1][1]) * f];
  }
  profBox.addEventListener("click", e => { if (e.target.closest("[data-pr=close]")) showProfile(null); });
  profBox.addEventListener("mousemove", e => {
    const svg = profBox.querySelector(".prof-chart svg"); if (!svg || !prof) return;
    const r = svg.getBoundingClientRect(), f = Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)), d = f * prof.pr.length;
    const pts = prof.pr.points, k = pts.reduce((b, p, i) => Math.abs(p[0] - d) < Math.abs(pts[b][0] - d) ? i : b, 0);
    const c = svg.querySelector(".prof-cursor"), W = svg.viewBox.baseVal.width;
    c.setAttribute("x1", f * W); c.setAttribute("x2", f * W); c.setAttribute("visibility", "visible");
    const tip = profBox.querySelector(".prof-tip");
    tip.hidden = false; tip.textContent = `${fmtMeters(pts[k][1])} · ${fmtDistance(pts[k][0] / 1000)}`;
    tip.style.left = `${Math.min(Math.max(e.clientX - r.left, 40), r.width - 40)}px`;
    setData("ark-probe", [{ type: "Feature", properties: {}, geometry: ptOf(probeAt(d)) }]);
  });
  profBox.addEventListener("mouseleave", () => {
    profBox.querySelector(".prof-cursor")?.setAttribute("visibility", "hidden");
    const tip = profBox.querySelector(".prof-tip"); if (tip) tip.hidden = true;
    setData("ark-probe", []);
  });
  const draftPoints = () => {
    const points = [];
    for (const s of draft?.segs || []) for (const p of s.points) if (!points.length || points.at(-1)[0] !== p[0] || points.at(-1)[1] !== p[1]) points.push(p);
    return points;
  };

  // --- drawing ---
  function drawDraft(preview, stops) {
    if (navigation) return;
    if (!draft) { setData("ark-draft", []); return; }
    if (options.visible()) tripPins();
    const f = [];
    if (!preview && options.visible()) (draft.routes || []).forEach((r, i) => {
      if (i !== draft.choice) f.push({ type: "Feature", properties: { choice: i, gap: false, color: MAP_COLORS[6] }, geometry: lineOf(r.points) });
    });
    for (const s of preview || draft.segs) f.push({ type: "Feature", properties: { gap: !!s.gap, ...(options.visible() ? { route: true, color: isDark() ? "#60aeff" : "#3584f4" } : { color: draft.color }) }, geometry: lineOf(s.points) });
    for (const { point, pin } of tripOffsets(preview || draft.segs, stops || draft.waypoints)) {
      f.push({ type: "Feature", properties: { gap: true, color: MAP_COLORS[6] }, geometry: lineOf([point, pin]) },
        { type: "Feature", properties: {}, geometry: ptOf(point) });
    }
    (stops || draft.waypoints).forEach(p => f.push({ type: "Feature", properties: {}, geometry: ptOf(p) }));
    setData("ark-draft", f);
  }
  function meters() { return draft ? draft.segs.reduce((n, s) => n + s.meters, 0) : 0; }
  function minutes() { return draft ? draft.segs.reduce((n, s) => n + (s.minutes || 0), 0) : 0; }
  function renderBar(preview) {
    if (!tool) { bar.hidden = true; return; }
    bar.hidden = false;
    const mode = draft?.mode || profileLocal.getItem("ark.mapFollow") || "trail";
    const select = `<select id="dmode" aria-label="How lines follow the map">${FOLLOW_MODES.map(([id, t]) => `<option value="${id}" ${id === mode ? "selected" : ""}>${t}</option>`).join("")}</select>`;
    if (tool === "closed") {
      const size = closedSize();
      bar.innerHTML = `<span class="small grow"><b>Click a road</b> to mark it closed, or the middle of an area such as a fire. Routes will go around it.</span>
        <select id="dclosed" aria-label="How much is closed">${closedSizes().map(([m, t]) => `<option value="${m}" ${m === size ? "selected" : ""}>${esc(t)}</option>`).join("")}</select>
        <button class="btn small" data-d="cancel">${back === "path" ? "Back to the path" : "Cancel"}</button>`;
      return;
    }
    if (tool === "marker") {
      bar.innerHTML = `<span class="small"><b>Click the map</b> to place a marker.</span><label class="check small"><input type="checkbox" id="dsnap" ${profileLocal.getItem("ark.mapSnap") === "on" ? "checked" : ""}><span>Snap to nearest trail or road</span></label><button class="btn small" data-d="cancel">Cancel</button>`;
      return;
    }
    const n = draft?.waypoints.length || 0, segs = draft?.segs || [];
    const blocked = segs.filter(s => s.blocked).length, gaps = segs.filter(s => s.gap && !s.blocked).length;
    const problem = mode !== "straight" && n > 1 && !draft.busy ? navProblem(segs, draft.waypoints) : "";
    const notes = [draft?.error ? esc(draft.error) : esc(problem || tripOffsetNote(segs, draft.waypoints)), segs[0]?.provider && esc(networkNames[segs[0].provider] + " · " + segs[0].guidance + " · © OpenStreetMap contributors, ODbL"), tripVia(segs) && `via ${esc(tripVia(segs))}`, segs.some(s => s.avoided) && "excludes marked closures", segs.some(s => s.inside) && "starts or ends inside a closed area, and leaves it the shortest way",
      blocked && `<span class="warn-text">closed roads block ${blocked === 1 ? "a stretch" : `${blocked} stretches`}, drawn straight</span>`,
      gaps && `<span class="warn-text">${gaps} straight where no connection was found</span>`].filter(Boolean);
    bar.innerHTML = `${select}<span class="small grow">${n < 2 ? "<b>Click the map</b> to add points." : `<b>${esc(fmtDistance(meters() / 1000))}</b>${minutes() ? ` · about ${fmtMinutes(minutes())}` : ""}${notes.map(x => ` · ${x}`).join("")}`}${draft?.busy ? " <span class='muted'>Finding the way…</span>" : ""}</span>
      ${!preview && mode !== "straight" && n > 1 && !draft.busy && !problem ? `
        <button class="btn small" data-d="directions">${ic("list", "sm")}${esc(directionsLabel(segs))}</button>
        <button class="btn small primary" data-d="navigate" hidden>${ic("compass", "sm")}Navigate</button>` : ""}
      ${mode !== "straight" ? `<button class="btn small" data-d="options">Trip options</button><button class="btn small" data-d="close" title="Mark a road or area closed, and route around it">${ic("block", "sm")}Closed road</button>` : ""}
      ${layers.terrain() && n > 1 ? `<button class="btn small" data-d="profile" title="Elevation along this path">${ic("elevation", "sm")}Elevation</button>` : ""}<button class="btn small" data-d="undo" ${n ? "" : "disabled"} title="Undo the last point" aria-label="Undo the last point">${ic("undo", "sm")}</button><button class="btn small" data-d="cancel">Cancel</button><button class="btn small primary" data-d="save" ${n > 1 ? "" : "disabled"}>Save</button>`;
    updateNavigationButton();
  }
  async function trackLegsFor(waypoints, mode) {
    const d = { waypoints };
    await routeDraft(d, book, mode, () => {}, { alternatives: 0 });
    if (d.error) toast(d.error + ". Drawn straight.", 5000);
    else if (d.segs.some(s => s.gap)) toast("No connection for part of this track. Gaps are drawn straight.", 5000);
    return d.segs;
  }
  async function addWaypoint(p) {
    draft.bend = null;
    draft.waypoints.push(p);
    if (draft.destination && draft.waypoints.length > 2) draft.destination = "";
    await reroute();
    if (draft && profDraft && !profBox.hidden) showProfile(draftPoints(), "This path", true);
  }
  async function reroute(keepView = false) {
    const d = draft;
    if (!d) return;
    routeRun++;
    await routeDraft(d, book, d.mode || profileLocal.getItem("ark.mapFollow") || "trail", () => {
      if (draft === d) {
        drawDraft(); renderBar(); options.render();
        if (!d.busy && options.visible() && !options.searching() && keepView !== true) fitTrip();
      }
    });
  }
  const coverage = offlineCoverage({ host, book, map, installed: reroute, mode: () => draft?.mode,
    trip: () => draftPoints().length ? draftPoints() : draft?.waypoints || [],
    gps: async () => { gpsOn(); return gps?.fix && [gps.fix.lat, gps.fix.lon]; } });
  let matchPins = [];
  function tripPins() {
    if (matchPins.length || options.searching()) return view.setTripPins(matchPins);
    const list = tripStops(draft);
    view.setTripPins(list.flatMap((s, i) => s ? [{
      lat: s.point[0], lon: s.point[1], title: tripLabel(s), number: i + 1,
      color: i === list.length - 1 ? PIN_COLORS[0] : PIN_COLORS[1], pick: () => options.editSlot(i), move: p => options.moveSlot(i, p),
    }] : []));
  }
  function fitTrip(segs = draft?.segs, stops = draft?.waypoints, zoom = 11) {
    const m = map();
    if (!m || !stops?.length) return;
    const points = stops.concat((segs || []).flatMap(s => s.points));
    const bounds = points.reduce(([w,s,e,n], [y,x]) => [Math.min(w,x), Math.min(s,y), Math.max(e,x), Math.max(n,y)], [180,90,-180,-90]);
    const [w,s,e,n] = bounds, drawer = $t(".trip-panel");
    const narrow = host.clientWidth <= 760;
    const padding = { top: narrow ? drawer.offsetHeight + 54 : 72, bottom: Math.min(88, host.clientHeight * 0.13),
      left: narrow ? 35 : drawer.offsetWidth + 68, right: narrow ? 72 : 132 };
    if (w === e && s === n) {
      m.flyTo({ center: [w,s], offset: [(padding.left-padding.right)/2, (padding.top-padding.bottom)/2], zoom: Math.max(m.getZoom(), zoom), duration: 450 });
    } else m.fitBounds([[w,s],[e,n]], { padding, maxZoom: 15, duration: 550 });
  }
  const options = tripPanel(host, book, () => draft, reroute, (preview, stops) => {
    routeRun++;
    drawDraft(preview, stops); renderBar(preview);
    if (preview) fitTrip(preview, stops);
  }, corridor => coverage.open(corridor), {
    fit: () => fitTrip(),
    gps: () => { gpsOn(); return gps?.fix && [gps.fix.lat, gps.fix.lon]; },
    highlight: i => view.highlight(i, true),
    fitPlaces(places) {
      const group = mapResultGroup(places);
      fitTrip([], group.map(p => [p.lat, p.lon]), Math.min(14, group[0].zoom || 14));
    },
    search(q, signal, live, useMap) {
      const fix = !useMap && /\b(?:near|around) me$/i.test(q) && gps?.fix;
      const center = fix ? { lat: fix.lat, lon: fix.lon, zoom: 14 } : view.view();
      return tripMapSearch(book, center, q, signal, live);
    },
    visible(on) {
      showPlace(null);
      if (!on) view.setTripPins(null);
      drawDraft();
    },
    markers(list, select, active) {
      matchPins = list.map((p, i) => ({ lat: p.point[0], lon: p.point[1], title: p.name || p.kind,
        color: PIN_COLORS[0], result: true, active: i === active, pick: () => select(i) }));
      tripPins();
    },
    actions(d, guide) {
      return `${guide ? `<button class="btn small primary" data-act="navigate" ${navReady(gps) ? "" : "hidden"}>${ic("compass","sm")}Navigate</button>` : ""}
        ${!d.error && d.segs.length ? `<button class="btn small" data-act="save">${ic("route","sm")}Save track</button>${layers.terrain() ? '<button class="btn small" data-act="profile">Elevation</button>' : ""}` : ""}
        ${d.mode !== "straight" ? `<button class="btn small" data-act="close-road">${ic("block","sm")}Closed road</button>` : ""}`;
    },
    action: a => pathAction(a === "close-road" ? "close" : a),
    exit() {
      if (draft?.planning) setTool(null);
      else if (draft) { draft.endOnly = false; renderBar(); }
    },
  });
  // keep holds on to the path being drawn, while marking a closure along it.
  function setTool(t, keep = false) {
    if (tool === "path" && t !== "path" && prof && !keep) showProfile(null);
    if (options.visible()) options.close();
    coverage.close(); showPlace(null);
    tool = t;
    if (!keep) { draft?.request?.abort(); routeRun++; draft = t === "path" ? { waypoints: [], segs: [] } : null; back = null; }
    btn.mark.classList.toggle("on", t === "marker");
    btn.path.classList.toggle("on", t === "path");
    btn.close.classList.toggle("on", t === "closed");
    const c = map()?.getCanvas(); if (c) c.style.cursor = t ? "crosshair" : "";
    drawDraft(); renderBar();
    if (t === "path" && keep && draft?.planning) options.open();
  }
  // Leaves the closure tool, back to the path when it came from one.
  function cancelTool() {
    if (tool === "closed" && back === "path") { back = null; setTool("path", true); }
    else setTool(null);
  }
  function closeTool() {
    if (tool === "closed") return cancelTool();
    if (tool === "path") { back = "path"; setTool("closed", true); }
    else setTool("closed");
  }
  bar.addEventListener("change", e => {
    if (e.target.id === "dclosed") profileLocal.setItem("ark.mapClosedSize", e.target.value);
    if (e.target.id === "dmode") { draft.mode = e.target.value; profileLocal.setItem("ark.mapFollow", e.target.value); reroute(); }
    if (e.target.id === "dsnap") profileLocal.setItem("ark.mapSnap", e.target.checked ? "on" : "");
  });
  bar.addEventListener("click", e => pathAction(e.target.closest("[data-d]")?.dataset.d));
  async function pathAction(d) {
    if (d === "navigate") startNavigation();
    if (d === "directions") showDirections(host, draft);
    if (d === "options") { draft.mode ||= profileLocal.getItem("ark.mapFollow") || "trail"; options.open(); fitTrip(); }
    if (d === "cancel") cancelTool();
    if (d === "close") closeTool();
    if (d === "profile" && draft?.waypoints.length > 1 && !draft.busy) showProfile(draftPoints(), "This path", true);
    if (d === "undo" && draft?.waypoints.length) {
      if (!undoTripBend(draft)) { draft.destination = ""; draft.waypoints.pop(); draft.names?.pop(); }
      reroute();
    }
    if (d === "save" && draft?.waypoints.length > 1 && !draft.busy) {
      const points = draftPoints();
      const saved = await saveFeature({ kind: "track", title: "", points, waypoints: draft.waypoints, mode: draft.mode, meters: Math.round(meters()) });
      if (saved) setTool(null);
    }
  }
  async function mapClick(e) {
    if (navigation) return;
    if ($t("#map-modes").matches(":popover-open")) return $t("#map-modes").hidePopover();
    if (coverage.click([e.lngLat.lat, e.lngLat.lng])) return;
    if (editing && await editing.click(e)) return;
    const p = [+e.lngLat.lat.toFixed(6), +e.lngLat.lng.toFixed(6)];
    if (options.visible()) {
      if (e.originalEvent?.target?.closest?.(".ark-pin")) return;
      if (!options.picking() && draft.routes?.length > 1) {
        const hit = map().queryRenderedFeatures(e.point, { layers: ["ark-draft-line"] })[0];
        if (hit?.properties.choice != null) return options.choose(+hit.properties.choice);
      }
    } else if (tool === "path") return addWaypoint(p);
    if (tool === "closed") return markClosed(p);
    if (tool === "marker") {
      let at = p;
      if (profileLocal.getItem("ark.mapSnap") === "on") {
        const s = await fetch(`/api/map/snap?${new URLSearchParams({ book, mode: "walk", lat: p[0], lon: p[1] })}`).then(x => x.json()).catch(() => null);
        if (s?.found) at = [s.lat, s.lon];
      }
      setData("ark-draft", [{ type: "Feature", properties: {}, geometry: ptOf(at) }]);
      const saved = await saveFeature({ kind: "point", title: "", points: [at] });
      setTool(null);
      return saved;
    }
    if (e.originalEvent?.target?.closest?.(".ark-pin")) return; // a search result's pin has its own card
    const m = map(), mine = editing ? null : featureAt(e.point);
    if (mine && options.picking()) return options.pick(mine.kind === "point" ? mine.points[0] : p, mine.title);
    if (mine) return featureCard(mine);
    const box = [[e.point.x - 6, e.point.y - 6], [e.point.x + 6, e.point.y + 6]];
    // Each dot carries what its card needs, so a click never depends on a list
    // that a reload has just replaced.
    const ph = m?.queryRenderedFeatures(box, { layers: ["ark-articles-dot", "ark-places-dot", "ark-services-name", "ark-water-dot", "ark-water-base", "ark-outdoor"].filter(id => m.getLayer(id)) })
      .find(f => f.layer.id !== "ark-outdoor" || ["spring", "water_point", "hot_spring"].includes(f.properties.subclass));
    if (ph) {
      const x = ph.properties;
      if (ph.layer.id === "ark-articles-dot") return showPlace({ name: x.title, type: "Article", source: x.source, lat: x.lat, lon: x.lon, article: { link: x.link, title: x.title, source: x.source } });
      if (ph.layer.id === "ark-water-base" || ph.layer.id === "ark-outdoor") {
        const [lon, lat] = ph.geometry.coordinates;
        const type = ph.layer.id === "ark-water-base" ? "Mapped drinking water" : words(x.subclass);
        return showPlace({ name: x.name || type, type, source: "Map", lat, lon });
      }
      const p = { name: x.name, type: x.type, source: x.source, lat: x.lat, lon: x.lon, water: x.water && JSON.parse(x.water) };
      return showPlace({ ...p, about: aboutPlace(p) });
    }
    const thing = m ? mapThing(m, box, e.lngLat) : null;
    if (thing || !layers.shown("lands") || !landsAvailable) return thing ? showPlace(thing) : pointCard(e.lngLat);
    // Otherwise, the public land under the click, if any.
    const run = cardRun;
    const areas = await landsAt(+e.lngLat.lat.toFixed(5), +e.lngLat.lng.toFixed(5));
    if (run !== cardRun) return; // something else was clicked meanwhile
    if (!areas.length) return pointCard(e.lngLat);
    const top = areas[0];
    showPlace({ name: top.name, type: [top.kind, top.manager].filter(Boolean).join(" · "), source: "", lat: +e.lngLat.lat.toFixed(5), lon: +e.lngLat.lng.toFixed(5),
      land: landNote(areas), about: top.kind === "BLM land" ? null : { chain: false } });
  }
  btn.mark.addEventListener("click", () => setTool(tool === "marker" ? null : "marker"));
  btn.path.addEventListener("click", () => setTool(tool === "path" ? null : "path"));
  btn.close.addEventListener("click", closeTool);
  function openFiles(on = true) {
    panel.hidden = !on; btn.mine.classList.toggle("on", on);
    if (on) { files.render(); layPanel.hidden = true; btn.lay.classList.remove("on"); }
  }
  btn.mine.addEventListener("click", () => openFiles(panel.hidden));
  btn.lay.addEventListener("click", () => {
    layPanel.hidden = !layPanel.hidden;
    btn.lay.classList.toggle("on", !layPanel.hidden);
    if (!layPanel.hidden && !panel.hidden) { panel.hidden = true; btn.mine.classList.remove("on"); }
    layers.render();
  });
  layPanel.addEventListener("ark-close", () => btn.lay.classList.remove("on"));

  function updateNavigationButton() {
    const nav = $t('.trip-panel [data-act="navigate"]');
    if (nav) nav.hidden = !navReady(gps);
    const button = bar.querySelector('[data-d="navigate"]');
    if (!button) return;
    button.hidden = !navReady(gps);
    bar.querySelector('[data-d="directions"]').classList.toggle("primary", button.hidden);
  }
  async function startNavigation() {
    if (navigation || !navReady(gps) || !map() || !draft || draft.busy || navProblem(draft.segs, draft.waypoints)) return;
    const run = routeRun, mode = draft.mode;
    if (mode === "straight") return;
    const overview = draft.segs.some(s => s.guidance === "overview");
    const body = overview ? "This route uses simplified main roads. Ark will show progress without turn cues." :
      navHasTurns(draft.segs) ? "Check the route and follow posted signs." :
      "Ark estimates bends from the drawn route. It cannot check turn restrictions, traffic or road access. Follow posted signs.";
    const offset = tripOffsetNote(draft.segs, draft.waypoints);
    const ok = await modal({ title: "Start navigation?", body: `${esc(body)} ${esc(offset)}<p>Keep Maps open and this Mac awake. A USB GPS receiver is required. Ark will try to reroute if you leave the path.</p>`, ok: "Start" });
    if (!ok || !host.isConnected || run !== routeRun || !draft || tool !== "path") return;
    if (!navReady(gps)) return toast("Waiting for an accurate GPS position.");
    const planned = options.visible();
    if (planned) { options.close(); view.setTripPins([]); }
    document.querySelector("#toast")?.classList.remove("show");
    map().getCanvas().style.cursor = "";
    clearTimeout(placesTimer);
    setData("ark-gps", []);
    navigation = mapNavigation({
      host, map: map(), mode, segs: draft.segs, stops: draft.waypoints, destination: draft.destination, book,
      draw(segs) {
        setData("ark-draft", segs.flatMap(s => [
          { type: "Feature", properties: { gap: false, color: MAP_COLORS[1] }, geometry: lineOf(s.points) },
          { type: "Feature", properties: {}, geometry: ptOf(s.points.at(-1)) },
        ]));
      },
      onEnd() {
        navigation = null;
        if (!host.isConnected) return;
        map().getCanvas().style.cursor = "crosshair";
        drawDraft(); drawGPS(); renderGPS(); renderBar();
        if (planned) options.open();
        loadPlaces(); loadArticles(); loadLands(); layers.loadContours();
        bar.querySelector(navReady(gps) ? '[data-d="navigate"]' : '[data-d="directions"]')?.focus();
      },
    });
    navigation.tick(gps.fix);
  }

  // --- GPS ---
  function drawGPS() {
    if (navigation) return;
    const f = [];
    if (recording?.points.length > 1) f.push({ type: "Feature", properties: {}, geometry: lineOf(recording.points) });
    const x = gps?.fix;
    if (x) { if (x.accuracy) f.push({ type: "Feature", properties: {}, geometry: circleOf([x.lat, x.lon], x.accuracy) }); f.push({ type: "Feature", properties: {}, geometry: ptOf([x.lat, x.lon]) }); }
    setData("ark-gps", f);
  }
  // The public land at the GPS position, checked again after moving 100 m.
  const gpsLand = { at: null, note: "" };
  async function checkGPSLand(x) {
    if (!landsAvailable || (gpsLand.at && haversineKm(gpsLand.at, [x.lat, x.lon]) < 0.1)) return;
    gpsLand.at = [x.lat, x.lon];
    const areas = await landsAt(x.lat, x.lon);
    gpsLand.note = areas.length ? "On " + landNote(areas) : "";
    renderGPS();
  }
  function renderGPS() {
    if (navigation) return;
    if (!gpsTimer) { gpsBox.hidden = true; return; }
    gpsBox.hidden = false;
    const s = gps || { state: "searching" }, x = s.fix;
    let body;
    if (x) body = `<b>${esc(fmtCoords(x))}</b><span class="small muted">±${esc(fmtMeters(x.accuracy || 0))} · ${esc(x.sats)} satellites${x.alt ? ` · ${esc(fmtMeters(x.alt))} up` : ""}${x.speed > 1 ? ` · ${esc(fmtSpeed(x.speed))}` : ""}</span>${gpsLand.note ? `<span class="small">${esc(gpsLand.note)}</span>` : ""}`;
    else if (s.state === "waiting") body = `<b>Waiting for satellites…</b><span class="small muted">${s.inView ? `${s.inView} in view. ` : ""}The receiver needs a clear view of the sky. The first fix can take a few minutes.</span>`;
    else body = `<b>Looking for a GPS receiver…</b><span class="small muted">${esc(s.message || "Plug a USB GPS receiver into this Mac.")} Many use a USB-A plug, so a USB-C Mac needs an adapter.</span>`;
    gpsBox.innerHTML = `<div class="grow">${body}</div><div class="map-gps-acts">${x ? `<button class="btn small" data-g="center">${ic("locate", "sm")}${follow ? "Following" : "Center"}</button>` : ""}
      ${x ? `<button class="btn small" data-g="rec">${recording ? `Stop recording · ${esc(fmtDistance(recording.meters / 1000))}` : "Record track"}</button>` : ""}
      <button class="map-x" data-g="off" title="Turn off GPS" aria-label="Turn off GPS">${ic("stop", "sm")}</button></div>`;
  }
  async function pollGPS() {
    if (!host.isConnected) {
      navigation?.end();
      if (gpsTimer) { clearInterval(gpsTimer); gpsTimer = 0; api("/api/gps/stop", {}).catch(() => {}); }
      return;
    }
    const timer = gpsTimer;
    if (gps?.fix && !navFresh(gps.fix)) {
      if (navigation) navigation.tick(null);
      else updateNavigationButton();
    }
    const s = await api("/api/gps").catch(() => null);
    if (timer !== gpsTimer || !host.isConnected) return;
    // A disconnected receiver can still report its last known position.
    const x = s?.state === "fix" ? s.fix : null;
    if (x && gps?.fix && Date.parse(x.got) < Date.parse(gps.fix.got)) return;
    gps = s ? { ...s, fix: x } : { state: "searching", message: "Couldn’t read GPS. Retrying…" };
    if (navigation && !navReady(gps)) { navigation.tick(null); return; }
    if (!navigation) updateNavigationButton();
    if (x) {
      const p = [x.lat, x.lon];
      if (recording) {
        const last = recording.points.at(-1);
        if (!last || haversineKm(last, p) * 1000 > Math.max(5, x.accuracy || 0)) { if (last) recording.meters += haversineKm(last, p) * 1000; recording.points.push(p); }
      }
      if (navigation) { navigation.tick(x); return; }
      checkGPSLand(x);
      if (firstFix || follow) map()?.easeTo({ center: [x.lon, x.lat], zoom: firstFix ? Math.max(map().getZoom(), 15) : map().getZoom(), duration: firstFix ? 900 : 400 });
      firstFix = false;
    }
    btn.gps.classList.toggle("on", !!x);
    btn.gps.classList.toggle("wait", !x);
    drawGPS(); renderGPS();
  }
  function gpsOn() { if (gpsTimer) return; firstFix = true; gpsTimer = setInterval(pollGPS, 1000); pollGPS(); renderGPS(); }
  async function gpsOff() {
    if (recording && recording.points.length > 1 && await modal({ title: "Save the recorded track?", body: `${esc(fmtDistance(recording.meters / 1000))} recorded.`, ok: "Save", cancel: "Discard" }) === true) await saveTrack();
    clearInterval(gpsTimer); gpsTimer = 0; gps = null; recording = null; follow = false;
    updateNavigationButton();
    btn.gps.classList.remove("on", "wait");
    api("/api/gps/stop", {}).catch(() => {});
    drawGPS(); renderGPS();
  }
  async function saveTrack() {
    const r = recording; recording = null;
    if (r?.points.length > 1) await saveFeature({ kind: "track", title: `Track ${new Date().toLocaleString()}`, points: r.points, mode: "gps", meters: Math.round(r.meters) });
  }
  btn.gps.addEventListener("click", () => {
    if (!gpsTimer) return gpsOn();
    if (gps?.fix) { follow = !follow; map()?.easeTo({ center: [gps.fix.lon, gps.fix.lat], duration: 500 }); renderGPS(); }
  });
  gpsBox.addEventListener("click", async e => {
    const g = e.target.closest("[data-g]")?.dataset.g;
    if (g === "off") gpsOff();
    if (g === "center" && gps?.fix) { follow = !follow; map()?.easeTo({ center: [gps.fix.lon, gps.fix.lat], zoom: Math.max(map().getZoom(), 15), duration: 500 }); renderGPS(); }
    if (g === "rec") { if (recording) await saveTrack(); else { recording = { points: gps?.fix ? [[gps.fix.lat, gps.fix.lon]] : [], meters: 0 }; } drawGPS(); renderGPS(); }
  });

  function openTrip(trip) {
    if (navigation || editing) return;
    setTool("path");
    draft = { ...trip, planning: true };
    reroute();
    options.open();
    const d = draft;
    view.ready.then(() => { if (draft === d && options.visible() && !options.searching()) fitTrip(); });
  }
  function routeTo(p, from = false) {
    const mode = profileLocal.getItem("ark.mapFollow");
    const trip = { mode: mode && mode !== "straight" ? mode : tripOptions().provider === "rd5" ? "bike" : "drive", segs: [] };
    const place = p && { name: p.title === "Dropped pin" ? "" : p.title, point: [p.lat, p.lon] };
    const here = gps?.fix && { name: "GPS location", point: [gps.fix.lat, gps.fix.lon] };
    setTripStops(trip, from ? [place, null] : [here, place]);
    openTrip(trip);
  }

  // What the Layers panel offers of Ark's own drawing.
  const zr = (z0, a, z1, b) => ["interpolate", ["linear"], ["zoom"], z0, a, z1, b];
  const layers = mapLayers({ map, own, picker: $t(".map-mode"), gallery: $t("#map-modes"), panel: layPanel, reload: () => { loadPlaces(); loadArticles(); loadLands(); layers.loadContours(); }, overlays: [
    { id: "outdoors", title: "Outdoor places", color: "#1b8a4b",
      layers: ["ark-peaks", "ark-peak-names", "ark-outdoor", "ark-outdoor-names", "ark-places-dot", "ark-places-name"], kindLayers: ["ark-places-dot", "ark-places-name"], paint: { "ark-places-dot": ["circle-color"], "ark-places-name": ["text-color"] },
      kinds: [["water", "Water", "#1f6fd1"], ["land", "Peaks and land forms", TONE.land], ["camp", "Camping", "#1b8a4b"], ["hut", "Huts and lookouts", "#c2410c"], ["trail", "Trails and trailheads", "#b23a12"], ["climb", "Climbing", "#9b3fc4"], ["other", "Other", "#5b6472"]],
      hi: { "ark-places-dot": { "circle-radius": zr(8, 4.5, 14, 8), "circle-stroke-width": 2 }, "ark-peaks": { "circle-radius": 5.5 }, "ark-outdoor": { "circle-radius": zr(12, 4.5, 16, 8) } } },
    { id: "services", title: "Stores and services", color: TONE.store, layers: ["ark-services-name"], symbols: serviceIcons, paint: { "ark-services-name": ["text-color"] },
      kinds: [["food", "Groceries and food", TONE.food], ["health", "Health care", TONE.health], ["store", "Stores and services", TONE.store], ["toilet", "Restrooms", "#c2277a"]] },
    { id: "drinking-water", title: "Drinking water", color: waterInk, layers: ["ark-water-dot", "ark-water-name", "ark-water-base"],
      paint: { "ark-water-dot": ["circle-color"], "ark-water-name": ["text-color"], "ark-water-base": ["circle-color"] },
      hi: { "ark-water-dot": { "circle-radius": zr(11, 6, 16, 9) }, "ark-water-base": { "circle-radius": zr(12, 6, 16, 9) } } },
    { id: "articles", title: "Wikipedia articles", color: TONE.article, layers: ["ark-articles-dot", "ark-articles-name"], paint: { "ark-articles-dot": ["circle-color"], "ark-articles-name": ["text-color"] }, hi: { "ark-articles-dot": { "circle-radius": zr(4, 5, 14, 8) } } },
    { id: "lands", title: "Public lands", color: "#2f8f46", fade: true, layers: ["ark-lands-fill", "ark-lands-line", "ark-lands-name"], paint: { "ark-lands-fill": ["fill-color"], "ark-lands-line": ["line-color"], "ark-lands-name": ["text-color"] },
      kinds: [["forest", "National forests and grasslands", "#2f8f46"], ["park", "National parks and monuments", "#1b6e5a"], ["blm", "BLM land", "#c79a1b"], ["refuge", "Wildlife refuges", "#2a7fb8"], ["wild", "Wilderness", "#7a3fb0"],
        ["state", "State land", "#4f9d69"], ["tribe", "Tribal land", "#9a6a3c"], ["closed", "Military land", "#9a4b4b"], ["local", "Local parks", "#6aa84f"], ["other", "Other", "#6f7b6a"]],
      hi: { "ark-lands-fill": { "fill-opacity": 0.32 }, "ark-lands-line": { "line-width": zr(5, 1.2, 12, 3) } } },
  ], views: { bar: () => files.viewBar(), section: (seg, far) => files.layersSection(seg, far), event: e => files.layersEvent(e),
    save: state => { const v = files.active(); if (v) { v.layers = state; files.saveViews(); } } } });

  // What the Maps panel and the editor use of these tools.
  const ctx = {
    map, own, setData, host, book, lib, editPanel, editBar,
    cached: id => mapCache.get(id), cache, fetchMap, load, refreshShown, draw: drawItems, fit: fitTo, fitBox, featureAt, mapColor,
    trackLegsFor, showProfile, layers: () => layers, editing: () => editing, edit: openEditor, editorClosed,
    openFiles: () => openFiles(true), closeFiles: () => openFiles(false), closuresChanged: noteClosures,
  };
  const files = mapFiles(ctx, panel);

  view.onResults(layers.setSearching);
  view.onStyle(() => {
    addLayers();
    const m = map();
    if (!m || m._arkClick) return;
    m._arkClick = true;
    m.on("click", mapClick);
    m.on("move", coverage.paint);
    routeDragging(host, m.getCanvas(), m, () =>
      tool === "path" && !editing && !navigation && !options.picking() && !matchPins.length ? draft : null, reroute);
  });
  const loaded = load();
  window.addEventListener("hashchange", () => navigation?.end());
  window.addEventListener("pagehide", () => { if (host.isConnected) { files.flushViews(); editing?.flush(); } });
  activeMapTools = {
    host, routeTo, modalClick, hasFix: () => !!gps?.fix, location: () => gps?.fix, edit: openEditor,
    async coverage(id) { await view.ready; if (host.isConnected) coverage.open(false,id); },
    async showView(id) {
      await Promise.all([loaded,view.ready]);
      if (!host.isConnected) return;
      if (!lib.views.views.some(v => v.id === id)) return toast("Ark couldn’t read this view.");
      await files.switchView(id);
    },
    async showMap(id) {
      await Promise.all([loaded, view.ready]);
      if (!host.isConnected) return;
      const info = lib.maps.find(m => m.id === id);
      if (!info) return toast("Ark couldn’t read this map. Check the original in Finder.", 5000);
      files.ensureShown(id);
      fitBox(info.bounds);
    },
    async canLeave() {
      if (!await files.flushViews() && !await modal({title:"Leave without saving this view?",body:"The saved view will stay as it is on disk.",cancel:"Stay",ok:"Discard changes",danger:true})) {
        history.replaceState(null, "", "#/maps");
        return false;
      }
      if (!editing || await editing.canLeave()) return true;
      history.replaceState(null, "", "#/maps?edit=" + encodeURIComponent(editing.id));
      return false;
    },
    async flush() { return await files.flushViews() && editing?.flush(); },
    openTrip, planning: options.visible, closePlace: () => showPlace(null),
    place(pin, numbered) {
      const p = { ...pin, name: pin.title, numbered };
      p.article = pin.article ? { link: pin.article, title: pin.title } : null;
      if (!["coordinates", "street", "intersection"].includes(pin.kind)) p.about = aboutPlace(p);
      showPlace(p);
    },
    key: e => {
      if (e.target.closest?.("dialog") || host.classList.contains("covering")) return;
      if (e.key === "Escape") {
        const popup = $t(":is(#map-modes,#map-credits):popover-open");
        if (popup) { popup.hidePopover(); return true; }
      }
      if (navigation) { if (e.key === "Escape") navigation.end(); return e.key === "Escape" || e.key === "/"; }
      if (editing?.key(e)) return true;
      if (e.key === "Escape" && !placeCard.hidden) { showPlace(null); return true; }
      if (e.key === "Escape" && options.escape()) return true;
      if (e.key === "Escape" && tool) { cancelTool(); return true; }
    },
  };
  return activeMapTools;
}

// One set of page-wide listeners, passed to the map screen that is showing.
let activeMapTools = null;
const liveTools = () => activeMapTools?.host.isConnected ? activeMapTools : null;
document.addEventListener("keydown", e => { if (liveTools()?.key(e)) { e.preventDefault(); e.stopPropagation(); } }, true);
document.addEventListener("click", e => liveTools()?.modalClick(e));
document.addEventListener("change", e => {
  if (e.target.id !== "mi-m") return;
  const n = $("#mi-nm");
  if (n) { n.hidden = e.target.value !== "+"; if (!n.hidden) n.focus(); }
});
