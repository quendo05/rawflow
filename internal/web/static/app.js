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
  for (const k of ['source', 'workDir', 'template', 'archiveDir']) f[k].value = config[k] || '';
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

// --- Scan & Vorschau ---
function renderPlan(plan) {
  $('#preview').hidden = false;
  const tbody = $('#groups tbody');
  tbody.innerHTML = '';
  for (const g of plan.groups || []) {
    const tr = document.createElement('tr');
    tr.innerHTML = `<td>${esc(g.date)}</td>
      <td><input placeholder="z. B. Wanderung" value="${esc(events[g.date] || '')}"></td>
      <td>${esc(g.cameras.join(', '))}</td>
      <td>${g.count} · ${fmtBytes(g.bytes)}</td>
      <td class="path">${esc(g.folder)}</td>`;
    const input = tr.querySelector('input');
    input.onchange = async () => { events[g.date] = input.value; renderPlan(await api('/api/plan', { events })); };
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

loadConfig().then(loadDrives);
