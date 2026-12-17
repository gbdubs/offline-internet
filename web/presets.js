"use strict";

// Search the bundled lists even on an empty drive. Keep ZIPs as strings so
// leading zeros survive. A town may have many ZIPs but only needs one result.
let presetIndex;
async function findPresetPlaces(query) {
  if (!presetIndex) {
    const [rows, atlas] = await Promise.all([api("/us-zips.json"), getAtlas()]);
    const zips = new Map(), towns = new Map();
    for (const [zip, town, region, lat, lon] of rows) {
      const name = town + ", " + region;
      const place = { name, lat, lon, country: "US" };
      zips.set(zip, { ...place, name: name + " " + zip });
      // Average ZIP centers for town searches instead of choosing the lowest ZIP.
      const center = towns.get(name);
      if (!center) towns.set(name, { ...place, count: 1 });
      else {
        center.count++;
        center.lat += (lat - center.lat) / center.count;
        center.lon += (lon - center.lon) / center.count;
      }
    }
    for (const [town, lat, lon, country] of atlas.cities) {
      if (country === "United States of America") continue;
      const name = town + ", " + country;
      towns.set(name, { name, lat, lon, country });
    }
    presetIndex = { zips, towns: [...towns.values()].map(p => ({
      key: placeKey(p.name), town: placeKey(p.name.split(",")[0]), place: p,
    })) };
  }
  const key = placeKey(query);
  if (/^\d/.test(key)) return [presetIndex.zips.get(key)].filter(Boolean);
  if (!key) return [];
  // Rank exact towns before prefixes, then favor cities with many ZIPs.
  const matches = presetIndex.towns.filter(t => t.key.startsWith(key));
  const rank = t => t.key === key ? 0 : t.town === key ? 1 : 2;
  return matches.sort((a, b) => rank(a) - rank(b) || (b.place.count || 1) - (a.place.count || 1) ||
    a.key.localeCompare(b.key)).slice(0, 8).map(t => t.place);
}
function placeKey(s) {
  return s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "").replace(/[.']/g, "").replace(/[,\s]+/g, " ").trim().replace(/^st /, "saint ");
}

const contentSetupSteps = [["storage", "Storage"], ["places", "Places"], ["preset", "Choose content"], ["review", "Review & download"]];
const contentSetupDoneKey = () => "ark.contentSetupDone:" + state.status.root;

function contentSetupHeading(step) {
  const current = contentSetupSteps.findIndex(([id]) => id === step);
  return `<div class="row split wrap"><h1>Get Content</h1><a class="btn small" href="#/manage?setup=catalog">Browse catalog</a></div>
    <ol class="content-steps" aria-label="Content setup">
      ${contentSetupSteps.map(([, label], i) => `<li${i < current ? ' class="done"' : ""}${i === current ? ' aria-current="step"' : ""}>
        <span aria-hidden="true">${i < current ? ic("check", "sm") : i + 1}</span>${esc(label)}</li>`).join("")}
    </ol>`;
}

function chooseContentStorage() {
  const live = onScreen();
  const { root, app, mode, disk, downloads } = state.status;
  const floating = mode?.state === "floating";
  const storage = floating ? mode.volume : "this Mac";
  const jobKey = "ark.contentSetupDrive:" + root;
  let pending = JSON.parse(profileSession.getItem(jobKey) || "null");
  let copying = !!pending;
  const keepHere = disk?.readOnly ? `<p class="muted">This location is read-only.</p>`
    : `<a class="btn ${floating ? "primary" : ""}" href="#/manage?setup=places">Use ${floating ? esc(storage) : "this Mac"} ${ic("arrow-right", "sm")}</a>`;
  main.innerHTML = `${contentSetupHeading("storage")}
    <h2 class="content-step-title" tabindex="-1">Where should Ark store your downloads?</h2>
    <div class="content-storage">
      <section class="card stack"><h3 class="ttl">${ic("drive")}On a removable drive</h3>
        <p class="muted">An external SSD is a good choice for carrying your library or saving space on this Mac. Keep the drive connected while using its copy of Ark.</p>
        ${floating ? `<p>Ark is already running from <b>${esc(storage)}</b>. ${fmtBytes(downloads?.available ?? disk?.free)} available.</p>${keepHere}` : ""}
        <div id="setup-volumes" aria-live="polite"></div>
        <button class="btn small" id="setup-scan">${ic("refresh", "sm")}Refresh drives</button>
        <div id="setup-drive-job" aria-live="polite"></div>
      </section>
      <section class="card stack"><h3 class="ttl">${ic("laptop")}On this Mac</h3>
        <p class="muted">Keep the library available without plugging in a drive.</p>
        ${floating ? `<a class="btn" href="#/land">Set up on this Mac ${ic("arrow-right", "sm")}</a>`
          : `<p>${fmtBytes(downloads?.available ?? disk?.free)} available. <span class="muted">${esc(root)}</span></p>${keepHere}`}
      </section>
    </div>`;
  $(".content-step-title").focus({ preventScroll: true });
  const volumes = $("#setup-volumes"), progress = $("#setup-drive-job");
  async function openDrive(dest, name, button) {
    button.disabled = true;
    try {
      await api("/api/setup/drive", { dest, action: "open" });
      if (live()) progress.innerHTML = `<div class="notice">Continue in the Ark window for <b>${esc(name)}</b>. Downloads from that copy go to the drive.</div>`;
    } catch (err) {
      if (live()) toast(err.message, 6000);
    } finally { button.disabled = false; }
  }
  async function refreshJob() {
    if (!pending) return;
    const { id, dest, name } = pending;
    let job;
    try { job = (await api("/api/jobs")).jobs.find(j => j.id === id); }
    catch (err) {
      if (live()) progress.textContent = err.message;
      return;
    }
    if (!live() || pending?.id !== id) return;
    if (!job) {
      profileSession.removeItem(jobKey);
      pending = null;
      copying = false;
      stopPolling();
      progress.textContent = "";
      return;
    }
    if (job.state === "queued" || job.state === "running") {
      progress.innerHTML = `<div class="notice"><b>Setting up Ark on ${esc(name)}</b>${job.total ? `<div>${fmtBytes(job.done)} of ${fmtBytes(job.total)} copied</div>` : ""}</div>`;
      return;
    }
    stopPolling();
    copying = false;
    if (job.state === "done") {
      progress.innerHTML = `<div class="notice"><p>Ark is ready on <b>${esc(name)}</b>.</p><button class="btn primary">Open Ark on this drive</button></div>`;
      $("button", progress).onclick = e => openDrive(dest, name, e.currentTarget);
      return;
    }
    progress.innerHTML = `<div class="notice error"><p>${esc(job.error || "Setup stopped.")}</p><button class="btn">Try again</button></div>`;
    $("button", progress).onclick = async e => {
      const button = e.currentTarget;
      button.disabled = true;
      copying = true;
      try {
        await api(`/api/jobs/${id}/retry`, {});
        if (live()) startPolling(refreshJob);
        refreshJob();
      } catch (err) {
        if (live()) toast(err.message, 6000);
        button.disabled = false;
        copying = false;
      }
    };
  }
  async function scan() {
    const button = $("#setup-scan");
    button.disabled = true;
    volumes.textContent = "Looking for drives…";
    try {
      const result = await api("/api/volumes?setup=1");
      if (!live()) return;
      const drives = result.volumes.filter(v => v.removable);
      volumes.innerHTML = drives.length ? drives.map(({ disk: d, hasArk }, i) => `<div class="setup-volume row wrap">
        <div><b>${esc(d.name)}</b><div class="muted small">${fmtBytes(d.free)} free${d.fsType ? ` · ${esc(d.fsType)}` : ""}${d.readOnly ? " · Read-only" : d.maxFileSize ? " · Files under 4 GB" : ""}</div></div><span class="spacer"></span>
        <button class="btn small" data-drive="${i}" ${d.readOnly || (!hasArk && !app) ? "disabled" : ""}>${hasArk ? "Open Ark" : "Set up Ark"}</button></div>`).join("")
        : `<p class="muted">Plug in a removable drive, then refresh the list.</p>`;
      if (!app && drives.some(v => !v.hasArk)) volumes.insertAdjacentHTML("beforeend", `<p class="small muted">Open Ark.app to set up a new copy on a drive.</p>`);
      volumes.onclick = async e => {
        const choice = e.target.closest("[data-drive]");
        if (!choice) return;
        const { disk: { path: dest, name }, hasArk } = drives[+choice.dataset.drive];
        if (hasArk) return openDrive(dest, name, choice);
        if (copying) return toast("Ark is already setting up a drive.");
        copying = true;
        choice.disabled = true;
        try {
          const { job: id } = await api("/api/setup/drive", { dest, action: "prepare" });
          pending = { id, dest, name };
          profileSession.setItem(jobKey, JSON.stringify(pending));
          if (!live()) return;
          startPolling(refreshJob);
          refreshJob();
        } catch (err) {
          if (live()) toast(err.message, 6000);
          choice.disabled = false;
          copying = false;
        }
      };
    } catch (err) {
      if (live()) volumes.textContent = err.message;
    } finally { button.disabled = false; }
  }
  $("#setup-scan").onclick = scan;
  scan();
  if (pending) { startPolling(refreshJob); refreshJob(); }
}

function choosePresetPlaces(heading, initial) {
  const places = [...state.presetPlaces];
  main.innerHTML = heading + floatingBanner() + `
    <section class="card preset-setup">
      <h2 class="ttl">${ic("pin", "lg")}Which places matter most to you?</h2>
      <p class="muted">Add one or more places. Ark will suggest street maps and nearby routing files for each library size.</p>
      <form class="row"><input type="search" required autocomplete="off" minlength="2" aria-label="US ZIP code or town" placeholder="US ZIP code or town, e.g. 02139 or Boulder, CO">
        <button class="btn">Find</button></form>
      <div id="place-results" aria-live="polite"></div>
      <div id="place-list" class="row wrap" aria-live="polite"></div>
      <p class="small muted">Search works offline. Choices stay in this profile on this device. Approximate locations from GeoNames and Natural Earth.</p>
      <div class="row wrap"><button class="btn primary" id="build-presets"></button>
        <button class="btn" id="skip-places">${initial ? "Skip this step" : "Cancel"}</button>
        ${initial ? `<a class="btn" href="#/manage?setup=storage">${ic("arrow-left", "sm")}Back</a>` : ""}</div>
    </section>`;
  const input = $(".preset-setup input"), results = $("#place-results"), list = $("#place-list");
  function draw() {
    list.innerHTML = places.map((p, i) => `<button class="chip" data-drop="${i}" aria-label="Remove ${esc(p.name)}">${esc(p.name)} ${ic("x", "xs")}</button>`).join("");
    $("#build-presets").disabled = !places.length && (initial || !state.presetPlaces.length);
    $("#build-presets").innerHTML = (initial ? "Continue" : places.length ? "Show presets" : "Use default presets") + " " + ic("arrow-right", "sm");
  }
  list.onclick = e => {
    const b = e.target.closest("[data-drop]");
    if (b) { places.splice(+b.dataset.drop, 1); draw(); input.focus(); }
  };
  liveSearch(input, results, findPresetPlaces, (matches, q, live) => {
    function add(p) {
      if (!places.some(v => v.lat === p.lat && v.lon === p.lon)) places.push(p);
      else toast("Already added");
      input.value = results.textContent = "";
      draw();
      input.focus();
    }
    if (!live && matches.length === 1) return add(matches[0]);
    results.innerHTML = matches.map((p, i) => `<button data-place="${i}">${ic("pin-plus", "sm")}${esc(p.name)}</button>`).join("") ||
      (/^\d{1,4}$/.test(q) ? "Enter all five ZIP digits." : "No match. Try a US ZIP code, a town with its state abbreviation or a nearby city.");
    results.onclick = e => {
      const b = e.target.closest("[data-place]");
      if (b) add(matches[+b.dataset.place]);
    };
  });
  $("#build-presets").onclick = () => {
    if (input.value.trim()) {
      input.form.requestSubmit();
      return;
    }
    profileLocal.setItem("ark.presetPlaces", JSON.stringify(places));
    if (initial) location.hash = "#/manage?setup=preset";
    else render();
  };
  $("#skip-places").onclick = () => {
    if (initial) {
      profileLocal.removeItem("ark.presetPlaces");
      location.hash = "#/manage?setup=preset";
    } else render();
  };
  draw();
  input.focus();
}

const presetBytes = files => files.reduce((n, f) => n + f.size, 0);

// Use the same circles and file boundaries as Offline map coverage. Always
// shrink all circles together so one town can't consume the others' budget.
function contentPreset(p, catalog, places, tiles) {
  const byId = new Map(catalog.items.map(i => [i.id, i]));
  const tools = catalog.bundledRuntime ? 0 : presetBytes(catalog.items.filter(i => i.required));
  const radius = { pocket: 25, standard: 150, complete: 500 }[p.id];
  const local = places.length && radius;
  let items = new Set(p.items);
  const streets = ["maps-usa", "maps-north-america", "maps-world"];
  if (local) {
    const us = places.some(p => p.country === "US");
    const world = places.some(p => !["US", "Canada", "Mexico"].includes(p.country));
    const north = places.some(p => p.country !== "US") || p.id === "complete";
    const street = world ? "maps-world" : north ? "maps-north-america" : "maps-usa";
    for (const id of items) {
      if (streets.includes(id) || (!us && (id.startsWith("places-") || id === "terrain-us"))) items.delete(id);
    }
    if (byId.has(street) && byId.get(street).size < p.budget) items.add(street);
    else if (us && byId.has("maps-usa")) items.add("maps-usa");
  }
  const covered = new Set([...items].flatMap(id => byId.get(id)?.covers || []));
  items = [...items].filter(id => !covered.has(id) && byId.has(id));
  let bytes = tools + presetBytes(items.map(id => byId.get(id)));
  const circles = km => places.map(({ name, lat, lon }) => ({ name, type: "circle", points: [[lat, lon]], km, layers: Object.keys(coverageLayer) }));
  const minimum = local ? presetBytes(coverageTiles(circles(5), tiles)) : 0;
  const omitted = [];
  // Live Kiwix sizes can grow. Leave core references and local maps in place.
  const optional = ["gutenberg-ps", "gutenberg-pr", "gutenberg-q", "llm-xl", "gutenberg-r", "gutenberg-s",
    "energypedia", "qa-home", "lowtech-magazine", "qa-security", "ready-gov", "appropedia", "qa-repair"];
  // If even the smallest circles cannot fit, don't cut books to make room for nothing.
  const available = p.budget - bytes + presetBytes(items.filter(id => optional.includes(id)).map(id => byId.get(id)));
  const reserve = minimum <= available ? minimum : 0;
  for (const id of optional) {
    if (!radius || bytes + reserve <= p.budget) break;
    if (!items.includes(id)) continue;
    items.splice(items.indexOf(id), 1);
    bytes -= byId.get(id).size;
    omitted.push(byId.get(id).title);
  }
  const street = byId.get(items.find(id => streets.includes(id)));
  let zones = [], files = [];
  if (local) {
    for (const km of [500, 150, 25, 5]) {
      if (km > radius) continue;
      const areas = circles(km);
      const nearby = coverageTiles(areas, tiles);
      if (bytes + presetBytes(nearby) <= p.budget) {
        zones = areas;
        files = nearby;
        break;
      }
    }
  }
  const tileBytes = presetBytes(files);
  return { ...p, items, bytes: bytes + tileBytes, tileBytes, street, omitted, zones, files };
}

// Only a plan explicitly chosen with a catalog preset participates in
// Download. Standalone coverage drafts keep their independent install action.
function saveCoverageDraft(draft) {
  state.geographicDraft = draft && JSON.stringify(draft);
  if (draft?.catalogTiles) profileLocal.setItem("ark.presetCoverage", state.geographicDraft);
  else profileLocal.removeItem("ark.presetCoverage");
}
function presetCoverage(p) {
  return {
    zones: p.zones, selected: 0, example: false, budget: null, preset: "", planFile: null,
    plan: { large: 500, small: 25, scopes: Object.fromEntries(p.files.map(t => [t.layer, "custom"])) },
    catalogTiles: p.files.map(t => t.id),
  };
}
function selectedCoverage() {
  const draft = JSON.parse(state.geographicDraft || "null");
  const ids = new Set(draft?.catalogTiles);
  const active = new Set(state.coverageData?.active?.map(t => t.id));
  const files = (state.coverageData?.tiles || []).filter(t => ids.has(t.id) && !active.has(t.id));
  const missing = files.length + [...ids].filter(id => active.has(id)).length < ids.size;
  return { draft, ids, active, files, missing };
}
