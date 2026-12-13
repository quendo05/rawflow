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

// Speicherzustand: Der Button ist nur aktiv, wenn es ungespeicherte Änderungen gibt.
function setSaveState(state, msg) {
  const label = $('#saved');
  label.classList.toggle('error', state === 'error');
  label.classList.toggle('dirty', state === 'dirty');
  label.textContent = msg || {
    clean: 'Alle Änderungen gespeichert.',
    dirty: 'Ungespeicherte Änderungen',
    saving: 'Speichere …',
  }[state];
  $('#save').disabled = state !== 'dirty' && state !== 'error';
}
const markDirty = () => setSaveState('dirty');
$('#settings').addEventListener('input', markDirty);
$('#settings').addEventListener('change', markDirty);

function updateCamerasEmpty() {
  const empty = !$('#cameras tbody').children.length;
  $('#cameras').hidden = empty;
  $('#cameras-empty').hidden = !empty;
}
function cameraRow(model = '', name = '') {
  const tr = document.createElement('tr');
  tr.innerHTML = `<td><input class="cam-model" value="${esc(model)}" placeholder="z. B. X-T2"></td>
    <td><input class="cam-name" value="${esc(name)}" placeholder="z. B. Fujifilm X-T2"></td>
    <td class="actions"><button type="button" class="ghost" title="Zuordnung entfernen">Entfernen</button></td>`;
  tr.querySelector('button').onclick = () => { tr.remove(); updateCamerasEmpty(); markDirty(); };
  $('#cameras tbody').append(tr);
  updateCamerasEmpty();
  return tr;
}
async function loadConfig() {
  config = await api('/api/config');
  const f = $('#settings');
  for (const k of ['source', 'workDir', 'template', 'videoFolder', 'exportFolder', 'archiveDir']) f[k].value = config[k] || '';
  f.noEventGrouping.value = config.noEventGrouping || 'month';
  selectPreset(f.template.value);
  $('#cameras tbody').innerHTML = '';
  Object.entries(config.cameras || {}).sort().forEach(([m, n]) => cameraRow(m, n));
  updateCamerasEmpty();
  if (!$('#source').value) $('#source').value = config.source || '';
  setSaveState('clean');
}
$('#add-camera').onclick = () => { cameraRow().querySelector('input').focus(); markDirty(); };
$('#settings').onsubmit = async (e) => {
  e.preventDefault();
  const f = e.target;
  const cameras = {};
  document.querySelectorAll('#cameras tbody tr').forEach((tr) => {
    const m = tr.querySelector('.cam-model').value.trim();
    if (m) cameras[m] = tr.querySelector('.cam-name').value.trim();
  });
  setSaveState('saving');
  try {
    config = await api('/api/config', {
      source: f.source.value.trim(), workDir: f.workDir.value.trim(),
      template: f.template.value.trim(), archiveDir: f.archiveDir.value.trim(), cameras,
      videoFolder: f.videoFolder.value.trim(), exportFolder: f.exportFolder.value.trim(),
      noEventGrouping: f.noEventGrouping.value,
    });
    setSaveState('clean');
  } catch (err) { setSaveState('error', `Nicht gespeichert: ${err.message}`); }
};
// Strg+S speichert, wie in Desktop-Programmen gewohnt.
document.addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === 's' && !$('#tab-settings').hidden) {
    e.preventDefault();
    if (!$('#save').disabled) $('#settings').requestSubmit();
  }
});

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
const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;

const ICON_FOLDER = '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M1.5 3.5h4.2l1.5 1.6h7.3v7.4h-13z" fill="currentColor" fill-opacity=".2" stroke="currentColor" stroke-linejoin="round"/></svg>';
const ICON_DAY = '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><rect x="2.5" y="3.5" width="11" height="10" rx="1.5" fill="none" stroke="currentColor"/><path d="M2.5 6.5h11M5.5 2v3M10.5 2v3" stroke="currentColor"/></svg>';

function showError(id, msg) {
  const el = $(id);
  el.textContent = msg || '';
  el.hidden = !msg;
}

// Änderungen an events erst lokal ausprobieren; lehnt der Server ab
// (z. B. Event über Jahresgrenze), wird der alte Stand wiederhergestellt.
async function applyEvents(change) {
  const backup = { ...events };
  change();
  try {
    renderPlan(await api('/api/plan', { events }));
    showError('#sel-error', '');
  } catch (err) {
    for (const k of Object.keys(events)) delete events[k];
    Object.assign(events, backup);
    showError('#sel-error', err.message);
  }
}

function assign(dates, name) {
  return applyEvents(() => {
    for (const d of dates) {
      if (name) events[d] = name; else delete events[d];
    }
  });
}

function renameEvent(oldName, newName) {
  newName = newName.trim();
  if (!newName || newName === oldName) return renderPlan(lastPlan);
  return applyEvents(() => {
    for (const d of Object.keys(events)) if (events[d] === oldName) events[d] = newName;
  });
}

// Aus den flachen Dateien einen Baum bauen: Ordner → Unterordner → Tage → Dateien.
function buildTree(plan) {
  const mk = (name, path) => ({
    name, path, children: new Map(), days: new Map(),
    leaf: false, event: '', exists: true, files: 0, fresh: 0,
  });
  const root = mk(plan.root, '');
  for (const it of plan.items || []) {
    const isNew = it.status !== 'vorhanden';
    let node = root;
    for (const part of it.folder.split(/[\\/]/).filter((p) => p && p !== '.')) {
      if (!node.children.has(part)) node.children.set(part, mk(part, `${node.path}\\${part}`));
      node = node.children.get(part);
      node.files++;
      if (isNew) node.fresh++;
    }
    node.leaf = true;
    node.event = it.event || '';
    node.exists = it.folderExists;
    if (!node.days.has(it.date)) node.days.set(it.date, { date: it.date, key: `${node.path}|${it.date}`, files: [], fresh: 0, bytes: 0, parent: node });
    const day = node.days.get(it.date);
    day.files.push(it);
    day.bytes += it.size;
    if (isNew) day.fresh++;
  }
  return root;
}

const byName = (a, b) => a.name.localeCompare(b.name);
const byDate = (a, b) => a.date.localeCompare(b.date);

function row(cls, depth, html) {
  const el = document.createElement('div');
  el.className = `node ${cls}`;
  el.style.paddingLeft = `${depth * 24 + 8}px`;
  el.innerHTML = html;
  return el;
}

// Ablage auf einem Ordner (oder einem Tag darin) verschiebt die gezogenen Tage dorthin.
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

// Zählt, wie viele Dateien neu sind – "12 neu" bzw. "bereits importiert".
function countText(fresh, total) {
  if (fresh === 0) return 'bereits importiert';
  if (fresh === total) return plural(total, 'Datei', 'Dateien');
  return `${fresh} neu · ${total - fresh} vorhanden`;
}

function toggle(set, key) {
  if (set.has(key)) set.delete(key); else set.add(key);
  renderPlan(lastPlan);
}

function folderRow(node, depth) {
  const isOpen = !collapsed.has(node.path);
  const el = row(`folder${node.event ? ' event' : ''}${node.fresh ? '' : ' done'}`, depth, `
    <span class="chev">${isOpen ? '▾' : '▸'}</span>${ICON_FOLDER}
    <span class="label" ${node.event ? 'title="Doppelklick zum Umbenennen"' : ''}>${esc(node.name)}</span>
    ${node.leaf && !node.exists ? '<span class="badge">neuer Ordner</span>' : ''}
    <span class="meta num">${countText(node.fresh, node.files)}</span>`);
  el.querySelector('.chev').onclick = () => toggle(collapsed, node.path);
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
  const isOpen = openDays.has(day.key);
  const el = row(`day${selected.has(day.date) ? ' sel' : ''}${day.fresh ? '' : ' done'}${cursor === day.date ? ' cursor' : ''}`, depth, `
    <span class="chev" title="Dateien anzeigen">${isOpen ? '▾' : '▸'}</span>${ICON_DAY}
    <span class="label">${fmtDay(day.date)}</span>
    <span class="meta num">${countText(day.fresh, day.files.length)} · ${fmtBytes(day.bytes)}</span>`);
  el.draggable = true;
  el.dataset.date = day.date;
  el.querySelector('.chev').onclick = (e) => { e.stopPropagation(); toggle(openDays, day.key); };
  // Auswahl wie im Explorer: Klick = nur dieser, Strg = umschalten, Shift = Bereich.
  el.onclick = (e) => {
    cursor = day.date;
    if (e.shiftKey && anchor) {
      const a = visibleDays.indexOf(anchor);
      const b = visibleDays.indexOf(day.date);
      if (!e.ctrlKey && !e.metaKey) selected.clear();
      visibleDays.slice(Math.min(a, b), Math.max(a, b) + 1).forEach((d) => selected.add(d));
    } else if (e.ctrlKey || e.metaKey) {
      if (selected.has(day.date)) selected.delete(day.date); else selected.add(day.date);
      anchor = day.date;
    } else {
      const only = selected.size === 1 && selected.has(day.date);
      selected.clear();
      if (!only) selected.add(day.date); // nochmal klicken hebt die Auswahl auf
      anchor = day.date;
    }
    showError('#sel-error', '');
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
  return row(`file${f.status === 'vorhanden' ? ' done' : ''}`, depth, `
    <span class="chev"></span><span class="label mono">${esc(f.name)}</span>
    ${f.dateFromFile ? '<span class="badge warn" title="Kein Aufnahmedatum in der Datei – Dateidatum verwendet">Datum geschätzt</span>' : ''}
    <span class="meta num">${f.status === 'neu' ? fmtBytes(f.size) : f.status === 'vorhanden' ? 'bereits vorhanden' : 'Namenskonflikt – bekommt Suffix'}</span>`);
}

function renderNode(node, depth, box) {
  box.append(folderRow(node, depth));
  if (collapsed.has(node.path)) return;
  renderInner(node, depth + 1, box);
}

function renderInner(node, depth, box) {
  for (const child of [...node.children.values()].sort(byName)) renderNode(child, depth, box);
  for (const day of [...node.days.values()].sort(byDate)) {
    box.append(dayRow(day, depth));
    if (openDays.has(day.key)) day.files.forEach((f) => box.append(fileRow(f, depth + 1)));
  }
}

// Oberste Ebene (meist die Kamera) als zuklappbarer Bereich: "E:\Fotos \ Fujifilm X-T2".
function renderSection(root, top, box) {
  const isOpen = !collapsed.has(top.path);
  const head = document.createElement('div');
  head.className = 'section-head';
  head.innerHTML = `<span class="chev">${isOpen ? '▾' : '▸'}</span>
    <span class="crumb mono">${esc(root.name)}</span><span class="sep">\\</span><span class="label">${esc(top.name)}</span>
    <span class="meta num">${countText(top.fresh, top.files)}</span>`;
  head.onclick = () => toggle(collapsed, top.path);
  box.append(head);
  if (isOpen) renderInner(top, 0, box);
}

function updateSelbar() {
  const n = selected.size;
  $('#sel-hint').hidden = n > 0;
  $('#sel-actions').hidden = n === 0;
  if (!n) return;
  $('#sel-count').textContent = `${plural(n, 'Tag', 'Tage')} ausgewählt`;
  $('#remove-event').disabled = ![...selected].some((d) => events[d]);
  // Gehören alle ausgewählten Tage schon zum selben Event, den Namen vorschlagen.
  const names = new Set([...selected].map((d) => events[d] || ''));
  const input = $('#event-name');
  if (document.activeElement !== input) input.value = names.size === 1 ? [...names][0] : '';
  $('#make-event').disabled = false;
}

$('#sel-actions').onsubmit = (e) => {
  e.preventDefault();
  const name = $('#event-name').value.trim();
  if (!name) { $('#event-name').focus(); return; }
  assign([...selected], name).then(() => { if ($('#sel-error').hidden) selected.clear(); renderPlan(lastPlan); });
};
$('#remove-event').onclick = () => assign([...selected], '');
$('#clear-sel').onclick = () => { selected.clear(); showError('#sel-error', ''); renderPlan(lastPlan); };
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && selected.size && !['INPUT', 'SELECT'].includes(e.target.tagName)) {
    selected.clear();
    renderPlan(lastPlan);
  }
});

// Tastatur im Baum (wenn er den Fokus hat):
// ↑/↓ = Tag wechseln, Shift+↑/↓ = Auswahl erweitern, Leertaste = Tag an/abwählen,
// Strg+A = alle Tage, Enter = Eventname eingeben.
let cursor = null;
$('#tree').addEventListener('keydown', (e) => {
  if (e.target !== $('#tree') || !visibleDays.length) return;
  const i = visibleDays.indexOf(cursor);
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    const next = visibleDays[Math.max(0, Math.min(visibleDays.length - 1, i < 0 ? 0 : i + (e.key === 'ArrowDown' ? 1 : -1)))];
    cursor = next;
    if (e.shiftKey) {
      anchor ||= next;
      const a = visibleDays.indexOf(anchor);
      const b = visibleDays.indexOf(next);
      selected.clear();
      visibleDays.slice(Math.min(a, b), Math.max(a, b) + 1).forEach((d) => selected.add(d));
    } else {
      selected.clear();
      selected.add(next);
      anchor = next;
    }
  } else if (e.key === ' ' && cursor) {
    e.preventDefault();
    if (selected.has(cursor)) selected.delete(cursor); else selected.add(cursor);
    anchor = cursor;
  } else if (e.key === 'a' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    visibleDays.forEach((d) => selected.add(d));
  } else if (e.key === 'Enter' && selected.size) {
    e.preventDefault();
    $('#event-name').focus();
    return;
  } else {
    return;
  }
  renderPlan(lastPlan);
  $('#tree .node.cursor')?.scrollIntoView({ block: 'nearest' });
});

function updateSummary(plan) {
  const nothing = plan.new === 0;
  $('#sum-new').textContent = nothing ? '' : plan.new.toLocaleString('de-DE');
  $('#sum-label').textContent = nothing
    ? 'Nichts zu importieren – alle Dateien sind schon vorhanden.'
    : `${plan.new === 1 ? 'Datei wird' : 'Dateien werden'} importiert · ${fmtBytes(plan.bytes)}`;
  const parts = [`nach ${plan.root}`];
  if (plan.dupes) parts.push(`${plan.dupes.toLocaleString('de-DE')} bereits vorhanden, werden übersprungen`);
  $('#sum-detail').textContent = parts.join(' · ');
  $('#start').disabled = nothing;
}

function renderPlan(plan) {
  lastPlan = plan;
  $('#preview').hidden = false;
  const dates = new Set((plan.items || []).map((i) => i.date));
  for (const d of [...selected]) if (!dates.has(d)) selected.delete(d);
  visibleDays = [];
  const box = $('#tree');
  box.innerHTML = '';
  const root = buildTree(plan);
  if (!plan.items?.length) {
    box.innerHTML = '<div class="empty">Keine Fotos oder Videos auf der Karte gefunden.</div>';
  }
  for (const top of [...root.children.values()].sort(byName)) renderSection(root, top, box);
  updateSelbar();
  updateSummary(plan);
}

$('#scan').onclick = async () => {
  const btn = $('#scan');
  btn.disabled = true;
  btn.textContent = 'Lese Karte …';
  $('#scan-info').classList.remove('error');
  $('#scan-info').textContent = 'Metadaten werden gelesen, das kann bei vielen Dateien etwas dauern.';
  $('#progress').hidden = true;
  showError('#sum-error', '');
  try {
    const plan = await api('/api/scan', { source: $('#source').value.trim(), events });
    $('#scan-info').textContent = `${plural(plan.items.length, 'Datei', 'Dateien')} auf der Karte gefunden.`;
    renderPlan(plan);
  } catch (err) {
    $('#scan-info').textContent = err.message;
    $('#scan-info').classList.add('error');
    $('#preview').hidden = true;
  } finally {
    btn.disabled = false;
    btn.textContent = 'Karte einlesen';
  }
};

// --- Import ---
let timer;
$('#start').onclick = async () => {
  const btn = $('#start');
  btn.disabled = true;
  try {
    await api('/api/import', { events });
    $('#preview').hidden = true;
    $('#progress').hidden = false;
    $('#progress').className = 'panel';
    $('#progress-title').textContent = 'Import läuft';
    $('#cancel').hidden = false;
    $('#cancel').disabled = false;
    timer = setInterval(poll, 500);
    poll();
  } catch (err) {
    showError('#sum-error', err.message);
    btn.disabled = false;
  }
};
$('#cancel').onclick = () => {
  $('#cancel').disabled = true;
  $('#cancel').textContent = 'Wird abgebrochen …';
  api('/api/import/cancel', {});
};

async function poll() {
  const p = await api('/api/import/status');
  const errors = p.errors || [];
  $('#bar').value = p.totalBytes ? p.bytes / p.totalBytes : (p.total ? p.done / p.total : 0);
  let text = `${p.done.toLocaleString('de-DE')} / ${p.total.toLocaleString('de-DE')} Dateien · ${fmtBytes(p.bytes)} / ${fmtBytes(p.totalBytes)}`;
  if (p.current) text += ` · ${p.current}`;
  if (p.finished) {
    clearInterval(timer);
    $('#cancel').hidden = true;
    $('#cancel').textContent = 'Abbrechen';
    if (!p.cancelled) $('#bar').value = 1;
    const ok = p.done - p.skipped - errors.length;
    const state = p.cancelled ? 'cancelled' : errors.length ? 'failed' : 'done';
    $('#progress').className = `panel ${state}`;
    $('#progress-title').textContent = {
      done: 'Import abgeschlossen',
      failed: `Import mit ${plural(errors.length, 'Fehler', 'Fehlern')} abgeschlossen`,
      cancelled: 'Import abgebrochen',
    }[state];
    text = `${ok.toLocaleString('de-DE')} kopiert und per SHA-256 geprüft · ${p.skipped.toLocaleString('de-DE')} übersprungen (identisch vorhanden)`;
    $('#start').disabled = false;
  }
  $('#progress-text').textContent = text;
  $('#errors').innerHTML = errors.map((e) => `<li>${esc(e)}</li>`).join('');
}

setupPresets();
loadConfig().then(loadDrives);
