"use strict";
// All geometry here and at the API boundary uses [latitude, longitude].
const coverageLayer = { rd5: "BRouter", roads: "OSM roads", places: "Addresses & places" };
const coverageRect = ([s, w, n, e]) => [
  [s, w],
  [s, e],
  [n, e],
  [n, w],
];
function coverageHit(z, bounds) {
  const [s, w, n, e] = bounds,
    rect = coverageRect(bounds);
  if (z.type === "corridor" && z.bounds) {
    const [south, west, north, east] = z.bounds;
    const dy = z.km / 110,
      dx = dy / Math.cos((Math.max(Math.abs(south), Math.abs(north)) * Math.PI) / 180);
    if (south > n + dy || north < s - dy || west > e + dx || east < w - dx) return false;
  }
  const inside = ([y, x]) => y >= s && y <= n && x >= w && x <= e;
  const near = ([y, x]) => haversineKm([y, x], [Math.max(s, Math.min(n, y)), Math.max(w, Math.min(e, x))]) <= z.km;
  const side = (a, b, c) => (b[1] - a[1]) * (c[0] - a[0]) - (c[1] - a[1]) * (b[0] - a[0]);
  const crosses = (a, b, c, d) => side(a, b, c) * side(a, b, d) < 0 && side(c, d, a) * side(c, d, b) < 0;
  if (z.type === "circle") return near(z.points[0]);
  const polygon = z.type === "polygon",
    pts = z.points;
  if (pts.some(polygon ? inside : near)) return true;
  let contains = false;
  for (let i = polygon ? 0 : 1; i < pts.length; i++) {
    const a = pts.at(i - 1),
      b = pts[i];
    if (rect.some((p, j) => crosses(a, b, p, rect.at(j - 1)))) return true;
    if (polygon) {
      if (a[0] > s !== b[0] > s && w < a[1] + ((s - a[0]) * (b[1] - a[1])) / (b[0] - a[0])) contains = !contains;
    } else {
      const c = Math.cos((a[0] * Math.PI) / 180) ** 2,
        y = b[0] - a[0],
        x = b[1] - a[1];
      if (
        rect.some((p) => {
          const f = Math.min(1, Math.max(0, ((p[0] - a[0]) * y + (p[1] - a[1]) * x * c) / (x * x * c + y * y || 1)));
          return haversineKm(p, [a[0] + y * f, a[1] + x * f]) <= z.km;
        })
      )
        return true;
    }
  }
  return polygon && contains;
}
function coverageChanged(tile, installed) {
  return !installed || installed.version !== tile.version || installed.sha256 !== tile.sha256 ||
    installed.size !== tile.size || installed.timezone !== tile.timezone || String(installed.bounds) !== String(tile.bounds);
}
function coverageTiles(zones, tiles) {
  const include = zones.filter((z) => !z.exclude),
    exclude = zones.filter((z) => z.exclude);
  return tiles.filter(
    (t) =>
      include.some((z) => z.layers.includes(t.layer) && coverageHit(z, t.bounds)) &&
      !exclude.some((z) => z.layers.includes(t.layer) && coverageHit(z, t.bounds))
  );
}
// Include the radii and trip buffers when fitting widely separated regions.
function coverageBounds(zones) {
  let south = Infinity, west = Infinity, north = -Infinity, east = -Infinity;
  for (const z of zones) {
    const dy = z.km / 111.32;
    for (const [lat, lon] of z.points) {
      const dx = dy / Math.cos((lat * Math.PI) / 180);
      south = Math.min(south, lat - dy);
      west = Math.min(west, lon - dx);
      north = Math.max(north, lat + dy);
      east = Math.max(east, lon + dx);
    }
  }
  return [south, west, north, east];
}
let atlasPromise;
const getAtlas = () => (atlasPromise ||= api("/atlas.json"));
async function localLocations(q, center, book, signal, live) {
  const xy = q.trim().split(/[, ]+/).map(v => v ? Number(v) : NaN);
  if (xy.length === 2 && Math.abs(xy[0]) <= 85 && Math.abs(xy[1]) <= 180) return [{ title: q, lat: xy[0], lon: xy[1] }];
  const atlas = await getAtlas(),
    needle = q.trim().toLowerCase();
  if (signal.aborted) return [];
  const cities = atlas.cities
    .filter((c) => c[0].toLowerCase().startsWith(needle))
    .slice(0, 5)
    .map(([name, lat, lon, country]) => ({ title: name + ", " + country, lat, lon }));
  const qs = new URLSearchParams({ q, book, lat: center[0], lon: center[1] });
  if (live) qs.set("live", "1");
  const data = await requestJSON("/api/find/map?" + qs, undefined, signal).catch(err => {
    if (!cities.length) throw err;
    return {};
  });
  return [...cities, ...(data.pins || [])].slice(0, 12);
}
function offlineCoverage({ host, book, map, trip, gps, installed, mode, example = false, inlinePanel }) {
  host.insertAdjacentHTML("beforeend", '<svg class="coverage-map" aria-hidden="true" hidden></svg>');
  if (!inlinePanel) host.insertAdjacentHTML(
    "beforeend",
    `<button class="btn small coverage-open">${ic("map", "sm")}Offline coverage</button>
    <section class="map-mine coverage small" hidden aria-label="Offline coverage"></section>`
  );
  const panel = inlinePanel || host.querySelector(".coverage"),
    overlay = host.querySelector(".coverage-map"),
    grid = inlinePanel && host.closest("main").querySelector(".geography");
  const setup = grid?.hasAttribute("data-setup");
  const byRegion = () => Object.fromEntries(zones.filter((z) => !z.exclude).flatMap((z) => z.layers.map((k) => [k, "custom"])));
  const newPlan = () => ({ large: 500, small: 25, scopes: {} });
  let data,
    active,
    zones = [],
    selected = 0,
    task = "",
    corners = [],
    undo = [],
    budget = grid ? null : 500,
    preset = grid ? "" : "pocket",
    plan = newPlan(),
    choices,
    order,
    saving = false,
    drag,
    info = "",
    picked = [];
  let plans = [], planFile = null, catalogTiles;
  async function selectPlan(id) {
    const file = await loadPlan(id);
    const d = file.data;
    if (!Array.isArray(d?.zones) || (d.budget !== null && !Number.isFinite(d.budget)) || !["pocket","standard","complete",""].includes(d.preset) ||
        !d.zones.every(z => ["circle","polygon","corridor"].includes(z?.type) && Number.isFinite(z.km) && Array.isArray(z.layers) && z.layers.every(k => typeof k === "string" && Object.hasOwn(coverageLayer,k)) &&
          Array.isArray(z.points) && z.points.length && z.points.every(p => Array.isArray(p) && p.length === 2 && p.every(Number.isFinite)) &&
          (!z.bounds || (Array.isArray(z.bounds) && z.bounds.length === 4 && z.bounds.every(Number.isFinite))))) throw Error("Invalid coverage plan.");
    if (d.plan && (!Number.isFinite(d.plan.large) || !Number.isFinite(d.plan.small) || !d.plan.scopes ||
        !Object.entries(d.plan.scopes).every(([k,v]) => Object.hasOwn(coverageLayer,k) && ["","world","na","usa","large","small","custom"].includes(v)))) throw Error("Invalid coverage settings.");
    if (d.packs && (!Array.isArray(d.packs) || !d.packs.every(id => typeof id === "string"))) throw Error("Invalid map collections.");
    if (d.plan && !grid) return goReplace("#/manage?tab=coverage&coverage=" + encodeURIComponent(id));
    catalogTiles = undefined;
    undo.length = 0;
    planFile = {id:file.id, revision:file.revision, name:file.name};
    ({ zones, budget, preset, example = false } = d);
    if (grid) {
      plan = d.plan || { ...newPlan(), scopes: byRegion() };
      if (d.packs) {
        for (const i of geographicItems()) {
          if (!i.installed && !state.status.downloads?.pending?.includes(i.id)) toggleItem(i.id, d.packs.includes(i.id));
        }
      }
    }
    task = "";
    info = "Loaded " + file.name;
    selected = 0;
    return load().then(showAll);
  }
  // Undo changes the plan contents while keeping the latest saved file revision.
  const snapshot = () => ({ zones, selected, example, plan, budget, preset });
  const remember = (editArea = true) => {
    undo.push(JSON.stringify(snapshot()));
    if (editArea) example = false;
    if (undo.length > 40) undo.shift();
  };
  const center = () => {
    const c = map().getCenter();
    return [c.lat, ((c.lng + 540) % 360) - 180];
  };
  function focus(regions) {
    if (!regions.length) return;
    const [s, w, n, e] = coverageBounds(regions);
    const lat = (s + n) / 2;
    // Get Content puts the controls beside the canvas. Maps overlays them on the right.
    const inset = inlinePanel ? 0 : Math.min(376, host.clientWidth * 0.4);
    const width = (host.clientWidth - inset) / (e - w);
    const height = (host.clientHeight * Math.cos((lat * Math.PI) / 180)) / (n - s);
    const zoom = Math.log2((360 * 0.78 * Math.min(width, height)) / 512);
    map().easeTo({
      center: [(w + e) / 2, lat],
      offset: [-inset / 2, 0],
      zoom: Math.max(grid ? -2 : 0, Math.min(15, zoom)),
      duration: 350,
    });
  }
  function showAll() {
    const scopes = Object.values(plan.scopes);
    if (scopes.includes("world")) return focus([{ points: [[-80, -180], [80, 180]], km: 0 }]);
    const broad = scopes.includes("na") ? coverageOutlines.na : scopes.includes("usa") ? coverageOutlines.usa : null;
    const shared = ["large", "small"].filter((k) => scopes.includes(k)).flatMap((k) => choices[k]);
    if (broad) shared.push({ points: broad, km: 0 });
    focus([...zones, ...shared]);
  }
  const budgetBytes = () => budget == null ? Number.MAX_SAFE_INTEGER : Math.floor(budget * 1e6);
  const limit = () => Math.min(data.limit, budgetBytes(), grid ? currentSpace() + data.plan.current : Infinity);
  const currentSpace = () => {
    const available = state.status.downloads?.available ?? state.status.disk.free;
    return Math.max(0, available - selectionInfo().download);
  };
  const changed = t => coverageChanged(t, active[t.id]);
  const total = (a) => a.reduce((n, t) => n + t.size, 0);
  function quote() {
    if (grid) {
      choices = coverageChoices(zones, data.tiles, plan);
      picked = Object.entries(choices.rows).flatMap(([layer, row]) => row[plan.scopes[layer]] || []);
    } else picked = coverageTiles(zones, data.tiles);
    const pending = picked.filter(changed),
      bytes = total(pending),
      current = total(Object.values(active)),
      after = current + bytes - total(pending.map((t) => active[t.id]).filter(Boolean));
    const free = grid ? currentSpace() : data.free;
    return { bytes, current, after, pending, free, fits: bytes + 1048576 <= free && after <= limit() };
  }
  function defaults(p, initial = false) {
    // Changing home only replaces its suggested rings. Keep independently added regions.
    const others = initial || example ? [] : zones.filter((z) => !z.home);
    if (!initial) profileLocal.setItem("ark.coverage.home", JSON.stringify(p));
    if (zones.length) remember();
    if (!initial) example = false;
    selected = 0;
    task = "";
    const layers = Object.keys(coverageLayer).filter((k) =>
      data.tiles.some((t) => t.layer === k && coverageHit({ type: "circle", points: [p], km: 25 }, t.bounds))
    );
    const circle = (km, layers) => ({ type: "circle", home: true, km, layers, points: [[...p]] });
    const rings = [
      circle(25, layers.length ? layers : ["rd5"]),
      circle(150, layers.includes("roads") ? ["roads"] : ["rd5"]),
      circle(500, ["rd5"]),
    ];
    zones = rings.concat(others);
    if (grid) plan.scopes = byRegion();
    while (rings.length > 1 && !quote().fits) {
      rings.pop();
      zones = rings.concat(others);
    }
    if (!quote().fits && layers.includes("roads") && layers.includes("rd5")) {
      // The two networks overlap. Keep the one that also supports driving.
      zones[0].layers = layers.filter((k) => k !== "rd5");
    }
    if (grid) plan.scopes = byRegion();
    info =
      (rings.length < 3 ? "Reduced home coverage to fit where possible. " : "") +
      "Shared tiles count once. Exclusions apply to the whole plan.";
    focus(zones);
    render();
  }
  function addRegion(z, replace = false) {
    const startOver = example || replace;
    remember();
    if (startOver) zones = [];
    if (grid && ((startOver && !Object.values(plan.scopes).some(Boolean)) || z.type !== "circle")) {
      for (const k of z.layers) plan.scopes[k] = "custom";
    }
    zones.push(z);
    selected = zones.length - 1;
    task = "";
    info = z.type === "corridor"
      ? "Buffer follows the trip. Driving needs road packs. Hatched areas lack at least one selected layer."
      : grid ? "" : "Shared tiles count once. Exclusions apply to the whole plan.";
    render();
    showAll();
  }
  function paint() {
    if (panel.hidden || !map() || !data) return;
    const project = (p) => map().project([p[1], p[0]]);
    const path = (pts) =>
      pts
        .map((p) => {
          const q = project(p);
          return q.x + "," + q.y;
        })
        .join(" ");
    let html = `<defs><pattern id="partial" width="9" height="9" patternUnits="userSpaceOnUse" patternTransform="rotate(40)"><path d="M0 0V9" stroke="var(--warn)" opacity=".45" stroke-width="3"/></pattern></defs>`;
    const tiles = new Map([...Object.values(active), ...picked].map((t) => [t.id, t]));
    for (const t of tiles.values()) {
      const state = active[t.id] ? (changed(data.byID.get(t.id)) ? "stale" : "installed") : "proposed";
      html += `<polygon class="${state}" points="${path(coverageRect(t.bounds))}"/>`;
    }
    // Reuse each layer's mask across focal points, including overlapping circles.
    const masks = new Set();
    function drawZone(z, style, layers) {
      const shape = z.type === "circle" ? circleOf(z.points[0], z.km * 1000).coordinates[0].map(([x, y]) => [y, x]) : z.points;
      const tag = z.type === "corridor" ? "polyline" : "polygon";
      const width = tag === "polyline"
        ? Math.max(2, Math.abs(project(z.points[0]).y - project([z.points[0][0] + z.km / 111, z.points[0][1]]).y) * 2)
        : 0;
      for (const k of layers) {
        if (!Object.hasOwn(coverageLayer, k)) continue;
        const id = "mask-" + k;
        if (!masks.has(k)) {
          masks.add(k);
          const covered = picked
            .filter((t) => t.layer === k)
            .map((t) => `<polygon fill="black" points="${path(coverageRect(t.bounds))}"/>`)
            .join("");
          html += `<defs><mask id="${id}" maskUnits="userSpaceOnUse" x="0" y="0" width="100%" height="100%"><rect width="100%" height="100%" fill="white"/>${covered}</mask></defs>`;
        }
        const band = width ? `style="fill:none;stroke:url(#partial);stroke-width:${width}"` : "";
        html += `<${tag} points="${path(shape)}" ${band} class="missing" mask="url(#${id})"/>`;
      }
      const band = width ? `style="fill:none;stroke-width:${width};opacity:.24"` : "";
      html += `<${tag} class="zone ${style} ${z.exclude ? "missing" : ""}" points="${path(shape)}" ${band}/>`;
    }
    if (grid && choices) {
      for (const scope of ["large", "small"]) {
        const layers = Object.keys(coverageLayer).filter((k) => plan.scopes[k] === scope);
        if (layers.length) for (const z of choices[scope]) drawZone(z, "shared", layers);
      }
    }
    const custom = (z) => !grid || z.exclude || z.layers.some((k) => plan.scopes[k] === "custom");
    zones.forEach((z, i) => {
      if (!custom(z) && z.type === "circle") return;
      const layers = i === selected && !z.exclude ? z.layers.filter((k) => !grid || plan.scopes[k] === "custom") : [];
      drawZone(z, i === selected ? "selected" : "", layers);
    });
    // A small region can be less than a pixel across in the combined view.
    if (zones.length > 1) {
      const labels = new Map();
      zones.forEach((z, i) => {
        const key = String(z.points[0]);
        if (!labels.has(key)) labels.set(key, { p: project(z.points[0]), numbers: [] });
        labels.get(key).numbers.push(i + 1);
      });
      for (const { p, numbers } of labels.values())
        html += `<text x="${p.x}" y="${p.y - 14}" text-anchor="middle">${numbers.join(", ")}</text>`;
    }
    const z = zones[selected];
    if (z) {
      const handles = z.type === "corridor" ? [] : z.points.slice();
      if (z.type === "circle" && custom(z))
        handles.push([z.points[0][0], z.points[0][1] + z.km / (111.32 * Math.cos((z.points[0][0] * Math.PI) / 180))]);
      handles.forEach((p, i) => {
        const q = project(p);
        html += `<circle data-handle="${i}" cx="${q.x}" cy="${q.y}" r="7"/>`;
      });
    }
    if (task === "polygon" && corners.length) {
      html += `<polygon class="zone selected" points="${path(corners)}"/>`;
      for (const p of corners) {
        const q = project(p);
        html += `<circle cx="${q.x}" cy="${q.y}" r="4" style="pointer-events:none"/>`;
      }
    }
    overlay.innerHTML = html;
  }
  function drawSetupMaps() {
    const select = $("#street-map");
    const { pending, toInstall } = selectionInfo();
    const maps = geographicItems().filter(i => streetMaps.includes(i.id));
    const adding = maps.find(i => toInstall.includes(i.id));
    const kept = maps.filter(i => i.installed || pending.has(i.id));
    select.innerHTML = `<option value="">${kept.length ? esc(kept.map(i => i.title).join(", ")) + " (already added)" : "No street map"}</option>` +
      maps.filter(i => !kept.some(k => k === i || k.covers?.includes(i.id))).map(i =>
        `<option value="${esc(i.id)}">${esc(i.title)} · ${esc(fmtBytes(i.size))}</option>`).join("");
    select.value = adding?.id || "";
    select.disabled = saving || select.options.length === 1;
    select.onchange = async () => {
      if (select.value) toggleItem(select.value, true);
      else if (adding) toggleItem(adding.id, false);
      render();
      if (preset) await load();
    };

    const features = { rd5: "Walking and cycling directions", roads: "Driving directions", places: "Address search" };
    const included = Object.entries(features).filter(([key]) => picked.some(t => t.layer === key)).map(([, label]) => label);
    const unavailable = state.presetPlaces.filter(p => !picked.some(({ bounds: [s, w, n, e] }) =>
      p.lat >= s && p.lat <= n && p.lon >= w && p.lon <= e));
    $("#local-maps").textContent = [
      included.length ? included.join(" · ") : "",
      unavailable.length ? "No local details selected for " + unavailable.map(p => p.name).join(", ") + "." : "",
    ].filter(Boolean).join(". ");
  }
  function drawGrid(estimate, sliding = false) {
    for (const input of grid.querySelectorAll("input[type=range]")) {
      input.value = plan[input.id];
      input.disabled = saving;
      input.previousElementSibling.textContent = input.value + " km";
    }
    const focused = document.activeElement?.dataset.geo;
    grid.querySelector(".geo-scroll").innerHTML = geographicTiles(choices, plan, changed, saving);
    if (!sliding) {
      const packs = grid.querySelector(".geo-packs");
      const scroll = packs.querySelector(".geo-scroll")?.scrollLeft || 0;
      packs.innerHTML = geographicPacks(saving, setup);
      packs.querySelector(".geo-scroll").scrollLeft = scroll;
    }
    if (setup) {
      drawSetupMaps();
      drawStorage(estimate.pending);
    } else drawInstall(estimate);
    if (focused) grid.querySelector(`[data-geo="${CSS.escape(focused)}"]`)?.focus({ preventScroll: true });
  }
  function drawInstall(estimate) {
    const { pending, after } = estimate;
    const { items, bundledRuntime } = state.catalog;
    order = geographicOrder(items, selectionInfo(), pending, canDownload(), bundledRuntime);
    const available = state.status.downloads?.available ?? state.status.disk.free;
    const left = available - order.other - order.bytes;
    const tooLarge = left < 256e6;
    const over = pending.length > 0 && after > limit();
    const ready = order.ids.length + order.tiles.length;
    const disabled = saving || tooLarge || over || !ready || (task && task !== "inspect");
    const note = tooLarge ? "Insufficient space for this plan." : over ? "Increase the routing budget or choose fewer tiles."
      : order.waiting ? "Offline. Some files need internet." : `${fmtBytes(left)} left after all selections`;
    const button = saving ? "Working…" : order.waiting ? ready ? "Add offline" : "Offline" : "Install or update";
    grid.querySelector(".actionbar").innerHTML = `<div role="status"><b>${downloadSize(order.bytes)} to add</b>
      ${order.tools ? `<span class="small muted"> · includes ${downloadSize(order.tools)} for Ark tools</span>` : ""}
      <div class="small ${tooLarge || over ? "warn-text" : "muted"}">${esc(note)}${order.waiting && ready ? " " + downloadSize(order.readyBytes) + " ready." : ""}</div></div>
      <span class="spacer"></span>${order.waiting && !state.status.offline ? '<button class="btn small" data-action="retry-online">Recheck</button>' : '<a class="small" href="#/downloads">Downloads</a>'}
      <button class="btn primary" data-action="install" ${disabled ? "disabled" : ""}>${esc(button)}</button>`;
  }
  if (setup) {
    const options = grid.closest("details");
    options.ontoggle = () => { if (options.open && choices) showAll(); };
  }
  if (grid) {
    grid.hidden = true;
    grid.innerHTML = geographyControls(setup);
    let adjusting = false;
    grid.oninput = (e) => {
      if (e.target.type !== "range") return;
      if (!adjusting) remember(false);
      adjusting = true;
      const key = e.target.id;
      plan[key] = +e.target.value;
      if (plan.small > plan.large) {
        if (key === "small") plan.large = Math.ceil(plan.small / 10) * 10;
        else plan.small = plan.large;
      }
      drawGrid(quote(), true);
      paint();
    };
    grid.onchange = () => {
      adjusting = false;
      render();
      if (["large", "small"].some((key) => Object.values(plan.scopes).includes(key))) showAll();
    };
    grid.onclick = async (e) => {
      const el = e.target.closest("button");
      if (!el || el.disabled || saving) return;
      if (el.dataset.action === "retry-online") {
        try { await loadCatalog(true); render(); } catch (err) { toast(err.message); }
        return;
      }
      if (el.dataset.action === "install") {
        const { tiles, ids, readyBytes } = order;
        if (readyBytes > 20e9 && !(await modal({
          title: `Download ${fmtBytes(readyBytes)}?`, body: "This can take many hours on a home connection.", ok: "Start download",
        }))) return;
        return load(tiles.length ? "install" : "", tiles, ids);
      }
      const [layer, scope] = el.dataset.geo.split("/");
      if (!scope) {
        toggleItem(layer, !state.selection.has(layer));
        render();
        if (preset) await load();
        return;
      }
      remember(false);
      const on = plan.scopes[layer] !== scope;
      plan.scopes[layer] = on ? scope : "";
      render();
      showAll();
    };
    const jobState = () => JSON.stringify([state.status.downloads?.pending, state.status.installedCount]);
    let pending = jobState();
    startPolling(async () => {
      if (!grid.isConnected || !data || saving) return;
      const now = jobState();
      if (pending !== now) {
        try { await loadCatalog(true); } catch { return; }
        pending = now;
        if (grid.isConnected && !saving) drawGrid(quote());
      }
    }, 3000);
  }
  panel.addEventListener("connectivity", () => render());
  function render() {
    if (!data || panel.hidden || !panel.isConnected) return;
    const z = zones[selected],
      estimate = quote(),
      { bytes, current, after, pending, free, fits } = estimate;
    const needsInternet = !canDownload() && pending.some(t => t.layer === "rd5");
    if (grid) {
      saveCoverageDraft({ ...snapshot(), planFile, catalogTiles: (setup || catalogTiles) ? picked.map(t => t.id) : undefined });
      if (setup) state.coverageData = data;
      grid.hidden = false;
      drawGrid(estimate);
    }
    panel.inert = saving;
    const names = { circle: "Radius", polygon: "Polygon", corridor: "Trip buffer" };
    const coords = z?.points[0] || center();
    const scroll = panel.scrollTop;
    const opened = new Set([...panel.querySelectorAll("details[open]")].map((d) => d.className));
    const details = (id, label) => grid ? `<details class="${id}" ${opened.has(id) ? "open" : ""}><summary>${esc(label)}</summary><div class="geo-settings">` : "";
    const end = grid ? "</div></details>" : "";
    const options = (items, value) =>
      Object.entries(items)
        .map(([id, label]) => `<option value="${esc(id)}" ${id === String(value) ? "selected" : ""}>${esc(label)}</option>`)
        .join("");
    const btn = (id, label, disabled = false) =>
      `<button type="button" class="btn small" data-action="${id}" ${disabled ? "disabled" : ""}>${esc(label)}</button>`;
    const tileCount = (n) => n + (n === 1 ? " tile" : " tiles");
    function name(v, i) {
      if (v.name) return v.name;
      if (v.home) return example ? "Denver" : "Home";
      return v.type === "circle" ? "Region " + (i + 1) : names[v.type];
    }
    panel.innerHTML = `<div class="row"><h3>${inlinePanel ? "Regions of interest" : "Offline coverage"}</h3><span class="spacer"></span>
    ${btn("all", "Show all", !zones.length)}
    ${inlinePanel ? "" : `<button class="map-x" data-action="close" aria-label="Close coverage">${ic("x")}</button>`}</div>
    ${grid ? "" : '<a href="#/manage?tab=coverage">Plan all map downloads in Get Content</a>'}
    ${example ? '<div class="muted">Add a region or set home to replace the Denver example.</div>' : ""}
    <form class="row"><input type="search" autocomplete="off" required aria-label="Find a region or home base" placeholder="City, address or lat, lon"><button class="btn small">Find</button></form><div id="homes" aria-live="polite"></div>
    <div class="row">${btn("add", "Pin region")}${btn("polygon", "+ Polygon")}${btn("inspect", "Inspect")}</div>
    ${task ? `<div role="status">${task === "polygon" ? "Click at least three corners." : task === "inspect" ? "Click anywhere to inspect coverage." : task === "pin" ? "Click the map to set home." : "Click the map to add a region."}
      ${task === "polygon" ? btn("finish", "Finish", corners.length < 3) : ""} ${btn("cancel", "Cancel")}</div>` : ""}
    ${zones.length ? `<div class="coverage-regions" aria-label="Regions">${zones.map((v, i) => {
      const custom = v.layers.filter((k) => !grid || v.exclude || plan.scopes[k] === "custom");
      const layers = custom.map((k) => coverageLayer[k]).join(" + ");
      const focal = grid && !v.exclude && !layers && v.type === "circle";
      const label = focal ? "Focal point" : layers || "No layers";
      return `<button type="button" data-region="${i}" aria-pressed="${i === selected}">
        <b>${i + 1}</b><span class="grow"><strong>${esc(name(v, i))}</strong><span class="muted">${v.exclude ? "Exclude · " : ""}${esc(label)}</span></span>
        <span>${focal ? "" : v.type === "polygon" ? "Polygon" : esc(v.km) + " km"}</span></button>`;
    }).join("")}</div>` : "Find a place or pin a region on the map."}
    ${
      z
        ? `${details("geo-edit", "Edit region " + (selected + 1) + " and layers")}<div class="row"><b class="grow">${esc(name(z, selected))}</b>${btn("rename", "Rename")}${btn("drop", "Remove region")}</div>
    <div class="row">${z.type !== "polygon" ? `<label>${names[z.type]} <input id="radius" type="number" min="1" max="3000" value="${z.km}"> km</label>` : ""}<label><input id="exclude" type="checkbox" ${z.exclude ? "checked" : ""}> Exclude tiles</label></div>
    ${z.type === "circle" ? `<div class="row">${coords.map((v, i) => `<label>${i ? "Lon" : "Lat"} <input step="any" type="number" data-xy="${i}" value="${+v.toFixed(5)}"></label>`).join("")}</div>` : ""}
    <div class="muted">${grid ? "Changing a layer switches it to By region. " : ""}Choose layers for this region. BRouter uses 5° tiles for cycling, walking and trails. Local packs use tiles up to 0.1°. Driving needs OSM roads.</div>
    ${Object.entries(coverageLayer)
      .map(([k, label]) => {
        const here = data.tiles.filter((t) => t.layer === k && coverageHit(z, t.bounds));
        return `<label><input type="checkbox" data-layer="${k}" ${z.layers.includes(k) ? "checked" : ""}> ${label} · ${here.length ? downloadSize(total(here)) + " / " + tileCount(here.length) : "Unavailable here"}</label>`;
      })
      .join("")}${end}`
        : ""
    }
    ${details("geo-budget", "Routing budget and storage")}
    <div class="coverage-budget">
    <div class="row"><b>Routing</b><span class="spacer"></span><select id="preset" aria-label="Preset limit">${options({ pocket: "Pocket", standard: "Standard", complete: "Complete", "": "Custom" }, preset)}</select><label><input type="number" min="0" id="budget" placeholder="Auto" value="${esc(budget)}" aria-label="Routing budget in MB"> MB</label></div>
    <div class="coverage-meter ${fits ? "" : "over"}"><i style="width:${Math.min(100, (100 * after) / Math.max(1, limit()))}%"></i></div>
    <div class="row"><b class="${fits ? "" : "warn-text"}">${esc(fmtBytes(after))} of ${esc(fmtBytes(limit()))}</b><span class="spacer"></span>${fits ? "Fits" : esc(fmtBytes(Math.max(after - limit(), bytes + 1048576 - free))) + " over"}</div>
    <div>Installed ${esc(fmtBytes(current))} · Add / update ${downloadSize(bytes)}<br>Peak ${esc(fmtBytes(current + bytes + data.plan.retained))} · Available ${esc(fmtBytes(free))}</div>
    ${data.plan.retained ? `<div>Peak includes ${esc(fmtBytes(data.plan.retained))} retained or partial. ${btn("clear", "Clear unused files", saving)}</div>` : ""}
    ${!fits && zones.length && zones.every((v) => v.home) ? btn("fit", "Suggest a smaller plan around home", saving) : ""}
    ${grid ? "" : `<button class="btn primary" data-action="install" ${needsInternet || !fits || !pending.length || saving || (task && task !== "inspect") ? "disabled" : ""}>${saving ? "Verifying files…" : needsInternet ? "BRouter needs internet" : pending.length ? "Install or update " + tileCount(pending.length) : "No changes"}</button>`}</div>${end}
    ${info ? `<div role="status">${esc(info)}</div>` : ""}
    <div class="row">${btn("undo", "Undo", !undo.length)}${btn("reset", "Reset")}${btn("save", "Save plan")}${planFile ? btn("copy", "Save a copy…") : ""}
    <select id="plans" aria-label="Load saved plan">${options({ "": "New plan…", ...Object.fromEntries(plans.map(f => [f.id, f.path])) }, planFile?.id || "")}</select></div>
    ${details("geo-more", "Home, tile details and updates")}
    <div class="row">${btn("pin", "Pin home")}${btn("gps", "Use GPS")}${inlinePanel ? '<a href="#/maps">Plan a trip in Maps</a>' : btn("trip", "Trip + buffer", trip().length < 2)}</div>
    <div class="coverage-key"><span>Installed</span><span>Proposed</span><span>Stale</span><span>Missing / excluded</span></div>
    <details class="geo-files" ${opened.has("geo-files") ? "open" : ""}><summary>Layers and tile boundaries</summary>
    <p>BRouter 5° tiles include walking, cycling, trails, elevations and limited turn rules. Driving is unsupported. OSM road packs include all four modes and turn rules together. Local 0.1° place packs add addresses, entrances and POIs. Exclusions skip whole touching tiles. Shared tiles count once.</p>
    <p>Selected files</p>
    ${picked.map((t) => `<div>${esc(t.id)} · ${esc(t.version)} · ${downloadSize(t.size)}</div>`).join("")}</details>
    <div class="row">${btn("refresh", "Check for updates", saving || !canDownload())}${btn("remove", "Remove tiles", !picked.some((t) => active[t.id]) || saving)}</div>
    <span class="muted">BRouter · © OpenStreetMap contributors · ODbL</span>${end}`;
    panel.scrollTop = scroll;
    const row = panel.querySelector('[aria-pressed="true"]');
    if (row) row.parentElement.scrollTop = row.offsetTop - row.parentElement.clientHeight / 2 + row.offsetHeight / 2;
    const box = panel.querySelector("#homes");
    liveSearch(panel.querySelector("form input"), box, (q, signal, live) => localLocations(q, center(), book, signal, live), (list, q, live) => {
      box.innerHTML =
        list
          .map((p, i) => `<div class="row"><span class="grow">${esc(p.title)} <span class="muted">${esc(p.type || p.near || "")}</span></span>
            <button class="btn small" data-pick="${i}">Add region</button><button class="linkish" data-home="${i}">Set home</button></div>`)
          .join("") || (live ? "No suggestions yet. Choose Find to search installed packs." : "No match. Enter coordinates or pin a region.");
      box.onclick = (ev) => {
        const { pick, home } = ev.target.dataset;
        const p = list[pick ?? home];
        if (!p) return;
        if (home != null) defaults([p.lat, p.lon]);
        else addCircle([p.lat, p.lon], p.title);
      };
    });
    paint();
  }
  async function load(action = "", ids = [], packs = []) {
    const args = {
      action,
      ids,
      budget: budgetBytes(),
      preset,
      selection: [...state.selection],
      confirm: action === "remove" || action === "clear",
    };
    try {
      if (action || packs.length || (grid && data)) {
        saving = true;
        render();
      }
      if (packs.length) {
        await api("/api/install", { ids: packs });
        toast("Collections added to the Download Manager");
        await loadStatus();
        await loadCatalog(true);
      }
      let result = await api("/api/map/coverage", args);
      if (result === true) {
        info =
          action === "install"
            ? "Verified and installed."
            : action === "clear"
              ? "Unused files cleared."
              : "Selected routing data removed.";
        result = await api("/api/map/coverage", { ...args, action: "", ids: [] });
        await installed();
      }
      data = result;
      data.byID = new Map(data.tiles.map((t) => [t.id, t]));
      active = Object.fromEntries((data.active || []).map((t) => [t.id, t]));
    } catch (err) {
      info = err.message;
      toast(info, 6000);
    } finally {
      saving = false;
      render();
    }
  }
  function updatePlaces(places) {
    const target = savedPresetBudget();
    const suggest = list => recommendContent(state.catalog, list, data, state.status, target);
    const previous = suggest(state.presetPlaces);
    const previousFiles = new Set(previous.files);
    const current = selectionInfo().toInstall;
    // Refresh the whole recommendation only while the original choices match.
    const automatic = !planFile && !preset && budget == null && (example || zones.every(z => z.suggested)) &&
      !Object.values(plan.scopes).some(scope => scope !== "custom") &&
      current.length === previous.items.length && current.every(id => previous.items.includes(id)) &&
      picked.length === previousFiles.size && picked.every(t => previousFiles.has(t));
    state.presetPlaces = places;
    const next = suggest(places);
    if (automatic) {
      state.selection = new Set([...state.selection].filter(id => !current.includes(id)).concat(next.items));
      saveSelection();
      plan.scopes = presetCoverage(next).plan.scopes;
      undo.length = 0;
    } else {
      remember(false);
      for (const file of next.files) plan.scopes[file.layer] ??= "custom";
    }
    const manual = example ? [] : zones.filter(z => !z.suggested);
    zones = next.zones.filter(z => !manual.some(m => m.type === "circle" && String(m.points[0]) === String(z.points[0]))).concat(manual);
    selected = 0;
    example = false;
    task = "";
    info = next.zones.length < places.length ? "Some places have no local files available within this target." : "";
    render();
    showAll();
  }
  function addCircle(p, name) {
    addRegion({ type: "circle", name, km: 25, points: [p], layers: ["rd5"] });
  }
  function addTrip(onlyTrip = false) {
    const points = trip();
    if (points.length < 2) return;
    const z = {
      type: "corridor",
      points,
      km: 10,
      bounds: coverageBounds([{ points, km: 0 }]),
    };
    const available = (k) => data.tiles.some((t) => t.layer === k && coverageHit(z, t.bounds));
    z.layers = [
      mode() === "drive" || tripOptions().provider === "roads" || (tripOptions().provider !== "rd5" && available("roads"))
        ? "roads"
        : "rd5",
    ];
    if (available("places")) z.layers.push("places");
    addRegion(z, onlyTrip);
  }
  function close() {
    panel.hidden = true;
    overlay.setAttribute("hidden", "");
    task = "";
    host.classList.remove("covering");
  }
  async function open(corridor = false, planID = "") {
    panel.hidden = false;
    overlay.removeAttribute("hidden");
    host.classList.add("covering");
    if (!map()) {
      close();
      toast("Wait for the map to load.");
      return;
    }
    info = "";
    panel.textContent = "Reading offline coverage…";
    plans = await planFiles(".coverage.json").catch(() => []);
    const draft = grid && !planID && state.geographicDraft;
    if (draft) ({ zones, selected, example, plan, planFile, budget, preset, catalogTiles } = JSON.parse(draft));
    await load();
    if (!data) {
      if (inlinePanel) {
        if (setup) {
          grid.closest("details").open = true;
          $("#street-map").options[0].textContent = "Maps unavailable";
        }
        panel.innerHTML = `<div class="notice error">${esc(info)}</div><button class="btn small" data-action="retry">Try again</button>`;
        return;
      }
      close();
      return;
    }
    if (!panel.isConnected) return;
    if (setup) choosePresetPlaces(updatePlaces);
    if (planID) return selectPlan(planID).catch(documentError);
    if (draft) showAll();
    else if (corridor) addTrip(true);
    else if (!zones.length) {
      const home = JSON.parse(profileLocal.getItem("ark.coverage.home") || "null");
      if (home) example = false;
      if (grid) {
        zones = [{ type: "circle", points: [home || center()], km: 25, layers: ["rd5"], name: home ? "Home" : example ? "Denver" : "Region 1", home: !!home }];
        focus([{ points: zones[0].points, km: plan.large }]);
        render();
      } else defaults(home || center(), true);
    } else render();
  }
  if (!inlinePanel) host.querySelector(".coverage-open").onclick = () => (panel.hidden ? open() : close());
  if (grid) panel.oninput = (e) => {
    if (e.target.id !== "radius" || !e.target.value || !e.target.validity.valid) return;
    const z = zones[selected], original = z.km;
    z.km = +e.target.value;
    drawGrid(quote(), true);
    paint();
    z.km = original; // onchange records the original value for Undo.
  };
  panel.onchange = (e) => {
    const el = e.target,
      z = zones[selected],
      v = el.value;
    if (el.id === "budget") budget = grid && !v ? null : Math.min(1e9, Math.max(0, +v));
    else if (el.id === "preset") {
      preset = v;
      return load();
    } else if (el.id === "plans") {
      if (v) return selectPlan(v).catch(documentError);
      planFile = null;
      info = "Save to a new plan file.";
    } else if (z && el.matches("#radius,#exclude,[data-layer],[data-xy]")) {
      remember();
      delete z.suggested;
      if (el.id === "radius") z.km = Math.max(1, Math.min(3000, +v));
      if (el.id === "exclude") z.exclude = el.checked;
      if (el.dataset.layer) {
        z.layers = el.checked ? [...z.layers, el.dataset.layer] : z.layers.filter((k) => k !== el.dataset.layer);
        if (grid && !z.exclude) {
          const k = el.dataset.layer;
          plan.scopes[k] = byRegion()[k] || "";
        }
      }
      if (el.dataset.xy != null && Math.abs(+v) <= (+el.dataset.xy ? 180 : 85)) z.points[0][+el.dataset.xy] = +v;
      if (el.id === "radius" || el.dataset.xy != null) focus(zones);
    } else return;
    const focusID = el.id;
    render();
    if (focusID) panel.querySelector("#" + focusID)?.focus({ preventScroll: true });
  };
  panel.onclick = async (e) => {
    const region = e.target.closest("[data-region]");
    if (region) {
      selected = +region.dataset.region;
      task = "";
      focus([zones[selected]]);
      render();
      panel.querySelector('[aria-pressed="true"]').focus({ preventScroll: true });
      return;
    }
    const a = e.target.closest("[data-action]")?.dataset.action;
    if (!a) return;
    if (a === "all") return showAll();
    if (a === "rename") {
      const name = prompt("Region name", zones[selected].name || "")?.trim();
      if (!name) return;
      remember();
      delete zones[selected].suggested;
      zones[selected].name = name;
    }
    if (a === "retry") return open();
    if (a === "close") return close();
    if (a === "reset" || a === "fit")
      return defaults(JSON.parse(profileLocal.getItem("ark.coverage.home") || "null") || zones[0]?.points[0] || center(), true);
    if (a === "undo") {
      ({ zones, selected, example, plan, budget, preset } = JSON.parse(undo.pop()));
      task = "";
      info = "Previous coverage restored.";
      if (grid) return load().then(showAll);
      focus(zones);
    }
    if (a === "drop") {
      remember();
      zones.splice(selected, 1);
      selected = Math.max(0, selected - 1);
      render();
      return showAll();
    }
    if (a === "save" || a === "copy") {
      try {
        const entry = { zones, budget, preset, example };
        if (grid) {
          entry.plan = plan;
          entry.packs = geographicItems().filter((i) => state.selection.has(i.id)).map((i) => i.id);
        }
        const saved = await savePlan(a === "copy" ? null : planFile,entry,"Offline coverage",".coverage.json");
        if (!saved?.id) return;
        planFile = {id:saved.id, revision:saved.revision, name:saved.name};
        plans = await planFiles(".coverage.json");
        info = "Saved " + saved.name;
      } catch (e) { documentError(e); }
    }
    if (["add", "pin", "inspect", "polygon"].includes(a)) {
      task = a;
      info = "";
      corners = [];
    }
    if (a === "cancel") task = "";
    if (a === "finish") return addRegion({ type: "polygon", km: 0, points: corners, layers: ["rd5"] });
    if (a === "gps") {
      const p = await gps().catch(() => null);
      if (p) return defaults(p);
      info = "Waiting for a USB GPS fix. Try again when ready.";
    }
    if (a === "trip") return addTrip();
    if (a === "refresh") return load("refresh");
    if (a === "install")
      return load(
        "install",
        picked.map((t) => t.id)
      );
    if (
      a === "clear" &&
      (await modal({
        title: "Clear unused routing files?",
        body: "Remove old versions and incomplete downloads? Incomplete files will need to download again.",
        ok: "Clear",
        danger: true,
      }))
    )
      return load("clear");
    if (a === "remove") {
      const ids = picked.filter((t) => active[t.id]).map((t) => t.id);
      if (
        await modal({
          title: "Remove routing data?",
          body: `Remove ${ids.length} installed tiles used by this plan? Other plans sharing these files will lose coverage too. Your maps and visual layers will stay.`,
          ok: "Remove",
          danger: true,
        })
      )
        return load("remove", ids);
    }
    render();
  };
  function click(p) {
    if (panel.hidden) return false;
    if (!data || saving) return true;
    if (task === "pin") {
      defaults(p);
      return true;
    }
    if (task === "add") {
      addCircle(p);
      return true;
    }
    if (task === "polygon") {
      corners.push(p);
    } else {
      const here = (t) => t.bounds[0] <= p[0] && p[0] < t.bounds[2] && t.bounds[1] <= p[1] && p[1] < t.bounds[3];
      info =
        p.map((x) => x.toFixed(4)).join(", ") +
        " · " +
        (data.tiles
          .filter(here)
          .map((t) =>
            [
              coverageLayer[t.layer],
              active[t.id] ? (changed(t) ? "stale " + active[t.id].version : "installed") : "missing",
              t.version,
              data.providers.find((v) => v.id === t.layer)?.modes.join(", "),
            ]
              .filter(Boolean)
              .join(" ")
          )
          .join(" · ") || "No available tiles.");
      task = "";
    }
    render();
    return true;
  }
  overlay.onpointerdown = (e) => {
    if (saving || !e.target.dataset.handle) return;
    remember();
    drag = +e.target.dataset.handle;
    overlay.setPointerCapture(e.pointerId);
  };
  overlay.onpointermove = (e) => {
    if (drag == null) return;
    const rect = host.getBoundingClientRect(),
      c = map().unproject([e.clientX - rect.left, e.clientY - rect.top]),
      p = [c.lat, c.lng],
      z = zones[selected];
    delete z.suggested;
    if (z.type === "circle" && drag === 1) z.km = Math.max(1, Math.min(3000, Math.round(haversineKm(p, z.points[0]))));
    else z.points[drag] = p;
    render();
  };
  overlay.onpointerup = overlay.onpointercancel = () => {
    drag = null;
  };
  return { open, close, paint, click };
}
