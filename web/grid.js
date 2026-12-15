"use strict";
// A small spreadsheet. The only expressions are numbers, arithmetic,
// parentheses, cell addresses and SUM. Never evaluate JavaScript.
const gridLetter = col => String.fromCharCode(65 + col);
function gridRange(cells, range) {
  const match = /^([A-Z])([1-9]\d*)(?::([A-Z])([1-9]\d*))?$/.exec(range.toUpperCase().trim());
  if (!match) throw Error("#REF!");
  const left = match[1].charCodeAt(0) - 65, top = +match[2] - 1;
  const right = (match[3] || match[1]).charCodeAt(0) - 65, bottom = +(match[4] || match[2]) - 1;
  if (left > right || top > bottom || right >= cells[0].length || bottom >= cells.length) throw Error("#REF!");
  return { left, top, right, bottom };
}

function calculateGrid(cells) {
  const cache = new Map(), active = new Set();
  function number(v) {
    if (!Number.isFinite(+v)) throw Error("#VALUE!");
    return +v;
  }
  function cell(r, c) {
    const key = r * 26 + c;
    if (active.has(key)) throw Error("#CYCLE!");
    if (cache.has(key)) {
      const value = cache.get(key);
      if (value instanceof Error) throw value;
      return value;
    }
    const source = cells[r][c];
    if (!source.startsWith("=")) return source;
    if (active.size > 128 || source.length > 1024) throw Error("#LIMIT!");
    active.add(key);
    try {
      const value = formula(source.slice(1).toUpperCase());
      cache.set(key, value);
      return value;
    } catch (e) { cache.set(key, e); throw e; }
    finally { active.delete(key); }
  }
  function formula(src) {
    let tail = src.trim();
    function take(re) {
      const m = re.exec(tail);
      if (!m) return "";
      tail = tail.slice(m[0].length).trimStart();
      return m[0];
    }
    function atom() {
      if (take(/^-/)) return -atom();
      if (take(/^\+/)) return atom();
      if (take(/^\(/)) {
        const v = sum();
        if (take(/^\)/)) return v;
      } else if (take(/^SUM\s*\(/)) {
        let total = 0;
        do {
          const range = take(/^[A-Z]\d+:[A-Z]\d+/);
          if (!range) total += sum();
          else {
            const { left, top, right, bottom } = gridRange(cells, range);
            for (let i = top; i <= bottom; i++) for (let j = left; j <= right; j++) {
              const v = cell(i, j);
              if (Number.isFinite(+v)) total += +v;
            }
          }
        } while (take(/^,/));
        if (take(/^\)/)) return total;
      } else {
        const ref = take(/^[A-Z]\d+/);
        if (ref) {
          const { top, left } = gridRange(cells, ref);
          return number(cell(top, left));
        }
        const n = take(/^(?:\d+\.?\d*|\.\d+)/);
        if (n) return +n;
      }
      throw Error("#ERROR!");
    }
    function product() {
      let v = atom(), op;
      while ((op = take(/^[*/]/))) {
        const rhs = atom();
        if (op === "/" && !rhs) throw Error("#DIV/0!");
        v = op === "*" ? v * rhs : v / rhs;
      }
      return v;
    }
    function sum() {
      let v = product(), op;
      while ((op = take(/^[+-]/))) v += (op === "+" ? 1 : -1) * product();
      return v;
    }
    const result = sum();
    if (tail) throw Error("#ERROR!");
    return number(result);
  }
  return cells.map((row, i) => row.map((_, j) => {
    try {
      const value = cell(i, j);
      return typeof value === "number" ? String(+value.toPrecision(12)) : value;
    } catch (e) { return e.message.startsWith("#") ? e.message : "#ERROR!"; }
  }));
}

function gridTable(b) {
  let rows = calculateGrid(b.cells);
  if (b.range) {
    const { left, top, right, bottom } = gridRange(b.cells, b.range);
    rows = rows.slice(top, bottom + 1).map(row => row.slice(left, right + 1));
  }
  const line = (row, tag) => `<tr>${row.map(v => `<${tag}>${esc(v)}</${tag}>`).join("")}</tr>`;
  return `<table style="font-size:${Math.min(100, Math.max(62, 900 / rows[0].length))}%"><thead>${line(rows[0], "th")}</thead><tbody>${rows.slice(1).map(row => line(row, "td")).join("")}</tbody></table>`;
}

function gridEditor(b) {
  return `<div class="small muted">Paste tab-separated cells or try =SUM(B2:B4) and =A2*3. The first included row repeats as a header.</div>
    <div class="grid-scroll"><table><thead><tr><th></th>${b.cells[0].map((_, j) => `<th>${gridLetter(j)}</th>`).join("")}</tr></thead>
    <tbody>${b.cells.map((row, i) => `<tr><th>${i + 1}</th>${row.map((v, j) => `<td><input aria-label="${gridLetter(j)}${i + 1}" data-cell="${i},${j}" value="${esc(v)}"><output></output></td>`).join("")}</tr>`).join("")}</tbody></table></div>
    <div class="row">${["Add row","Remove row","Add column","Remove column"].map((label, i) => `<button class="btn small" data-grid="${i}">${label}</button>`).join("")}</div>
    <div class="row"><label>Include <input aria-label="Table range" size="10" placeholder="A1:C4" value="${esc(b.range)}" data-range></label>
    <button class="btn small" data-grid="4">Use range</button><button class="btn small" data-grid="5">Whole table</button>
    <b class="small">${esc(b.range || "All cells")}</b></div>`;
}
function wireGrid(el, b, changed, redraw) {
  const rows = b.cells;
  function calculate() {
    const values = calculateGrid(rows);
    $$("[data-cell]", el).forEach(input => {
      const [i,j] = input.dataset.cell.split(",").map(Number);
      input.nextElementSibling.textContent = rows[i][j].startsWith("=") ? values[i][j] : "";
    });
  }
  calculate();
  el.oninput = e => {
    if (!e.target.dataset.cell) return;
    const [i,j] = e.target.dataset.cell.split(",").map(Number);
    rows[i][j] = e.target.value;
    calculate(); changed();
  };
  function resize(h, w) {
    if (h < 1 || w < 1 || h > 200 || w > 26) { toast("Use 1–200 rows and 1–26 columns."); return false; }
    while (rows.length < h) rows.push([]);
    rows.length = h;
    for (const row of rows) {
      while (row.length < w) row.push("");
      row.length = w;
    }
    try { if (b.range) gridRange(rows, b.range); } catch { b.range = ""; }
    return true;
  }
  el.onpaste = e => {
    if (!e.target.dataset.cell) return;
    const text = e.clipboardData.getData("text/plain");
    if (!/[\t\n\r]/.test(text)) return;
    e.preventDefault();
    const [i,j] = e.target.dataset.cell.split(",").map(Number);
    const data = text.replace(/\r\n?/g,"\n").replace(/\n$/, "").split("\n").map(line => line.split("\t"));
    if (!resize(Math.max(rows.length, i + data.length), Math.max(rows[0].length, ...data.map(row => row.length + j)))) return;
    data.forEach((row, y) => row.forEach((v, x) => { rows[i+y][j+x] = v; }));
    changed(); redraw();
  };
  $$("[data-grid]", el).forEach(btn => btn.onclick = async () => {
    const action = +btn.dataset.grid;
    if (action < 4) {
      if (action % 2 && !await modal({ title: btn.textContent + "?", body: "This removes the last one and its values.", ok: "Remove", danger: true })) return;
      if (!resize(rows.length + [1,-1,0,0][action], rows[0].length + [0,0,1,-1][action])) return;
    } else {
      const range = $("[data-range]", el).value.toUpperCase().trim();
      if (action === 4) {
        try { gridRange(rows, range); } catch { toast("Enter a range within the table, like A1:B3."); return; }
      }
      b.range = action === 4 ? range : "";
    }
    changed(); redraw();
  });
}
