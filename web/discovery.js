// The path tool and the standalone atlas share the same continuous query.
"use strict";
const networkNames = { "": "Best available", roads: "OSM road pack", rd5: "BRouter", zim: "Drawing tiles" };
// Use the same signs in category shortcuts, destination suggestions and on the map.
function mapCategoryIcon(kind) {
  switch (kind) {
    case "Gas": case "Gas station": return "fuel";
    case "Coffee": return "coffee";
    case "Groceries": case "Grocery": case "Convenience store": return "cart";
    case "Water": case "Drinking water": return "droplet";
    case "Pharmacy": case "Hospital": case "Clinic": return "medical";
    case "Restroom": case "Toilet": return "restroom";
    case "Restaurant": case "Fast food": return "dining";
    case "Library": return "book";
    case "Trailhead": return "hike";
    default: return "pin";
  }
}
function tripOptions(book, mode) {
  let provider = profileLocal.getItem("ark.network") || "";
  const avoid = profileLocal.getItem("ark.avoid") || "";
  if (mode && ((provider === "rd5" && mode === "drive") || (provider === "zim" && (!book || mode === "bike" || avoid)))) provider = "";
  return { priority: profileLocal.getItem("ark.tripPriority") || "", provider, avoid };
}
async function planTrip(book, mode, stops, extra = {}, signal) {
  if (mode === "straight")
    return {
      segments: stops
        .slice(1)
        .map((p, i) => ({ points: [stops[i], p], meters: haversineKm(stops[i], p) * 1000, guidance: "none" })),
    };
  const params = new URLSearchParams({ book, mode, points: stops.join(";"), alternatives: 1, ...tripOptions(book, mode), ...extra });
  return requestJSON("/api/map/route?" + params, undefined, signal);
}
function tripSegments(r) {
  return (r.segments || [r]).map((s, i) => ({
    ...s,
    snapStart: r.snapMeters?.[i], snapEnd: r.snapMeters?.[i + 1],
    gap: !!s.gaps?.length,
    blocked: !!s.blocked?.length,
    guidance: s.guidance || (s.gaps?.length ? "none" : "shape"),
  }));
}
function tripTitle(r) { return [fmtMinutes(r.minutes), fmtDistance(r.meters / 1000)].filter(Boolean).join(" · "); }
function routeSummary(r) {
  return [fmtDistance(r.meters / 1000), fmtMinutes(r.minutes), routeDetails(r)].filter(Boolean).join(" · ");
}
function routeDetails(r) {
  return [
    r.provider === "rd5" && fmtMeters(r.climb) + " up",
    r.provider !== "zim" && (r.rough ? fmtDistance(r.rough / 1000) + " rough" : "No known rough sections"),
    networkNames[r.provider],
    r.version,
  ]
    .filter(Boolean)
    .join(" · ");
}
// Keep the preview request small even on a long trip. Include both endpoints.
function previewPath(points) {
  if (points.length < 2) return points;
  const count = Math.min(200, points.length);
  return Array.from({ length: count }, (_, i) =>
    points[Math.round(i * (points.length - 1) / (count - 1))].map(n => +n.toFixed(5))
  );
}
// The main named roads of a path, longest first: "via I 15, Las Vegas Freeway".
function tripVia(segs) {
  const by = new Map();
  let total = 0;
  for (const s of segs) for (const p of s.parts || []) { total += p.meters; if (p.name) by.set(p.name, (by.get(p.name) || 0) + p.meters); }
  return [...by].filter(([, m]) => m > total * 0.12).sort((a, b) => b[1] - a[1]).slice(0, 3).map(([n]) => n).join(", ");
}
// Keep the server's route indices intact. The along-route request uses the
// original index to search the same alternative the person is looking at.
function tripOrder(d, priority) {
  const score = r => priority === "fast" ? r.minutes || Infinity : priority === "short" ? r.meters : 0;
  return (d.routes || []).map((r, index) => ({
    r, index, problem: navProblem(tripSegments(r), d.waypoints),
  })).sort((a, b) => Number(!!a.problem) - Number(!!b.problem) || score(a.r) - score(b.r));
}
function selectTrip(d, index) {
  d.choice = index;
  d.segs = tripSegments(d.routes[index]);
}

// Only confirmed locations go to the router. A destination can be picked
// before a start, and an empty intermediate field never erases the trip.
function tripStops(d) {
  const stops = d.waypoints.map((point, i) => ({ point, name: d.names?.[i] || "" }));
  if (d.endOnly && stops.length === 1) stops.unshift(null);
  while (stops.length < 2) stops.push(null);
  return stops;
}
function setTripStops(d, stops) {
  d.bend = null;
  const chosen = stops.filter(Boolean);
  d.waypoints = chosen.map(s => s.point);
  d.names = chosen.map(s => s.name);
  d.endOnly = !stops[0] && chosen.length === 1;
  d.destination = stops.at(-1)?.name || "";
}
function tripLabel(stop) {
  return stop?.name || (stop ? fmtCoords({ lat: stop.point[0], lon: stop.point[1] }) : "");
}
function tripAddress(book, d) {
  const params = new URLSearchParams({ ...(book ? { book } : {}), mode: d.mode,
    stops: JSON.stringify(d.waypoints.map(([lat, lon], i) => [lat, lon, d.names?.[i] || ""])) });
  return arkAddress.format({ route: "maps", params });
}
function linkedTrip(params) {
  if (!params.has("stops")) return;
  try {
    const stops = JSON.parse(params.get("stops")), mode = params.get("mode");
    if (FOLLOW_MODES.some(([id]) => id === mode) && Array.isArray(stops) && stops.length >= 2 && stops.length <= 100 &&
        stops.every(s => Array.isArray(s) && Number.isFinite(s[0]) && Math.abs(s[0]) <= 85 &&
          Number.isFinite(s[1]) && Math.abs(s[1]) <= 180 && typeof s[2] === "string")) {
      const d = { mode, segs: [] };
      setTripStops(d, stops.map(([lat, lon, name]) => ({ point: [lat, lon], name })));
      return d;
    }
  } catch {}
  toast("This trip link has invalid stops or travel mode.");
}

// Pick the actual leg, even where a curved route doubles back past other pins.
// Project once on pointer down. Only the temporary handle moves during a drag.
function tripLegAt(d, map, x, y) {
  const project = ([lat, lon]) => map.project([lon, lat]);
  for (const pin of d.waypoints) {
    const p = project(pin);
    if (Math.hypot(x - p.x, y - p.y) <= 13) return -1;
  }
  let best = 8, leg = -1;
  d.segs.forEach(({ points }, i) => {
    let a = project(points[0]);
    for (let j = 1; j < points.length; j++) {
      const b = project(points[j]), dx = b.x - a.x, dy = b.y - a.y;
      const t = Math.max(0, Math.min(1, ((x - a.x) * dx + (y - a.y) * dy) / (dx * dx + dy * dy || 1)));
      const distance = Math.hypot(x - a.x - dx * t, y - a.y - dy * t);
      if (distance < best) { best = distance; leg = i; }
      a = b;
    }
  });
  return leg;
}

function bendTrip(d, leg, point) {
  const stops = tripStops(d);
  if (!stops[leg] || !stops[leg + 1] || [leg, leg + 1].some(i => navMeters(point, stops[i].point) < 2)) return false;
  stops.splice(leg + 1, 0, { point, name: "" });
  setTripStops(d, stops);
  d.bend = leg + 1;
  return true;
}

function undoTripBend(d) {
  if (!d.bend) return false;
  const stops = tripStops(d);
  stops.splice(d.bend, 1);
  setTripStops(d, stops);
  return true;
}

function routeDragging(host, canvas, map, current, changed) {
  let drag, suppressClick = false;
  const doc = canvas.ownerDocument;
  function cancel() {
    if (!drag) return;
    drag.overlay?.remove();
    canvas.style.cursor = drag.cursor;
    drag = null;
    doc.removeEventListener("keydown", escape, true);
  }
  function escape(e) {
    if (e.key === "Escape") { e.preventDefault(); e.stopImmediatePropagation(); cancel(); }
  }
  canvas.addEventListener("pointerdown", e => {
    suppressClick = false;
    if (e.button || !e.isPrimary || e.ctrlKey || e.shiftKey || host.classList.contains("covering")) return;
    const d = current();
    if (!d?.segs.length || d.busy) return;
    if (d.waypoints.length >= 100) return;
    const x = e.offsetX, y = e.offsetY;
    // Avoid projecting a long street route on ordinary map pans.
    if (map.queryRenderedFeatures && (!map.getLayer("ark-draft-line") ||
        !map.queryRenderedFeatures([[x-8,y-8],[x+8,y+8]], { layers: ["ark-draft-line"] }).length)) return;
    const leg = tripLegAt(d, map, x, y);
    if (leg < 0) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    map.stop?.();
    canvas.setPointerCapture(e.pointerId);
    drag = { x, y, leg, segs: d.segs, id: e.pointerId, cursor: canvas.style.cursor };
    canvas.style.cursor = "grabbing";
    doc.addEventListener("keydown", escape, true);
  }, true);
  // Keep the map's pan gesture and synthetic click out of a route edit.
  for (const event of ["mousedown", "touchstart", "click"]) canvas.addEventListener(event, e => {
    if (drag || (event === "click" && suppressClick)) e.stopImmediatePropagation();
  }, true);
  canvas.addEventListener("pointermove", e => {
    if (drag?.id !== e.pointerId) return;
    e.stopImmediatePropagation();
    const x = e.offsetX, y = e.offsetY;
    if (!drag.overlay) {
      if (Math.hypot(x - drag.x, y - drag.y) < 4) return;
      suppressClick = true;
      const overlay = drag.overlay = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
      overlay.style.cssText = "position:absolute;inset:0;width:100%;height:100%;pointer-events:none;z-index:2";
      const css = getComputedStyle(host);
      overlay.setAttribute("stroke", css.getPropertyValue("--accent").trim());
      overlay.setAttribute("fill", css.getPropertyValue("--panel").trim());
      overlay.innerHTML = '<line stroke-width="3" stroke-dasharray="5 4"/><circle r="7" stroke-width="3"/>';
      overlay.firstChild.setAttribute("x1", drag.x);
      overlay.firstChild.setAttribute("y1", drag.y);
      canvas.after(overlay);
    }
    const svg = drag.overlay;
    svg.firstChild.setAttribute("x2", x);
    svg.firstChild.setAttribute("y2", y);
    svg.lastChild.setAttribute("cx", x);
    svg.lastChild.setAttribute("cy", y);
  }, true);
  canvas.addEventListener("pointerup", e => {
    if (drag?.id !== e.pointerId) return;
    const { segs, leg, overlay } = drag;
    cancel();
    const d = current(), x = e.offsetX, y = e.offsetY;
    if (!overlay || d?.segs !== segs || x < 0 || y < 0 || x > canvas.clientWidth || y > canvas.clientHeight) return;
    const p = map.unproject([x, y]);
    const point = [+p.lat.toFixed(6), +(p.wrap?.() || p).lng.toFixed(6)];
    if (Math.abs(point[0]) <= 85 && bendTrip(d, leg, point)) changed(true);
  });
  for (const event of ["pointercancel", "lostpointercapture"]) canvas.addEventListener(event, cancel);
}

function tripPanel(host, book, current, changed, draw, coverage, ui) {
  const panel = document.createElement("section");
  panel.className = "map-mine trip-panel small";
  panel.setAttribute("aria-label", "Directions");
  panel.hidden = true;
  host.append(panel);
  const get = s => panel.querySelector(s);
  let active = -1, inserting = false, folded = false, settings = false, examples;
  let cleanup = () => {};
  const modes = [["drive", "Drive", "car"], ["walk", "Walk", "walk"], ["bike", "Bike", "bike"], ["trail", "Trail", "hike"], ["straight", "Line", "straight"]];
  const priorities = [["suggested", "Suggested"], ["fast", "Fastest"], ["short", "Shortest"]];
  const icon = (action, image, label) => `<button type="button" class="map-x" data-act="${esc(action)}" title="${esc(label)}" aria-label="${esc(label)}">${ic(image, "sm")}</button>`;
  function edit(stops) {
    const d = current();
    setTripStops(d, stops);
    inserting = false;
    active = tripStops(d).indexOf(null);
    changed();
    if (active >= 0) focusSlot();
    else panel.scrollTop = 0;
  }
  function slots() {
    const list = tripStops(current());
    if (inserting) list.splice(list.length - 1, 0, null);
    return list;
  }
  function pick(point, name = "") {
    if (panel.hidden || active < 0) return false;
    const list = slots();
    list[active] = { point, name };
    edit(list);
    return true;
  }
  function focusSlot() {
    const input = get(`[data-slot="${active}"]`);
    input?.focus();
    input?.select();
  }
  function choose(index) {
    const d = current();
    if (panel.hidden || !d.routes?.[index]) return;
    selectTrip(d, index);
    draw();
    render();
    ui.fit();
  }
  function render() {
    cleanup();
    cleanup = () => {};
    const d = current();
    if (!d || panel.hidden) return;
    const { provider, avoid, priority: preference } = tripOptions(book, d.mode), list = slots(), trip = d.routes?.[d.choice];
    const focused = panel.contains(document.activeElement) && document.activeElement.dataset.slot === String(active) ? document.activeElement : null;
    const typed = focused?.value;
    const priority = preference || "suggested";
    const order = tripOrder(d, priority);
    const problem = order.find(o => o.index === d.choice)?.problem;
    const status = d.busy ? "Finding the way…" : d.error ? d.error + ". Dashed lines show gaps." : problem;
    const canGuide = trip && !problem && active < 0;
    const along = canGuide && list.length < 100;
    const title = trip ? tripTitle(trip) : "Directions";
    panel.classList.toggle("folded", folded);
    panel.innerHTML = `<div class="row trip-head">${ic("directions")}<h3>${esc(folded ? title : "Directions")}</h3><span class="spacer"></span>
      ${along ? icon("along", "search", "Search along route") : ""}
      ${d.waypoints.length ? icon("fit", "fit", "Fit trip") : ""}
      ${icon("fold", folded ? "expand" : "collapse", folded ? "Show directions" : "Minimize directions")}
      ${icon("close", "x", "Close directions")}</div>
      <div class="trip-modes" role="group" aria-label="Travel mode">${modes.map(([key, label, glyph]) =>
        `<button data-mode="${key}" aria-pressed="${d.mode === key}" title="${esc(FOLLOW_MODES.find(([id]) => id === key)[1])}">${ic(glyph)}${esc(label)}</button>`).join("")}</div>
      <div class="trip-fields">${list.map((stop, i) => {
        const label = !i ? "Starting point" : i === list.length - 1 ? "Destination" : "Stop " + i;
        return `<div class="trip-field"><form class="row"><span class="trip-letter">${i + 1}</span>
          <input type="search" data-slot="${i}" aria-label="${label}" placeholder="${label}" value="${esc(tripLabel(stop))}" autocomplete="off" spellcheck="false">
          ${list.length > 2 && i && !inserting ? icon("up", "arrow-left", "Move " + label.toLowerCase() + " up") : ""}
          ${list.length > 2 ? icon("remove", "x", "Remove " + label.toLowerCase()) : !i ? icon("swap", "swap", "Reverse trip") : ""}
          </form><div class="trip-suggest" aria-live="polite"></div></div>`;
      }).join("")}</div>
      <div class="row wrap trip-edit">
        ${active >= 0 ? `<span class="muted">Search or click the map</span><button class="linkish" data-act="gps">${ic("locate","sm")} My location</button>
          ${profileLocal.getItem("ark.coverage.home") ? '<button class="linkish" data-act="home">Home</button>' : ""}
          ${list[active] || inserting ? '<button class="linkish" data-act="cancel">Cancel</button>' : ""}` :
          `${list.length < 100 ? `<button class="linkish" data-act="add">${ic("plus","sm")} Add stop</button>` : ""}
           ${list.length > 2 ? '<button class="linkish" data-act="swap">Reverse trip</button>' : ""}
           <button class="linkish" data-act="link">${ic("link","sm")} Copy trip link</button>`}
      </div>
      ${active < 0 && list.length < 100 ? '<div class="muted">Drag the route to add a stop.</div>' : ""}
      ${d.bend && active < 0 ? `<button class="linkish" data-act="unbend">${ic("undo","sm")} Undo route drag</button>` : ""}
      ${d.mode === "straight" ? "" : `<details class="trip-options" ${settings ? "open" : ""}>
        <summary>Trip options${avoid ? " · Avoid " + esc(avoid.replaceAll(",", ", ")) : ""}</summary>
        <label class="row">Network <select aria-label="Route provider" id="network">${Object.entries(networkNames).map(([id, name]) =>
          `<option value="${id}" ${provider === id ? "selected" : ""} ${(id === "rd5" && d.mode === "drive") || (id === "zim" && (!book || d.mode === "bike" || avoid)) ? "disabled" : ""}>${esc(name)}</option>`).join("")}</select></label>
        <div class="row wrap">Avoid ${[["rough", "Rough roads"], ["motorways", "Motorways"], ["tolls", "Tolls"]].map(([id, name]) =>
          `<label><input type="checkbox" value="${id}" ${avoid.split(",").includes(id) ? "checked" : ""}>${name}</label>`).join("")}</div>
        <div class="muted">Avoidances require a compatible routing pack.</div></details>`}
      <div role="status" class="trip-status">${esc(status || tripOffsetNote(d.segs, d.waypoints))}</div>
      ${(d.error || problem) && (provider || avoid) ? `<div class="row wrap">
        ${provider ? '<button class="linkish" data-act="auto">Try best available network</button>' : ""}
        ${avoid ? '<button class="linkish" data-act="allow">Clear avoidances and retry</button>' : ""}</div>` : ""}
      ${d.mode !== "straight" ? `<div class="row trip-priority"><b>${trip ? order.length === 1 ? "1 route" : "Routes" : "Routing"}</b><span class="spacer"></span>
        <label>Prefer <select id="trip-priority">${priorities.map(([id, name]) => `<option value="${id}" ${priority === id ? "selected" : ""}>${name}</option>`).join("")}</select></label></div>` : ""}
      ${trip ? `<div class="trip-choices">${order.map(({r, index, problem}) => {
          const road = tripVia(tripSegments(r));
          return `<button class="trip-choice" data-choice="${index}" aria-pressed="${index === d.choice}">
            <span><b>${esc(fmtMinutes(r.minutes) || "Time unknown")}</b> · ${esc(fmtDistance(r.meters / 1000))}</span>
            ${road || problem || order.length > 1 ? `<span>${esc(road ? "via " + road : networkNames[r.provider])}${problem ? " · Check route" : ""}</span>` : ""}
            ${index === d.choice ? ic("check", "sm") : ""}</button>`;
        }).join("")}</div>
        <div class="muted">${esc(routeDetails(trip))} · ${esc({ turns: "Recorded turns", shape: "Estimated bends", overview: "Overview only" }[trip.guidance] || "Planning only")}</div>
        ${trip.avoided ? '<div>Routes around marked closures.</div>' : ""}
        ${trip.inside ? '<div class="warn-text">A stop is inside a closed area.</div>' : ""}
        ${trip.gaps?.length ? '<div class="warn-text">Dashed stretches have no connection. Check closures and coverage.</div>' : ""}
        ${trip.warnings?.length ? `<div class="warn-text">${esc(trip.warnings.join(" "))}</div>` : ""}` :
        d.mode === "straight" && d.segs.length ? `<b>${esc(fmtDistance(d.segs.reduce((n,s) => n + s.meters, 0) / 1000))} · Straight lines</b>` : ""}
      <div class="row wrap trip-actions">
        ${canGuide ? `<button class="btn small primary" data-act="directions">${ic("list", "sm")}${esc(directionsLabel(d.segs))}</button>` : ""}
        ${ui.actions?.(d, canGuide) || ""}
      </div>
      ${along ? `<section class="trip-along"><b>${ic("search","sm")} Search along route</b>
        <form class="row"><input type="search" autocomplete="off" required minlength="2" aria-label="Find along route" placeholder="${esc(examples ??= arkIdeas.pick("along", 3).join(", "))}…"><button class="btn small">Find</button></form>
        <div class="row wrap">${["Gas", "Coffee", "Restroom", "Water"].map(q => `<button class="chip" data-query="${esc(q)}">${ic(mapCategoryIcon(q),"sm")}${esc(q)}</button>`).join("")}</div>
        <div id="along" aria-live="polite"></div></section>` : ""}
      <button class="btn small" data-act="coverage">${ic("map","sm")}${d.waypoints.length > 1 ? "Cover this trip" : "Offline coverage"}</button>
      <div class="muted">Offline estimates · No live traffic or opening hours<br>© OpenStreetMap contributors · ODbL</div>`;
    if (get("details")) get("details").ontoggle = e => { if (e.target.isConnected) settings = e.target.open; };
    const cancel = [];
    const inputs = [...panel.querySelectorAll("[data-slot]")];
    inputs.forEach((input, i) => {
      const box = input.form.nextElementSibling;
      input.onkeydown = e => {
        if (e.key === "ArrowDown" && box.firstElementChild) { e.preventDefault(); box.firstElementChild.focus(); }
      };
      box.onkeydown = e => {
        if (!["ArrowUp", "ArrowDown"].includes(e.key)) return;
        e.preventDefault();
        (e.key === "ArrowUp" ? e.target.previousElementSibling || input : e.target.nextElementSibling || e.target).focus();
      };
      input.onfocus = () => {
        if (i !== active) {
          active = i;
          render();
          focusSlot();
        }
      };
      cancel.push(liveSearch(input, box, (q, signal, live) => ui.search(q, signal, live), (places, q, live) => {
        box.innerHTML = places.slice(0, 8).map((p, k) =>
          `<button class="map-hit" data-result="${k}">${ic(mapCategoryIcon(p.type || p.kind),"sm")}<span class="map-t"><b>${esc(p.title)}</b><span class="muted">${esc([p.type || p.kind, p.near, p.approximate, fmtCoords(p)].filter(Boolean).join(" · "))}</span></span></button>`).join("") ||
          (live ? "Press Return for a full search." : "No offline matches. Try a town or coordinates.");
        box.onclick = e => {
          const p = places[e.target.closest("[data-result]")?.dataset.result];
          if (p) pick([p.lat, p.lon], p.title);
        };
      }, { delay: 180 }));
    });
    if (get(".trip-along")) cancel.push(alongSearch(get(".trip-along"), book, d, trip, draw, ui, render));
    cleanup = () => cancel.forEach(fn => fn());
    if (focused && !folded && inputs[active]) {
      const input = inputs[active];
      input.focus();
      if (typed !== input.value) {
        input.value = typed;
        input.dispatchEvent(new Event("input"));
      }
    }
  }
  function cancelEdit() {
    inserting = false;
    active = tripStops(current()).indexOf(null);
    render();
  }
  function close() {
    cleanup();
    cleanup = () => {};
    panel.hidden = true;
    panel.textContent = "";
    ui.visible?.(false);
  }
  panel.onchange = e => {
    if (e.target.id === "trip-priority") {
      profileLocal.setItem("ark.tripPriority", e.target.value === "suggested" ? "" : e.target.value);
      return changed();
    }
    if (e.target.id === "network") profileLocal.setItem("ark.network", e.target.value);
    else if (e.target.type === "checkbox")
      profileLocal.setItem("ark.avoid", [...panel.querySelectorAll("input:checked")].map(x => x.value).join(","));
    else return;
    changed();
  };
  panel.onclick = async e => {
    const b = e.target.closest("button"), d = current();
    if (!b || !d) return;
    const { act, choice, mode } = b.dataset;
    if (act === "unbend" && undoTripBend(d)) return changed(true);
    if (act === "auto" || act === "allow") {
      profileLocal.setItem(act === "auto" ? "ark.network" : "ark.avoid", "");
      return changed();
    }
    if (choice != null) return choose(+choice);
    if (mode) {
      d.mode = mode;
      profileLocal.setItem("ark.mapFollow", mode);
      const { provider } = tripOptions();
      if ((provider === "rd5" && mode === "drive") || (provider === "zim" && mode === "bike")) profileLocal.setItem("ark.network", "");
      changed();
    } else if (act === "add") {
      active = d.waypoints.length - 1;
      inserting = true;
      render();
      focusSlot();
    } else if (act === "cancel") cancelEdit();
    else if (act === "up") {
      const stops = tripStops(d), i = +b.form.querySelector("input").dataset.slot;
      [stops[i-1], stops[i]] = [stops[i], stops[i-1]];
      edit(stops);
    } else if (act === "remove") {
      const list = slots();
      list.splice(+b.form.querySelector("input").dataset.slot, 1);
      edit(list);
    } else if (act === "swap") edit(tripStops(d).reverse());
    else if (act === "gps") {
      const point = await ui.gps();
      if (!b.isConnected) return;
      if (point) pick(point, "GPS location");
      else toast("Waiting for a USB GPS position. Try again when connected.");
    } else if (act === "home") pick(JSON.parse(profileLocal.getItem("ark.coverage.home")), "Home");
    else if (act === "fit") ui.fit();
    else if (act === "along") {
      get(".trip-along").scrollIntoView({block: "start"});
      get(".trip-along input").focus();
    }
    else if (act === "link") {
      if (await copyText(tripAddress(book, d))) flashCopied(b);
    } else if (act === "fold") {
      folded = !folded;
      panel.classList.toggle("folded", folded);
      b.innerHTML = ic(folded ? "expand" : "collapse", "sm");
      b.title = folded ? "Show directions" : "Minimize directions";
      b.setAttribute("aria-label", b.title);
      const trip = d.routes?.[d.choice];
      get("h3").textContent = folded && trip ? tripTitle(trip) : panel.classList.contains("previewing") ? "Detour preview" : "Directions";
      panel.scrollTop = 0;
    } else if (act === "close") {
      close();
      ui.exit?.();
    } else if (act === "coverage") coverage(d.waypoints.length > 1);
    else if (act === "directions") showDirections(host, d);
    else if (act) ui.action?.(act);
  };
  return {
    open() {
      examples = null;
      folded = inserting = settings = false;
      active = tripStops(current()).indexOf(null);
      panel.hidden = false;
      ui.visible?.(true);
      render();
      panel.scrollTop = 0;
      if (active >= 0) focusSlot();
    },
    visible: () => !panel.hidden,
    picking: () => !panel.hidden && active >= 0,
    escape() {
      if (panel.hidden) return false;
      if (panel.classList.contains("previewing")) get("[data-back]")?.click();
      else if (inserting || (active >= 0 && slots()[active])) cancelEdit();
      else { close(); ui.exit?.(); }
      return true;
    },
    editSlot(i) {
      active = i;
      folded = inserting = false;
      render();
      focusSlot();
    },
    insert(point, name) {
      const stops = tripStops(current());
      if (stops.length >= 100) return toast("A trip can have up to 100 stops.");
      stops.splice(stops.length - 1, 0, { point, name });
      edit(stops);
    },
    choose, pick, render, close,
  };
}

function alongSearch(section, book, d, trip, draw, ui, render) {
  const form = section.querySelector("form"), input = form.querySelector("input"), list = section.querySelector("#along");
  let preview, request, results = [];
  function reset() {
    back();
    ui.markers([], null);
    results = [];
  }
  function lookup(q, signal, live) {
    if (live) return planTrip(book, d.mode, previewPath(trip.points), { along: q, live: 1 }, signal);
    return planTrip(book, d.mode, d.waypoints, { along: q, alternative: d.choice, provider: trip.provider }, signal);
  }
  function showResults() {
    const timed = results.some(p => p.added != null);
    const shared = results.every(p => p.source === results[0].source) && results[0].source;
    list.innerHTML = `<label class="row">Sort by <select aria-label="Order stops">${timed ? '<option value="added">Least detour</option>' : ""}<option value="ahead">Travel order</option><option value="offset" ${timed ? "" : "selected"}>Closest to route</option></select></label>
      ${shared ? `<div class="muted trip-source">${esc(shared)}</div>` : ""}
      ${results.map((p, i) => `<div class="trip-stop">
        <button class="map-hit" data-preview="${i}"><span class="map-num">${i+1}</span><span class="map-t">
        <b>${esc(p.name || p.kind)}</b>${esc(p.kind)} · ${esc(fmtDistance(p.ahead / 1000))} from start
        <span class="muted">${p.added == null ? esc(fmtDistance(p.offset / 1000)) + " off route in a straight line · Access unverified" : "+" + Math.ceil(p.added) + " min by network"}</span>
        ${shared ? "" : `<span class="muted">${esc(p.source)}</span>`}<strong>${ic("route","sm")} Preview detour</strong></span></button><div class="trip-preview"></div></div>`).join("")}`;
    ui.markers(results, previewStop);
  }
  const cancel = liveSearch(input, list, lookup, (stops, q, live) => {
    if (live) {
      list.innerHTML = ((stops || []).map(p => `<div class="trip-stop"><b>${esc(p.name)}</b> · ${esc(p.kind)}</div>`).join("") ||
        "No nearby matches in the preview.") + '<div class="muted">Approximate path. Choose Find to check detours.</div>';
    } else if (stops?.length) {
      results = stops;
      if (results.every(p => p.added == null)) results.sort((a, b) => a.offset - b.offset);
      showResults();
      section.scrollIntoView({ block: "start" });
    } else list.textContent = "No matches along this route in your installed data.";
  }, { delay: 250, reset });
  function back() {
    request?.abort();
    list.querySelectorAll(".trip-preview").forEach(el => el.textContent = "");
    if (preview) {
      const panel = section.closest(".trip-panel");
      if (panel) {
        panel.classList.remove("previewing");
        panel.querySelector("h3").textContent = "Directions";
      }
      ui.markers(results, previewStop);
      draw();
    }
    preview = null;
  }
  async function previewStop(i) {
    back();
    const p = results[i], box = list.querySelectorAll(".trip-preview")[i];
    if (!p) return;
    const stops = tripStops(d);
    stops.splice(p.insert, 0, { point: p.point, name: p.name || p.kind });
    const at = stops.map(s => s.point);
    request = new AbortController();
    const { signal } = request;
    box.textContent = "Checking detour…";
    box.scrollIntoView({ block: "nearest" });
    try {
      const r = await planTrip(book, d.mode, at, { provider: trip.provider, alternatives: 0 }, signal);
      if (signal.aborted) return;
      const segs = tripSegments(r), problem = navProblem(segs, at);
      preview = { stops, r };
      const delta = r.minutes && trip.minutes ? Math.round(r.minutes) - Math.round(trip.minutes) : null;
      box.innerHTML = `<div><b>With this stop</b> · ${esc(tripTitle(r))}</div>
        <div>${delta == null || problem ? "" : (delta === 0 ? "No change in estimated time" : esc(fmtMinutes(Math.abs(delta))) + (delta > 0 ? " longer" : " faster")) + " · "}${esc(routeDetails(r))}</div>
        <div class="warn-text">${esc(problem || tripOffsetNote(segs, at))}</div>
        <div class="row"><button class="btn small primary" data-insert>${ic("plus","sm")}Insert stop</button><button class="linkish" data-back>Back</button></div>`;
      const panel = section.closest(".trip-panel");
      panel.classList.add("previewing");
      panel.querySelector("h3").textContent = "Detour preview";
      ui.markers(results, previewStop, i);
      draw(segs, at);
      section.scrollIntoView({ block: "start" });
      box.scrollIntoView({ block: "nearest" });
    } catch (err) {
      if (!signal.aborted) box.textContent = err.message;
    }
  }
  section.onclick = e => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.query) { input.value = b.dataset.query; form.requestSubmit(); }
    if (b.dataset.preview != null) previewStop(+b.dataset.preview);
    if (b.hasAttribute("data-back")) { back(); ui.fit(); }
    if (b.hasAttribute("data-insert") && preview) {
      setTripStops(d, preview.stops);
      d.routes = [preview.r];
      selectTrip(d, 0);
      section.closest(".trip-panel").classList.remove("previewing");
      section.closest(".trip-panel").scrollTop = 0;
      preview = null;
      draw();
      render();
      ui.fit();
    }
  };
  list.onchange = e => {
    back();
    const key = e.target.value;
    results.sort((a, b) => (a[key] ?? Infinity) - (b[key] ?? Infinity) || a.offset - b.offset);
    showResults();
    list.querySelector("select").value = key;
  };
  return () => { cancel(); reset(); };
}

async function routeDraft(d, book, mode, redraw, extra = {}) {
  d.request?.abort();
  const request = d.request = new AbortController();
  d.mode = mode;
  d.choice = 0;
  d.routes = [];
  d.error = "";
  d.segs = [];
  d.busy = d.waypoints.length > 1;
  redraw();
  if (!d.busy) return;
  try {
    const r = await planTrip(book, mode, d.waypoints, extra, request.signal);
    if (request.signal.aborted) return;
    d.segs = tripSegments(r);
    if (r.points) {
      d.routes = [r, ...(r.alternatives || [])];
      if (d.routes.length > 1) selectTrip(d, tripOrder(d, profileLocal.getItem("ark.tripPriority"))[0].index);
    }
  } catch (err) {
    if (request.signal.aborted) return;
    d.error = err.message;
    d.segs = d.waypoints.slice(1).map((p, i) => ({
      points: [d.waypoints[i], p],
      meters: haversineKm(d.waypoints[i], p) * 1000,
      gap: true,
      guidance: "none",
    }));
  }
  d.busy = false;
  redraw();
}
