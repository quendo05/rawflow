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

// --- Events ---
// Zustand: eventNames = angelegte Events (Reihenfolge der Karten),
// events = Datum → Eventname (das geht so an den Server).
let eventNames = [];
let lastPlan = null;
const selected = new Set(); // per Häkchen ausgewählte Tage

async function refreshPlan() {
  renderPlan(await api('/api/plan', { events }));
}

function assign(dates, name) {
  for (const d of dates) {
    if (name) events[d] = name; else delete events[d];
  }
  selected.clear();
  refreshPlan();
}

// Beim Ziehen: ist der gezogene Tag angehakt, werden alle angehakten Tage mitgenommen.
function draggedDates(date) {
  return selected.has(date) ? [...selected] : [date];
}

function dropZone(el, name) {
  el.addEventListener('dragover', (e) => { e.preventDefault(); el.classList.add('drop'); });
  el.addEventListener('dragleave', () => el.classList.remove('drop'));
  el.addEventListener('drop', (e) => {
    e.preventDefault();
    el.classList.remove('drop');
    assign(JSON.parse(e.dataTransfer.getData('text/plain') || '[]'), name);
  });
}

function renderEvents(plan) {
  const box = $('#events');
  box.innerHTML = '';
  const byEvent = {};
  for (const g of plan.groups || []) {
    const n = events[g.date];
    if (n) (byEvent[n] ||= []).push(g);
  }
  // Events, die nur über die Datums-Zuordnung existieren, auch als Karte zeigen.
  for (const n of Object.keys(byEvent)) if (!eventNames.includes(n)) eventNames.push(n);

  for (const name of eventNames) {
    const days = byEvent[name] || [];
    const card = document.createElement('div');
    card.className = 'event-card';
    const count = days.reduce((s, g) => s + g.count, 0);
    card.innerHTML = `<div class="event-head">
        <input class="event-name" value="${esc(name)}" title="Umbenennen">
        <button type="button" class="event-del" title="Event löschen (Tage bleiben erhalten)">✕</button>
      </div>
      <div class="chips">${days.length ? days.map((g) => `<span class="chip" draggable="true" data-date="${g.date}">${g.date.slice(5)}</span>`).join('')
        : '<span class="muted">Tage hierher ziehen</span>'}</div>
      <small class="muted">${days.length ? `${days.length} Tag${days.length > 1 ? 'e' : ''} · ${count} Dateien → ${esc(days[0].folder)}` : ''}</small>`;
    card.querySelector('.event-name').onchange = (e) => {
      const nn = e.target.value.trim();
      if (!nn || eventNames.includes(nn)) { e.target.value = name; return; }
      eventNames[eventNames.indexOf(name)] = nn;
      for (const d of Object.keys(events)) if (events[d] === name) events[d] = nn;
      refreshPlan();
    };
    card.querySelector('.event-del').onclick = () => {
      eventNames = eventNames.filter((n) => n !== name);
      assign(Object.keys(events).filter((d) => events[d] === name), '');
    };
    card.querySelectorAll('.chip').forEach((c) => c.addEventListener('dragstart', (e) => {
      e.dataTransfer.setData('text/plain', JSON.stringify([c.dataset.date]));
    }));
    dropZone(card, name);
    box.append(card);
  }
  // "Ohne Event"-Ablage, um Tage wieder herauszunehmen.
  const none = document.createElement('div');
  none.className = 'event-card none';
  none.innerHTML = '<div class="muted">Ohne Event – hierher ziehen zum Entfernen</div>';
  dropZone(none, '');
  box.append(none);
}

$('#new-event').onsubmit = (e) => {
  e.preventDefault();
  const name = $('#new-event-name').value.trim();
  if (!name || eventNames.includes(name)) return;
  eventNames.push(name);
  $('#new-event-name').value = '';
  if (selected.size) assign([...selected], name); // angehakte Tage direkt übernehmen
  else if (lastPlan) renderPlan(lastPlan);
};

$('#select-all').onchange = (e) => {
  selected.clear();
  if (e.target.checked) (lastPlan?.groups || []).forEach((g) => selected.add(g.date));
  if (lastPlan) renderPlan(lastPlan);
};

// --- Scan & Vorschau ---
function renderPlan(plan) {
  lastPlan = plan;
  $('#preview').hidden = false;
  $('#no-event-mode').textContent = config.noEventGrouping === 'day' ? 'Tagesordner' : 'Monatsordner';
  renderEvents(plan);
  const tbody = $('#groups tbody');
  tbody.innerHTML = '';
  const options = (cur) => ['<option value="">—</option>', ...eventNames.map((n) =>
    `<option ${n === cur ? 'selected' : ''}>${esc(n)}</option>`)].join('');
  for (const g of plan.groups || []) {
    const tr = document.createElement('tr');
    tr.draggable = true;
    tr.className = selected.has(g.date) ? 'sel' : '';
    tr.innerHTML = `<td><input type="checkbox" ${selected.has(g.date) ? 'checked' : ''}></td>
      <td>${esc(g.date)}</td>
      <td>${esc(g.cameras.join(', '))}</td>
      <td>${g.count} · ${fmtBytes(g.bytes)}</td>
      <td><select>${options(events[g.date])}</select></td>
      <td class="path">${esc(g.folder)}</td>`;
    tr.querySelector('input').onchange = (e) => {
      if (e.target.checked) selected.add(g.date); else selected.delete(g.date);
      tr.className = e.target.checked ? 'sel' : '';
    };
    tr.querySelector('select').onchange = (e) => assign([g.date], e.target.value);
    tr.addEventListener('dragstart', (e) => {
      e.dataTransfer.setData('text/plain', JSON.stringify(draggedDates(g.date)));
    });
    tbody.append(tr);
  }
  $('#files tbody').innerHTML = (plan.items || []).map((it) =>
    `<tr><td>${esc(it.name)}${it.dateFromFile ? ' <small title="Kein EXIF-Datum, Dateidatum verwendet">⚠</small>' : ''}</td>
     <td class="status-${it.status}">${it.status}</td><td class="path">${esc(it.dest)}</td></tr>`).join('');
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
