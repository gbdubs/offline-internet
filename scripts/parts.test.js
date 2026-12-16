// Run offline with node --test scripts/parts.test.js.
"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const { families, sources, jobs } = require("../web/parts.json");
const { labels, records, length, match, size, next, diagram, normalize, searchTerms, findParts, sheetExamples,
  measurementKeys, dimensionLabel, related, shapes, includesFamily } = require("../web/parts.js");
const all = records(families);
const get = id => all.find(r => r.id === id);
const check = (key, value, tolerance = 0) => ({key, value, tolerance});
const hits = (family, ...tests) => all.filter(r => r.f.id === family && match(r,tests));
const search = (text,filter = "") => findParts(all,filter,searchTerms(text),[]).map(m => m.r.id);

test("rank names before descriptions and distinguish complete size markings", () => {
  for (const r of all) assert.equal(search(r.name)[0],r.id,r.name);
  assert.deepEqual(search("M10x1.2","thread"),[]);
  assert.deepEqual(search("M10 × 1.00","thread"),["m10x1"]);
  assert.deepEqual(search("M10","thread"),["m10x1-5","m10x1-25","m10x1"]);
  assert.deepEqual(search("M6x1.0","thread"),["m6x1"]);
  assert.deepEqual(search("W","bit"),["letter-w"]);
  assert.deepEqual(search("#3 drill bit","bit"),["number-3"]);
  assert.ok(includesFamily("nuts",get(search("nut")[0]).f));
  assert.deepEqual(search("BK 1012"),["bk1012"]);
  assert.deepEqual(search("HK 1012"),["hk1012"]);
  assert.deepEqual(search("1/4 wide"),["inchwasher-1-4-wide"]);
  assert.equal(search("1/16 oring").length,25);
  assert.deepEqual(search("[.*"),[]);
});

test("printed bike markings require an exact seat and accept each listed width", () => {
  assert.deepEqual(search("28-622","tube"),["tube-15","tube-17"]);
  assert.deepEqual(search("47-622","tube"),["tube-17","tube-19-622"]);
  assert.deepEqual(search("47-571","tube"),["tube-12-571"]);
  assert.deepEqual(search("32-597","tube"),["tube-12-597"]);
  assert.deepEqual(hits("tube",check("tread",40),check("seat",630,5)),[]);
  assert.deepEqual(hits("tire",check("tread",40),check("seat",630,5)),[]);
});

test("nut pitch identifies mating threads independently of wrench size", () => {
  for (const r of all.filter(r => includesFamily("nuts",r.f))) {
    assert.ok(r.mm.pitch,r.id);
    assert.ok(!r.mm.span,r.id);
  }
  assert.deepEqual(hits("hexnut",check("mateDiameter",6.35),check("pitch",1.27)),[get("hexnut-1-4-20")]);
  assert.equal(size(get("capnut-m6-1"),"pitch","mm"),"1 mm");
  assert.match(next([get("inch-1-4-20"),get("hexnut-1-4-28")]),/Different thread pitches/);
});

test("plug spans, shell corners and cell chemistry distinguish electrical parts", () => {
  assert.deepEqual(hits("pins",check("pinSpan",1.25)),[get("jst-gh-2")]);
  assert.deepEqual(hits("pins",check("pinSpan",2),check("spacing",2)),[get("ph")]);
  assert.match(next(hits("usb-plug",check("shellWidth",6.85),check("shellHeight",1.8))),/beveled corners/);
  assert.match(next(hits("button-cell",check("od",11.6),check("cellHeight",5.4))),/silver oxide.*alkaline/);
});

test("approximate source dimensions remain approximate across unit changes", () => {
  const tube = get("pex-b-1-2");
  assert.equal(match(tube,[check("inner",length("0.475","in"))]).status,"Approximate value");
  assert.equal(size(tube,"inner","mm"),"≈ 12.065 mm");
  assert.equal(size(tube,"inner","in"),"≈ 0.475 in");
  assert.equal(match(tube,[check("od",length("0.625","in"))]).status,"Exact value");
});

test("family and record identity, citations and source dimensions", () => {
  const ids = new Set(["material","part"]);
  const used = new Set();
  for (const item of [...families,...all]) {
    assert.match(item.id, /^[a-z0-9-]+$/);
    assert.ok(!ids.has(item.id), item.id);
    ids.add(item.id);
    assert.ok(item.name && item.aliases, item.id);
    for (const k of item.sources || []) {
      assert.ok(sources[k]?.title, k);
      assert.equal(new URL(sources[k].url).protocol, "https:");
      used.add(k);
    }
    if (!item.f) {
      assert.ok(item.records.length && ["part","material"].includes(item.kind));
      for (const r of item.records) assert.ok(item.sources.length || r.sources?.length, r.id);
      for (const k of ["features","measure","uses","lookalikes","limits"]) assert.ok(item[k], item.id+" "+k);
    } else if (item.f.kind === "material") {
      for (const k of ["properties","environment","join","tradeoff"]) assert.ok(item[k], item.id+" "+k);
      assert.deepEqual(item.mm,{});
    } else {
      assert.ok(["mm","in"].includes(item.unit) && Object.keys(item.dims).length);
      for (const [key, values] of Object.entries(item.mm)) {
        assert.ok(Object.hasOwn(labels,key), key);
        assert.ok(values.length === 1 || values.length === 2 && values[0] < values[1]);
        assert.ok(values.every(n => Number.isFinite(n) && n > 0), item.id);
      }
      if (item.mm.inner) assert.ok(item.mm.inner[0] < item.mm.od[0], item.id);
      if (item.tpi) assert.ok(Number.isFinite(item.tpi) && item.tpi > 0 && item.unit === "in");
    }
  }
  assert.equal(used.size,Object.keys(sources).length);
});

test("original drawings have geometry, a readable title and a text equivalent", () => {
  global.esc = s => String(s).replaceAll("&","&amp;").replaceAll("<","&lt;").replaceAll('"',"&quot;");
  try {
    for (const r of all) {
      const svg = diagram(r);
      assert.match(svg,/role="img" aria-label="[^"]+original schematic/);
      assert.ok(svg.includes("<title>"+esc(r.name)));
      assert.match(svg,/<path /);
      assert.match(svg,/<text /);
      assert.doesNotMatch(svg,/undefined|NaN|Infinity|<image/);
      for (const k in r.mm) assert.ok(svg.includes(dimensionLabel(r,k)+" "+size(r,k,r.unit)));
    }
    assert.ok(diagram({...get("m6x1"),name:'"<bad>'}).includes("&quot;&lt;bad"));
  } finally { delete global.esc; }
});

test("screw ambiguity, inclusive tolerance and ten-gap check", () => {
  const diameter = check("od",6.15,.2);
  const choices = hits("thread",diameter);
  assert.deepEqual(choices.map(r=>r.id),["m6x1","m6x0-75","inch-1-4-20","inch-1-4-28"]);
  assert.match(next(choices,["od"]),/10 mm.*7.5 mm.*12.7 mm/);
  assert.equal(match(get("inch-1-4-20"),[diameter]).status,"Within tolerance");
  assert.equal(match(get("inch-1-4-20"),[check("od",6.15,.199)]),null);
  assert.deepEqual(hits("thread",diameter,check("span",10,.2)),[get("m6x1")]);
  assert.deepEqual(hits("thread",diameter,check("span",12.7,.2)),[get("inch-1-4-20")]);
  assert.deepEqual(hits("thread",diameter,check("span",7.5,.2)),[get("m6x0-75")]);
  assert.deepEqual(hits("thread",check("od",3),check("span",5)),[get("m3x0-5")]);
  assert.deepEqual(hits("thread",check("od",.138*25.4)),[get("inch-6-32")]);
  assert.equal(size(get("inch-1-4-20"),"pitch","mm"),"1.27 mm");
  assert.equal(size(get("m6x1"),"od","in"),"≈ 0.23622 in");
  assert.equal(normalize("M6 × 1"),"m6x1");
});

test("markings, ranges and unavailable measurements", () => {
  assert.deepEqual(hits("tire",check("seat",622),check("tread",37)),[get("tire-37-622")]);
  assert.equal(hits("tube",check("seat",622),check("tread",28)).length,2);
  assert.equal(match(get("tube-17"),[check("tread",37)]).status,"In listed range");
  assert.deepEqual(hits("tube",check("seat",560)),[]);
  assert.equal(match(get("pvc-1-2"),[check("od",21.336)]).status,"Exact value");
  assert.deepEqual(hits("pipe",check("od",12.7)),[]);
  assert.equal(match(get("coupling-1-2"),[check("lip",length(".852","in"))]).status,"In listed range");
  assert.equal(size(get("ring-010"),"od","in"),"0.379 in");
  assert.deepEqual(hits("bearing",check("pitch",1,100)),[]);
  assert.deepEqual(hits("thread",check("od",999)),[]);
});

test("plain shape filters cover every part family and separate overlapping measurements", () => {
  assert.deepEqual(Object.values(shapes).flatMap(s => s.families).sort(),
    families.filter(f => f.kind === "part").map(f => f.id).sort());
  const discs = all.filter(r => includesFamily("discs",r.f) && match(r,[check("inner",6,.1)]));
  assert.match(next(discs),/O-ring.*bearing/);
  assert.equal(includesFamily("sockets",get("cts-1-2").f),true);
  assert.equal(includesFamily("sockets",get("dc-55").f),false);
});

test("guided comparisons have distinct pairs and cited alternatives in every material family", () => {
  const pairs = new Set();
  for (const j of jobs) {
    assert.ok(j.title && j.advice && j.items.length === 2);
    const [a,b] = j.items.map(get);
    assert.ok(a && b && a !== b && a.f.kind === b.f.kind,j.title);
    const key = [...j.items].sort().join(",");
    assert.ok(!pairs.has(key),key);
    pairs.add(key);
  }
  for (const r of all) {
    const peers = related(r,all);
    assert.ok(!peers.includes(r));
    if (r.f.kind === "material") {
      assert.ok(peers.length > 0,r.id);
      assert.ok(jobs.some(j => j.items.some(id => get(id).f === r.f)),r.f.id);
    }
    assert.deepEqual(measurementKeys(r).sort(),Object.keys(r.mm).sort(),r.id);
  }
});

test("tube choices require the stated width and exact seat together", () => {
  const links = id => related(get(id),all).map(r => r.id);
  assert.deepEqual(links("tire-37-622"),["tube-17"]);
  assert.deepEqual(links("tire-47-559"),["tube-12-559","tube-13-559"]);
  assert.deepEqual(links("tire-40-559"),["tube-13-559"]);
  assert.deepEqual(links("tire-40-584"),["tube-12-584"]);
  assert.deepEqual(links("tire-50-622"),["tube-19-622"]);
  assert.deepEqual(links("tire-25-540"),[]);
  assert.deepEqual(links("tire-35-406"),["tube-6-406"]);
  assert.deepEqual(links("tire-47-406"),["tube-7-406"]);
  assert.deepEqual(hits("tube",check("seat",428),check("tread",47)),[]);
  assert.deepEqual(links("tube-12-590"),["tire-37-590","tire-42-590"]);
  assert.deepEqual(hits("tube",check("seat",630),check("tread",28)),[]);
});

test("lookalikes differ in cord section, bore, pipe system or center size", () => {
  assert.deepEqual(measurementKeys(get("ring-010")).slice(0,2),["inner","cord"]);
  const rings = hits("ring",check("inner",6,.1));
  assert.deepEqual(rings.map(r=>r.id),["ring-010","ring-108","ring-202"]);
  assert.match(next(rings,["inner"],"in"),/0.07 in.*0.103 in.*0.139 in/);
  assert.equal(size(get("ring-108"),"od","in"),"0.443 in");
  assert.deepEqual(hits("bearing",check("od",32),check("width",9)),[get("bearing-6002-c")]);
  assert.deepEqual(related(get("bearing-6201-c"),all).map(r => r.mm.od[0]),[21,24,28,37]);
  assert.deepEqual(hits("cts",check("od",.625*25.4)),[get("cts-1-2")]);
  assert.deepEqual(hits("coupling",check("od",.625*25.4)),[]);
  assert.match(next([get("coupling-1-2"),get("cts-1-2")]),/mating pipe/i);
  assert.deepEqual(hits("barrel",check("od",5.5),check("inner",2.5)),[get("dc-55-25")]);
  assert.match(next(hits("barrel",check("od",5.5)),["od"]),/2.1 mm or 2.5 mm/);
});

test("lengths and tolerances convert without changing source dimensions", () => {
  for (const n of [""," ","NaN","Infinity","-1","0","1/0","1/2/3","6mm","2e5"]) assert.equal(length(n,"mm"),null);
  assert.equal(length("0","mm",true),0);
  assert.equal(length("-1","mm",true),null);
  assert.equal(length("1/4","in"),6.35);
  for (const r of all) for (const [k, range] of Object.entries(r.mm)) for (const n of range) {
    const inches = length(String(n/25.4),"in");
    assert.ok(match(r,[check(k,inches)]),r.id);
  }
});

test("sheet examples resolve and calibration span uses physical print units", () => {
  const js = fs.readFileSync(require.resolve("../web/parts.js"),"utf8");
  const css = fs.readFileSync(require.resolve("../web/parts.css"),"utf8");
  for (const id of sheetExamples) assert.ok(get(id),id);
  assert.match(js,/viewBox="0 0 104 10".*M2 5h100M102/);
  assert.match(css,/@media print[^]*\.pt-bar \{ width: 104mm; max-width: none; height: 10mm;/);
});

test("selected drawing dimensions in millimeters across the catalog", () => {
  const examples = [
    ["capnut-m6-1","nutHeight",12], ["hexnut-10-32","mateDiameter",4.826],
    ["woodround-8","od",4.2], ["socketcap-1-4-20","keySize",4.7625],
    ["lowcap-m6","maxRise",4], ["buttoncap-m5","maxHead",9.5],
    ["cupset-m6","keySize",3], ["shoulderbolt-m6","od",6],
    ["panab-st4-2","pitch",1.4], ["blindrivet-ad44","bodyLength",9.525],
    ["cu-l-1-2","wallThickness",1.016], ["cu-m-1-2","inner",14.4526],
    ["pex-b-3-4","od",22.225], ["vinyl-0406","inner",6.35],
    ["braid-mm19","od",26], ["maf-r-6-4","smallTubeOD",6.35],
    ["maf-s-4","od",8.636], ["cts-1-1-2","lip",41.656],
    ["pvc-bush-131","largePipeOD",33.401], ["pvc-mpt-3-4","bodyLength",41.275],
    ["drain-santee-2","runStops",93.6625], ["drain-wye-3","runStops",168.275],
    ["awg-36","od",0.127], ["awg-22","od",0.644],
    ["jst-gh-4","pinSpan",3.75], ["tsw-6","pinSpan",12.7],
    ["tmm-dual-8","pinSpan",14], ["dc-pp3-002d","inner",1.35],
    ["usb-c","shellWidth",8.25], ["cr2025","cellHeight",2.5],
    ["lr44","od",11.6], ["fuse-agc","overallLength",31.75],
    ["tab-187-20","tabThickness",0.508],
    ["ring-400","od",48.26], ["letter-f","od",6.5278],
    ["bk1212","rollerEnvelope",12], ["thrust-51202","stackHeight",12],
    ["bearing-6204-c","width",14], ["inch-1-2-13","span",254/13]
  ];
  for (const [id,key,value] of examples) {
    assert.equal(match(get(id),[check(key,value)])?.status,"Exact value",id);
  }
});

test("surface measurements and secondary checks depend on the family", () => {
  assert.deepEqual(measurementKeys(get("socketcap-1-4-20")).slice(0,2),["od","keySize"]);
  assert.deepEqual(measurementKeys(get("pvc-mpt-1")).slice(0,2),["lip","bodyLength"]);
  assert.equal(size(get("pvc-mpt-1"),"pitch","mm"),"≈ 2.2087 mm");
  assert.match(next(hits("pvc-mpt",check("od",30,15))),/pitch gauge/);
  assert.equal(match(get("pvc-2"),[check("lip",length("2.380","in"))]).status,"In listed range");
  assert.equal(match(get("pvc-2"),[check("lip",length("2.393","in"))]),null);
  assert.ok(match(get("coupling-2"),[check("lip",length("2.393","in"))]));
  assert.equal(dimensionLabel(get("maf-r-6-4"),"od"),"Larger tube OD");
  const cups = hits("needle", check("od",14), check("width",12));
  assert.deepEqual(cups.map(r=>r.id),["hk1012","bk1012"]);
  assert.match(next(cups),/back/);
  assert.deepEqual(hits("bit",check("od",5,.03)).map(r=>r.id),["number-9","bit-5"]);
  assert.deepEqual(hits("usb-plug",check("shellWidth",8.25)),[get("usb-c")]);
});

test("all interval endpoints match inclusively and pin spans are whole gaps", () => {
  for (const r of all) {
    for (const [key,values] of Object.entries(r.mm)) {
      if (values.length !== 2) continue;
      const [lo,hi] = values;
      for (const v of [lo,hi]) assert.equal(match(r,[check(key,v)]).status,"In listed range",r.id);
      for (const v of [lo-.1,hi+.1]) {
        assert.equal(match(r,[check(key,v,.1)]).status,"Within tolerance",r.id);
        assert.equal(match(r,[check(key,v,.09)]),null,r.id);
      }
    }
    if (r.mm.pinSpan) {
      const gaps = r.mm.pinSpan[0]/r.mm.spacing[0];
      assert.ok(gaps >= 1 && Math.abs(gaps-Math.round(gaps)) < 1e-9,r.id);
    }
  }
});

test("shaft bore spans the narrower washer and level sealant sits over backing", () => {
  global.esc = String;
  try {
    for (const r of hits("thrust")) {
      const svg = diagram(r);
      assert.match(svg,/M95 26h50[^>]+><text [^>]+>Shaft bore</);
      assert.match(svg,/M35 34H95V46H35ZM145 34H205V46H145Z/);
      assert.match(svg,/M35 76H91V88H35ZM149 76H205V88H149Z/);
    }
    const joint = diagram(get("level-joint"));
    assert.match(joint,/M98 34H142/);
    assert.match(joint,/<circle cx="120" cy="70" r="22"/);
    assert.match(joint,/>Level sealant over backer rod</);
  } finally { delete global.esc; }
});

test("plug drawings identify spacing-only views visually and by accessible name", () => {
  global.esc = String;
  try {
    for (const r of [...hits("pins"),...hits("crimp-shell")]) {
      const svg = diagram(r);
      assert.match(svg,/aria-label="[^"]*spacing only/);
      assert.match(svg,/<text [^>]+>Spacing only/);
      assert.ok(svg.includes(size(r,"spacing",r.unit)+"</text>"));
    }
  } finally { delete global.esc; }
});

test("battery profiles reflect diameter relative to length and disc thickness relative to diameter", () => {
  global.esc = String;
  try {
    for (const r of hits("round-cell")) {
      const [,width,height] = diagram(r).match(/<path d="M[\d.]+ [\d.]+h([\d.]+)v([\d.]+)H/);
      // The end terminals add eight drawing units to the can length.
      assert.ok(Math.abs(height/(+width+8) - r.mm.od[1]/r.mm.overallLength[1]) < 1e-9,r.id);
    }
    for (const r of [...hits("coin-cell"),...hits("button-cell")]) {
      const [,top,width,base] = diagram(r).match(/M110 ([\d.]+)h([\d.]+)v[^"]+ZM118 ([\d.]+)v3/);
      assert.ok(Math.abs((+base+3-top)/width - r.mm.cellHeight[0]/r.mm.od[0]) < 1e-9,r.id);
    }
  } finally { delete global.esc; }
});
