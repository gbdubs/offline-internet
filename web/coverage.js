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
function coverageTiles(zones, tiles) {
  const include = zones.filter((z) => !z.exclude),
    exclude = zones.filter((z) => z.exclude);
  return tiles.filter(
    (t) =>
      include.some((z) => z.layers.includes(t.layer) && coverageHit(z, t.bounds)) &&
      !exclude.some((z) => z.layers.includes(t.layer) && coverageHit(z, t.bounds))
  );
}
let atlasPromise;
const getAtlas = () => (atlasPromise ||= api("/atlas.json"));
async function localLocations(q, center, book) {
  const xy = q.trim().split(/[, ]+/).map(Number);
  if (xy.length === 2 && Math.abs(xy[0]) <= 85 && Math.abs(xy[1]) <= 180) return [{ title: q, lat: xy[0], lon: xy[1] }];
  const atlas = await getAtlas(),
    needle = q.trim().toLowerCase();
  const cities = atlas.cities
    .filter((c) => c[0].toLowerCase().startsWith(needle))
    .slice(0, 5)
    .map(([name, lat, lon, country]) => ({ title: name + ", " + country, lat, lon }));
  const data = await api("/api/find/map?" + new URLSearchParams({ q, book, lat: center[0], lon: center[1] })).catch(() => ({}));
  return [...cities, ...(data.pins || [])].slice(0, 12);
}
function offlineCoverage({ host, book, map, trip, gps, installed, mode, example = false }) {
  host.insertAdjacentHTML(
    "beforeend",
    `<button class="btn small coverage-open">${ic("download", "sm")}Offline coverage</button>
    <svg class="coverage-map" aria-hidden="true" hidden></svg><section class="map-mine coverage small" hidden aria-label="Offline coverage"></section>`
  );
  const panel = host.querySelector(".coverage"),
    overlay = host.querySelector(".coverage-map"),
    button = host.querySelector(".coverage-open");
  let data,
    active,
    zones = [],
    selected = 0,
    task = "",
    undo = [],
    budget = 500,
    preset = "pocket",
    saving = false,
    drag,
    info = "",
    picked = [];
  const saved = () => JSON.parse(localStorage.getItem("ark.coverage.plans") || "{}");
  const remember = () => {
    undo.push(JSON.stringify(zones));
    if (undo.length > 40) undo.shift();
  };
  const center = () => {
    const c = map().getCenter();
    return [c.lat, ((c.lng + 540) % 360) - 180];
  };
  const focus = (p, km) =>
    map().easeTo({
      center: [p[1], p[0]],
      offset: [-Math.min(188, host.clientWidth / 5), 0],
      zoom: Math.max(
        1,
        Math.min(
          15,
          Math.log2(
            (40075 * Math.cos((p[0] * Math.PI) / 180) * Math.min(host.clientHeight, host.clientWidth - 380)) / (km * 1300)
          )
        )
      ),
      duration: 350,
    });
  const limit = () => Math.min(data.limit, budget * 1e6);
  const changed = (t) => {
    const a = active[t.id];
    return (
      !a ||
      a.version !== t.version ||
      a.sha256 !== t.sha256 ||
      a.size !== t.size ||
      a.timezone !== t.timezone ||
      String(a.bounds) !== String(t.bounds)
    );
  };
  const total = (a) => a.reduce((n, t) => n + t.size, 0);
  function quote() {
    picked = coverageTiles(zones, data.tiles);
    const pending = picked.filter(changed),
      bytes = total(pending),
      current = total(Object.values(active)),
      after = current + bytes - total(pending.map((t) => active[t.id]).filter(Boolean));
    return { bytes, current, after, pending, fits: bytes + 1048576 <= data.free && after <= limit() };
  }
  function defaults(p, initial = false) {
    if (!initial) {
      localStorage.setItem("ark.coverage.home", JSON.stringify(p));
      example = false;
    }
    if (zones.length) remember();
    selected = 0;
    task = "";
    const layers = Object.keys(coverageLayer).filter((k) =>
      data.tiles.some((t) => t.layer === k && coverageHit({ type: "circle", points: [p], km: 25 }, t.bounds))
    );
    const circle = (km, layers) => ({ type: "circle", km, layers, points: [[...p]] });
    zones = [
      circle(25, layers.length ? layers : ["rd5"]),
      circle(150, layers.includes("roads") ? ["roads"] : ["rd5"]),
      circle(500, ["rd5"]),
    ];
    while (zones.length > 1 && !quote().fits) zones.pop();
    if (!quote().fits && layers.includes("roads") && layers.includes("rd5")) {
      // The two networks overlap. Keep the one that also supports driving.
      zones[0].layers = layers.filter((k) => k !== "rd5");
    }
    info =
      (example ? "Denver is an example. Choose your home base. " : "") +
      "BRouter has one detail level. " +
      (zones.length < 3 ? "Reduced the plan to fit where possible. " : "") +
      "Change a zone’s radius or layers to adjust the plan.";
    focus(p, zones.at(-1).km);
    render();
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
    zones.forEach((z, i) => {
      const shape = z.type === "circle" ? circleOf(z.points[0], z.km * 1000).coordinates[0].map(([x, y]) => [y, x]) : z.points;
      const tag = z.type === "corridor" ? "polyline" : "polygon";
      // Mask the proposed shape with the actual union of available tiles.
      if (i === selected && !z.exclude)
        for (const k of z.layers) {
          if (!Object.hasOwn(coverageLayer, k)) continue;
          const id = "mask-" + k;
          const covered = picked
            .filter((t) => t.layer === k)
            .map((t) => `<polygon fill="black" points="${path(coverageRect(t.bounds))}"/>`)
            .join("");
          const band =
            tag === "polyline"
              ? `style="fill:none;stroke:url(#partial);stroke-width:${Math.max(2, Math.abs(project(z.points[0]).y - project([z.points[0][0] + z.km / 111, z.points[0][1]]).y) * 2)}"`
              : "";
          html += `<defs><mask id="${id}" maskUnits="userSpaceOnUse" x="0" y="0" width="100%" height="100%"><rect width="100%" height="100%" fill="white"/>${covered}</mask></defs><${tag} points="${path(shape)}" ${band} class="missing" mask="url(#${id})"/>`;
        }
      const style =
        z.type === "corridor"
          ? `style="fill:none;stroke-width:${Math.max(2, Math.abs(project(z.points[0]).y - project([z.points[0][0] + z.km / 111, z.points[0][1]]).y) * 2)};opacity:.24"`
          : "";
      html += `<${tag} class="zone ${i === selected ? "selected" : ""} ${z.exclude ? "missing" : ""}" points="${path(shape)}" ${style}/>`;
    });
    const z = zones[selected];
    if (z) {
      const handles = z.type === "corridor" ? [] : z.points.slice();
      if (z.type === "circle")
        handles.push([z.points[0][0], z.points[0][1] + z.km / (111.32 * Math.cos((z.points[0][0] * Math.PI) / 180))]);
      handles.forEach((p, i) => {
        const q = project(p);
        html += `<circle data-handle="${i}" cx="${q.x}" cy="${q.y}" r="7"/>`;
      });
    }
    overlay.innerHTML = html;
  }
  function render() {
    if (!data || panel.hidden) return;
    const z = zones[selected],
      { bytes, current, after, pending, fits } = quote();
    const names = { circle: "Radius", polygon: "Polygon", corridor: "Trip buffer" };
    const coords = z?.points[0] || center();
    const scroll = panel.scrollTop;
    const options = (items, value) =>
      Object.entries(items)
        .map(([id, label]) => `<option value="${esc(id)}" ${id === String(value) ? "selected" : ""}>${esc(label)}</option>`)
        .join("");
    const btn = (id, label, disabled = false) =>
      `<button type="button" class="btn small" data-action="${id}" ${disabled ? "disabled" : ""}>${esc(label)}</button>`;
    panel.innerHTML = `<div class="row"><h3>Offline coverage</h3><span class="spacer"></span><button class="map-x" data-action="close" aria-label="Close coverage">${ic("x")}</button></div>
    <form class="row"><input required aria-label="Find home base" placeholder="City, address or lat, lon"><button class="btn small">Find</button></form><div id="homes"></div>
    <div class="row">${btn("pin", "Pin home")}${btn("gps", "Use GPS")}${btn("inspect", "Inspect")}</div>
    ${task ? `<b role="status">${task === "polygon" ? "Click each corner, then finish." : task === "inspect" ? "Click anywhere to inspect coverage." : "Click the map to set a center."}</b> ${btn("finish", task === "polygon" ? "Finish" : "Cancel")}` : ""}
    <div class="coverage-budget">
    <div class="row"><b>Storage</b><span class="spacer"></span><select id="preset" aria-label="Preset limit">${options({ pocket: "Pocket", standard: "Standard", complete: "Complete", "": "Custom" }, preset)}</select><label><input type="number" min="0" id="budget" value="${budget}" aria-label="Routing budget in MB"> MB</label></div>
    <div class="coverage-meter ${fits ? "" : "over"}"><i style="width:${Math.min(100, (100 * after) / Math.max(1, limit()))}%"></i></div>
    <div class="row"><b class="${fits ? "" : "warn-text"}">${esc(fmtBytes(after))} of ${esc(fmtBytes(limit()))}</b><span class="spacer"></span>${fits ? "Fits" : esc(fmtBytes(Math.max(after - limit(), bytes + 1048576 - data.free))) + " over"}</div>
    <div>Installed ${esc(fmtBytes(current))} · Add / update ${esc(fmtBytes(bytes))}<br>Peak ${esc(fmtBytes(current + bytes + data.plan.retained))} · Available ${esc(fmtBytes(data.free))}</div>
    ${data.plan.retained ? `<div>Peak includes ${esc(fmtBytes(data.plan.retained))} retained or partial. ${btn("clear", "Clear unused files", saving)}</div>` : ""}
    ${!fits && zones.length ? btn("fit", "Suggest a smaller plan around home", saving) : ""}
    <button class="btn primary" data-action="install" ${!fits || !pending.length || saving ? "disabled" : ""}>${saving ? "Verifying files…" : pending.length ? "Install or update " + pending.length + " tiles" : "No changes"}</button></div>
    ${
      z
        ? `<div class="row"><select aria-label="Edit zone" id="zone">${options(
            zones.map(
              (v, i) =>
                `${i + 1} · ${v.exclude ? "Exclude " : ""}${names[v.type]}${v.type === "polygon" ? "" : " · " + v.km + " km"}`
            ),
            selected
          )}</select>${btn("drop", "Remove zone")}</div>
    <div class="row">${z.type !== "polygon" ? `<label>${names[z.type]} <input id="radius" type="number" min="1" max="3000" value="${z.km}"> km</label>` : ""}<label><input id="exclude" type="checkbox" ${z.exclude ? "checked" : ""}> Exclude tiles</label></div>
    ${z.type === "circle" ? `<div class="row">${coords.map((v, i) => `<label>${i ? "Lon" : "Lat"} <input step="any" type="number" data-xy="${i}" value="${+v.toFixed(5)}"></label>`).join("")}</div>` : ""}
    <div class="muted">BRouter supports cycling, walking and trails. Driving needs OSM roads. Turn rules stay with each network.</div>
    ${Object.entries(coverageLayer)
      .map(([k, label]) => {
        const here = data.tiles.filter((t) => t.layer === k && coverageHit(z, t.bounds));
        return `<label><input type="checkbox" data-layer="${k}" ${z.layers.includes(k) ? "checked" : ""}> ${label} · ${here.length ? esc(fmtBytes(total(here))) + " / " + here.length + " tiles" : "Unavailable here"}</label>`;
      })
      .join("")}`
        : "Choose a home base to start."
    }
    <div class="row">${btn("add", "+ Center")}${btn("polygon", "+ Polygon")}${btn("trip", "Trip + buffer", trip().length < 2)}</div>
    <div class="coverage-key"><span>Installed</span><span>Proposed</span><span>Stale</span><span>Missing / excluded</span></div>
    <div role="status">${esc(info)}</div>
    <details><summary>Layers and tile boundaries</summary>
    <p>BRouter 5° tiles include walking, cycling, trails, elevations and limited turn rules. Driving is unsupported. OSM road packs include all four modes and turn rules together. Local 0.1° place packs add addresses, entrances and POIs. Exclusions skip whole touching tiles. Shared tiles count once.</p>
    <p>Visual maps and terrain are separate. <a href="#/manage?cat=maps">Manage layers</a></p>
    ${(data.layers || []).map((x) => `<div>${esc(x.title)} · ${esc(fmtBytes(x.size))} · ${x.installed ? "Installed" : "Available"}</div>`).join("")}
    <p>Selected files</p>
    ${picked.map((t) => `<div>${esc(t.id)} · ${esc(t.version)} · ${esc(fmtBytes(t.size))}</div>`).join("")}</details>
    <div class="row">${btn("undo", "Undo", !undo.length)}${btn("reset", "Reset")}${btn("save", "Save plan")}</div>
    <select id="plans" aria-label="Load saved plan">${options({ "": "Load saved plan…", ...Object.fromEntries(Object.keys(saved()).map((k) => [k, k])) }, "")}</select>
    <div class="row">${btn("refresh", "Check for updates", saving)}${btn("remove", "Remove data", !picked.some((t) => active[t.id]) || saving)}</div>
    <span class="muted">BRouter · © OpenStreetMap contributors · ODbL</span>`;
    panel.scrollTop = scroll;
    panel.querySelector("form").onsubmit = async (e) => {
      e.preventDefault();
      const box = panel.querySelector("#homes");
      box.textContent = "Searching offline…";
      const list = await localLocations(e.target.querySelector("input").value, center(), book);
      box.innerHTML =
        list
          .map((p, i) => `<button class="linkish" data-pick="${i}">${esc(p.title)} · ${esc(p.type || p.near || "")}</button>`)
          .join("") || "No match. Enter coordinates or pin home.";
      box.onclick = (ev) => {
        const p = list[ev.target.dataset.pick];
        if (p) defaults([p.lat, p.lon]);
      };
    };
    paint();
  }
  async function load(action = "", ids = []) {
    const args = {
      action,
      ids,
      budget: Math.floor(budget * 1e6),
      preset,
      selection: [...state.selection],
      confirm: action === "remove" || action === "clear",
    };
    try {
      if (action) {
        saving = true;
        render();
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
        installed();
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
  function addTrip(onlyTrip = false) {
    const points = trip();
    if (points.length < 2) return;
    remember();
    const z = {
      type: "corridor",
      points,
      km: 10,
      bounds: points.reduce(
        ([s, w, n, e], [y, x]) => [Math.min(s, y), Math.min(w, x), Math.max(n, y), Math.max(e, x)],
        [90, 180, -90, -180]
      ),
    };
    const available = (k) => data.tiles.some((t) => t.layer === k && coverageHit(z, t.bounds));
    z.layers = [
      mode() === "drive" || tripOptions().provider === "roads" || (tripOptions().provider !== "rd5" && available("roads"))
        ? "roads"
        : "rd5",
    ];
    if (available("places")) z.layers.push("places");
    if (onlyTrip) zones = [];
    zones.push(z);
    selected = zones.length - 1;
    info = "Buffer follows the trip. Driving needs road packs. Hatched areas lack at least one selected layer.";
    const [s, w, n, e] = z.bounds;
    focus([(s + n) / 2, (w + e) / 2], z.km + haversineKm([s, w], [n, e]) / 2);
    render();
  }
  function close() {
    panel.hidden = true;
    overlay.setAttribute("hidden", "");
    task = "";
    host.classList.remove("covering");
  }
  async function open(corridor = false) {
    panel.hidden = false;
    overlay.removeAttribute("hidden");
    host.classList.add("covering");
    if (!map()) {
      close();
      toast("Wait for the map to load.");
      return;
    }
    panel.textContent = "Reading offline coverage…";
    await load();
    if (!data) {
      close();
      return;
    }
    if (corridor) addTrip(true);
    else if (!zones.length) {
      const home = JSON.parse(localStorage.getItem("ark.coverage.home") || "null");
      if (home) example = false;
      defaults(home || center(), true);
    } else render();
  }
  button.onclick = () => (panel.hidden ? open() : close());
  panel.onchange = (e) => {
    const el = e.target,
      z = zones[selected],
      v = el.value;
    if (el.id === "budget") budget = Math.min(1e9, Math.max(0, +v));
    else if (el.id === "preset") {
      preset = v;
      return load();
    } else if (el.id === "zone") {
      selected = +v;
      task = "";
    } else if (el.id === "plans" && v) {
      remember();
      ({ zones, budget, preset } = saved()[v]);
      selected = 0;
      if (zones.length) focus(zones[0].points[0], zones[0].km || 50);
      return load();
    } else if (z && el.matches("#radius,#exclude,[data-layer],[data-xy]")) {
      remember();
      if (el.id === "radius") z.km = Math.max(1, Math.min(3000, +v));
      if (el.id === "exclude") z.exclude = el.checked;
      if (el.dataset.layer)
        z.layers = el.checked ? [...z.layers, el.dataset.layer] : z.layers.filter((k) => k !== el.dataset.layer);
      if (el.dataset.xy != null && Math.abs(+v) <= (+el.dataset.xy ? 180 : 85)) z.points[0][+el.dataset.xy] = +v;
    } else return;
    const focusID = el.id;
    render();
    if (focusID) panel.querySelector("#" + focusID)?.focus({ preventScroll: true });
  };
  panel.onclick = async (e) => {
    const a = e.target.closest("[data-action]")?.dataset.action;
    if (!a) return;
    if (a === "close") return close();
    if (a === "reset" || a === "fit")
      return defaults(JSON.parse(localStorage.getItem("ark.coverage.home") || "null") || zones[0]?.points[0] || center(), true);
    if (a === "undo") {
      zones = JSON.parse(undo.pop());
      selected = 0;
      task = "";
      info = "Previous areas restored.";
      if (zones.length) focus(zones[0].points[0], Math.max(25, ...zones.map((z) => z.km)));
    }
    if (a === "drop") {
      remember();
      zones.splice(selected, 1);
      selected = 0;
    }
    if (a === "save") {
      const name = prompt("Name this coverage plan")?.trim();
      if (name) {
        localStorage.setItem("ark.coverage.plans", JSON.stringify({ ...saved(), [name]: { zones, budget, preset } }));
        info = "Saved on this Mac.";
      }
    }
    if (["add", "pin", "inspect", "polygon"].includes(a)) {
      task = a;
      info = "";
      if (a === "polygon") {
        remember();
        selected = zones.length;
      }
    }
    if (a === "finish") {
      if (task === "polygon" && (zones[selected]?.points.length || 0) < 3) {
        zones.splice(selected, 1);
        selected = 0;
      }
      task = "";
    }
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
          body: `Remove ${ids.length} installed tiles used by this area? Other plans sharing these files will lose coverage too. Your maps and visual layers will stay.`,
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
    if (!data) return true;
    if (task === "pin") {
      defaults(p);
      return true;
    }
    if (task === "add") {
      remember();
      zones.push({ type: "circle", km: 25, points: [p], layers: ["rd5"] });
      selected = zones.length - 1;
      task = "";
    } else if (task === "polygon") {
      if (!zones[selected]) zones.push({ type: "polygon", km: 0, points: [], layers: ["rd5"] });
      zones[selected].points.push(p);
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
    if (!e.target.dataset.handle) return;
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
    if (z.type === "circle" && drag === 1) z.km = Math.max(1, Math.min(3000, Math.round(haversineKm(p, z.points[0]))));
    else z.points[drag] = p;
    render();
  };
  overlay.onpointerup = overlay.onpointercancel = () => {
    drag = null;
  };
  return { open, close, paint, click };
}
