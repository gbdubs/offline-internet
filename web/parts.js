// Parts & materials. Catalog dimensions stay in the source unit. Convert to
// millimeters once for matching, including the two ends of a listed range.
"use strict";

const parts = (() => {
  const labels = {
    od: "Outside diameter", inner: "Inside diameter", pitch: "Thread pitch", span: "Ten thread gaps",
    width: "Bearing width", cord: "Cord thickness", lip: "Socket opening",
    length: "Coupling length", reach: "Elbow center to face", tread: "Marked tire width",
    seat: "Bead seat diameter", spacing: "Pin spacing",
    acrossFlats: "Width across flats", nutHeight: "Nut height",
    mateDiameter: "Nominal screw diameter", keySize: "Hex key across flats",
    headDiameter: "Head diameter", maxHead: "Maximum head diameter",
    maxRise: "Maximum head height", shoulderDiameter: "Shoulder diameter",
    bodyLength: "Body length", gripRange: "Total sheet thickness",
    wallThickness: "Wall thickness", smallTubeOD: "Smaller tube OD",
    tubeOD: "Mating tube OD", largePipeOD: "Large end reference pipe OD",
    runStops: "Run between socket stops", centerStop: "Centerline to socket stop",
    pinSpan: "First to last pin centers", overallLength: "Overall length",
    cellHeight: "Cell thickness", shellWidth: "Plug shell width",
    shellHeight: "Plug shell height", tabWidth: "Blade width",
    tabThickness: "Blade thickness", rollerEnvelope: "Roller envelope",
    stackHeight: "Stack height"
  };
  const shapes = {
    shafts: { name:"Screw, bit or rivet", families:["thread","bit","woodround","socketcap","lowcap","buttoncap","flatcap","cupset","shoulderbolt","panmachine","hexmachine","panab","blindrivet"],
      help:"Look at the head, drive recess and tip. A twist drill has long spiral grooves. A blind rivet has a smooth sleeve and projecting stem." },
    nuts: { name:"Nut", families:["hexnut","jamnut","capnut","nylonnut"],
      help:"Look for flats around a threaded opening. Check for a closed dome or a plastic insert. Measure between opposite flats, then check the thread separately." },
    discs: { name:"Ring or disc", families:["washer","bearing","ring","inchwasher","coin-cell","button-cell","needle","thrust"],
      help:"A flat rim suggests a washer. A soft round cord suggests an O-ring. Moving rings or rollers suggest a bearing. Check solid discs for battery markings. Keep metal tools away from cell faces." },
    sockets: { name:"Pipe fitting", families:["pipe","elbow","coupling","cts","pvc-tee","pvc-mpt","pvc-fpt","pvc-bushing","pvc-union","pvc-cap","dwv-sweep","dwv-santee","dwv-wye"],
      help:"Count the mouths and look for bends, screw threads or internal stops. Measure inside a smooth lip or across the straight mating pipe. Check for IPS or CTS." },
    tubing: { name:"Tube or hose", families:["copper-tube","pex-tube","clear-tube","braided-hose","compression-union","compression-reducer","compression-sleeve"],
      help:"Check for a braid, colored printing or a compression nut. Measure the rigid tube outside and a flexible hose inside without squeezing it." },
    leads: { name:"Wire or plug", families:["barrel","pins","awg","pin-strip","crimp-shell","dual-header","usb-plug","quick-tab"],
      help:"Disconnect power first. Look for a hollow tip, rows of contacts or a metal shell. Count positions and check spacing between centers." },
    cylinders: { name:"Cell or fuse", families:["round-cell","glass-fuse"],
      help:"Read the markings first. A cylindrical cell has unlike terminals. A glass fuse has two metal caps. Use a nonconductive ruler on loose items." },
    wheels: { name:"Tire or tube", families:["tire","tube"],
      help:"Read the tire sidewall. In 37-622, 37 is the marked width and 622 is the bead seat diameter, both in mm." }
  };
  function includesFamily(filter,f) {
    return !filter || filter === f.kind || filter === f.id || !!shapes[filter]?.families.includes(f.id);
  }
  const factor = unit => unit === "in" ? 25.4 : 1;
  const round = n => Math.abs(n - +n.toFixed(6)) < 1e-10 ? +n.toFixed(6) : +n.toFixed(5);
  const normalize = s => s.toLowerCase().replace(/×/g, "x").replace(/[–−]/g, "-")
    .replace(/\s*x\s*(?=\d)/g, "x").replace(/(\d+)\.(\d+)\b/g, (_, n, fraction) =>
      n + ("." + fraction).replace(/0+$/, "").replace(/\.$/, ""));
  function records(families) {
    return families.flatMap(f => f.records.map(r => {
      const dims = { ...r.dims };
      if (r.tpi) dims.pitch = 1 / r.tpi;
      if (dims.pitch && !dims.mateDiameter) dims.span = 10 * dims.pitch;
      if (dims.cord) dims.od = dims.inner + 2 * dims.cord;
      const mm = {};
      for (const [k, v] of Object.entries(dims)) mm[k] = [v].flat().map(n => n * factor(r.unit));
      const name = normalize(r.name);
      const markings = name + " " + normalize(r.aliases);
      const words = markings + " " + normalize([f.name, f.aliases, f.features, r.features, r.properties, r.uses, r.environment, r.join, r.tradeoff].join(" "));
      return { ...r, f, mm, nameKey:name, markings, words };
    }));
  }

  // Keep partial word searches, but never consume part of a number as a size.
  // A single letter can be a complete drill marking.
  function searchTerms(text) {
    return normalize(text.trim()).split(/\s+/).filter(Boolean).map(word => {
      const literal = word.replace(/[.*+?^$()|[\]{}\\]/g, "\\$&");
      const whole = new RegExp("(?:^|\\s)" + literal + "(?:\\s|$)");
      const pattern = word.length === 1 && /[a-z]/.test(word) ? whole : new RegExp(
        (/^\d/.test(word) ? "(?:^|[^\\d./])" : "") + literal + (/\d$/.test(word) ? "(?!\\d|[./]\\d)" : ""));
      const tire = /^(\d{2,3})[-x](\d{3})$/.exec(word);
      return {word, whole, pattern, tire};
    });
  }
  function findParts(all, filter, terms, tests) {
    const query = terms.map(t => t.word).join(" ");
    const found = [];
    for (const r of all) {
      if (!includesFamily(filter,r.f)) continue;
      if (!terms.every(t => t.tire && r.mm.seat ? match(r,[
        {key:"tread",value:+t.tire[1],tolerance:0}, {key:"seat",value:+t.tire[2],tolerance:0}
      ]) : t.pattern.test(r.words))) continue;
      const hit = match(r,tests);
      if (!hit) continue;
      hit.rank = r.nameKey === query ? 0 : terms.every(t => t.whole.test(r.nameKey)) ? 1 :
        terms.every(t => t.whole.test(r.markings)) ? 2 : terms.every(t => t.pattern.test(r.markings)) ? 3 : 4;
      found.push(hit);
    }
    return found.sort((a,b) => a.distance-b.distance || a.rank-b.rank);
  }

  function length(text, unit, tolerance = false) {
    const s = text.trim();
    if (!/^(?:\d+\.?\d*|\.\d+|\d+\/\d+)$/.test(s)) return null;
    const [a, b = 1] = s.split("/");
    const n = +a / +b * factor(unit);
    return Number.isFinite(n) && (n > 0 || tolerance && n === 0) ? n : null;
  }
  function match(r, tests) {
    let status = "Exact value", distance = 0;
    for (const { key, value, tolerance } of tests) {
      const range = r.mm[key];
      if (!range) return null;
      const [lo, hi = lo] = range;
      const delta = Math.max(lo - value, value - hi, 0);
      // Allow only floating point noise at the inclusive boundaries.
      const epsilon = Number.EPSILON * 8 * Math.max(value, hi);
      if (delta > (key === "seat" ? 0 : tolerance) + epsilon) return null;
      if (delta > epsilon) { status = "Within tolerance"; distance += delta; }
      else if (lo !== hi && !distance) status = "In listed range";
    }
    if (tests.some(t => r.f.approximate?.includes(t.key)))
      status = distance ? "Within tolerance of approximate value" : "Approximate value";
    return { r, status: tests.length ? status : "", distance };
  }
  function size(r, key, unit) {
    const values = r.mm[key].map(n => n / factor(unit));
    const approximate = r.f.approximate?.includes(key) || values.some(n => Math.abs(n - round(n)) > 1e-10);
    return (approximate ? "≈ " : "") + values.map(round).join("–") + " " + unit;
  }
  function next(rows, used = [], unit = "mm") {
    if (rows.length < 2 || rows.some(r => r.f.kind === "material")) return "";
    if (rows.length === 2 && rows.some(r => r.mm.mateDiameter) && rows.every(r => r.mm.pitch)) {
      const [a,b] = rows;
      if (a.mm.pitch[0] !== b.mm.pitch[0])
        return "Different thread pitches (" + size(a,"pitch",unit) + " and " + size(b,"pitch",unit) +
          "). These threads cannot mate. Check the mating screw with a pitch gauge.";
      if (rows.some(r => r.f.id === "thread") &&
          (a.mm.mateDiameter || a.mm.od)[0] !== (b.mm.mateDiameter || b.mm.od)[0])
        return "The pitch agrees but the nominal diameters differ. These threads cannot mate.";
    }
    if (rows.every(r => r.id === "usb-micro-a" || r.id === "usb-micro-b"))
      return "Both shells have the same dimensions. Micro-A is rectangular. Micro-B has two beveled corners on one long side.";
    if (rows.every(r => r.id === "sr44sw" || r.id === "lr44"))
      return "These cells are the same size. Read the markings and check the required chemistry. SR44SW is silver oxide and LR44 is alkaline.";
    if (rows.some(r => r.f !== rows[0].f)) {
      for (const group of [shapes.discs,shapes.cylinders,shapes.nuts,shapes.tubing]) {
        if (rows.every(r => group.families.includes(r.f.id))) return group.help;
      }
    }
    if (rows.every(r => r.mm.lip) && new Set(rows.map(r => r.mm.length ? "coupling" : r.f.id)).size > 1)
      return shapes.sockets.help;
    if (rows.every(r => r.mm.rollerEnvelope) && rows.some(r => r.id.startsWith("hk")) && rows.some(r => r.id.startsWith("bk")))
      return "Check the back of the cup. HK is open and BK is closed. Then compare outside diameter and axial width.";
    if (rows.some(r => r.mm.pitch) && rows.some(r => !r.mm.pitch))
      return "Check the profile first. If there are threads, use a pitch gauge or measure the spacing between ridges.";
    if (rows.every(r => r.mm.cord) && !used.includes("cord") && new Set(rows.map(r => r.mm.cord[0])).size > 1)
      return "Measure one strand across its round section without squeezing it. Look for " +
        [...new Set(rows.map(r => size(r,"cord",unit)))].join(" or ") + ".";
    if (rows.every(r => r.mm.seat)) {
      if (new Set(rows.map(r => r.mm.seat[0])).size > 1) return "Read the number after the dash. The bead seat diameter must agree exactly, even if two inch names sound alike.";
      if (rows.every(r => r.f.id === "tube") && used.includes("tread"))
        return "Widths can overlap. Check the valve type and stem length on the packet against the rim.";
      if (rows.some(r => r.f.id === "tube") && rows.some(r => r.f.id === "tire"))
        return "Check the marked tire width against the tube packet for this seat. Confirm valve type and stem length separately.";
    }
    if (rows.every(r => r.mm.pinSpan) && !used.includes("pinSpan") && new Set(rows.map(r => r.mm.pinSpan[0])).size > 1)
      return "Count positions along one row. Measure between the first and last centers in that row, leaving out the two end margins.";
    if (rows.some(r => r.mm.mateDiameter) && rows.every(r => r.mm.pitch) && !used.includes("pitch") &&
        new Set(rows.map(r => r.mm.pitch[0])).size > 1)
      return "Check the pitch with a thread gauge or measure the mating screw. The same wrench size can fit different threads.";
    if (rows.every(r => r.mm.span) && !used.includes("pitch") && !used.includes("span") &&
        new Set(rows.map(r => r.mm.pitch[0])).size > 1) {
      const spans = [...new Set(rows.map(r => size(r, "span", unit)))];
      if (rows.some(r => r.mm.lip)) return "Check the tapered thread with a pitch gauge. Ten gaps may extend past the end of the fitting.";
      return "Measure from the first ridge to the eleventh (ten gaps)" +
        (spans.length <= 4 ? ". Look for " + spans.join(" or ") : " to check pitch") + ".";
    }
    const keys = measurementKeys(rows[0]);
    for (const k of keys) {
      if (used.includes(k) || !rows.every(r => r.mm[k])) continue;
      const sizes = [...new Set(rows.map(r => size(r, k, unit)))];
      if (sizes.length > 1) return "Check " + dimensionLabel(rows[0], k).toLowerCase() +
        (sizes.length <= 4 ? " next. Look for " + sizes.join(" or ") : " next") + ".";
    }
    if (rows.every(r => r.f.id === "bit")) return "Use a finer diameter measurement or read the shank marking.";
    if (rows.every(r => r.mm.mateDiameter)) return "Check the pitch of the mating screw. Nuts can share the same wrench size and height but have different threads.";
    return "Check the profile and markings against the maker’s specifications.";
  }

  function dimensionLabel(r,k) {
    if (k === "pitch" && r?.mm.mateDiameter) return "Mating thread pitch";
    if (k === "od" && r?.mm.lip) return "Mating pipe OD";
    if (k === "od" && r?.f.id === "compression-union") return "Mating tube OD";
    if (k === "od" && r?.f.id === "compression-reducer") return "Larger tube OD";
    if (k === "od" && r?.f.id === "shoulderbolt") return "Thread diameter";
    if (k === "bodyLength" && r?.f.id === "blindrivet") return "Length under head";
    if (k === "inner" && r?.f.id === "thrust") return "Shaft washer bore";
    if (k === "inner" && r?.f.id === "barrel") return "Nominal center size";
    if (k === "inner" && r?.f.id === "bearing") return "Inside diameter (bore)";
    return labels[k];
  }

  // Prefer measurements that can be taken on a loose part with ordinary tools.
  function measurementKeys(r) {
    if (!r) return Object.keys(labels);
    if (r.f.id === "thread") return ["od","span","pitch"];
    return Object.keys(r.mm);
  }

  function related(r, all) {
    if (r.mm.seat) {
      const other = r.f.id === "tire" ? "tube" : "tire";
      return all.filter(p => {
        if (p.f.id !== other || p.mm.seat[0] !== r.mm.seat[0]) return false;
        const [tire,tube] = other === "tube" ? [r,p] : [p,r];
        return match(tube,[{key:"tread",value:tire.mm.tread[0],tolerance:0}]);
      });
    }
    const peers = all.filter(p => p.f === r.f && p !== r);
    if (r.f.kind === "material") return peers;
    if (r.f.id === "bearing" || r.f.id === "thrust") return peers.filter(p => p.mm.inner[0] === r.mm.inner[0]);
    if (r.mm.lip) return all.filter(p => p !== r && p.mm.lip && p.mm.od[0] === r.mm.od[0]);
    const key = r.mm.pinSpan ? "pinSpan" : measurementKeys(r)[0];
    const difference = p => Math.abs(p.mm[key][0] - r.mm[key][0]);
    return peers.sort((a,b) => difference(a)-difference(b)).slice(0,3);
  }

  // Original sections and elevations. Numeric labels use catalog values.
  // Geometry is schematic so even very small clearances remain visible.
  function diagram(r, unit = r.unit) {
    const { id } = r.f;
    const path = d => `<path d="${esc(d)}"/>`;
    const circle = (x,y,a) => `<circle cx="${esc(x)}" cy="${esc(y)}" r="${esc(a)}"/>`;
    const text = (x,y,s) => `<text x="${esc(x)}" y="${esc(y)}">${esc(s)}</text>`;
    const repeat = (n, fn) => Array.from({length:n}, (_,i) => fn(i)).join("");
    const dim = (x,y,w,label) => `<g class="pt-dim">${path(`M${x} ${y}h${w}m-5 -3l5 3 -5 3M${x+5} ${y-3}l-5 3 5 3M${x} ${y-6}v12m${w} -12v12`)}${text(x+w/2,y-9,label)}</g>`;
    const heightDim = (x,y,h) => path(`M${x} ${y}h14m-14 ${h}h14m-7 0v-${h}m-3 3l3 -3 3 3m-6 ${h-6}l3 3 3 -3`);
    // Keep tire markings in mm even when showing inch equivalents below.
    const val = k => size(r,k,r.mm.seat ? "mm" : unit);
    let art, view = "original schematic";
    switch (id) {
      case "thread": {
        // Hold shaft height fixed and vary the spacing with pitch / diameter.
        const step = Math.min(14, 60 * r.mm.pitch[0] / r.mm.od[0]);
        const end = 55 + 10 * step;
        const tooth = step / 2;
        art = path("M24 30H47V90H24L18 84V36ZM24 42H47M24 78H47M47 42H55" +
          `l${tooth} 5 ${tooth} -5`.repeat(10) + "l8 7v22l-8 7" + `l-${tooth} -5 -${tooth} 5`.repeat(10) + "H47") +
          repeat(10,i => path(`M${55+i*step} 42l${tooth} 31`)) + dim(55,29,10*step,"10 gaps · "+val("span")) +
          path(`M55 34v6M${end} 34v6m8 2h16m-16 36h16m-5 -36v36m-3 -5l3 5 3 -5m-6 -26l3 -5 3 5`) + text(112,99,"Diameter · "+val("od"));
        break;
      }
      case "bit":
        art = path("M79 44H195L219 60 195 76H79ZM109 44V76") +
          repeat(3,i => path(`M${109+i*27} 44q22 7 23 32m-13 -32q22 7 23 32`)) +
          circle(54,60,22) + path("M32 60q16 -20 22 0t22 0M54 38v44") + dim(32,25,44,val("od")) + text(141,99,"Cutting lands");
        break;
      case "washer": case "ring": case "bearing": case "barrel": {
        const a = 36 * r.mm.inner[0] / r.mm.od[0];
        art = circle(65,55,36) + circle(65,55,a) + dim(65-a,55,2*a,"ID") + dim(29,112,72,val("od"));
        if (id === "ring") art += circle(143,60,14) + circle(193,60,14) + dim(129,34,28,val("cord")) + text(168,96,"Cord section");
        if (id === "washer") art += path("M127 52h26v12h-26ZM183 52h26v12h-26Z") + dim(153,42,30,val("inner")) + text(168,88,"Section");
        if (id === "bearing") art += circle(65,55,30) + circle(65,55,a+5) + path("M144 23h44v74h-44ZM144 32h44M144 88h44") + dim(144,60,44,val("width")) + text(166,80,"Width");
        if (id === "barrel") art += path("M126 37h42v8h48v30h-48v8h-42ZM168 45v30M216 53h-40v14h40") + text(170,24,"Center · "+val("inner"));
        break;
      }
      case "elbow":
        art = path("M46 105V85Q46 39 92 39H183V48H135V53H95Q60 53 60 85H55V105ZM90 105H81V85H76Q76 67 95 67H135V74H183V83H96Q90 83 90 89Z") +
          dim(68,25,115,val("reach")) + path("M68 32v11m115 -11v7") + text(159,105,"Center to face");
        break;
      case "coupling": case "cts":
        art = path("M42 37H198V48H126V55H114V48H42ZM42 90H198V79H126V72H114V79H42Z") +
          dim(42,27,156,val("length")) + text(120,68,"Pipe · "+val("od")) + text(120,111,"End to end");
        break;
      case "pipe":
        art = path("M22 26H115L136 36H217V46H132L111 37 22 35ZM22 94H115L136 84H217V74H132L111 83 22 85Z") +
          path("M22 35H10m12 50H10m5 -50v50m-3 -5l3 5 3 -5m-6 -40l3 -5 3 5M217 36h12m-12 48h12m-6 -48v48m-3 -5l3 5 3 -5m-6 -38l3 -5 3 5") +
          text(64,64,"Bell lip") + text(173,64,val("od")) + text(170,104,"Pipe OD");
        break;
      case "tire": case "tube":
        art = path("M48 87C-4 9 120 9 71 87L65 83C100 18 13 18 54 83ZM41 82v15h38V82") +
          dim(31,23,56,val("tread")) + circle(171,60,42) + circle(171,60,32) + dim(139,64,64,val("seat")) + text(171,82,"Seat");
        if (id === "tube") art += circle(59,59,17) + path("M56 76v34h6V76");
        break;
      case "pins":
        view += ", spacing only";
        art = path("M57 36h126v56H57ZM57 46h126M82 58h20v22H82ZM138 58h20v22h-20ZM92 62v14m56 -14v14") +
          dim(92,25,56,val("spacing")) + path("M92 30v26m56 -26v26") + text(120,112,"Spacing only");
        break;
      case "wood": case "metal": case "plastic": case "fabric":
        art = path("M36 40l32 -18h138l-32 18H36v39h138V40m0 39 32 -18V22");
        if (r.id === "solid") art += repeat(4,i => path(`M39 ${48+i*8}q35 -9 63 0t69 0`));
        if (r.id === "plywood") art += repeat(4,i => path(`M36 ${48+i*8}h138l32 -18`)) +
          repeat(15,i => path(`M${39+i*9} 55l5 -6m-5 22l5 -6`));
        if (r.id === "osb") art += repeat(3,i => repeat(6,j =>
          path(`M${40+j*22} ${42+i*12}` + ((i+j)%2 ? "m0 6l15 -6 4 3 -18 4Z" : "l18 5 -3 4 -16 -6Z"))));
        if (id === "metal") art += repeat(12,i => path(`M${41+i*10} 76l18 -33`));
        if (r.id === "hdpe") art += path("M43 48H142M43 54h58M153 48h12");
        if (r.id === "pc") art += path("M36 45h138l32 -18M64 22v42H201M40 77l24 -13M91 50l-10 18m18 -18 -10 18");
        if (r.id === "foam-pvc") art += repeat(3,i => repeat(10,j => circle(45+j*13,48+i*11,3)));
        if (id === "fabric") {
          art += repeat(4,i => path(`M36 ${48+i*8}h138`)) + repeat(16,i => path(`M${45+i*8} 40v39`));
          if (r.id === "nylon") art += repeat(3,i => path(`M${74+i*42} 87v-74m-5 7 5 -7 5 7`));
          else if (["silnylon","silpoly"].includes(r.id)) art += path("M36 35h138l32 -18M36 84h138l32 -18");
        }
        art += text(120,105,({solid:"Grain direction",plywood:"Crossed layers",osb:"Pressed strands",
          hdpe:"Solid sheet",pc:"UV face above", "foam-pvc":"Cellular core",nylon:"Air passes through",
          silpoly:"Coated faces",silnylon:"Coated faces"})[r.id] || ({metal:"Metal section",wood:"Cut edge",plastic:"Sheet edge",fabric:"Weave"})[id]);
        break;
      case "rubber":
        art = path("M42 30H198V45H42ZM42 57h60v22h36V57h60v34H42Z") + path("M103 62q0 -17 17 -17t17 17 -17 17 -17 -17Z") + text(120,109,"Seal in groove");
        break;
      case "glue": case "caulk":
        if (r.id === "epoxy") art = path("M32 28h75l7 14 -16 21 10 19H32ZM208 28h-85l9 18 -15 14 9 22h82Z") +
          path("M112 33h12m-12 9h17m-22 9h17m-23 9h14m-12 10h17m-14 9h18") + text(120,108,"Filled gap");
        else if (r.id === "ca") art = path("M32 28h79l7 14 -16 21 10 19H32ZM208 28h-91l7 14 -16 21 10 19h90Z") + text(120,108,"Close-fitting break");
        else if (id === "glue") art = path("M38 28h164v24H38ZM38 58h164v24H38ZM38 55h164") + text(120,108,"Thin bond line");
        else if (r.id === "hybrid") art = path("M38 27h59v54H38ZM143 27h59v54h-59ZM97 27q23 14 46 0v28q-23 -14 -46 0Z") + circle(120,70,21) + text(120,110,"Bead over backing");
        else if (r.id === "level-joint") art = path("M38 22H98V92H38ZM142 22H202V92H142ZM98 34H142") +
          circle(120,70,22) + text(120,112,"Level sealant over backer rod");
        else art = path("M60 18h28v50h106v22H60ZM88 37q3 28 33 31H88Z") + text(120,108,"Corner bead");
        break;
      case "needle": {
        const closed = r.id.startsWith("bk");
        art = circle(55,57,35) + circle(55,57,30) +
          repeat(16,i => circle(55+25*Math.cos(i*Math.PI/8),57+25*Math.sin(i*Math.PI/8),4)) +
          dim(20,112,70,"OD") + dim(135,25,62,val("width")) +
          path("M135 43V33H197V43M135 72V82H197V72M140 39h52v9h-52ZM140 67h52v9h-52Z") +
          (closed ? path("M197 34V81M192 48V67") : "") + text(166,103,closed ? "Closed back" : "Open ends");
        break;
      }
      case "thrust":
        art = dim(95,26,50,"Shaft bore") +
          path("M35 34H95V46H35ZM145 34H205V46H145ZM35 76H91V88H35ZM149 76H205V88H149Z") +
          circle(63,61,15) + circle(177,61,15) + dim(35,111,170,val("od"));
        break;
      case "hexnut":
        art = path("M25 47L55 30 85 47V81L55 98 25 81ZM129 45H211V83H129ZM148 45V83M192 45V83") +
          circle(55,64,19) + circle(55,64,15) + dim(25,24,60,"Flats") + text(170,34,"Side view") + text(160,107,"Screw · "+val("mateDiameter"));
        break;
      case "jamnut":
        art = path("M25 47L55 30 85 47V81L55 98 25 81ZM129 56H211V74H129ZM148 56V74M192 56V74") +
          circle(55,64,19) + circle(55,64,15) + dim(25,24,60,"Flats") + text(170,44,"Thin body") + text(160,107,"Screw · "+val("mateDiameter"));
        break;
      case "capnut":
        art = path("M25 47L55 30 85 47V81L55 98 25 81ZM129 65H211V88H129ZM148 65V88M192 65V88M137 65V57A33 33 0 0 1 203 57V65") +
          circle(55,64,19) + circle(55,64,15) + dim(25,24,60,"Flats") + text(170,16,"Closed top") + text(160,110,"Screw · "+val("mateDiameter"));
        break;
      case "nylonnut":
        art = path("M25 47L55 30 85 47V81L55 98 25 81ZM129 52H211V87H129ZM148 52V87M192 52V87M136 52Q136 35 149 35H191Q204 35 204 52M148 35V30H192V35") +
          circle(55,64,27) + circle(55,64,20) + circle(55,64,14) + dim(25,24,60,"Flats") + text(170,20,"Nylon ring") + text(160,110,"Screw · "+val("mateDiameter"));
        break;
      case "inchwasher": {
        const b = 35 * r.mm.inner[0] / r.mm.od[0];
        art = circle(56,65,35) + circle(56,65,b) + dim(21,23,70,"Outside") +
          path("M112 54H148V67H112ZM184 54H220V67H184Z") + dim(148,43,36,"Hole") + text(166,89,"Cut through");
        break;
      }
      case "woodround":
        art = circle(47,61,28) + path("M19 57H75M19 65H75M126 32Q83 36 104 84Q111 90 126 90ZM126 49H182L221 61 182 73H126M99 57H110V65H99") +
          repeat(4,i => path(`M${146+i*11} 45l7 32`)) + dim(19,24,56,"Head") + text(158,106,"Shaft · "+val("od"));
        break;
      case "socketcap":
        art = circle(53,63,31) + path("M39 55L53 47 67 55V71L53 79 39 71ZM104 34H139V92H104L100 88V38ZM139 49H213L220 55V71L213 77H139") +
          repeat(9,i => path(`M${143+i*8} 49l6 28`)) + dim(39,28,28,"Key") + text(120,111,"Hex key · "+val("keySize"));
        break;
      case "lowcap":
        art = circle(53,63,31) + path("M39 55L53 47 67 55V71L53 79 39 71ZM104 34H120V92H104L100 88V38ZM120 49H213L220 55V71L213 77H120") +
          repeat(11,i => path(`M${124+i*8} 49l6 28`)) + dim(39,28,28,"Key") + dim(100,26,20,"Height") + text(120,111,"Hex key · "+val("keySize"));
        break;
      case "buttoncap":
        art = circle(53,63,31) + path("M39 55L53 47 67 55V71L53 79 39 71ZM126 32C89 37 89 89 126 94ZM126 49H213L220 55V71L213 77H126") +
          repeat(10,i => path(`M${130+i*8} 49l6 28`)) + dim(39,28,28,"Key") + text(120,111,"Hex key · "+val("keySize"));
        break;
      case "flatcap":
        art = circle(53,63,31) + path("M39 55L53 47 67 55V71L53 79 39 71ZM100 29L122 49H213L220 55V71L213 77H122L100 97ZM100 50H110V76H100") +
          repeat(10,i => path(`M${129+i*8} 49l6 28`)) + dim(39,28,28,"Key") + dim(100,26,120,"Overall") + text(120,109,"Hex key · "+val("keySize"));
        break;
      case "cupset":
        art = circle(49,63,24) + path("M37 56L49 49 61 56V70L49 77 37 70ZM94 45L100 39H207L217 48 208 63 217 78 207 87H100L94 81ZM94 52H110V74H94") +
          repeat(10,i => path(`M${113+i*9} 39l8 48`)) + dim(37,28,24,"Key") + text(195,24,"Cup end") + text(120,109,"Hex key · "+val("keySize"));
        break;
      case "shoulderbolt":
        art = path("M20 32H54V94H20ZM54 42H148V84H54M148 50H213L220 56V70L213 76H148M20 51H34V75H20") +
          repeat(7,i => path(`M${152+i*8} 50l6 26`)) + dim(54,28,94,"Shoulder") + text(136,108,"Thread OD · "+val("od"));
        break;
      case "panmachine":
        art = circle(47,63,28) + path("M43 47H51V59H63V67H51V79H43V67H31V59H43ZM111 35H127V91H111Q93 63 111 35ZM127 50H213L220 56V70L213 76H127") +
          repeat(10,i => path(`M${132+i*8} 50l6 26`)) + dim(19,25,56,"Head") + text(123,111,"Thread OD · "+val("od"));
        break;
      case "hexmachine":
        art = path("M21 47L50 30 79 47V80L50 97 21 80ZM102 33H131V93H102ZM102 48H131M102 78H131M131 50H213L220 56V70L213 76H131") +
          circle(50,63,21) + repeat(9,i => path(`M${137+i*8} 50l6 26`)) + dim(21,24,58,"Flats") + text(123,111,"Thread OD · "+val("od"));
        break;
      case "panab":
        art = circle(47,63,28) + path("M43 47H51V59H63V67H51V79H43V67H31V59H43ZM111 35H127V91H111Q93 63 111 35ZM127 51H188L222 63 188 75H127M193 51L200 73M206 56L211 68") +
          repeat(5,i => path(`M${131+i*12} 47l6 32`)) + dim(19,25,56,"Head") + text(123,111,"Thread OD · "+val("od"));
        break;
      case "blindrivet":
        art = path("M17 60H89V68H17ZM103 34Q75 64 103 94ZM103 49H201V79H103M201 55Q220 64 201 73") +
          dim(103,32,98,"Body length") + text(47,51,"Stem") + text(128,110,"Body · "+val("bodyLength"));
        break;
      case "copper-tube": {
        const bore = 35 * r.mm.inner[0] / r.mm.od[0];
        art = circle(59,49,35) + circle(59,49,bore) + dim(24,111,70,"OD") +
          path("M114 40h98v11h-98ZM114 74h98v11h-98ZM165 21v18m-4 -5 4 5 4 -5M165 67V52m-4 5 4 -5 4 5") +
          text(165,16,"One wall") + text(165,107,val("wallThickness"));
        break;
      }
      case "pex-tube":
        art = circle(58,50,34) + circle(58,50,34*r.mm.inner[0]/r.mm.od[0]) + dim(24,112,68,"OD") +
          path("M108 41q51 -17 110 0v40q-59 -17 -110 0ZM108 48q51 -17 110 0M108 74q51 -17 110 0") +
          text(162,60,"PEX-b") + text(162,99,"OD "+val("od")) + text(162,115,"ID "+val("inner"));
        break;
      case "clear-tube": {
        const a = 39 * r.mm.inner[0] / r.mm.od[0];
        art = circle(56,60,39) + circle(56,60,a) + dim(56-a,65,2*a,"ID") +
          path("M113 31h103v58H113ZM113 43h103M113 77h103") +
          text(165,65,"Clear wall") + text(165,109,"ID "+val("inner"));
        break;
      }
      case "braided-hose":
        art = circle(51,50,33) + circle(51,50,33*r.mm.inner[0]/r.mm.od[0]) + dim(18,111,66,"OD") +
          path("M99 34h125v54H99ZM99 41h125M99 81h125") +
          repeat(5,i => path(`M${101+i*20} 41l40 40m0 -40l-40 40`)) +
          text(161,20,"Braid") + text(161,109,"ID "+val("inner"));
        break;
      case "compression-union":
        art = path("M15 40h35v42H15ZM95 40h35v42H95ZM50 48h11v26H50M95 48H84v26h11M61 43h23v36H61ZM15 50h35m45 0h35M15 72h35m45 0h35") +
          path("M165 48l22 -13 22 13v26l-22 13 -22 -13Z") + circle(187,61,11) +
          dim(165,26,44,"Flats") + text(120,108,"Center hex · "+val("acrossFlats"));
        break;
      case "compression-reducer":
        art = path("M36 32h44v56H36ZM80 43h18v34H80M98 38h28v44H98ZM126 46l25 4v20l-25 4ZM151 41h40v38h-40ZM36 44h44M36 76h44M151 49h40M151 71h40M11 44h25M11 76h25M191 51h35M191 69h35M216 51v18m-3 -4 3 4 3 -4m-6 -10 3 -4 3 4") +
          text(58,22,"Large tube") + text(171,29,"Small tube") + text(120,109,"Small OD · "+val("smallTubeOD"));
        break;
      case "compression-sleeve":
        art = circle(51,60,33) + circle(51,60,24) + path("M113 42l27 -11h42l27 11v36l-27 11h-42l-27 -11ZM113 48h96m-96 24h96M140 31v11M182 31v11") +
          dim(113,24,96,val("bodyLength")) + text(162,108,"End to end");
        break;
      case "pvc-tee":
        art = path("M29 37h182v36h-71v33h-40V73H29ZM63 37v36M177 37v36M100 87h40") +
          dim(29,26,182,val("bodyLength")) + text(120,60,"Straight run");
        break;
      case "pvc-mpt":
        art = path("M28 39h82v-4h18v50h-18v-4H28ZM110 39v42M128 44l82 4v24l-82 4M28 47h66v26H28") +
          repeat(8,i => path(`M${132+i*10} ${44+i*.5}l6 ${31-i}`)) + dim(28,25,182,val("bodyLength")) +
          text(62,105,"Socket") + text(172,105,"Male NPT");
        break;
      case "pvc-fpt":
        art = path("M28 37h184v10h-8" + "l-5 5 -5 -5".repeat(8) + "H28ZM28 85h184V75h-8" + "l-5 -5 -5 5".repeat(8) + "H28ZM112 37v10m0 28v10") +
          dim(28,25,184,val("bodyLength")) + text(64,106,"Socket") + text(169,106,"Female NPT");
        break;
      case "pvc-bushing":
        art = path("M38 39h137v-6h23v16h-90v6H38ZM38 83h137v6h23V73h-90v-6H38ZM175 39v10m0 24v10") +
          dim(38,25,160,val("bodyLength")) + text(71,108,"Spigot") + text(167,108,"Socket");
        break;
      case "pvc-union":
        art = path("M27 43h65v36H27ZM148 43h65v36h-65ZM92 34h56v54H92ZM92 45h56M92 77h56M74 43v36m92 -36v36") +
          dim(27,24,186,val("bodyLength")) + text(120,66,"Nut") + text(120,108,"Two sockets");
        break;
      case "pvc-cap":
        art = path("M185 37H80Q30 37 30 64T80 91H185V82H80Q42 82 42 64T80 46H185ZM80 37v9m0 36v9") +
          dim(30,26,155,val("bodyLength")) + text(142,68,"Socket") + text(113,111,"Closed end");
        break;
      case "dwv-sweep":
        art = path("M43 108V82h5Q48 36 139 36h19v-4h40v39h-40v-4h-19Q80 67 80 82h4v26ZM43 82h41M158 36v31M64 32v38") +
          dim(64,24,94,val("centerStop")) + text(158,101,"Center to stop");
        break;
      case "dwv-santee":
        art = path("M19 39h39v3h124v-3h39v36h-39v-3h-20q-38 0 -38 20h4v20H86V92h4V72H58v3H19ZM58 42v30M182 42v30M90 92h34") +
          dim(58,28,124,val("runStops")) + text(120,62,"Stop to stop");
        break;
      case "dwv-wye":
        art = path("M15 36h37v3h136v-3h37v34h-37v-3h-51l21 21 3 -3 16 16 -18 17 -16 -16 3 -3 -32 -32H52v3H15ZM52 39v28M188 39v28M146 99l12 -11") +
          dim(52,26,136,val("runStops")) + text(120,58,"Stop to stop") + text(68,99,"45° branch");
        break;
      case "awg":
        art = circle(120,59,24) + dim(96,24,48,val("od")) +
          path("M97 58l22 -22M99 69l31 -31M105 76l32 -32M114 81l28 -28M127 81l15 -15") + text(120,105,"Bare core · end view");
        break;
      case "pin-strip": {
        const n = Math.round(r.mm.pinSpan[0]/r.mm.spacing[0])+1;
        const step = Math.min(40,168/(n-1)), w = (n-1)*step, x = 120-w/2;
        art = dim(x,25,w,val("pinSpan")) + path(`M${x-7} 57h${w+14}v15H${x-7}Z`) +
          repeat(n,i => path(`M${x+i*step-2} 57V39l2 -4 2 4v18m0 15v13h-4V72`)) +
          text(120,107,"Centers · "+val("spacing"));
        break;
      }
      case "dual-header": {
        const n = Math.round(r.mm.pinSpan[0]/r.mm.spacing[0])+1;
        const step = Math.min(36,171/(n-1)), w = (n-1)*step, x = 120-w/2;
        art = dim(x,25,w,val("pinSpan")) + path(`M${x-9} 36h${w+18}v49H${x-9}ZM${x-9} 60h${w+18}`) +
          repeat(n,i => path(`M${x+i*step-2.5} 45h5v5h-5Zm0 24h5v5h-5Z`)) +
          text(120,107,"Along row · "+val("spacing"));
        break;
      }
      case "crimp-shell": {
        view += ", spacing only";
        const n = Math.round(r.mm.pinSpan[0]/r.mm.spacing[0])+1;
        const step = Math.min(41,162/(n-1)), w = (n-1)*step, x = 120-w/2;
        art = dim(x,24,w,val("pinSpan")) + path(`M${x-13} 42h${w+26}v44H${x-13}ZM${x-13} 51h${w+26}`) +
          repeat(n,i => path(`M${x+i*step-5} 59h10v18h-10Zm5 5v8`)) +
          text(120,108,"Spacing only · "+val("spacing"));
        break;
      }
      case "round-cell": {
        // Draw the maximum envelope at two units per mm, including both terminals.
        const w = 2*r.mm.overallLength[1], h = 2*r.mm.od[1], x = 120-w/2, y = 64-h/2;
        art = dim(x,23,w,val("overallLength")) +
          path(`M${x+2} ${y}h${w-8}v${h}H${x+2}ZM${x+2} ${64-h/4}h-2v${h/2}h2M${x+w-6} ${64-h/6}h6v${h/3}h-6`) +
          path(`M${x+10} 60v8M${x+w-20} 64h8m-4 -4v8`) + heightDim(x+w+3,y,h) + text(120,115,"OD · "+val("od"));
        break;
      }
      case "coin-cell": case "button-cell": {
        const h = 100*r.mm.cellHeight[0]/r.mm.od[0], y = 61-h/2;
        const rim = id === "coin-cell" ? `v${h-3}h-100` : `v${h-7}l-5 4h-90l-5 -4`;
        art = circle(58,61,30) + dim(28,23,60,val("od")) + path("M48 61h20m-10 -10v20") +
          path(`M110 ${y}h100${rim}ZM118 ${y+h-3}v3h84v-3`) + heightDim(214,y,h) + text(120,109,"Thickness · "+val("cellHeight"));
        break;
      }
      case "usb-plug": {
        const b = r.id === "usb-b", c = r.id === "usb-c", micro = r.id.startsWith("usb-micro");
        const w = b ? 62 : 132, h = b ? 56 : micro ? 34 : c ? 38 : 48;
        const x = 120-w/2, y = 62-h/2, bevel = b || r.id === "usb-micro-b" ? 11 : 0;
        art = dim(x,24,w,val("shellWidth")) +
          (c ? path("M73 43h94a19 19 0 0 1 0 38H73a19 19 0 0 1 0 -38ZM79 56h82a6 6 0 0 1 0 12H79a6 6 0 0 1 0 -12Z")
            : path(`M${x} ${y+h}v-${h-bevel}l${bevel} -${bevel}h${w-2*bevel}l${bevel} ${bevel}v${h-bevel}Z`) +
              (b ? path("M101 50h38v24h-38Z") : path("M64 68h112v6H64Z"))) +
          path(`M${x+w+5} ${y}h17m-17 ${h}h17m-6 -${h}v${h}m-3 -5l3 5 3 -5m-6 -${h-10}l3 -5 3 5`) +
          text(120,109,"Height · "+val("shellHeight"));
        break;
      }
      case "quick-tab":
        art = path("M26 85V44l8 -8h48l8 8v41l8 7H18ZM128 60h84v8h-84ZM170 38v21l-4 -6m4 6 4 -6M170 90V69l-4 6m4 -6 4 6") +
          circle(58,58,7) + dim(26,25,64,val("tabWidth")) + text(120,110,"Thickness · "+val("tabThickness"));
        break;
      case "glass-fuse":
        art = dim(40,25,160,val("overallLength")) +
          path("M40 39h32v46H40ZM168 39h32v46h-32ZM72 44h96M72 80h96M72 62h32l5 -4 9 8 8 -8 9 4h33M205 39h17m-17 46h17m-6 -46v46m-3 -5l3 5 3 -5m-6 -36l3 -5 3 5") +
          text(120,108,"Cap OD · "+val("od"));
        break;
      case "hardwoods": {
        art = path("M27 41L63 20H213L177 41ZM27 41V81H177V41M177 81L213 60V20") +
          repeat(4,i => path(`M28 ${48+i*7.5}q35 -7 66 0t82 0`)) +
          repeat(3,i => path(`M178 ${52+i*10}q12 -16 34 -20`)) +
          path("M86 28h63m-7 -4 7 4 -7 4M194 74v14h-18");
        art += text(90,105,"Along grain") + text(181,105,"End grain");
        break;
      }
      case "composite-board": {
        const thin = r.id === "hardboard", faced = r.id === "melamine-board";
        art = path(thin ? "M30 62l36 -31h144l-36 31H30v10h144V62m0 10 36 -31V31" :
          "M30 40l36 -22h144l-36 22H30v42h144V40m0 42 36 -22V18");
        if (faced) art += path("M30 46h144l36 -22M30 76h144l36 -22");
        if (r.id === "mdf" || thin) art += repeat(thin ? 1 : 4,i =>
          repeat(16,j => path(`M${35+j*8.6} ${thin ? 68 : 48+i*9}l3 -2`)));
        else art += repeat(2,i => repeat(7,j => path(`M${35+j*19} ${49+i*13}` +
          ((i+j)%2 ? "l13 2 -4 6 -9 -3Z" : "m0 3 10 -3 5 6 -13 2Z"))));
        art += text(120,105,thin ? "Thin fiber sheet" : faced ? "Face over chip core" :
          r.id === "mdf" ? "Fine fibers" : "Wood particles");
        break;
      }
      case "sheet-alloy":
        art = path("M32 49L63 25H202L171 49ZM32 49v6h139V49m0 6 31 -24v-6" +
          "M32 62v20m139 -20v20M32 73h139M39 69l-7 4 7 4M164 69l7 4 -7 4M184 49h27m-27 6h27M199 40v9m-4 -5 4 5 4 -5M199 65V55m-4 5 4 -5 4 5") +
          text(102,101,"Strip width") + text(193,101,"Thickness");
        break;
      case "tile-stock": {
        const glaze = r.id === "ceramic-wall", split = r.id === "slate-tile";
        art = path("M24 42l27 -23h74L98 42H24v33h74V42m0 33 13 -11M125 19v11" +
          "M111 42l27 -23h77l-27 23h-77v33h77V42m0 33 27 -23V19");
        if (glaze) art += path("M24 48h74l27 -23v-6M111 48h77l27 -23");
        if (split) art += repeat(3,i => path(`M24 ${50+8*i}l22 -2 24 3 28 -1m13 0 31 -2 19 2h27`));
        if (r.id === "travertine-tile") art += path("M34 56l9 -5 7 5 -7 6Z M72 60l8 2 -4 6 -6 -4Z M139 50l9 5 -4 5 -7 -4Z M161 64l9 -4 5 5 -10 3Z");
        if (r.id === "marble-tile") art += path("M34 69l15 -14 11 1 9 -14 17 -8 10 -15M49 55l-4 -13 16 -12M151 75l-8 -18 9 -15 19 -10 5 -13");
        if (r.id === "granite-tile") art += repeat(2,i => repeat(5,j =>
          circle(35+j*13+i*87,52+j%3*7,2+j%2)));
        art += path("M104 73V90m-4 -10 4 -7 4 7") + text(104,106,"Joint gap");
        break;
      }
      case "frame-glass": {
        art = path("M30 35h180v8H30ZM30 43h20v25H30ZM190 43h20v25h-20ZM30 68h180v10H30ZM50 65h140M120 45v18m-4 -13 4 -5 4 5m-8 8 4 5 4 -5");
        if (r.id === "frame-matte") art += repeat(13,i => path(`M${63+i*8} 35l4 -3 4 3`));
        if (r.id === "frame-ar") art += path("M30 31h180");
        if (r.id === "frame-uv") art += path("M30 39h180");
        art += text(120,20,"Glass") + text(120,100,"Gap above print");
        break;
      }
      case "utility-cord": {
        const braid = r.id === "cotton-sash";
        art = dim(34,28,46,"Across") + circle(57,57,23);
        if (braid) {
          art += circle(57,57,12) + repeat(12,i => circle(57+17*Math.cos(i*Math.PI/6),57+17*Math.sin(i*Math.PI/6),3.5)) +
            repeat(5,i => path(`M${100+i*22} 38l18 19 -18 19m10 -38 18 19 -18 19`)) +
            path("M100 38h98M100 76h98") + text(120,104,"Braided cover and core");
        } else {
          art += circle(57,46,10) + circle(47,63,10) + circle(67,63,10) +
            repeat(5,i => path(`M${98+i*20} 74q22 -9 23 -34q10 -5 20 0M${107+i*20} 75q16 -10 20 -33`)) +
            path("M98 74q-1 -25 23 -34M98 74q10 5 20 0q10 5 20 0q10 5 20 0q10 5 20 0q10 5 20 0q22 -9 23 -34") +
            text(120,104,"Three twisted strands");
        }
        break;
      }
      case "foam-pad": {
        const open = r.id === "drain-foam" || r.id === "rebond-foam";
        art = path("M31 40l26 -16h151v44l-26 16H31ZM31 40h151l26 -16M182 40v44");
        if (open) {
          art += repeat(3,i => repeat(8,j => path(`M${37+j*18+(i%2)*6} ${44+i*13}l5 4 -1 5m1 -5 6 -3`)));
        } else {
          art += repeat(3,i => repeat(9,j => circle(41+j*16+(i%2)*6,49+i*13,4.5)));
        }
        art += path("M184 44h38m-38 40h38m-6 -40v40m-3 -5 3 5 3 -5m-6 -30 3 -5 3 5") +
          text(120,106,open ? "Open pores · relaxed pad" : "Closed cells · relaxed pad");
        break;
      }
      case "woven-cloth": {
        const twill = r.id === "cotton-denim";
        const loops = r.id === "cotton-terry";
        const ribs = r.id === "cotton-corduroy";
        const nap = r.id === "cotton-flannel";
        if (loops || ribs || nap) {
          art = path("M30 70H210V80H30ZM30 75h180");
          if (loops) art += repeat(10,i => path(`M${34+i*18} 70c-1 -14 -7 -37 4 -37s4 26 5 37`));
          if (ribs) art += repeat(6,i => path(`M${32+i*30} 70c0 -35 26 -35 26 0m-21 0c0 -23 16 -23 16 0m-12 0c0 -12 8 -12 8 0`));
          if (nap) art += repeat(22,i => path(`M${31+i*8} 70q-1 -14 9 -19m-5 19 8 -12`));
          art += text(120,103,loops ? "Uncut loops" : ribs ? "Ribs of cut pile" : "Brushed surface");
        } else {
          art = repeat(4,j => repeat(12,i => {
            const x = 35+i*14, y = 25+j*16;
            const over = twill ? (i+j)%3 === 0 : (i+j)%2 === 0;
            return path(over ? `M${x-3} ${y}h14m-14 7h14M${x} ${y-5}v5m8 -5v5m-8 7v4m8 -4v4` :
              `M${x-3} ${y}h3m8 0h3m-14 7h3m8 0h3M${x} ${y-5}v16m8 -16v16`);
          })) + text(120,105,twill ? "Diagonal twill repeat" : "Plain weave repeat");
        }
        break;
      }
      case "quilt-fill": {
        const lift = ({"thin-batt":8,"cotton-batt":13,"blend-batt":18,"silk-batt":14,"wool-batt":28,"poly-batt":25})[r.id] || 16;
        art = dim(50,26,70,"Stitch gap") + repeat(2,i => path(`M${50+i*70} 60q35 ${-lift*1.65} 70 0m-70 8q35 ${lift} 70 0`)) +
          repeat(3,i => path(`M${50+i*70} 55v18m-4 -18h8m-8 18h8`)) +
          repeat(2,i => repeat(3,j => path(`M${62+i*70+j*16} 64q4 -7 8 0t8 0`))) +
          text(120,105,"Fill between fabric layers");
        break;
      }
      case "adhesive-tape": {
        const both = r.id === "carpet-tape";
        art = circle(53,54,34) + circle(53,54,17) +
          path("M53 88H216V82H72M109 82V51") +
          repeat(12,i => path(`M${92+i*10} 88l4 4`)) +
          text(119,43,"Backing") + text(148,110,"Adhesive");
        if (both) art += repeat(9,i => path(`M${126+i*10} 82l4 -4`)) +
          path("M124 76Q172 74 211 25L200 20H180") + text(158,24,"Liner");
        break;
      }
      case "lubricant":
        art = path("M30 29H210V49H30ZM30 62H210V82H30ZM88 18H152l-6 -4m6 4l-6 4M121 56H223V92H166") +
          repeat(15,i => circle(36+i*12,55.5,1.5)) + text(137,108,"Lubricating film");
        break;
      case "wood-finish": {
        const penetrates = r.id === "oil-stain" || r.id === "water-dye";
        art = path("M26 45H214V87H26Z") +
          repeat(3,i => path(`M34 ${60+i*10}q32 -8 63 0t62 0t45 0`)) +
          (penetrates ? repeat(15,i => path(`M${35+i*12} 45v${5+(i*7)%9}`)) + text(120,30,"Color in wood") :
            path("M26 45V36H214V45") + text(120,26,"Surface film")) + text(120,108,"Wood grain");
        break;
      }
      case "wood-paint":
        art = path("M24 35H151V89H24ZM24 45H151M24 56H151M151 40H169M151 51L169 62M151 75L169 87") +
          repeat(12,i => path(`M${27+i*10} 44l7 -8`)) +
          path("M31 68q29 -8 55 0t58 0M31 79q29 -8 55 0t58 0") +
          text(200,42,"Finish") + text(200,66,"Primer") + text(200,91,"Wood");
        break;
    }
    const title = [r.name, view, r.features || r.f.features, ...Object.keys(r.mm).map(k => dimensionLabel(r,k)+" "+val(k))].join(". ");
    return `<svg class="pt-fig" viewBox="0 0 240 120" role="img" aria-label="${esc(title)}"><title>${esc(title)}</title>${art}</svg>`;
  }

  function dimensions(r, unit = r.unit, full = false) {
    return Object.keys(r.mm).map(k => {
      let label = dimensionLabel(r,k);
      if (k === "od" && r.f.id === "ring") label += " (calculated)";
      if (k === "pitch" && r.tpi) label += " · " + r.tpi + " TPI";
      return `<div><dt>${esc(label)}</dt><dd>${esc(size(r,k,unit))}${full ? " / "+esc(size(r,k,unit === "in" ? "mm" : "in")) : ""}</dd></div>`;
    }).join("");
  }

  const heading = `<div class="row wrap"><h1>Parts &amp; materials</h1><span class="spacer"></span>
    <a class="btn small" href="#/parts?sheet=1">Measurement sheet</a></div>`;
  const note = `<p class="muted small">Original Ark schematics · Drawings are not to scale. OD means outside diameter and ID means inside diameter. Verify fit, materials and ratings separately.</p>`;
  const materialNote = `<p class="muted small">Original Ark schematics · Check the exact grade, product label and conditions of use. Formulas and grades vary.</p>`;
  const back = () => `<a class="backlink" href="#/parts">${ic("arrow-left","sm")}All parts &amp; materials</a>`;
  const compareLink = (ids,title) => `<a href="#/parts?id=${esc(ids.join(","))}">${esc(title)}</a>`;
  function jobLinks(jobs) {
    return `<div class="pt-jobs">${jobs.map(j => compareLink(j.items,j.title)).join("")}</div>`;
  }
  const defaultUnit = () => imperialUnits.other ? "in" : "mm";
  function detail(rows, sources, all, jobs) {
    const unit = defaultUnit();
    const fields = [["features","Identifying features"],["measure","How to measure"],["properties","Properties"],
      ["uses","Common uses"],["environment","Exposure"],["join","Joining"],["tradeoff","Tradeoffs"],
      ["lookalikes","Similar items"],["limits","Limits"]];
    const cells = fn => rows.map(r => `<div>${fn(r)}</div>`).join("");
    const [first] = rows;
    const single = rows.length === 1;
    const guides = jobs.filter(j => rows.every(r => j.items.includes(r.id)));
    const guide = !single && guides[0];
    const hint = guide ? guide.advice : next(rows, [], unit);
    const others = single ? related(first,all) : [];
    const relatedTitle = first.mm.seat ? (first.f.id === "tire" ? "Tube packets covering this marking" : "Tire markings in this range") :
      first.mm.inner && (first.mm.width || first.mm.stackHeight) ? "Same bore" : first.mm.lip ? "Same mating pipe diameter" :
      first.f.kind === "material" ? "Other materials in this family" : "Similar sizes";
    const references = [...new Set(rows.flatMap(r => [...r.f.sources,...(r.sources || [])]))];
    const materials = rows.every(r => r.f.kind === "material");
    main.innerHTML = `${back()}${heading}${materials ? materialNote : note}
      ${hint ? `<p class="notice"><b>${esc(guide ? guide.title : "Next check")}</b> · ${esc(hint)}</p>` : ""}
      <section class="card pt-detail" style="--columns:${esc(rows.length)}">
      ${cells(r => `<a href="#/parts?family=${esc(r.f.id)}">${esc(r.f.name)}</a><h2>${single ? esc(r.name) : compareLink([r.id],r.name)}</h2>
        <span class="small muted">${esc(r.aliases)}</span>${diagram(r,unit)}
        ${r.unit ? `<dl>${dimensions(r,unit,true)}</dl>` : ""}`)}
      ${single && first.f.id === "tire" && !others.length ? '<p>No tube in this edition lists this combination of width and bead seat. Check the full packet.</p>' : ""}
      ${others.length ? `<div class="pt-shared pt-screen"><h3>${esc(relatedTitle)} · Compare</h3>
        <div class="row wrap">${others.map(p => compareLink([first.id,p.id],p.name)).join("")}</div></div>` : ""}
      ${single && guides.length ? `<div class="pt-shared pt-screen"><h3>Choose by job</h3>${jobLinks(guides)}</div>` : ""}
      ${fields.map(([k,title]) => {
        if (!single && first.f === rows[1].f && first.f[k] && !rows.some(r => r[k]))
          return `<div class="pt-shared"><h3>${esc(title)}</h3>${esc(rows[0].f[k])}</div>`;
        return rows.some(r => r[k] || r.f[k]) ? cells(r =>
          `<h3>${esc(title)}</h3>${esc(r[k] || r.f[k] || "—")}`) : "";
      }).join("")}
      <div class="pt-shared"><h3>Sources</h3>${references.map(key => {
        const s = sources[key];
        if (s.citationOnly) return `<p class="small">${esc(s.title)}</p>`;
        return `<p class="small"><a href="${esc(s.url)}">${esc(s.title)}</a></p>`;
      }).join("")}</div>
      </section><p class="small muted">${materials ? "" : "One inch equals 25.4 mm exactly. ≈ marks rounded or approximate values. "}Source links may require internet access.</p>`;
    arkLinks.mark(document);
  }

  const sheetExamples = ["m6x1","pvc-1-2","bearing-608","ring-010"];
  function sheet(all) {
    const sketches = sheetExamples.map(id => all.find(r => r.id === id));
    main.innerHTML = `<div class="row wrap pt-screen">${back()}<span class="spacer"></span><button class="btn primary" id="pt-print">Print sheet</button></div>
      <article class="card pt-paper"><h1>Ark · Measurement sheet</h1>
      <p>Print at <b>actual size (100%)</b> with fitting and shrinking off. Measure between the centers of the end ticks with a ruler. If the length differs from 100 mm, check the print settings and reprint.</p>
      <svg class="pt-bar" viewBox="0 0 104 10" role="img" aria-label="Calibration bar, 100 millimeters between end ticks"><path d="M2 1v8M2 5h100M102 1v8" fill="none" stroke="currentColor" stroke-width=".4"/></svg>
      <b>100 mm calibration bar</b>
      <h2>What to measure</h2><p>Original Ark schematics at arbitrary scale. Use a ruler or calipers on a loose, disconnected part. Never size a part against the screen or drawings.</p>
      <section>${sketches.map(r => `<div>${diagram(r,defaultUnit())}<b>${esc(r.name)}</b><p>${esc(r.f.measure)}</p></div>`).join("")}</section>
      <h2>Record your measurements</h2>
      <p>Part or marking _________________________ &nbsp; Units &nbsp; mm / in &nbsp; &nbsp; Tolerance ± __________</p>
      <p>Outside diameter ______________ Inside diameter ______________ Width _____________</p>
      <p>Ten gaps __________ ÷ 10 = pitch __________ &nbsp; Other dimension ____________________</p>
      <p>Possible matches ________________________ Next check _________________________</p>
      <p class="small">One inch = 25.4 mm. Verify the maker’s specifications before substituting a part.</p></article>`;
    $("#pt-print").onclick = () => {
      if (window.arkNative) window.webkit.messageHandlers.ark.postMessage("printParts");
      else window.print();
    };
  }

  function browse(families, all, jobs, params) {
    // Keep the two inputs and their tolerances in mm across unit changes and Back.
    const saved = history.state?.parts;
    const expanded = new Set(saved?.expanded);
    const byID = new Map(all.map(r => [r.id,r]));
    const chosen = new Set(saved?.chosen.filter(id => byID.has(id)) || []);
    const pageSize = 48;
    let limit = saved?.limit || pageSize;
    const sections = [...Object.entries(shapes).map(([id,s]) => ({id,name:s.name})), {id:"material",name:"Materials"}]
      .map(s => ({...s, families:families.filter(f => includesFamily(s.id,f))}));
    const groups = new Map(sections.flatMap(s => s.families.map(f => [f,s])));
    const examples = new Map(families.map(f => [f,all.find(r => r.f === f)]));
    const comparisons = jobs.map(j => {
      const pair = j.items.map(id => byID.get(id));
      const f = pair[0].f;
      return {j,pair,category:f.kind === "material" ? f.name : groups.get(f).name,
        words:normalize([j.title,...pair.map(r => r.name)].join(" "))};
    });
    let unit = saved?.unit || defaultUnit();
    const fields = saved?.fields || ["od","pitch"].map(key => ({key, value:null, tolerance:0.2}));
    const option = (id,name) => `<option value="${esc(id)}">${esc(name)}</option>`;
    main.innerHTML = `<a class="backlink" href="#/library">${ic("arrow-left","sm")}Library</a>${heading}
      <p>Start with a shape, a marking or a measurement. Select two entries to compare.</p>
      <section class="card pt-tools">
        <div class="row wrap"><input type="search" id="pt-query" placeholder="Search by name, shape or marking…" aria-label="Search parts and materials">
        <select id="pt-family" aria-label="Filter by family or shape"><option value="">All families</option>
          <optgroup label="Browse by shape">${option("part","All parts")}${Object.entries(shapes).map(([k,s]) => option(k,s.name)).join("")}${option("material","All materials")}</optgroup>
          ${sections.map(s => `<optgroup label="${esc(s.name)}">${s.families.map(f => option(f.id,f.name)).join("")}</optgroup>`).join("")}
        </select><button class="btn" id="pt-reset">Reset</button></div>
        <details id="pt-jobs"><summary>Choose by job</summary><div></div></details>
        <details id="pt-measure"><summary>Match by measurement</summary>
        <p class="small muted">Use a decimal or fraction such as 1/4. Tolerance is the allowed difference on either side. Enter 0 for no allowance. A printed bead seat diameter always requires an exact match. Blank measurements are ignored. Close this section to pause matching.</p>
        <label>Units <select id="pt-unit"><option value="mm">Millimeters</option><option value="in">Inches</option></select></label>
        ${fields.map((field,i) => `<div class="pt-test">
          <label>Dimension ${i+1}<select></select></label>
          <label>Value <span class="pt-unit"></span><input type="text" inputmode="decimal" placeholder="Optional"></label>
          <label>Tolerance ± <span class="pt-unit"></span><input type="text" inputmode="decimal"></label></div>`).join("")}
        <p class="small muted" id="pt-help"></p>
        <button class="btn small" id="pt-clear">Clear measurements</button>
        </details>
      </section><div class="row wrap pt-screen" id="pt-shapes">
        ${Object.entries(shapes).map(([k,s]) => `<button class="btn small" data-group="${esc(k)}">${esc(s.name)}</button>`).join("")}
        <button class="btn small" data-group="material">Materials</button></div>
      <div id="pt-note"></div><div id="pt-chosen" class="row wrap" hidden></div>
      <div id="pt-status" role="status"></div><section id="pt-results"></section>`;
    const query = $("#pt-query"), family = $("#pt-family"), measure = $("#pt-measure"), units = $("#pt-unit");
    const results = $("#pt-results"), tray = $("#pt-chosen"), status = $("#pt-status");
    const controls = $$(".pt-test"), guideList = $("#pt-jobs");
    query.value = params.get("q") ?? saved?.query ?? "";
    family.value = params.get("family") ?? saved?.family ?? "";
    if (family.selectedIndex < 0) family.value = "";
    measure.open = !!saved?.open;
    guideList.open = !!saved?.jobs;
    function configure(restore = false) {
      const shape = shapes[family.value];
      const group = families.find(f => f.id === family.value);
      const example = examples.get(group);
      const keys = group || shape ? [...new Set(all.filter(r => includesFamily(family.value,r.f)).flatMap(measurementKeys))] :
        measurementKeys();
      measure.hidden = family.value === "material" || example?.f.kind === "material";
      $("#pt-note").innerHTML = measure.hidden ? materialNote : note;
      $("#pt-help").textContent = shape?.help || example?.f.measure || "Use the mating pipe outside diameter for fittings. For tires use printed sizes. Pitch is the distance between adjacent ridges.";
      const used = new Set(fields.filter(f => f.value !== null).map(f => f.key));
      controls.forEach((row,i) => {
        const f = fields[i];
        if (!restore && f.value === null) f.key = keys.find(k => !used.has(k)) || "";
        if (f.key) used.add(f.key);
        row.hidden = !f.key;
        const choices = [...new Set([...keys,...used])];
        $("select",row).innerHTML = choices.map(k => option(k, shape === shapes.sockets && k === "od" ? "Mating pipe OD" : dimensionLabel(example,k))).join("");
      });
      paintUnits();
    }
    function paintUnits() {
      units.value = unit;
      $$(".pt-unit").forEach(el => el.textContent = "(" + unit + ")");
      controls.forEach((row,i) => {
        const f = fields[i];
        $("select",row).value = f.key;
        $$("input",row).forEach((el,j) => {
          // Preserve enough digits to re-enter the displayed value at zero tolerance.
          el.disabled = j === 1 && f.key === "seat";
          const n = el.disabled ? 0 : f[j ? "tolerance" : "value"];
          el.value = typeof n === "number" ? n / factor(unit) : n ?? "";
        });
      });
    }
    function save() {
      replaceFilters("parts", { family: family.value, q: query.value },
        {parts:{jobs:guideList.open,expanded:[...expanded],open:measure.open,limit,unit,fields,chosen:[...chosen]}});
    }
    function selection() {
      tray.hidden = !chosen.size;
      tray.innerHTML = [...chosen].map(id => `<button class="btn small" data-remove="${esc(id)}">Remove ${esc(byID.get(id).name)}</button>`).join("") +
        (chosen.size === 2 ? `<a class="btn primary small" href="#/parts?id=${esc([...chosen].join(","))}">Compare two</a>` : "Select one more entry");
      $$("[data-choose]",results).forEach(box => {
        box.checked = chosen.has(box.dataset.choose);
        box.disabled = chosen.size === 2 && !box.checked;
      });
      save();
    }
    function refresh(searching = false, keepLimit = false) {
      if (!keepLimit) limit = pageSize;
      const filter = family.value;
      const shape = shapes[filter];
      const group = families.find(f => f.id === filter);
      const words = searchTerms(query.value);
      const tests = measure.open && !measure.hidden ? fields.filter(f => f.value !== null) : [];
      const guides = tests.length ? [] : comparisons.filter(c =>
        c.pair.some(r => includesFamily(filter,r.f)) && words.every(w => w.pattern.test(c.words)));
      guideList.hidden = !guides.length;
      if (searching) guideList.open = words.length > 0 && guides.length <= 3;
      $("#pt-shapes").hidden = !!filter || !!words.length || !!tests.length;
      const categories = new Map();
      for (const {j,category} of guides) {
        const key = guides.length > 10 ? category : "";
        if (!categories.has(key)) categories.set(key,[]);
        categories.get(key).push(j);
      }
      $("#pt-jobs > div").innerHTML = [...categories].map(([name,list]) =>
        name && categories.size > 1 ? `<details data-category="${esc(name)}" ${expanded.has(name) ? "open" : ""}><summary>${esc(name)} · ${esc(list.length)}</summary>${jobLinks(list)}</details>` : jobLinks(list)).join("");
      const invalid = tests.some(t => typeof t.value !== "number" || t.key !== "seat" && typeof t.tolerance !== "number");
      const duplicate = tests.length === 2 && tests[0].key === tests[1].key;
      const missing = tests.find(t => !all.some(r => includesFamily(filter,r.f) && r.mm[t.key]));
      const matches = invalid || duplicate ? [] : findParts(all,filter,words,tests);
      const hint = next(matches.map(m => m.r),tests.map(t => t.key),unit);
      status.textContent = "";
      if (invalid || duplicate || !matches.length) {
        status.textContent = invalid ? "Enter positive lengths and a tolerance of zero or more for each active value." :
          duplicate ? "Choose two different dimensions or leave one measurement blank." :
          missing ? "This family has no " + labels[missing.key].toLowerCase() + " measurement. Clear measurements to start with this family’s dimensions." :
          guides.length ? "See the job comparisons above." :
          "No matches in this edition. Check units and filters. Entries missing a requested dimension are excluded.";
        if (!matches.length && guides.length) guideList.open = true;
        results.innerHTML = "";
      } else if (!words.length && !tests.length && !group) {
        results.innerHTML = sections.filter(s => !filter || s.id === filter || filter === "part" && s.id !== "material").map(s => `
          <h2>${esc(s.name)}</h2>
          ${shape && !measure.open ? `<p>${esc(shape.help)}</p>` : ""}<div class="grid">
          ${s.families.map(f => {
            const example = examples.get(f);
            return `<button class="card pt-family" data-group="${esc(f.id)}">
              ${diagram(example,unit)}<strong>${esc(f.name)} · ${esc(f.records.length)}</strong>
              <span class="muted small">${esc(f.features)}</span></button>`;
          }).join("")}</div>`).join("");
      } else {
        status.innerHTML = `<h2>${esc(group?.name || "Results")} · ${esc(matches.length)}</h2>
          ${group && (!measure.open || measure.hidden) ? `<p>${esc(group.measure)}</p>` : ""}
          ${tests.length ? '<p class="small muted">Exact means equal to a listed value. A close measurement alone cannot confirm compatibility.</p>' : ""}
          ${tests.some(t => t.key === "maxHead" || t.key === "maxRise") ? '<p class="small muted">You are matching an upper limit. An actual head can be smaller. Try the thread and drive size first.</p>' : ""}
          ${hint ? `<p class="notice"><b>Next check</b> · ${esc(hint)}</p>` : ""}`;
        results.innerHTML = `<div class="grid">${matches.slice(0,limit).map(({r,status}) => `<article class="card pt-item">
          <a href="#/parts?id=${esc(r.id)}">${diagram(r,unit)}<h3>${esc(r.name)}</h3></a>
          ${status ? `<b class="small">${esc(status)}</b>` : ""}
          ${r.properties ? `<p class="small">${esc(r.properties)}</p>` : `<dl class="small">${dimensions(r,unit)}</dl>`}
          <label><input type="checkbox" data-choose="${esc(r.id)}" aria-label="Compare ${esc(r.name)}"> Compare</label></article>`).join("")}</div>
          ${matches.length > limit ? `<button id="pt-more" class="btn pt-screen">Show more · ${esc(matches.length-limit)} remaining</button>` : ""}`;
      }
      selection();
    }
    controls.forEach((row,i) => {
      const f = fields[i];
      $("select",row).onchange = e => {
        const other = fields[1-i];
        if (other.value === null && other.key === e.target.value) {
          other.key = f.key;
          $("select",controls[1-i]).value = other.key;
        }
        f.key = e.target.value;
        paintUnits();
        refresh();
      };
      $$("input",row).forEach((el,j) => el.oninput = () => {
        f[j ? "tolerance" : "value"] = el.value.trim() ? length(el.value,unit,!!j) ?? el.value : (j ? "" : null);
        refresh();
      });
    });
    units.onchange = () => { unit = units.value; paintUnits(); refresh(); };
    family.onchange = () => {
      configure();
      guideList.open = false;
      refresh();
    };
    query.oninput = () => refresh(true);
    guideList.ontoggle = () => { if (guideList.isConnected) save(); };
    guideList.addEventListener("toggle", e => {
      const name = e.target.dataset.category;
      if (!name || !e.target.isConnected) return;
      if (e.target.open) expanded.add(name); else expanded.delete(name);
      save();
    }, true);
    measure.ontoggle = () => { if (measure.isConnected) refresh(false,true); };
    function clearMeasurements() {
      fields.forEach(f => Object.assign(f,{value:null,tolerance:0.2}));
      configure(); refresh();
    }
    $("#pt-clear").onclick = clearMeasurements;
    $("#pt-reset").onclick = () => {
      query.value = family.value = "";
      chosen.clear();
      expanded.clear();
      unit = defaultUnit(); measure.open = guideList.open = false; clearMeasurements();
    };
    $("#pt-shapes").onclick = results.onclick = e => {
      if (e.target.id === "pt-more") {
        limit += pageSize;
        refresh(false,true);
        $$(".pt-item a",results)[limit-pageSize]?.focus({preventScroll:true});
        return;
      }
      const button = e.target.closest("[data-group]");
      if (!button) return;
      family.value = button.dataset.group;
      family.onchange(); family.focus();
    };
    results.onchange = e => {
      const {checked,dataset} = e.target;
      if (checked) chosen.add(dataset.choose); else chosen.delete(dataset.choose);
      selection();
      if (checked && chosen.size === 2 && e.target.matches(":focus-visible"))
        $("a",tray).focus({preventScroll:true});
    };
    tray.onclick = e => { if (e.target.dataset.remove) { chosen.delete(e.target.dataset.remove); selection(); } };
    configure(!!saved);
    refresh(false,true);
  }

  if (typeof module !== "undefined") module.exports = { labels, records, length, match, size, next, diagram, normalize, searchTerms, findParts, sheetExamples, measurementKeys, dimensionLabel, related, shapes, includesFamily };

  return async function parts(params) {
    const live = onScreen();
    const {installed,families,sources,jobs} = await api("/api/parts");
    if (!live()) return;
    if (installed === false) {
      main.innerHTML = `<h1>Parts &amp; materials</h1><p>Download this reference to identify parts, compare materials and print a measurement sheet offline.</p>
        <a class="btn primary" href="#/manage?cat=practical">Find it in Get Content</a>`;
      return;
    }
    main.className = "parts";
    const all = records(families);
    if (params.get("sheet") === "1") return sheet(all);
    if (!params.has("id")) return browse(families,all,jobs,params);
    const rows = params.get("id").split(",").map(id => all.find(r => r.id === id));
    if (rows.length > 2 || rows.some(r => !r) || new Set(rows).size !== rows.length) {
      main.innerHTML = `${back()}<p>That entry is unavailable in this edition.</p>`;
      return;
    }
    detail(rows,sources,all,jobs);
  };
})();
