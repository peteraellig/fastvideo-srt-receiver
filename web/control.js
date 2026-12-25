'use strict';
// Box «Control room» in General setup and its floating window: tally of the four cameras, tally matrix, tally source, connection to the studio (control.go).
// Uses $, el, api and floatWindow of app.js. States are always written out, never told by colour alone.
{
  const COLUMNS = 16;
  const stateWord = ['OFF', 'PREVIEW', 'PROGRAM'];
  const stateClass = ['off', 'prv', 'pgm'];
  const dlg = $('#crDlg');
  let st = null;

  floatWindow(dlg, $('#crOpen'), () => {});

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
    name.addEventListener('change', () => save(c => { c.names[i] = name.value; }, 'crMatrixNote'));
    th.append(name);
    tr.append(th);
    for (let n = 1; n <= COLUMNS; n++) {
      const td = el('td'), b = el('button', 'crCell');
      b.type = 'button';
      b.addEventListener('click', () => save(c => {
        c.inputs[i] = c.inputs[i].includes(n) ? c.inputs[i].filter(x => x !== n) : [...c.inputs[i], n];
      }, 'crMatrixNote'));
      td.append(b);
      tr.append(td);
      cells.push(b);
    }
    const all = el('td'), list = el('input', 'crList');
    list.setAttribute('aria-label', `All inputs of camera ${i + 1}, with commas`);
    list.addEventListener('change', () => {
      const parts = list.value.split(/[\s,;]+/).filter(Boolean).map(Number);
      if (parts.some(n => !Number.isInteger(n) || n < 1 || n > 1000)) { say('crMatrixNote', 'inputs are numbers from 1 to 1000, with commas', true); return; }
      save(c => { c.inputs[i] = parts; }, 'crMatrixNote');
    });
    all.append(list);
    tr.append(all);
    table.append(tr);
    rows.push({ name, cells, list });
  }

  // ---- messages next to the card title, they move nothing ----
  const timers = {};
  function say(id, text, bad) {
    const n = $('#' + id);
    n.textContent = text;
    n.className = 'titleNote' + (bad ? ' err' : '');
    clearTimeout(timers[id]);
    timers[id] = setTimeout(() => { n.textContent = ''; }, bad ? 6000 : 2000);
  }

  async function save(change, note, keepLink = true) {
    if (!st) return false;
    const c = structuredClone(st.config);
    change(c);
    try {
      st = await api('PUT', '/api/control', { ...c, keep_link: keepLink });
      render(true);
      say(note, 'saved');
      return true;
    } catch (e) { say(note, e.message, true); render(true); return false; }
  }

  // ---- drawing ----
  const put = (node, text) => { if (node.textContent !== text) node.textContent = text; };
  function lamp(id, cls, text) { $(id).className = 'lamp ' + cls; put($('span', $(id)), text); }
  function field(box, value, force) { if (force || (document.activeElement !== box && !box.dataset.dirty)) box.value = value; }

  function sourceFields() {
    const s = $('#crSource').value;
    for (const row of document.querySelectorAll('#crSourceForm [data-source]')) row.hidden = row.dataset.source !== s;
  }

  function render(force) {
    const c = st.config, http = c.source === 'http';
    st.states.forEach((s, i) => {
      const { t, name, word, from } = tiles[i];
      t.className = 'crCam ' + (st.source_ok ? stateClass[s] : 'none');
      put(name, c.names[i] || `Camera ${i + 1}`);
      put(word, st.source_ok ? stateWord[s] : 'NO MIXER');
      put(from, http ? `command for camera ${i + 1}` : c.inputs[i].length ? 'input ' + c.inputs[i].join(', ') : 'no input chosen');
    });
    heads.forEach((td, k) => {
      const v = st.inputs[k + 1] || 0;
      put(td, v & 1 ? 'P' : v & 2 ? 'V' : '·');
      td.className = v & 1 ? 'pgm' : v & 2 ? 'prv' : '';
    });
    rows.forEach((r, i) => {
      field(r.name, c.names[i], false);
      field(r.list, c.inputs[i].join(', '), false);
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

    if (force || !$('#crSourceForm').dataset.dirty) {
      $('#crSource').value = c.source;
      $('#crVmix').value = c.vmix_addr; $('#crAtem').value = c.atem_addr;
      $('#crTslPort').value = c.tsl_port; $('#crTslFirst').value = c.tsl_first;
      sourceFields();
    }
    lamp('#crSourceLamp', c.source === 'none' ? '' : st.source_ok ? 'live' : 'bad', st.source_text);

    if (!$('#crRemoteForm').dataset.dirty) { field($('#crHttpPort'), c.http_port, force); field($('#crHttpKey'), c.http_key, force); }
    lamp('#crRemoteLamp', st.remote_ok ? 'live' : 'bad', st.remote_text);

    const l = st.link;
    if (!st.bridge) lamp('#crLinkLamp', '', 'not set up');
    else if (!l.connected) lamp('#crLinkLamp', 'bad', l.error ? 'not connected: ' + l.error : 'connecting');
    else lamp('#crLinkLamp', l.peers && l.peers.length ? 'live' : 'wait', l.peers && l.peers.length ? 'connected to the studio' : 'connected to SRT Bridge, no studio yet');
    put($('#crBridge'), st.bridge || '–');
    put($('#crStudios'), l.peers && l.peers.length ? l.peers.join(', ') : 'none');
    put($('#crRtt'), !l.connected || !l.rtt_ms ? '–' : l.rtt_ms < 1 ? 'under 1 ms' : l.rtt_ms.toFixed(1) + ' ms');
    put($('#crConnects'), String(Math.max(0, l.connects - 1)));
    $('#crLinkRemove').disabled = !st.bridge;

    // box in General setup
    const air = st.states.flatMap((s, i) => s === 2 ? [c.names[i] || `Camera ${i + 1}`] : []);
    if (c.source === 'none') box('#crBoxTally', '', 'Tally: no mixer chosen');
    else if (!st.source_ok) box('#crBoxTally', 'bad', 'Tally: ' + st.source_text);
    else box('#crBoxTally', 'live', air.length ? 'Tally: on air ' + air.join(', ') : 'Tally: ready, no camera on air');
    if (!st.bridge) box('#crBoxLink', '', 'Studio: not set up');
    else if (!l.connected) box('#crBoxLink', 'bad', 'Studio: ' + (l.error ? dataError(l.error) : 'connecting'));
    else if (l.peers && l.peers.length) box('#crBoxLink', 'live', 'Studio: connected');
    else box('#crBoxLink', 'wait', 'Studio: not there yet');
  }
  function box(id, kind, text) {
    $(id).className = 'tbLine ' + kind;
    const n = $('span', $(id));
    if (n.textContent !== text) n.textContent = n.title = text;
  }
  // The talkback tells its state itself (talk.js), in the same words as in the window.
  document.addEventListener('talkstate', ev => {
    const line = $('#talkCard .tbLine'), t = ev.detail.config;
    box('#crBoxTalk', line.className.replace('tbLine', '').trim(), 'Talkback: ' + line.textContent);
    put($('#crBoxMuted'), t.muted && (t.in.id || t.in.name) ? '✕ MUTED' : '');
    put($('#crBoxQuiet'), t.listen_off && (t.out.id || t.out.name) ? '✕ listening OFF' : '');
  });

  // ---- forms ----
  const sourceForm = $('#crSourceForm');
  sourceForm.addEventListener('input', () => { sourceForm.dataset.dirty = '1'; sourceFields(); });
  sourceForm.addEventListener('submit', async ev => {
    ev.preventDefault();
    const values = {
      source: $('#crSource').value, vmix_addr: $('#crVmix').value, atem_addr: $('#crAtem').value,
      tsl_port: Number($('#crTslPort').value), tsl_first: Number($('#crTslFirst').value),
    };
    try {
      st = await api('PUT', '/api/control', { ...st.config, ...values, keep_link: true });
      delete sourceForm.dataset.dirty;
      render(true);
      say('crSourceNote', 'saved');
    } catch (e) { say('crSourceNote', e.message, true); } // what was typed stays
  });
  const remoteForm = $('#crRemoteForm');
  remoteForm.addEventListener('input', () => { remoteForm.dataset.dirty = '1'; });
  remoteForm.addEventListener('submit', async ev => {
    ev.preventDefault();
    if (!st) return;
    const values = { http_port: Number($('#crHttpPort').value), http_key: $('#crHttpKey').value };
    try {
      st = await api('PUT', '/api/control', { ...st.config, ...values, keep_link: true });
      delete remoteForm.dataset.dirty;
      render(true);
      say('crRemoteNote', 'saved');
    } catch (e) { say('crRemoteNote', e.message, true); } // what was typed stays
  });

  // ---- help of this window: tally, talkback and the commands, with the port in use ----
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

  $('#crLinkForm').addEventListener('submit', async ev => {
    ev.preventDefault();
    const link = $('#crLink').value.trim();
    if (!link) { say('crLinkNote', 'paste the link from SRT Bridge first', true); return; }
    if (await save(c => { c.link = link; }, 'crLinkNote', false)) $('#crLink').value = '';
  });
  $('#crLinkRemove').addEventListener('click', () => save(c => { c.link = ''; }, 'crLinkNote', false));

  (async () => {
    for (;;) {
      try {
        st = await (await fetch('/api/control')).json();
        render(false);
        put($('#crOffline'), '');
      } catch {
        put($('#crOffline'), 'The program does not answer.');
        for (const [id, name] of [['#crBoxTally', 'Tally'], ['#crBoxLink', 'Studio'], ['#crBoxTalk', 'Talkback']]) box(id, 'bad', name + ': the program does not answer');
      }
      await new Promise(r => setTimeout(r, dlg.open ? 150 : 500)); // closed, only the box in General setup shows it
    }
  })();
}
