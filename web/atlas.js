// Public-domain Natural Earth locator for libraries without a street map.
"use strict";
async function routeAtlas(host, params, coveragePanel) {
  const atlas = await getAtlas();
  const detail = await api("/atlas-detail.json").catch(() => null);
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
    <div class="row"><button class="btn small primary" id="atlas-plan">${ic("directions","sm")}Directions</button><button class="btn small" id="atlas-fit">Fit trip</button></div></div>
    <div class="atlas-zoom">${zoomTools}</div>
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
  let matches = [], selectMatch, highlight = -1, place, labels = [];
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
    labels = [];
    if (ruler) {
      // Choose a round distance that fits in 95 pixels at the center latitude.
      const pixels = scale() * (usesMiles ? 1.609344 : 1) / (111.32 * stretch());
      const base = 10 ** Math.floor(Math.log10(95 / pixels));
      const distance = [5, 2, 1].find(n => n * base * pixels <= 95) * base;
      ruler.style.width = Math.round(distance * pixels) + "px";
      ruler.textContent = +distance.toPrecision(2) + (usesMiles ? " mi" : " km");
    }
    function label(name, y, x) {
      if (y < end.lat || y > top.lat || x < top.lng || x > end.lng) return;
      const p = map.project([x, y]);
      if (detail && (p.y < 8 || p.y > h - 26 || (p.y < 62 && p.x < 240))) return;
      const right = p.x + 18 + ctx.measureText(name).width;
      if (right > w || labels.some(q => Math.abs(q.y - p.y) < 22 && p.x < q.right && right > q.x)) return;
      labels.push({ ...p, right, title: name, lat: y, lon: x });
      ctx.fillStyle = color("text");
      ctx.fillRect(p.x - 2, p.y - 2, 4, 4);
      ctx.strokeStyle = color("bg");
      ctx.lineWidth = 3;
      ctx.strokeText(name, p.x + 10, p.y + 4);
      ctx.fillText(name, p.x + 10, p.y + 4);
    }
    if (place) {
      const p = map.project([place.lon, place.lat]);
      ctx.fillStyle = color("pin-selected");
      ctx.beginPath();
      ctx.arc(p.x, p.y, 7, 0, Math.PI * 2);
      ctx.fill();
      label(place.title, place.lat, place.lon);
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
    if (options?.visible() && !preview) (d.routes || []).forEach((r, i) => {
      if (i !== d.choice) line(r.points, color("muted"), 4);
    });
    for (const seg of preview || d.segs) {
      ctx.setLineDash(seg.gap ? [6, 7] : []);
      line(seg.points, color(seg.gap ? "danger" : "accent"), 4);
      ctx.setLineDash([]);
    }
    for (const { point, pin } of tripOffsets(preview || d.segs, previewStops || d.waypoints)) {
      ctx.setLineDash([3, 5]);
      line([point, pin], color("muted"), 2);
      ctx.setLineDash([]);
      const p = map.project([point[1], point[0]]);
      ctx.beginPath();
      ctx.arc(p.x, p.y, 5, 0, Math.PI * 2);
      ctx.fillStyle = color("accent");
      ctx.fill();
    }
    if (!options?.searching()) (previewStops || d.waypoints).forEach(([y, x], i) => {
      if (drag?.index === i && drag.point) [y, x] = drag.point;
      const p = map.project([x, y]);
      ctx.beginPath();
      ctx.arc(p.x, p.y, 11, 0, Math.PI * 2);
      ctx.fillStyle = color("text");
      ctx.fill();
      ctx.fillStyle = color("panel");
      ctx.textAlign = "center";
      ctx.fillText(d.endOnly ? 2 : i + 1, p.x, p.y + 4);
      ctx.textAlign = "left";
    });
    function drawMatch({point: [y,x]}, i) {
      const p = map.project([x,y]);
      ctx.beginPath();
      ctx.arc(p.x, p.y, highlight === i ? 15 : 11, 0, Math.PI * 2);
      ctx.fillStyle = color("accent");
      ctx.fill();
      ctx.strokeStyle = color("panel");
      ctx.lineWidth = 2;
      ctx.stroke();
      ctx.fillStyle = color("on-accent");
      ctx.textAlign = "center";
      ctx.fillText(i + 1, p.x, p.y + 4);
      ctx.textAlign = "left";
    }
    for (let i = matches.length - 1; i >= 0; i--) if (i !== highlight) drawMatch(matches[i], i);
    if (matches[highlight]) drawMatch(matches[highlight], highlight);
    coverage?.paint();
  }
  function redraw(segs, stops) {
    previewStops = stops;
    preview = segs;
    if (preview) fitTrip();
    else draw();
    const trip = d.routes?.[d.choice || 0];
    bar.hidden = !d.waypoints.length;
    host.querySelector("#atlas-fit").hidden = bar.hidden;
    bar.innerHTML = `<select aria-label="Travel mode">${FOLLOW_MODES.map(([k, label]) => `<option value="${k}" ${k === d.mode ? "selected" : ""}>${esc(label)}</option>`).join("")}</select>
      <span class="grow">${esc(preview ? "Previewing a detour. Choose Insert stop or Back." : d.busy ? "Finding the way…" : d.error || (trip ? [routeSummary(trip), trip.guidance, tripOffsetNote(d.segs, d.waypoints)].filter(Boolean).join(" · ") : d.segs.length ? fmtDistance(d.segs.reduce((n, s) => n + s.meters, 0) / 1000) + " · straight lines" : "Click the map or search to add stops."))}</span>
      <div class="row wrap">
        ${!preview && !d.busy && d.mode !== "straight" && !navProblem(d.segs, d.waypoints) ? `<button class="btn small" data-go="directions">${ic("list", "sm")}${esc(directionsLabel(d.segs))}</button>` : ""}
        <button class="btn small" data-go="undo" ${d.waypoints.length ? "" : "disabled"}>Undo</button><button class="btn small" data-go="clear">Clear</button><button class="btn small primary" data-go="options">Trip options</button></div>`;
  }
  const change = (keepView = false) =>
    routeDraft(d, "", d.mode, () => {
      redraw();
      options.render();
      if (keepView !== true && options.visible() && !options.searching() && !d.busy && d.waypoints.length) fitTrip();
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
  function mapPick(e) {
    if (!coveragePanel && !host.classList.contains("covering")) {
      const x = e.offsetX, y = e.offsetY;
      const match = matches[highlight] && nearPin(matches[highlight].point, e) ? highlight : matches.findIndex(m => nearPin(m.point, e));
      if (match >= 0) return selectMatch(match);
      if (options.visible() && !options.picking() && !preview && !matches.length) {
        // Test the same projected paths that are drawn above, in CSS pixels.
        for (const [i, r] of (d.routes || []).entries()) {
          if (i === d.choice) continue;
          const path = new Path2D();
          for (const [lat, lon] of r.points) {
            const p = map.project([lon, lat]);
            path.lineTo(p.x, p.y);
          }
          ctx.lineWidth = 14;
          if (ctx.isPointInStroke(path, x * devicePixelRatio, y * devicePixelRatio)) return options.choose(i);
        }
      }
      const hit = labels.find(l => Math.abs(y - l.y) <= 10 && x >= l.x - 6 && x <= l.right);
      if (hit && !options.visible()) return details(hit);
      if (hit && options.picking()) return options.pick([hit.lat, hit.lon], hit.title);
    }
    add(point(e));
  }
  function add(p, name = "") {
    if (!coverage.click(p)) {
      if (options?.visible()) {
        if (!options.pick(p, name)) toast("Choose Add stop or a location field first.");
        return;
      }
      if (place) { place = null; host.querySelector("#atlas-results").textContent = ""; }
      d.names ||= [];
      d.names[d.waypoints.length] = name;
      d.destination = name;
      d.bend = null;
      d.waypoints.push(p);
      change();
    }
  }
  function point(e) {
    const { lat, lng } = map.unproject([e.offsetX, e.offsetY]);
    return [lat, lng];
  }
  function nearPin([y,x], e) {
    const pos = map.project([x,y]);
    return Math.hypot(e.offsetX - pos.x, e.offsetY - pos.y) <= 13;
  }
  function pinAt(e) {
    if (!options?.visible() || options.searching() || preview || matches.length || host.classList.contains("covering")) return -1;
    return d.waypoints.findLastIndex(p => nearPin(p, e));
  }
  canvas.onpointerdown = (e) => {
    if (!e.isPrimary || e.button !== 0) return;
    canvas.setPointerCapture(e.pointerId);
    drag = { index: pinAt(e), x: e.offsetX, y: e.offsetY, lat, lng, center: point(e), circle: coverage.drawing() };
  };
  canvas.onpointermove = (e) => {
    if (!e.isPrimary) return;
    if (!drag) {
      canvas.style.cursor = pinAt(e) >= 0 ? "grab" : matches.some(m => nearPin(m.point, e)) ? "pointer" : "";
      return;
    }
    const dx = e.offsetX - drag.x, dy = e.offsetY - drag.y;
    if (!drag.moved && Math.hypot(dx, dy) < 4) return;
    drag.moved = true;
    if (drag.index >= 0) {
      const [y, x] = d.waypoints[drag.index], p = map.project([x, y]);
      const pos = map.unproject([p.x + dx, p.y + dy]);
      drag.point = [+pos.lat.toFixed(6), +pos.lng.toFixed(6)];
      canvas.style.cursor = "grabbing";
      return draw();
    }
    if (drag.circle) return coverage.previewCircle(drag.center, point(e));
    lat = Math.max(-85, Math.min(85, drag.lat + (dy * Math.cos(drag.lat * Math.PI / 180)) / scale()));
    lng = Math.max(-180, Math.min(180, drag.lng - dx / scale()));
    draw();
  };
  canvas.onpointerup = (e) => {
    if (!drag || !e.isPrimary) return;
    if (drag.index >= 0) {
      const index = d.endOnly ? 1 : drag.index, p = drag.point;
      drag = null;
      canvas.style.cursor = "";
      return p ? options.moveSlot(index, p) : options.editSlot(index);
    }
    if (drag.circle && drag.moved) coverage.finishCircle(drag.center, point(e));
    else if (!drag.moved) mapPick(e);
    drag = null;
  };
  canvas.onpointercancel = (e) => {
    if (!e.isPrimary) return;
    drag = null;
    canvas.style.cursor = "";
    coverage.previewCircle(null);
    draw();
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
    (corridor) => coverage.open(corridor),
    {
      fit: fitTrip,
      async search(q, signal, live) {
        const center = { lat, lon: lng };
        const places = await localLocations(q, [lat, lng], "", signal, live, true, zoom, live ? 12 : 120);
        return { places, center };
      },
      fitPlaces: places => fitPoints(mapResultGroup(places).map(p => [p.lat, p.lon])),
      highlight(i) { if (i !== highlight) { highlight = i; draw(); } },
      gps: async () => { const x = (await api("/api/gps")).fix; return x && [x.lat, x.lon]; },
      markers(list, select, active = -1) { highlight = active; matches = list; selectMatch = select; draw(); },
      visible(on) {
        if (!on) d.endOnly = false;
        else { place = null; host.querySelector("#atlas-results").textContent = ""; }
        draw();
      },
    }
  );
  routeDragging(host, canvas, map, () => !options.picking() && !preview && !matches.length ? d : null, change);
  host.querySelector("#atlas-plan").onclick = () => { options.open(); fitTrip(); };
  host.addEventListener("keydown", e => {
    if (e.key === "Escape" && !host.classList.contains("covering") && !e.target.closest("dialog") && options.escape()) e.preventDefault();
  });
  bar.onchange = (e) => {
    d.mode = e.target.value;
    profileLocal.setItem("ark.mapFollow", d.mode);
    change();
  };
  bar.onclick = (e) => {
    const act = e.target.closest("[data-go]")?.dataset.go;
    if (act === "directions") return showDirections(host, d);
    if (act === "options") return host.querySelector("#atlas-plan").click();
    if (act === "undo") {
      if (!undoTripBend(d)) { d.waypoints.pop(); d.names?.pop(); d.destination = d.names?.at(-1) || ""; }
    }
    else if (act === "clear") setTripStops(d, []);
    else return;
    change();
  };
  function fitTrip() {
    fitPoints((preview || d.segs).flatMap(s => s.points).concat(previewStops || d.waypoints));
  }
  function fitPoints(pts) {
    if (!pts.length) return;
    const [s, w, n, e] = pts.reduce(
      ([s, w, n, e], [y, x]) => [Math.min(s, y), Math.min(w, x), Math.max(n, y), Math.max(e, x)],
      [90, 180, -90, -180]
    );
    lat = (s + n) / 2;
    const narrow = canvas.clientWidth <= 760;
    const offset = !options.visible() || narrow ? 0 : (host.querySelector(".trip-panel").offsetWidth + 24) / 2;
    const top = options.visible() && narrow ? host.querySelector(".trip-panel").offsetHeight + 16 : 0;
    const width = Math.max(160, canvas.clientWidth - 2 * offset);
    zoom = pts.length === 1 ? 9 : 16;
    while (zoom > 0 && (((n - s) * scale()) / stretch() > (canvas.clientHeight - top) * 0.75 || (e - w) * scale() > width * 0.68))
      zoom -= 0.25;
    lng = (w + e) / 2 - offset / scale();
    lat += top / 2 * stretch() / scale();
    draw();
  }
  host.querySelector("#atlas-fit").onclick = fitTrip;
  const box = host.querySelector("#atlas-results");
  function details(p) {
    place = p;
    const address = arkAddress.format({ route: "maps", params: new URLSearchParams({ lat: p.lat, lon: p.lon, label: p.title }) });
    box.innerHTML = `<div class="row"><b class="grow">${esc(p.title)}</b><button class="map-x" data-place="close" aria-label="Close place details">${ic("x","sm")}</button></div>
      <div class="muted">${esc([p.type, p.near, fmtCoords(p)].filter(Boolean).join(" · "))}</div>
      <div class="row wrap"><button class="btn small primary" data-place="to">${ic("directions","sm")}Directions</button>
        <button class="btn small" data-place="add">${ic(d.waypoints.length ? "plus" : "flag","sm")}${d.waypoints.length ? "Add stop" : "Start here"}</button>
        <button class="linkish" data-place="copy">${ic("link","sm")} Copy link</button>
        <a href="#/search?${esc(new URLSearchParams({q:p.title}))}">Search library</a></div>`;
    box.onclick = async e => {
      const b = e.target.closest("[data-place]");
      if (!b) return;
      const act = b.dataset.place;
      if (act === "copy") {
        if (await copyText(address)) flashCopied(b);
        return;
      }
      place = null;
      box.textContent = "";
      if (act === "to") {
        const stops = tripStops(d);
        stops[stops.length - 1] = { point: [p.lat, p.lon], name: p.title };
        setTripStops(d, stops);
        options.open();
        change();
        fitTrip();
      } else if (act === "add") {
        add([p.lat, p.lon], p.title);
        options.open();
        fitTrip();
      } else draw();
    };
    map.easeTo({ center: [p.lon, p.lat], zoom: 10 });
  }
  liveSearch(host.querySelector(".atlas-tools form input"), box, (q, signal, live) => localLocations(q, [lat, lng], "", signal, live, true, zoom, 120), (list, q, live) => {
    let shown = 0;
    box.innerHTML = "";
    function nextPage() {
      const start = shown;
      shown = Math.min(list.length, start + 12);
      box.insertAdjacentHTML("beforeend", list.slice(start, shown).map((p, i) => `<button class="map-hit" data-place="${start+i}"><span class="map-num">${start + i + 1}</span>
      <span class="map-t"><b>${esc(p.title)}</b><span class="muted">${esc([p.type,p.near,fmtCoords(p)].filter(Boolean).join(" · "))}</span></span></button>`).join(""));
      if (shown < list.length) box.insertAdjacentHTML("beforeend", '<button class="btn small" data-more>Show more</button>');
      if (start) box.children[start].focus();
      else box.scrollTop = 0;
    }
    if (list.length) nextPage();
    else box.textContent = live ? "No suggestions yet. Choose Find to search installed packs." : "No match.";
    box.onclick = e => {
      const more = e.target.closest("[data-more]");
      if (more) { more.remove(); nextPage(); return; }
      const p = list[e.target.closest("[data-place]")?.dataset.place];
      if (p) details(p);
    };
  }, { reset() { place = null; draw(); } });
  redraw();
  const linked = linkedTrip(params);
  if (linked) {
    Object.assign(d, linked);
    options.open();
    change();
  } else if (params.has("lat") && params.has("lon")) details({lat, lon: lng, title: params.get("label") || "Dropped pin"});
  else if (params.has("coverage")) coverage.open(false,params.get("coverage"));
}
