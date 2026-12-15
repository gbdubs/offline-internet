// The map editor: draws and changes the points, lines, tracks, areas and
// closures on one of the maps people make. Positions snap to what is already
// drawn, and to the roads, trails, water, borders and buildings the map itself
// shows; holding Option places freely. Every change can be undone, and the map
// saves itself as it changes. Opened by mapTools (web/maptools.js).
"use strict";

const EDIT_TOOLS = [["select", "cursor", "Select and change", "v"], ["point", "pin", "Point", "p"], ["line", "polyline", "Line", "l"],
  ["track", "route", "Track along trails or roads", "t"], ["area", "polygon", "Area", "a"], ["closed", "block", "Closed road or area", "c"]];
const KIND_TITLE = { point: "Point", line: "Line", track: "Track", area: "Area", closed: "Closure" };
const DEFAULT_WIDTH = { line: 3, track: 4, area: 2 };
const SNAP_KINDS = [["mine", "Your drawings"], ["roads", "Roads and trails"], ["other", "Water, borders, buildings"]];
const SNAP_LAYERS = { roads: ["transportation"], other: ["waterway", "water", "boundary", "building", "park", "landcover"] };
const fid = () => "f" + Date.now().toString(36) + Math.random().toString(36).slice(2, 7);

// The area inside a ring of positions, in square meters.
function areaM2(pts) {
  if (pts.length < 3) return 0;
  const lat0 = pts.reduce((s, p) => s + p[0], 0) / pts.length * Math.PI / 180, k = 111320;
  let sum = 0;
  for (let i = 0; i < pts.length; i++) {
    const a = pts[i], b = pts[(i + 1) % pts.length];
    sum += a[1] * k * Math.cos(lat0) * b[0] * k - b[1] * k * Math.cos(lat0) * a[0] * k;
  }
  return Math.abs(sum / 2);
}
function fmtArea(m2) {
  if (usesMiles) return m2 < 2.59e6 ? `${(m2 / 4046.86).toLocaleString(undefined, { maximumFractionDigits: m2 < 40468 ? 1 : 0 })} acres` : `${(m2 / 2.59e6).toLocaleString(undefined, { maximumFractionDigits: 1 })} sq mi`;
  return m2 < 1e6 ? `${(m2 / 1e4).toLocaleString(undefined, { maximumFractionDigits: 1 })} ha` : `${(m2 / 1e6).toLocaleString(undefined, { maximumFractionDigits: 1 })} km²`;
}
const lengthM = pts => pts.reduce((n, p, i) => i ? n + haversineKm(pts[i - 1], p) * 1000 : 0, 0);
function featureMeta(f) {
  if (f.kind === "point") return fmtCoords({ lat: f.points[0][0], lon: f.points[0][1] });
  if (f.kind === "closed") return closedLabel(f.meters);
  if (f.kind === "area") return fmtArea(areaM2(f.points));
  return `${fmtDistance(lengthM(f.points) / 1000)}${f.kind === "track" ? ` · ${f.mode === "gps" ? "recorded" : (FOLLOW_MODES.find(m => m[0] === f.mode)?.[1] || "").toLowerCase()}` : ""}`;
}

// A track's points split into one leg between each pair of waypoints, found
// by walking the points for the nearest to each waypoint in turn.
function trackLegs(f) {
  const w = f.waypoints || [], pts = f.points;
  if (w.length < 2) return null;
  const at = [0];
  let from = 0;
  for (let k = 1; k < w.length - 1; k++) {
    let best = from, bd = Infinity;
    for (let i = from; i < pts.length; i++) { const d = haversineKm(pts[i], w[k]); if (d < bd) { bd = d; best = i; } }
    at.push(best); from = best;
  }
  at.push(pts.length - 1);
  return at.slice(1).map((end, i) => pts.slice(at[i], end + 1));
}
const joinLegs = legs => legs.flatMap((l, i) => i ? l.slice(1) : l);

function mapEditor(ctx, data, { select = "" } = {}) {
  const panel = ctx.editPanel, bar = ctx.editBar, m = ctx.map();
  const doc = m.getContainer().ownerDocument, win = doc.defaultView;
  let features = (data.features || []).map(f => JSON.parse(JSON.stringify(f)));
  let name = data.name, tool = "select", sel = features.some(f => f.id === select) ? select : null, vtx = -1;
  let drawing = null, drag = null, cursor = null, other = null, filter = "";
  const undoStack = [], redoStack = [];
  let lastKey = "", lastAt = 0, dirty = false, saving = null, saveTimer = 0, status = "Saved", closed = false;
  const snapTo = { mine: true, roads: true, other: false, ...JSON.parse(profileLocal.getItem("ark.mapSnapTo") || "{}") };
  const last = (k, d) => profileLocal.getItem(`ark.mapEdit.${k}`) || d;
  const remember = (k, v) => profileLocal.setItem(`ark.mapEdit.${k}`, v);

  const selF = () => features.find(f => f.id === sel);
  const snapshot = () => JSON.stringify({ features, name });
  // change applies fn as one step that can be undone. Steps with the same key
  // close together, such as typing a name, undo as one.
  function change(fn, key = "", { panelToo = true } = {}) {
    if (closed) return;
    const now = Date.now();
    if (!key || key !== lastKey || now - lastAt > 1500) { undoStack.push(snapshot()); if (undoStack.length > 300) undoStack.shift(); redoStack.length = 0; }
    lastKey = key; lastAt = now;
    fn();
    dirty = true; scheduleSave();
    redraw(panelToo);
  }
  function restore(from, to) {
    if (closed || !from.length) return;
    to.push(snapshot());
    const s = JSON.parse(from.pop());
    features = s.features; name = s.name; lastKey = "";
    if (!selF()) sel = null;
    vtx = -1; drawing = null;
    dirty = true; scheduleSave(); redraw();
  }
  const undo = () => restore(undoStack, redoStack), redo = () => restore(redoStack, undoStack);

  // --- saving ---
  function setStatus(s) { status = s; const el = panel.querySelector(".me-status"); if (el) { el.textContent = s; el.classList.toggle("warn-text", s.startsWith("Couldn't")); } }
  function scheduleSave() { clearTimeout(saveTimer); setStatus("Unsaved changes"); saveTimer = setTimeout(save, 600); }
  async function save() {
    clearTimeout(saveTimer);
    while (saving) await saving;
    if (!dirty) return !status.startsWith("Couldn't");
    dirty = false; setStatus("Saving…");
    saving = api("/api/maps/map", { id: data.id, name, note: data.note || "", folder: data.folder || "", features })
      .then(r => { data = { ...data, ...r }; ctx.cache(r); if (!dirty) setStatus("Saved"); return true; })
      .catch(e => { dirty = true; setStatus(`Couldn't save: ${e.message}`); return false; })
      .finally(() => { saving = null; });
    return saving;
  }

  // --- drawing on the map ---
  const handles = [];
  function drawHandles() {
    handles.length = 0;
    const f = selF();
    if (f && tool === "select" && !f.hidden) {
      const pts = f.kind === "track" ? f.waypoints || [] : f.points;
      pts.forEach((p, i) => handles.push({ type: "Feature", properties: { h: "v", i, on: i === vtx ? 1 : 0 }, geometry: ptOf(p) }));
      if (f.kind === "line" || f.kind === "area") {
        const n = f.kind === "area" ? pts.length : pts.length - 1;
        for (let i = 0; i < n; i++) { const a = pts[i], b = pts[(i + 1) % pts.length]; handles.push({ type: "Feature", properties: { h: "m", i }, geometry: ptOf([(a[0] + b[0]) / 2, (a[1] + b[1]) / 2]) }); }
      }
      if (f.kind === "track" && pts.length > 1) {
        (trackLegs(f) || []).forEach((leg, i) => { const mid = leg[Math.floor(leg.length / 2)] || pts[i]; handles.push({ type: "Feature", properties: { h: "m", i }, geometry: ptOf(mid) }); });
      }
    }
    if (drawing) {
      const pts = drawing.kind === "track" ? drawing.waypoints : drawing.points;
      pts.forEach((p, i) => handles.push({ type: "Feature", properties: { h: "d", i, on: 0 }, geometry: ptOf(p) }));
      if (drawing.kind === "track" && drawing.points.length > 1) handles.push({ type: "Feature", properties: { h: "t" }, geometry: lineOf(drawing.points) });
      if (drawing.kind !== "track" && drawing.points.length > 1) handles.push({ type: "Feature", properties: { h: "t" }, geometry: lineOf(drawing.points) });
      if (cursor && pts.length) {
        const tail = drawing.kind === "area" && pts.length > 1 ? [pts.at(-1), cursor.p, pts[0]] : [pts.at(-1), cursor.p];
        handles.push({ type: "Feature", properties: { h: "p" }, geometry: lineOf(tail) });
        if (drawing.kind === "area" && pts.length > 1) handles.push({ type: "Feature", properties: { h: "pa" }, geometry: { type: "Polygon", coordinates: [[...pts, cursor.p, pts[0]].map(p => [p[1], p[0]])] } });
      }
    }
    if (cursor?.how && (drawing || drag || tool !== "select")) handles.push({ type: "Feature", properties: { h: "s", how: cursor.how }, geometry: ptOf(cursor.p) });
    if (tool === "closed" && cursor && !drawing) handles.push({ type: "Feature", properties: { h: "pa" }, geometry: circleOf(cursor.p, closedSize()) });
    ctx.setData("ark-edit", handles);
  }
  function redraw(panelToo = true) {
    ctx.draw(); drawHandles(); renderBar();
    if (panelToo) renderPanel();
  }

  // --- snapping ---
  const boxes = new WeakMap();
  function bboxOf(f) {
    let b = boxes.get(f);
    if (b && b.n === f.points.length && b.p0 === f.points[0]) return b;
    b = { s: 90, w: 180, n: f.points.length, p0: f.points[0], N: -90, E: -180 };
    for (const p of f.points) { b.s = Math.min(b.s, p[0]); b.N = Math.max(b.N, p[0]); b.w = Math.min(b.w, p[1]); b.E = Math.max(b.E, p[1]); }
    boxes.set(f, b);
    return b;
  }
  // The nearest point on segment ab (screen points) to q, as a fraction of the way.
  function along(a, b, q) {
    const dx = b.x - a.x, dy = b.y - a.y, len = dx * dx + dy * dy;
    return len ? Math.max(0, Math.min(1, ((q.x - a.x) * dx + (q.y - a.y) * dy) / len)) : 0;
  }
  let snapLayerIds = null, snapLayerStyle = null;
  function baseSnapLayers() {
    const style = m.getStyle();
    if (snapLayerStyle !== style.layers.length) {
      snapLayerStyle = style.layers.length;
      snapLayerIds = {};
      for (const [k, srcs] of Object.entries(SNAP_LAYERS)) snapLayerIds[k] = style.layers.filter(l => !l.id.startsWith("ark-") && (l.type === "line" || l.type === "fill") && srcs.includes(l["source-layer"])).map(l => l.id);
      snapLayerIds.roads.push(...["ark-trails"].filter(id => m.getLayer(id)));
    }
    return [...(snapTo.roads ? snapLayerIds.roads : []), ...(snapTo.other ? snapLayerIds.other : [])];
  }
  // Where a pointer event puts a position: on something nearby when snapping.
  function snapAt(e, skip = null) {
    const raw = [+e.lngLat.lat.toFixed(6), +e.lngLat.lng.toFixed(6)];
    if (e.originalEvent?.altKey || !(snapTo.mine || snapTo.roads || snapTo.other)) return { p: raw };
    const pt = e.point, R = 11;
    let best = null;
    const consider = (q, how, label, d) => { if (d <= R && (!best || d < best.d)) best = { p: q, how, label, d }; };
    if (snapTo.mine) {
      const lo = m.unproject([pt.x - R, pt.y + R]), hi = m.unproject([pt.x + R, pt.y - R]);
      const near = f => { const b = bboxOf(f); return b.N >= lo.lat && b.s <= hi.lat && b.E >= lo.lng && b.w <= hi.lng; };
      const cands = [];
      for (const f of features) if (!f.hidden && near(f)) cands.push(f);
      for (const [id, s] of Object.entries(ctx.lib.shown)) if (id !== data.id) for (const f of ctx.cached(id)?.features || []) if (!f.hidden && near(f)) cands.push(f);
      if (drawing) cands.push({ points: drawing.points, kind: drawing.kind === "area" ? "area" : "line", title: "" });
      const proj = q => m.project([q[1], q[0]]);
      for (const f of cands) f.points.forEach((q, i) => { if (skip && skip.f === f && skip.i === i) return; const s = proj(q); consider(q, "vertex", f.title, Math.hypot(s.x - pt.x, s.y - pt.y) - 3); });
      if (!best) for (const f of cands) {
        if (f.kind === "point" || f.kind === "closed") continue;
        const pts = f.kind === "area" ? [...f.points, f.points[0]] : f.points;
        for (let i = 1; i < pts.length; i++) {
          if (skip && skip.f === f && (skip.i === i || skip.i === i - 1 || (f.kind === "area" && skip.i === 0 && i === pts.length - 1))) continue;
          const a = proj(pts[i - 1]), b = proj(pts[i]), t = along(a, b, pt), x = a.x + (b.x - a.x) * t, y = a.y + (b.y - a.y) * t;
          const d = Math.hypot(x - pt.x, y - pt.y);
          if (d <= R) { const ll = m.unproject([x, y]); consider([ll.lat, ll.lng], "edge", f.title, d); }
        }
      }
    }
    if (!best) {
      const layers = baseSnapLayers();
      const found = layers.length ? m.queryRenderedFeatures([[pt.x - R, pt.y - R], [pt.x + R, pt.y + R]], { layers }) : [];
      for (const f of found.slice(0, 60)) {
        const g = f.geometry, label = f.properties?.name || f.properties?.["name:en"] || "";
        const lines = g.type === "LineString" ? [g.coordinates] : g.type === "MultiLineString" || g.type === "Polygon" ? g.coordinates : g.type === "MultiPolygon" ? g.coordinates.flat() : [];
        for (const line of lines) for (let i = 1; i < line.length; i++) {
          const a = m.project(line[i - 1]), b = m.project(line[i]);
          const va = Math.hypot(a.x - pt.x, a.y - pt.y);
          if (va <= 6) { consider([line[i - 1][1], line[i - 1][0]], "map", label, va - 2); continue; }
          const t = along(a, b, pt), x = a.x + (b.x - a.x) * t, y = a.y + (b.y - a.y) * t, d = Math.hypot(x - pt.x, y - pt.y);
          if (d <= R) { const ll = m.unproject([x, y]); consider([ll.lat, ll.lng], "map", label, d); }
        }
      }
    }
    return best ? { p: [+best.p[0].toFixed(6), +best.p[1].toFixed(6)], how: best.how, label: best.label } : { p: raw };
  }

  // --- making things ---
  const near = (e, q, px = 9) => { const s = m.project([q[1], q[0]]); return Math.hypot(s.x - e.point.x, s.y - e.point.y) <= px; };
  function newFeature(kind, extra) {
    const f = { id: fid(), kind, title: "", color: last("color", MAP_COLORS[0]), points: [], at: new Date().toISOString(), ...extra };
    if (kind === "point") f.icon = last("icon", "pin");
    if (kind === "area") f.fill = 25;
    if (kind === "closed") delete f.color;
    return f;
  }
  function place(f, keep) {
    change(() => { features.push(f); sel = f.id; vtx = -1; });
    if (!keep) setTool("select");
    focusName();
  }
  const focusName = () => setTimeout(() => panel.querySelector("[data-p=title]")?.focus(), 0);
  async function finishDrawing(keep = false) {
    const d = drawing; if (!d) return;
    if (d.kind === "track") { await d.pending; if (drawing !== d) return; }
    const need = d.kind === "area" ? 3 : 2, n = (d.kind === "track" ? d.waypoints : d.points).length;
    drawing = null; cursor = null;
    if (n < need) { redraw(false); renderBar(); return; }
    const f = newFeature(d.kind, { points: d.points });
    if (d.kind !== "area") f.meters = Math.round(lengthM(d.points));
    if (d.kind === "track") Object.assign(f, { waypoints: d.waypoints, mode: d.mode });
    place(f, keep);
  }
  function cancelDrawing() { drawing = null; cursor = null; redraw(false); }
  function addTrackPoint(p) {
    const d = drawing;
    d.waypoints.push(p);
    if (d.waypoints.length === 1) { d.points = [p]; return; }
    const a = d.waypoints.at(-2), idx = d.waypoints.length - 2;
    d.busy++;
    d.pending = (d.pending || Promise.resolve()).then(async () => {
      const r = await ctx.leg(a, p, d.mode);
      d.busy--;
      if (d.waypoints[idx] !== a || d.waypoints[idx + 1] !== p) return; // removed meanwhile
      d.legs[idx] = r;
      d.points = joinLegs(d.legs.filter(Boolean).map(l => l.points));
      if (drawing === d) { drawHandles(); renderBar(); }
    });
  }
  async function mapClick(e) {
    if (closed) return false;
    const s = snapAt(e), p = s.p, keep = e.originalEvent?.shiftKey;
    if (tool === "point") { place(newFeature("point", { points: [p] }), keep); return true; }
    if (tool === "closed") {
      const meters = closedSize();
      let at = p;
      if (meters <= 40 && s.how !== "map") {
        const r = await fetch(`/api/map/snap?${new URLSearchParams({ book: ctx.book, mode: "drive", lat: p[0], lon: p[1] })}`).then(x => x.json()).catch(() => null);
        if (r?.found && r.meters < 100) at = [r.lat, r.lon];
      }
      place(newFeature("closed", { points: [at], meters, title: "" }), keep);
      return true;
    }
    if (tool === "line" || tool === "area" || tool === "track") {
      if (!drawing) {
        drawing = { kind: tool, points: [], waypoints: [], legs: [], busy: 0, mode: last("follow", profileLocal.getItem("ark.mapFollow") || "trail") };
        if (tool === "track") addTrackPoint(p); else drawing.points.push(p);
        redraw(false); return true;
      }
      const pts = drawing.kind === "track" ? drawing.waypoints : drawing.points;
      if (drawing.kind === "area" && pts.length >= 3 && near(e, pts[0])) { finishDrawing(keep); return true; }
      if (pts.length >= (drawing.kind === "area" ? 3 : 2) && near(e, pts.at(-1))) { finishDrawing(keep); return true; }
      if (drawing.kind === "track") addTrackPoint(p); else drawing.points.push(p);
      drawHandles(); renderBar(); return true;
    }
    // Selecting: a handle, something on this map, or something on another map.
    const hit = m.queryRenderedFeatures([[e.point.x - 5, e.point.y - 5], [e.point.x + 5, e.point.y + 5]], { layers: ["ark-edit-vtx"].filter(id => m.getLayer(id)) })[0];
    if (hit && hit.properties.h === "v") {
      if (e.originalEvent?.altKey) removeVertex(hit.properties.i); else { vtx = hit.properties.i; drawHandles(); renderBar(); }
      return true;
    }
    const f = ctx.featureAt(e.point);
    other = null;
    if (f && f.map === data.id) { sel = f.id; vtx = -1; redraw(); return true; }
    if (f) { other = f; sel = null; redraw(); return true; }
    if (sel) { sel = null; vtx = -1; redraw(); return true; }
    return false; // let the map show what is there
  }
  function removeVertex(i) {
    const f = selF(); if (!f) return;
    const pts = f.kind === "track" ? f.waypoints : f.points, need = { line: 2, area: 3, track: 2 }[f.kind];
    if (!need || pts.length <= need) { toast(`A ${f.kind} needs at least ${need || 1} points. Delete it instead.`); return; }
    if (f.kind === "track") {
      const legs = trackLegs(f) || [f.points], w = f.waypoints.slice(), end = i === w.length - 1;
      w.splice(i, 1);
      if (i === 0) legs.shift(); else if (end) legs.pop(); else legs.splice(i - 1, 2, [w[i - 1], w[i]]);
      change(() => { f.waypoints = w; f.points = joinLegs(legs); vtx = -1; });
      return routeLegs(f, legs, i === 0 || end ? [] : [i - 1]);
    }
    change(() => { f.points.splice(i, 1); f.meters = f.kind === "line" ? Math.round(lengthM(f.points)) : f.meters; vtx = -1; });
  }
  // Finds the way again for some legs of a track (by number), after its
  // waypoints changed. They are drawn straight meanwhile.
  async function routeLegs(f, legs, ks) {
    f.points = joinLegs(legs); f.meters = Math.round(lengthM(f.points));
    const mode = f.mode && f.mode !== "gps" ? f.mode : "straight", w = f.waypoints;
    if (mode === "straight" || !ks.length) return;
    setStatus("Finding the way…");
    const asked = ks.map(k => [w[k], w[k + 1]]);
    const res = await Promise.all(asked.map(([a, b]) => ctx.leg(a, b, mode)));
    if (closed || !features.includes(f) || f.mode !== mode) return;
    // Each leg whose ends haven't moved since takes its way, even if others did.
    const now = trackLegs(f) || [f.points];
    let any = false;
    asked.forEach(([a, b], j) => { const k = f.waypoints.indexOf(a); if (k >= 0 && f.waypoints[k + 1] === b) { now[k] = res[j].points; any = true; } });
    if (!any) return;
    f.points = joinLegs(now); f.meters = Math.round(lengthM(f.points));
    dirty = true; scheduleSave(); redraw();
  }
  async function reroute(f) {
    const w = f.waypoints || [], mode = f.mode;
    if (w.length < 2) return;
    setStatus("Finding the way…");
    const legs = [];
    for (let k = 1; k < w.length; k++) legs.push((await ctx.leg(w[k - 1], w[k], mode)).points);
    if (closed || !features.includes(f) || f.mode !== mode || f.waypoints !== w) return; // changed meanwhile
    change(() => { f.points = joinLegs(legs); f.meters = Math.round(lengthM(f.points)); }, "route");
  }

  // --- pointer: dragging handles, previewing what is drawn ---
  let moveFrame = 0, lastMove = null;
  function onMove(e) {
    lastMove = e;
    if (moveFrame) return;
    moveFrame = win.requestAnimationFrame(() => {
      moveFrame = 0;
      const ev = lastMove;
      if (drag) {
        const f = drag.f, s = snapAt(ev, { f, i: drag.i }), k = drag.i;
        cursor = s;
        if (f.kind === "track") {
          f.waypoints[k] = s.p;
          if (k > 0) drag.legs[k - 1] = [f.waypoints[k - 1], s.p];
          if (k < drag.legs.length) drag.legs[k] = [s.p, f.waypoints[k + 1]];
          f.points = joinLegs(drag.legs);
        } else f.points[k] = s.p;
        drag.moved = true;
        ctx.draw(); drawHandles(); renderBar();
        return;
      }
      if (tool !== "select") { cursor = snapAt(ev); drawHandles(); renderBar(); }
    });
  }
  function startDrag(e, i, inserted = false) {
    const f = selF(); if (!f || tool !== "select") return;
    e.preventDefault();
    const before = snapshot(), p = [+e.lngLat.lat.toFixed(6), +e.lngLat.lng.toFixed(6)];
    let legs = null;
    if (f.kind === "track") {
      legs = trackLegs(f) || [f.points];
      f.waypoints = f.waypoints.slice();
      if (inserted) { f.waypoints.splice(i, 0, p); legs.splice(i - 1, 1, [f.waypoints[i - 1], p], [p, f.waypoints[i + 1]]); }
    } else if (inserted) f.points.splice(i, 0, p);
    drag = { f, i, before, moved: inserted, legs };
    vtx = i;
    m.getCanvas().style.cursor = "grabbing";
  }
  const onVtxDown = e => { const h = e.features?.[0]?.properties; if (h?.h === "v" && !e.originalEvent?.altKey) startDrag(e, h.i); };
  const onMidDown = e => { const h = e.features?.[0]?.properties; if (h?.h === "m") startDrag(e, h.i + 1, true); };
  function onUp() {
    if (!drag) return;
    const d = drag; drag = null; cursor = null;
    m.getCanvas().style.cursor = toolCursor();
    if (!d.moved) { drawHandles(); return; }
    undoStack.push(d.before); redoStack.length = 0; lastKey = "";
    const f = d.f;
    if (f.kind === "track") routeLegs(f, d.legs, [d.i - 1, d.i].filter(k => k >= 0 && k < f.waypoints.length - 1));
    if (f.kind === "line") f.meters = Math.round(lengthM(f.points));
    dirty = true; scheduleSave(); redraw();
  }
  const toolCursor = () => tool === "select" ? "" : "crosshair";
  const onEnterHandle = () => { if (!drag) m.getCanvas().style.cursor = "move"; };
  const onLeaveHandle = () => { if (!drag) m.getCanvas().style.cursor = toolCursor(); };
  m.on("mousemove", onMove);
  m.on("mousedown", "ark-edit-vtx", onVtxDown);
  m.on("mousedown", "ark-edit-mid", onMidDown);
  m.on("mouseenter", "ark-edit-vtx", onEnterHandle); m.on("mouseleave", "ark-edit-vtx", onLeaveHandle);
  m.on("mouseenter", "ark-edit-mid", onEnterHandle); m.on("mouseleave", "ark-edit-mid", onLeaveHandle);
  // Everything this editor listens to stops when it closes; the panel and bar
  // are used again by the next editor.
  const stop = new AbortController(), own = { signal: stop.signal };
  win.addEventListener("mouseup", onUp, own);
  doc.addEventListener("keydown", onKeyInMap, own);
  m.doubleClickZoom?.disable();

  // --- tools and keys ---
  function setTool(t) {
    if (drawing && t !== tool) finishDrawing();
    tool = t; vtx = -1; cursor = null; other = null;
    if (t !== "select") sel = null;
    m.getCanvas().style.cursor = toolCursor();
    redraw();
  }
  const typing = el => /^(INPUT|TEXTAREA|SELECT)$/.test(el?.tagName || "") && !(el.type === "checkbox" || el.type === "range" || el.type === "radio");
  function key(e) {
    if (closed) return false;
    const mod = e.metaKey || e.ctrlKey;
    if (mod && e.key.toLowerCase() === "z") { e.preventDefault(); e.shiftKey ? redo() : undo(); return true; }
    if (mod && e.key.toLowerCase() === "y") { e.preventDefault(); redo(); return true; }
    if (mod && e.key.toLowerCase() === "s") { e.preventDefault(); save(); return true; }
    if (typing(e.target) || typing(document.activeElement)) { if (e.key === "Escape") { document.activeElement?.blur(); return true; } return false; }
    if (mod || e.altKey) return false;
    const t = EDIT_TOOLS.find(x => x[3] === e.key.toLowerCase());
    if (t) { setTool(t[0]); return true; }
    if (e.key === "Escape") {
      if (drawing) { finishDrawing(); return true; }
      if (tool !== "select") { setTool("select"); return true; }
      if (vtx >= 0) { vtx = -1; drawHandles(); renderBar(); return true; }
      if (sel || other) { sel = null; other = null; redraw(); return true; }
      return false;
    }
    if (e.key === "Enter" && drawing) { finishDrawing(e.shiftKey); return true; }
    if (e.key === "Backspace" || e.key === "Delete") {
      e.preventDefault();
      if (drawing) {
        if (drawing.kind === "track") { drawing.waypoints.pop(); drawing.legs.length = Math.max(0, drawing.waypoints.length - 1); drawing.points = drawing.waypoints.length > 1 ? joinLegs(drawing.legs.filter(Boolean).map(l => l.points)) : drawing.waypoints.slice(); }
        else drawing.points.pop();
        if (!(drawing.kind === "track" ? drawing.waypoints : drawing.points).length) drawing = null;
        drawHandles(); renderBar(); return true;
      }
      if (vtx >= 0) { removeVertex(vtx); return true; }
      if (sel) { removeSelected(); return true; }
    }
    return false;
  }
  function onKeyInMap(e) { if (key(e)) { e.preventDefault(); e.stopPropagation(); } }
  function removeSelected() {
    const f = selF(); if (!f) return;
    change(() => { features = features.filter(x => x !== f); sel = null; vtx = -1; });
    toast(`${KIND_TITLE[f.kind]} deleted. Press ${navigator.platform.startsWith("Mac") ? "⌘" : "Ctrl+"}Z to undo.`, 3500);
  }

  // --- the bar at the bottom: what to do next, and measurements ---
  function renderBar() {
    if (closed) return;
    const f = selF(), parts = [];
    let acts = "";
    if (drawing) {
      const pts = drawing.kind === "track" ? drawing.waypoints : drawing.points, n = pts.length, need = drawing.kind === "area" ? 3 : 2;
      const len = drawing.kind === "area" ? fmtArea(areaM2(cursor ? [...drawing.points, cursor.p] : drawing.points)) : fmtDistance(lengthM(cursor && drawing.kind !== "track" ? [...drawing.points, cursor.p] : drawing.points) / 1000);
      parts.push(n < need ? `<b>Click</b> to add ${n ? "the next point" : "the first point"}.` : `<b>${esc(len)}</b> · click the ${drawing.kind === "area" ? "first point to close it" : "last point"}, or press Return, to finish`);
      if (drawing.kind === "track") {
        acts += `<select data-b="mode" aria-label="How the track follows the map">${FOLLOW_MODES.map(([id, t]) => `<option value="${id}" ${id === drawing.mode ? "selected" : ""}>${esc(t)}</option>`).join("")}</select>`;
        if (drawing.busy) parts.push(`<span class="muted">Finding the way…</span>`);
      }
      acts += `<button class="btn small" data-b="back" ${n ? "" : "disabled"} title="Remove the last point (Delete)">${ic("undo", "sm")}</button><button class="btn small" data-b="cancel">Cancel</button><button class="btn small primary" data-b="finish" ${n >= need ? "" : "disabled"}>Finish</button>`;
    } else if (tool === "point") parts.push("<b>Click</b> to place a point. Hold Shift to place several.");
    else if (tool === "closed") { parts.push("<b>Click a road</b> to mark it closed, or the middle of an area. Routes go around it."); acts += `<select data-b="closed" aria-label="How much is closed">${closedSizes().map(([v, t]) => `<option value="${v}" ${v === closedSize() ? "selected" : ""}>${esc(t)}</option>`).join("")}</select>`; }
    else if (tool !== "select") parts.push(`<b>Click</b> to start ${tool === "area" ? "an area" : `a ${tool}`}.${tool === "track" ? " It follows trails or roads between the points you click." : ""}`);
    else if (drag) parts.push(`<b>${esc(featureMeta(drag.f))}</b>`);
    else if (f && vtx >= 0) parts.push(`Point ${vtx + 1} selected. <b>Delete</b> removes it; drag to move it.`);
    else if (f) parts.push(`${f.kind === "point" || f.kind === "closed" ? "Drag it to move it." : f.kind === "track" && !(f.waypoints?.length > 1) ? "This track has no points to drag. Make it a line to reshape it." : "Drag a point to move it, or a small point between two to add one. Option-click removes a point."}`);
    else if (other) {
      const name = ctx.lib.maps.find(x => x.id === other.map)?.name || "another map";
      parts.push(`<b>${esc(other.title || KIND_TITLE[other.kind])}</b> is on <b>${esc(name)}</b>.`);
      acts += `<button class="btn small" data-b="take">${ic("copy", "sm")}Copy into this map</button>`;
    } else parts.push(`Choose a tool, or click something on this map to change it.${features.length ? "" : " Snapping lines things up with roads, trails and what you've drawn; hold Option to place freely."}`);
    if (cursor?.how && (drawing || drag || tool === "point" || tool === "closed")) parts.push(`<span class="muted">${ic("magnet", "xs")}${esc(cursor.how === "vertex" ? `on a point${cursor.label ? ` of ${cursor.label}` : ""}` : cursor.how === "edge" ? `on ${cursor.label || "a line you drew"}` : `on ${cursor.label || "the map"}`)}</span>`);
    bar.hidden = false;
    bar.innerHTML = `<span class="small grow">${parts.join(" · ")}</span>${acts}`;
  }
  bar.addEventListener("click", e => {
    const b = e.target.closest("[data-b]")?.dataset.b; if (!b) return;
    if (b === "finish") finishDrawing();
    if (b === "cancel") cancelDrawing();
    if (b === "back") key({ key: "Backspace", preventDefault() {}, target: bar });
    if (b === "take" && other) {
      const src = ctx.cached(other.map)?.features.find(x => x.id === other.id);
      if (src) { const copy = { ...JSON.parse(JSON.stringify(src)), id: fid() }; change(() => { features.push(copy); sel = copy.id; other = null; }); toast("Copied into this map"); }
    }
  }, own);
  bar.addEventListener("change", e => {
    if (e.target.dataset.b === "mode" && drawing) { drawing.mode = e.target.value; remember("follow", e.target.value); }
    if (e.target.dataset.b === "closed") { profileLocal.setItem("ark.mapClosedSize", e.target.value); drawHandles(); }
  }, own);

  // --- the panel ---
  function propsHTML(f) {
    const color = f.color || MAP_COLORS[0];
    const swatches = f.kind === "closed" ? "" : `<div class="me-colors">${MAP_COLORS.map(c => `<label title="${c}"><input type="radio" name="me-c" data-p="color" value="${c}" ${c === color ? "checked" : ""}><span style="background:${c}"></span></label>`).join("")}
      <input type="color" class="mm-sw ml-color" data-p="color" value="${esc(color)}" title="Another color" aria-label="Another color"></div>`;
    const width = f.width || DEFAULT_WIDTH[f.kind];
    const lineStyle = DEFAULT_WIDTH[f.kind] ? `<label class="ml-range"><span class="small">Width</span><input type="range" min="1" max="12" step="0.5" value="${width}" data-p="width" aria-label="Line width"><span class="muted small">${width}</span></label>
      <div class="ml-seg me-dash" role="group" aria-label="Line style">${[["", "Solid"], ["dash", "Dashed"], ["dot", "Dotted"]].map(([v, t]) => `<button type="button" data-dash="${v}" class="${(f.dash || "") === v ? "on" : ""}">${t}</button>`).join("")}</div>` : "";
    const fill = f.kind === "area" ? `<label class="ml-range"><span class="small">Fill</span><input type="range" min="0" max="100" step="5" value="${f.fill ?? 25}" data-p="fill" aria-label="How strongly the area is filled"><span class="muted small">${f.fill ?? 25}%</span></label>` : "";
    const icons = f.kind === "point" ? `<div class="me-icons" role="group" aria-label="Icon">${(ctx.lib.icons || ["pin"]).map(i => `<button type="button" data-icon="${esc(i)}" class="${(f.icon || "pin") === i ? "on" : ""}" title="${esc(i)}" aria-label="${esc(i)}">${ic(i, "sm")}</button>`).join("")}</div>` : "";
    const follow = f.kind === "track" && f.mode !== "gps" && (f.waypoints || []).length > 1 ? `<label class="fld">Follows<select data-p="mode">${FOLLOW_MODES.map(([id, t]) => `<option value="${id}" ${id === f.mode ? "selected" : ""}>${esc(t)}</option>`).join("")}</select></label>` : "";
    const sizes = f.kind === "closed" ? (closedSizes().some(x => x[0] === f.meters) ? closedSizes() : [[f.meters, `${fmtDistance(f.meters / 1000)} around`], ...closedSizes()]) : [];
    const size = f.kind === "closed" ? `<label class="fld">Closed<select data-p="meters">${sizes.map(([v, t]) => `<option value="${v}" ${v === f.meters ? "selected" : ""}>${esc(t)}</option>`).join("")}</select></label>` : "";
    const acts = [["zoom", "search", "Zoom to"], ...(f.kind === "line" || f.kind === "track" ? [["profile", "mountain", "Elevation"], ["reverse", "refresh", "Reverse"]] : []), ...(f.kind === "line" && f.points.length >= 3 ? [["toarea", "polygon", "Make an area"]] : []),
      ...(f.kind === "area" || f.kind === "track" ? [["toline", "polyline", "Make a line"]] : []), ["dup", "copy", "Duplicate"], ["move", "folder", "Move to map"]];
    return `<div class="me-props"><div class="me-ph"><b>${esc(KIND_TITLE[f.kind])}</b><span class="muted small grow">${esc(featureMeta(f))}</span><button class="map-x" data-e="deselect" title="Done with this (Escape)" aria-label="Deselect">${ic("x", "sm")}</button></div>
      <label class="fld">Name<input data-p="title" value="${esc(f.title || "")}" maxlength="200" placeholder="${esc(f.kind === "closed" ? "Bridge out, fire…" : `Name this ${f.kind}`)}"></label>
      ${icons}${swatches}${lineStyle}${fill}${follow}${size}
      <label class="fld">Note<textarea data-p="note" rows="2" maxlength="4000">${esc(f.note || "")}</textarea></label>
      <div class="me-acts">${acts.map(([a, i, t]) => `<button class="btn small" data-e="${a}">${ic(i, "sm")}${t}</button>`).join("")}<button class="btn small danger" data-e="delete" title="Delete (Delete key)">${ic("trash", "sm")}Delete</button></div></div>`;
  }
  function listHTML() {
    const shown = features.filter(f => !filter || (f.title || "").toLowerCase().includes(filter) || f.kind.includes(filter));
    const groups = Object.keys(KIND_TITLE).map(k => [k, shown.filter(f => f.kind === k)]).filter(([, l]) => l.length);
    const icon = f => f.kind === "point" ? `<span class="me-dot" style="background:${esc(f.color || MAP_COLORS[0])}">${ic(f.icon || "pin", "xs")}</span>` : `<span class="mm-sw ${f.kind === "area" ? "sq" : ""}" style="background:${esc(f.kind === "closed" ? CLOSED_COLOR : f.color || MAP_COLORS[0])}"></span>`;
    return `<div class="me-sec"><span>On this map</span><span class="muted small">${features.length}</span></div>
      ${features.length > 8 || filter ? `<input type="search" class="mm-filter" data-e="filter" placeholder="Find…" value="${esc(filter)}" aria-label="Find on this map">` : ""}
      ${groups.map(([k, list]) => `<div class="me-kind">${esc(MAP_KIND_NAMES[k][1].replace(/^./, c => c.toUpperCase()))} <span class="muted">${list.length}</span></div>${list.map(f => `<div class="mm-item me-row ${f.id === sel ? "on" : ""}" data-f="${esc(f.id)}">
        <input type="checkbox" data-e="vis" ${f.hidden ? "" : "checked"} aria-label="Show on the map">${icon(f)}
        <button class="linkish grow" data-e="pick"><span>${esc(f.title || `Untitled ${f.kind === "closed" ? "closure" : f.kind}`)}</span><small class="muted">${esc(featureMeta(f))}</small></button></div>`).join("")}`).join("")
      || `<p class="muted small">${filter ? "Nothing matches." : "Nothing here yet. Choose a tool above and click the map."}</p>`}`;
  }
  function renderPanel() {
    if (closed) return;
    const f = selF(), keep = panel.querySelector(".me-body")?.scrollTop || 0;
    panel.hidden = false;
    panel.innerHTML = `<div class="map-head me-head"><button class="btn small" data-e="done" title="Stop editing">${ic("check", "sm")}Done</button><input class="me-name grow" data-e="name" value="${esc(name)}" maxlength="200" aria-label="Map name"><span class="muted small me-status">${esc(status)}</span></div>
      <div class="me-tools" role="toolbar" aria-label="Drawing tools">${EDIT_TOOLS.map(([t, i, title, k]) => `<button data-tool="${t}" class="${t === tool ? "on" : ""}" title="${esc(title)} (${k.toUpperCase()})" aria-label="${esc(title)}" aria-pressed="${t === tool}">${ic(i)}</button>`).join("")}
        <span class="me-sep"></span><button data-e="undo" title="Undo (⌘Z)" aria-label="Undo" ${undoStack.length ? "" : "disabled"}>${ic("undo")}</button><button data-e="redo" title="Redo (⇧⌘Z)" aria-label="Redo" ${redoStack.length ? "" : "disabled"}>${ic("redo")}</button></div>
      <div class="me-snap" title="Hold Option while clicking to place freely">${ic("magnet", "sm")}<span class="small muted">Snap to</span>${SNAP_KINDS.map(([k, t]) => `<button type="button" class="chip small ${snapTo[k] ? "active" : ""}" data-snap="${k}" aria-pressed="${!!snapTo[k]}">${esc(t)}</button>`).join("")}</div>
      <div class="map-body me-body">${f ? propsHTML(f) : ""}${listHTML()}</div>`;
    panel.querySelector(".me-body").scrollTop = keep;
    if (filter) { const i = panel.querySelector("[data-e=filter]"); i?.focus(); i?.setSelectionRange(filter.length, filter.length); }
  }
  // A change typed or dragged in the panel applies to the map at once; the
  // panel isn't redrawn under the pointer.
  function setProp(f, p, v, key) {
    change(() => {
      if (p === "title" || p === "note") f[p] = v;
      if (p === "color") { f.color = v; remember("color", v); }
      if (p === "width") f.width = +v === DEFAULT_WIDTH[f.kind] ? 0 : +v;
      if (p === "fill") f.fill = +v;
      if (p === "meters") f.meters = +v;
      if (p === "mode") f.mode = v;
    }, key, { panelToo: false });
    if (p === "title") { const row = panel.querySelector(`[data-f="${CSS.escape(f.id)}"] [data-e=pick] span`); if (row) row.textContent = v || `Untitled ${f.kind}`; }
  }
  panel.addEventListener("input", e => {
    const t = e.target, f = selF();
    if (t.dataset.e === "name") { change(() => { name = t.value; }, "name", { panelToo: false }); return; }
    if (t.dataset.e === "filter") { filter = t.value.trim().toLowerCase(); renderPanel(); return; }
    if (!f || !t.dataset.p) return;
    if (t.type === "radio") return;
    setProp(f, t.dataset.p, t.value, `${f.id}.${t.dataset.p}`);
    if (t.type === "range") t.nextElementSibling.textContent = t.dataset.p === "fill" ? `${t.value}%` : t.value;
  }, own);
  panel.addEventListener("change", async e => {
    const t = e.target, f = selF();
    if (t.dataset.e === "vis") { const x = features.find(y => y.id === t.closest("[data-f]").dataset.f); if (x) change(() => { x.hidden = !t.checked; }); return; }
    if (!f || !t.dataset.p) return;
    if (t.type === "radio") { setProp(f, "color", t.value); renderPanel(); return; }
    if (t.dataset.p === "mode") { setProp(f, "mode", t.value); remember("follow", t.value); reroute(f); }
    if (t.dataset.p === "meters" || t.type === "color") renderPanel();
  }, own);
  panel.addEventListener("click", async e => {
    const t = e.target.closest("[data-tool], [data-e], [data-snap], [data-icon], [data-dash]"); if (!t) return;
    const f = selF();
    if (t.dataset.tool) return setTool(t.dataset.tool);
    if (t.dataset.snap) { snapTo[t.dataset.snap] = !snapTo[t.dataset.snap]; profileLocal.setItem("ark.mapSnapTo", JSON.stringify(snapTo)); return renderPanel(); }
    if (t.dataset.icon && f) { change(() => { f.icon = t.dataset.icon; remember("icon", f.icon); }); return; }
    if (t.dataset.dash !== undefined && f) { change(() => { f.dash = t.dataset.dash; }); return; }
    const a = t.dataset.e;
    if (a === "done") return close();
    if (a === "undo") return undo();
    if (a === "redo") return redo();
    if (a === "pick") { const id = t.closest("[data-f]").dataset.f; sel = id; vtx = -1; setTool("select"); const x = selF(); if (x) ctx.fit(x.points); return; }
    if (a === "deselect") { sel = null; return redraw(); }
    if (!f) return;
    if (a === "zoom") ctx.fit(f.points);
    if (a === "profile") { ctx.fit(f.points); ctx.showProfile(f.points, f.title || KIND_TITLE[f.kind]); }
    if (a === "reverse") change(() => { f.points.reverse(); f.waypoints?.reverse(); });
    if (a === "toarea") change(() => { Object.assign(f, { kind: "area", fill: 25, waypoints: undefined, mode: undefined, meters: 0, dash: f.dash }); });
    if (a === "toline") change(() => { Object.assign(f, { kind: "line", points: f.kind === "area" ? [...f.points, f.points[0]] : f.points, waypoints: undefined, mode: undefined, fill: 0 }); f.meters = Math.round(lengthM(f.points)); });
    if (a === "dup") { const c = { ...JSON.parse(JSON.stringify(f)), id: fid(), title: f.title ? `${f.title} copy` : "" }; change(() => { features.push(c); sel = c.id; }); }
    if (a === "delete") removeSelected();
    if (a === "move") moveToMap(f);
  }, own);
  async function moveToMap(f) {
    const others = ctx.lib.maps.filter(x => x.id !== data.id);
    let to = null, copy = false;
    const ok = await modal({ title: `Move “${f.title || KIND_TITLE[f.kind]}” to another map`, ok: "Move",
      body: `<label class="fld">Map<select id="me-to">${others.map(x => `<option value="${esc(x.id)}">${esc(x.name)}</option>`).join("")}<option value="+">New map…</option></select></label>
        <label class="check small"><input type="checkbox" id="me-copy"><span>Keep it on this map too</span></label>`,
      onOk: r => { to = $("#me-to", r).value; copy = $("#me-copy", r).checked; } });
    if (ok !== true || !to) return;
    let target;
    if (to === "+") { const n = await askName("New map", ""); if (!n) return; target = { name: n, folder: data.folder || "", features: [] }; }
    else target = await ctx.fetchMap(to);
    if (!target) return;
    const moved = { ...JSON.parse(JSON.stringify(f)), id: fid() };
    const saved = await api("/api/maps/map", { ...target, features: [...(target.features || []), moved] }).catch(err => (toast(err.message, 5000), null));
    if (!saved) return;
    ctx.cache(saved);
    if (!copy) change(() => { features = features.filter(x => x !== f); sel = null; });
    toast(`${copy ? "Copied" : "Moved"} to “${saved.name}”`);
    ctx.load();
  }

  // --- closing ---
  async function close(saveFirst = true) {
    if (closed) return;
    if (drawing) await finishDrawing();
    if (saveFirst && !(await save()) && await modal({ title: "This map couldn't be saved", body: esc(status), ok: "Keep editing", cancel: "Leave without saving" }) === true) return;
    closed = true;
    clearTimeout(saveTimer);
    m.off("mousemove", onMove);
    m.off("mousedown", "ark-edit-vtx", onVtxDown); m.off("mousedown", "ark-edit-mid", onMidDown);
    m.off("mouseenter", "ark-edit-vtx", onEnterHandle); m.off("mouseleave", "ark-edit-vtx", onLeaveHandle);
    m.off("mouseenter", "ark-edit-mid", onEnterHandle); m.off("mouseleave", "ark-edit-mid", onLeaveHandle);
    stop.abort();
    m.doubleClickZoom?.enable();
    m.getCanvas().style.cursor = "";
    ctx.setData("ark-edit", []);
    panel.hidden = true; panel.innerHTML = "";
    bar.hidden = true; bar.innerHTML = "";
    ctx.editorClosed(data.id);
  }

  redraw();
  if (sel) { const f = selF(); if (f) ctx.fit(f.points); }
  return {
    id: data.id,
    features: () => features,
    selected: () => sel,
    click: mapClick, key, close, save,
    flush: save,
    // Changes made to this map from elsewhere while it is open.
    setInfo(info) { data = { ...data, ...info }; if (info.name !== undefined) { name = info.name; const n = panel.querySelector(".me-name"); if (n) n.value = name; } dirty = true; scheduleSave(); },
    addFeature(f) { const c = { ...JSON.parse(JSON.stringify(f)), id: fid() }; change(() => { features.push(c); }); },
  };
}
