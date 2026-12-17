"use strict";
// A small spreadsheet. The only expressions are numbers, arithmetic,
// parentheses, cell addresses and SUM. Never evaluate JavaScript.
function gridLetter(col) {
  let s = "";
  for (col++; col; col = Math.floor((col-1)/26)) s = String.fromCharCode(65+(col-1)%26) + s;
  return s;
}
const gridColumn = s => [...s].reduce((n,c) => n*26+c.charCodeAt(0)-64,0)-1;
const gridWidth = cells => cells.reduce((w,row) => Math.max(w,row.length),1);
function rectangle(cells) {
  const w = gridWidth(cells);
  return cells.map(row => row.length === w ? row : row.concat(Array(w-row.length).fill("")));
}
function gridRange(cells, range) {
  const match = /^([A-Z]{1,3})([1-9]\d*)(?::([A-Z]{1,3})([1-9]\d*))?$/.exec(range.toUpperCase().trim());
  if (!match) throw Error("#REF!");
  const left = gridColumn(match[1]), top = +match[2] - 1;
  const right = gridColumn(match[3] || match[1]), bottom = +(match[4] || match[2]) - 1;
  if (left > right || top > bottom || right >= cells[0].length || bottom >= cells.length) throw Error("#REF!");
  return { left, top, right, bottom };
}

function calculateGrid(cells) {
  cells = rectangle(cells);
  let visits = 0;
  const cache = new Map(), active = new Set();
  function number(v) {
    if (!Number.isFinite(+v)) throw Error("#VALUE!");
    return +v;
  }
  function cell(r, c) {
    if (++visits > 500000) throw Error("#LIMIT!");
    const key = r * cells[0].length + c;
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
          const range = take(/^[A-Z]{1,3}\d+:[A-Z]{1,3}\d+/);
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
        const ref = take(/^[A-Z]{1,3}\d+/);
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
    const { left, top, right, bottom } = gridRange(rows, b.range);
    rows = rows.slice(top, bottom + 1).map(row => row.slice(left, right + 1));
  }
  const line = (row, tag) => `<tr>${row.map(v => `<${tag}>${esc(v)}</${tag}>`).join("")}</tr>`;
  return `<table style="font-size:${Math.min(100, Math.max(62, 900 / rows[0].length))}%"><thead>${line(rows[0], "th")}</thead><tbody>${rows.slice(1).map(row => line(row, "td")).join("")}</tbody></table>`;
}

const tableAPI = "/api/saved/documents/table";
const spreadsheetFile = f => f.kind === "file" && /\.(csv|tsv|xlsx)$/i.test(f.path);
const tableExt = name => name.slice(name.lastIndexOf("."));
const tableStem = name => name.slice(0,-tableExt(name).length);
function exportTable(table, name, ext, folder) {
  return saveFileAs("Save sheet as " + ext.slice(1).toUpperCase(), name, ext,
    to => api(tableAPI,{...to,tables:[{name:table.name || "Sheet1",cells:table.cells}]}),folder);
}

async function editSpreadsheet(f,items,live) {
  let book;
  try { book = await api(tableAPI + "?id=" + encodeURIComponent(f.id)); }
  catch (err) {
    if (!live()) return;
    return previewFile(f,live,err.message);
  }
  if (!live()) return;
  const ext = tableExt(book.name), xlsx = ext.toLowerCase() === ".xlsx";
  main.className = "document-editor workbook";
  main.innerHTML = `${editorHeader(f,items)}
    <div class="row wrap editor-actions"><h1 class="grow">${esc(book.name)}</h1><button class="btn small" data-finder>${ic("folder","sm")}Show in Finder</button>
    <button class="btn small" data-copy>${ic("copy","sm")}Save a copy…</button><button class="btn small" data-export>${ic("download","sm")}${xlsx ? "Save sheet as CSV…" : "Save as XLSX…"}</button>
    <button class="btn small primary" data-print>Print / Save PDF</button></div>
    <div class="row tabs" ${xlsx ? "" : "hidden"}>${book.tables.map((t,i) => `<button class="chip" data-tab="${i}">${esc(t.name)}</button>`).join("")}</div>
    <section class="sheet-grid"></section>
    <p class="small muted">${xlsx ? "Editing cell contents. Dates and formatted numbers show their stored values. Open in a spreadsheet app for advanced formulas and formatting." : "Formulas are saved as text in the file. Other apps may calculate them when opened."}</p>`;
  wireEditorHeader();
  fileEditor.open(book);
  let table;
  function show(i) {
    if (table) arkFind.close();
    table = book.tables[i];
    $$("[data-tab]",main).forEach(b => b.classList.toggle("active",+b.dataset.tab === i));
    wireGrid($(".sheet-grid",main),table,fileEditor.change,book);
  }
  $$("[data-tab]",main).forEach(b => b.onclick = () => show(+b.dataset.tab));
  show(0);
  $("[data-finder]",main).onclick = () => fileEditor.flush().then(() => inFinder(f.id)).catch(documentError);
  $("[data-copy]",main).onclick = async () => {
    try {
      await fileEditor.flush();
      await saveFileAs("Save a copy",tableStem(book.name) + " copy",ext,to => api(documentsAPI,{...to,id:f.id,action:"copy"}),f.folder);
    } catch(e) { documentError(e); }
  };
  $("[data-export]",main).onclick = () => exportTable(table,tableStem(book.name),xlsx ? ".csv" : ".xlsx",f.folder).catch(documentError);
  $("[data-print]",main).onclick = () => printDocument({name:book.name,blocks:[{...table,kind:"grid"}]},{landscape:true}).catch(documentError);
}

function wireGrid(el,b,changed,book,folder) {
  const standalone = !!book;
  const examples = arkIdeas.pick("formula", 2).join(" and ");
  const undo = [], redo = [];
  let row = 0, col = 0, page = 0, active, bar, inputs, values, lastEdit;
  const pageSize = 60;
  const cell = (i,j) => b.cells[i]?.[j] ?? "";
  const addr = (i,j) => gridLetter(j) + (i+1);
  function snapshot() { return JSON.stringify({cells:b.cells,range:b.range}); }
  function remember(key) {
    if (key && key === lastEdit) return;
    lastEdit = key;
    redo.length = 0;
    undo.push(snapshot());
    while (undo.length > 1 && (undo.length > 50 || undo[0].length * undo.length > 4000000)) undo.shift();
  }
  function restore(from,to) {
    if (!from.length) return;
    to.push(snapshot());
    const prior = JSON.parse(from.pop());
    b.cells = prior.cells; b.range = prior.range;
    lastEdit = null; changed(); draw(); active.focus();
  }
  function valid(h,w) {
    if (h < 1 || w < 1) return false;
    if (standalone ? h > 2000 || w > 128 || h*w > 50000 : h > 200 || w > 26) {
      toast(standalone ? "Use up to 2,000 rows, 128 columns and 50,000 cells." : "Use up to 200 rows and 26 columns in a document.");
      return false;
    }
    return true;
  }
  function put(i,j,v) {
    while (b.cells.length <= i) b.cells.push([""]);
    const cells = b.cells[i];
    while (cells.length <= j) cells.push("");
    cells[j] = v;
  }
  function display(i,j) {
    const v = values[i]?.[j] ?? "";
    return v === "#ERROR!" ? cell(i,j) : v;
  }
  function calculate() {
    values = calculateGrid(b.cells);
    for (const input of inputs) {
      const i = +input.dataset.row, j = +input.dataset.col, raw = cell(i,j);
      const error = raw.startsWith("=") && values[i]?.[j] === "#ERROR!";
      const show = display(i,j);
      if (input !== document.activeElement) input.value = show;
      input.classList.toggle("number",show.trim() !== "" && Number.isFinite(+show));
      input.classList.toggle("formula",raw.startsWith("="));
      input.title = error ? "Open in a spreadsheet app to calculate this formula" : raw;
    }
    $("[data-size]",el).textContent = b.cells.length + " × " + gridWidth(b.cells);
    $("[data-undo]",el).disabled = !undo.length;
    $("[data-redo]",el).disabled = !redo.length;
  }
  let anchor, editing = false, extending = false;
  const bounds = () => ({
    top: Math.min(anchor?.[0] ?? row,row), bottom: Math.max(anchor?.[0] ?? row,row),
    left: Math.min(anchor?.[1] ?? col,col), right: Math.max(anchor?.[1] ?? col,col)
  });
  function highlight() {
    const {top,bottom,left,right} = bounds();
    for (const field of anchor ? inputs : $$(".in-range textarea",el)) {
      const i = +field.dataset.row, j = +field.dataset.col;
      field.parentNode.classList.toggle("in-range",!!anchor && i>=top && i<=bottom && j>=left && j<=right);
    }
    $("[data-address]",el).textContent = anchor ? addr(top,left)+":"+addr(bottom,right) : addr(row,col);
  }
  function focusCell(i,j,extend = false) {
    if (i < 0 || j < 0 || !valid(Math.max(b.cells.length,i+1),Math.max(gridWidth(b.cells),j+1))) return;
    if (!standalone && (i>=b.cells.length || j>=gridWidth(b.cells))) return;
    anchor = extend ? anchor || [row,col] : null;
    row=i; col=j;
    extending = extend;
    if (!$('[data-cell="'+addr(i,j)+'"]',el)) draw();
    const field = $('[data-cell="'+addr(i,j)+'"]',el);
    field.focus();
    field.scrollIntoView({block:"nearest",inline:"nearest"});
    extending = false;
    highlight();
  }
  function selectRange(i,j,endRow,endCol) {
    anchor = [i,j];
    focusCell(endRow,endCol,true);
  }
  el.findCells = (want,matches,limit) => {
    for (let i=0; i<b.cells.length; i++) for (let j=0; j<b.cells[i].length; j++) {
      if (matches.length >= limit) return;
      if ([cell(i,j),display(i,j)].some(v => v.toLocaleLowerCase().includes(want))) {
        matches.push({show() {
          focusCell(i,j);
          return active;
        }});
      }
    }
  };
  function changeRange(action) {
    const {top,bottom,left,right} = bounds();
    const down = action === "d", rightward = action === "r", fill = action === "enter";
    if (!valid(Math.max(bottom+1,b.cells.length),Math.max(right+1,gridWidth(b.cells)))) return;
    if (down && top === bottom && !top || rightward && left === right && !left) return;
    // Typing a value and applying it to the range is one undo step.
    const value = cell(row,col);
    if (!fill || !lastEdit) remember();
    lastEdit = null;
    for (let i=top; i<=bottom; i++) for (let j=left; j<=right; j++) {
      if (down && i===top && top!==bottom || rightward && j===left && left!==right) continue;
      const r = down ? top - Number(top===bottom) : i, c = rightward ? left - Number(left===right) : j;
      if (fill) put(i,j,value);
      else if (down || rightward) put(i,j,shiftGridFormula(cell(r,c),i-r,j-c));
      else if (cell(i,j)) put(i,j,"");
    }
    editing = false;
    active.value = bar.value = cell(row,col);
    active.select();
    calculate(); changed();
  }
  el.editorCommand = key => {
    if (document.activeElement !== active && document.activeElement !== bar) return false;
    if (key === "z") restore(undo,redo);
    else if (key === "y" || key === "shift+z") restore(redo,undo);
    else if (document.activeElement !== active || editing) return key === "r";
    else if (key === "a") selectRange(0,0,b.cells.length-1,gridWidth(b.cells)-1);
    else if (key === "d" || key === "r") changeRange(key);
    else return false;
    return true;
  };
  function gridKeys(e) {
    if (e.target !== bar && !e.target.dataset.cell || e.isComposing) return;
    const mod = e.ctrlKey || e.metaKey, key = e.key;
    if (mod && !e.altKey && el.editorCommand((e.shiftKey ? "shift+" : "")+key.toLowerCase())) return e.preventDefault();
    if (key === "Escape") {
      if (lastEdit) restore(undo,redo);
      else if (editing || anchor || e.target === bar) { editing = false; focusCell(row,col); active.select(); }
      else return;
      return e.preventDefault();
    }
    const n = b.cells.length, w = gridWidth(b.cells);
    if ((e.altKey || e.ctrlKey) && standalone && ["PageUp","PageDown"].includes(key)) {
      e.preventDefault();
      const next = book.tables.indexOf(b) + (key === "PageUp" ? -1 : 1);
      const tab = $('[data-tab="'+next+'"]',main);
      if (tab) { tab.click(); $(".selected textarea",el).focus(); }
      return;
    }
    if (e.altKey && key === "Enter") {
      e.preventDefault(); document.execCommand("insertText",false,"\n"); return;
    }
    if (mod && !e.shiftKey && key === "Enter") {
      e.preventDefault();
      if (anchor) changeRange("enter");
      else { editing = false; active.focus(); active.select(); lastEdit = null; }
      return;
    }
    if (e.altKey || mod && key === "Enter") return;
    if (key === "Enter" || key === "Tab" && e.target !== bar && !mod) {
      const dir = e.shiftKey ? -1 : 1;
      let i=row, j=col;
      if (key === "Enter") i+=dir;
      else {
        j+=dir;
        const width = $("thead tr",el).cells.length-1;
        if (j<0 || j>=width) { i+=dir; j=j<0 ? width-1 : 0; }
      }
      if (i<0 || !standalone && i>=n) return;
      e.preventDefault(); focusCell(i,j); return;
    }
    if (e.target === bar) return;
    if (key === "F2") {
      e.preventDefault(); editing=true; active.setSelectionRange(active.value.length,active.value.length); return;
    }
    if (editing && !["ArrowDown","ArrowUp","PageUp","PageDown"].includes(key)) return;
    if (key === " " && (e.ctrlKey || e.shiftKey)) {
      e.preventDefault();
      if (e.ctrlKey) selectRange(0,col,n-1,col);
      else selectRange(row,0,row,w-1);
      return;
    }
    if (key === "Delete" || key === "Backspace") {
      e.preventDefault(); changeRange("clear"); return;
    }
    let i=row, j=col;
    switch (key) {
      case "ArrowDown": i=mod ? n-1 : i+1; break;
      case "ArrowUp": i=mod ? 0 : i-1; break;
      case "ArrowRight": j=mod ? w-1 : j+1; break;
      case "ArrowLeft": j=mod ? 0 : j-1; break;
      case "Home": j=0; if (mod) i=0; break;
      case "End": j=w-1; if (mod) i=n-1; break;
      case "PageDown": i=Math.min(n-1,i+pageSize); break;
      case "PageUp": i=Math.max(0,i-pageSize); break;
      default: return;
    }
    e.preventDefault(); focusCell(i,j,e.shiftKey);
  }
  function copyCells(e) {
    if (e.target !== active || editing) return;
    const {top,bottom,left,right} = bounds();
    const rows = [];
    for (let i=top; i<=bottom; i++) {
      const line = [];
      for (let j=left; j<=right; j++) line.push(cell(i,j));
      rows.push(line);
    }
    e.preventDefault();
    e.clipboardData.setData("text/plain",gridClipboard(rows));
    if (e.type === "cut") changeRange("clear");
  }
  el.oncopy = el.oncut = copyCells;
  el.onkeydown = gridKeys;
  el.onmousedown = e => {
    if (!e.target.dataset.cell) return;
    if (e.shiftKey) {
      e.preventDefault();
      focusCell(+e.target.dataset.row,+e.target.dataset.col,true);
    } else if (anchor) { anchor=null; highlight(); }
  };
  el.ondblclick = e => { if (e.target === active) editing = true; };
  el.onpaste = e => {
    if (!e.target.dataset.cell || editing) return;
    const text=e.clipboardData.getData("text/plain");
    if (!text) return;
    e.preventDefault();
    const data = parseGridClipboard(text);
    const {top,left} = bounds();
    const h=Math.max(b.cells.length,top+data.length), width=Math.max(gridWidth(b.cells),left+gridWidth(data));
    if (!valid(h,width)) return;
    remember();
    data.forEach((line,i) => line.forEach((v,j) => put(top+i,left+j,v)));
    if (!standalone) b.cells = rectangle(b.cells);
    row=top; col=left;
    changed(); draw(); active.focus();
  };
  function draw() {
    if (!extending) anchor = null;
    editing = false;
    const n = b.cells.length, w = gridWidth(b.cells);
    const height = standalone ? Math.min(2000,Math.max(40,n+1,row+1)) : n;
    const width = standalone ? Math.min(128,Math.max(12,w+1,col+1)) : w;
    row = Math.min(row,height-1); col = Math.min(col,width-1);
    page = Math.floor(row/pageSize)*pageSize;
    const end = Math.min(height,page+pageSize);
    const columns = Array.from({length:width},(_,i) => i);
    el.innerHTML = `<div class="sheet-tools">
      <button class="btn small" data-undo title="${editorKeys("Undo (Mod+Z)")}">${ic("undo","sm")}Undo</button><button class="btn small" data-redo title="${editorKeys("Redo (Mod+Shift+Z)")}">${ic("redo","sm")}Redo</button>
      ${["Add row","Add column","Remove last row","Remove last column"].map((label,i) => `<button class="btn small ${i>=2 ? "danger" : ""}" data-grid="${i}">${i>=2 ? ic("trash","sm") : ic("plus","sm")}${label}</button>`).join("")}
      <span class="grow"></span><span class="small muted" data-size></span></div>
      <div class="formula-bar"><b data-address>${addr(row,col)}</b><i>fx</i><textarea rows="1" aria-label="Cell value or formula" placeholder="Enter a value or formula"></textarea></div>
      <div class="grid-scroll"><table><thead><tr><th></th>${columns.map(j => `<th>${gridLetter(j)}</th>`).join("")}</tr></thead>
      <tbody>${Array.from({length:end-page},(_,k) => k+page).map(i => `<tr><th>${i+1}</th>${columns.map(j => `<td><textarea rows="1" spellcheck="false" wrap="off" aria-label="${addr(i,j)}" data-cell="${addr(i,j)}" data-row="${i}" data-col="${j}"></textarea></td>`).join("")}</tr>`).join("")}</tbody></table></div>
      <div class="row small muted">${height > pageSize ? `<button class="btn small" data-prev ${page ? "" : "disabled"}>Previous</button>Rows ${page+1}–${end}<button class="btn small" data-next ${end === height ? "disabled" : ""}>Next</button>` : ""}
      <span class="grow">Paste cells or try ${esc(examples)}. Tab moves across and Enter moves down.</span></div>
      ${standalone ? "" : `<div class="row"><label>Print range <input aria-label="Table range" size="10" placeholder="A1:C4" value="${esc(b.range)}" data-range></label>
      <button class="btn small" data-use>Use range</button><button class="btn small" data-all>Whole table</button>
      <span class="grow small">${esc(b.range || "All cells")}</span>
      <button class="btn small" data-csv>Save as CSV…</button><button class="btn small" data-xlsx>Save as XLSX…</button></div>`}`;
    active = $('[data-cell="'+addr(row,col)+'"]',el);
    active.closest("td").classList.add("selected");
    bar = $(".formula-bar textarea",el);
    bar.value = cell(row,col);
    inputs = $$("[data-cell]",el);
    calculate();
    for (const field of inputs) field.onfocus = e => {
      const input=e.target;
      if (!input.dataset.cell) return;
      active.closest("td").classList.remove("selected");
      active = input;
      input.closest("td").classList.add("selected");
      row = +input.dataset.row; col = +input.dataset.col;
      editing = false;
      if (!extending && anchor) { anchor=null; highlight(); }
      $("[data-address]",el).textContent = addr(row,col);
      input.value = bar.value = cell(row,col);
      input.select();
      lastEdit = null;
    };
    for (const field of inputs) field.onblur = () => { field.value = display(+field.dataset.row,+field.dataset.col); };
    bar.onfocus = () => { lastEdit = null; };
    el.oninput = e => {
      if (!e.target.dataset.cell && e.target !== bar) return;
      if (!valid(Math.max(b.cells.length,row+1),Math.max(gridWidth(b.cells),col+1))) {e.target.value = cell(row,col); return;}
      editing = true;
      remember(addr(row,col));
      put(row,col,e.target.value);
      if (e.target !== bar) bar.value = e.target.value;
      calculate(); changed();
    };
    $("[data-undo]",el).onclick = () => restore(undo,redo);
    $("[data-redo]",el).onclick = () => restore(redo,undo);
    if (height>pageSize) {
      $("[data-prev]",el).onclick = () => focusCell(page-pageSize,col);
      $("[data-next]",el).onclick = () => focusCell(page+pageSize,col);
    }
    $$("[data-grid]",el).forEach(btn => btn.onclick = async () => {
      const a=+btn.dataset.grid, n=b.cells.length, w=gridWidth(b.cells);
      const h=n+[1,0,-1,0][a], width=w+[0,1,0,-1][a];
      if (!valid(h,width)) return;
      if (a>=2 && !await modal({title:btn.textContent+"?",body:"This removes its values. Formula references stay in place.",ok:"Remove",danger:true})) return;
      remember();
      if (a===0) b.cells.push(Array(w).fill(""));
      if (a===1) b.cells.forEach((_,i) => put(i,w,""));
      if (a===2) b.cells.pop();
      if (a===3) b.cells.forEach(line => {if (line.length===w) line.pop();});
      try {if (b.range) gridRange(b.cells,b.range);} catch {b.range="";}
      row = a===0 ? h-1 : Math.min(row,h-1);
      col = a===1 ? width-1 : Math.min(col,width-1);
      changed(); draw(); active.focus();
    });
    if (!standalone) {
      $("[data-use]",el).onclick = () => {
        const range=$("[data-range]",el).value.toUpperCase().trim();
        try {gridRange(b.cells,range);} catch {return toast("Enter a range within the table, like A1:B3.");}
        remember(); b.range=range; changed(); draw();
      };
      $("[data-all]",el).onclick = () => {remember(); b.range=""; changed(); draw();};
      for (const ext of ["csv","xlsx"]) $("[data-"+ext+"]",el).onclick = () => exportTable(b,"Table","."+ext,folder).catch(documentError);
    }
  }
  draw();
}

// Only adjust relative addresses in the arithmetic formulas Ark understands.
function shiftGridFormula(value,dr,dc) {
  if (!value.startsWith("=")) return value;
  const ref = /\b([a-z]{1,3})([1-9]\d*)\b(?!\s*\()/gi;
  const arithmetic = value.slice(1).replace(ref,"").replace(/\bSUM\b/gi,"");
  if (/[^\d.\s+*/(),:-]/.test(arithmetic)) return value;
  return value.replace(ref,(_,letters,n) =>
    gridLetter(gridColumn(letters.toUpperCase()) + dc) + (+n+dr));
}

function gridClipboard(rows) {
  return rows.map(row => row.map(v => /[\n\r\t"]/.test(v) || (!v && row.length === 1) ? '"' + v.replaceAll('"','""') + '"' : v).join("\t")).join("\n");
}

// Excel and Numbers quote multiline cells in the plain-text clipboard.
function parseGridClipboard(text) {
  const rows = [[]];
  text = text.replace(/\r\n?/g,"\n").replace(/\n$/,"");
  let value = "", quoted = false;
  for (let i=0; i<text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c !== '"') value += c;
      else if (text[i+1] === '"') { value += c; i++; }
      else quoted = false;
    } else if (c === '"' && !value && text.indexOf('"',i+1)>=0) quoted = true;
    else if (c === "\t" || c === "\n") {
      rows.at(-1).push(value); value = "";
      if (c === "\n") rows.push([]);
    } else value += c;
  }
  rows.at(-1).push(value);
  return rows;
}
