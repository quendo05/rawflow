// rawflow – Oberfläche. Bewusst ohne Framework: ein paar fetch-Aufrufe und DOM-Updates.
const $ = (sel) => document.querySelector(sel);

// --- Sprache ---
// Auf Englisch liefert der Server die Seite schon übersetzt und dazu window.EN:
// deutscher Text → englischer Text (internal/i18n/en.go). Geschrieben wird hier
// weiter auf Deutsch, t() übersetzt; {0}, {1} … sind Platzhalter.
const EN = window.EN || {};
const LANG = document.documentElement.lang === 'en' ? 'en' : 'de';
const LOCALE = LANG === 'en' ? 'en-US' : 'de-DE';
const t = (de, ...a) => (EN[de] ?? de).replace(/\{(\d)\}/g, (m, i) => (i < a.length ? a[i] : m));
const fmtNum = (n) => Number(n || 0).toLocaleString(LOCALE); // 1.834 bzw. 1,834
// tn: ein Satz zu einer Anzahl, in Einzahl oder Mehrzahl; {0} ist die Zahl.
const tn = (n, one, many, ...a) => t(n === 1 ? one : many, fmtNum(n), ...a);
// plural: "3 Dateien". Auf Englisch steht das Paar als "Datei|Dateien" in der Tabelle.
const plural = (n, one, many) => {
  const [o, m] = (EN[`${one}|${many}`] ?? `${one}|${many}`).split('|');
  return `${fmtNum(n)} ${n === 1 ? o : m}`;
};

// In der Desktop-App (Wails lädt die Seite von wails.localhost, auf dem Mac von wails://wails) stehen Icon und
// Name schon in der Titelleiste – der Kopf zeigt dann nur die Tabs.
if (location.hostname === 'wails.localhost' || location.protocol === 'wails:') document.documentElement.classList.add('desktop');
// Kopfleiste wie bei macOS: oben eins mit der Seite, sobald Inhalt darunter
// durchscrollt, mit Milchglas und Trennlinie.
addEventListener('scroll', () => $('header').classList.toggle('scrolled', scrollY > 0), { passive: true });
const events = {}; // Datum → Eventname
// Tage, die diesmal nicht importiert werden. Wird bei jedem Einlesen geleert:
// Übersprungenes taucht beim nächsten Mal einfach wieder als „neu“ auf.
const skipped = new Set();
// Tage, deren früher importierte und lokal gelöschte Fotos trotzdem nochmal kommen sollen.
// Auch das gilt nur bis zum nächsten Einlesen.
const restored = new Set();
// Einzelne Dateien (Pfad auf der Karte), die erneut importiert werden – per Kachel gewählt.
const restoredFiles = new Set();
const planBody = (extra) => ({ ...extra, events, skip: [...skipped], restore: [...restored], restoreFiles: [...restoredFiles] });

async function api(path, body) {
  const res = await fetch(path, body === undefined ? {} : {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

// Größen wie im Windows Explorer (1 GB = 1024³ Byte) – überall gleich, auch bei
// Karten: Eine 128-GB-Karte steht hier wie dort als 119,2 GB.
const fmtBytes = (n) => {
  const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n.toLocaleString(LOCALE, { maximumFractionDigits: i ? 1 : 0, minimumFractionDigits: i ? 1 : 0 })} ${u[i]}`; // 15,7 GB
};
// Ladezustände ohne Zucken: Die Anzeige ("Lese Karte …") kommt erst nach
// LOADING_DELAY – was schneller fertig ist, wechselt direkt zum Ergebnis. Einmal
// gezeigt, bleibt sie mindestens LOADING_MIN stehen, sonst blitzt sie nur auf.
// showLoading(show) startet den Zeitgeber; das zurückgegebene done() wartet, falls
// nötig, die Mindestzeit ab – danach zeigt der Aufrufer das Ergebnis. done() immer
// aufrufen, auch bei Fehlern: Es hält auch einen noch nicht abgelaufenen Zeitgeber an.
// immediate: für Knöpfe, deren ganzer Sinn "prüfen" ist ("Jetzt prüfen"). Deren
// Ergebnis ist oft dasselbe wie vorher – ohne sofortige Anzeige sähe der Klick
// aus, als wäre nichts passiert. Die Mindestzeit gilt auch dann.
const LOADING_DELAY = 300, LOADING_MIN = 500;
function showLoading(show, immediate = false) {
  let shownAt = 0;
  const start = () => { shownAt = performance.now(); show(); };
  const timer = immediate ? (start(), 0) : setTimeout(start, LOADING_DELAY);
  return async () => {
    clearTimeout(timer);
    const left = shownAt ? LOADING_MIN - (performance.now() - shownAt) : 0;
    if (left > 0) await new Promise((r) => setTimeout(r, left));
  };
}
// Doppelklicks sperrt data-busy sofort und unsichtbar; ausgegraut wird erst mit der Anzeige.
const isBusy = (el) => el.dataset.busy === '1';
const setBusy = (el, on) => (on ? (el.dataset.busy = '1') : delete el.dataset.busy);

// confirmDialog fragt nach, bevor etwas Unumkehrbares passiert. groups
// ([{folder, files}]) zeigt es vollständig, nach Ordner gegliedert – die Liste
// scrollt, statt Dateien zu verschweigen. "Abbrechen" ist vorausgewählt, Esc bricht auch ab.
function confirmDialog({ text, groups = [], ok }) {
  const d = $('#confirm');
  $('#confirm-text').textContent = text;
  $('#confirm-list').innerHTML = groups.map((g) => {
    const name = g.folder.split(/[\\/]/).at(-1); // der Ordnername; der volle Pfad steht im Tooltip
    return `<li class="confirm-folder" title="${esc(g.folder)}">${esc(name)}</li>`
      + g.files.map((f) => `<li class="mono" title="${esc(f)}">${esc(f)}</li>`).join('');
  }).join('');
  $('#confirm-list').hidden = !groups.length;
  $('#confirm-list').scrollTop = 0;
  $('#confirm-ok').textContent = ok;
  d.showModal();
  // Auf den Knopf (submit) und Esc (cancel) direkt reagieren – das close-Event
  // kommt nicht in jedem Browser verlässlich an.
  return new Promise((res) => {
    const stop = new AbortController();
    const finish = (ok) => { stop.abort(); d.close(); res(ok); };
    d.querySelector('form').addEventListener('submit', (e) => { e.preventDefault(); finish(e.submitter?.value === 'ok'); }, { signal: stop.signal });
    d.addEventListener('cancel', (e) => { e.preventDefault(); finish(false); }, { signal: stop.signal });
  });
}

const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));

// --- Tabs ---
document.querySelectorAll('nav button').forEach((b) => b.addEventListener('click', () => {
  // Wer die Einstellungen verlässt, verwirft Ungespeichertes – wie „Abbrechen“.
  // Läuft gerade ein Speichern, entscheidet dessen Ende (siehe onsubmit).
  if (b.dataset.tab !== 'settings' && !$('#tab-settings').hidden && !saving && !$('#discard').disabled) fillSettings();
  document.querySelectorAll('nav button').forEach((x) => x.classList.toggle('active', x === b));
  $('#tab-import').hidden = b.dataset.tab !== 'import';
  $('#tab-nas').hidden = b.dataset.tab !== 'nas';
  if (b.dataset.tab === 'nas') maybeCheckNAS();
  $('#tab-settings').hidden = b.dataset.tab !== 'settings';
}));

// --- Ordner-Vorlagen ---
// Eine Vorlage = die Ebenen über dem Fotoordner (config.layout) + wohin Tage
// ohne Event kommen (config.noEventGrouping). Bei Jahr › Monat immer pro Tag –
// so hält es auch der Server (Config.DayFolders).
const LEVELS = { 'camera-year': 'Fujifilm X-T2\\2024', 'year-camera': '2024\\Fujifilm X-T2', year: '2024', 'year-month': '2024\\2024-07' };
// Jeder Eintrag ist der Pfad selbst, wie bei Lightroom oder Immich. "(Event)":
// Tagesordner, der Eventname ist optional; "2024-07 bzw. …": Tage ohne Event
// landen im Monatsordner, Events bekommen ihren eigenen.
const TEMPLATES = [
  ['camera-year', 'month', t('Kamera \\ 2024')],
  ['camera-year', 'day', t('Kamera \\ 2024')],
  ['year-camera', 'month', t('2024 \\ Kamera')],
  ['year-camera', 'day', t('2024 \\ Kamera')],
  ['year', 'month', '2024'],
  ['year', 'day', '2024'],
  ['year-month', 'day', '2024 \\ 2024-07'],
];
// tplKey: "layout|grouping" einer Vorlage; Unbekanntes gilt wie beim Server als Standard.
const tplKey = (layout, grouping) => {
  const l = Object.hasOwn(LEVELS, layout) ? layout : 'camera-year';
  return `${l}|${l === 'year-month' || grouping === 'day' ? 'day' : 'month'}`;
};
const pickedTemplate = () => {
  const [layout, grouping] = tplKey(...($('#settings').template.value || '|').split('|')).split('|');
  return { layout, grouping };
};
const tplPath = ([, grouping, levels]) => `${levels} \\ ${grouping === 'day' ? '2024-07-13 (Event)' : t('2024-07 bzw. 2024-07-13 Event')}`;

// Vorlagen-Auswahl: eigene Liste statt <select>, wie bei Kamera und Karte – mit
// Gruppen „Monatlich“/„Täglich“, Markierung unter der Maus und Pfeiltasten.
// Der Wert steckt im versteckten Feld „template“ (zählt fürs Speichern/Verwerfen).
const tplOrder = [...TEMPLATES.filter((tp) => tp[1] === 'month'), ...TEMPLATES.filter((tp) => tp[1] === 'day')];
const tplValue = (tp) => `${tp[0]}|${tp[1]}`;
let tplActive = -1;
$('#tpl-list').innerHTML = [['month', t('Monatlich')], ['day', t('Täglich')]].map(([g, title]) =>
  `<li class="group" role="presentation">${title}</li>` + tplOrder.map((tp, i) => (tp[1] !== g ? ''
    : `<li role="option" id="tpl-${i}" data-i="${i}" aria-selected="false"><span class="ci-text">${esc(tplPath(tp))}`
    + `${i ? '' : `<span class="ci-sub">${t('Standard')}</span>`}</span></li>`)).join('')).join('');
// setTemplate: zeigt die Vorlage an; mit notify zählt es als Änderung (wie ein <select>).
function setTemplate(value, notify) {
  const f = $('#settings'), i = Math.max(0, tplOrder.findIndex((tp) => tplValue(tp) === value));
  const changed = f.template.value !== tplValue(tplOrder[i]);
  f.template.value = tplValue(tplOrder[i]);
  $('#tpl-value').textContent = tplPath(tplOrder[i]);
  $('#tpl-list').querySelectorAll('li[data-i]').forEach((li) => {
    const on = +li.dataset.i === i;
    li.classList.toggle('current', on);
    li.setAttribute('aria-selected', on);
  });
  if (notify && changed) f.template.dispatchEvent(new Event('change', { bubbles: true }));
}
function markTemplate() {
  $('#tpl-list').querySelectorAll('li[data-i]').forEach((li) => li.classList.toggle('active', +li.dataset.i === tplActive));
  $('#tpl-list li.active')?.scrollIntoView({ block: 'nearest' });
  $('#tpl-button').setAttribute('aria-activedescendant', tplActive >= 0 ? `tpl-${tplActive}` : '');
}
function openTemplates() {
  tplActive = tplOrder.findIndex((tp) => tplValue(tp) === $('#settings').template.value);
  $('#tpl-list').hidden = false;
  $('#tpl-button').setAttribute('aria-expanded', 'true');
  markTemplate();
}
function closeTemplates() {
  $('#tpl-list').hidden = true;
  $('#tpl-button').setAttribute('aria-expanded', 'false');
  $('#tpl-button').removeAttribute('aria-activedescendant');
}
$('#tpl-button').onclick = () => { if ($('#tpl-list').hidden) openTemplates(); else closeTemplates(); };
$('#tpl-button').addEventListener('blur', closeTemplates);
// mousedown statt click: sonst verliert der Knopf vorher den Fokus und die Liste ist schon zu.
$('#tpl-list').addEventListener('mousedown', (e) => {
  e.preventDefault();
  const li = e.target.closest('li[data-i]');
  if (!li) return;
  setTemplate(tplValue(tplOrder[+li.dataset.i]), true);
  closeTemplates();
});
$('#tpl-list').addEventListener('mousemove', (e) => {
  const li = e.target.closest('li[data-i]');
  if (li && +li.dataset.i !== tplActive) { tplActive = +li.dataset.i; markTemplate(); }
});
$('#tpl-button').addEventListener('keydown', (e) => {
  const open = !$('#tpl-list').hidden, n = tplOrder.length;
  const move = { ArrowDown: 1, ArrowUp: -1 }[e.key];
  if (move || e.key === 'Home' || e.key === 'End') {
    e.preventDefault();
    if (!open) return openTemplates();
    tplActive = e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : (tplActive + move + n) % n;
    markTemplate();
  } else if ((e.key === 'Enter' || e.key === ' ') && open) {
    e.preventDefault(); // Enter: nicht das Formular absenden; Leertaste: nicht gleich wieder öffnen
    if (tplActive >= 0) setTemplate(tplValue(tplOrder[tplActive]), true);
    closeTemplates();
  } else if (e.key === 'Escape' && open) {
    e.preventDefault();
    e.stopPropagation();
    closeTemplates();
  }
});

// --- Ordnerstruktur-Beispiel ---
// Zeigt live, welche Ordner mit den aktuellen Einstellungen entstehen.
function renderStructureExample() {
  const f = $('#settings');
  const root = f.workDir.value.trim() || t('Arbeitsordner');
  const tpl = pickedTemplate();
  const levels = LEVELS[tpl.layout];
  const photo = f.photoFolder.value.trim();
  const video = f.videoFolder.value.trim();
  const exp = f.exportFolder.value.trim();
  const monthly = tpl.grouping !== 'day';

  // Inhalt eines Event-/Monatsordners als eingerückte Zeilen.
  const content = (files, videos) => {
    const lines = [];
    const photoFiles = videos && !video ? `${files}, ${videos}` : files;
    lines.push(photo ? `${photo}\\  ${photoFiles}` : photoFiles);
    if (videos && video) lines.push(`${video}\\  ${videos}`);
    if (exp) lines.push(`${exp}\\  ${t('(leer, für Lightroom-Exporte)')}`);
    return lines.map((l) => `    ${l}`);
  };
  const pad = (s, n) => s + ' '.repeat(Math.max(2, n - s.length));
  const event = '2024-07-13 Japan - Tokyo\\';
  const other = monthly ? '2024-07\\' : '2024-07-02\\';
  $('#structure-example').textContent = [
    `${root}\\${levels}\\`,
    `  ${pad(event, 32)}← ${t('Event, benannt nach dem Starttag')}`,
    ...content('DSCF1234.RAF, DSCF1234.JPG', 'DSCF1240.MOV'),
    `  ${pad(other, 32)}← ${monthly ? t('alle Tage ohne Event im Juli') : t('ein Tag ohne Event')}`,
    ...content('DSCF1301.RAF, DSCF1301.JPG', ''),
  ].join('\n');
}
['input', 'change'].forEach((ev) => $('#settings').addEventListener(ev, renderStructureExample));

// --- Einstellungen ---
let config = {};

// Speicherzustand: Speichern und Abbrechen sind nur aktiv, wenn es ungespeicherte Änderungen gibt.
function setSaveState(state, msg) {
  const label = $('#saved');
  label.classList.toggle('error', state === 'error');
  label.classList.toggle('dirty', state === 'dirty');
  label.textContent = msg || {
    clean: t('Alle Änderungen gespeichert.'),
    dirty: t('Ungespeicherte Änderungen'),
    saving: t('Speichere …'),
  }[state];
  $('#save').disabled = state !== 'dirty' && state !== 'error';
  $('#discard').disabled = $('#save').disabled;
}
// Wer während des Speicherns weitertippt, hat danach wieder Ungespeichertes –
// das merkt sich dirtyWhileSaving, statt mitten im Speichern den Knopf freizugeben.
let saving = false, dirtyWhileSaving = false;
const markDirty = () => { if (saving) dirtyWhileSaving = true; else setSaveState('dirty'); };
$('#settings').addEventListener('input', markDirty);
$('#settings').addEventListener('change', markDirty);

function updateCamerasEmpty() {
  const empty = !$('#cam-rows').children.length;
  $('#cameras').hidden = empty;
  $('#cameras-empty').hidden = !empty;
}
const ICON_TRASH = '<svg viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><g class="lid"><path d="M2.5 4h11"/><path d="M6 4V2.8h4V4"/></g><path d="M3.8 4l.7 9.2h7l.7-9.2"/><path d="M6.6 6.5v4.5M9.4 6.5v4.5"/></svg>';
function cameraRow(model, name) {
  const row = document.createElement('div');
  row.className = 'cam-row';
  // Das Modell kommt aus der Liste oder von der Karte und muss exakt stimmen – nur der Ordnername ist frei.
  row.innerHTML = `<div class="cam-pair">
      <input class="cam-model" value="${esc(model)}" readonly tabindex="-1" aria-label="${t('EXIF-Modell')}" title="${t('EXIF-Modell, wie es in den Fotos steht')}">
      <input class="cam-name" value="${esc(name)}" placeholder="${t('z. B. Fujifilm X-T2')}" aria-label="${t('Ordnername für {0}', esc(model))}">
    </div>
    <button type="button" class="icon-btn danger" data-tip="${t('Entfernen')}" aria-label="${t('{0} entfernen', esc(model))}">${ICON_TRASH}</button>`;
  row.querySelector('button').onclick = () => { row.remove(); updateCamerasEmpty(); markDirty(); };
  $('#cam-rows').append(row);
  updateCamerasEmpty();
  return row;
}
async function loadConfig() {
  config = await api('/api/config');
  fillSettings();
  if (!$('#source').value) $('#source').value = config.source || '';
  if (!$('#tab-nas').hidden) maybeCheckNAS();
}
// Den NAS-Tab gibt es nur, solange der Abgleich (gespeichert) an ist.
function updateNASTab() {
  const tab = document.querySelector('nav button[data-tab="nas"]');
  tab.hidden = config.nasSync === false;
  if (tab.hidden && !$('#tab-nas').hidden) document.querySelector('nav button[data-tab="settings"]').click();
}
// Größe der Oberfläche: zoom skaliert alles gleichmäßig, wie Strg+Plus im Browser.
// Gespeichert wird "" für normal; unbekannte Werte (Datei von Hand bearbeitet) gelten als normal.
const UI_SCALE = { small: 0.9, large: 1.15 }; // dieselben Werte wie uiZoom in server.go
const knownScale = (v) => (Object.hasOwn(UI_SCALE, v) ? v : 'normal');
const applyScale = (v) => { document.documentElement.style.zoom = UI_SCALE[knownScale(v)] || ''; };
// Farben: "system" (gespeichert als "") folgt dem Betriebssystem, sonst fest hell oder dunkel.
const knownTheme = (v) => (v === 'light' || v === 'dark' ? v : 'system');
const applyTheme = (v) => {
  const theme = knownTheme(v);
  if (theme === 'system') delete document.documentElement.dataset.theme; else document.documentElement.dataset.theme = theme;
};
// Sprache: "system" (gespeichert als "") wie das Betriebssystem bzw. der Browser.
// Umgestellt wird erst nach dem Speichern – die Seite lädt dann neu.
const knownLang = (v) => (v === 'de' || v === 'en' ? v : 'system');
$('#settings').addEventListener('change', (e) => {
  if (e.target.name === 'uiScale') applyScale(e.target.value);
  if (e.target.name === 'theme') applyTheme(e.target.value);
});

// fillSettings schreibt die gespeicherten Einstellungen (config) ins Formular –
// beim Laden und bei „Abbrechen“, das so alle ungespeicherten Änderungen verwirft.
function fillSettings() {
  const f = $('#settings');
  f.uiScale.value = knownScale(config.uiScale);
  applyScale(f.uiScale.value);
  f.theme.value = knownTheme(config.theme);
  applyTheme(f.theme.value);
  f.language.value = knownLang(config.language);
  for (const k of ['source', 'workDir', 'archiveDir', 'photoFolder', 'videoFolder', 'exportFolder']) f[k].value = config[k] ?? '';
  f.nasSync.checked = config.nasSync !== false;
  f.archiveDir.disabled = f.deletePreselect.disabled = !f.nasSync.checked;
  f.deletePreselect.checked = !!config.deletePreselect;
  for (const b of document.querySelectorAll('.pick')) b.hidden = !config.desktop; // Ordner-Dialog nur in der Desktop-App
  updatePickButtons();
  updateNASTab();
  setTemplate(tplKey(config.layout, config.noEventGrouping));
  renderStructureExample();
  $('#cam-rows').innerHTML = '';
  Object.entries(config.cameras || {}).sort().forEach(([m, n]) => cameraRow(m, n));
  updateCamerasEmpty();
  setSaveState('clean');
}
$('#discard').onclick = fillSettings;
// checkNAS prüft den gespeicherten NAS-Ordner: erreichbar, beschreibbar, nicht
// im Arbeitsordner, und ob oben nur Fotoordner liegen. Der Server wartet
// höchstens ein paar Sekunden, auch wenn das NAS aus ist.
let nasCheckSeq = 0;
let nasCheckedKey = null; // NAS-Ordner der letzten Prüfung (null = seit dem Start noch nie)
// Neu geprüft wird nur, wenn sich der NAS-Ordner ändert (Wunsch des Nutzers) –
// nicht bei anderen Einstellungen. Die Hinweise auf fremde oder anders
// geschriebene Ordner hängen zwar auch an Arbeitsordner und Kameras; nach so einer
// Änderung aktualisiert sie "Jetzt prüfen".
const nasCheckKey = () => config?.archiveDir || '';
// maybeCheckNAS prüft beim Öffnen der NAS-Seite nur, wenn es nötig ist: das erste
// Mal in dieser Sitzung oder nachdem sich der NAS-Ordner geändert hat. Sonst
// bleibt das letzte Ergebnis mit Uhrzeit stehen – jede Prüfung weckt das NAS und
// legt kurz eine Testdatei an. Neu prüfen geht jederzeit mit „Jetzt prüfen“.
function maybeCheckNAS() {
  if (nasCheckKey() !== nasCheckedKey) checkNAS();
}
async function checkNAS(immediate = false) {
  const dir = config?.archiveDir || '';
  const status = $('#nas-status');
  const seq = ++nasCheckSeq; // nur die letzte Prüfung zählt, falls mehrere unterwegs sind
  nasCheckedKey = nasCheckKey();
  status.className = 'nas-status';
  $('#nas-path').hidden = !dir;
  $('#nas-dir').textContent = dir;
  $('#nas-check').hidden = !dir;
  if (!dir) {
    $('#nas-when').textContent = '';
    status.textContent = t('Noch kein NAS-Ordner eingestellt.');
    $('#nas-settings').hidden = false;
    $('#nas-settings').textContent = t('NAS-Ordner in den Einstellungen festlegen');
    return;
  }
  setBusy($('#nas-check'), true);
  const done = showLoading(() => {
    if (seq !== nasCheckSeq) return; // eine neuere Prüfung hat schon übernommen
    status.className = 'nas-status loading';
    status.textContent = t('Prüfe NAS …');
    $('#nas-when').textContent = '';
    $('#nas-settings').hidden = true;
    $('#nas-check').disabled = true;
  }, immediate);
  let res;
  try {
    res = await api('/api/archive/check', { archiveDir: dir });
  } catch (err) { res = { error: err.message }; }
  await done();
  if (seq !== nasCheckSeq) return;
  setBusy($('#nas-check'), false);
  $('#nas-check').disabled = false;
  status.className = 'nas-status';
  $('#nas-when').textContent = t('geprüft um {0}', new Date().toLocaleTimeString(LOCALE, { hour: '2-digit', minute: '2-digit' }));
  status.classList.add(res.ok ? (res.foreign?.length ? 'warn' : 'ok') : 'error');
  // Fast gleich heißende Kameraordner zuerst: Das ist kein fremder Ordner, nur
  // eine andere Schreibweise. Lösen lässt es sich nur auf dem NAS – den Namen der
  // Kamera zu ändern hülfe nicht, der lokale Ordner hieße weiter wie bisher.
  const alike = Object.entries(res.lookalike || {});
  const others = (res.foreign || []).filter((n) => !res.lookalike?.[n]);
  if (!res.ok) status.textContent = res.error;
  else if (alike.length) {
    status.textContent = alike.map(([found, want]) => t('Auf dem NAS heißt der Kameraordner „{0}“, bei dir „{1}“.', found, want)).join(' ')
      + ' ' + t('Der Sync würde daneben einen zweiten Ordner anlegen. Benenne den Ordner auf dem NAS im Explorer um, damit beide gleich heißen, und prüf dann erneut.')
      + (others.length ? ' ' + t('Außerdem liegt hier: {0}.', shortList(others)) : '');
  } else if (others.length) {
    status.textContent = t('NAS erreichbar, aber hier liegt etwas, das nicht nach deinen Fotoordnern aussieht: {0}. Ist das wirklich dein eigener Ordner?', shortList(others));
  } else status.textContent = t('NAS erreichbar – rawflow darf dort schreiben.');
  // Bei falschem Pfad oder fremden Ordnern direkt zur Einstellung – nicht bei
  // bloß anders geschriebenen Kameraordnern, die löst die Einstellung nicht.
  $('#nas-settings').textContent = t('NAS-Ordner in den Einstellungen ändern');
  $('#nas-settings').hidden = res.ok && !others.length;
}
$('#nas-settings').onclick = () => {
  document.querySelector('nav button[data-tab="settings"]').click();
  $('#settings').archiveDir.focus();
};
// "Papa, Backup, Musik, Filme, Scans und 12 weitere"
function shortList(names, max = 5) {
  const head = names.slice(0, max).join(', ');
  return names.length > max ? t('{0} und {1} weitere', head, fmtNum(names.length - max)) : head;
}
$('#nas-check').onclick = () => { if (!isBusy($('#nas-check'))) checkNAS(true); };

// --- Sync-Vorschau ---
// Läuft nur auf Knopfdruck: Bei vielen Ordnern übers Netz dauert das Durchlaufen.
const ACTION_LABEL = { kopieren: t('kopieren'), ersetzen: t('ersetzen'), verschieben: t('verschieben'), doppelt: t('schon da') };
let syncSeq = 0;
let syncView = 0; // Nummer der Vorschau – die Vorschaubilder gehen nur per Nummer
let syncTodo = []; // Ordner mit Änderungen – ihre Dateien baut die Liste erst beim Aufklappen
let syncSame = []; // Ordner, die schon gleich sind – der Sync trägt sie nur ins Protokoll ein
let syncTimer, syncSamples = [];
// Ordner (klein), die beim letzten Sync angehakt waren. Nach dem Sync bleiben nur
// sie angehakt; nach einem Neuladen mitten im Sync ist sie leer – dann lieber nichts als alles.
let syncPicked = null;
let keepNext = null; // Auswahl für das nächste "Neu berechnen" nach einem Sync (siehe dort)
let syncShown = null; // wartet, bis der Spinner mindestens LOADING_MIN zu sehen war
let syncEnding = false; // das Ende wird gerade angezeigt (pollSync kann doppelt laufen)

// keep (Set, Ordner klein): nur diese angehakt lassen – nach einem Sync, damit
// nicht aus Versehen wieder alle angehakt sind. Ohne keep ist alles angehakt.
async function previewSync(keep = null) {
  const btn = $('#sync-preview'), status = $('#sync-status'), list = $('#sync-folders');
  if (isBusy(btn) || syncTimer) return; // vor ++syncSeq: sonst hielte sich der laufende Vergleich für veraltet; während des Syncs nicht
  setBusy(btn, true);
  const seq = ++syncSeq;
  let shown = false;
  const done = showLoading(() => {
    shown = true;
    btn.disabled = true;
    status.className = 'sync-status loading';
    status.textContent = t('Vergleiche Arbeitsordner und NAS …');
    list.hidden = true;
    $('#sync-actions').hidden = true;
    $('#delete-panel').hidden = true;
    $('#free-panel').hidden = true;
  }, true); // sofort: Das Ergebnis ist oft dasselbe wie vorher – sonst sähe der Klick wirkungslos aus
  let res;
  try {
    // Der Vergleich läuft auf dem Server als Job: nachfragen, bis er fertig ist.
    // Zwischenstände zeigen, wie weit er ist – bei einem großen Archiv dauert das.
    res = await api('/api/archive/preview', {});
    const job = res.job;
    while (!res.done) {
      if (res.progress && shown && seq === syncSeq) {
        const { local, nas } = res.progress;
        status.textContent = nas
          ? t('Vergleiche Arbeitsordner und NAS … {0} lokal, {1} auf dem NAS gelesen', plural(local, 'Ordner', 'Ordner'), fmtNum(nas))
          : t('Vergleiche Arbeitsordner und NAS … {0} lokal gelesen', plural(local, 'Ordner', 'Ordner'));
      }
      await new Promise((r) => setTimeout(r, 250));
      res = await api('/api/archive/preview/status');
      if (!res.job) throw new Error(t('rawflow wurde neu gestartet – nochmal berechnen.'));
      if (res.job !== job) throw new Error(t('Inzwischen wurde neu berechnet (anderes Fenster?) – nochmal versuchen.'));
    }
  } catch (err) { res = { error: err.message }; }
  await done();
  if (seq !== syncSeq) return;
  setBusy(btn, false);
  btn.disabled = !!syncTimer; // während eines Syncs bleibt er gesperrt
  btn.textContent = t('Neu berechnen');
  status.className = 'sync-status';
  list.hidden = true;
  $('#sync-actions').hidden = true;
  if (res.error) {
    status.classList.add('error');
    status.textContent = res.error;
    $('#delete-panel').hidden = true;
    $('#free-panel').hidden = true;
    return;
  }
  // "3 Dateien kopieren, 1 ersetzen" – das Substantiv nur beim ersten Teil.
  const files = (n) => (parts.length ? fmtNum(n) : plural(n, 'Datei', 'Dateien'));
  const parts = [];
  if (res.copy) parts.push(t('{0} kopieren', files(res.copy)));
  if (res.replace) parts.push(t('{0} ersetzen', files(res.replace)));
  if (res.move) parts.push(t('{0} verschieben', files(res.move)));
  const time = t('(Stand {0})', new Date().toLocaleTimeString(LOCALE, { hour: '2-digit', minute: '2-digit' }));
  const dupes = res.duplicate
    ? tn(res.duplicate, '{0} Datei liegt schon an anderer Stelle auf dem NAS und wird nicht nochmal kopiert',
      '{0} Dateien liegen schon an anderer Stelle auf dem NAS und werden nicht nochmal kopiert')
    : '';
  if (!parts.length && !dupes) {
    status.classList.add('ok');
    status.textContent = `${t('Alles schon auf dem NAS – {0}, {1}, {2}.', plural(res.localFolders || 0, 'Ordner', 'Ordner'),
      plural(res.localFiles || 0, 'Datei', 'Dateien'), fmtBytes(res.localBytes || 0))} ${time}`;
  } else if (!parts.length) {
    status.innerHTML = `<strong>${t('Nichts zu kopieren.')}</strong> ${esc(dupes)}. <span class="muted">${time}</span>`;
  } else {
    // "würde": Es ist eine Vorschau, übertragen ist noch nichts.
    status.innerHTML = t('Der Sync würde {0}', `<strong>${esc(parts.join(', '))}</strong>`)
      + (res.bytes ? ` (${fmtBytes(res.bytes)})` : '') + '.'
      + (dupes ? ` ${esc(dupes)}.` : '')
      + ` <span class="muted">${time}</span>`;
  }
  // Nummern für die Vorschaubilder: der Reihe nach über alle Änderungen, wie der Server sie zählt.
  let ti = 0;
  for (const f of res.folders || []) for (const c of f.changes || []) c.ti = ti++;
  syncView = res.previewId || 0;
  keepNext = null; // erst jetzt: Scheitert der Vergleich, gilt die Auswahl beim nächsten Versuch noch
  renderSyncFolders(res.folders || [], keep);
  renderDelete(res);
  renderFree(res);
}

function renderSyncFolders(folders, keep = null) {
  const list = $('#sync-folders');
  const todo = folders.filter((f) => f.changes?.length);
  const same = folders.filter((f) => f.state === 'gleich');
  const onlyNAS = folders.filter((f) => f.state === 'nur-nas' && f.onlyNas); // ohne die, die der Sync leer räumt
  const keptFiles = folders.reduce((n, f) => n + f.onlyNas, 0);
  syncTodo = todo;
  syncSame = same.map((f) => f.folder);
  const picked = (f) => !keep || keep.has(f.folder.toLowerCase());
  let html = todo.length > 1 ? `<label class="check sync-all"><input type="checkbox" id="sync-all" class="sync-pick"> ${t('Alle Ordner')}</label>` : '';
  html += todo.map((f, i) => syncFolderRow(f, i, picked(f))).join('');
  const rest = [];
  if (same.length) rest.push(tn(same.length, '{0} Ordner ist schon gleich', '{0} Ordner sind schon gleich'));
  if (onlyNAS.length) rest.push(tn(onlyNAS.length, '{0} Ordner liegt nur auf dem NAS', '{0} Ordner liegen nur auf dem NAS'));
  if (keptFiles) rest.push(tn(keptFiles, '{0} Datei nur auf dem NAS – bleibt, gelöscht wird nichts', '{0} Dateien nur auf dem NAS – bleiben, gelöscht wird nichts'));
  if (rest.length) html += `<p class="sync-rest muted">${esc(rest.join(' · '))}</p>`;
  list.innerHTML = html;
  list.hidden = !html;
  $('#sync-actions').hidden = !todo.length;
  updateSyncSelection();
}

// pickedFolders: die angehakten Ordner mit Änderungen.
const pickedFolders = () => [...document.querySelectorAll('#sync-folders .sync-folder .sync-pick:checked')]
  .map((c) => syncTodo[c.closest('.sync-folder').dataset.i]).filter(Boolean);

function updateSyncSelection() {
  const picked = pickedFolders();
  const all = $('#sync-all');
  if (all) {
    all.checked = picked.length === syncTodo.length;
    all.indeterminate = picked.length > 0 && picked.length < syncTodo.length; // "teilweise"
  }
  const bytes = picked.reduce((n, f) => n + f.bytes, 0);
  // Dateien, die der Sync anfasst – ohne die, die schon woanders auf dem NAS liegen.
  const files = picked.reduce((n, f) => n + f.changes.filter((c) => c.action !== 'doppelt').length, 0);
  const parts = [];
  if (picked.length < syncTodo.length) parts.push(t('{0} von {1} ausgewählt', fmtNum(picked.length), plural(syncTodo.length, 'Ordner', 'Ordnern')));
  if (files) parts.push(plural(files, 'Datei', 'Dateien'));
  if (bytes) parts.push(fmtBytes(bytes));
  $('#sync-selection').textContent = parts.join(' · ');
  $('#sync-start').disabled = !picked.length || !!syncTimer;
}
// Die Fläche ums Häkchen (pick-hit) hakt an, statt den Ordner aufzuklappen –
// wer knapp daneben klickt, meint das Häkchen.
$('#sync-folders').addEventListener('click', (e) => {
  const hit = e.target.closest('.pick-hit');
  if (!hit || e.target.matches('input')) return; // aufs Häkchen selbst: macht der Browser
  e.preventDefault(); // nicht aufklappen
  hit.querySelector('input').click();
});
$('#sync-folders').addEventListener('change', (e) => {
  if (e.target.id === 'sync-all') {
    document.querySelectorAll('#sync-folders .sync-folder .sync-pick').forEach((c) => { c.checked = e.target.checked; });
  }
  updateSyncSelection();
});

$('#sync-start').onclick = async () => {
  const picked = pickedFolders();
  if (!picked.length || syncTimer || isBusy($('#sync-preview'))) return; // erst die laufende Berechnung abwarten
  // Ersetzen überschreibt die Version auf dem NAS – vorher nachfragen.
  const groups = picked
    .map((f) => ({ folder: f.folder, files: f.changes.filter((c) => c.action === 'ersetzen').map((c) => c.path.slice(f.folder.length + 1)) })) // wie in der Liste: RAW\…
    .filter((g) => g.files.length);
  const replace = groups.flatMap((g) => g.files);
  if (replace.length && !(await confirmDialog({
    text: t('Bist du sicher, dass du {0} auf dem NAS ersetzen willst? Die Version auf dem NAS wird durch deine lokale überschrieben.', plural(replace.length, 'Datei', 'Dateien')),
    groups,
    ok: tn(replace.length, 'Datei ersetzen', '{0} Dateien ersetzen'),
  }))) return;
  if (syncTimer) return; // inzwischen anderswo gestartet
  syncPicked = new Set(picked.map((f) => f.folder.toLowerCase()));
  $('#sync-start').disabled = true;
  try {
    // Die schon gleichen Ordner gehen mit: Der Sync trägt sie ins Protokoll ein,
    // damit er sie später verschieben darf. Kopiert wird dort nichts.
    await api('/api/archive/sync', { folders: [...picked.map((f) => f.folder), ...syncSame] });
  } catch (err) {
    $('#sync-status').className = 'sync-status error';
    $('#sync-status').textContent = err.message;
    $('#sync-start').disabled = false;
    return;
  }
  followSync();
};

// followSync zeigt den laufenden Sync an, bis er fertig ist.
// --- Auf dem NAS löschen ---
// Vorschläge kommen mit jeder Vorschau (res.delete): Dateien, die der Sync
// gebracht hat und die lokal fehlen. JPG + RAF mit gleichem Namen sind eine
// Kachel; gelöscht wird erst nach Nachfrage, und zwar als Job wie der Sync.
let delPreview = 0; // Nummer der Vorschau – die Vorschaubilder gehen nur per Nummer
let delFiles = [];
let delTotal = 0; // Aufnahmen (Kacheln)

function renderDelete(res) {
  delPreview = res.previewId || 0;
  delFiles = res.delete || [];
  const empty = res.emptyFolders || [];
  $('#delete-panel').hidden = false; // auch ohne Vorschläge: sagen, dass nichts zu löschen ist
  $('#delete-blocked').hidden = !res.deleteBlocked;
  $('#delete-blocked-text').textContent = res.deleteBlocked || '';
  // Ordner → { folder, was, emptied, subs, files, shots }. Lokal geleerte
  // Unterordner (emptied) bekommen eine eigene Gruppe mit Warnung, ganz unten.
  const groups = new Map();
  delFiles.forEach((d, i) => {
    const gk = [d.folder, d.nasFolder, !!d.emptied].join('|').toLowerCase();
    if (!groups.has(gk)) groups.set(gk, { folder: d.folder, was: renamedFrom(d), emptied: !!d.emptied, whole: !!d.folderEmpty, subs: new Set(), files: [] });
    if (d.emptied) groups.get(gk).subs.add(emptiedSub(d) || t('Ordner'));
    groups.get(gk).files.push({ ...d, i });
  });
  for (const g of groups.values()) g.shots = groupShots(g.files, (d) => d.path.slice(d.nasFolder.length + 1));
  delTotal = [...groups.values()].reduce((n, g) => n + g.shots.length, 0);
  const pre = !!config?.deletePreselect;
  let html = groups.size + (empty.length ? 1 : 0) > 1 ? `<label class="check sync-all"><input type="checkbox" id="delete-all"> ${t('Alle')}</label>` : '';
  for (const g of [...groups.values()].sort((a, b) => a.emptied - b.emptied)) {
    const parts = g.folder.split(/[\\/]/);
    const bytes = g.files.reduce((n, f) => n + f.size, 0);
    html += `<div class="delete-group"><label class="check delete-head"><input type="checkbox" class="del-pick-folder">
      <span class="crumb muted">${esc(parts.slice(0, -1).join(' \\ '))} \\</span> <strong>${esc(parts.at(-1))}</strong>
      ${g.was ? `<span class="muted">${t('liegt auf dem NAS noch in {0}', esc(g.was))}</span>` : ''}
      ${g.emptied ? `<span class="badge warn" title="${g.whole
        ? t('Lokal liegt in diesem Ordner nichts mehr. Ist er nach dem Löschen auch auf dem NAS leer, entfernt rawflow ihn auf beiden Seiten.')
        : t('Lokal liegt in {0} nichts mehr.', esc([...g.subs].join(', ')))} ${t('Hast du die Fotos nur woandershin verschoben, lass sie stehen.')}">${g.whole ? t('lokal alles gelöscht') : t('lokal alles aus {0} gelöscht', esc([...g.subs].join(', ')))}</span>` : ''}
      <span class="meta">${plural(g.shots.length, 'Foto', 'Fotos')} · ${fmtBytes(bytes)}</span></label><div class="thumbs">`;
    for (const s of g.shots) {
      // Liegt im selben Ordner noch eine Datei mit dem Namen (verschoben + bearbeitet?): nie vorab anhaken.
      const elsewhere = s.files.find((f) => f.elsewhere)?.elsewhere;
      const title = s.files.map((f) => `${f.path} · ${fmtBytes(f.size)}`).join('\n')
        + (elsewhere ? '\n' + t('Im selben Ordner liegt lokal noch {0}', elsewhere) : '');
      html += tileHTML(s, s.img && `/api/archive/thumb?p=${delPreview}&i=${s.img.i}`, {
        tag: 'label', cls: ' del-tile', title,
        before: `<input type="checkbox" class="del-pick" data-i="${s.files.map((f) => f.i).join(',')}"${pre && !elsewhere && !g.emptied ? ' checked' : ''} aria-label="${t('{0} löschen', esc(s.base))}">`,
        after: elsewhere ? `<span class="tile-badge warn">${t('noch lokal?')}</span>` : '',
      });
    }
    html += '</div></div>';
  }
  if (empty.length) {
    const row = (f) => {
      const parts = f.split(/[\\/]/);
      return `<li><label class="check"><input type="checkbox" class="del-pick-empty" data-folder="${esc(f)}"${pre ? ' checked' : ''}>
        <span class="crumb muted">${esc(parts.slice(0, -1).join(' \\ '))} \\</span> <strong>${esc(parts.at(-1))}</strong></label></li>`;
    };
    html += `<div class="delete-group"><div class="delete-head"><strong>${t('Leere Ordner auf dem NAS')}</strong><span class="meta">${t('lokal nicht mehr da')}</span></div>
      <ul class="delete-empty">${empty.map(row).join('')}</ul></div>`;
  }
  const list = $('#delete-list');
  list.innerHTML = html;
  list.hidden = !html;
  fixThumbs(list);
  $('#delete-actions').hidden = !html;
  const intro = $('#delete-intro');
  intro.className = 'sync-status'; // auch "Nichts zu löschen" neutral – das ist eine Auskunft, kein Erfolg
  intro.textContent = delTotal ? t('Lokal gelöscht, auf dem NAS noch da. Hak an, was auch dort weg soll.')
    : html ? t('Diese Ordner sind auf dem NAS leer und lokal nicht mehr da.')
    : t('Nichts zu löschen – alles, was der Sync aufs NAS gebracht hat, liegt lokal noch.');
  intro.hidden = !html && !!res.deleteBlocked; // gesperrt: Das sagt die Box darunter
  updateDeleteSelection();
}

// --- Lokal Platz schaffen ---
// Ordner, die komplett auf dem NAS liegen (res.free), lokal löschen. Nichts ist
// vorab angehakt; welche Ordner wirklich gehen, prüft der Server im Job nochmal.
let freeFolders = [];

function renderFree(res) {
  freeFolders = res.free || [];
  const open = freeFolders.filter((f) => !f.blocked);
  $('#free-panel').hidden = false;
  let html = open.length > 1 ? `<label class="check sync-all"><input type="checkbox" id="free-all"> ${t('Alle')}</label>` : '';
  for (const [i, f] of freeFolders.entries()) {
    const parts = f.folder.split(/[\\/]/);
    const meta = `<span class="meta">${plural(f.files, 'Datei', 'Dateien')} · ${fmtBytes(f.bytes)}</span>`;
    const name = `<span class="crumb muted">${esc(parts.slice(0, -1).join(' \\ '))} \\</span> <strong>${esc(parts.at(-1))}</strong>`;
    html += f.blocked
      ? `<div class="delete-head free-row blocked" title="${t('Bleibt: {0}', esc(f.blocked))}"><input type="checkbox" disabled aria-label="${t('gesperrt')}"> ${name}
          <span class="reason">${esc(f.blocked)}</span>${meta}</div>`
      : `<label class="check delete-head free-row"><input type="checkbox" class="free-pick" data-i="${i}"> ${name}${meta}</label>`;
  }
  const list = $('#free-list');
  list.innerHTML = html;
  list.hidden = !freeFolders.length;
  $('#free-actions').hidden = !open.length;
  const intro = $('#free-intro');
  intro.className = 'sync-status';
  intro.textContent = freeFolders.length
    ? t('Diese Ordner liegen komplett auf dem NAS. Lokal löschen schafft Platz – auf dem NAS bleiben sie.')
    : res.freeBlocked || res.deleteBlocked || t('Noch nichts – sobald ein Ordner komplett auf dem NAS liegt, kannst du ihn hier lokal löschen.');
  updateFreeSelection();
}

const pickedFree = () => [...$('#free-list').querySelectorAll('.free-pick:checked')].map((c) => freeFolders[c.dataset.i]);

function updateFreeSelection() {
  const boxes = [...$('#free-list').querySelectorAll('.free-pick')];
  const picked = pickedFree();
  const all = $('#free-all');
  if (all) {
    all.checked = picked.length > 0 && picked.length === boxes.length;
    all.indeterminate = picked.length > 0 && picked.length < boxes.length;
  }
  const bytes = picked.reduce((n, f) => n + f.bytes, 0);
  $('#free-selection').textContent = picked.length ? t('{0} · {1} frei', plural(picked.length, 'Ordner', 'Ordner'), fmtBytes(bytes)) : '';
  const btn = $('#free-start');
  btn.textContent = picked.length ? t('{0} lokal löschen', plural(picked.length, 'Ordner', 'Ordner')) : t('Lokal löschen');
  btn.disabled = !picked.length || !!syncTimer;
}

$('#free-list').addEventListener('change', (e) => {
  if (e.target.id === 'free-all') $('#free-list').querySelectorAll('.free-pick').forEach((c) => { c.checked = e.target.checked; });
  updateFreeSelection();
});

$('#free-start').onclick = async () => {
  const picked = pickedFree();
  if (!picked.length || syncTimer || isBusy($('#sync-preview'))) return;
  const bytes = picked.reduce((n, f) => n + f.bytes, 0);
  const text = [
    t('{0} ({1}) lokal endgültig löschen?', plural(picked.length, 'Ordner', 'Ordner'), fmtBytes(bytes)),
    t('Vorher liest rawflow jede Datei lokal und auf dem NAS und prüft sie per SHA-256 – passt etwas nicht, bleibt der Ordner.'),
    t('Danach liegen die Fotos nur noch auf dem NAS; ohne Snapshot dort gibt es keine zweite Kopie.'),
    picked.length === 1 ? t('Lightroom zeigt ihn danach als fehlend, bis du ihn dort entfernst.') : t('Lightroom zeigt sie danach als fehlend, bis du sie dort entfernst.'),
  ].join(' ');
  const groups = [{ folder: t('Lokal löschen'), files: picked.map((f) => f.folder) }];
  if (!(await confirmDialog({ text, groups, ok: $('#free-start').textContent }))) return;
  if (syncTimer) return;
  syncPicked = new Set(pickedFolders().map((f) => f.folder.toLowerCase())); // Sync-Auswahl bleibt danach stehen
  $('#free-start').disabled = true;
  try {
    await api('/api/archive/free', { folders: picked.map((f) => f.folder) });
  } catch (err) {
    $('#free-intro').className = 'sync-status error';
    $('#free-intro').textContent = err.message;
    updateFreeSelection();
    return;
  }
  followSync('free');
};

// emptiedSub: der lokal leere Unterordner einer Datei, z. B. "RAW" ("" = direkt im Fotoordner).
function emptiedSub(d) {
  return d.path.slice(d.nasFolder.length + 1).split(/[\\/]/).slice(0, -1).join('\\');
}

// renamedFrom: alter Ordnername auf dem NAS, wenn der Ordner lokal umbenannt wurde.
function renamedFrom(d) {
  return d.nasFolder.toLowerCase() === d.folder.toLowerCase() ? '' : d.nasFolder.split(/[\\/]/).at(-1);
}

// pickedDelete: angehakte Dateien (Einträge aus delFiles) und leere Ordner.
function pickedDelete() {
  const files = [...document.querySelectorAll('#delete-list .del-pick:checked')]
    .flatMap((c) => c.dataset.i.split(',').map((i) => delFiles[+i]));
  const folders = [...document.querySelectorAll('#delete-list .del-pick-empty:checked')].map((c) => c.dataset.folder);
  return { files, folders };
}

function updateDeleteSelection() {
  const list = $('#delete-list');
  const tri = (box, items) => {
    const on = items.filter((c) => c.checked).length;
    box.checked = on > 0 && on === items.length;
    box.indeterminate = on > 0 && on < items.length;
  };
  list.querySelectorAll('.delete-group').forEach((g) => {
    const box = g.querySelector('.del-pick-folder');
    if (box) tri(box, [...g.querySelectorAll('.del-pick')]);
  });
  const all = $('#delete-all');
  if (all) tri(all, [...list.querySelectorAll('.del-pick, .del-pick-empty')]);
  const { files, folders } = pickedDelete();
  const shots = list.querySelectorAll('.del-pick:checked').length;
  const parts = [];
  if (delTotal) parts.push(t('{0} von {1} ausgewählt', fmtNum(shots), plural(delTotal, 'Foto', 'Fotos')));
  if (files.length) parts.push(`${plural(files.length, 'Datei', 'Dateien')} · ${fmtBytes(files.reduce((n, f) => n + f.size, 0))}`);
  if (folders.length) parts.push(plural(folders.length, 'leerer Ordner', 'leere Ordner'));
  $('#delete-selection').textContent = parts.join(' · ');
  const btn = $('#delete-start');
  btn.textContent = files.length ? t('{0} löschen', plural(files.length, 'Datei', 'Dateien')) : folders.length ? t('Ordner entfernen') : t('Löschen');
  btn.disabled = (!files.length && !folders.length) || !!syncTimer;
}

$('#delete-list').addEventListener('change', (e) => {
  const set = (boxes) => boxes.forEach((c) => { c.checked = e.target.checked; });
  if (e.target.id === 'delete-all') set($('#delete-list').querySelectorAll('.del-pick, .del-pick-empty'));
  else if (e.target.classList.contains('del-pick-folder')) set(e.target.closest('.delete-group').querySelectorAll('.del-pick'));
  updateDeleteSelection();
});

$('#delete-start').onclick = async () => {
  const { files, folders } = pickedDelete();
  if ((!files.length && !folders.length) || syncTimer || isBusy($('#sync-preview'))) return;
  const byFolder = new Map();
  for (const d of files) {
    const name = d.nasFolder.split(/[\\/]/).at(-1) + (renamedFrom(d) ? ' ' + t('(lokal jetzt {0})', d.folder.split(/[\\/]/).at(-1)) : '')
      + (d.folderEmpty ? ' – ' + t('lokal alles gelöscht') : d.emptied ? ' – ' + t('lokal alles aus {0} gelöscht', emptiedSub(d)) : '');
    if (!byFolder.has(name)) byFolder.set(name, []);
    byFolder.get(name).push(d.path.split(/[\\/]/).slice(-2).join('\\')); // RAW\DSCF0001.RAF
  }
  const groups = [...byFolder].map(([folder, list]) => ({ folder, files: list }));
  if (folders.length) groups.push({ folder: t('Leere Ordner'), files: folders });
  let text = files.length
    ? t('Bist du sicher, dass du {0} auf dem NAS löschen willst?', plural(files.length, 'Datei', 'Dateien'))
    : t('{0} auf dem NAS entfernen?', plural(folders.length, 'Leeren Ordner', 'Leere Ordner'));
  if (files.length && folders.length) text += ' ' + t('Dazu {0}.', plural(folders.length, 'leerer Ordner', 'leere Ordner'));
  if (files.length) text += ' ' + t('Ohne Snapshot auf dem NAS ist das endgültig – rawflow hat keinen Papierkorb.');
  // Lokal ausgeräumt: ganze Ordner (verschwinden danach auf beiden Seiten) und einzelne Unterordner.
  const names = (list) => [...new Map(list.map((n) => [n.toLowerCase(), n])).values()];
  // Ganz weg nur, wenn alle Vorschläge des Ordners angehakt sind – sonst bleibt er.
  const picked = new Set(files.map((d) => d.path.toLowerCase()));
  const all = (d) => delFiles.every((x) => x.folder.toLowerCase() !== d.folder.toLowerCase() || picked.has(x.path.toLowerCase()));
  const base = (d) => d.folder.split(/[\\/]/).at(-1);
  const whole = names(files.filter((d) => d.folderEmpty && all(d)).map(base));
  const part = names(files.filter((d) => d.emptied && !(d.folderEmpty && all(d))).map((d) => [base(d), emptiedSub(d)].filter(Boolean).join('\\')));
  if (whole.length) {
    text += ' ' + (whole.length === 1
      ? t('„{0}“ ist lokal leer – ist er danach auch auf dem NAS leer, entfernt rawflow ihn auf beiden Seiten.', whole[0])
      : t('{0} Ordner sind lokal leer – sind sie danach auch auf dem NAS leer, entfernt rawflow sie auf beiden Seiten.', fmtNum(whole.length)));
  }
  if (part.length) text += ' ' + (part.length === 1 ? t('In „{0}“ ist lokal nichts mehr.', part[0]) : t('In {0} Ordnern ist lokal nichts mehr.', fmtNum(part.length)));
  if (whole.length || part.length) text += ' ' + t('Hast du Fotos nur woandershin verschoben, brich lieber ab.');
  if (files.length >= 50) text += ' ' + t('Das sind viele: Prüf lieber nochmal, ob du lokal wirklich so viel aussortiert hast.');
  if (!(await confirmDialog({ text, groups, ok: $('#delete-start').textContent }))) return;
  if (syncTimer) return;
  syncPicked = new Set(pickedFolders().map((f) => f.folder.toLowerCase())); // Sync-Auswahl bleibt danach stehen
  $('#delete-start').disabled = true;
  try {
    await api('/api/archive/delete', { files: files.map((d) => d.path), folders });
  } catch (err) {
    $('#delete-intro').className = 'sync-status error';
    $('#delete-intro').textContent = err.message;
    updateDeleteSelection();
    return;
  }
  followSync('delete');
};


// mode: 'sync', 'delete' (auf dem NAS) oder 'free' (lokal Platz schaffen).
function followSync(mode = 'sync') {
  $('#sync-progress').hidden = false;
  $('#sync-progress').className = 'panel job';
  $('#sync-progress-title').textContent = { sync: t('Sync läuft'), delete: t('Löschen läuft'), free: t('Prüfen und lokal löschen läuft') }[mode];
  // Wie bei "Jetzt prüfen": Der Spinner kommt sofort und bleibt mindestens LOADING_MIN.
  syncShown = showLoading(() => $('#sync-progress-title').classList.add('loading'), true);
  syncEnding = false;
  $('#sync-cancel').hidden = false;
  $('#sync-cancel').disabled = false;
  $('#sync-cancel').textContent = t('Abbrechen');
  $('#sync-preview').disabled = true;
  $('#sync-start').disabled = true;
  $('#delete-start').disabled = true;
  $('#free-start').disabled = true;
  syncSamples = [];
  clearInterval(syncTimer);
  syncTimer = setInterval(pollSync, 500);
  pollSync();
}
$('#sync-cancel').onclick = () => {
  $('#sync-cancel').disabled = true;
  $('#sync-cancel').textContent = t('Wird abgebrochen …');
  api('/api/archive/sync/cancel', {});
};

async function pollSync() {
  let p;
  try { p = await api('/api/archive/sync/status'); } catch { return; } // nächster Versuch in 500 ms
  if (!syncTimer) return; // eine verspätete Antwort, das Ergebnis steht schon da
  const errors = p.errors || [];
  $('#sync-bar').value = barValue(p);
  let text = p.comparing ? t('Vergleiche Arbeitsordner und NAS, prüfe Schreibzugriff …') : progressLine(p, syncSamples);
  if (p.finished) {
    if (syncEnding) return;
    syncEnding = true;
    clearInterval(syncTimer);
    await syncShown?.();
    syncTimer = null;
    $('#sync-progress-title').classList.remove('loading');
    $('#sync-cancel').hidden = true;
    if (!p.cancelled) $('#sync-bar').value = 1;
    const state = p.cancelled ? 'cancelled' : errors.length ? 'failed' : 'done';
    const errs = plural(errors.length, 'Fehler', 'Fehlern');
    $('#sync-progress').className = `panel job ${state}`;
    $('#sync-progress-title').textContent = (p.deleting
      ? { done: t('Löschen abgeschlossen'), failed: t('Löschen mit {0} abgeschlossen', errs), cancelled: t('Löschen abgebrochen') }
      : p.freeing
      ? { done: t('Platz schaffen abgeschlossen'), failed: t('Platz schaffen mit {0} abgeschlossen', errs), cancelled: t('Platz schaffen abgebrochen') }
      : { done: t('Sync abgeschlossen'), failed: t('Sync mit {0} abgeschlossen', errs), cancelled: t('Sync abgebrochen') })[state];
    const parts = (p.freeing
      ? [[p.freed, tn(p.freed, '1 Ordner lokal gelöscht ({1} frei)', '{0} Ordner lokal gelöscht ({1} frei)', fmtBytes(p.freedBytes))], [p.kept, t('{0} stehen gelassen', fmtNum(p.kept))]]
      : p.deleting
      ? [[p.deleted, t('{0} gelöscht', fmtNum(p.deleted))], [p.kept, t('{0} nicht gelöscht, weil sich etwas geändert hat', fmtNum(p.kept))],
        [p.foldersRemoved, tn(p.foldersRemoved, '{0} leerer Ordner entfernt', '{0} leere Ordner entfernt') + (p.localRemoved ? ' ' + t('({0} auch lokal)', fmtNum(p.localRemoved)) : '')]]
      : [[p.copied, t('{0} kopiert', fmtNum(p.copied))], [p.replaced, t('{0} ersetzt', fmtNum(p.replaced))], [p.moved, t('{0} verschoben', fmtNum(p.moved))], [p.skipped, t('{0} schon da', fmtNum(p.skipped))]])
      .filter(([n]) => n).map(([, s]) => s);
    text = parts.length ? parts.join(' · ') : p.deleting || p.freeing ? t('Nichts gelöscht.') : t('Nichts übertragen.');
    if (p.freed) text += ' – ' + t('vorher jede Datei per SHA-256 gegen das NAS geprüft');
    if (p.copied || p.replaced) text += ' – ' + t('jede Kopie per SHA-256 geprüft');
    text += ' · ' + t('Dauer {0}', fmtDuration(p.seconds));
    $('#sync-preview').disabled = false;
    // Nicht von selbst neu vergleichen – das liest das ganze NAS nochmal (unterwegs
    // per VPN spürbar). Die alten Listen stimmen nicht mehr: weg damit, bis zum Klick.
    keepNext = syncPicked || new Set();
    $('#sync-preview').textContent = t('Neu berechnen'); // auch nach Neuladen mitten im Sync
    $('#sync-folders').hidden = true;
    $('#sync-actions').hidden = true;
    $('#delete-panel').hidden = true;
    $('#free-panel').hidden = true;
    $('#sync-status').className = 'sync-status';
    $('#sync-status').textContent = t('„Neu berechnen“ zeigt, was jetzt noch fehlt.');
  }
  $('#sync-progress-text').textContent = text;
  $('#sync-errors').innerHTML = errors.map((e) => `<li>${esc(e)}</li>`).join('');
}

// Ein Fotoordner mit Änderungen, aufklappbar bis auf die einzelnen Dateien.
// Die Kacheln fehlen zunächst: Beim ersten Sync eines ganzen Archivs wären
// das zehntausende Elemente auf einmal – syncTiles baut sie beim Aufklappen.
function syncFolderRow(f, i, checked = true) {
  const count = {};
  for (const c of f.changes) count[c.action] = (count[c.action] || 0) + 1;
  const summary = Object.entries(count).map(([a, n]) => `${fmtNum(n)} ${ACTION_LABEL[a]}`).join(' · ');
  const name = f.folder.split(/[\\/]/);
  let badge = f.state === 'neu' ? `<span class="badge new">${t('neu')}</span>` : '';
  // Nur Verschiebungen aus einem einzigen Ordner: Er wurde lokal umbenannt – kein neuer Inhalt.
  // Der alte Ordner ist die Quelle ohne den Teil im Ordner (RAW\…) – so stimmt es auch,
  // wenn der alte Ordner tiefer oder flacher lag (andere Ordnerstruktur).
  const oldFolder = (c) => {
    if (c.action !== 'verschieben') return '';
    const rel = c.path.slice(f.folder.length); // beginnt mit \
    const src = c.from.replaceAll('/', '\\');
    return src.toLowerCase().endsWith(rel.toLowerCase()) ? src.slice(0, -rel.length) : '';
  };
  const from = new Set(f.changes.map(oldFolder));
  if (f.state === 'neu' && from.size === 1 && !from.has('')) {
    const old = [...from][0];
    badge = `<span class="badge nas" title="${t('vorher: {0}', esc(old))}">${t('umbenannt')}</span>`;
  }
  return `<details class="sync-folder" data-i="${i}"><summary>
      <span class="pick-hit"><input type="checkbox" class="sync-pick"${checked ? ' checked' : ''} aria-label="${t('{0} synchronisieren', esc(name.at(-1)))}"></span>
      <span class="crumb">${esc(name.slice(0, -1).join(' \\ '))} \\</span> <strong>${esc(name.at(-1))}</strong>${badge}
      <span class="meta">${esc(summary)}${f.bytes ? ` · ${fmtBytes(f.bytes)}` : ''}</span>
    </summary><div class="thumbs sync-thumbs"></div></details>`;
}

// syncTiles: die Dateien eines Ordners als Kacheln – JPG + RAF mit gleichem Namen
// im selben Unterordner sind eine Kachel. Badges nur für das, was nicht
// "kopieren" ist (das sagt schon die Zeile darüber).
function syncTiles(f) {
  const name = f.folder.split(/[\\/]/);
  const origin = (c) => { // Herkunft ohne den Teil, den sie mit diesem Ordner teilt (Kamera\Jahr\…)
    const src = (c.from || '').split(/[\\/]/);
    let same = 0;
    while (same < name.length - 1 && src[same] === name[same]) same++;
    return src.slice(same).join('\\');
  };
  // s.dir: RAW, Export, … ("" = direkt im Ordner)
  return groupShots(f.changes, (c) => c.path.slice(f.folder.length + 1)).map((s) => {
    const actions = [...new Set(s.files.map((c) => c.action))].filter((a) => a !== 'kopieren');
    const title = s.files.map((c) => `${ACTION_LABEL[c.action]}: ${c.path.slice(f.folder.length + 1)} · ${fmtBytes(c.size)}`
      + (c.from ? ` (${c.action === 'doppelt' ? t('liegt schon in {0}', origin(c)) : t('aus {0}', origin(c))})` : '')).join('\n');
    // Unterordner nur zeigen, wenn er etwas sagt – nicht beim Fotoordner (RAW) und
    // nicht bei Videos im Videoordner (das zeigt schon das Symbol). In eigener Zeile.
    const sub = s.dir.toLowerCase() === homeDir(s.video) ? '' : s.dir || t('(direkt im Ordner)');
    return tileHTML(s, s.img && `/api/archive/thumb?p=${syncView}&i=${s.img.ti}&side=local`, {
      title,
      after: (sub ? `<div class="tile-sub">${esc(sub)}</div>` : '')
        + actions.map((a) => `<span class="tile-badge${a === 'ersetzen' ? ' warn' : ''}">${esc(ACTION_LABEL[a])}</span>`).join(''),
    });
  }).join('');
}
// "toggle" steigt nicht auf – darum in der Capture-Phase am Container lauschen.
$('#sync-folders').addEventListener('toggle', (e) => {
  const d = e.target;
  if (!d.open || !d.matches('.sync-folder') || d.dataset.filled) return;
  const f = syncTodo[d.dataset.i];
  if (!f) return; // Ordner aus einer älteren Vorschau, schon ersetzt
  d.dataset.filled = '1';
  const tiles = d.querySelector('.sync-thumbs');
  tiles.innerHTML = syncTiles(f);
  fixThumbs(tiles);
}, true);
// "Neu berechnen": wieder alle angehakt, das Ergebnis des letzten Syncs/Löschens verschwindet.
// Nach einem Sync bleiben beim ersten Mal nur die Ordner angehakt, die er übertragen
// sollte – sonst wären aus Versehen wieder alle dabei.
$('#sync-preview').onclick = () => {
  if (!syncTimer) $('#sync-progress').hidden = true;
  previewSync(keepNext);
};
// --- Kamerasuche ---
// Durchsuchbare Liste: zuerst Modelle, die auf der eingelesenen Karte gefunden
// wurden, dann die eingebaute Liste. Schon hinzugefügte fehlen.
let knownCameras = [];
api('/api/cameras').then((l) => { knownCameras = l; }).catch(() => {});
let camMatches = [];
let camActive = -1;
function cameraCandidates(q) {
  const have = new Set([...document.querySelectorAll('#cameras .cam-model')].map((i) => i.value));
  const onCard = (lastPlan?.unknownCameras || []).map((u) => ({ model: u.model, name: u.name, card: true }));
  const all = [...onCard, ...knownCameras.filter((c) => !onCard.some((o) => o.model === c.model))];
  // Jedes Wort muss passen, Bindestriche und Leerzeichen egal: "sony a7", "xt2", "x-t2".
  const norm = (s) => s.toLowerCase().replace(/[^a-z0-9]/g, '');
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  return all.filter((c) => {
    if (have.has(c.model)) return false;
    const hay = `${c.name} ${c.model}`.toLowerCase();
    return words.every((w) => hay.includes(w) || norm(hay).includes(norm(w)));
  }).slice(0, 50);
}
function openCameraList() {
  camMatches = cameraCandidates($('#camera-search').value);
  camActive = camMatches.length ? 0 : -1;
  $('#camera-list').innerHTML = camMatches.length
    ? camMatches.map((c, i) => `<li data-i="${i}" role="option"><span class="ci-text">${esc(c.name)}<span class="ci-sub">${esc(c.model)}${c.card ? ' · ' + t('auf der Karte') : ''}</span></span></li>`).join('')
    : `<li class="empty">${t('Nicht dabei? Lies eine Karte ein – rawflow erkennt die Kamera dann selbst.')}</li>`;
  markCamera();
  $('#camera-list').hidden = false;
  $('#camera-search').setAttribute('aria-expanded', 'true');
}
function closeCameraList() {
  camMatches = []; // sonst fügt ein weiteres Enter die letzte Kamera nochmal hinzu
  camActive = -1;
  $('#camera-list').hidden = true;
  $('#camera-search').setAttribute('aria-expanded', 'false');
}
function markCamera() {
  $('#camera-list').querySelectorAll('li[data-i]').forEach((li) => li.classList.toggle('active', +li.dataset.i === camActive));
  $('#camera-list li.active')?.scrollIntoView({ block: 'nearest' });
}
function pickCamera(i) {
  const c = camMatches[i];
  if (!c) return;
  cameraRow(c.model, c.name);
  markDirty();
  $('#camera-search').value = '';
  closeCameraList();
}
// Tippen in der Suche ist keine Änderung der Einstellungen.
$('#camera-search').addEventListener('input', (e) => { e.stopPropagation(); openCameraList(); });
$('#camera-search').addEventListener('change', (e) => e.stopPropagation());
$('#camera-search').addEventListener('focus', openCameraList);
$('#camera-search').addEventListener('blur', closeCameraList);
$('#camera-list').addEventListener('mousedown', (e) => {
  e.preventDefault(); // sonst verliert die Suche vorher den Fokus und die Liste schließt sich
  const li = e.target.closest('li[data-i]');
  if (li) pickCamera(+li.dataset.i);
});
$('#camera-list').addEventListener('mousemove', (e) => {
  const li = e.target.closest('li[data-i]');
  if (li && +li.dataset.i !== camActive) { camActive = +li.dataset.i; markCamera(); }
});
$('#camera-search').addEventListener('keydown', (e) => {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    if ($('#camera-list').hidden) { openCameraList(); return; }
    if (!camMatches.length) return;
    camActive = (camActive + (e.key === 'ArrowDown' ? 1 : -1) + camMatches.length) % camMatches.length;
    markCamera();
  } else if (e.key === 'Enter') {
    e.preventDefault(); // nicht das Einstellungsformular absenden
    if (!$('#camera-list').hidden) pickCamera(camActive);
  } else if (e.key === 'Escape') {
    closeCameraList();
  }
});
$('#settings').onsubmit = async (e) => {
  e.preventDefault();
  if (saving) return;
  const f = e.target;
  // Neue Struktur, obwohl schon importiert wurde: Bestehendes zieht nicht mit um.
  const tpl = pickedTemplate();
  if (config.imported && tplKey(config.layout, config.noEventGrouping) !== `${tpl.layout}|${tpl.grouping}`
    && !(await confirmDialog({
      text: t('Schon importierte Ordner bleiben, wo sie sind – rawflow verschiebt nichts. Neue Importe landen in der neuen Struktur. Der NAS-Abgleich sieht danach nur noch Ordner, die zur neuen Struktur passen; die alten bleiben auf dem NAS unberührt liegen.'),
      ok: t('Struktur ändern'),
    }))) return;
  if (saving) return; // während der Nachfrage doch schon gespeichert (Strg+S)
  const cameras = {};
  document.querySelectorAll('#cam-rows .cam-row').forEach((row) => {
    const m = row.querySelector('.cam-model').value.trim();
    if (m) cameras[m] = row.querySelector('.cam-name').value.trim();
  });
  $('#save').disabled = $('#discard').disabled = true; // sofort: kein zweites Speichern
  saving = true;
  dirtyWhileSaving = false;
  const done = showLoading(() => setSaveState('saving'));
  const langBefore = config.language || '';
  try {
    config = await api('/api/config', {
      source: f.source.value.trim(), workDir: f.workDir.value.trim(),
      layout: tpl.layout, photoFolder: f.photoFolder.value.trim(), archiveDir: f.archiveDir.value.trim(), cameras,
      videoFolder: f.videoFolder.value.trim(), exportFolder: f.exportFolder.value.trim(),
      noEventGrouping: tpl.grouping, nasSync: f.nasSync.checked,
      deletePreselect: f.deletePreselect.checked, uiScale: knownScale(f.uiScale.value) === 'normal' ? '' : f.uiScale.value,
      theme: knownTheme(f.theme.value) === 'system' ? '' : f.theme.value,
      language: knownLang(f.language.value) === 'system' ? '' : f.language.value,
    });
    await done();
    saving = false;
    // Andere Sprache: Die Seite kommt vom Server schon übersetzt – neu laden, zurück in die Einstellungen.
    if ((config.language || '') !== langBefore) {
      sessionStorage.setItem('rawflow-tab', 'settings');
      location.reload();
      return;
    }
    f.archiveDir.value = config.archiveDir || ''; // der Server speichert den Pfad bereinigt
    updateNASTab();
    // Während des Speicherns weitergetippt und dann den Tab gewechselt: verwerfen.
    if (dirtyWhileSaving && $('#tab-settings').hidden) fillSettings();
    else setSaveState(dirtyWhileSaving ? 'dirty' : 'clean');
    // Eine schon eingelesene Karte mit den neuen Einstellungen neu planen.
    if (lastPlan) applyEvents(() => {});
  } catch (err) {
    await done();
    saving = false;
    setSaveState('error', t('Nicht gespeichert: {0}', err.message));
  }
};
// Strg+S speichert, wie in Desktop-Programmen gewohnt.
document.addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === 's' && !$('#tab-settings').hidden && !$('#confirm').open) {
    e.preventDefault();
    if (!$('#save').disabled) $('#settings').requestSubmit();
  }
});

// --- Laufwerke ---
// Gefundene Karten (Laufwerke mit DCIM-Ordner) werden als Vorschläge im
// Quellfeld angezeigt (<datalist>). Freie Eingabe bleibt möglich.
// --- Kamerakarten ---
let drives = []; // gefundene Karten mit Kurzinfo (Größe, Kamera, Anzahl, Zeitraum)

const cardTitle = (d) => d.camera || d.label || t('Kamerakarte');
// Datum auf Englisch: "Jul 13, 2024" bzw. ohne Jahr "Jul 13".
const enDate = (d, year = true) => new Date(`${d}T00:00`).toLocaleDateString('en-US', { month: 'short', day: 'numeric', ...(year && { year: 'numeric' }) });
// "13.07.2024", "25.10.–06.12.2026" oder "28.12.2025–03.01.2026"
// (englisch: "Jul 13, 2024", "Oct 25 – Dec 6, 2026", "Dec 28, 2025 – Jan 3, 2026")
function fmtSpan(a, b) {
  if (LANG === 'en') {
    if (a === b) return enDate(a);
    return `${enDate(a, a.slice(0, 4) !== b.slice(0, 4))} – ${enDate(b)}`;
  }
  const de = (d) => d.split('-').reverse().join('.');
  if (a === b) return de(a);
  if (a.slice(0, 4) === b.slice(0, 4)) return `${de(a).slice(0, 6)}–${de(b)}`;
  return `${de(a)}–${de(b)}`;
}

async function loadDrives() {
  drives = await api('/api/drives');
  const src = $('#source');
  // Genau eine Karte gefunden und Feld leer oder mit einem nicht mehr vorhandenen Laufwerk → automatisch eintragen.
  if (drives.length === 1 && (!src.value || src.dataset.auto === '1')) {
    src.value = drives[0].path;
    src.dataset.auto = '1';
  }
  $('#scan-info').classList.remove('error', 'loading');
  $('#scan-info').textContent = drives.length > 1
    ? t('{0} Karten gefunden – über ▾ im Quellfeld auswählen.', fmtNum(drives.length))
    : drives.length ? '' : t('Keine Karte gefunden – Pfad eingeben oder Karte einstecken und ↻ drücken.');
  renderCardInfo();
}

// Kurzinfo zur Karte, die gerade im Quellfeld steht. Bei einem eigenen Pfad: nichts.
const sameDrive = (a, b) => {
  const norm = (p) => p.trim().toLowerCase().replace(/[\\/]+$/, '');
  return norm(a) === norm(b);
};
function renderCardInfo() {
  const d = drives.find((x) => sameDrive(x.path, $('#source').value));
  const box = $('#card-info');
  box.hidden = !d;
  if (!d) return;
  const used = d.size - d.free;
  const parts = [d.files
    ? t('{0} vom {1}', plural(d.files, 'Datei', 'Dateien'), fmtSpan(d.first, d.last))
    : t('Keine Fotos oder Videos auf der Karte')];
  if (d.size) parts.push(t('{0} von {1} belegt', fmtBytes(used), fmtBytes(d.size)));
  if (d.fs) parts.push(d.fs);
  const pct = d.size ? Math.round((used / d.size) * 100) : 0;
  box.innerHTML = `${ICON_CARD}
    <div class="ci-text">
      <div class="ci-title">${esc(cardTitle(d))}${d.label && d.camera ? ` <span class="muted">„${esc(d.label)}“</span>` : ''}<span class="mono muted">${esc(d.path)}</span></div>
      <div class="muted num">${parts.join(' · ')}</div>
    </div>
    ${d.size ? `<div class="ci-bar" title="${t('{0} % belegt', pct)}"><span style="width:${Math.max(2, pct)}%"></span></div>` : ''}`;
}
// --- Quellfeld mit Kartenliste (Combobox) ---
// Ein Eingabefeld, in das man einen Pfad tippen kann, plus eine aufklappbare Liste
// der gefundenen Karten. Eine native <datalist> filtert nach dem Feldinhalt und
// zeigt deshalb nur die Karte, die schon drinsteht – darum eine eigene Liste.
let comboActive = -1; // markierter Eintrag (Pfeiltasten)

function openSourceList() {
  const list = $('#source-list');
  const cur = $('#source').value.trim().toLowerCase();
  list.innerHTML = drives.length
    ? drives.map((d, i) => `<li role="option" data-i="${i}" class="${d.path.toLowerCase() === cur ? 'current' : ''}">
        ${ICON_CARD}<div class="ci-text">
          <div class="ci-title">${esc(cardTitle(d))}<span class="mono muted">${esc(d.path)}</span></div>
          <div class="muted num">${[plural(d.files, 'Datei', 'Dateien'), d.size ? fmtBytes(d.size) : ''].filter(Boolean).join(' · ')}</div>
        </div></li>`).join('')
    : `<li class="empty">${t('Keine Karte gefunden – Karte einstecken und ↻ drücken')}</li>`;
  list.hidden = false;
  $('#source').setAttribute('aria-expanded', 'true');
  comboActive = drives.findIndex((d) => d.path.toLowerCase() === cur);
  markActive();
}
function closeSourceList() {
  $('#source-list').hidden = true;
  $('#source').setAttribute('aria-expanded', 'false');
}
function markActive() {
  $('#source-list').querySelectorAll('li[data-i]').forEach((li) => li.classList.toggle('active', +li.dataset.i === comboActive));
}
function chooseDrive(i) {
  const src = $('#source');
  src.value = drives[i].path;
  src.dataset.auto = '1';
  closeSourceList();
  renderCardInfo();
  src.focus();
}

$('#source').oninput = (e) => { delete e.target.dataset.auto; closeSourceList(); renderCardInfo(); };
$('#source-toggle').onclick = () => { if ($('#source-list').hidden) openSourceList(); else closeSourceList(); $('#source').focus(); };
// mousedown statt click: sonst verliert das Feld vorher den Fokus und die Liste ist schon zu.
$('#source-list').addEventListener('mousedown', (e) => {
  e.preventDefault();
  const li = e.target.closest('li[data-i]');
  if (li) chooseDrive(+li.dataset.i);
});
$('#source-list').addEventListener('mousemove', (e) => {
  const li = e.target.closest('li[data-i]');
  if (li && +li.dataset.i !== comboActive) { comboActive = +li.dataset.i; markActive(); }
});
$('#source').addEventListener('blur', closeSourceList);
$('#source').addEventListener('keydown', (e) => {
  const open = !$('#source-list').hidden;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    if (!open) return openSourceList();
    if (!drives.length) return;
    const step = e.key === 'ArrowDown' ? 1 : -1;
    comboActive = (comboActive + step + drives.length) % drives.length;
    markActive();
  } else if (e.key === 'Enter' && open && comboActive >= 0) {
    e.preventDefault();
    chooseDrive(comboActive);
  } else if (e.key === 'Escape' && open) {
    e.preventDefault();
    closeSourceList();
  }
});
// ↻: Karten neu suchen und eine schon eingelesene Karte gleich neu einlesen –
// mit NAS-Abgleich, wenn der an ist. Eingetragene Events bleiben.
// Nicht, solange ein Import von der Karte kopiert, und nicht, wenn die Karte
// inzwischen gezogen ist (dann bleibt der Hinweis von loadDrives stehen).
$('#refresh-drives').onclick = async () => {
  const src = $('#source').value.trim();
  const wasCard = drives.some((d) => sameDrive(d.path, src));
  try {
    await loadDrives();
  } catch (err) {
    $('#scan-info').textContent = err.message;
    $('#scan-info').classList.add('error');
    return;
  }
  const importing = !$('#progress').hidden && !$('#cancel').hidden;
  const gone = wasCard && !drives.some((d) => sameDrive(d.path, src));
  if (lastPlan && src && src === $('#source').value.trim() && !importing && !gone) scanCard(true, true);
};

// --- Vorschau als Explorer-Baum ---
// Der Baum zeigt genau die Ordner, die beim Import entstehen. Die Einheit, die man
// verschiebt, ist ein Aufnahmetag. events (Datum → Eventname) ist der einzige Zustand,
// der an den Server geht; der Server rechnet daraus die Ordner, wir zeichnen sie nur.
let lastPlan = null;
const selected = new Set();   // ausgewählte Tage (YYYY-MM-DD)
const collapsed = new Set();  // von Hand eingeklappte Ordner (Pfad)
const expanded = new Set();   // von Hand aufgeklappte, komplett importierte Ordner

// Komplett importierte Event-/Monatsordner sind standardmäßig zu – so sieht man
// auf einen Blick, was neu ist. Jahres- und Kameraordner bleiben offen.
const startsClosed = (node) => node.leaf && node.files > 0 && node.fresh === 0;
const isOpenNode = (node) => (startsClosed(node) ? expanded.has(node.path) : !collapsed.has(node.path));
function toggleNode(node) {
  if (startsClosed(node)) toggle(expanded, node.path); else toggle(collapsed, node.path);
}
const openDays = new Set();   // aufgeklappte Tage (Dateiliste sichtbar)
let visibleDays = [];         // Reihenfolge der Tage im Baum, für Shift-Klick
let anchor = null;            // letzter angeklickter Tag, für Shift-Klick

const WEEKDAYS = ['So', 'Mo', 'Di', 'Mi', 'Do', 'Fr', 'Sa'];
// "Sa, 13.07.2024" bzw. "Sat, Jul 13, 2024"
function fmtDay(d) {
  const [y, m, dd] = d.split('-');
  const date = new Date(+y, +m - 1, +dd);
  if (LANG === 'en') return date.toLocaleDateString('en-US', { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' });
  return `${WEEKDAYS[date.getDay()]}, ${dd}.${m}.${y}`;
}

const ICON_CARD = '<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M4.5 1.5h5l3 3v9a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1v-11a1 1 0 0 1 1-1z" fill="currentColor" fill-opacity=".2" stroke="currentColor" stroke-linejoin="round"/><path d="M5.5 3.5v2M7.5 3.5v2M9.5 3.5v2" stroke="currentColor" stroke-linecap="round"/></svg>';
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
    renderPlan(await api('/api/plan', planBody()));
    showError('#sel-error', '');
  } catch (err) {
    for (const k of Object.keys(events)) delete events[k];
    Object.assign(events, backup);
    showError('#sel-error', err.message);
  }
}

// Tage, an denen nur früher importierte, gelöschte Fotos liegen (und die nicht
// erneut importiert werden). Die sind für Events und Überspringen tabu: Es wird ja
// nichts importiert. Erst "Gelöschte erneut importieren" macht sie wieder zu normalen Tagen.
function goneOnly(date) {
  const files = lastPlan.items.filter((i) => i.date === date);
  return files.some((i) => i.status === 'gelöscht') && !files.some((i) => willCopy(i) || i.status === 'übersprungen');
}
const hasGone = (date) => lastPlan.items.some((i) => i.date === date && (i.status === 'gelöscht' || i.reimport));
// Noch etwas Gelöschtes übrig, das nicht erneut importiert wird?
const stillGone = (date) => lastPlan.items.some((i) => i.date === date && i.status === 'gelöscht');

// Tage, die nach dem Zurücknehmen wieder nur Gelöschtes haben, gehören in kein Event.
async function dropGoneEvents(days) {
  const stale = days.filter((d) => events[d] && goneOnly(d));
  if (stale.length) await applyEvents(() => stale.forEach((d) => { delete events[d]; }));
}

// Kachel-Button: ein Foto (RAW + JPG gemeinsam) erneut importieren oder das zurücknehmen.
async function toggleReimport(g) {
  const date = g.files[0].date;
  const srcs = g.files.map((f) => f.src);
  if (g.files.some((f) => f.reimport)) {
    if (restored.has(date)) {
      // Der ganze Tag war gewählt: in Einzelwahl umwandeln, damit nur dieses Foto rausfällt.
      restored.delete(date);
      lastPlan.items.filter((i) => i.date === date && i.reimport).forEach((i) => restoredFiles.add(i.src));
    }
    srcs.forEach((x) => restoredFiles.delete(x));
  } else {
    srcs.forEach((x) => restoredFiles.add(x));
  }
  await applyEvents(() => {});
  await dropGoneEvents([date]);
}

function assign(dates, name) {
  return applyEvents(() => {
    for (const d of dates.filter((x) => !goneOnly(x))) {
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
    leaf: false, event: '', exists: true, files: 0, fresh: 0, existing: null,
  });
  const nodeAt = (folder) => {
    let node = root;
    for (const part of folder.split(/[\\/]/).filter((p) => p && p !== '.')) {
      if (!node.children.has(part)) node.children.set(part, mk(part, `${node.path}\\${part}`));
      node = node.children.get(part);
    }
    return node;
  };
  const root = mk(plan.root, '');
  (plan.items || []).forEach((it, idx) => {
    it.idx = idx; // Nummer der Datei im Scan, für die Vorschaubild-Adresse
    // gelöscht = schon einmal importiert, zählt also nicht als neu
    const isNew = it.status !== 'vorhanden' && it.status !== 'gelöscht';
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
    if (!node.days.has(it.date)) node.days.set(it.date, { date: it.date, key: `${node.path}|${it.date}`, files: [], fresh: 0, gone: 0, bytes: 0, parent: node });
    const day = node.days.get(it.date);
    day.files.push(it);
    if (isNew) { day.fresh++; day.bytes += it.size; }
    if (it.status === 'gelöscht') day.gone++;
  });
  // Event-Ordner, die schon im Arbeitsordner (oder nur auf dem NAS) liegen: auch
  // ohne neue Dateien zeigen, damit man Tage hineinziehen kann.
  for (const ex of plan.existing || []) {
    const node = nodeAt(ex.folder);
    node.leaf = true;
    node.exists = !ex.nas; // nur auf dem NAS: wird lokal erst angelegt
    node.existing = ex;
    if (!node.event) node.event = ex.event;
  }
  return root;
}

// Zeitraum kompakt: "13.07.", "13.–16.07.", "28.07.–03.08."
// (englisch: "Jul 13", "Jul 13–16", "Jul 28 – Aug 3")
function fmtRange(a, b) {
  const [ay, am, ad] = a.split('-');
  const [by, bm, bd] = b.split('-');
  if (LANG === 'en') {
    if (a === b) return enDate(a, false);
    if (ay === by && am === bm) return `${enDate(a, false)}–${+bd}`;
    return `${enDate(a, false)} – ${enDate(b, false)}`;
  }
  if (a === b) return `${ad}.${am}.`;
  if (ay === by && am === bm) return `${ad}.–${bd}.${am}.`;
  return `${ad}.${am}.–${bd}.${bm}.`;
}

// Zeitraum eines Event-Ordners: bisherige Fotos plus die Tage von der Karte,
// ohne übersprungene (außer es sind alle übersprungen).
function eventRange(node) {
  const all = [...node.days.keys()];
  // Tage, deren Fotos alle gelöscht sind, gehören diesmal nicht zum Zeitraum.
  const kept = all.filter((d) => !skipped.has(d) && node.days.get(d).files.some((f) => f.status !== 'gelöscht'));
  const dates = kept.length ? kept : all;
  if (node.existing?.first) dates.push(node.existing.first, node.existing.last);
  if (!dates.length) return '';
  dates.sort();
  return fmtRange(dates[0], dates[dates.length - 1]);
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

// Wohin dürfen die gezogenen Tage? Ein Tag kann in jedes Event seines Jahres,
// aber nicht in einen fremden Monats- oder Tagesordner – dort landet er nie.
//   Event-Ordner            → gleiches Jahr
//   Monatsordner "2024-07"  → nur Tage aus diesem Monat, die gerade in einem Event stecken
//   Tagesordner             → nur genau dieser Tag
function canDrop(node, dates) {
  if (!node?.leaf || !dates.length) return false;
  const name = node.name;
  if (node.event) return dates.every((d) => d.slice(0, 4) === name.slice(0, 4));
  // Zurück in den eigenen Monat/Tag ergibt nur Sinn, wenn ein Tag gerade in einem Event steckt.
  const back = dates.some((d) => events[d]);
  if (/^\d{4}-\d{2}$/.test(name)) return back && dates.every((d) => d.startsWith(name));
  if (/^\d{4}-\d{2}-\d{2}$/.test(name)) return back && dates.every((d) => d === name);
  return false;
}

// Während des Ziehens: erlaubte Ziele hervorheben, alle anderen ausgrauen.
let dragDates = [];
function markDropTargets(dates) {
  dragDates = dates;
  $('#tree').classList.add('dragging');
  for (const el of $('#tree').querySelectorAll('.node.folder, .node.day')) {
    if (!el.dropNode) continue;
    el.classList.toggle('drop-ok', el.classList.contains('folder') && canDrop(el.dropNode, dates));
    el.classList.toggle('drop-no', !canDrop(el.dropNode, dates));
  }
}
function clearDropTargets() {
  dragDates = [];
  $('#tree').classList.remove('dragging');
  for (const el of $('#tree').querySelectorAll('.drop-ok, .drop-no, .drop')) el.classList.remove('drop-ok', 'drop-no', 'drop');
}

// Ablage auf einem Ordner (oder einem Tag darin) verschiebt die gezogenen Tage dorthin.
// Event-Ordner → Tage bekommen dieses Event. Eigener Monatsordner → Tage verlieren ihr Event.
function dropTarget(el, node) {
  el.dropNode = node;
  el.addEventListener('dragover', (e) => {
    if (!canDrop(node, dragDates)) return; // ohne preventDefault zeigt der Browser "nicht erlaubt"
    e.preventDefault();
    el.classList.add('drop');
  });
  el.addEventListener('dragleave', () => el.classList.remove('drop'));
  el.addEventListener('drop', (e) => {
    e.preventDefault();
    const dates = JSON.parse(e.dataTransfer.getData('text/plain') || '[]');
    clearDropTargets();
    if (canDrop(node, dates)) assign(dates, node.event || '');
  });
}

function toggle(set, key) {
  if (set.has(key)) set.delete(key); else set.add(key);
  renderPlan(lastPlan);
}

function folderRow(node, depth) {
  const isOpen = isOpenNode(node);
  const hasContent = node.children.size > 0 || node.days.size > 0;
  const onlyExisting = node.existing && node.files === 0; // bestehendes Event ohne neue Dateien
  // Bestehende Ordner werden nie umbenannt (Lightroom!) – auch nicht die vom NAS,
  // sonst passt der Pfad beim Sync nicht mehr.
  const canRename = node.event && !node.exists && !node.existing;
  const onNAS = node.existing?.nas;
  const meta = [];
  if (node.event) meta.push(eventRange(node));
  if (onlyExisting) meta.push(`${onNAS ? t('auf dem NAS') : t('vorhanden')} · ${plural(node.existing.files, 'Datei', 'Dateien')}`);
  const c = countNode(node);
  // Immer dasselbe Muster: "8 Tage · 220 Fotos", dazu der Status. Neue zeigt das grüne Schild.
  if (!onlyExisting) meta.push(summaryLabel(c));
  if (node.existing && !onlyExisting && c.fresh) {
    const was = plural(node.existing.files, 'Datei', 'Dateien');
    meta.push(onNAS ? t('bisher {0} auf dem NAS', was) : t('bisher {0}', was));
  }
  const title = canRename ? t('Doppelklick zum Umbenennen')
    : onNAS ? t('Liegt nur auf dem NAS – Tage hierher ziehen: Der Ordner wird lokal unter demselben Pfad angelegt, so passt er beim Sync')
    : node.existing ? t('Vorhandener Ordner – Tage hierher ziehen, um Fotos nachzulegen') : '';
  const allSkipped = !c.fresh && c.skip > 0; // Ordner entsteht diesmal nicht → abgeblendet
  const nothingNew = !c.fresh && (c.skip > 0 || c.gone > 0); // dann auch kein „neuer Ordner“
  const el = row(`folder${node.event ? ' event' : ''}${node.fresh ? '' : ' done'}${allSkipped ? ' skipped' : ''}${onlyExisting ? ' existing' : ''}`, depth, `
    <span class="chev">${hasContent ? (isOpen ? '▾' : '▸') : ''}</span>${ICON_FOLDER}
    <span class="label" ${title ? `title="${title}"` : ''}>${esc(node.name)}</span>
    ${onNAS ? '<span class="badge outline nas">NAS</span>'
      : node.leaf && !node.exists && !nothingNew ? `<span class="badge outline">${t('neuer Ordner')}</span>` : ''}
    ${onlyExisting ? '' : newBadge(c)}
    <span class="meta num">${meta.filter(Boolean).join(' · ')}</span>`);
  if (hasContent) el.querySelector('.chev').onclick = () => toggleNode(node);
  if (canRename) {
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

// Wird diese Datei beim Import kopiert?
const willCopy = (f) => f.status === 'neu' || f.status === 'konflikt';

// Die Aufnahmen eines Tages, nach Namen sortiert.
const dayShots = (day) => groupShots(day.files, (f) => f.name);

// Fotos zählen statt Dateien: RAW + JPG desselben Bildes ist ein Foto.
function countDay(day) {
  const groups = dayShots(day);
  const videos = groups.filter((g) => g.video).length;
  const fresh = groups.filter((g) => g.files.some(willCopy)).length;
  const skip = groups.filter((g) => g.files.some((f) => f.status === 'übersprungen')).length;
  const gone = groups.filter((g) => g.files.some((f) => f.status === 'gelöscht')).length;
  const again = groups.filter((g) => g.files.some((f) => f.reimport)).length; // werden erneut importiert
  return { photos: groups.length - videos, videos, fresh, skip, gone, again, files: day.files.length };
}

// Dasselbe für einen Ordner samt Unterordnern.
// Tage werden als Menge gezählt: Ein Tag, der in zwei Ordnern liegt (z. B. teils im
// Monat, teils in einem Event), zählt in der Summe nur einmal.
function countNode(node) {
  const c = { photos: 0, videos: 0, fresh: 0, skip: 0, gone: 0, files: 0, dates: new Set() };
  const add = (x) => { c.photos += x.photos; c.videos += x.videos; c.fresh += x.fresh; c.skip += x.skip; c.gone += x.gone; c.files += x.files; };
  node.days.forEach((d) => { add(countDay(d)); c.dates.add(d.date); });
  node.children.forEach((ch) => { const x = countNode(ch); add(x); x.dates.forEach((d) => c.dates.add(d)); });
  c.days = c.dates.size;
  return c;
}

// "8 Tage · 220 Fotos · 2 Videos" plus Status – gleiches Muster für Ordner und Kamera.
function summaryLabel(c) {
  let status = c.fresh ? (c.skip ? ' · ' + t('{0} übersprungen', fmtNum(c.skip)) : '') : ' · ' + (c.skip ? t('übersprungen') : t('bereits importiert'));
  // orange hervorgehoben, damit man gelöschte Fotos beim Durchsehen findet
  if (c.gone) status += ` · <span class="gone-count">${t('{0} gelöscht', fmtNum(c.gone))}</span>`;
  return `${plural(c.days, 'Tag', 'Tage')} · ${countLabel(c)}${status}`;
}

// "44 Fotos · 2 Videos"
function countLabel(c) {
  const parts = [];
  if (c.photos || !c.videos) parts.push(plural(c.photos, 'Foto', 'Fotos'));
  if (c.videos) parts.push(plural(c.videos, 'Video', 'Videos'));
  return parts.join(' · ');
}

// Auffällige Markierung für alles, was noch nicht importiert ist.
function newBadge(c) {
  if (!c.fresh) return '';
  const all = c.fresh === c.photos + c.videos;
  return `<span class="badge new" title="${t('Wird beim Import kopiert')}">${all ? t('neu') : t('{0} neu', fmtNum(c.fresh))}</span>`;
}

function dayRow(day, depth) {
  const isOpen = openDays.has(day.key);
  // Schon komplett importierte Tage sind nur zur Orientierung da: nicht
  // auswählbar, nicht aufklappbar, kein Ziel. Umsortieren geht nur in Lightroom
  // (sonst findet der Katalog die Fotos nicht mehr).
  if (!day.fresh && !day.gone) {
    // Ansehen ja, anfassen nein: Nur der Pfeil reagiert (Vorschaubilder zeigen).
    const el = row('day done locked', depth, `
      <span class="chev" title="${t('Fotos ansehen')}">${isOpen ? '▾' : '▸'}</span>${ICON_DAY}
      <span class="label">${fmtDay(day.date)}</span>
      <span class="meta num">${countLabel(countDay(day))} · ${t('bereits importiert')}</span>`);
    el.querySelector('.chev').onclick = () => toggle(openDays, day.key);
    return el;
  }
  visibleDays.push(day.date);
  const c = countDay(day);
  const skip = skipped.has(day.date);
  const allGone = !c.fresh && c.gone > 0; // nur gelöschte Fotos: wirkt wie importiert, bleibt aber wählbar
  const badges = skip ? `<span class="badge skip" title="${t('Wird diesmal nicht importiert und bleibt auf der Karte')}">${t('übersprungen')}</span>`
    : (c.again ? `<span class="badge outline" title="${t('Früher importiert und lokal gelöscht – wird nochmal kopiert')}">${c.again === c.photos + c.videos ? t('wird erneut importiert') : t('{0} erneut', fmtNum(c.again))}</span>` : '')
      + newBadge({ ...c, fresh: c.fresh - c.again }) // erneut importierte zählen nicht doppelt als „neu“
      + (c.gone ? `<span class="badge gone" title="${t('Schon einmal importiert und lokal gelöscht – wird nicht nochmal kopiert')}">${t('{0} gelöscht', fmtNum(c.gone))}</span>` : '');
  const el = row(`day fresh${skip ? ' skipped' : ''}${allGone ? ' gone' : ''}${selected.has(day.date) ? ' sel' : ''}${cursor === day.date ? ' cursor' : ''}`, depth, `
    <span class="chev" title="${t('Fotos ansehen')}">${isOpen ? '▾' : '▸'}</span>${ICON_DAY}
    <span class="label">${fmtDay(day.date)}</span>
    ${badges}
    <span class="meta num">${countLabel(c)}${day.bytes ? ` · ${fmtBytes(day.bytes)}` : ''}${allGone && c.gone < c.photos + c.videos ? ' · ' + t('bereits importiert') : ''}</span>`);
  el.draggable = !allGone; // gelöschte Tage erst nach "erneut importieren" in ein Event ziehen
  el.dataset.date = day.date;
  // Shift-Klick soll nur den Bereich wählen, nie Text markieren oder einen Drag starten.
  el.addEventListener("mousedown", (e) => { if (e.shiftKey) e.preventDefault(); });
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
    // erst im nächsten Frame markieren, sonst übernimmt das Drag-Bild die Ausgrauung
    requestAnimationFrame(() => markDropTargets([...selected]));
  });
  el.addEventListener('dragend', clearDropTargets);
  dropTarget(el, day.parent);
  return el;
}

// --- Kacheln (Import, Sync und Löschen sehen gleich aus) ---
// groupShots: RAW + JPG mit gleichem Namen im selben Unterordner sind dasselbe
// Foto → eine Kachel ("DSCF1234 · RAF+JPG"); Videos bleiben eigene Kacheln.
// Sortiert nach Namen, also in Aufnahmereihenfolge – Videos stehen zwischen den
// Fotos, egal in welchem Unterordner sie liegen. pathOf liefert den Pfad (oder
// nur den Namen) einer Datei, relativ zum Eventordner. Jede Aufnahme:
// { base, dir, exts, files, img (Datei fürs Vorschaubild: JPG vor RAW), video }.
function groupShots(files, pathOf) {
  const shots = new Map();
  for (const f of files) {
    const path = pathOf(f);
    const name = path.split(/[\\/]/).at(-1);
    const dot = name.lastIndexOf('.');
    const base = dot > 0 ? name.slice(0, dot) : name;
    const dir = path.slice(0, Math.max(0, path.length - name.length - 1));
    const key = `${dir}|${base}|${f.kind === 'video'}`.toLowerCase();
    if (!shots.has(key)) shots.set(key, { base, dir, exts: [], files: [] });
    const g = shots.get(key);
    g.files.push(f);
    g.exts.push(name.slice(dot + 1).toUpperCase());
  }
  const odd = (g) => g.dir.toLowerCase() !== homeDir(false); // gleicher Name: der Fotoordner zuerst, dann z. B. Export
  return [...shots.values()].sort((a, b) => a.base.localeCompare(b.base) || odd(a) - odd(b)).map((g) => ({
    ...g,
    exts: g.exts.join('+'),
    // Begleitdateien (XMP, AAE …) haben kein Bild – nur JPG oder RAW taugen. HEIF
    // zählt zwar als "jpeg", sein Vorschaubild kann rawflow aber nicht lesen: zuletzt.
    img: g.files.find((f) => f.kind === 'jpeg' && /\.jpe?g$/i.test(pathOf(f)))
      || g.files.find((f) => f.kind === 'raw') || g.files.find((f) => f.kind === 'jpeg'),
    video: g.files.some((f) => f.kind === 'video'),
  }));
}

// homeDir: wohin rawflow Fotos bzw. Videos eines Events legt (klein geschrieben).
// Leer eingestellt = direkt in den Eventordner bzw. zu den Fotos.
function homeDir(video) {
  const photo = (config?.photoFolder ?? 'RAW').toLowerCase();
  return video ? (config?.videoFolder ?? 'Video').toLowerCase() || photo : photo;
}

// tileHTML: eine Kachel. url: Adresse des Vorschaubilds (der Server dreht es
// schon aufrecht). before/after: fertiges HTML (Häkchen, Schilder, Unterzeile).
function tileHTML(g, url, { tag = 'figure', cls = '', title = '', before = '', after = '' } = {}) {
  const thumb = url ? `<img loading="lazy" decoding="async" alt="" src="${esc(url)}">` : g.video ? ICON_VIDEO : '';
  return `<${tag} class="tile${cls}" title="${esc(title)}">${before}
    <div class="thumb${thumb ? '' : ' empty'}">${thumb}</div>
    <figcaption><span class="mono">${esc(g.base)}</span><span class="ext">${esc(g.exts)}</span></figcaption>${after}</${tag}>`;
}

// fixThumbs: Ohne eingebettetes Vorschaubild ein neutrales Feld statt kaputtem
// Bild; Hochformat ganz zeigen statt auf 3:2 beschneiden.
function fixThumbs(root) {
  root.querySelectorAll('.thumb img').forEach((img) => {
    img.addEventListener('error', () => {
      img.parentNode.classList.add('empty');
      img.remove();
    });
    img.addEventListener('load', () => img.classList.toggle('tall', img.naturalHeight > img.naturalWidth));
  });
}

const ICON_VIDEO = '<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="6" width="13" height="12" rx="2" fill="none" stroke="currentColor" stroke-width="1.5"/><path d="M16 10.5l5-3v9l-5-3z" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/></svg>';

function tile(g, showStatus) {
  const done = !g.files.some(willCopy); // schon importiert oder übersprungen
  const conflict = g.files.some((f) => f.status === 'konflikt');
  const gone = g.files.some((f) => f.status === 'gelöscht');
  const again = g.files.some((f) => f.reimport);
  const estimated = g.files.some((f) => f.dateFromFile);
  const edited = g.files.some((f) => f.edited);
  const tpl = document.createElement('template');
  tpl.innerHTML = tileHTML(g, g.img && `/api/thumb?scan=${lastPlan.scanId}&i=${g.img.idx}`, {
    // gelöscht: nur Bild und Name abgeblendet, das Schild bleibt kräftig (siehe CSS)
    cls: gone ? ' gone' : again ? ' new' : showStatus ? (done ? ' old' : ' new') : '',
    title: g.files.map((f) => `${f.name} · ${fmtBytes(f.size)}`).join('\n'),
    after: `
    ${again ? `<span class="tile-badge new" title="${t('Früher importiert und lokal gelöscht – wird nochmal kopiert')}">${t('erneut')}</span>` : showStatus && !done ? `<span class="tile-badge new">${t('neu')}</span>` : ''}
    ${gone ? `<span class="tile-badge gone" title="${t('Schon einmal importiert und lokal gelöscht')}">${t('gelöscht')}</span>` : ''}
    ${gone ? `<button type="button" class="tile-action" title="${t('Wurde schon einmal importiert und lokal gelöscht. Klicken, um es beim nächsten Import wieder zu kopieren.')}">↺ ${t('Erneut importieren')}</button>` : ''}
    ${again ? `<button type="button" class="tile-action" title="${t('Doch nicht erneut importieren – bleibt gelöscht')}">↶ ${t('Rückgängig')}</button>` : ''}
    ${conflict ? `<span class="tile-badge warn" title="${t('Gleicher Name, anderes Foto – bekommt ein Suffix')}">${t('Konflikt')}</span>` : ''}
    ${edited ? `<span class="tile-badge" title="${t('Seit dem Import verändert, z. B. in Lightroom – bleibt unangetastet')}">${t('bearbeitet')}</span>` : ''}
    ${estimated ? `<span class="tile-badge warn" title="${t('Kein Aufnahmedatum in der Datei – Dateidatum verwendet')}">${t('Datum geschätzt')}</span>` : ''}`,
  });
  const el = tpl.content.firstElementChild;
  el.querySelector('.tile-action')?.addEventListener('click', (e) => { e.stopPropagation(); toggleReimport(g); });
  fixThumbs(el);
  return el;
}

function thumbsRow(day, depth) {
  const box = document.createElement('div');
  box.className = 'thumbs';
  box.style.paddingLeft = `${depth * 24 + 8 + 20}px`;
  // In gemischten Tagen markieren, was schon da ist; bei alten Tagen ist eh alles vorhanden.
  // Gelöschte Kacheln sind immer markiert (eigene Klasse), die übrigen bleiben dann normal.
  const mixed = day.fresh > 0 && day.fresh < day.files.length;
  for (const g of dayShots(day)) box.append(tile(g, mixed));
  return box;
}

function renderNode(node, depth, box) {
  box.append(folderRow(node, depth));
  if (!isOpenNode(node)) return;
  renderInner(node, depth + 1, box);
}

function renderInner(node, depth, box) {
  for (const child of [...node.children.values()].sort(byName)) renderNode(child, depth, box);
  for (const day of [...node.days.values()].sort(byDate)) {
    box.append(dayRow(day, depth));
    if (openDays.has(day.key)) box.append(thumbsRow(day, depth));
  }
}

// Oberste Ebene (meist die Kamera) als zuklappbarer Bereich: "E:\Fotos \ Fujifilm X-T2".
function renderSection(root, top, box) {
  const isOpen = !collapsed.has(top.path);
  const head = document.createElement('div');
  head.className = 'section-head';
  head.innerHTML = `<span class="chev">${isOpen ? '▾' : '▸'}</span>
    <span class="crumb mono">${esc(root.name)}</span><span class="sep">\\</span><span class="label">${esc(top.name)}</span>
    ${newBadge(countNode(top))}
    <span class="meta num">${summaryLabel(countNode(top))}</span>`;
  head.onclick = () => toggle(collapsed, top.path);
  box.append(head);
  if (isOpen) renderInner(top, 0, box);
}

function updateSelbar() {
  const n = selected.size;
  $('#sel-hint').hidden = n > 0;
  $('#sel-actions').hidden = n === 0;
  if (!n) return;
  $('#sel-count').textContent = plural(n, 'Tag', 'Tage'); // "ausgewählt" ergibt sich aus der Leiste
  $('#remove-event').disabled = ![...selected].some((d) => events[d]);
  // Nur gelöschte Tage ausgewählt: Events und Überspringen ergeben keinen Sinn.
  const onlyGone = [...selected].every(goneOnly);
  $('#toggle-skip').disabled = onlyGone; // ausgegraut: gelöschte Fotos werden eh nicht importiert
  for (const id of ['#event-name', '#make-event', '#remove-event']) {
    $(id).disabled = onlyGone || (id === '#remove-event' && ![...selected].some((d) => events[d]));
    $(id).title = onlyGone ? t('Gelöschte Fotos erst erneut importieren, dann in ein Event packen') : '';
  }
  $('#toggle-skip').title = onlyGone ? t('Gelöschte Fotos werden ohnehin nicht importiert') : t('Diese Tage diesmal nicht importieren');
  $('#toggle-skip').textContent = [...selected].every((d) => skipped.has(d)) ? t('Wieder aufnehmen') : t('Überspringen');
  // Zurückholen gibt es nur, wenn bei den ausgewählten Tagen etwas Gelöschtes dabei ist.
  const goneDays = [...selected].filter(hasGone);
  $('#toggle-restore').hidden = goneDays.length === 0;
  $('#toggle-restore').textContent = goneDays.length && !goneDays.some(stillGone) ? t('Nicht erneut importieren') : t('Gelöschte erneut importieren');
  // Gehören alle ausgewählten Tage schon zum selben Event, den Namen vorschlagen.
  const names = new Set([...selected].map((d) => events[d] || ''));
  const input = $('#event-name');
  if (document.activeElement !== input) input.value = names.size === 1 ? [...names][0] : '';
}

$('#sel-actions').onsubmit = (e) => {
  e.preventDefault();
  const name = $('#event-name').value.trim();
  if (!name) { $('#event-name').focus(); return; }
  assign([...selected], name).then(() => { if ($('#sel-error').hidden) selected.clear(); renderPlan(lastPlan); });
};
$('#remove-event').onclick = () => assign([...selected], '');
// Überspringen schaltet um: Sind alle ausgewählten Tage schon übersprungen, kommen sie zurück.
$('#toggle-skip').onclick = () => {
  const back = [...selected].every((d) => skipped.has(d));
  for (const d of [...selected].filter((x) => !goneOnly(x))) if (back) skipped.delete(d); else skipped.add(d);
  selected.clear();
  applyEvents(() => {});
};
// "Erneut importieren" schaltet ebenso um – für alle ausgewählten Tage mit gelöschten Fotos.
// Beim Zurücknehmen fliegen reine Gelöscht-Tage auch aus ihrem Event (sie werden ja nicht importiert).
$('#toggle-restore').onclick = async () => {
  const days = [...selected].filter(hasGone);
  // Ist bei allen Tagen schon alles Gelöschte gewählt, nimmt der Klick es zurück (auch Einzelwahl).
  const back = !days.some(stillGone);
  for (const d of days) {
    if (!back) { restored.add(d); continue; }
    restored.delete(d);
    lastPlan.items.filter((i) => i.date === d).forEach((i) => restoredFiles.delete(i.src));
  }
  selected.clear();
  await applyEvents(() => {});
  await dropGoneEvents(days);
};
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
  $('#sum-new').textContent = nothing ? '' : fmtNum(plan.new);
  $('#sum-label').textContent = nothing
    ? (plan.skipped ? t('Nichts zu importieren – alle neuen Tage sind übersprungen.')
      : plan.deleted ? t('Nichts zu importieren – alles wurde schon einmal importiert.')
      : t('Nichts zu importieren – alle Dateien sind schon vorhanden.'))
    : plan.new === 1 ? t('Datei wird importiert · {0}', fmtBytes(plan.bytes)) : t('Dateien werden importiert · {0}', fmtBytes(plan.bytes));
  const parts = [t('nach {0}', plan.root)];
  if (plan.dupes) parts.push(t('{0} bereits vorhanden', fmtNum(plan.dupes)));
  if (plan.deleted) parts.push(t('{0} früher importiert und gelöscht', plural(plan.deleted, 'Datei', 'Dateien')));
  if (plan.skipped) parts.push(t('{0} übersprungen, bleiben auf der Karte', plural(plan.skipped, 'Datei', 'Dateien')));
  $('#sum-detail').textContent = parts.join(' · ');
  const unknown = plan.unknownCameras?.length;
  if (unknown && !nothing) $('#sum-label').textContent += ' – ' + t('erst die Kamera hinzufügen');
  $('#start').disabled = nothing || !!unknown;
}

// Kameras auf der Karte, die noch nicht unter "Deine Kameras" stehen: Mit einem
// Klick hinzufügen. Bis dahin importiert rawflow nichts (der Server prüft das auch).
let unknownKey = '';
function renderUnknownCameras(plan) {
  const list = plan.unknownCameras || [];
  const box = $('#unknown-cams');
  // renderPlan läuft bei jedem Klick im Baum – neu aufbauen nur, wenn sich etwas
  // geändert hat, sonst gingen ein angepasster Ordnername und der Fokus verloren.
  const key = JSON.stringify(list);
  if (key === unknownKey) return;
  unknownKey = key;
  box.hidden = !list.length;
  box.innerHTML = list.map((u, i) => `<div class="uc-row">
      <span class="uc-text"><strong>${t('Neue Kamera erkannt:')}</strong> ${esc(u.model)} · ${plural(u.files, 'neue Datei', 'neue Dateien')}</span>
      <label>${t('Ordner')} <input data-i="${i}" value="${esc(u.name)}" autocomplete="off"></label>
      <button type="button" data-i="${i}" class="primary">${t('Hinzufügen')}</button>
    </div>`).join('') + (list.length ? `<p class="muted">${t('Importiert wird erst, wenn die Kamera hinzugefügt ist. Ändern kannst du das später in den Einstellungen.')}</p>` : '');
  box.querySelectorAll('button').forEach((b) => {
    b.onclick = () => addCardCamera(list[+b.dataset.i].model, box.querySelector(`input[data-i="${b.dataset.i}"]`).value.trim());
  });
  box.querySelectorAll('input').forEach((inp) => {
    inp.onkeydown = (e) => { if (e.key === 'Enter') box.querySelector(`button[data-i="${inp.dataset.i}"]`).click(); };
  });
}
async function addCardCamera(model, name) {
  try {
    name = name || model;
    config = await api('/api/config', { ...config, cameras: { ...config.cameras, [model]: name } });
    // Nur die Zeile in den Einstellungen ergänzen – loadConfig würde dort
    // ungespeicherte Eingaben verwerfen.
    const clean = $('#save').disabled;
    const row = [...document.querySelectorAll('#cam-rows .cam-row')].find((r) => r.querySelector('.cam-model').value === model);
    if (row) row.querySelector('.cam-name').value = name; else cameraRow(model, name);
    if (clean) setSaveState('clean');
    await applyEvents(() => {});
  } catch (err) { showError('#sum-error', err.message); }
}

// renderNASLine zeigt über der Zusammenfassung, mit welchem NAS-Ordner
// abgeglichen wird – oder warum das NAS beim Einlesen nicht erreichbar war. Der
// Server merkt sich das bis zum nächsten Einlesen. NAS-Abgleich aus: keine Zeile.
function renderNASLine(plan) {
  const line = $('#nas-line');
  line.hidden = !plan.nasError && !plan.nasDir;
  line.classList.toggle('ok', !plan.nasError);
  $('#nas-retry').hidden = !plan.nasError;
  line.title = '';
  if (!plan.nasError) {
    if (!plan.nasDir) return;
    const onlyNAS = (plan.existing || []).filter((e) => e.nas).length;
    $('#nas-line-text').textContent = t('NAS verbunden: {0}', plan.nasDir);
    $('#nas-line-more').textContent = onlyNAS
      ? tn(onlyNAS, '{0} Event-Ordner liegt nur auf dem NAS und steht als Ziel bereit.', '{0} Event-Ordner liegen nur auf dem NAS und stehen als Ziel bereit.')
      : t('Hierhin wird später synchronisiert.');
    line.title = $('#nas-line-more').textContent; // falls die Zeile abgeschnitten ist
    return;
  }
  $('#nas-line-more').textContent = t('Import geht trotzdem, nur ohne Event-Ordner vom NAS.');
  // "NAS-Ordner nicht erreichbar: Q: ist nicht verbunden – Netzlaufwerk …":
  // vorne der Grund (in Warnfarbe), hinter dem Gedankenstrich der Tipp (grau).
  // Der Server schreibt in derselben Sprache – darum auch den Anfang übersetzen.
  const prefix = `${t('NAS-Ordner nicht erreichbar')}: `;
  const msg = plan.nasError.startsWith(prefix) ? plan.nasError.slice(prefix.length) : plan.nasError;
  // Sichtbar bleibt nur der Grund; der Tipp dahinter steht im Tooltip.
  const [why, ...tip] = msg.split(' – ');
  $('#nas-line-text').textContent = t('NAS nicht erreichbar: {0}', why.replace(/[.]$/, ''));
  $('#nas-line').title = tip.length ? tip.join(' – ').replace(/^./, (c) => c.toUpperCase()) : '';
}
// Neu einlesen = NAS neu lesen; nicht, solange schon eingelesen wird.
$('#nas-retry').onclick = () => scanCard(true); // "Erneut prüfen": sofort sichtbar, dass es prüft
$('#settings').nasSync.addEventListener('change', (e) => {
  $('#settings').archiveDir.disabled = $('#settings').deletePreselect.disabled = !e.target.checked;
  updatePickButtons();
});
// "Wählen…": der Ordner-Dialog von Windows (nur Desktop-App). Der Pfad landet im
// Feld wie getippt – gespeichert wird erst mit "Speichern".
function updatePickButtons() {
  for (const b of document.querySelectorAll('.pick')) b.disabled = $('#settings')[b.dataset.field].disabled;
}
for (const b of document.querySelectorAll('.pick')) {
  const hint = b.closest('label').querySelector('small');
  const text = hint.textContent;
  b.onclick = async () => {
    const input = $('#settings')[b.dataset.field];
    b.disabled = true;
    hint.textContent = text;
    hint.classList.remove('error');
    try {
      const { path } = await api('/api/pick-folder', { field: b.dataset.field, start: input.value.trim() });
      if (path) {
        input.value = path;
        input.dispatchEvent(new Event('input', { bubbles: true })); // zählt als Änderung (markDirty)
      }
    } catch (err) {
      hint.textContent = err.message;
      hint.classList.add('error');
    } finally {
      b.disabled = input.disabled;
    }
  };
}

function renderPlan(plan) {
  lastPlan = plan;
  renderNASLine(plan);
  renderUnknownCameras(plan);
  $('#preview').hidden = false;
  // Nur Tage mit neuen Dateien lassen sich auswählen und verschieben.
  const dates = new Set((plan.items || []).filter((i) => i.status !== 'vorhanden').map((i) => i.date));
  for (const d of [...selected]) if (!dates.has(d)) selected.delete(d);
  visibleDays = [];
  const box = $('#tree');
  box.innerHTML = '';
  const root = buildTree(plan);
  if (!plan.items?.length) {
    box.innerHTML = `<div class="empty">${t('Keine Fotos oder Videos auf der Karte gefunden.')}</div>`;
  }
  for (const top of [...root.children.values()].sort(byName)) renderSection(root, top, box);
  updateSelbar();
  updateSummary(plan);
}

// scanCard liest die Karte ein; immediate siehe showLoading.
// keepChoices: übersprungene und wiederhergestellte Tage behalten (↻ – dieselbe Karte).
async function scanCard(immediate = false, keepChoices = false) {
  const btn = $('#scan');
  if (isBusy(btn)) return;
  setBusy(btn, true);
  const done = showLoading(() => {
    btn.disabled = true;
    btn.classList.add('busy'); // zeigt "Lese Karte …" – gleich breit, siehe .swap
    $('#scan-info').classList.remove('error');
    $('#scan-info').classList.add('loading');
    $('#scan-info').textContent = t('Metadaten werden gelesen, das kann bei vielen Dateien etwas dauern.');
  }, immediate);
  $('#progress').hidden = true;
  showError('#sum-error', '');
  if (!keepChoices) {
    skipped.clear();
    restored.clear();
    restoredFiles.clear();
  }
  try {
    const t0 = performance.now();
    const plan = await api('/api/scan', planBody({ source: $('#source').value.trim() }));
    const ms = performance.now() - t0; // vor done(): die Mindestanzeigezeit zählt nicht zum Lesen
    await done();
    $('#scan-info').classList.remove('error');
    const took = ms < 1000 ? t('unter 1 s') : `${(ms / 1000).toLocaleString(LOCALE, { maximumFractionDigits: 1 })} s`;
    let info = t('{0} auf der Karte gefunden (in {1} gelesen).', plural(plan.items.length, 'Datei', 'Dateien'), took);
    if (plan.unreadable) info += ' ' + t('{0} nicht lesbar – Karte oder Lesegerät prüfen, sonst fehlen Fotos.', plural(plan.unreadable, 'Eintrag', 'Einträge'));
    renderPlan(plan);
    const sug = Object.entries(plan.suggest || {}).filter(([d]) => !events[d]);
    if (sug.length) {
      await applyEvents(() => sug.forEach(([d, ev]) => { events[d] = ev; }));
      info += ' ' + t('{0} einem vorhandenen Event zugeordnet.', plural(sug.length, 'Tag', 'Tage'));
    }
    $('#scan-info').textContent = info;
  } catch (err) {
    await done();
    $('#scan-info').textContent = err.message;
    $('#scan-info').classList.add('error');
    $('#preview').hidden = true;
  } finally {
    setBusy(btn, false);
    btn.disabled = false;
    btn.classList.remove('busy');
    $('#scan-info').classList.remove('loading');
  }
}
$('#scan').onclick = () => scanCard();

// --- Import ---
let timer;
let skippedDays = 0; // für die Meldung am Ende
let madeFolders = {}; // Eventname → Ordnername, der beim Import entsteht
let samples = []; // [Zeit, Bytes] der letzten Sekunden – daraus die Restzeit

// Restzeit aus dem Tempo der letzten 20 s: reagiert auf langsamere Karten oder
// Platten, springt aber nicht bei jeder Datei.
// remaining schätzt die Restzeit aus den Bytes der letzten Sekunden (samples
// gehört dem Job: Import und Sync führen je eine eigene Liste).
function remaining(p, samples) {
  const now = performance.now();
  samples.push([now, p.bytes]);
  while (samples.length > 2 && now - samples[0][0] > 20000) samples.shift();
  const [t0, b0] = samples[0];
  if (now - t0 < 3000 || p.bytes <= b0) return t('Restzeit wird berechnet …');
  const s = (p.totalBytes - p.bytes) / ((p.bytes - b0) / (now - t0)) / 1000;
  if (s < 60) return t('noch ca. {0} s', Math.max(5, Math.ceil(s / 5) * 5));
  if (s < 3600) return t('noch ca. {0} min', Math.round(s / 60));
  return t('noch ca. {0} h {1} min', Math.floor(s / 3600), Math.round((s % 3600) / 60));
}

// progressLine: Fortschritt eines laufenden Imports oder Syncs.
function progressLine(p, samples) {
  let text = p.freeing ? t('{0} / {1} Ordner', fmtNum(p.done), fmtNum(p.total)) : t('{0} / {1} Dateien', fmtNum(p.done), fmtNum(p.total));
  if (!p.deleting) text += ` · ${fmtBytes(p.bytes)} / ${fmtBytes(p.totalBytes)}`;
  if (!p.finished && p.totalBytes) text += ` · ${remaining(p, samples)}`;
  if (p.current) text += ` · ${p.current}`;
  return text;
}
// fmtDuration: Dauer eines Imports oder Syncs, z. B. "45 s", "4 min 12 s", "1 h 05 min".
function fmtDuration(sec) {
  const s = Math.round(sec);
  if (s < 1) return t('unter 1 s');
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${String(Math.floor((s % 3600) / 60)).padStart(2, '0')} min`;
}
const barValue = (p) => (p.totalBytes ? p.bytes / p.totalBytes : (p.total ? p.done / p.total : 0));
$('#start').onclick = async () => {
  const btn = $('#start');
  btn.disabled = true;
  try {
    await api('/api/import', planBody());
    skippedDays = new Set(lastPlan.items.filter((i) => i.status === 'übersprungen').map((i) => i.date)).size;
    // "Ausflug" wird gleich zum Ordner "2024-07-06 Ausflug". Übersprungene Tage mit
    // demselben Namen sollen später dort hinein, nicht in einen zweiten Ordner.
    madeFolders = {};
    for (const it of lastPlan.items) {
      if (willCopy(it) && it.event) madeFolders[it.event] = it.folder.split(/[\\/]/).pop();
    }
    $('#preview').hidden = true;
    $('#progress').hidden = false;
    $('#progress').className = 'panel job';
    $('#progress-title').textContent = t('Import läuft');
    $('#cancel').hidden = false;
    $('#cancel').disabled = false;
    samples = [];
    timer = setInterval(poll, 500);
    poll();
  } catch (err) {
    showError('#sum-error', err.message);
    btn.disabled = false;
  }
};
$('#cancel').onclick = () => {
  $('#cancel').disabled = true;
  $('#cancel').textContent = t('Wird abgebrochen …');
  api('/api/import/cancel', {});
};

async function poll() {
  const p = await api('/api/import/status');
  const errors = p.errors || [];
  $('#bar').value = barValue(p);
  let text = progressLine(p, samples);
  if (p.finished) {
    clearInterval(timer);
    $('#cancel').hidden = true;
    $('#cancel').textContent = t('Abbrechen');
    if (!p.cancelled) $('#bar').value = 1;
    const ok = p.copied;
    if (ok) config.imported = true; // ab jetzt warnt die Oberfläche, bevor sich die Ordnerstruktur ändert
    const state = p.cancelled ? 'cancelled' : errors.length ? 'failed' : 'done';
    $('#progress').className = `panel job ${state}`;
    $('#progress-title').textContent = {
      done: t('Import abgeschlossen'),
      failed: t('Import mit {0} abgeschlossen', plural(errors.length, 'Fehler', 'Fehlern')),
      cancelled: t('Import abgebrochen'),
    }[state];
    text = t('{0} kopiert und per SHA-256 geprüft · {1} schon vorhanden', fmtNum(ok), fmtNum(p.skipped));
    if (skippedDays) text += ' · ' + t('{0} übersprungen – die sind nur noch auf der Karte', plural(skippedDays, 'Tag', 'Tage'));
    text += ' · ' + t('Dauer {0}', fmtDuration(p.seconds));
    for (const d of Object.keys(events)) if (madeFolders[events[d]]) events[d] = madeFolders[events[d]];
    $('#start').disabled = false;
  }
  $('#progress-text').textContent = text;
  $('#errors').innerHTML = errors.map((e) => `<li>${esc(e)}</li>`).join('');
}

// Nach dem Umstellen der Sprache neu geladen: wieder in die Einstellungen.
const reopen = sessionStorage.getItem('rawflow-tab');
if (reopen) {
  sessionStorage.removeItem('rawflow-tab');
  document.querySelector(`nav button[data-tab="${reopen}"]`)?.click();
}
loadConfig().then(loadDrives);
// Läuft noch ein Sync (Seite neu geladen), gleich wieder anzeigen.
api('/api/archive/sync/status').then((p) => { if (p.running) followSync(p.deleting ? 'delete' : p.freeing ? 'free' : 'sync'); }).catch(() => {});
