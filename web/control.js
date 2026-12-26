'use strict';
// Tally, remote control and data channel: boxes in General setup and their floating windows (control.go, remote.go,
// datachannel.go). Uses $, el, api, sure and floatWindow of app.js, dataError of talk.js. States are always written
// out, never told by colour alone.
{
  const COLUMNS = 16;
  const stateWord = ['OFF', 'PREVIEW', 'PROGRAM'];
  const stateClass = ['off', 'prv', 'pgm'];
  const dlg = $('#tyDlg');
  const rtt = l => l.rtt_ms < 1 ? '< 1 ms' : `${Math.round(l.rtt_ms)} ms`;
  let st = null, talk = null, cams = null;

  // ---- building ----
  const tiles = [], rows = [], heads = [];
  for (let i = 0; i < 4; i++) {
    const t = el('div', 'crCam off'), name = el('span', 'crName'), word = el('b', '', '–'), from = el('span', 'crFrom');
    t.append(name, word, from);
    $('#crCams').append(t);
    tiles.push({ t, name, word, from });
  }
  const table = $('#crMatrix'), headRow = el('tr'), liveRow = el('tr', 'crLive');
  headRow.append(el('th', '', 'Camera'));
  liveRow.append(el('th', '', 'Mixer now'));
  for (let n = 1; n <= COLUMNS; n++) {
    headRow.append(el('th', '', n));
    const live = el('td', '', '·');
    liveRow.append(live);
    heads.push(live);
  }
  headRow.append(el('th', '', 'All inputs'));
  liveRow.append(el('td', 'dim small crHint', 'P program · V preview'));
  table.append(headRow, liveRow);
  for (let i = 0; i < 4; i++) {
    const tr = el('tr'), th = el('th'), name = el('input'), cells = [];
    name.maxLength = 40;
    name.setAttribute('aria-label', `Name of camera ${i + 1}`);
    name.addEventListener('change', () => save(c => { c.names[i] = name.value; }, 'tyNote'));
    th.append(name);
    tr.append(th);
    for (let n = 1; n <= COLUMNS; n++) {
      const td = el('td'), b = el('button', 'crCell');
      b.type = 'button';
      b.addEventListener('click', () => save(c => {
        c.inputs[i] = c.inputs[i].includes(n) ? c.inputs[i].filter(x => x !== n) : [...c.inputs[i], n];
      }, 'tyNote'));
      td.append(b);
      tr.append(td);
      cells.push(b);
    }
    const all = el('td'), list = el('input', 'crList');
    list.setAttribute('aria-label', `All inputs of camera ${i + 1}, with commas`);
    list.addEventListener('change', () => {
      const parts = list.value.split(/[\s,;]+/).filter(Boolean).map(Number);
      if (parts.some(n => !Number.isInteger(n) || n < 1 || n > 1000)) { say('tyNote', 'inputs are numbers from 1 to 1000, with commas', true); return; }
      save(c => { c.inputs[i] = parts; }, 'tyNote');
    });
    all.append(list);
    tr.append(all);
    table.append(tr);
    rows.push({ name, cells, list });
  }

  // ---- messages next to the title, they move nothing ----
  const timers = {};
  function say(id, text, bad) {
    const n = $('#' + id);
    n.textContent = n.title = text;
    n.className = (id === 'controlHelpNote' ? 'titleNote' : 'gNote') + (bad ? ' err' : '');
    clearTimeout(timers[id]);
    timers[id] = setTimeout(() => { n.textContent = n.title = ''; }, bad ? 6000 : 2000);
  }

  async function save(change, note, keepLink = true) {
    if (!st) return false;
    const c = structuredClone(st.config);
    change(c);
    try {
      st = await api('PUT', '/api/control', { ...c, keep_link: keepLink });
      render();
      say(note, '✓ saved');
      return true;
    } catch (e) { say(note, e.message, true); render(); return false; }
  }

  // ---- drawing ----
  const put = (node, text) => { if (node.textContent !== text) { node.textContent = text; node.title = text; } };
  function lamp(id, kind, text) { $(id).className = 'tyLine ' + kind; put($('span', $(id)), text); }
  function field(box, value) { if (document.activeElement !== box) box.value = value; }

  function sourceFields() {
    const s = $('#crSource').value;
    for (const row of document.querySelectorAll('#tyForm [data-source]')) row.hidden = row.dataset.source !== s;
  }

  function render() {
    const c = st.config, http = c.source === 'http', l = st.link;
    if (document.activeElement !== $('#tyActive')) $('#tyActive').checked = !c.off;
    if (document.activeElement !== $('#rcActive')) $('#rcActive').checked = !c.remote_off;
    st.states.forEach((s, i) => {
      const { t, name, word, from } = tiles[i];
      t.className = 'crCam ' + (st.source_ok ? stateClass[s] : 'none');
      put(name, c.names[i] || `Camera ${i + 1}`);
      put(word, st.source_ok ? stateWord[s] : c.off ? 'TALLY OFF' : 'NO MIXER');
      put(from, http ? `command for camera ${i + 1}` : c.inputs[i].length ? 'input ' + c.inputs[i].join(', ') : 'no input chosen');
    });
    heads.forEach((td, k) => {
      const v = st.inputs[k + 1] || 0;
      put(td, v & 1 ? 'P' : v & 2 ? 'V' : '·');
      td.className = v & 1 ? 'pgm' : v & 2 ? 'prv' : '';
    });
    rows.forEach((r, i) => {
      field(r.name, c.names[i]);
      field(r.list, c.inputs[i].join(', '));
      r.list.disabled = http;
      r.cells.forEach((b, k) => {
        const on = http ? k === i : c.inputs[i].includes(k + 1);
        b.setAttribute('aria-pressed', on);
        b.setAttribute('aria-label', `Input ${k + 1} is ${c.names[i] || 'camera ' + (i + 1)}`);
        put(b, on ? '●' : '');
        b.disabled = http;
      });
    });
    put($('#crMatrixHelp'), http
      ? 'HTTP commands name the camera directly, so the matrix is not used.'
      : 'Click the inputs of the mixer that show a camera. One camera can have several inputs, for example a picture-in-picture as well.');

    if (!$('#tyForm').dataset.dirty) {
      field($('#crSource'), c.source);
      field($('#crVmix'), c.vmix_addr); field($('#crAtem'), c.atem_addr);
      field($('#crTslPort'), c.tsl_port); field($('#crTslFirst'), c.tsl_first);
      sourceFields();
    }
    const deaf = http && c.remote_off; // the commands come through the port of the remote control
    if (c.off) lamp('#crSourceLamp', '', 'off');
    else if (deaf) lamp('#crSourceLamp', 'bad', 'needs Remote control: switch it on in General setup (active)');
    else lamp('#crSourceLamp', c.source === 'none' ? '' : st.source_ok ? 'live' : 'bad', st.source_text);

    // box Tally
    const air = st.states.flatMap((s, i) => s === 2 ? [c.names[i] || `Camera ${i + 1}`] : []);
    let mine;
    if (c.off) mine = ['', 'off'];
    else if (c.source === 'none') mine = ['wait', 'no mixer chosen yet: ⚙'];
    else if (deaf) mine = ['bad', 'HTTP commands need Remote control, it is off'];
    else if (!st.source_ok) mine = ['bad', st.source_text];
    else if (!st.bridge) mine = ['wait', 'no link yet: Data channel ⚙'];
    else if (!l.connected) mine = ['bad', 'not connected' + (l.error ? ': ' + dataError(l.error) : '')];
    else if (!(l.peers && l.peers.length)) mine = ['wait', 'no studio with tally yet'];
    else mine = ['live', air.length ? 'on air: ' + air.join(', ') : 'on, no camera on air'];
    lamp('#tyLine', ...mine);
    lamp('#tyState', ...mine);

    // box Remote control
    if (!$('#rcForm').dataset.dirty) { field($('#crHttpPort'), c.http_port); field($('#crHttpKey'), c.http_key); }
    const remote = c.remote_off ? ['', 'off'] : [st.remote_ok ? 'live' : 'bad', st.remote_text];
    lamp('#rcLine', ...remote);
    lamp('#rcState', ...remote);
    renderChannel();
  }

  // Tally, talkback and cameras have a connection each; the box tells of all together.
  function renderChannel() {
    const c = st.config, wanted = [];
    if (!c.off) wanted.push(['Tally', st.link]);
    if (talk && !talk.config.off && (talk.config.in.id || talk.config.in.name || talk.config.out.id || talk.config.out.name)) wanted.push(['Talkback', talk.link]);
    if (cams && cams.on && cams.cameras.some(k => k.addr)) wanted.push(['Cameras', cams.link]);
    const lost = wanted.find(([, l]) => !l.connected), peers = [...new Set(wanted.flatMap(([, l]) => l.peers || []))];
    let now;
    if (!st.bridge) now = [wanted.length ? 'wait' : '', 'no link yet: paste it with ⚙'];
    else if (!wanted.length) now = ['', 'not needed: Tally, Camera control and Talkback are off'];
    else if (lost) now = ['bad', 'not connected' + (lost[1].error ? ': ' + dataError(lost[1].error) : '')];
    else if (!peers.length) now = ['wait', 'connected to SRT Bridge, no studio yet'];
    else now = ['live', `connected to ${peers.join(', ')}`];
    lamp('#dcLine', ...now);
    lamp('#dcState', ...now);
    put($('#dcBridge'), st.bridge || 'no link');
    for (const [name, id] of [['Tally', '#dcTally'], ['Talkback', '#dcTalk'], ['Cameras', '#dcCam']]) {
      const l = (wanted.find(w => w[0] === name) || [])[1];
      put($(id), !l || !st.bridge ? 'not in use' : l.connected ? `connected · ${rtt(l)} there and back · ${l.connects} connection${l.connects === 1 ? '' : 's'} since the start`
        : 'not connected' + (l.error ? ' · ' + l.error : ''));
    }
    $('#dcRemove').disabled = !st.bridge;
    const hold = st.bridge ? 'stored, paste a new one to change it' : 'srtdata://…';
    if ($('#dcLink').placeholder !== hold) $('#dcLink').placeholder = hold;
  }
  document.addEventListener('talkstate', ev => { talk = ev.detail; if (st) renderChannel(); });
  document.addEventListener('camstate', ev => { cams = ev.detail; if (st) renderChannel(); }); // cameras.js

  // ---- switches, windows and forms ----
  for (const [id, note, key] of [['#tyActive', 'tySaved', 'off'], ['#rcActive', 'rcSaved', 'remote_off']]) {
    $(id).addEventListener('change', async ev => {
      const on = ev.target.checked; // now: save() draws the state
      ev.target.blur();
      await save(c => { c[key] = !on; }, note);
    });
  }
  const tyForm = $('#tyForm'), rcForm = $('#rcForm');
  // What was typed and not saved is gone when the window opens again, as in the sender.
  floatWindow(dlg, $('#tyEdit'), () => { delete tyForm.dataset.dirty; if (st) render(); });
  floatWindow($('#rcDlg'), $('#rcEdit'), () => { delete rcForm.dataset.dirty; if (st) render(); });
  floatWindow($('#dcDlg'), $('#dcEdit'), () => { $('#dcLink').value = ''; });

  function form(f, note, values) {
    f.addEventListener('input', () => { f.dataset.dirty = '1'; sourceFields(); });
    f.addEventListener('submit', async ev => {
      ev.preventDefault();
      if (!st) return;
      try {
        st = await api('PUT', '/api/control', { ...st.config, ...values(), keep_link: true });
        delete f.dataset.dirty;
        render();
        say(note, '✓ saved');
      } catch (e) { say(note, e.message, true); } // what was typed stays
    });
  }
  form(tyForm, 'tyNote', () => ({
    source: $('#crSource').value, vmix_addr: $('#crVmix').value, atem_addr: $('#crAtem').value,
    tsl_port: Number($('#crTslPort').value), tsl_first: Number($('#crTslFirst').value),
  }));
  form(rcForm, 'rcNote', () => ({ http_port: Number($('#crHttpPort').value), http_key: $('#crHttpKey').value }));

  $('#dcForm').addEventListener('submit', async ev => {
    ev.preventDefault();
    const link = $('#dcLink').value.trim();
    if (!link) { say('dcNote', 'paste the link first', true); return; }
    if (await save(c => { c.link = link; }, 'dcNote', false)) $('#dcLink').value = '';
  });
  $('#dcRemove').addEventListener('click', () => sure($('#dcRemove'), () => save(c => { c.link = ''; }, 'dcNote', false)));

  // ---- help of these windows: tally, talkback and the commands, with the port in use ----
  let helpText = '';
  async function openHelp(section) {
    const body = $('#controlHelpBody');
    $('#controlHelpDlg').showModal();
    try {
      if (!helpText) {
        const r = await fetch('help-control.html');
        if (!r.ok) throw new Error(r.statusText);
        helpText = await r.text();
      }
      const c = (st || await (await fetch('/api/control')).json()).config;
      body.innerHTML = helpText.replaceAll('{URL}', 'http://127.0.0.1:' + c.http_port)
        .replaceAll('{KEY}', c.http_key ? '&amp;key=PASSWORD' : '').replaceAll('{ASK}', c.http_key ? '?key=PASSWORD' : '');
      for (const b of body.querySelectorAll('[data-help]')) b.onclick = () => $('#' + b.dataset.help).scrollIntoView();
      for (const n of body.querySelectorAll('code:not(.plain)')) {
        n.title = 'Click to copy';
        n.onclick = async () => {
          try { await navigator.clipboard.writeText(n.textContent); say('controlHelpNote', 'copied'); }
          catch { say('controlHelpNote', 'could not be copied', true); }
        };
      }
      $('#' + section).scrollIntoView();
      const lan = await (await fetch('/api/control/addresses')).json();
      $('#hcLan').textContent = lan.length ? lan.map(a => `http://${a}:${c.http_port}`).join('  or  ') : 'this PC is in no network';
    } catch (e) { if (!helpText) body.textContent = 'The help text could not be loaded: ' + e.message; }
  }
  document.addEventListener('click', ev => {
    const b = ev.target.closest('[data-control-help]');
    if (b) openHelp(b.dataset.controlHelp);
  });
  $('#controlHelpClose').addEventListener('click', () => $('#controlHelpDlg').close());

  // ---- Show data: what comes and goes (GET /api/data, only while the window is open) ----
  const PING = 1, PONG = 2, PEERS = 3, ASK = 4, TALLY = 10, AUDIO = 20;
  const ALIVE = 30, OPEN = 31, DATA = 32, TAKEN = 33, END = 34, PACKET = 35, INFO = 36; // package camnet
  const kinds = [
    { text: '→ Tally to the studio', on: 'tally', dir: false, types: [TALLY], rare: true },
    { text: '→ Sound to the studio', on: 'talkback', dir: false, types: [AUDIO] },
    { text: '← Sound from the studio', on: 'talkback', dir: true, types: [AUDIO] },
    { text: '→ Camera commands (VISCA)', on: 'cameras', dir: false, types: [PACKET], rare: true },
    { text: '← Answers of the cameras', on: 'cameras', dir: true, types: [PACKET], rare: true },
    { text: '⇄ Web page of the cameras', on: 'cameras', types: [OPEN, DATA, TAKEN, END], rare: true },
    { text: '⇄ Connection check, Tally', on: 'tally', types: [PING, PONG, PEERS, ASK] },
    { text: '⇄ Connection check, Talkback', on: 'talkback', types: [PING, PONG, PEERS, ASK] },
    { text: '⇄ Connection check, Cameras', on: 'cameras', types: [PING, PONG, PEERS, ASK, ALIVE, INFO] },
  ];
  for (const k of kinds) {
    const tr = el('tr');
    k.cells = [el('td', '', k.text), el('td'), el('td'), el('td'), el('td'), el('td')];
    tr.append(...k.cells);
    $('#ddRows').append(tr);
  }
  let samples = [], shown = -1;
  const ago = ms => ms < 0 ? 'never' : ms < 1000 ? 'now' : ms < 60000 ? `${Math.floor(ms / 1000)} s ago` : `${Math.floor(ms / 60000)} min ago`;
  function drawData(d) {
    const at = performance.now(), sums = kinds.map(k => {
      const flows = d[k.on].traffic.filter(f => k.types.includes(f.type) && (k.dir === undefined || f.in === k.dir));
      return { frames: flows.reduce((n, f) => n + f.frames, 0), bytes: flows.reduce((n, f) => n + f.bytes, 0), last: flows.length ? Math.min(...flows.map(f => f.ago_ms)) : -1 };
    });
    samples.push({ at, sums });
    while (samples.length > 2 && at - samples[0].at > 2500) samples.shift();
    const old = samples[0], span = (at - old.at) / 1000;
    kinds.forEach((k, i) => {
      const s = sums[i], c = d[k.on], per = v => span > 0.3 ? Math.max(0, (s[v] - old.sums[i][v]) / span) : 0;
      const flowing = s.last >= 0 && s.last < 1500;
      const say = !c.active ? 'not in use' : !c.link.connected ? '✕ not connected' : flowing ? '● data' : k.rare && s.frames ? '○ no change' : '○ nothing';
      k.cells[1].className = c.active && !c.link.connected ? 'bad' : flowing ? 'live' : '';
      [say, per('frames').toFixed(1), (per('bytes') * 8 / 1000).toFixed(1), String(s.frames), ago(s.last)].forEach((t, n) => put(k.cells[n + 1], t));
    });
    const line = (name, c) => `${name}: ` + (!c.active ? 'not in use' : !c.link.connected ? 'not connected' + (c.link.error ? ' · ' + c.link.error : '') : `${rtt(c.link)} there and back · ${c.link.late} dropped, too late`);
    put($('#ddTally'), line('Tally', d.tally));
    put($('#ddTalk'), line('Talkback', d.talkback));
    put($('#ddCam'), line('Cameras', d.cameras));
    const newest = d.events.length ? d.events[d.events.length - 1].n : 0;
    if (newest !== shown) {
      shown = newest;
      $('#ddLog').replaceChildren(...(d.events.length ? d.events.slice().reverse().map(e => el('div', '', `${e.at}  ${e.text}${e.times > 1 ? `  (${e.times}×)` : ''}`)) : [el('div', 'dim', 'nothing yet')]));
    }
  }
  let watching = false;
  async function watchData() {
    if (watching) return;
    watching = true;
    samples = [];
    while ($('#ddDlg').open) {
      try { drawData(await (await fetch('/api/data')).json()); } catch { put($('#ddTally'), 'The program does not answer'); }
      await new Promise(r => setTimeout(r, 250));
    }
    watching = false;
  }
  floatWindow($('#ddDlg'), $('#dcShow'), () => setTimeout(watchData));

  (async () => {
    for (;;) {
      try { st = await (await fetch('/api/control')).json(); render(); }
      catch { for (const id of ['#tyLine', '#tyState', '#dcLine', '#dcState', '#rcLine', '#rcState']) lamp(id, 'bad', 'The program does not answer'); }
      await new Promise(r => setTimeout(r, dlg.open ? 150 : 500)); // closed, only the boxes in General setup show it
    }
  })();
}
