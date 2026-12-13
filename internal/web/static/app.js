// rawflow – Oberfläche. Bewusst ohne Framework: ein paar fetch-Aufrufe und DOM-Updates.
const $ = (sel) => document.querySelector(sel);
const events = {}; // Datum → Eventname

async function api(path, body) {
  const res = await fetch(path, body === undefined ? {} : {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

const fmtBytes = (n) => {
  const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(i ? 1 : 0)} ${u[i]}`;
};
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));

// --- Tabs ---
document.querySelectorAll('nav button').forEach((b) => b.addEventListener('click', () => {
  document.querySelectorAll('nav button').forEach((x) => x.classList.toggle('active', x === b));
  $('#tab-import').hidden = b.dataset.tab !== 'import';
  $('#tab-settings').hidden = b.dataset.tab !== 'settings';
}));

// --- Ordnervorlagen (Presets, angelehnt an Immichs Storage-Template-Auswahl) ---
const PRESETS = [
  '{Kamera}\\{Jahr}\\{Datum} {Event}\\RAW',
  '{Kamera}\\{Jahr}\\{Monat}\\{Datum} {Event}\\RAW',
  '{Kamera}\\{Datum} {Event}\\RAW',
  '{Jahr}\\{Datum} {Event}\\RAW',
  '{Jahr}\\{Datum} {Event}\\{Kamera}\\RAW',
  '{Jahr}\\{Jahr}-{Monat}\\{Datum} {Event}\\RAW',
  '{Jahr}\\{MonatName}\\{Datum} {Event}\\RAW',
  '{Jahr}\\{Monat}\\{Tag}\\RAW',
];
const CUSTOM = '__custom__';
const MONTHS = ['Januar', 'Februar', 'März', 'April', 'Mai', 'Juni', 'Juli', 'August', 'September', 'Oktober', 'November', 'Dezember'];

// Gleiche Logik wie RenderTemplate in Go – nur für die Vorschau im Browser.
function renderExample(tpl) {
  const f = $('#settings');
  const v = { Kamera: 'Fujifilm X-T2', Jahr: '2024', Monat: '07', MonatName: MONTHS[6], Tag: '13', Datum: '2024-07-13', Event: 'Wanderung' };
  const parts = tpl.split(/[\\/]+/)
    .map((seg) => seg.replace(/\{(\w+)\}/g, (m, k) => v[k] ?? m).replace(/\s+/g, ' ').replace(/^[ \-_.]+|[ \-_.]+$/g, ''))
    .filter(Boolean);
  const root = f.workDir.value || 'Arbeitsordner';
  const photoDir = [root, ...parts].join('\\');
  const parent = [root, ...parts.slice(0, -1)].join('\\'); // Ordner, in dem Video/Export daneben landen
  const video = f.videoFolder.value.trim();
  const exp = f.exportFolder.value.trim();
  return [
    `${photoDir}\\DSCF1234.RAF`,
    `${photoDir}\\DSCF1234.JPG`,
    `${video ? `${parent}\\${video}` : photoDir}\\DSCF1235.MOV`,
    exp ? `${parent}\\${exp}\\   (leer, für Lightroom-Exporte)` : null,
  ].filter(Boolean).join('\n');
}

function setupPresets() {
  const sel = $('#template-preset');
  sel.innerHTML = PRESETS.map((p, i) => `<option value="${i}">${esc(p)}${i === 0 ? '  (Standard)' : ''}</option>`).join('') +
    `<option value="${CUSTOM}">Eigene …</option>`;
  const input = $('#settings').template;
  const update = () => { $('#template-example').textContent = renderExample(input.value); };
  sel.onchange = () => {
    const custom = sel.value === CUSTOM;
    $('#template-custom').hidden = !custom;
    if (!custom) input.value = PRESETS[sel.value];
    update();
  };
  input.oninput = update;
  for (const k of ['workDir', 'videoFolder', 'exportFolder']) $('#settings')[k].addEventListener('input', update);
}

function selectPreset(tpl) {
  const i = PRESETS.indexOf(tpl);
  $('#template-preset').value = i >= 0 ? String(i) : CUSTOM;
  $('#template-custom').hidden = i >= 0;
  $('#template-example').textContent = renderExample(tpl);
}

// --- Einstellungen ---
let config = {};
function cameraRow(model = '', name = '') {
  const tr = document.createElement('tr');
  tr.innerHTML = `<td><input class="cam-model" value="${esc(model)}"></td>
    <td><input class="cam-name" value="${esc(name)}"></td>
    <td><button type="button">✕</button></td>`;
  tr.querySelector('button').onclick = () => tr.remove();
  $('#cameras tbody').append(tr);
}
async function loadConfig() {
  config = await api('/api/config');
  const f = $('#settings');
  for (const k of ['source', 'workDir', 'template', 'videoFolder', 'exportFolder', 'archiveDir']) f[k].value = config[k] || '';
  f.noEventGrouping.value = config.noEventGrouping || 'month';
  selectPreset(f.template.value);
  $('#cameras tbody').innerHTML = '';
  Object.entries(config.cameras || {}).sort().forEach(([m, n]) => cameraRow(m, n));
  if (!$('#source').value) $('#source').value = config.source || '';
}
$('#add-camera').onclick = () => cameraRow();
$('#settings').onsubmit = async (e) => {
  e.preventDefault();
  const f = e.target;
  const cameras = {};
  document.querySelectorAll('#cameras tbody tr').forEach((tr) => {
    const m = tr.querySelector('.cam-model').value.trim();
    if (m) cameras[m] = tr.querySelector('.cam-name').value.trim();
  });
  try {
    config = await api('/api/config', {
      source: f.source.value.trim(), workDir: f.workDir.value.trim(),
      template: f.template.value.trim(), archiveDir: f.archiveDir.value.trim(), cameras,
      videoFolder: f.videoFolder.value.trim(), exportFolder: f.exportFolder.value.trim(),
      noEventGrouping: f.noEventGrouping.value,
    });
    $('#saved').textContent = 'Gespeichert.';
  } catch (err) { $('#saved').textContent = err.message; }
  setTimeout(() => ($('#saved').textContent = ''), 3000);
};

// --- Laufwerke ---
// Gefundene Karten (Laufwerke mit DCIM-Ordner) werden als Vorschläge im
// Quellfeld angezeigt (<datalist>). Freie Eingabe bleibt möglich.
async function loadDrives() {
  const drives = await api('/api/drives');
  $('#drives').innerHTML = drives.map((d) => `<option value="${esc(d)}">Kamerakarte</option>`).join('');
  const src = $('#source');
  // Genau eine Karte gefunden und Feld leer oder mit einem nicht mehr vorhandenen Laufwerk → automatisch eintragen.
  if (drives.length === 1 && (!src.value || src.dataset.auto === '1')) {
    src.value = drives[0];
    src.dataset.auto = '1';
  }
  $('#scan-info').textContent = drives.length
    ? `${drives.length} Karte${drives.length > 1 ? 'n' : ''} gefunden.`
    : 'Keine Karte gefunden – Pfad eingeben oder Karte einstecken und ↻ drücken.';
}
$('#source').oninput = (e) => { delete e.target.dataset.auto; };
$('#refresh-drives').onclick = loadDrives;

// --- Vorschau als Explorer-Baum ---
// Der Baum zeigt genau die Ordner, die beim Import entstehen. Die Einheit, die man
// verschiebt, ist ein Aufnahmetag. events (Datum → Eventname) ist der einzige Zustand,
// der an den Server geht; der Server rechnet daraus die Ordner, wir zeichnen sie nur.
let lastPlan = null;
const selected = new Set();   // ausgewählte Tage (YYYY-MM-DD)
const collapsed = new Set();  // eingeklappte Ordner (Pfad)
const openDays = new Set();   // aufgeklappte Tage (Dateiliste sichtbar)
let visibleDays = [];         // Reihenfolge der Tage im Baum, für Shift-Klick
let anchor = null;            // letzter angeklickter Tag, für Shift-Klick

const WEEKDAYS = ['So', 'Mo', 'Di', 'Mi', 'Do', 'Fr', 'Sa'];
function fmtDay(d) {
  const [y, m, dd] = d.split('-');
  return `${WEEKDAYS[new Date(+y, +m - 1, +dd).getDay()]}, ${dd}.${m}.${y}`;
}

const ICON_FOLDER = '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M1.5 3.5h4.2l1.5 1.6h7.3v7.4h-13z" fill="currentColor" fill-opacity=".18" stroke="currentColor" stroke-linejoin="round"/></svg>';
const ICON_DAY = '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><rect x="2.5" y="3.5" width="11" height="10" rx="1.5" fill="none" stroke="currentColor"/><path d="M2.5 6.5h11M5.5 2v3M10.5 2v3" stroke="currentColor"/></svg>';

async function refreshPlan() {
  renderPlan(await api('/api/plan', { events }));
}

function assign(dates, name) {
  for (const d of dates) {
    if (name) events[d] = name; else delete events[d];
  }
  refreshPlan();
}

function renameEvent(oldName, newName) {
  newName = newName.trim();
  if (!newName || newName === oldName) return renderPlan(lastPlan);
  for (const d of Object.keys(events)) if (events[d] === oldName) events[d] = newName;
  refreshPlan();
}

// Aus den flachen Dateien einen Baum bauen: Ordner → Unterordner → Tage → Dateien.
function buildTree(plan) {
  const mk = (name, path) => ({ name, path, children: new Map(), days: new Map(), leaf: false, event: '', files: 0, subs: new Set() });
  const root = mk(plan.root, '');
  for (const it of plan.items || []) {
    let node = root;
    node.files++;
    for (const part of it.folder.split(/[\\/]/).filter((p) => p && p !== '.')) {
      if (!node.children.has(part)) node.children.set(part, mk(part, `${node.path}\\${part}`));
      node = node.children.get(part);
      node.files++;
    }
    node.leaf = true;
    node.event = it.event || '';
    const parts = it.dest.split(/[\\/]/);
    node.subs.add(parts[parts.length - 2]); // RAW, Video, …
    if (!node.days.has(it.date)) node.days.set(it.date, { date: it.date, key: `${node.path}|${it.date}`, files: [], bytes: 0, parent: node });
    const day = node.days.get(it.date);
    day.files.push(it);
    day.bytes += it.size;
  }
  return root;
}

function row(cls, depth, html) {
  const el = document.createElement('div');
  el.className = `node ${cls}`;
  el.style.paddingLeft = `${depth * 20 + 8}px`;
  el.innerHTML = html;
  return el;
}

// Ziehen und Ablegen: Ablage auf einem Ordner (oder einem Tag darin) verschiebt die Tage dorthin.
// Event-Ordner → Tage bekommen dieses Event. Monats-/Jahresordner → Tage verlieren ihr Event.
function dropTarget(el, node) {
  el.addEventListener('dragover', (e) => { e.preventDefault(); el.classList.add('drop'); });
  el.addEventListener('dragleave', () => el.classList.remove('drop'));
  el.addEventListener('drop', (e) => {
    e.preventDefault();
    el.classList.remove('drop');
    const dates = JSON.parse(e.dataTransfer.getData('text/plain') || '[]');
    if (dates.length) assign(dates, node.leaf ? node.event : '');
  });
}

function folderRow(node, depth) {
  const isOpen = !collapsed.has(node.path);
  const subs = node.leaf ? [...node.subs, config.exportFolder].filter(Boolean) : [];
  const el = row(`folder${node.event ? ' event' : ''}`, depth, `
    <span class="chev">${isOpen ? '▾' : '▸'}</span>${ICON_FOLDER}
    <span class="label" title="${node.event ? 'Doppelklick zum Umbenennen' : ''}">${esc(node.name)}</span>
    ${subs.length ? `<span class="subs">${esc([...new Set(subs)].join(' · '))}</span>` : ''}
    <span class="meta">${node.files} Dateien</span>`);
  el.querySelector('.chev').onclick = () => {
    if (isOpen) collapsed.add(node.path); else collapsed.delete(node.path);
    renderPlan(lastPlan);
  };
  if (node.event) {
    el.querySelector('.label').ondblclick = () => {
      const label = el.querySelector('.label');
      label.innerHTML = `<input value="${esc(node.event)}">`;
      const input = label.querySelector('input');
      input.focus();
      input.select();
      input.onkeydown = (e) => {
        if (e.key === 'Enter') input.blur();
        if (e.key === 'Escape') { input.onblur = null; renderPlan(lastPlan); }
      };
      input.onblur = () => renameEvent(node.event, input.value);
    };
  }
  dropTarget(el, node);
  return el;
}

function dayRow(day, depth) {
  visibleDays.push(day.date);
  const dupes = day.files.filter((f) => f.status === 'vorhanden').length;
  const isOpen = openDays.has(day.key);
  const el = row(`day${selected.has(day.date) ? ' sel' : ''}`, depth, `
    <span class="chev">${isOpen ? '▾' : '▸'}</span>${ICON_DAY}
    <span class="label">${fmtDay(day.date)}</span>
    ${dupes ? `<span class="subs">${dupes} schon vorhanden</span>` : ''}
    <span class="meta">${day.files.length} Dateien · ${fmtBytes(day.bytes)}</span>`);
  el.draggable = true;
  el.querySelector('.chev').onclick = (e) => {
    e.stopPropagation();
    if (isOpen) openDays.delete(day.key); else openDays.add(day.key);
    renderPlan(lastPlan);
  };
  // Auswahl wie im Explorer: Klick = nur dieser, Strg = umschalten, Shift = Bereich.
  el.onclick = (e) => {
    if (e.shiftKey && anchor) {
      const a = visibleDays.indexOf(anchor);
      const b = visibleDays.indexOf(day.date);
      if (!e.ctrlKey && !e.metaKey) selected.clear();
      visibleDays.slice(Math.min(a, b), Math.max(a, b) + 1).forEach((d) => selected.add(d));
    } else if (e.ctrlKey || e.metaKey) {
      if (selected.has(day.date)) selected.delete(day.date); else selected.add(day.date);
      anchor = day.date;
    } else {
      selected.clear();
      selected.add(day.date);
      anchor = day.date;
    }
    renderPlan(lastPlan);
  };
  el.addEventListener('dragstart', (e) => {
    // Ein nicht ausgewählter Tag wird allein gezogen, sonst die ganze Auswahl.
    if (!selected.has(day.date)) { selected.clear(); selected.add(day.date); anchor = day.date; }
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', JSON.stringify([...selected]));
  });
  dropTarget(el, day.parent);
  return el;
}

function fileRow(f, depth) {
  const sub = f.dest.split(/[\\/]/).slice(-2, -1)[0];
  return row('file', depth, `
    <span class="chev"></span><span class="label">${esc(f.name)}</span>
    <span class="subs">${esc(sub)}${f.dateFromFile ? ' · Datum aus Datei' : ''}</span>
    <span class="meta status-${f.status}">${f.status === 'neu' ? fmtBytes(f.size) : f.status}</span>`);
}

function renderNode(node, depth, box) {
  box.append(folderRow(node, depth));
  if (collapsed.has(node.path)) return;
  for (const child of [...node.children.values()].sort((a, b) => a.name.localeCompare(b.name))) {
    renderNode(child, depth + 1, box);
  }
  for (const day of [...node.days.values()].sort((a, b) => a.date.localeCompare(b.date))) {
    box.append(dayRow(day, depth + 1));
    if (openDays.has(day.key)) day.files.forEach((f) => box.append(fileRow(f, depth + 2)));
  }
}

function updateToolbar() {
  const n = selected.size;
  $('#sel-info').textContent = n ? `${n} Tag${n > 1 ? 'e' : ''} ausgewählt` : '';
  $('#new-folder').disabled = n === 0;
  $('#remove-folder').disabled = ![...selected].some((d) => events[d]);
}

$('#new-folder').onclick = () => {
  $('#new-folder-form').hidden = false;
  $('#new-folder-name').value = '';
  $('#new-folder-name').focus();
};
$('#new-folder-form').onsubmit = (e) => {
  e.preventDefault();
  const name = $('#new-folder-name').value.trim();
  $('#new-folder-form').hidden = true;
  if (name && selected.size) assign([...selected], name);
};
$('#new-folder-cancel').onclick = () => { $('#new-folder-form').hidden = true; };
$('#remove-folder').onclick = () => assign([...selected], '');
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && e.target === document.body && selected.size) {
    selected.clear();
    renderPlan(lastPlan);
  }
});

function renderPlan(plan) {
  lastPlan = plan;
  $('#preview').hidden = false;
  // Auswahl auf Tage beschränken, die es noch gibt
  const dates = new Set((plan.items || []).map((i) => i.date));
  for (const d of [...selected]) if (!dates.has(d)) selected.delete(d);
  visibleDays = [];
  const box = $('#tree');
  box.innerHTML = '';
  renderNode(buildTree(plan), 0, box);
  updateToolbar();
  $('#summary').textContent = `${plan.new} neu (${fmtBytes(plan.bytes)}), ${plan.dupes} schon vorhanden`;
  $('#start').disabled = plan.new === 0;
}


$('#scan').onclick = async () => {
  $('#scan').disabled = true;
  $('#scan-info').textContent = 'Lese Metadaten …';
  $('#progress').hidden = true;
  try {
    const plan = await api('/api/scan', { source: $('#source').value.trim(), events });
    $('#scan-info').textContent = `${plan.items.length} Dateien gefunden.`;
    renderPlan(plan);
  } catch (err) {
    $('#scan-info').textContent = err.message;
    $('#preview').hidden = true;
  } finally { $('#scan').disabled = false; }
};

// --- Import ---
let timer;
$('#start').onclick = async () => {
  try {
    await api('/api/import', { events });
    $('#preview').hidden = true;
    $('#progress').hidden = false;
    $('#cancel').hidden = false;
    timer = setInterval(poll, 500);
    poll();
  } catch (err) { $('#summary').textContent = err.message; }
};
$('#cancel').onclick = () => api('/api/import/cancel', {});

async function poll() {
  const p = await api('/api/import/status');
  $('#bar').value = p.totalBytes ? p.bytes / p.totalBytes : (p.total ? p.done / p.total : 0);
  let text = `${p.done} / ${p.total} Dateien · ${fmtBytes(p.bytes)} / ${fmtBytes(p.totalBytes)}`;
  if (p.current) text += ` · ${p.current}`;
  if (p.finished) {
    clearInterval(timer);
    $('#cancel').hidden = true;
    $('#bar').value = p.cancelled ? $('#bar').value : 1;
    const ok = p.done - p.skipped - (p.errors || []).length;
    text = p.cancelled ? 'Abgebrochen. ' : 'Fertig – alle Kopien per SHA-256 geprüft. ';
    text += `${ok} kopiert, ${p.skipped} übersprungen (identisch vorhanden), ${(p.errors || []).length} Fehler.`;
  }
  $('#progress-text').textContent = text;
  $('#errors').innerHTML = (p.errors || []).map((e) => `<li>${esc(e)}</li>`).join('');
}

setupPresets();
loadConfig().then(loadDrives);
