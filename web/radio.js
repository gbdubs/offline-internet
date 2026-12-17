"use strict";

const radioKinds = {
  am: "AM broadcast", fm: "FM broadcast", weather: "NOAA weather", emergency: "Emergency information",
  shortwave: "Shortwave", amateur: "Amateur repeater", scanner: "Public safety",
};
const radioCountries = { US: "United States", CA: "Canada", MX: "Mexico" };

function radioFrequency(hz) {
  const unit = hz < 30000000 ? "kHz" : "MHz";
  const scaled = hz / (unit === "kHz" ? 1000 : 1000000);
  return `${scaled.toFixed(unit === "MHz" ? 6 : 3).replace(/(\.\d*?[1-9])0+$|\.0+$/, "$1")} ${unit}`;
}

function radioWords(value) {
  return value.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "").match(/[\p{L}\d]+/gu) || [];
}

function radioSearch(query) {
  const frequency = /^(\d+(?:\.\d+)?|\.\d+)\s*(khz|mhz)?$/i.exec(query.trim());
  if (frequency) {
    const value = Number(frequency[1]), unit = frequency[2]?.toLowerCase();
    const hz = (unit === "mhz" ? [value * 1e6] : unit === "khz" ? [value * 1e3] : [value * 1e3, value * 1e6]).map(Math.round);
    return station => hz.includes(station.hz);
  }
  const words = radioWords(query);
  return station => words.every(word => station.words.some(token => token.startsWith(word)));
}

function radioPoint(lat, lon) {
  if ([lat, lon].some(value => value == null || String(value).trim() === "")) return null;
  const point = [Number(lat), Number(lon)];
  return point.every(Number.isFinite) && Math.abs(point[0]) <= 90 && Math.abs(point[1]) <= 180 ? point : null;
}

function radioTerrain(profile, band) {
  if (!profile?.points?.length) return "No installed elevation data covers this path.";
  if (!profile.covered) return "Installed elevation data covers only part of this path.";
  const { points, length, low, high } = profile;
  const height = m => usesMiles ? `${Math.round(m / 0.3048).toLocaleString()} ft` : `${Math.round(m).toLocaleString()} m`;
  const range = Math.max(high - low, 1);
  const line = points.map(([d, h], i) => `${i ? "L" : "M"}${(2 + 596 * d / Math.max(length, 1)).toFixed(1)} ${(114 - 106 * (h - low) / range).toFixed(1)}`).join("");
  const description = band === "am" || band === "shortwave"
    ? "AM and shortwave can also travel far beyond this path via the ionosphere, especially at night."
    : "Hills can obstruct reception. Antenna heights and other signal conditions also matter.";
  return `<div class="small"><b>Ground elevation</b> · ${esc(height(low))} to ${esc(height(high))}</div>
    <div class="prof-chart"><svg viewBox="0 0 600 120" preserveAspectRatio="none" role="img" aria-label="Ground elevation from listener to transmitter">
      <path class="prof-area" d="${esc(line)}L598 120L2 120Z"/><path class="prof-line" d="${esc(line)}" vector-effect="non-scaling-stroke"/>
    </svg></div><div class="radio-terrain-ends small muted"><span>Listener</span><span>Transmitter</span></div>
    <p class="small muted">${esc(description)}</p>`;
}

async function radio(params) {
  const live = onScreen();
  main.innerHTML = `<section class="radio-page">
    <h1 class="ttl radio-screen-only">${ic("radio", "lg")}Radio</h1>
    <div class="card radio-controls radio-screen-only">
      <label class="fld radio-query">Search radio<input type="search" id="radio-query" placeholder="Callsign, place, frequency or SAME code" autocomplete="off" spellcheck="false" value="${esc(params.get("q") || "")}"></label>
      <label class="fld">Kind<select id="radio-kind"><option value="">All kinds</option>${radioOptions(radioKinds)}</select></label>
      <label class="fld">Country<select id="radio-country"><option value="">All countries</option>${radioOptions(radioCountries)}</select></label>
      <label class="fld radio-sort">Sort by<select id="radio-sort">
        <option value="station">Station name</option>
        <option value="frequency">Frequency</option>
        <option value="distance">Distance</option>
      </select></label>
      <details class="radio-location">
        <summary id="radio-origin">Set listening location</summary>
        <form id="radio-origin-form" class="row">
          <label class="fld">Latitude<input name="lat" type="number" step="any" min="-90" max="90" required></label>
          <label class="fld">Longitude<input name="lon" type="number" step="any" min="-180" max="180" required></label>
          <button type="submit" class="btn">Set location</button>
          <button type="button" class="btn" id="radio-gps" hidden>Use my location</button>
          <button type="button" class="btn" id="radio-clear" hidden>Clear</button>
        </form>
        <p class="small muted" id="radio-location-status" role="status">Use decimal degrees to sort by distance and view terrain.</p>
      </details>
    </div>
    <details id="radio-weather" class="card radio-weather" hidden></details>
    <div class="radio-screen-only">
      <p class="small muted" id="radio-count" role="status">Loading stations…</p>
      <table id="radio-table" class="radio-table" aria-label="Radio stations" hidden>
        <thead><tr><th scope="col">Station</th><th scope="col" id="radio-frequency-heading">Frequency</th><th scope="col">Kind</th></tr></thead>
        <tbody id="radio-list"></tbody>
      </table>
      <button id="radio-more" type="button" class="btn" hidden>Show more stations</button>
      <details class="radio-sources"><summary>Directory sources and coverage</summary><div id="radio-sources"></div></details>
    </div>
  </section>`;

  const query = $("#radio-query"), kind = $("#radio-kind"), country = $("#radio-country"), list = $("#radio-list");
  const sortBy = $("#radio-sort"), frequencyHeading = $("#radio-frequency-heading");
  const count = $("#radio-count"), more = $("#radio-more"), form = $("#radio-origin-form"), table = $("#radio-table"), panel = $("#radio-weather");
  const gps = $("#radio-gps"), clear = $("#radio-clear"), originLabel = $("#radio-origin"), status = $("#radio-location-status");
  let origin = null, locationRun = 0, limit = 30, visible = [];
  const initialKind = params.get("kind") || params.get("band");
  kind.value = Object.hasOwn(radioKinds, initialKind) ? initialKind : "";
  country.value = Object.hasOwn(radioCountries, params.get("country")) ? params.get("country") : "";
  sortBy.value = params.get("sort") || "";
  let sortChoice = sortBy.value;
  sortBy.value = sortChoice || "station";

  const [data, noaa] = await Promise.all([api("/api/radio"), api("/api/weather-radio")]);
  if (!live()) return;
  const weatherStations = Object.entries(noaa.stations).map(([call, s]) => ({
    call, place: s.name, region: s.state, point: s.point,
    country: "US", band: "weather", hz: Math.round(Number(s.frequency) * 1e6), source: "noaa",
  }));
  data.sources.noaa = { name: "NOAA National Weather Service", url: "https://www.weather.gov/nwr/", coverage: `Weather stations and SAME coverage · ${noaa.sourceDate}` };
  const stations = [...data.stations, ...data.repeaters, ...weatherStations].map(s => {
    const formats = data.formats?.[`${s.country}/${s.call}/${s.hz}`] || [];
    const words = radioWords([s.call, s.name, s.place, s.region, s.country === "US" ? noaa.states[s.region] : "",
      radioCountries[s.country], radioKinds[s.band], ...formats].join(" "));
    return { ...s, formats, words };
  }).sort((a, b) => (a.call || a.name).localeCompare(b.call || b.name) || a.hz - b.hz);
  $("#radio-sources").innerHTML = `<p class="small muted">Listings are dated snapshots. Licenses and channel assignments do not confirm that a station is on air or that scanner traffic is receivable.</p><ul>${Object.values(data.sources).map(s =>
    `<li>${esc(s.coverage)} · <a href="${esc(s.url)}">${esc(s.name)}</a>${s.license ? ` · <a href="${esc(s.license)}">Data license</a>` : ""}</li>`).join("")}</ul>`;

  const weather = mountRadioWeather(panel, noaa, params, area => {
    if (area) {
      kind.value = "weather";
      query.value = "";
    }
    reset();
  }, call => {
    kind.value = "weather";
    query.value = call;
    reset();
    list.querySelector(".radio-station-name")?.focus();
  });
  if (weather.area()) {
    kind.value = "weather";
    if (country.value !== "US") country.value = "";
  }
  panel.open = Boolean(weather.area() || weather.state() || params.get("same") || kind.value === "weather");
  panel.ontoggle = remember;

  function draw() {
    const matches = radioSearch(query.value);
    const area = weather.area();
    const calls = area && new Set((area.listings || []).map(l => l.callsign));
    const codeListings = !panel.hidden && weather.codeListings(query.value.trim());
    const codeCalls = codeListings && new Set(codeListings.map(l => l.callsign));
    const filtered = stations.filter(s => (!kind.value || s.band === kind.value) && (!country.value || s.country === country.value)
      && (!calls || calls.has(s.call)) && (codeCalls ? s.band === "weather" && codeCalls.has(s.call) : matches(s)));
    const ranked = filtered.map(s => ({ s, km: origin && s.point ? haversineKm(origin, s.point) : null }));
    let order = "";
    if (sortBy.value === "frequency") {
      ranked.sort((a, b) => a.s.hz - b.s.hz);
      order = " · lowest frequency first";
    } else if (sortBy.value === "distance" && origin) {
      ranked.sort((a, b) => (a.km ?? Infinity) - (b.km ?? Infinity));
      order = " · nearest transmitters first";
    }
    if (sortBy.value === "frequency") frequencyHeading.setAttribute("aria-sort", "ascending");
    else frequencyHeading.removeAttribute("aria-sort");
    visible = ranked.slice(0, limit);
    count.textContent = ranked.length
      ? `${ranked.length.toLocaleString()} ${ranked.length === 1 ? "listing" : "listings"}${area ? ` · ${area.name}, ${area.state}` : ""}${order}`
      : area && !calls.size ? "No stations are listed for this SAME area." : "No stations match this search.";
    table.hidden = !visible.length;
    list.innerHTML = visible.map(({ s, km }, i) => {
      const place = [s.place, s.region, s.country].filter(Boolean).join(", ");
      const title = s.call || s.name, name = s.call && s.name ? s.name : "";
      const location = [place, km == null ? "" : `${s.approximate ? "About " : ""}${fmtDistance(km)} away`].filter(Boolean).join(" · ");
      return `<tr class="radio-station">
        <td><button type="button" class="radio-station-name" data-station="${i}" aria-expanded="false" aria-controls="radio-detail-${i}">
          ${ic("chevron", "sm")}<b>${esc(title)}</b></button>
          ${name ? `<span class="small muted"> ${esc(name)}</span>` : ""}${location ? `<span class="small muted radio-place">${esc(location)}</span>` : ""}</td>
        <td class="radio-frequency">${esc(radioFrequency(s.hz))}</td>
        <td><button type="button" class="btn small radio-kind" data-kind="${esc(s.band)}" aria-pressed="${kind.value === s.band}" title="Filter by ${esc(radioKinds[s.band])}">${esc(radioKinds[s.band])}</button>
          ${s.formats.length ? `<span class="small muted radio-format">${esc(s.formats.join(" · "))}</span>` : ""}</td>
      </tr><tr class="radio-detail-row" id="radio-detail-${i}" hidden><td class="radio-station-detail" colspan="3"></td></tr>`;
    }).join("");
    more.hidden = visible.length >= ranked.length;
  }

  function remember() {
    if (!live()) return;
    const search = new URLSearchParams();
    if (query.value.trim()) search.set("q", query.value.trim());
    if (kind.value) search.set("kind", kind.value);
    if (country.value) search.set("country", country.value);
    if (sortChoice) search.set("sort", sortChoice);
    if (!panel.hidden) {
      if (panel.open) search.set("same", "1");
      if (weather.state()) search.set("state", weather.state());
      if (weather.area()) search.set("area", weather.area().code);
    }
    history.replaceState(null, "", "#/radio" + (search.size ? "?" + search : ""));
  }

  function reset() {
    limit = 30;
    if (sortBy.value === "distance" && !origin) originLabel.parentElement.open = true;
    panel.hidden = Boolean(country.value && country.value !== "US" || kind.value && kind.value !== "weather");
    if (panel.hidden || kind.value !== "weather") weather.clearArea();
    if (!panel.hidden) {
      if (weather.codeListings(query.value.trim())) panel.open = true;
      weather.search(query.value);
    }
    remember();
    draw();
  }

  function setKind(value) {
    kind.value = value;
    if (value === "weather" && (!country.value || country.value === "US")) panel.open = true;
    reset();
  }

  function setOrigin(point) {
    origin = point;
    sortBy.value = sortChoice || (origin ? "distance" : "station");
    clear.hidden = !origin;
    originLabel.textContent = origin ? `Listening from ${fmtCoords({ lat: origin[0], lon: origin[1] })}` : "Set listening location";
    status.textContent = origin ? "Distances are measured in a straight line." : "Use decimal degrees to sort by distance and view terrain.";
    reset();
  }

  list.onclick = async e => {
    const filter = e.target.closest("button[data-kind]");
    if (filter) {
      setKind(kind.value === filter.dataset.kind ? "" : filter.dataset.kind);
      kind.focus();
      return;
    }
    const same = e.target.closest("[data-find-same]");
    if (same) {
      kind.value = "weather";
      query.value = same.dataset.findSame;
      panel.open = true;
      reset();
      $("#nwr-summary").focus();
      return;
    }
    const button = e.target.closest("button[data-station]");
    if (!button) return;
    const index = Number(button.dataset.station), row = document.getElementById(`radio-detail-${index}`);
    row.hidden = !row.hidden;
    button.setAttribute("aria-expanded", String(!row.hidden));
    const details = row.firstElementChild;
    if (row.hidden || details.hasChildNodes()) return;
    const { s, km } = visible[index];
    const source = data.sources[s.source];
    const mapLink = s.point ? `#/maps?${new URLSearchParams({ lat: s.point[0], lon: s.point[1], label: s.call || s.name })}` : "";
    details.innerHTML = `<p class="small"><a href="${esc(source.url)}">${esc(source.name)}</a>${s.approximate ? " · approximate transmitter location" : ""}</p>
      ${s.formats.length ? `<p class="small">Listed format via <a href="${esc(data.sources.formats.url)}">Radio Browser</a></p>` : ""}
      ${s.note ? `<p class="small">${esc(s.note)}</p>` : ""}
      ${mapLink ? `<a class="btn small" href="${esc(mapLink)}">View transmitter on map</a>` : ""}
      ${s.band === "weather" && s.country === "US" ? `<button class="btn small" type="button" data-find-same="${esc(s.call)}">Find SAME codes</button>` : ""}
      <div class="radio-terrain small muted"></div>`;
    const terrain = details.querySelector(".radio-terrain");
    if (!s.point || !origin || !km) {
      terrain.textContent = s.point && !origin ? "Set a listening location to see distance and terrain." : "";
      return;
    }
    terrain.textContent = "Checking installed elevation data…";
    try {
      const { profile } = await requestJSON("/api/terrain/profile", { path: [origin, s.point] });
      if (terrain.isConnected) terrain.innerHTML = radioTerrain(profile, s.band);
    } catch {
      if (terrain.isConnected) terrain.textContent = "Elevation profile unavailable.";
    }
  };

  form.onsubmit = e => {
    e.preventDefault();
    const point = radioPoint(form.elements.lat.value, form.elements.lon.value);
    if (!point) return;
    locationRun++;
    setOrigin(point);
  };
  clear.onclick = () => { locationRun++; form.reset(); setOrigin(null); };
  gps.hidden = !navigator.geolocation;
  gps.onclick = async () => {
    const run = ++locationRun;
    if (state.status.offline || await arkLinks.internetBlocked() || !live() || run !== locationRun) return;
    status.textContent = "Looking for your location…";
    navigator.geolocation.getCurrentPosition(({ coords }) => {
      if (!live() || run !== locationRun) return;
      const point = radioPoint(coords.latitude, coords.longitude);
      if (!point) return;
      form.elements.lat.value = point[0];
      form.elements.lon.value = point[1];
      setOrigin(point);
    }, () => {
      if (live() && run === locationRun) status.textContent = "Location unavailable. Enter latitude and longitude.";
    }, { timeout: 10000, maximumAge: 60000 });
  };
  query.oninput = country.onchange = reset;
  kind.onchange = () => setKind(kind.value);
  sortBy.onchange = () => {
    sortChoice = sortBy.value;
    reset();
  };
  more.onclick = () => {
    const firstNew = limit;
    limit += 30;
    draw();
    list.querySelector(`[data-station="${firstNew}"]`)?.focus();
  };
  reset();
}

function radioOptions(options) {
  return Object.entries(options).map(([id, name]) => `<option value="${esc(id)}">${esc(name)}</option>`).join("");
}
