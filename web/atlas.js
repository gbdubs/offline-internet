// Public-domain Natural Earth locator for libraries without a street map.
"use strict";
async function routeAtlas(host, params, coveragePanel) {
  const atlas = await getAtlas();
  const detail = coveragePanel && await api("/atlas-detail.json");
  const towns = [];
  if (detail) {
    // Paths use thousandths of a degree east and south of (0, 0).
    for (const key of ["rivers", "lakes", "highways", "roads"]) detail[key] = new Path2D(detail[key]);
    const { towns: places } = await presetPlaceIndex();
    for (const { place } of places) {
      if (place.country === "US") towns.push([place.name.split(",")[0], place.lat, place.lon, place.count]);
    }
    towns.sort((a, b) => b[3] - a[3]);
  }
  if (!host.isConnected) return;
  const zoomTools = `<button class="btn small" id="atlas-out" aria-label="Zoom out">−</button><button class="btn small" id="atlas-in" aria-label="Zoom in">+</button>`;
  host.innerHTML = `<canvas aria-label="Offline overview map"></canvas>
    <span class="atlas-source small">Natural Earth${detail ? " · GeoNames" : ""} · © OpenStreetMap contributors · BRouter · ODbL</span>
    ${coveragePanel ? `<div class="atlas-tools row">
      <button class="btn small" id="atlas-circle" aria-pressed="true">Circle</button>
      <button class="btn small" id="atlas-polygon" aria-pressed="false">Polygon</button>
      <button class="btn small" id="atlas-pan" aria-pressed="false">Pan</button>
      ${zoomTools}</div><span class="atlas-scale"></span>` : `
    <div class="atlas-tools small"><div class="row"><b>Overview map</b><span class="spacer"></span><a href="#/manage?tab=coverage&amp;item=maps-usa">Add street map</a></div>
    <form class="row"><input type="search" autocomplete="off" required placeholder="City, address or lat, lon" aria-label="Find point"><button class="btn small">Find</button></form>
    <div id="atlas-results" aria-live="polite"></div>
    <div class="row">${zoomTools}<button class="btn small" id="atlas-fit">Fit trip</button></div></div>
    <div class="map-bottom"><div class="map-draw small"></div></div>`}`;
  const canvas = host.querySelector("canvas"),
    ctx = canvas.getContext("2d"),
    bar = host.querySelector(".map-draw"),
    ruler = host.querySelector(".atlas-scale");
  const d = { waypoints: [], segs: [], mode: profileLocal.getItem("ark.mapFollow") || "bike" };
  let lat = +(params.get("lat") || 39.7411),
    lng = +(params.get("lon") || -104.986);
  if (!(Math.abs(lat) <= 85 && Math.abs(lng) <= 180)) {
    lat = 0;
    lng = 0;
  }
  let zoom = 6,
    drag,
    coverage,
    options,
    preview = null,
    previewStops = null;
  const scale = () => (512 * 2 ** zoom) / 360,
    stretch = () => Math.cos((lat * Math.PI) / 180);
  const map = {
    getCenter: () => ({ lat, lng }),
    project: ([x, y]) => ({
      x: canvas.clientWidth / 2 + (x - lng) * scale(),
      y: canvas.clientHeight / 2 + ((lat - y) * scale()) / stretch(),
    }),
    unproject: ([x, y]) => ({
      lng: Math.max(-180, Math.min(180, lng + (x - canvas.clientWidth / 2) / scale())),
      lat: Math.max(-85, Math.min(85, lat - ((y - canvas.clientHeight / 2) * stretch()) / scale())),
    }),
    easeTo(o) {
      zoom = Math.min(18, Math.max(coveragePanel ? -2 : 0, o.zoom ?? zoom));
      [lng, lat] = o.center;
      lng -= (o.offset?.[0] || 0) / scale();
      draw();
    },
  };
  function draw() {
    const w = canvas.clientWidth,
      h = canvas.clientHeight;
    canvas.width = w * devicePixelRatio;
    canvas.height = h * devicePixelRatio;
    ctx.scale(devicePixelRatio, devicePixelRatio);
    const css = getComputedStyle(host),
      color = (k) => css.getPropertyValue("--" + k).trim();
    function line(pts, ink, width = 1, fill) {
      ctx.beginPath();
      pts.forEach(([y, x], i) => {
        const p = map.project([x, y]);
        if (!i) ctx.moveTo(p.x, p.y);
        else ctx.lineTo(p.x, p.y);
      });
      if (fill) {
        ctx.fillStyle = fill;
        ctx.fill();
      }
      ctx.strokeStyle = ink;
      ctx.lineWidth = width;
      ctx.stroke();
    }
    ctx.fillStyle = color("accent-2");
    ctx.fillRect(0, 0, w, h);
    for (const pts of atlas.land) line(pts, color("line"), 1, color("bg"));
    if (detail && zoom >= 2) {
      ctx.save();
      const unit = scale() / 1000;
      ctx.translate(w / 2 - lng * scale(), h / 2 + lat * scale() / stretch());
      ctx.scale(unit, unit / stretch());
      ctx.lineJoin = "round";
      ctx.globalAlpha = 0.55;
      ctx.strokeStyle = ctx.fillStyle = color("size-mb");
      ctx.lineWidth = 1 / unit;
      ctx.stroke(detail.rivers);
      ctx.fill(detail.lakes, "evenodd");
      ctx.strokeStyle = color("warn");
      if (zoom >= 4) {
        ctx.globalAlpha = 0.32;
        ctx.stroke(detail.roads);
      }
      ctx.globalAlpha = zoom >= 4 ? 0.7 : 0.36;
      ctx.lineWidth = (zoom >= 5 ? 2 : 1.2) / unit;
      ctx.stroke(detail.highways);
      ctx.restore();
    }
    for (const pts of atlas.borders) line(pts, color("muted"), 0.8);
    ctx.font = "12px system-ui";
    const step = 10 ** Math.ceil(Math.log10(100 / scale()));
    const top = map.unproject([0, 0]),
      end = map.unproject([w, h]);
    for (let x = Math.ceil(top.lng / step) * step; !detail && x < end.lng; x += step) {
      line(
        [
          [85, x],
          [-85, x],
        ],
        color("line")
      );
      ctx.fillStyle = color("muted");
      ctx.fillText(+x.toFixed(4) + "°", map.project([x, 0]).x + 6, h - 30);
    }
    for (let y = Math.ceil(end.lat / step) * step; !detail && y < top.lat; y += step) {
      line(
        [
          [y, -180],
          [y, 180],
        ],
        color("line")
      );
      ctx.fillStyle = color("muted");
      ctx.fillText(+y.toFixed(4) + "°", 8, map.project([0, y]).y - 6);
    }
    const labels = [];
    if (ruler) {
      // Choose a round distance that fits in 95 pixels at the center latitude.
      const pixels = scale() * 1.609344 / (111.32 * stretch());
      const base = 10 ** Math.floor(Math.log10(95 / pixels));
      const miles = [5, 2, 1].find(n => n * base * pixels <= 95) * base;
      ruler.style.width = Math.round(miles * pixels) + "px";
      ruler.textContent = +miles.toPrecision(2) + " mi";
    }
    function label(name, y, x) {
      if (y < end.lat || y > top.lat || x < top.lng || x > end.lng) return;
      const p = map.project([x, y]);
      if (detail && (p.y < 8 || p.y > h - 26 || (p.y < 62 && p.x < 240))) return;
      const right = p.x + 18 + ctx.measureText(name).width;
      if (right > w || labels.some(q => Math.abs(q.y - p.y) < 22 && p.x < q.right && right > q.x)) return;
      labels.push({ ...p, right });
      ctx.fillStyle = color("text");
      ctx.fillRect(p.x - 2, p.y - 2, 4, 4);
      ctx.strokeStyle = color("bg");
      ctx.lineWidth = 3;
      ctx.strokeText(name, p.x + 10, p.y + 4);
      ctx.fillText(name, p.x + 10, p.y + 4);
    }
    for (const [name, y, x, , rank] of atlas.cities) {
      if (rank <= zoom + 2) label(name, y, x);
    }
    if (detail && zoom >= 4) {
      ctx.font = "11px system-ui";
      for (const [name, y, x] of detail.towns) label(name, y, x);
      for (const [name, y, x, count] of towns) {
        if (zoom >= 6 || count >= (zoom >= 5 ? 3 : 6)) label(name, y, x);
      }
    }
    for (const seg of preview || d.segs) {
      ctx.setLineDash(seg.gap ? [6, 7] : []);
      line(seg.points, color(seg.gap ? "danger" : "accent"), 4);
      ctx.setLineDash([]);
    }
    (previewStops || d.waypoints).forEach(([y, x], i) => {
      const p = map.project([x, y]);
      ctx.beginPath();
      ctx.arc(p.x, p.y, 11, 0, Math.PI * 2);
      ctx.fillStyle = color("text");
      ctx.fill();
      ctx.fillStyle = color("panel");
      ctx.fillText(i + 1, p.x - 4, p.y + 4);
    });
    coverage?.paint();
  }
  function redraw(segs, stops) {
    previewStops = stops;
    preview = segs;
    if (preview) fitTrip();
    else draw();
    const trip = d.routes?.[d.choice || 0];
    bar.innerHTML = `<select aria-label="Travel mode">${FOLLOW_MODES.map(([k, label]) => `<option value="${k}" ${k === d.mode ? "selected" : ""}>${esc(label)}</option>`).join("")}</select>
      <span class="grow">${esc(preview ? "Previewing a detour. Choose Insert stop or Back." : d.busy ? "Finding the way…" : d.error || (trip ? routeSummary(trip) + " · " + trip.guidance : d.segs.length ? fmtDistance(d.segs.reduce((n, s) => n + s.meters, 0) / 1000) + " · straight lines" : "Click the map or search to add stops."))}</span>
      <div class="row wrap">
        ${!preview && !d.busy && d.mode !== "straight" && !navProblem(d.segs, d.waypoints) ? `<button class="btn small" data-go="directions">${ic("list", "sm")}${esc(directionsLabel(d.segs))}</button>` : ""}
        <button class="btn small" data-go="undo" ${d.waypoints.length ? "" : "disabled"}>Undo</button><button class="btn small" data-go="clear">Clear</button><button class="btn small primary" data-go="options">Trip options</button></div>`;
  }
  const change = () =>
    routeDraft(d, "", d.mode, () => {
      redraw();
      options.render();
    });
  const trip = () => (d.segs.length ? d.segs.flatMap((s) => s.points) : d.waypoints);
  coverage = offlineCoverage({
    host,
    book: "",
    map: () => map,
    trip,
    mode: () => d.mode,
    example: !params.has("lat"),
    expanded: params.get("item")?.startsWith("places-"),
    gps: async () => {
      const x = (await api("/api/gps")).fix;
      return x && [x.lat, x.lon];
    },
    installed: coveragePanel ? loadStatus : change,
    inlinePanel: coveragePanel,
  });
  function add(p) {
    if (!coverage.click(p)) {
      d.waypoints.push(p);
      change();
    }
  }
  function point(e) {
    const { lat, lng } = map.unproject([e.offsetX, e.offsetY]);
    return [lat, lng];
  }
  canvas.onpointerdown = (e) => {
    if (!e.isPrimary || e.button !== 0) return;
    canvas.setPointerCapture(e.pointerId);
    drag = { x: e.offsetX, y: e.offsetY, lat, lng, center: point(e), circle: coverage.drawing() };
  };
  canvas.onpointermove = (e) => {
    if (!drag || !e.isPrimary) return;
    const dx = e.offsetX - drag.x, dy = e.offsetY - drag.y;
    if (!drag.moved && Math.hypot(dx, dy) < 4) return;
    drag.moved = true;
    if (drag.circle) return coverage.previewCircle(drag.center, point(e));
    lat = Math.max(-85, Math.min(85, drag.lat + (dy * Math.cos(drag.lat * Math.PI / 180)) / scale()));
    lng = Math.max(-180, Math.min(180, drag.lng - dx / scale()));
    draw();
  };
  canvas.onpointerup = (e) => {
    if (!drag || !e.isPrimary) return;
    if (drag.circle && drag.moved) coverage.finishCircle(drag.center, point(e));
    else if (!drag.moved) add(point(e));
    drag = null;
  };
  canvas.onpointercancel = (e) => {
    if (!e.isPrimary) return;
    drag = null;
    coverage.previewCircle(null);
  };
  const magnify = (n, anchor) => {
    const p = anchor && map.unproject(anchor);
    zoom = Math.min(18, Math.max(coveragePanel ? -2 : 0, zoom + n));
    if (p) {
      const q = map.unproject(anchor);
      lat = Math.max(-85, Math.min(85, lat + p.lat - q.lat));
      lng = Math.max(-180, Math.min(180, lng + p.lng - q.lng));
    }
    draw();
  };
  let wheelDelta = 0, wheelAnchor, wheelFrame;
  host.addEventListener("wheel", (e) => {
    if (e.target !== canvas && !e.target.closest(".coverage-map")) return;
    e.preventDefault();
    if (drag || !e.deltaY) return;
    const rect = canvas.getBoundingClientRect();
    wheelAnchor = [e.clientX - rect.left, e.clientY - rect.top];
    // Combine high-frequency trackpad events into a single redraw per frame.
    const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? rect.height : 1;
    wheelDelta -= e.deltaY * unit / 240;
    if (wheelFrame) return;
    wheelFrame = requestAnimationFrame(() => {
      magnify(Math.max(-1, Math.min(1, wheelDelta)), wheelAnchor);
      wheelDelta = wheelFrame = 0;
    });
  }, { passive: false });
  host.querySelector("#atlas-in").onclick = () => magnify(1);
  host.querySelector("#atlas-out").onclick = () => magnify(-1);
  new ResizeObserver(draw).observe(canvas);
  if (coveragePanel) return coverage.open(false,params.get("coverage"));
  host.querySelector("#atlas-fit").after(host.querySelector(".coverage-open"));

  options = tripPanel(
    host,
    "",
    () => d,
    change,
    redraw,
    (corridor) => coverage.open(corridor)
  );
  bar.onchange = (e) => {
    d.mode = e.target.value;
    profileLocal.setItem("ark.mapFollow", d.mode);
    change();
  };
  bar.onclick = (e) => {
    const act = e.target.closest("[data-go]")?.dataset.go;
    if (act === "directions") return showDirections(host, d);
    if (act === "options") return options.open();
    if (act === "undo") d.waypoints.pop();
    else if (act === "clear") d.waypoints = [];
    else return;
    change();
  };
  function fitTrip() {
    const pts = preview ? preview.flatMap((s) => s.points).concat(previewStops) : trip();
    if (!pts.length) return;
    const [s, w, n, e] = pts.reduce(
      ([s, w, n, e], [y, x]) => [Math.min(s, y), Math.min(w, x), Math.max(n, y), Math.max(e, x)],
      [90, 180, -90, -180]
    );
    lat = (s + n) / 2;
    const offset = host.querySelector(".trip-panel").hidden ? 0 : 205;
    const width = Math.max(160, canvas.clientWidth - 2 * offset);
    zoom = 16;
    while (zoom > 0 && (((n - s) * scale()) / stretch() > canvas.clientHeight * 0.6 || (e - w) * scale() > width * 0.68))
      zoom -= 0.25;
    lng = (w + e) / 2 + offset / scale();
    draw();
  }
  host.querySelector("#atlas-fit").onclick = fitTrip;
  const box = host.querySelector("#atlas-results");
  liveSearch(host.querySelector(".atlas-tools form input"), box, (q, signal, live) => localLocations(q, [lat, lng], "", signal, live), (list, q, live) => {
    box.innerHTML =
      list
        .map((p, i) => `<div>${esc(p.title)} ${esc(p.type)} <button class="linkish" data-add="${i}">Add stop</button></div>`)
        .join("") || (live ? "No suggestions yet. Choose Find to search installed packs." : "No match.");
    box.onclick = (ev) => {
      const p = list[ev.target.dataset.add];
      if (!p) return;
      lat = p.lat;
      lng = p.lon;
      zoom = 13;
      box.textContent = "";
      add([lat, lng]);
      draw();
    };
  });
  redraw();
  if (params.has("lat")) map.easeTo({ center: [lng, lat], zoom: 12 });
  else if (params.has("coverage")) coverage.open(false,params.get("coverage"));
}
