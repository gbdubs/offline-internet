// A small public-domain Natural Earth locator for libraries without a visual
// map. Use a local equirectangular projection, with no online tile requests.
"use strict";
async function routeAtlas(host, params, coveragePanel) {
  const atlas = await getAtlas();
  if (!host.isConnected) return;
  const zoomTools = `<button class="btn small" id="atlas-out" aria-label="Zoom out">−</button><button class="btn small" id="atlas-in" aria-label="Zoom in">+</button>`;
  host.innerHTML = `<canvas aria-label="Offline overview map"></canvas>
    <span class="atlas-source small">Natural Earth · © OpenStreetMap contributors · BRouter · ODbL</span>
    ${coveragePanel ? `<div class="atlas-tools row">${zoomTools}</div>` : `
    <div class="atlas-tools small"><div class="row"><b>Overview map</b><span class="spacer"></span><a href="#/manage?tab=coverage&amp;item=maps-usa">Add street map</a></div>
    <form class="row"><input type="search" autocomplete="off" required placeholder="City, address or lat, lon" aria-label="Find point"><button class="btn small">Find</button></form>
    <div id="atlas-results" aria-live="polite"></div>
    <div class="row">${zoomTools}<button class="btn small" id="atlas-fit">Fit trip</button></div></div>
    <div class="map-bottom"><div class="map-draw small"></div></div>`}`;
  const canvas = host.querySelector("canvas"),
    ctx = canvas.getContext("2d"),
    bar = host.querySelector(".map-draw");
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
    for (const pts of atlas.borders) line(pts, color("muted"), 0.8);
    ctx.font = "12px system-ui";
    const step = 10 ** Math.ceil(Math.log10(100 / scale()));
    const top = map.unproject([0, 0]),
      end = map.unproject([w, h]);
    for (let x = Math.ceil(top.lng / step) * step; x < end.lng; x += step) {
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
    for (let y = Math.ceil(end.lat / step) * step; y < top.lat; y += step) {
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
    for (const [name, y, x, , rank] of atlas.cities) {
      const p = map.project([x, y]);
      if (
        rank > zoom + 2 ||
        p.x < 0 ||
        p.y < 0 ||
        p.x > w ||
        p.y > h ||
        labels.some((q) => Math.abs(q.x - p.x) < 85 && Math.abs(q.y - p.y) < 22)
      )
        continue;
      labels.push(p);
      ctx.fillStyle = color("text");
      ctx.fillRect(p.x - 2, p.y - 2, 4, 4);
      ctx.fillText(name, p.x + 6, p.y + 4);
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
  canvas.onpointerdown = (e) => {
    canvas.setPointerCapture(e.pointerId);
    drag = [e.offsetX, e.offsetY, lat, lng];
  };
  canvas.onpointermove = (e) => {
    if (!drag) return;
    lat = Math.max(-85, Math.min(85, drag[2] + ((e.offsetY - drag[1]) * stretch()) / scale()));
    lng = Math.max(-180, Math.min(180, drag[3] - (e.offsetX - drag[0]) / scale()));
    draw();
  };
  canvas.onpointerup = (e) => {
    if (drag && Math.hypot(e.offsetX - drag[0], e.offsetY - drag[1]) < 4) {
      const p = map.unproject([e.offsetX, e.offsetY]);
      add([p.lat, p.lng]);
    }
    drag = null;
  };
  canvas.onpointercancel = () => (drag = null);
  const magnify = (n) => {
    zoom = Math.min(18, Math.max(coveragePanel ? -2 : 0, zoom + n));
    draw();
  };
  if (!coveragePanel) canvas.onwheel = (e) => {
    e.preventDefault();
    const p = map.unproject([e.offsetX, e.offsetY]);
    magnify(-Math.sign(e.deltaY) * 0.4);
    const q = map.unproject([e.offsetX, e.offsetY]);
    lat = Math.max(-85, Math.min(85, lat + p.lat - q.lat));
    lng += p.lng - q.lng;
    draw();
  };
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
