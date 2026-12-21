// Guidance follows a fixed route. Only repeated departures cause a new search.
"use strict";

const navMeters = (a, b) => haversineKm(a, b) * 1000;
const navDelta = degrees => ((degrees + 540) % 360) - 180;
function navBearing(a, b) {
  return Math.atan2(navDelta(b[1] - a[1]) * Math.cos(a[0] * Math.PI / 180), b[0] - a[0]) * 180 / Math.PI;
}
function navDistance(m, spoken = false) {
  if (usesMiles) {
    if (m >= 300) return fmtDistance(m / 1000).replace(/ mi$/, spoken ? " miles" : " mi");
    return Math.max(10, Math.round(m * 3.281 / 10) * 10) + (spoken ? " feet" : " ft");
  }
  if (m >= 1000) return fmtDistance(m / 1000).replace(" km", spoken ? " kilometers" : " km");
  return Math.max(5, Math.round(m / 5) * 5) + (spoken ? " meters" : " m");
}
// Keep the off-network distance separate from travel time and directions.
// Only an offset reported by the router can explain a distant waypoint.
function tripOffsets(segs, stops) {
  if (!segs.length || segs.length !== stops.length - 1) return [];
  return stops.flatMap((pin, i) => {
    const leg = segs[i] || segs[i - 1];
    if (leg.gap || leg.inside || !leg.points.length) return [];
    const point = i < segs.length ? leg.points[0] : leg.points.at(-1);
    const distance = navMeters(pin, point);
    return distance > 15 ? [{ i, pin, point, distance }] : [];
  });
}
function tripOffsetNote(segs, stops) {
  const offsets = tripOffsets(segs, stops);
  if (!offsets.length) return "";
  const list = offsets.map(({i, distance}) => {
    const label = !i ? "Route starts" : i === stops.length - 1 ? "Route ends" : "Route passes";
    return label + " " + navDistance(distance) + " from pin " + (i + 1) + ".";
  });
  return list.join(" ") + " Check access beyond the route.";
}
function navProblem(segs, stops) {
  if (!segs.length || segs.length !== stops.length - 1) return "Finish finding the route first.";
  const matches = (pin, point, snap) => {
    const distance = navMeters(pin, point);
    return distance <= 50 || (Number.isFinite(snap) && snap <= 601 && Math.abs(distance - snap) <= 5);
  };
  for (const [i, s] of segs.entries()) {
    if (s.provider === "zim" && s.guidance === "none" && !s.gap && !s.blocked && !s.inside)
      return "Planning only. The routing pack found no accessible connection.";
    if (s.gap || s.blocked || s.inside || s.guidance === "none" || s.points.length < 2 || !s.points.some(p => navMeters(s.points[0], p) > 1))
      return "Choose a connected route outside closed areas to navigate.";
    if (!matches(stops[i], s.points[0], s.snapStart) || !matches(stops[i + 1], s.points.at(-1), s.snapEnd) ||
        (i && navMeters(segs[i - 1].points.at(-1), s.points[0]) > 2))
      return "Move the start, stops and destination closer to the route to navigate.";
  }
  return "";
}

// Store distances once. A provider with junction data can supply maneuvers at
// point indices. A bend inferred from drawing tiles cannot establish legality.
const navHasTurns = segs => segs.every(s => s.guidance === "turns" && Array.isArray(s.maneuvers));
function navRoute(segs) {
  const points = [], at = [], ends = [], steps = [], roads = [];
  let total = 0, minutes = 0;
  const overview = segs.some(s => s.guidance === "overview");
  const turns = navHasTurns(segs);
  for (const s of segs) {
    const offset = Math.max(0, points.length - 1);
    for (let i = points.length ? 1 : 0; i < s.points.length; i++) {
      const p = s.points[i];
      if (points.length) total += navMeters(points.at(-1), p);
      points.push(p); at.push(total);
    }
    ends.push(total);
    minutes += s.minutes || 0;
    for (const r of s.parts || []) if (Number.isInteger(r.index)) roads.push({ at: at[offset + r.index], name: r.name });
    if (turns) for (const m of s.maneuvers) {
      if (Number.isInteger(m.index) && m.index >= 0 && m.index < s.points.length && m.instruction)
        steps.push({ at: at[offset + m.index], type: m.type, text: m.instruction, detail: m.lanes && "Lanes · " + m.lanes });
    }
  }
  if (!turns && !overview) {
    // Look through short, noisy edges and keep the strongest bend in a cluster.
    let a = 0, b = 1, road = 0;
    for (let i = 1; i < points.length - 1; i++) {
      while (a + 1 < i && at[i] - at[a + 1] >= 15) a++;
      while (b < points.length - 1 && at[b] - at[i] < 15) b++;
      while (road + 1 < roads.length && roads[road + 1].at <= at[i]) road++;
      const change = navDelta(navBearing(points[i], points[b]) - navBearing(points[a], points[i]));
      const angle = Math.abs(change), prev = steps.at(-1);
      if (angle < 48 || at[i] < 6 || total - at[i] < 8) continue;
      const type = change < 0 ? "left" : "right";
      if (prev && at[i] - prev.at < 24 && prev.type === type) {
        if (prev.angle >= angle) continue;
        steps.pop();
      }
      const name = roads[road]?.at <= at[i] ? roads[road].name : "";
      steps.push({ at: at[i], angle, type, text: `Route bends ${type}${name ? " · " + name : ""}` });
    }
  }
  steps.push({ at: total, type: "finish", text: "End of route" });
  return { points, at, total, ends, steps, minutes, overview, turns };
}

function directionsLabel(segs) {
  if (segs.some(s => s.guidance === "overview")) return "Route overview";
  return navHasTurns(segs) ? "Turn-by-turn directions" : "Estimated directions";
}

// Use the same distances and maneuvers as live guidance. A turn at the
// beginning of a leg comes immediately after the stop at that junction.
function directionsSheet(d) {
  const r = navRoute(d.segs);
  const mode = FOLLOW_MODES.find(([id]) => id === d.mode)?.[1];
  const summary = [mode, navDistance(r.total), r.minutes && "about " + fmtMinutes(r.minutes), networkNames[d.segs[0].provider]].filter(Boolean);
  const note = r.overview ? "Simplified main roads only. Turn directions are unavailable." :
    r.turns ? "Check access and follow posted signs." :
    "Bends are estimated from the route shape. They may be curves or junctions. Check turn restrictions and follow posted signs.";
  const start = r.points[0], next = r.points.find(p => navMeters(start, p) > 1);
  const heading = ["north", "northeast", "east", "southeast", "south", "southwest", "west", "northwest"][(Math.round(navBearing(start, next) / 45) + 8) % 8];
  const part = d.segs[0].parts?.[0], road = part && !part.index && part.name;
  const pin = (i, point) => {
    const [lat, lon] = d.waypoints[i], gap = navMeters(point, [lat, lon]);
    if (gap <= 15) return fmtCoords({ lat, lon });
    return fmtCoords({ lat: point[0], lon: point[1] }) + " · " + navDistance(gap) + " from pin " + (i + 1) + " (" + fmtCoords({ lat, lon }) + "). Check access.";
  };
  const steps = [{ at: 0, text: r.overview ? "Starting point" : "Head " + heading + (road ? " on " + road : ""), detail: [d.names?.[0], pin(0, start)].filter(Boolean).join(" · ") }];
  let turn = 0;
  r.ends.forEach((at, i) => {
    while (r.steps[turn].at < at) steps.push(r.steps[turn++]);
    const last = i === r.ends.length - 1;
    steps.push({ at, text: last ? "End of route" + (d.destination ? " · " + d.destination : "") : ["Stop " + (i + 1), d.names?.[i + 1]].filter(Boolean).join(" · "),
      detail: pin(i + 1, d.segs[i].points.at(-1)) });
  });
  const rows = steps.map((step, i) => {
    const distance = i && step.at - steps[i - 1].at;
    return { after: !i ? "Start" : distance < 1 ? "Then" : navDistance(distance), text: step.text, detail: step.detail };
  });
  return { title: directionsLabel(d.segs), summary: summary.join(" · "), note, rows, overview: r.overview,
    credit: "© OpenStreetMap contributors · ODbL" };
}

function directionsHTML(sheet) {
  return `<h2>${esc(sheet.title)}</h2>
    <strong>${esc(sheet.summary)}</strong>
    <p class="small">${esc(sheet.note)}</p>
    <table class="route-steps"><thead><tr><th>#</th><th>After</th><th>${sheet.overview ? "Location" : "Instruction"}</th></tr></thead>
    <tbody>${sheet.rows.map((row, i) => `<tr><td>${esc(i + 1)}</td><td>${esc(row.after)}</td>
      <td>${esc(row.text)}${row.detail ? `<div class="small muted">${esc(row.detail)}</div>` : ""}</td></tr>`).join("")}</tbody></table>
    <div class="small muted">${esc(sheet.credit)}</div>`;
}

function directionsMarkdown(sheet) {
  // Keep road names and other map text literal, even in Markdown readers that allow HTML.
  const plain = text => text.replace(/\s+/g, " ").replace(/[\\`*_\[\]<>~&|]/g, "\\$&");
  const list = sheet.rows.map(({ after, text, detail }, i) => {
    const when = i && after !== "Then" ? "After " + after : after;
    return `${i + 1}. **${plain(when)}** · ${plain(text)}${detail ? " (" + plain(detail) + ")" : ""}`;
  });
  return [`# ${sheet.title}`, sheet.summary, sheet.note, list.join("\n"), sheet.credit].join("\n\n") + "\n";
}

function directionsPage(title, html) {
  return `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>${esc(title)}</title>
<style>
body { max-width: 46em; margin: 2em auto; padding: 0 1em; font: 1rem/1.5 system-ui, sans-serif; overflow-wrap: anywhere; }
table { width: 100%; border-collapse: collapse; margin-bottom: 1em; font-variant-numeric: tabular-nums; }
th, td { text-align: left; vertical-align: top; padding: .5em; border-bottom: 1px solid currentColor; }
td:nth-child(2) { white-space: nowrap; font-weight: bold; }
tr { break-inside: avoid; }
.small { font-size: .9em; }
</style></head><body>${html}</body></html>`;
}

function showDirections(host, d) {
  const sheet = directionsSheet(d), html = directionsHTML(sheet);
  const dialog = document.createElement("dialog");
  dialog.className = "directions";
  dialog.setAttribute("aria-label", sheet.title);
  dialog.autofocus = true;
  dialog.innerHTML = `<div tabindex="0">${html}</div>
    <footer class="row wrap"><button class="btn">Close</button><span class="spacer"></span>
      <div class="directions-save">
        <button class="btn primary" aria-expanded="false" aria-controls="directions-formats">Save ${ic("chevron", "xs")}</button>
        <div id="directions-formats" hidden>
          <button data-format="pdf">PDF / Print…</button>
          <button data-format="md">Markdown</button>
          <button data-format="html">HTML</button>
        </div>
      </div></footer>`;
  dialog.onclose = () => dialog.remove();
  dialog.querySelector("button").onclick = () => dialog.close();
  const save = dialog.querySelector(".primary"), formats = dialog.querySelector("#directions-formats");
  const choices = [...formats.querySelectorAll("button")];
  function toggleFormats(open) {
    formats.hidden = !open;
    save.setAttribute("aria-expanded", String(open));
  }
  save.onclick = () => toggleFormats(formats.hidden);
  dialog.onclick = dialog.onfocusin = e => {
    if (!e.target.closest(".directions-save")) toggleFormats(false);
  };
  dialog.onkeydown = e => {
    if (e.key === "Escape" && !formats.hidden) {
      e.preventDefault();
      toggleFormats(false);
      save.focus();
    } else if (e.target.closest(".directions-save") && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
      e.preventDefault();
      toggleFormats(true);
      const index = choices.indexOf(e.target);
      const next = e.key === "ArrowDown" ? index + 1 : Math.max(index, 0) - 1;
      choices.at(next % choices.length).focus();
    }
  };
  for (const button of choices) button.onclick = () => {
    toggleFormats(false);
    save.focus();
    const format = button.dataset.format;
    if (format === "pdf") return printDocument(html, { font: "Helvetica", size: 11, ink: true }).catch(err => { dialog.close(); toast(err.message); });
    const content = format === "md" ? directionsMarkdown(sheet) : directionsPage(sheet.title, html);
    const type = format === "md" ? "text/markdown" : "text/html";
    const link = document.createElement("a");
    link.href = URL.createObjectURL(new Blob([content], { type: type + ";charset=utf-8" }));
    link.download = "directions." + format;
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 60000);
  };
  host.append(dialog);
  dialog.showModal();
}

// Project a fix onto nearby segments in local meters. Prefer the expected
// progress and heading at forks and when a route crosses itself.
function navMatch(route, fix, previous) {
  const { points, at } = route, speed = fix.speed / 3.6 || 0;
  const dt = previous ? Math.max(0, (Date.parse(fix.got) - previous.time) / 1000) : 0;
  const expected = previous ? previous.along + dt * speed : 0;
  const low = previous ? previous.along - 50 : 0;
  const high = previous ? previous.along + Math.max(100, dt * Math.max(speed * 2, 15) + 50) : route.ends[0];
  const scale = Math.cos(fix.lat * Math.PI / 180);
  let best = null;
  let i = previous?.index || 1;
  while (i > 1 && at[i - 1] >= low) i--;
  for (; i < points.length && at[i - 1] < high; i++) {
    const a = points[i - 1], b = points[i];
    const dx = navDelta(b[1] - a[1]) * scale, dy = b[0] - a[0];
    const x = navDelta(fix.lon - a[1]) * scale, y = fix.lat - a[0];
    const t = Math.max(0, Math.min(1, (x * dx + y * dy) / (dx * dx + dy * dy || 1)));
    const distance = Math.hypot(x - t * dx, y - t * dy) * 111195;
    const along = at[i - 1] + t * (at[i] - at[i - 1]);
    if (along < low || along > high) continue;
    const bearing = navBearing(a, b);
    const diff = speed > 2 && Number.isFinite(fix.course) ? Math.abs(navDelta(fix.course - bearing)) : 0;
    const score = distance + diff / 8 + (previous ? Math.min(30, Math.abs(along - expected) * .15) : 0);
    if (!best || score < best.score) best = { index: i, score, distance, along, bearing, diff, time: Date.parse(fix.got),
      center: [a[1] + dx * t / scale, a[0] + dy * t] };
  }
  return best;
}

function navFresh(x) {
  return x && Number.isFinite(x.lat) && Number.isFinite(x.lon) && Math.abs(Date.now() - Date.parse(x.got)) < 4000 && x.quality !== 0 && !(x.accuracy > 40);
}
function navReady(gps) {
  return gps?.state === "fix" && !!navFresh(gps.fix);
}

// Recompute all remaining legs together so a new approach to a stop can
// change the permitted turns beyond it. Drawing tiles have no turn history.
async function navReplan(book, mode, remaining, provider, approach, signal) {
  const options = { provider, alternatives: 0 };
  if (provider === "roads" || provider === "rd5") {
    const samples = approach.slice();
    while (samples.length && navMeters(samples.at(-1), remaining[0]) < 15) samples.pop();
    if (samples.length) options.approach = samples.join(";");
  }
  return tripSegments(await planTrip(book, mode, remaining, options, signal));
}

function mapNavigation({ host, map, segs, stops, mode, destination, book, draw, onEnd }) {
  const approach = [];
  let route = navRoute(segs), match = null, fix = null, lastGot = "", misses = 0, offSince = 0;
  let ended = false, arrived = false, following = true, request = null, retryAt = 0;
  let heading = 0, cameraAt = 0, lastCue = "", speaking = false, spoken = "", step = 0;
  let announcedStep = -1, announcedStage = -1;
  let voice = canSpeak() && profileLocal.getItem("ark.navVoice") !== "off";
  const before = { center: map.getCenter(), zoom: map.getZoom(), bearing: map.getBearing(), pitch: map.getPitch() };
  const ui = document.createElement("section");
  ui.className = "map-nav";
  ui.setAttribute("aria-label", "Navigation");
  ui.innerHTML = `<div class="nav-top">
      <div class="nav-cue"><span class="nav-symbol"></span><div><strong></strong><div class="nav-instruction" role="status"></div></div></div>
      <div class="nav-then"></div>
    </div>
    <div class="nav-position" hidden>${ic("nav-position")}</div>
    <div class="nav-foot">
      <div class="nav-summary"><div><b class="nav-time"></b><span class="nav-left"></span></div><div class="nav-speed"></div></div>
      <div class="nav-progress"><div></div></div>
      <div class="nav-controls">
        <select aria-label="Navigation display"><option value="map">Moving map</option><option value="low">Low power</option><option value="cues">Cues only</option><option value="audio">Voice only</option></select>
        <button class="btn" data-nav="voice"><span></span></button>
        <button class="btn" data-nav="repeat" aria-label="Repeat guidance" title="Repeat guidance">${ic("refresh","sm")}</button>
        <button class="btn" data-nav="center" hidden>${ic("locate","sm")}Recenter</button>
        <button class="btn danger" data-nav="end">End</button>
      </div>
      <div class="nav-speech"></div>
      <div class="nav-note"></div>
    </div>`;
  host.append(ui); host.classList.add("navigating");
  const $n = s => ui.querySelector(s), button = name => $n(`[data-nav="${name}"]`);
  const display = $n("select"), marker = $n(".nav-position");
  display.value = profileLocal.getItem("ark.navDisplay") || "map";
  if (!display.value || display.value === "audio" && !voice) display.value = "map";
  const quiet = () => display.value === "audio" || display.value === "cues";
  const put = (selector, text) => { const el = $n(selector); if (el.textContent !== text) el.textContent = text; };
  function hush() { if (speaking) arkSpeech.stop(); }
  function say(text) {
    if (!voice || !text || ended || !host.isConnected) return;
    arkSpeech.read([{ text }], { onState: (on, waiting) => {
      speaking = on;
      put(".nav-speech", waiting || "");
    }, onError: () => {
      voice = false; controls();
      toast("Voice unavailable. Follow the on-screen cues.", 5000);
    } });
  }
  function cue(icon, title, text, then, key, prompt, stage = -1) {
    if (key !== lastCue) {
      lastCue = key;
      $n(".nav-symbol").innerHTML = ic(icon);
      // Slowing at a junction can move the estimate back over a time threshold.
      if (stage < 0 || step !== announcedStep || stage > announcedStage) {
        announcedStep = step; announcedStage = stage;
        hush(); say(prompt);
      }
    }
    spoken = prompt;
    button("repeat").disabled = !voice || !prompt;
    if (display.value === "audio" && !ui.classList.contains("interrupted")) return;
    put("strong", title); put(".nav-instruction", text); put(".nav-then", then);
  }
  const hidden = new Map();
  let terrain;
  function simplify(on) {
    if (!on) {
      for (const [id, v] of hidden) if (map.getLayer(id)) map.setLayoutProperty(id, "visibility", v);
      hidden.clear();
      if (terrain) { map.setTerrain(terrain); terrain = null; }
      return;
    }
    if (map.getTerrain?.()) { terrain = map.getTerrain(); map.setTerrain(null); }
    for (const l of map.getStyle().layers) {
      if (!/^ark-(relief|contour|articles|lands|places|services|outdoor|peak)/.test(l.id)) continue;
      if (!hidden.has(l.id)) hidden.set(l.id, map.getLayoutProperty(l.id, "visibility") || "visible");
      map.setLayoutProperty(l.id, "visibility", "none");
    }
  }
  function position() {
    if (ended || quiet() || !fix) return;
    const p = map.project(match && !misses ? match.center : [fix.lon, fix.lat]);
    marker.hidden = false;
    marker.style.transform = `translate(${p.x}px,${p.y}px) translate(-50%,-50%) rotate(${heading - map.getBearing()}deg)`;
  }
  function camera(force = false) {
    if (!fix || quiet()) return;
    const low = display.value === "low", now = Date.now();
    if (!force && low && now - cameraAt < 5000) return;
    if (following) {
      const near = match && route.steps[step].at - match.along < 120;
      const zoom = near || fix.speed < 15 ? 17 : fix.speed > 75 ? 14.5 : 16;
      const center = match && !misses ? match.center : [fix.lon, fix.lat];
      map.easeTo({ center, bearing: heading, pitch: 0, zoom, offset: [0, Math.max(0, Math.min(host.clientHeight * .15, host.clientHeight / 2 - $n(".nav-foot").offsetHeight - 56))], duration: low || force ? 0 : 450 });
    }
    cameraAt = now;
    position();
  }
  function moved(e) {
    if (!e.originalEvent) return;
    following = false; button("center").hidden = quiet();
  }
  function controls() {
    if (ended) return;
    if (!voice && display.value === "audio") display.value = "cues";
    display.querySelector('[value="audio"]').disabled = !voice;
    host.classList.toggle("nav-static", quiet());
    ui.dataset.display = display.value;
    button("voice").disabled = !canSpeak();
    button("voice").setAttribute("aria-pressed", String(voice));
    const voiceLabel = !canSpeak() ? "No voice" : voice ? "Mute" : "Unmute";
    button("voice").innerHTML = `${voice ? ic("volume", "sm") : ic("volume-off", "sm")}<span>${voiceLabel}</span>`;
    button("repeat").disabled = !voice || !spoken;
    button("center").hidden = following || quiet();
    map.stop(); marker.hidden = true;
    simplify(display.value !== "map");
    if (fix) { update(); camera(true); }
  }
  function interrupt(title, text, prompt = "") {
    ui.classList.add("interrupted");
    marker.hidden = !fix || quiet();
    put(".nav-time", destination || "Route"); put(".nav-left", ""); put(".nav-speed", "");
    cue("alert", title, text, "", title + text, prompt);
  }
  function update() {
    if (!match || misses || !fix) return;
    ui.classList.toggle("interrupted", arrived);
    const left = Math.max(0, route.total - match.along), next = route.steps[step], after = route.steps[step + 1];
    const distance = next.at - match.along;
    const speed = Math.max(mode === "drive" ? 5 : 1.2, fix.speed / 3.6 || 0);
    if (display.value !== "audio" || arrived) {
      const minutes = Math.max(1, Math.round(route.minutes ? route.minutes * left / route.total : left / speed / 60));
      const eta = new Date(Date.now() + minutes * 60000).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
      put(".nav-time", arrived ? "Route complete" : `${fmtMinutes(minutes)} · ${eta}`);
      put(".nav-left", arrived ? "" : `${navDistance(left)} to ${navMeters(route.points.at(-1), stops.at(-1)) > 15 ? "end of route" : destination || "destination"}`);
      put(".nav-speed", fmtSpeed(fix.speed || 0));
      $n(".nav-progress div").style.width = (arrived ? 100 : 100 * match.along / route.total) + "%";
    }
    if (arrived) {
      const gap = navMeters(route.points.at(-1), stops.at(-1));
      if (gap > 15) return cue("flag", "End of route", navDistance(gap) + " from the pin", "", "end", "Route ends short of the pin.");
      return cue("flag", "Arrived", destination || "End of route", "", "arrived", "You’ve reached the end of the route.");
    }
    const stage = distance <= Math.max(12, speed * 3) ? 2 : distance <= Math.max(45, speed * 14) ? 1 : 0;
    const then = after && after.at - next.at < 250 ? `Then in ${navDistance(after.at - next.at)} · ${after.text}` : "";
    const icons = { left: "turn-left", right: "turn-right", "slight-left": "turn-left", "slight-right": "turn-right", "u-turn": "u-turn", finish: "flag" };
    const icon = Object.hasOwn(icons, next.type) ? icons[next.type] : "route";
    const instruction = next.text.replace(/^Route bends/, "The route bends").replace(" · ", " at ");
    const phrase = stage === 2 ? instruction : `In ${navDistance(distance, true)}, ${instruction}`;
    const prompt = phrase + (after && after.type !== "finish" && after.at - next.at < speed * 7 ? `. Then ${after.text}` : "");
    cue(icon, stage === 2 ? "Just ahead" : navDistance(distance), next.text, then, step + "/" + stage, prompt, stage);
  }

  function showRoute() {
    draw(segs);
    put(".nav-note", route.overview ? "Overview only · No turn cues" : route.turns ? "Offline guidance · Follow posted signs" : "Estimated bends · Turn restrictions unknown");
  }
  async function reroute() {
    const index = route.ends.findIndex(end => end > (match?.along || 0));
    if (index < 0) return interrupt("Off route", "Check the end of the route.", "Check the end of the route.");
    const start = [fix.lat, fix.lon], remaining = [start, ...stops.slice(index + 1)];
    const controller = request = new AbortController();
    interrupt("Off route", "Finding a new route…", "Off route. Recalculating.");
    const next = await navReplan(book, mode, remaining, segs[0].provider, approach, controller.signal).catch(() => null);
    if (ended || request !== controller || !host.isConnected) return;
    request = null;
    if (!navFresh(fix)) return tick(null);
    if (!next || navProblem(next, remaining) || navMeters(start, next[0].points[0]) > 50) {
      retryAt = Date.now() + 30000;
      interrupt("Off route", "No connected route found. Retrying shortly.", "No connected route found.");
      return;
    }
    segs = next; stops = remaining; route = navRoute(segs);
    step = misses = retryAt = 0; match = null; lastGot = "";
    showRoute(); tick(fix);
  }
  function tick(x) {
    if (ended || arrived) return;
    if (!navFresh(x)) {
      approach.length = 0;
      request?.abort(); request = null;
      const hadFix = !!lastGot;
      fix = null; misses = retryAt = 0; marker.hidden = true;
      interrupt(hadFix ? "GPS uncertain" : "Waiting for GPS", hadFix ? "Guidance paused until the position is reliable." : "Connect a USB GPS receiver and wait for a clear signal.", hadFix ? "GPS signal lost. Guidance paused." : "");
      return;
    }
    if (lastGot && Date.parse(x.got) <= Date.parse(lastGot)) return;
    if (fix) {
      const previous = [fix.lat, fix.lon];
      if (!approach.length || navMeters(approach.at(-1), previous) >= 15) approach.push(previous);
      if (approach.length > 8) approach.shift();
    }
    fix = x; lastGot = x.got;
    const candidate = navMatch(route, x, match);
    if (!candidate || candidate.distance > Math.max(mode === "drive" ? 28 : 18, (x.accuracy || 0) * 1.6) || candidate.diff > 120) {
      if (misses === 0) offSince = Date.parse(x.got);
      misses++;
      if (x.speed > 7 && Number.isFinite(x.course)) heading = x.course;
      if (!request && Date.now() >= retryAt) {
        if (misses >= 3 && Date.parse(x.got) - offSince >= 1800) reroute();
        else interrupt("Checking position", "You may be off route.");
      }
      camera();
      return;
    }
    request?.abort(); request = null; misses = retryAt = 0;
    const stationary = match && x.speed < 1 && Math.abs(candidate.along - match.along) < Math.max(5, x.accuracy || 0);
    if (!stationary && (!match || candidate.along >= match.along)) match = candidate;
    if (x.speed > 7 && Number.isFinite(x.course)) heading = x.course;
    else if (!cameraAt || x.speed > 1.5) heading = match.bearing;
    while (step < route.steps.length - 1 && match.along >= route.steps[step].at) step++;
    const radius = mode === "drive" ? 15 : 8;
    arrived = route.total - match.along <= radius && navMeters([x.lat, x.lon], route.points.at(-1)) <= radius;
    update();
    if (!stationary || arrived || marker.hidden) camera(arrived);
  }
  function end() {
    if (ended) return;
    ended = true; request?.abort(); hush();
    map.off("movestart", moved); map.off("move", position); map.off("resize", position);
    window.removeEventListener("pagehide", end);
    ui.remove(); host.classList.remove("navigating", "nav-static");
    if (host.isConnected) { simplify(false); map.jumpTo(before); }
    onEnd();
  }
  display.onchange = () => { profileLocal.setItem("ark.navDisplay", display.value); controls(); };
  button("voice").onclick = () => {
    voice = !voice; profileLocal.setItem("ark.navVoice", voice ? "on" : "off");
    controls(); if (voice) say(spoken); else hush();
  };
  button("repeat").onclick = () => say(spoken);
  button("center").onclick = () => { following = true; button("center").hidden = true; camera(true); };
  button("end").onclick = end;
  window.addEventListener("pagehide", end);
  map.on("movestart", moved); map.on("move", position); map.on("resize", position);
  showRoute(); controls(); button("end").focus();
  return { tick, end, redraw() { showRoute(); simplify(display.value !== "map"); } };
}
