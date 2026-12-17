"use strict";

function weatherRadio(params) {
  params.set("kind", "weather");
  params.set("same", "1");
  return radio(params);
}

function mountRadioWeather(panel, data, params, onAreaChange, onStation) {
  const { states, stations } = data;
  const areas = data.areas.sort((a, b) => a.name.localeCompare(b.name) || a.state.localeCompare(b.state) || a.code.localeCompare(b.code));
  const byCode = new Map(areas.map(a => [a.code, a]));
  const jurisdictions = Object.keys(states).sort((a, b) => states[a].localeCompare(states[b]));
  const date = new Date(data.sourceDate + "T12:00:00").toLocaleDateString(undefined, { year: "numeric", month: "long", day: "numeric" });
  const areaLabel = a => `${a.name}, ${a.state} · ${a.code}`;
  const option = (value, label) => `<option value="${esc(value)}">${esc(label)}</option>`;
  const normalize = value => value.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "").replace(/['’]/g, "").replace(/[^\p{L}\d]+/gu, " ").trim();
  const searchable = areas.map(a => {
    const names = [normalize(a.name), normalize(a.alias || "")];
    return {
      area: a,
      names,
      words: [...names, a.state.toLowerCase(), normalize(states[a.state])].join(" ").split(/ +/),
      codes: [a.code, ...(a.listings || []).map(l => l.partial).filter(Boolean)],
      calls: (a.listings || []).map(l => l.callsign.toLowerCase()),
    };
  });

  panel.innerHTML = `<summary id="nwr-summary" class="nwr-controls">NOAA weather alerts and SAME codes</summary>
    <div class="nwr-controls">
      <div id="nwr-matches" hidden></div>
      <div class="nwr-selectors">
        <label class="fld">State or territory<select id="nwr-state">${option("", "Choose a state or territory")}${jurisdictions.map(st => option(st, states[st])).join("")}</select></label>
        <label class="fld">County or equivalent area<select id="nwr-area" disabled>${option("", "Choose an area")}</select></label>
      </div>
    </div>
    <div id="nwr-result"></div>
    <details class="nwr-controls nwr-help">
      <summary>Set up and test your radio</summary>
      <ol>
        <li>Choose a transmitter listed for your area and tune to its frequency. A closer or stronger station may carry warnings for a different area.</li>
        <li>Enter all six digits of the SAME code, including leading zeros, and put the radio in alert mode. If the listing shows partial-area codes, contact your local National Weather Service office to confirm which code to use for your address.</li>
        <li>Test the radio where you’ll keep it, including on backup power. Listen for a clear broadcast and check that your receiver recognizes the local station’s routine weekly test. Ask your local NWS office about the test schedule if needed.</li>
      </ol>
      <p class="muted small">Source: NOAA’s National Weather Service. Station data dated ${esc(date)}. Reception varies by location and terrain. Ark does not receive alerts or show live station status.</p>
    </details>`;

  const matches = $("#nwr-matches"), stateSelect = $("#nwr-state"), areaSelect = $("#nwr-area"), result = $("#nwr-result"), summary = $("#nwr-summary");
  let selected = byCode.get(params.get("area"));
  const selectState = st => {
    stateSelect.value = st;
    areaSelect.disabled = !stateSelect.value;
    areaSelect.innerHTML = option("", "Choose an area") + areas.filter(a => a.state === stateSelect.value)
      .map(a => option(a.code, `${a.name} · ${a.code}`)).join("");
  };
  const stationList = (list, partial) => `<ul class="nwr-stations">${list.map(l => {
    const s = stations[l.callsign];
    return `<li>${partial ? `<b class="nwr-digits">${esc(l.partial)}</b> · ` : ""}<b>${esc(s.name)}</b>, ${esc(s.state)} · <button type="button" class="linkish nwr-controls" data-call="${esc(l.callsign)}">${esc(l.callsign)}</button><span class="nwr-print-only">${esc(l.callsign)}</span> · <b class="nwr-digits">${esc(s.frequency)} MHz</b>${l.note ? `<div class="small">Coverage note: ${esc(l.note)}</div>` : ""}</li>`;
  }).join("")}</ul>`;
  const drawArea = a => {
    if (!a) {
      result.replaceChildren();
      return;
    }
    const whole = (a.listings || []).filter(l => !l.partial);
    const partial = (a.listings || []).filter(l => l.partial);
    let coverage = "";
    if (a.noCoverage) {
      coverage = '<p class="notice warn">No listed coverage. NWS explicitly lists this area as having no NOAA Weather Radio coverage.</p>';
    } else if (whole.length) {
      coverage = `<h3>Transmitters listed for the area code</h3>${stationList(whole, false)}`;
    } else if (partial.length) {
      coverage = '<p class="notice warn">NWS lists transmitters here under partial-area codes only. Check with your local NWS office before programming the radio.</p>';
    } else {
      coverage = '<p class="notice warn">Coverage data is missing. The NWS SAME list includes this code, but the station directory has no coverage entry for it. Check with your local NWS office.</p>';
    }
    result.innerHTML = `<section class="card nwr-selection" aria-labelledby="nwr-selected">
      <div class="row"><h2 id="nwr-selected" tabindex="-1">${esc(a.name)}, ${esc(states[a.state])}</h2><span class="spacer"></span>
      <button id="nwr-print" type="button" class="btn small nwr-controls">Print area list</button></div>
      <div class="nwr-code"><span>Area SAME code</span><strong class="nwr-digits">${esc(a.code)}</strong></div>
      ${coverage}
      ${partial.length ? `<h3>Partial-area SAME codes</h3><p class="small">Use a partial code only after the local NWS office confirms which part of the area your location is in.</p>${stationList(partial, true)}` : ""}
      <p class="small muted nwr-source">NOAA National Weather Service · Station data dated ${esc(date)}. Test reception and alert mode at the location where you’ll use the radio.</p>
    </section>`;
    $("#nwr-print").onclick = () => {
      const native = window.webkit?.messageHandlers?.ark;
      if (native) native.postMessage("print");
      else window.print();
    };
  };
  const setArea = a => {
    selected = a;
    areaSelect.value = a?.code || "";
    drawArea(a);
  };

  stateSelect.onchange = () => {
    selectState(stateSelect.value);
    setArea();
    onAreaChange();
  };
  areaSelect.onchange = () => {
    setArea(byCode.get(areaSelect.value));
    onAreaChange(selected);
  };
  function search(text) {
    const value = normalize(text);
    matches.hidden = !value;
    summary.textContent = "NOAA weather alerts and SAME codes";
    if (!value) {
      matches.replaceChildren();
      return;
    }
    const words = value.replace(/\bcounty\b/g, " ").trim().split(/ +/).filter(Boolean);
    const numeric = /^\d+$/.test(value);
    const exactCall = !numeric && Object.hasOwn(stations, value.toUpperCase());
    const found = searchable.filter(({ words: tokens, codes, calls }) => numeric
      ? codes.some(code => code.startsWith(value))
      : exactCall ? calls.includes(value)
      : calls.some(call => call.startsWith(value)) || (words.length && words.every(word => tokens.some(token => token.startsWith(word)))));
    const locality = words.join(" ");
    if (!numeric && !exactCall) {
      found.sort((a, b) => Number(b.names.includes(locality)) - Number(a.names.includes(locality)));
    }
    const shown = exactCall ? found : found.slice(0, 12);
    if (found.length) summary.textContent += ` · ${found.length} matching ${found.length === 1 ? "area" : "areas"}`;
    matches.innerHTML = `<p class="small muted" role="status">${found.length
      ? esc(found.length > shown.length ? `Showing ${shown.length} of ${found.length} matches. Refine your search for more specific results.` : `${found.length} ${found.length === 1 ? "match" : "matches"}`)
      : "No matching areas in this snapshot."}</p>
      ${shown.length ? `<ul class="nwr-matches">${shown.map(({ area }) => `<li><button type="button" class="btn small" data-area="${esc(area.code)}">${esc(areaLabel(area))}</button></li>`).join("")}</ul>` : ""}`;
  }
  matches.onclick = e => {
    const a = byCode.get(e.target.closest("button[data-area]")?.dataset.area);
    if (!a) return;
    selectState(a.state);
    setArea(a);
    onAreaChange(a);
    $("#nwr-selected").focus();
  };
  result.onclick = e => {
    const call = e.target.closest("button[data-call]")?.dataset.call;
    if (call) onStation(call);
  };
  selectState(selected?.state || params.get("state") || "");
  setArea(selected);
  return {
    search, clearArea: () => setArea(),
    area: () => selected,
    state: () => stateSelect.value,
    codeListings(code) {
      if (!/^\d{6}$/.test(code)) return null;
      const area = byCode.get("0" + code.slice(1));
      if (!area) return null;
      const listings = area.listings || [];
      if (code === area.code) return listings;
      const partial = listings.filter(l => l.partial === code);
      return partial.length ? partial : null;
    },
  };
}
