// The path tool and the standalone atlas share the same continuous query.
"use strict";
const networkNames = { "": "Best available", roads: "OSM road pack", rd5: "BRouter", zim: "Drawing tiles" };
function tripOptions() {
  return { provider: profileLocal.getItem("ark.network") || "", avoid: profileLocal.getItem("ark.avoid") || "" };
}
async function planTrip(book, mode, stops, extra = {}, signal) {
  if (mode === "straight")
    return {
      segments: stops
        .slice(1)
        .map((p, i) => ({ points: [stops[i], p], meters: haversineKm(stops[i], p) * 1000, guidance: "none" })),
    };
  const params = new URLSearchParams({ book, mode, points: stops.join(";"), alternatives: 1, ...tripOptions(), ...extra });
  return requestJSON("/api/map/route?" + params, undefined, signal);
}
function tripSegments(r) {
  return (r.segments || [r]).map((s) => ({
    ...s,
    gap: !!s.gaps?.length,
    blocked: !!s.blocked?.length,
    guidance: s.guidance || (s.gaps?.length ? "none" : "shape"),
  }));
}
function routeSummary(r) {
  return [
    fmtDistance(r.meters / 1000),
    fmtMinutes(r.minutes),
    r.provider === "rd5" && Math.round(r.climb) + " m up",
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
function tripPanel(host, book, current, changed, draw, coverage) {
  const panel = document.createElement("section");
  panel.className = "map-mine trip-panel small";
  panel.hidden = true;
  host.append(panel);
  let preview, cancelSearch, examples,
    run = 0;
  function render() {
    const d = current();
    cancelSearch?.();
    cancelSearch = null;
    run++;
    preview = null;
    if (!d || panel.hidden) {
      panel.hidden = true;
      return;
    }
    const { provider, avoid } = tripOptions(),
      trip = d.routes?.[d.choice || 0];
    panel.innerHTML = `<div class="row"><h3>Trip options</h3><span class="spacer"></span><button class="map-x" data-act="close" aria-label="Close trip options">${ic("x")}</button></div>
      <select aria-label="Route provider" id="network">${Object.entries(networkNames)
        .map(
          ([id, name]) =>
            `<option value="${esc(id)}" ${provider === id ? "selected" : ""} ${(id === "rd5" && d.mode === "drive") || (id === "zim" && (!book || d.mode === "bike")) ? "disabled" : ""}>${esc(name)}</option>`
        )
        .join("")}</select>
      <div class="row">Avoid ${[
        ["rough", "Rough"],
        ["motorways", "Motorways"],
        ["tolls", "Tolls"],
      ]
        .map(
          ([id, name]) =>
            `<label><input type="checkbox" value="${id}" ${avoid.split(",").includes(id) ? "checked" : ""}>${name}</label>`
        )
        .join("")}</div>
      ${d.busy ? "Finding the way…" : esc(d.error || "")}
      ${(d.routes || []).map((r, i) => `<button class="btn small trip-choice ${i === d.choice ? "primary" : ""}" data-choice="${i}">${i ? "Alternative" : "Suggested"} · ${esc(routeSummary(r))}</button>`).join("")}
      ${
        trip
          ? `<div>${esc({ turns: "Turn directions", shape: "Estimated bends", overview: "Overview only", none: "Planning only" }[trip.guidance] || "Planning only")} · ${esc(trip.warnings?.join(" "))}</div>
        ${trip.maneuvers?.length ? `<details><summary>Directions</summary><ol>${trip.maneuvers.map((m) => `<li>${esc(m.instruction)}${m.lanes ? " · " + esc(m.lanes) : ""}</li>`).join("")}</ol></details>` : ""}
        <form class="row"><input type="search" autocomplete="off" required minlength="2" aria-label="Find along route" placeholder="${esc(examples ??= arkIdeas.pick("along", 3).join(", "))}…"><button class="btn small">Find</button></form>
        <div class="muted">Along this trip · No live traffic or opening hours.</div><div id="along" aria-live="polite"></div>`
          : ""
      }
      <button class="btn small" data-act="coverage">${d.waypoints.length > 1 ? "Cover this trip" : "Offline coverage"}</button>
      <div class="muted">© OpenStreetMap contributors · ODbL</div>`;
    const form = panel.querySelector("form");
    if (!form) return;
    const list = panel.querySelector("#along");
    function reset() {
      run++;
      list.onclick = null;
      if (preview) {
        preview = null;
        draw();
      }
    }
    function lookup(q, signal, live) {
      if (live) return planTrip(book, d.mode, previewPath(trip.points), { along: q, live: 1 }, signal);
      return planTrip(book, d.mode, d.waypoints, { along: q, alternative: d.choice, provider: trip.provider }, signal);
    }
    cancelSearch = liveSearch(form.querySelector("input"), list, lookup, (stops, q, live) => {
      if (live) {
        list.innerHTML = ((stops || []).map(p => `<div class="trip-stop"><b>${esc(p.name)}</b> · ${esc(p.kind)}</div>`).join("") ||
          "No nearby matches in the preview.") + '<div class="muted">Approximate route. Choose Find to check detours.</div>';
        return;
      }
      list.innerHTML =
        (stops || [])
          .map(
            (
              p,
              i
            ) => `<div class="trip-stop"><b>${esc(p.name)}</b> · ${esc(p.kind)}<br>${esc(fmtDistance(p.ahead / 1000))} ahead · ${p.added == null ? esc(fmtDistance(p.offset / 1000)) + " straight from route, access unverified" : "+" + Math.ceil(p.added) + " min by network"}<br><span class="muted">${esc(p.source)}</span>
      <button class="linkish small" data-preview="${i}">Preview</button></div>`
          )
          .join("") || "No matching places in the installed data.";
      list.onclick = async (ev) => {
        const p = stops[ev.target.dataset.preview];
        if (!p) return;
        const at = [...d.waypoints];
        at.splice(p.insert, 0, p.point);
        const token = ++run;
        try {
          const r = await planTrip(book, d.mode, at, { provider: trip.provider, alternatives: 0 });
          if (token !== run) return;
          preview = { at, r };
          panel.querySelector(".trip-preview")?.remove();
          ev.target.parentElement.insertAdjacentHTML(
            "beforeend",
            `<div class="trip-preview">${esc(routeSummary(r))}<br><button class="btn small primary" data-act="insert">Insert stop</button> <button class="linkish" data-act="back">Back</button></div>`
          );
          draw(tripSegments(r), at);
        } catch (err) {
          if (token === run) toast(err.message);
        }
      };
    }, { delay: 250, reset });
  }
  panel.onchange = (e) => {
    if (e.target.id === "network") profileLocal.setItem("ark.network", e.target.value);
    else if (e.target.type === "checkbox")
      profileLocal.setItem(
        "ark.avoid",
        [...panel.querySelectorAll(":checked")]
          .filter((x) => x.type === "checkbox")
          .map((x) => x.value)
          .join(",")
      );
    else return;
    changed();
  };
  panel.onclick = (e) => {
    const b = e.target.closest("button"),
      d = current();
    if (!b || !d) return;
    const act = b.dataset.act;
    if (act === "insert" && preview) {
      d.waypoints = preview.at;
      d.routes = [preview.r];
      d.choice = 0;
      d.segs = tripSegments(preview.r);
    } else if (act === "close" || act === "coverage") panel.hidden = true;
    else if (b.dataset.choice != null) {
      d.choice = +b.dataset.choice;
      d.segs = tripSegments(d.routes[d.choice]);
    } else if (act !== "back") return;
    draw();
    render();
    if (act === "coverage") coverage(d.waypoints.length > 1);
  };
  return {
    open() {
      examples = null;
      panel.hidden = false;
      render();
    },
    render,
    close() {
      panel.hidden = true;
      render();
    },
  };
}

async function routeDraft(d, book, mode, redraw, extra = {}) {
  const token = (d.run = (d.run || 0) + 1);
  d.mode = mode;
  d.choice = 0;
  d.routes = [];
  d.error = "";
  d.segs = [];
  d.busy = d.waypoints.length > 1;
  redraw();
  if (!d.busy) return;
  try {
    const r = await planTrip(book, mode, d.waypoints, extra);
    if (token !== d.run) return;
    d.segs = tripSegments(r);
    if (r.points) d.routes = [r, ...(r.alternatives || [])];
  } catch (err) {
    if (token !== d.run) return;
    d.error = err.message;
    d.segs = d.waypoints.slice(1).map((p, i) => ({
      points: [d.waypoints[i], p],
      meters: haversineKm(d.waypoints[i], p) * 1000,
      gap: true,
      guidance: "none",
    }));
  }
  if (token === d.run) {
    d.busy = false;
    redraw();
  }
}
