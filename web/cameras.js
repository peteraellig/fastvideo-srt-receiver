'use strict';
// Camera control: box in General setup and its floating window (cameras.go). Uses $, el, api, sure, floatWindow of
// app.js and dataError of talk.js; tells its state to control.js (camstate). States are always written out, never told by colour alone.
{
  const COUNT = 4, form = $('#camForm'), pick = $('#camAdapter'), rows = [];
  let st = null, adapters = '', busy = false, timer = 0;
  const put = (n, text) => { if (n.textContent !== text) n.textContent = n.title = text; };
  const ago = ms => ms < 0 ? '–' : ms < 1500 ? 'now' : ms < 60000 ? `${Math.floor(ms / 1000)} s ago` : `${Math.floor(ms / 60000)} min ago`;

  for (let i = 0; i < COUNT; i++) {
    const tr = el('tr'), addr = el('input'), state = el('div', 'lamp'), web = el('button', '', 'Web page');
    addr.maxLength = 15;
    addr.spellcheck = false;
    addr.setAttribute('aria-label', `Address of camera ${i + 1} here`);
    state.append(el('i'), el('span', '', '–'));
    web.type = 'button';
    web.title = 'Opens the web page of this camera in the browser of this PC';
    web.addEventListener('click', () => window.open(`http://${st.cameras[i].addr}/`, '_blank', 'noopener'));
    const cells = [el('td', '', `Camera ${i + 1}`), el('td'), el('td'), el('td', '', '–'), el('td', '', '–'), el('td', '', '–'), el('td')];
    cells[1].append(addr);
    cells[2].append(state);
    cells[6].append(web);
    tr.append(...cells);
    $('#camRows').append(tr);
    rows.push({ addr, state, there: cells[3], sent: cells[4], back: cells[5], web });
  }

  floatWindow($('#camDlg'), $('#camEdit'), () => {});
  function say(text, bad, stay) {
    const n = $($('#camDlg').open ? '#camNote' : '#camSaved');
    $('#camNote').textContent = $('#camSaved').textContent = '';
    n.textContent = n.title = text;
    n.className = 'gNote' + (bad ? ' err' : '');
    clearTimeout(timer);
    if (!stay) timer = setTimeout(() => { n.textContent = n.title = ''; }, bad ? 8000 : 2000);
  }

  const adapterOf = a => a.startsWith('127.') ? '0' : String(((st.adapters || []).find(k => k.addrs.includes(a)) || {}).index ?? '');
  function suggest(i) {
    const k = (st.adapters || []).find(k => String(k.index) === pick.value);
    if (!k) return `127.0.0.${11 + i}`;
    const own = k.addrs.find(a => !st.cameras.some(c => c.addr === a));
    return (own ? own.replace(/\d+$/, '') : '192.168.1.') + (241 + i);
  }
  const studioOf = i => st.net.studio && st.net.studio.cams[i];
  function hints() { rows.forEach((r, i) => { r.addr.placeholder = suggest(i); }); }
  function fillAdapters() {
    const key = JSON.stringify((st.adapters || []).map(k => [k.index, k.name, k.addrs]));
    if (key === adapters) return;
    adapters = key;
    const now = pick.value;
    const add = (value, text) => { const o = el('option', '', text); o.value = value; return o; };
    pick.replaceChildren(add('0', 'vMix or another program on this PC'),
      ...(st.adapters || []).map(k => add(k.index, `devices in the network of ${k.name}${k.addrs[0] ? ' (' + k.addrs[0] + ')' : ''}`)));
    if ([...pick.options].some(o => o.value === now)) pick.value = now;
  }

  // What holds for all cameras; null = the line is good.
  function common() {
    const l = st.link;
    if (!st.on) return ['', 'off'];
    if (!st.cameras.some(c => c.addr)) return ['wait', 'no address for a camera yet'];
    if (!st.has_link) return ['wait', 'no link yet: Data channel ⚙'];
    if (!l.connected) return ['bad', 'not connected' + (l.error ? ': ' + dataError(l.error) : '')];
    if (!(l.peers && l.peers.length) || !st.net.studio) return ['wait', 'the studio has camera control not switched on'];
    return null;
  }
  function camera(i, all) {
    const mine = st.cameras[i].addr, k = st.net.cams[i], studio = studioOf(i);
    if (!mine) return ['', studio && studio.addr ? 'in the studio, but no address here' : 'not used'];
    if (!st.on) return ['', 'off'];
    if (!k.ready) return ['bad', 'this address is not ready on this PC'];
    if (all) return ['wait', 'waiting for the studio'];
    if (!studio.addr) return ['wait', 'no camera entered in the studio'];
    if (!studio.looked) return ['wait', 'looking for it in the studio'];
    if (!studio.here) return ['bad', 'does not answer in the studio'];
    if (k.closed.length) return ['wait', `VISCA ready, not open: ${k.closed.join(', ')}`];
    return ['live', studio.moving ? 'ready, is moving' : 'ready'];
  }
  function render() {
    if (document.activeElement !== $('#camActive')) $('#camActive').checked = st.on;
    if (st.adapters) fillAdapters();
    if (!form.dataset.dirty && st.adapters) {
      const first = st.cameras.find(c => c.addr);
      const a = first ? adapterOf(first.addr) : '';
      if (a) pick.value = a;
      rows.forEach((r, i) => { r.addr.value = st.cameras[i].addr || (!first && (i === 0 || (studioOf(i) || {}).addr) ? suggest(i) : ''); });
    }
    if (st.adapters) hints();
    const all = common(), each = rows.map((r, i) => camera(i, all));
    rows.forEach((r, i) => {
      const k = st.net.cams[i], studio = studioOf(i);
      r.state.className = 'lamp ' + each[i][0];
      put($('span', r.state), each[i][1]);
      put(r.there, !studio || !studio.addr ? '–' : studio.addr + (studio.stopped ? ` · ${studio.stopped} safety stop${studio.stopped === 1 ? '' : 's'}` : ''));
      put(r.sent, ago(k.sent_ago_ms));
      put(r.back, ago(k.back_ago_ms));
      r.web.disabled = !(k.ready && studio && studio.here);
    });
    let sum = all;
    if (!sum) {
      const used = each.map((e, i) => ({ kind: e[0], text: e[1], n: i + 1 })).filter((e, i) => st.cameras[i].addr);
      const wrong = used.find(e => e.kind === 'bad') || used.find(e => e.kind === 'wait'), good = used.filter(e => e.kind === 'live').map(e => e.n);
      sum = wrong ? [wrong.kind, `camera ${wrong.n} ${wrong.text}` + (good.length ? ` · ready: ${good.join(', ')}` : '')]
        : ['live', `ready: camera ${good.join(', ')}`];
    }
    show(...sum);
    document.dispatchEvent(new CustomEvent('camstate', { detail: st })); // for the box Data channel (control.js)
    $('#camRemove').disabled = busy || !st.cameras.some(c => c.addr);
    $('#camSave').disabled = busy;
  }

  function show(kind, text) {
    for (const id of ['#camLine', '#camState']) { $(id).className = 'tyLine ' + kind; put($('span', $(id)), text); }
  }

  async function change(call, ok) {
    if (busy) return false;
    busy = true;
    render();
    try { st = await call(); delete form.dataset.dirty; say(ok); return true; }
    catch (e) { say(e.message, true); return false; }
    finally { busy = false; render(); }
  }
  form.addEventListener('input', ev => {
    form.dataset.dirty = '1';
    if (ev.target === pick) rows.forEach((r, i) => { if (r.addr.value) r.addr.value = suggest(i); });
    hints();
  });
  const asks = () => say('checking, Windows may ask for permission …', false, true);
  form.addEventListener('submit', ev => {
    ev.preventDefault();
    if (!st) return;
    const adapter = Number(pick.value), addrs = rows.map(r => r.addr.value.trim());
    if (adapter || st.rule) asks();
    change(() => api('POST', '/api/cameras/addresses', { adapter, addrs }), 'saved');
  });
  $('#camRemove').addEventListener('click', () => sure($('#camRemove'), () => {
    if (st.rule) asks();
    change(() => api('POST', '/api/cameras/addresses', { adapter: 0, addrs: ['', '', '', ''] }), 'removed');
  }));
  $('#camActive').addEventListener('change', async ev => {
    const box = ev.target, on = box.checked; // now: change() draws the old state first
    box.blur();
    const typed = form.dataset.dirty; // the switch does not throw away what was typed
    if (!await change(() => api('PUT', '/api/cameras', { on }), 'saved')) box.checked = !on;
    if (typed) form.dataset.dirty = typed;
  });

  (async () => {
    for (;;) {
      const open = $('#camDlg').open;
      try {
        const now = await (await fetch('/api/cameras' + (open ? '?adapters' : ''))).json();
        if (!busy) { st = now; render(); }
      } catch { show('bad', 'The program does not answer'); }
      await new Promise(r => setTimeout(r, open ? 300 : 700));
    }
  })();
}
