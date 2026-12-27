'use strict';
// FastVideo Receiver interface: polls /api/state once a second, pictures from /api/previews.
// Four receiving tiles (index 0..3) and one sending tile (the return feed).
const $ = (s, r = document) => r.querySelector(s);
let state = null;
let editing = null; // { recv: true, i } or { recv: false, i }

async function api(method, path, body) {
  const r = await fetch(path, { method, headers: body ? { 'Content-Type': 'application/json' } : {}, body: body ? JSON.stringify(body) : undefined });
  if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
  return r.headers.get('Content-Type')?.includes('json') ? r.json() : null;
}

function el(tag, cls, text) { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; }
const esc = s => String(s).replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
const codecName = c => c === 'hevc' ? 'H.265' : 'H.264';
const backendName = { h264_nvenc: 'NVIDIA NVENC', hevc_nvenc: 'NVIDIA NVENC', h264_qsv: 'Intel QSV', hevc_qsv: 'Intel QSV', libopenh264: 'Software (OpenH264)', libkvazaar: 'Software (Kvazaar)' };
const decoderLabel = { cuda: 'NVIDIA NVDEC', d3d11va: 'Direct3D 11', qsv: 'Intel QSV', software: 'Software' };
function rate(n, d) { if (!n || !d) return ''; const r = n / d; return Number.isInteger(r) ? String(r) : r.toFixed(2); }
// 1080i50: the rate counts frames, the label counts fields.
const format = m => `${m.height}${m.interlaced ? 'i' : 'p'}${rate(m.rate_n * (m.interlaced ? 2 : 1), m.rate_d)}`;
const num = (v, digits = 0) => Number(v || 0).toLocaleString('de-CH', { minimumFractionDigits: digits, maximumFractionDigits: digits });
function bytes(b) { return b >= 1e9 ? `${num(b / 1e9, 2)} GB` : `${num(b / 1e6, 1)} MB`; }
const gib = b => num(b / 2 ** 30, 1);
function duration(since) {
  if (!since) return '–';
  const s = Math.max(0, Math.floor(Date.now() / 1000 - since));
  return `${Math.floor(s / 3600)}:${String(Math.floor(s / 60) % 60).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
}
function sourceLabel(src) {
  if (src === 'test') return 'Test pattern';
  if (src === 'testi') return 'Test 1080i50';
  if (src === 'black') return 'Test: black + silence';
  if (src.startsWith('omt:')) return `OMT · ${src.slice(4)}`;
  if (src.startsWith('ndi:')) return `NDI · ${src.slice(4)}`;
  const port = Number(src.split(':')[1]);
  const dev = (state?.sdi || []).find(d => d.port === port);
  return `SDI ${port}` + (dev ? ` · ${dev.name}` : '');
}

// ---- sound choices ----
// receiving tile (0.2.8): what goes to the output; the level bars still show every received channel
const recvSoundChoices = [
  ['', [['all', 'All received channels']]],
  ['One stereo group', Array.from({ length: 8 }, (_, k) => [`pair${k + 1}`, `Group ${k + 1} · channels ${2 * k + 1}+${2 * k + 2}`])],
  ['One channel, left and right', Array.from({ length: 16 }, (_, k) => [`mono${k + 1}`, `Channel ${k + 1} on both`])],
];
function recvSoundLabel(s) { for (const [, list] of recvSoundChoices) for (const [v, label] of list) if (v === s) return label; return s; }
function recvSent(s) {
  let m;
  if ((m = /^pair(\d+)$/.exec(s || ''))) return new Set([2 * m[1] - 1, 2 * m[1]]);
  if ((m = /^mono(\d+)$/.exec(s || ''))) return new Set([Number(m[1])]);
  return new Set();
}
{
  const select = $('#recvSoundSelect');
  for (const [group, list] of recvSoundChoices) {
    const box = group ? select.appendChild(Object.assign(document.createElement('optgroup'), { label: group })) : select;
    for (const [v, label] of list) box.appendChild(new Option(label, v));
  }
}
const soundChoices = [
  ['All channels', [['all8', 'All 8 channels (4 stereo tracks)'], ['all16', 'All 16 channels (8 stereo tracks)']]],
  ['One stereo pair', [['pair1', 'Pair 1+2'], ['pair2', 'Pair 3+4'], ['pair3', 'Pair 5+6'], ['pair4', 'Pair 7+8']]],
  ['One channel, left and right', [1, 2, 3, 4, 5, 6, 7, 8].map(n => [`mono${n}`, `Channel ${n} on both`])],
  ['', [['none', 'No audio']]],
];
const soundTracks = s => s === 'all16' ? 8 : s === 'all8' ? 4 : s === 'none' ? 0 : 1;
function soundLabel(s) { for (const [, list] of soundChoices) for (const [v, label] of list) if (v === s) return label; return s; }
{
  const select = $('#soundSelect');
  for (const [group, list] of soundChoices) {
    const box = group ? select.appendChild(Object.assign(document.createElement('optgroup'), { label: group })) : select;
    for (const [v, label] of list) box.appendChild(new Option(label, v));
  }
}

// ---- history lines (last 60 seconds) ----
const history = {};
function push(key, value) { const h = history[key] || (history[key] = Array(60).fill(null)); h.push(value); h.shift(); return h; }
const points = (values, max) => values.map((v, i) => v == null ? null : `${(i * 120 / 59).toFixed(1)},${(23 - Math.min(1, v / max) * 22).toFixed(1)}`).filter(Boolean).join(' ');
function polyline(values, max, cls) { return `<polyline class="${cls || ''}" points="${points(values, max)}"/>`; }

// ---- change what is there instead of building it anew every second (1.0.15, from the macOS version) ----
const patchBox = document.createElement('template');
function patch(box, html) {
  if (box.patched === html && box.firstChild) return;
  box.patched = html;
  patchBox.innerHTML = html;
  patchChildren(box, patchBox.content);
  patchBox.innerHTML = '';
}
function patchChildren(old, now) {
  const a = [...old.childNodes], b = [...now.childNodes];
  b.forEach((n, i) => {
    const o = a[i];
    if (!o) { old.append(n); return; }
    if (o.nodeName !== n.nodeName) { o.replaceWith(n); return; }
    if (n.nodeType !== 1) { if (o.data !== n.data) o.data = n.data; return; }
    for (const x of n.attributes) if (o.getAttribute(x.name) !== x.value) o.setAttribute(x.name, x.value);
    for (const x of [...o.attributes]) if (!n.hasAttribute(x.name)) o.removeAttribute(x.name);
    patchChildren(o, n);
  });
  for (const o of a.slice(b.length)) o.remove();
}
// The history line of a tile: only its points change. (Not with patch: a line on its own is no SVG in a template.)
function drawSpark(svg, values, max) {
  if (!svg.firstElementChild) svg.innerHTML = polyline(values, max);
  else svg.firstElementChild.setAttribute('points', points(values, max));
}
const sparkSvg = (lines, max) => `<svg class="spark" viewBox="0 0 120 24" preserveAspectRatio="none">${lines.map((l, i) => polyline(l, max, i ? 'second' : '')).join('')}</svg>`;
const peak = (floor, ...lists) => Math.max(floor, ...lists.flat().filter(v => v != null));

// ---- system tile ----
const level = (v, warn = 70, high = 90) => v >= high ? 'high' : v >= warn ? 'warn' : '';
const bar = v => `<div class="bar"><i class="${level(v)}" style="width:${Math.max(0, Math.min(100, v)).toFixed(0)}%"></i></div>`;
const meter = (label, v) => v < 0 ? '' : `<div class="meter"><span>${label}</span>${bar(v)}<span>${num(v)} %</span></div>`;
const head = (name, detail) => `<div class="panelHead"><b>${name}</b><span title="${esc(detail)}">${esc(detail)}</span></div>`;

function renderSystem() {
  const s = state.sys;
  if (!s) return;
  patch($('#pCpu'), head('CPU', `${s.cpu_name} · ${s.threads} threads`)
    + `<div class="big">${num(s.cpu)} %<small>Receiver ${num(s.app_cpu, 1)} %</small></div>` + bar(s.cpu)
    + sparkSvg([push('cpu', s.cpu), push('appcpu', s.app_cpu)], 100) + '<div class="line">solid: whole PC · dashed: Receiver · 60 s</div>');

  // With several cards the one that does video work right now is shown, otherwise the first.
  const video = x => Math.max(x.enc, x.dec, 0);
  const g = (s.gpus || []).reduce((best, x) => !best || video(x) > video(best) + 5 ? x : best, null);
  if (!g) {
    patch($('#pGpu'), head('GPU', '') + '<div class="big">–</div><div class="line">no graphics card values</div>');
  } else {
    const vram = g.mem_total_mb > 0 ? 100 * g.mem_used_mb / g.mem_total_mb : -1;
    const win = g.source === 'windows';
    const foot = win ? (g.vendor === 0x8086 ? 'Windows counters · Intel counts Quick Sync mostly under video decode' : 'Windows counters')
      : `${g.temp >= 0 ? `${num(g.temp)} °C` : ''}${g.power_w >= 0 ? ` · ${num(g.power_w)} W` : ''}`;
    patch($('#pGpu'), head('GPU', g.name + (s.gpus.length > 1 ? ` (+${s.gpus.length - 1})` : ''))
      + meter('3D', g.util) + meter(win ? 'V. enc' : 'Encoder', g.enc) + meter(win ? 'V. dec' : 'Decoder', g.dec) + (win ? meter('Copy', g.copy) : '') + meter('VRAM', vram)
      + sparkSvg([push('genc', Math.max(0, g.enc)), push('gdec', Math.max(0, g.dec))], 100)
      + `<div class="line" title="${esc(foot)}">${esc(foot)}</div>`);
  }

  const mem = s.mem_total ? 100 * s.mem_used / s.mem_total : 0;
  patch($('#pMem'), head('RAM', `${gib(s.mem_total)} GB`)
    + `<div class="big">${gib(s.mem_used)} GB<small>${num(mem)} %</small></div>` + bar(mem)
    + sparkSvg([push('mem', mem)], 100) + `<div class="line">Receiver ${num(s.app_mem / 2 ** 20)} MB (incl. media and window)</div>`);

  const sending = state.tiles.filter(t => t.config.on && t.srt?.state === 'connected');
  const srtOut = sending.reduce((a, t) => a + t.srt.mbps, 0);
  const receiving = state.recv.filter(r => r.on && r.srt?.state === 'connected');
  const srtIn = receiving.reduce((a, r) => a + r.srt.mbps, 0);
  const nets = s.nets || [];
  const out = push('netout', nets.reduce((a, n) => a + n.out_mbps, 0));
  const inn = push('netin', nets.reduce((a, n) => a + n.in_mbps, 0));
  const max = peak(1, out, inn);
  const rows = nets.map(n => {
    const load = n.link_mbps ? 100 * Math.max(n.out_mbps, n.in_mbps) / n.link_mbps : 0;
    return `<tr><td title="${esc(n.adapter)}">${esc(n.name)}</td><td>${n.link_mbps >= 1000 ? `${num(n.link_mbps / 1000, n.link_mbps % 1000 ? 1 : 0)} G` : `${num(n.link_mbps)} M`}</td>`
      + `<td>${num(n.out_mbps, 1)}</td><td>${num(n.in_mbps, 1)}</td><td>${num(load, load < 10 ? 1 : 0)} %</td><td>${n.errors || n.discards ? '▲ ' : ''}${num(n.errors)} / ${num(n.discards)}</td></tr>`;
  }).join('');
  patch($('#pNet'), head('Network', `SRT in ${num(srtIn, 1)} Mbit/s (${receiving.length}) · SRT out ${num(srtOut, 1)} Mbit/s`)
    + `<table class="nets"><tr><th>Adapter</th><th>Link</th><th>↑ Mbit/s</th><th>↓ Mbit/s</th><th>Load</th><th>Err / disc</th></tr>${rows || '<tr><td colspan="6">no physical adapter is up</td></tr>'}</table>`
    + sparkSvg([out, inn], max) + `<div class="line">solid: up · dashed: down · 60 s · top ${num(max, 1)} Mbit/s · errors since program start</div>`);
}

// ---- shared tile pieces ----
// Where a tile connects: the listener it calls, or the port it listens on.
const isListener = () => state?.srt?.mode === 'listener';
const isMux = () => isListener() && state.srt.listen_ports === 'mux';
// The UDP port a tile waits on: the shared one (mux) or its own.
const portOf = c => isMux() ? state.srt.listen_port : c.port;
function linkText(c) {
  if (isMux()) return `UDP ${state.srt.listen_port} · stream ID ${c.streamid || '(missing)'}`;
  if (isListener()) return `listening on UDP ${c.port}`;
  return c.host ? `${c.host}:${c.port}` : 'no host set';
}
// Badge text while there is no connection.
const waitBadge = s => s && s.state === 'listening' ? ['wait', '◌ Listening…'] : ['wait', '◌ Calling…'];
// The machine could not keep up: stream data lost before decoding, and pictures the output skipped.
function overloadText(m) {
  const lost = m.in_overflow || 0, skipped = m.out_skipped || 0;
  if (!lost && !skipped) return 'none';
  return `▲ ${bytes(lost)} stream data lost · ${num(skipped)} pictures skipped`;
}
// facts: [label, value, wide]; the elements are kept, only their text changes.
function setFacts(box, facts) {
  if (box.children.length !== facts.length * 2) {
    box.innerHTML = '';
    for (const f of facts) { box.appendChild(el('span', '', f[0])); box.appendChild(el('span', f[2] ? 'wide' : '')); }
  }
  facts.forEach((f, i) => {
    const k = box.children[i * 2], v = box.children[i * 2 + 1];
    if (k.textContent !== f[0]) k.textContent = f[0]; // the SRT summary changes its labels with the mode
    v.textContent = f[1]; v.title = f[1];
  });
}
// kpis: [label, value, warning class, 'reset' = a double click sets it back to 0]
function setKpis(box, kpis) {
  if (box.children.length !== kpis.length) {
    box.innerHTML = '';
    for (let k = 0; k < kpis.length; k++) box.appendChild(el('div')).append(el('span'), el('b'));
  }
  kpis.forEach(([label, value, cls, reset], k) => {
    const d = box.children[k], [name, number] = d.children;
    d.className = `kpi ${cls || ''}${reset ? ' reset' : ''}`;
    d.title = reset ? 'Double-click: back to 0 (also by itself after 1 minute without a new one)' : '';
    const shown = (cls ? '▲ ' : '') + value;
    if (name.textContent !== label) name.textContent = label;
    if (number.textContent !== shown) number.textContent = shown;
  });
}

// One bar per sound channel (-60..0 dBFS, red from -3); framed = in the set. The bars are kept, only heights change.
function setBars(box, lv, count, framed) {
  if (box.classList.contains('none') || box.children.length !== count) {
    box.classList.remove('none');
    box.innerHTML = Array.from({ length: count }, (_, k) => `<div><i></i><span>${k + 1}</span></div>`).join('');
  }
  for (let k = 0; k < count; k++) {
    const d = box.children[k], db = Math.round(lv[k] ?? -100);
    d.className = framed.has(k + 1) ? 'sent' : '';
    d.title = `channel ${k + 1}: ${db <= -100 ? 'silent' : db + ' dBFS'}`;
    d.firstChild.className = db >= -3 ? 'high' : '';
    d.firstChild.style.height = `${Math.max(0, Math.min(100, (db + 60) / 60 * 100))}%`;
  }
}
// Sound levels at the pace of the preview pictures (they come with each picture). A bar falls back slowly
// (24 dB per second) like a peak meter, so it does not flicker. Without pictures: the status (once a second).
const fast = Array.from({ length: 5 }, () => ({ db: [], t: 0 }));
function takeFast(i, lv) {
  const f = fast[i], now = performance.now(), dt = f.t ? (now - f.t) / 1000 : 1;
  f.db = lv.map((v, k) => { const fall = (f.db[k] ?? -100) - 24 * dt; return v >= fall || fall < -60 ? v : fall; });
  f.t = now;
}
const levelsOf = (i, statusLevels) => performance.now() - fast[i].t < 1500 ? fast[i].db : statusLevels;

// ---- send tile (one, in the bottom row; the markup is in index.html) ----
const tiles = [];
function buildTiles() {
  const t = $('#sendTile'), i = 0;
  $('.icon', t).onclick = () => openDialog(false, i);
  $('.kpis', t).ondblclick = async ev => {
    if (!ev.target.closest('.kpi.reset')) return;
    try { await api('POST', `/api/tiles/${i + 1}/reset-drops`, {}); await refresh(); }
    catch (e) { $('.msg', t).textContent = e.message; }
  };
  $('.tileFoot button', t).onclick = async ev => {
    const on = state.tiles[i].config.on;
    ev.target.disabled = true;
    try { await api('POST', `/api/tiles/${i + 1}/${on ? 'stop' : 'start'}`, {}); await refresh(); }
    catch (e) { $('.msg', t).textContent = e.message; }
    finally { ev.target.disabled = false; }
  };
  const img = $('img', t);
  img.onload = () => { img.hidden = false; $('.ph', t).hidden = true; };
  img.onerror = () => { img.hidden = true; $('.ph', t).hidden = false; };
  tiles.push(t);
}

function badge(t) {
  const s = t.srt, c = t.config;
  if (!c.on) return ['off', '■ Off'];
  if (t.error && !s) return ['bad', '! Error'];
  if (!s) return ['wait', '◌ Starting'];
  if (s.state === 'connected') return t.input && !t.input.signal ? ['wait', '● Connected · no input'] : ['on', '● Sending'];
  return waitBadge(s);
}

// one bar per input channel (-60..0 dBFS); the channels this tile sends are framed
function drawSendLevels(i) {
  const t = state.tiles[i], c = t.config, inp = t.input;
  const lv = levelsOf(4 + i, (inp && inp.levels) || []);
  const sent = new Set();
  let m2;
  if (c.sound === 'all8' || c.sound === 'all16') for (let k = 1; k <= (c.sound === 'all16' ? 16 : 8); k++) sent.add(k);
  else if ((m2 = /^pair(\d)$/.exec(c.sound))) { sent.add(2 * m2[1] - 1); sent.add(2 * m2[1]); }
  else if ((m2 = /^mono(\d)$/.exec(c.sound))) sent.add(Number(m2[1]));
  setBars($('.levels', tiles[i]), lv, Math.max(8, lv.length), sent);
}

// The latency in use is the higher one of both sides: while connected the tile shows that one.
function latencyText(set, s) {
  const used = s && s.state === 'connected' ? s.latency_ms : 0;
  return used && used !== set ? `${num(used)} ms (set ${num(set)})` : `${num(set)} ms`;
}
// The tile bottom left is an output, no fifth input: it always says so. A name of one's own stands behind it.
const ownName = n => ['', 'Return', 'Send', 'Return to Sender'].includes((n || '').trim()) ? '' : n.trim();
const returnName = c => 'Return to Sender' + (ownName(c.name) ? ` · ${ownName(c.name)}` : '');
function renderTile(i) {
  const t = state.tiles[i], c = t.config, box = tiles[i];
  const inp = t.input, m = t.media, s = t.srt, live = s && s.state === 'connected';
  const hint = isListener() ? '' : '(use a free bridge channel)';
  patch($('h2', box), esc(returnName(c)) + (hint ? ` <small>${hint}</small>` : ''));
  $('h2', box).title = `${returnName(c)} ${hint}`.trim();
  box.classList.toggle('live', c.on && !!live);
  $('.sub', box).textContent = `${sourceLabel(c.source)} → ${linkText(c)}`;
  const [cls, text] = badge(t);
  const b = $('.badge', box); b.className = 'badge ' + cls; b.textContent = text;

  // time per picture against the time one picture lasts
  const budget = inp && inp.rate_n ? 1000 * inp.rate_d / inp.rate_n : 0;
  const share = m && budget ? 100 * m.encode_ms / budget : 0;
  const retransPct = s && s.sent ? 100 * s.retrans / s.sent : 0;
  setKpis($('.kpis', box), [
    ['Mbit/s', live ? num(s.mbps, 2) : '–'],
    ['RTT ms', live ? num(s.rtt_ms, s.rtt_ms < 10 ? 1 : 0) : '–', live && s.rtt_ms * 4 > (s.latency_ms || c.latency) ? 'warn' : ''],
    [budget ? `ms of ${num(budget)}` : 'ms/picture', m && m.encode_ms ? num(m.encode_ms, 1) : '–', level(share, 60, 85)],
    // Encoder: pictures this PC did not manage in time. Net: data given up by SRT or by the full send queue.
    [m && !m.settled && m.start_drops ? 'Start drops' : 'Encoder drops', m ? num(m.dropped) : '–', m && m.dropped ? 'warn' : ''],
    ['Net drops', s ? num(s.drops + s.overflow) : '–', s && s.drops + s.overflow ? 'high' : '', 'reset'],
  ]);
  const hist = push('tile' + i, c.on ? (live ? s.mbps : 0) : null);
  const nominal = (c.kbps * 1.12 + soundTracks(c.sound) * c.akbps * 1.2) / 1000; // transport rate the muxer fills up to
  drawSpark($('.spark', box), hist, peak(nominal * 1.3, hist));

  drawSendLevels(i);
  const res = c.resolution ? `${c.resolution}p` : 'as input';
  setFacts($('.facts', box), [
    ['Input', inp ? (inp.signal ? `${format(inp)} · ${num(inp.fps, 1)} fps` : 'no signal') : '–'],
    ['Output', m && m.out ? m.out : res],
    ['Codec', `${codecName(c.codec)} · ${c.cbr ? 'CBR' : 'VBR'} · ${keyframesText(c.keyframes)}`],
    ['Encoder', t.encoder ? backendName[t.encoder] || t.encoder : c.backend],
    ['Video', `${num(c.kbps)} kbit/s`],
    ['TS rate', c.cbr ? `${num(nominal, 2)} Mbit/s fixed` : 'variable'],
    ['Audio', c.sound === 'none' ? 'none' : `${soundLabel(c.sound).replace(/ \(.*/, '')} · ${soundTracks(c.sound)}×${c.akbps}k`],
    ['Frames', m ? num(m.frames) : '–'],
    ['Pipeline', m && m.path ? `${m.path.toUpperCase()} · prep ${num(m.prepare_ms, 1)} ms` : '–'],
    ['NVENC preset', !t.encoder || t.encoder.endsWith('_nvenc') ? c.preset || 'p4' : '–'],
    ['Stream ID', c.streamid || (isMux() ? '▲ missing' : isListener() ? 'any' : '–')],
    ['Latency', latencyText(c.latency, s) + (state.has_passphrase[i] ? ' · 🔒' : '')],
    ['Peer', live && s.peer ? s.peer : '–'],
    ['SRT mode', isMux() ? `listener :${portOf(c)} (mux)` : isListener() ? `listener :${c.port}` : 'caller'],
    ['Connected', live ? duration(s.since) : '–'],
    ['Reconnects', s ? num(s.reconnects) : '–'],
    ['Sent', s ? bytes(s.bytes) : '–'],
    ['Packets', s ? num(s.sent) : '–'],
    ['Retrans', s ? `${num(s.retrans)} (${num(retransPct, 2)} %)` : '–'],
    ['Reported lost', s ? num(s.lost) : '–'],
    ['SRT drops', s ? num(s.drops) : '–'],
    ['Send buffer', live ? `${num(s.buf_ms)} ms` : '–'],
    ['Send limit', live ? `${num(s.max_mbps, 1)} Mbit/s` : '–'],
    ['Overflow', s ? num(s.overflow) : '–'],
  ]);
  $('.msg', box).textContent = c.on ? (t.error || (s && !live ? s.error : '') || keyWarning(c, s, live)) : '';
  $('.msg', box).title = $('.msg', box).textContent;
  const btn = $('.tileFoot button', box);
  btn.textContent = c.on ? 'Stop' : 'Start';
  btn.className = c.on ? 'stop' : 'primary';
  const ph = $('.ph', box);
  ph.textContent = !c.on && !t.preview ? 'Off' : (inp && !inp.signal ? 'No input signal' : 'Waiting for picture…');
  if (state.preview_fps === 0) ph.textContent = 'Preview off';
  if (!t.preview || state.preview_fps === 0) { $('img', box).hidden = true; ph.hidden = false; }
}

function renderProbe() {
  const show = (kind, text) => {
    $('#encLine').className = 'tbLine two ' + kind;
    const line = $('#encLine span');
    if (line.textContent !== text) line.textContent = line.title = text;
  };
  if (state.probing) { show('wait', 'checking (CBR, sessions)…'); return; }
  if (state.probe_error) { show('bad', 'failed: ' + state.probe_error); return; }
  const ok = (state.probe?.encoders || []).filter(e => e.usable).map(e => `${backendName[e.name] || e.name} ${codecName(e.codec)}`);
  if (ok.length) show('live', 'ready: ' + ok.join(' · ')); else show('bad', 'no encoder keeps CBR on this PC');
  const table = $('#probeTable');
  if (table.dataset.done) return;
  table.dataset.done = '1';
  table.innerHTML = '<tr><th>Encoder</th><th>Codec</th><th>Opens</th><th>CBR</th><th>Measured</th><th>ms/frame (720p)</th><th>Sessions</th><th>Use</th><th>Note</th></tr>';
  for (const e of state.probe.encoders) {
    const tr = el('tr');
    const yes = v => v ? '✓ yes' : '✗ no';
    const share = 100 * e.encode_ms / 20;
    const ms = e.encode_ms ? (share >= 60 ? '▲ ' : '') + `${num(e.encode_ms, 1)} (${num(share)} % of 20)` : '–';
    [e.name, codecName(e.codec), yes(e.open), yes(e.cbr), e.kbps ? `${e.kbps} kbit/s (target 4000)` : '–', ms, e.sessions ? (e.sessions >= 6 ? '6 or more' : e.sessions) : '–', e.usable ? '✓ usable' : '✗ locked', e.error || '']
      .forEach((v, k) => tr.appendChild(el('td', k === 8 ? 'note' : k === 5 ? level(share, 60, 85) : '', String(v))));
    table.appendChild(tr);
  }
}

// ---- receive tiles (four, in the grid) ----
function outputText(r, m) {
  const o = m && m.output;
  if (!o) return outLabel(r.output) + (r.output.startsWith('hdmi:') ? ' (not yet available)' : '');
  if (o.problem) return `${o.target}: ${o.problem}`;
  if (o.kind === 'sdi') return `${o.target} · ${o.mode || 'waiting for the picture'}`;
  return `${o.kind === 'ndi' ? 'NDI' : 'OMT'} ${o.target}` + (o.mode ? ` · ${o.mode}` : '') + ` · ${o.connections} connection(s)`;
}
// SDI counters of the card and the playout; they count since the output started.
function outputDetail(m) {
  const o = m && m.output;
  if (!o) return '–';
  const convert = ` · convert ${num(m.convert_ms, 1)} ms`;
  if (o.kind === 'omt' || o.kind === 'ndi') return `${num(o.pictures)} pictures sent · ${num(o.errors)} errors` + convert;
  return `late ${num(o.late)} · dropped ${num(o.dropped)} · repeated ${num(o.repeated)} · black ${num(o.black)} · silent samples ${num(o.silent)} · resyncs ${num(o.resyncs)} · sound wait ${num(o.sound_wait_ms)} ms` + convert;
}
const recvTiles = [];
function buildRecvTiles() {
  const box = $('#tiles');
  for (let i = 0; i < 4; i++) {
    const t = el('section', 'tile recvTile');
    t.innerHTML = `<div class="tileHead"><div class="title"><h2></h2><span class="sub"></span></div><span class="badge off"></span><button class="icon" title="Settings">⚙</button></div>
      <div class="preview"><img alt="" hidden><div class="ph"></div><div class="noSignal">NO SIGNAL</div></div>
      <div class="kpis"></div>
      <svg class="spark" viewBox="0 0 120 24" preserveAspectRatio="none"></svg>
      <div class="levels" title="Received sound: peak of each channel"></div>
      <div class="facts two"></div>
      <div class="tileFoot"><span class="msg"></span><button class="primary">Start</button></div>`;
    $('.icon', t).onclick = () => openDialog(true, i);
    $('.tileFoot button', t).onclick = async ev => {
      const on = state.recv[i].on;
      ev.target.disabled = true;
      try { await api('POST', `/api/receivers/${i + 1}/${on ? 'stop' : 'start'}`, {}); await refresh(); }
      catch (e) { $('.msg', t).textContent = e.message; }
      finally { ev.target.disabled = false; }
    };
    const img = $('img', t);
    img.onload = () => { img.hidden = false; $('.ph', t).hidden = true; };
    img.onerror = () => { img.hidden = true; $('.ph', t).hidden = false; };
    box.appendChild(t);
    recvTiles.push(t);
  }
}
// received sound: as many bars as channels arrive; the row keeps its height without sound
function drawRecvLevels(i) {
  const v = state.recv[i], m = v.media, s = v.srt, live = s && s.state === 'connected';
  const lv = live ? levelsOf(i, (m && m.levels) || []) : [];
  const box = $('.levels', recvTiles[i]);
  box.title = lv.length ? `Received sound: ${lv.length} channel${lv.length > 1 ? 's' : ''}, peak of each` : 'No sound received';
  if (lv.length) { setBars(box, lv, lv.length, recvSent(v.config.sound)); return; }
  const text = v.on && live ? 'no sound' : '';
  if (!box.classList.contains('none') || box.textContent !== text) { box.classList.add('none'); box.innerHTML = `<p>${text}</p>`; }
}
function renderReceiver(i) {
  const v = state.recv[i], r = v.config, m = v.media, s = v.srt, live = s && s.state === 'connected', box = recvTiles[i];
  $('h2', box).textContent = r.name || `Receive ${i + 1}`;
  $('.sub', box).textContent = `${linkText(r)} → ${outLabel(r.output)}`;
  let cls, text;
  if (!v.on) [cls, text] = ['off', '■ Off'];
  else if (v.error && !s) [cls, text] = ['bad', '! Error'];
  else if (!live) [cls, text] = waitBadge(s);
  else if (m && m.signal) [cls, text] = ['on', '● Receiving'];
  else [cls, text] = ['wait', '● Connected · no picture'];
  const b = $('.badge', box); b.className = 'badge ' + cls; b.textContent = text;
  box.classList.toggle('live', v.on && !!live);
  setKpis($('.kpis', box), [
    ['Mbit/s', live ? num(s.mbps, 2) : '–'],
    ['RTT ms', live ? num(s.rtt_ms, s.rtt_ms < 10 ? 1 : 0) : '–', live && s.rtt_ms * 4 > (s.latency_ms || r.latency) ? 'warn' : ''],
    ['Decoded fps', m && m.signal ? num(m.fps, 1) : '–'],
    ['Decode errors', m ? num(v.shown_errors) : '–', m && v.shown_errors ? 'warn' : ''],
    ['SRT drops', s ? num(v.shown_drops) : '–', s && v.shown_drops ? 'high' : ''],
  ]);
  const hist = push('recv' + i, v.on ? (live ? s.mbps : 0) : null);
  drawSpark($('.spark', box), hist, peak(1, hist) * 1.3);
  drawRecvLevels(i);
  setFacts($('.facts', box), [
    ['Picture', m && m.signal ? `${codecName(m.codec)} ${format(m)}` : '–'],
    ['Decoder', m ? decoderLabel[m.decoder] || m.decoder || '–' : r.decoder],
    ['Audio', (m && m.audio ? m.audio : '–') + (r.sound && r.sound !== 'all' ? ` → ${recvSoundLabel(r.sound).replace(/ · .*/, '')}` : '')],
    ['Frames', m ? num(m.frames) : '–'],
    ['Stream ID', r.streamid || (isMux() ? '▲ missing' : isListener() ? 'any' : '–')],
    ['Latency', latencyText(r.latency, s) + (v.has_passphrase ? ' · 🔒' : '')],
    ['Peer', live && s.peer ? s.peer : '–', true],
    ['Connected', live ? duration(s.since) : '–'],
    ['Reconnects', s ? num(s.reconnects) : '–'],
    ['Received', s ? bytes(s.bytes) : '–'],
    ['Packets', s ? num(s.received) : '–'],
    ['Lost', s ? num(s.lost) : '–'],
    ['Retrans', s ? num(s.retrans) : '–'],
    ['Buffer', live ? `${num(s.buf_ms)} ms` : '–'],
    ['Overload', m ? overloadText(m) : '–', true],
    ['Size', m && m.signal ? `${m.width}x${m.height}` : '–'],
    ['Output', outputText(r, m), true],
    ['Out detail', outputDetail(m), true],
  ]);
  $('.msg', box).textContent = v.on ? (v.error || (m && m.output && m.output.problem) || (s && !live ? s.error : '') || '') : '';
  $('.msg', box).title = $('.msg', box).textContent;
  const btn = $('.tileFoot button', box); btn.textContent = v.on ? 'Stop' : 'Start'; btn.className = v.on ? 'stop' : 'primary';
  const ph = $('.ph', box); ph.textContent = !v.on ? 'Off' : 'Waiting for picture…';
  if (state.preview_fps === 0) ph.textContent = 'Preview off';
  if (!v.preview || state.preview_fps === 0) { $('img', box).hidden = true; ph.hidden = false; }
  // signal lost: the last picture stays, darkened, with NO SIGNAL over it
  const img = $('img', box), lost = v.on && !img.hidden && !(live && m && m.signal);
  $('.preview', box).classList.toggle('lost', lost);
}
function outLabel(o) { if (o === 'none') return 'preview only'; if (o === 'omt') return 'OMT'; if (o === 'ndi') return 'NDI'; if (o.startsWith('hdmi:')) return `HDMI (display ${o.slice(5)})`; return sourceLabel(o).replace('SDI', 'SDI out'); }

// Every refresh also adds one point to the history lines; two refreshes never run at once.
let busy = false;
async function refresh() {
  if (busy) return;
  busy = true;
  try {
    state = await api('GET', '/api/state');
    $('#probeLine').textContent = '';
    const rateBox = $('#previewRate');
    if (document.activeElement !== rateBox) rateBox.value = String(state.preview_fps);
    $('#credit').textContent = `Version ${state.version}${state.srt_version ? ' | libsrt ' + state.srt_version : ''} | Peter Aellig`;
    for (let i = 0; i < state.tiles.length; i++) renderTile(i);
    renderSystem();
    for (let i = 0; i < 4; i++) renderReceiver(i);
    renderProbe();
    renderProductions();
    renderSrt();
  } catch { $('#probeLine').textContent = 'Program not reachable'; $('#probeLine').className = 'probe err'; }
  finally { busy = false; }
}

// Pictures: one waiting request for all tiles (0..3 receive, 4 send).
const have = [0, 0, 0, 0, 0];
const pictureOf = i => i < 4 ? $('img', recvTiles[i]) : $('img', tiles[i - 4]);
async function pollPreviews() {
  let wait = 0;
  try {
    const list = await api('GET', `/api/previews?have=${have.join(',')}`);
    for (const p of list) {
      have[p.i] = p.seq;
      if (p.levels && state) { takeFast(p.i, p.levels); p.i < 4 ? drawRecvLevels(p.i) : drawSendLevels(p.i - 4); }
      const wanted = state && (p.i < 4 ? state.recv[p.i].preview : state.tiles[p.i - 4].preview);
      if (wanted && state.preview_fps !== 0) pictureOf(p.i).src = 'data:image/jpeg;base64,' + p.jpg;
    }
  } catch { wait = 1000; }
  setTimeout(pollPreviews, wait);
}

// ---- settings dialog ----
// Inputs of the send tile (return signal): OMT sources, SDI inputs, test signals. OMT is always listed as a group
// (as in FastVideo Sender): the sources found, a note while searching or when none is found, and an entry for an
// address typed by hand (omt://host:port) for a source the search does not see.
let omtSearching = false;
const omtManual = 'omt-address';
function fillSources(select, withTest) {
  select.innerHTML = '';
  const group = (label, items, none) => {
    const g = document.createElement('optgroup');
    g.label = label;
    for (const [text, value] of items) g.appendChild(new Option(text, value));
    if (!items.length && none) { const o = new Option(none, ''); o.disabled = true; g.appendChild(o); }
    select.appendChild(g);
    return g;
  };
  const omt = group('OMT', (state.omt || []).map(a => [`OMT · ${a}`, `omt:${a}`]), omtSearching ? 'searching the network …' : 'no OMT source found on the network');
  omt.appendChild(new Option('OMT · address typed in …', omtManual));
  group('NDI', (state.ndi || []).map(a => [`NDI · ${a}`, `ndi:${a}`]),
    omtSearching ? 'searching the network …' : state.ndi_error ? 'NDI runtime missing: ndi.video/tools' : 'no NDI source found on the network');
  group('SDI', (state.sdi || []).map(d => [`SDI ${d.port} · ${d.name}`, `sdi:${d.port}`]), 'no SDI input found');
  if (withTest) group('Test', [['Test pattern 720p50', 'test'], ['Test: 1080i50, field motion', 'testi'], ['Test: black 1080p50, silence', 'black']]);
}
function omtAddrShow() {
  const manual = $('#srcSelect').value === omtManual;
  $('#omtAddrRow').hidden = !manual;
  if (manual && !$('#omtAddr').value) $('#omtAddr').focus();
}
$('#srcSelect').addEventListener('change', omtAddrShow);
// OMT sources come and go: each time the send dialog opens, search again (up to 3 s) and refill the input list.
// The chosen input stays selected, also when it is not (or no longer) found. The list is read directly, because
// refresh() returns at once while another request is running.
async function searchOmt() {
  try {
    await Promise.all([api('POST', '/api/omt/refresh', {}), api('POST', '/api/ndi/refresh', {})]);
    const st = await api('GET', '/api/state');
    state.omt = st.omt; state.omt_error = st.omt_error; state.ndi = st.ndi; state.ndi_error = st.ndi_error;
  } catch { /* the list says what is known */ }
  omtSearching = false;
  if (!editing || editing.recv || !$('#dlg').open) return;
  const select = $('#srcSelect'), keep = select.value;
  fillSources(select, true);
  if (![...select.options].some(o => o.value === keep)) select.appendChild(new Option(sourceLabel(keep) + ' (not found)', keep));
  select.value = keep;
}
function openDialog(recv, i) {
  editing = { recv, i };
  const f = $('#dlgForm');
  $('#dlgErr').textContent = '';
  $('#sendFields').hidden = recv; $('#recvFields').hidden = !recv;
  let c, hasPass;
  if (recv) {
    c = state.recv[i].config; hasPass = state.recv[i].has_passphrase;
    $('#dlgTitle').textContent = `Receive ${i + 1}`;
    const out = $('#outSelect'); out.innerHTML = '';
    out.appendChild(new Option('No output (preview only)', 'none'));
    for (const d of state.sdi || []) {
      const port = `sdi:${d.port}`;
      const input = state.tiles.some(t => t.config.on && t.config.source === port);
      const other = state.recv.findIndex((r, k) => k !== i && r.config.output === port);
      const note = input ? ' (in use as input)' : other >= 0 ? ` (output of receiver ${other + 1})` : '';
      const o = new Option(`SDI out ${d.port} · ${d.name}` + note, port);
      o.disabled = input || other >= 0; out.appendChild(o);
    }
    out.appendChild(new Option('OMT', 'omt'));
    out.appendChild(new Option(state.ndi_error ? 'NDI (runtime missing)' : 'NDI', 'ndi'));
    if (![...out.options].some(o => o.value === c.output)) out.appendChild(new Option(c.output, c.output));
    f.rname.value = c.name; f.output.value = c.output; f.decoder.value = c.decoder || 'auto'; f.omt_name.value = c.omt_name || ''; f.rsound.value = c.sound || 'all';
  } else {
    c = state.tiles[i].config; hasPass = state.has_passphrase[i];
    $('#dlgTitle').textContent = 'Return to Sender';
    omtSearching = true;
    fillSources($('#srcSelect'), true);
    if (![...f.source.options].some(o => o.value === c.source)) f.source.appendChild(new Option(sourceLabel(c.source) + ' (not found)', c.source));
    $('#omtAddr').value = c.source.startsWith('omt:') ? c.source.slice(4) : '';
    $('#omtAddrRow').hidden = true;
    searchOmt();
    f.name.value = c.name; f.source.value = c.source; f.codec.value = c.codec; f.backend.value = c.backend; f.preset.value = c.preset || 'p4';
    f.resolution.value = String(c.resolution); f.kbps.value = c.kbps; f.cbr.checked = c.cbr !== false; f.keyframes.value = ['key1', 'key2', 'refresh'].includes(c.keyframes) ? c.keyframes : 'request'; f.sound.value = c.sound; f.akbps.value = String(c.akbps || 192);
  }
  // One mode for all tiles (SRT setup): a caller needs the address it calls, a listener only its port.
  const listen = isListener(), mux = isMux(), srt = state.srt, port = portOf(c);
  $('#hostRow').hidden = listen;
  // mux: the port is the shared one from SRT setup, the latency is the tile's own; the stream ID chooses this tile
  $('#portField').hidden = mux;
  $('#latField').hidden = false;
  $('#portLabel').textContent = listen ? 'Listener port (UDP, this PC)' : 'Port';
  $('#keyLenRow').hidden = listen; // a listener takes the key length the caller sends
  $('#keyLenDef').textContent = `As SRT setup (AES-${srt.keylen * 8})`;
  f.keylen.value = String(c.keylen || 0);
  f.streamid.placeholder = mux ? 'needed: the caller uses it to reach this tile' : listen ? 'empty = accept any caller' : '';
  $('#modeHint').textContent = mux
    ? `Listener, one port for all (SRT setup): the caller sends to ${srt.active_public || 'the public address'}:${port}` + (srt.forward_to ? ` (in this network ${srt.forward_to}:${port})` : '') + ` with this stream ID. The latency below is this tile's own (a caller with a higher one wins).`
    : listen ? `Listener (SRT setup): the caller sends to ${srt.active_public || 'the public address'}:${c.port}` + (srt.forward_to ? ` (in this network ${srt.forward_to}:${c.port})` : '') + '. The router forwards this UDP port to this PC.'
    : 'Caller (SRT setup): this tile calls the listener at the address and port above.';
  const def = defaultsFor(recv, i);
  $('#useDefault').title = mux ? `Latency ${def.latency} ms` + (srt.has_passphrase ? ', default passphrase' : '') + ' (from SRT setup)'
    : listen ? `Port ${def.port}, latency ${def.latency} ms` + (srt.has_passphrase ? ', default passphrase' : '') + ' (from SRT setup)'
    : srt.host ? `Address ${srt.host}, port ${def.port}, latency ${def.latency} ms, key length` + (srt.has_passphrase ? ', default passphrase' : '') + ' (from SRT setup)' : 'No default listener address is set yet (SRT setup)';
  f.host.value = c.host; f.port.value = c.port; f.streamid.value = c.streamid; f.latency.value = c.latency;
  f.passphrase.value = ''; f.passphrase.placeholder = hasPass ? 'stored (leave empty to keep)' : 'empty = none';
  f.passphrase.dataset.had = hasPass ? '1' : '';
  f.passphrase.dataset.usedef = '';
  $('#dlg').showModal();
}
// The defaults of one tile in the present mode: a listener gets first port + its number.
function defaultsFor(recv, i) {
  const s = state.srt;
  return { host: s.host, port: s.mode === 'listener' ? s.listen_port + (recv ? i : 4 + i) : s.port, latency: s.latency };
}
// Takes the defaults into the fields; Save keeps them.
$('#useDefault').onclick = () => {
  const f = $('#dlgForm'), d = defaultsFor(editing.recv, editing.i), listen = isListener();
  f.port.value = d.port;
  f.latency.value = d.latency;
  f.keylen.value = '0';
  if (!listen && d.host) f.host.value = d.host;
  f.passphrase.value = '';
  f.passphrase.dataset.usedef = '1';
  f.passphrase.placeholder = state.srt.has_passphrase ? 'default passphrase (from SRT setup)' : 'none (no default passphrase)';
  $('#dlgErr').textContent = !listen && !d.host ? 'No default listener address is set in SRT setup; port, latency and passphrase were taken over.' : '';
  $('#dlgSave').focus(); // so that Enter saves, as everywhere in this window
};
$('#dlgCancel').onclick = () => $('#dlg').close();
$('#dlgSave').onclick = async ev => {
  ev.preventDefault();
  const f = $('#dlgForm');
  const useDef = f.passphrase.value === '' && f.passphrase.dataset.usedef === '1';
  const keep = !useDef && f.passphrase.value === '' && f.passphrase.dataset.had === '1';
  const srt = { host: f.host.value.trim(), port: Number(f.port.value), streamid: f.streamid.value.trim(), passphrase: f.passphrase.value, latency: Number(f.latency.value), keylen: isListener() ? 0 : Number(f.keylen.value), keep_passphrase: keep, default_passphrase: useDef };
  try {
    if (editing.recv) {
      await api('PUT', `/api/receivers/${editing.i + 1}`, { ...srt, name: f.rname.value, output: f.output.value, decoder: f.decoder.value, omt_name: f.omt_name.value, sound: f.rsound.value });
    } else {
      let source = f.source.value;
      if (source === omtManual) {
        const addr = $('#omtAddr').value.trim();
        if (!addr) { $('#dlgErr').textContent = 'Type the OMT address, e.g. omt://192.168.1.20:6400'; $('#omtAddr').focus(); return; }
        source = 'omt:' + addr;
      }
      await api('PUT', `/api/tiles/${editing.i + 1}`, { ...srt, name: f.name.value, source, codec: f.codec.value, backend: f.backend.value, preset: f.preset.value,
        resolution: Number(f.resolution.value), kbps: Number(f.kbps.value), cbr: f.cbr.checked, keyframes: f.keyframes.value, sound: f.sound.value, akbps: Number(f.akbps.value) });
    }
    $('#dlg').close();
    refresh();
  } catch (e) { $('#dlgErr').textContent = e.message; }
};

// Short messages beside the title of a box: they never take a line of their own, so nothing moves.
const sayTimer = new Map();
function say(box, text, bad) {
  box.textContent = box.title = text;
  box.className = 'gNote' + (bad ? ' err' : '');
  clearTimeout(sayTimer.get(box));
  sayTimer.set(box, setTimeout(() => { sayTimer.delete(box); box.textContent = box.title = ''; if (state) renderProductions(); }, bad ? 6000 : 2500));
}
// The first click asks, the second within 4 seconds does it.
function sure(button, action) {
  if (button.dataset.word) { clearTimeout(button.sure); button.unsure(); action(); return; }
  button.dataset.word = button.textContent;
  button.style.minWidth = button.offsetWidth + 'px';
  button.textContent = 'Sure?';
  button.classList.add('stop');
  button.unsure = () => { button.textContent = button.dataset.word; delete button.dataset.word; button.classList.remove('stop'); };
  button.sure = setTimeout(button.unsure, 4000);
}
// A floating window: the program can be used while it is open. It opens beside its button and is moved by its title.
let frontmost = 20;
function toFront(dlg) { dlg.style.zIndex = ++frontmost; }
document.addEventListener('pointerdown', ev => {
  const dlg = ev.target.closest('dialog.float, #talkDlg');
  if (dlg) toFront(dlg);
}, true);
function floatWindow(dlg, opener, fill) {
  const head = $('.floatHead', dlg);
  const place = (x, y) => { // always wholly reachable
    dlg.style.left = Math.max(0, Math.min(x, innerWidth - dlg.offsetWidth)) + 'px';
    dlg.style.top = Math.max(0, Math.min(y, innerHeight - dlg.offsetHeight)) + 'px';
  };
  opener.addEventListener('click', () => {
    if (dlg.open) { dlg.close(); return; }
    fill();
    const r = opener.getBoundingClientRect();
    dlg.show();
    toFront(dlg);
    // the first time below the button, or above it when there is no room; then where it was
    if (!dlg.style.left) place(r.right - dlg.offsetWidth, r.bottom + 10 + dlg.offsetHeight <= innerHeight ? r.bottom + 10 : r.top - 10 - dlg.offsetHeight);
    else place(dlg.offsetLeft, dlg.offsetTop);
  });
  $('.floatClose', dlg).addEventListener('click', () => dlg.close());
  dlg.addEventListener('keydown', ev => { if (ev.key === 'Escape') dlg.close(); });
  addEventListener('resize', () => { if (dlg.open) place(dlg.offsetLeft, dlg.offsetTop); });
  head.addEventListener('pointerdown', ev => {
    if (ev.button || ev.target.closest('button')) return;
    const dx = ev.clientX - dlg.offsetLeft, dy = ev.clientY - dlg.offsetTop;
    const move = e => place(e.clientX - dx, e.clientY - dy);
    head.setPointerCapture(ev.pointerId);
    head.addEventListener('pointermove', move);
    head.addEventListener('lostpointercapture', () => head.removeEventListener('pointermove', move), { once: true });
    ev.preventDefault();
  });
}

// Window: opened again by hand or daily (reopen_windows.go).
async function loadWindow() {
  const w = await api('GET', '/api/window');
  $('#winDaily').checked = w.daily; $('#winTime').value = w.time; $('#winNow').disabled = !w.open;
}
async function saveWindow() {
  try { await api('PUT', '/api/window', { daily: $('#winDaily').checked, time: $('#winTime').value }); say($('#winMsg'), 'saved'); }
  catch (e) { say($('#winMsg'), e.message, true); loadWindow().catch(() => {}); }
}
$('#winDaily').onchange = saveWindow;
$('#winTime').onchange = () => { if ($('#winTime').value) saveWindow(); };
$('#winNow').onclick = async () => {
  try { await api('POST', '/api/window/reopen', {}); } catch (e) { say($('#winMsg'), e.message, true); }
};
loadWindow().catch(() => {});

$('#previewRate').onchange = async ev => {
  try { await api('PUT', '/api/preview-rate', { fps: Number(ev.target.value) }); }
  catch (e) { say($('#previewNote'), e.message, true); }
  ev.target.blur();
  refresh();
};
// ---- SRT setup: one mode for all tiles; SRT tile next to General setup, details in a window ----
// The window follows SRT Bridge: card «SRT» (mode, ports, latency, passphrase, Save) and
// card «Internet access» (1 firewall · 2 port forwarding · 3 public IP).
let firewall = null;
async function loadFirewall() {
  if (!state || !isListener()) { firewall = null; return; }
  try { firewall = await api('GET', '/api/firewall'); } catch { firewall = null; }
  renderSrt();
}
setInterval(loadFirewall, 5000);

// Ports as the router wants them: one range when they follow each other, otherwise a list.
function portsText(ports) {
  if (!ports.length) return '–';
  const sorted = [...new Set(ports)].sort((a, b) => a - b); // mux: five tiles, one port
  const range = sorted.every((p, k) => !k || p === sorted[k - 1] + 1);
  return range && sorted.length > 1 ? `${sorted[0]}–${sorted[sorted.length - 1]}` : sorted.join(', ');
}
// All five tiles: name, host, port, stream ID, passphrase stored.
function tileRows() {
  const rows = state.recv.map((r, k) => ({ name: r.config.name || `Receive ${k + 1}`, kind: 'receives', host: r.config.host, port: r.config.port, id: r.config.streamid, pass: r.has_passphrase }));
  state.tiles.forEach((t, k) => rows.push({ name: returnName(t.config), kind: 'sends', host: t.config.host, port: t.config.port, id: t.config.streamid, pass: state.has_passphrase[k] }));
  if (isMux()) for (const r of rows) r.port = state.srt.listen_port;
  return rows;
}
// The firewall as a lamp: state in words and in the shape of the lamp, as in SRT Bridge.
function firewallLamp(ports) {
  const need = 'UDP ' + portsText(ports);
  if (!firewall) return ['lamp', 'checking…'];
  if (firewall.rule && !firewall.missing) return ['lamp live', `OPEN: rule for UDP ${firewall.allowed} in place`];
  if (firewall.rule) return ['lamp wait', `OTHER PORTS: rule does not open ${need}`];
  return ['lamp bad', `CLOSED: no rule for ${need}`];
}
// IPv6: the stable public address of this PC (callers with IPv6 call it directly), else a temporary one.
const v6List = () => state.srt.ipv6 || [];
const v6Stable = () => v6List().find(a => !a.temporary);
function v6Short() {
  const st = v6Stable(), any = v6List()[0];
  return st ? st.ip : any ? `${any.ip} (temporary, changes)` : 'none (no IPv6 from the internet here)';
}
function putLamp(n, cls, text) { $('#fwLamp' + n).className = cls; const t = $('#fwText' + n); if (t.textContent !== text) t.textContent = text; }

function renderSrt() {
  if (!state) return;
  const s = state.srt, listen = s.mode === 'listener', rows = tileRows(), ports = rows.map(r => r.port);
  // box SRT in General setup
  $('#srtSub').textContent = listen ? (isMux() ? 'Listener · one port for all tiles' : 'Listener · one port per tile') : 'Caller · the tiles call a listener';
  setFacts($('#srtFacts'), listen ? [
    ['Port', isMux() ? `UDP ${s.listen_port} · stream ID says which tile` : `UDP ${portsText(ports)} · port says which tile`],
    ['Callers send to', s.active_public || (s.public_error ? '▲ public address unknown' : 'detecting…')],
    ['Router forwards to', `${s.forward_to || '–'} · UDP ${portsText(ports)}`],
    ['IPv6', v6Short()],
    ['Latency', `${num(s.latency)} ms · ${s.has_passphrase ? 'passphrase' : 'no passphrase'}`],
  ] : [
    ['Calls', s.host ? `${s.host}:${s.port}` : `no address yet · port ${s.port}`],
    ['Latency', `${num(s.latency)} ms`],
    ['Passphrase', s.has_passphrase ? `yes · AES-${s.keylen * 8}` : 'none'],
  ]);
  const [cls, text] = listen ? firewallLamp(ports) : ['lamp', 'nothing to open as caller'];
  putLamp(3, cls, listen ? 'Firewall: ' + text : text);
  if ($('#srtDlg').open) renderSrtDialog();
}

// The window: a field is only filled while nobody types in it and it holds nothing unsaved.
function setField(box, value) { if (document.activeElement !== box && !box.dataset.bad) box.value = value; }
const formMode = () => $('#setMode').value;
const formPorts = () => $('#setPorts').value;
// Unsaved: what the form shows differs from what is stored, in the fields that decide the ports.
function srtUnsaved() {
  const s = state.srt;
  return formMode() !== s.mode || (formMode() === 'listener' && (formPorts() !== s.listen_ports || Number($('#lisPort').value) !== s.listen_port));
}
function renderSrtDialog() {
  const s = state.srt, rows = tileRows();
  setField($('#setMode'), s.mode); setField($('#setPorts'), s.listen_ports);
  setField($('#defHost'), s.host); setField($('#defPort'), s.port); setField($('#defLatency'), s.latency); setField($('#defKeyLen'), String(s.keylen));
  setField($('#lisPort'), s.listen_port); setField($('#lisLatency'), s.latency);
  for (const p of [$('#defPass'), $('#lisPass')]) p.placeholder = s.has_passphrase ? 'stored (leave empty to keep)' : 'empty = none';
  const sel = $('#lisIP'), opts = [['', 'All addresses of this PC'], ...(s.local_ips || []).map(a => [a.ip, `${a.ip} · ${a.adapter}`])];
  if (s.listen_ip && !opts.some(o => o[0] === s.listen_ip)) opts.push([s.listen_ip, `${s.listen_ip} · not found on this PC`]);
  const key = JSON.stringify(opts);
  if (sel.dataset.key !== key) { sel.innerHTML = ''; for (const [v, t] of opts) sel.appendChild(new Option(t, v)); sel.dataset.key = key; }
  setField(sel, s.listen_ip);

  // what the form shows decides the parts, so a new mode can be looked at before Save
  const listen = formMode() === 'listener', mux = formPorts() === 'mux', first = Number($('#lisPort').value) || s.listen_port;
  $('#callerPart').hidden = listen; $('#listenPart').hidden = !listen;
  $('#lisPortLabel').textContent = mux ? 'UDP port (all tiles)' : 'First UDP port (Receive 1)';
  $('#setHelp').textContent = !listen
    ? 'Every tile calls the listener above; its stream ID tells SRT Bridge which signal it is. "Use default" in a tile and "Apply defaults to all tiles" take address, port, latency and passphrase over. The key length must match the listener when it insists on one.'
    : mux ? `All five tiles wait on UDP ${first}. Every tile needs its own stream ID (tile settings): the caller's stream ID chooses the tile, an unknown one is turned away. One caller per tile. A new mode or port reconnects every tile; the firewall rule and the port forwarding must cover this port.`
    : `Receive 1 to 4 wait on UDP ${first}–${first + 3}, Return to Sender on ${first + 4}, one port each. No stream ID needed: whoever calls a port reaches that tile. One caller per tile. A new mode or port reconnects every tile; the firewall rule and the port forwarding must cover all these ports.`;

  // what each caller enters, from the saved setup
  const saved = s.mode === 'listener', host = s.active_public || 'public address';
  const noId = saved && isMux() ? '▲ missing' : '<span class="dim">any</span>';
  $('#portTable').innerHTML = `<div class="th">Tile</div><div class="th">${saved ? 'Caller calls' : 'Calls'}</div><div class="th">Stream ID</div><div class="th">Passphrase</div>`
    + rows.map(r => `<div>${esc(r.name)} <span class="dim">${r.kind}</span></div><div><code>${esc(saved ? host : (r.host || '–'))}:${r.port}</code></div><div>${r.id ? esc(r.id) : (saved ? noId : '–')}</div><div>${r.pass ? '🔒 yes' : 'none'}</div>`).join('');

  // firewall next to the port and in Internet access: always for the saved ports
  const ports = rows.map(r => r.port), unsaved = srtUnsaved();
  const [cls, text] = !saved ? ['lamp', 'save the listener mode first'] : unsaved ? ['lamp', 'save the new ports first'] : firewallLamp(ports);
  for (const n of ['', '2']) {
    putLamp(n, cls, text);
    const b = $('#fwBtn' + n);
    b.disabled = !saved || unsaved;
    b.textContent = firewall && firewall.rule && !firewall.missing ? 'Set firewall rule again' : 'Set firewall rule';
    b.title = b.disabled ? 'Save the listener mode and ports first; then set the rule for them' : 'Opens the saved UDP ports in the Windows Firewall; Windows asks for confirmation as administrator';
  }

  $('#netCaller').hidden = saved; $('#netListener').hidden = !saved;
  if (!saved) return;
  const range = portsText(ports), count = new Set(ports).size;
  $('#fwHelp').textContent = `Opens UDP ${range} for incoming calls, only for this program ("fastvideo SRT receiver (SRT listener)"). Windows asks for confirmation as administrator. After a new port, set the rule again. Other firewall programs (e.g. GlassWire) must allow fastvideo-receiver.exe themselves.`;
  $('#fwdPort').textContent = 'UDP ' + range;
  $('#fwdHost').textContent = `${s.forward_to || 'its local address'}, ${count > 1 ? 'same ports' : 'same port'} ${range}`;
  $('#fwdHelp').textContent = (count > 1 ? `All ${count} ports are needed, as a range: the port a sender calls says which tile it means.` : 'One port is enough: every tile uses it, the stream ID tells them apart.')
    + ' Give this PC a fixed address in the router (DHCP reservation). Mobile and some fibre connections have no public IPv4 of their own (CGNAT): there use SRT Bridge on a reachable server, with this receiver as caller.';
  setField($('#pubIP'), s.public_ip);
  $('#ipHint').textContent = (s.active_public ? `Active: ${s.active_public}` + (s.public_ip ? ' (saved).' : ' (detected at start).') : s.public_error ? `▲ ${s.public_error}.` : 'Detecting…')
    + ' The sender calls this address. Empty = asked at every program start; after moving to another location: Detect and Save again.';
  renderV6(range, rows);
}

// Step 4 and the IPv6 window: this PC's addresses, the ports, the example with the real port.
function renderV6(range, rows) {
  const st = v6Stable(), list = v6List(), firstPort = rows[0].port, id = rows[0].id || 'recv1';
  const box = $('#v6Addr');
  box.textContent = st ? st.ip : list.length ? `${list[0].ip} · temporary, changes about daily` : 'None: this PC has no public IPv6 address';
  box.className = 'v6Addr' + (list.length ? '' : ' none');
  $('#v6Hint').textContent = st
    ? `Callers with IPv6 enter host ${st.ip} (without brackets), port ${range}. In the router: let UDP ${range} in to this PC (IPv6 firewall or port opening), no forwarding. The caller needs IPv6 too.`
    : list.length ? 'Only temporary IPv6 addresses: they change about daily and are not fit for callers. Usually the router or Windows hands out a stable one as well; see IPv6 help.'
    : 'The provider or the router does not hand out IPv6 here. Callers use the IPv4 address above (step 3).';
  $('#v6ExPort').textContent = firstPort;
  $('#v6ExUrl').textContent = `srt://[2001:db8:85a3::8a2e:370:7334]:${firstPort}`;
  for (const p of document.querySelectorAll('.v6Ports')) p.textContent = range;
  $('#v6DlgUrl').textContent = `srt://[2001:db8:85a3::8a2e:370:7334]:${firstPort}?streamid=${id}`;
  $('#v6Mine').innerHTML = list.length
    ? list.map(a => `<div><b>${esc(a.ip)}</b> <span class="dim">· ${esc(a.adapter)} · ${a.temporary ? 'temporary, changes about daily: not for callers' : 'stable: give this one to callers'}</span></div>`).join('')
    : '<div>No public IPv6 address. The provider or the router does not hand out IPv6 here (or it is switched off in the router). Only local addresses (fe80::) exist, which are not reachable from outside.</div>';
}
$('#v6Help').onclick = () => { $('#v6Dlg').showModal(); };
$('#v6Close').onclick = () => $('#v6Dlg').close();

// Messages next to a card title: nothing moves; they go after 2 s, errors after 8 s.
const noteTimers = {};
function cardSay(id, text, bad) {
  const m = $('#' + id);
  clearTimeout(noteTimers[id]);
  m.textContent = text; m.className = 'titleNote' + (bad ? ' err' : '');
  noteTimers[id] = setTimeout(() => { m.textContent = ''; }, bad ? 8000 : 2000);
}
const runningCount = () => state.tiles.filter(t => t.config.on).length + state.recv.filter(r => r.on).length;

// Typed but not saved: the field keeps it until Save.
for (const box of document.querySelectorAll('#setForm input, #setForm select')) {
  box.addEventListener('input', () => { box.dataset.bad = '1'; renderSrtDialog(); });
}
$('#setForm').onsubmit = async ev => {
  ev.preventDefault();
  const s = state.srt, mode = formMode(), listen = mode === 'listener';
  const pass = listen ? $('#lisPass') : $('#defPass');
  const body = {
    mode, host: $('#defHost').value.trim(), port: Number($('#defPort').value), keylen: Number($('#defKeyLen').value),
    latency: Number((listen ? $('#lisLatency') : $('#defLatency')).value),
    listen_port: Number($('#lisPort').value), listen_ip: $('#lisIP').value, listen_ports: formPorts(),
    passphrase: pass.value, keep_passphrase: pass.value === '',
  };
  const n = runningCount();
  const restart = mode !== s.mode || (listen && (body.listen_ports !== s.listen_ports || body.listen_port !== s.listen_port || body.listen_ip !== s.listen_ip))
    || (!listen && (body.host !== s.host || body.port !== s.port));
  if (n && restart && !confirm(`${n} running tile(s) reconnect. Save now?`)) return;
  const oldPorts = portsText(tileRows().map(r => r.port));
  try {
    const r = await api('PUT', '/api/srt', body);
    for (const b of document.querySelectorAll('#setForm input, #setForm select')) b.dataset.bad = '';
    $('#defPass').value = $('#lisPass').value = '';
    await refresh();
    const now = portsText(tileRows().map(r => r.port));
    cardSay('setNote', r && r.note ? r.note : isListener() && now !== oldPorts ? `saved · now set the firewall rule for UDP ${now}` : 'saved');
  } catch (e) { cardSay('setNote', e.message, true); await refresh(); }
  loadFirewall();
};
$('#srtOpen').onclick = () => {
  for (const b of document.querySelectorAll('#setForm input, #setForm select')) b.dataset.bad = '';
  $('#defPass').value = $('#lisPass').value = '';
  $('#srtDlg').showModal(); renderSrtDialog(); loadFirewall();
};
$('#srtClose').onclick = $('#srtDone').onclick = () => $('#srtDlg').close();

async function applyDefaults(say) {
  const s = state.srt, listen = s.mode === 'listener';
  const what = isMux() ? `shared port ${s.listen_port} (stream IDs stay)` : listen ? `listener ports ${s.listen_port}–${s.listen_port + 4}` : `address ${s.host || '(none)'}:${s.port}`;
  const n = runningCount();
  if (!confirm(`Give all five tiles the defaults?\n\n${what}, latency ${s.latency} ms, ${s.has_passphrase ? 'the default passphrase' : 'no passphrase'}.\nNames, stream IDs, inputs and outputs stay.` + (n ? `\n${n} running tile(s) reconnect.` : ''))) return;
  try { await api('POST', '/api/srt/apply-defaults', {}); say('Defaults given to all tiles.'); }
  catch (e) { say(e.message, true); }
  await refresh();
  loadFirewall();
}
$('#srtApply').onclick = () => applyDefaults((t, bad) => cardSay('setNote', t, bad));

async function setFirewall(note) {
  for (const n of ['', '2']) $('#fwBtn' + n).disabled = true;
  cardSay(note, 'confirm in the Windows window');
  try { await api('POST', '/api/firewall', {}); cardSay(note, 'firewall rule written'); }
  catch (e) { cardSay(note, e.message, true); }
  finally { await loadFirewall(); renderSrtDialog(); }
}
$('#fwBtn').onclick = () => setFirewall('netNote');
$('#fwBtn2').onclick = () => setFirewall('setNote');
$('#pubDetect').onclick = async ev => {
  ev.target.disabled = true;
  cardSay('netNote', 'asking the internet…');
  try { const r = await api('POST', '/api/public-ip/detect', {}); $('#pubIP').value = r.detected; $('#pubIP').dataset.bad = '1'; cardSay('netNote', `found ${r.detected} (${r.method}) · Save keeps it`); }
  catch (e) { cardSay('netNote', e.message, true); }
  finally { ev.target.disabled = false; refresh(); }
};
$('#pubSave').onclick = async () => {
  const ip = $('#pubIP').value.trim();
  try { await api('PUT', '/api/public-ip', { ip }); $('#pubIP').dataset.bad = ''; cardSay('netNote', ip ? `${ip} saved` : 'automatic: asked at every start'); }
  catch (e) { cardSay('netNote', e.message, true); }
  refresh();
};
$('#pubIP').onkeydown = ev => { if (ev.key === 'Enter') $('#pubSave').click(); };
$('#pubIP').oninput = () => { $('#pubIP').dataset.bad = '1'; }; // typed but not saved: the field keeps it

// ---- productions ----
// The list holds everything in the folder «productions» of this program. ● = the loaded one: "Save" stores into it.
// "Import" and "Save as" open the file windows of Windows (filedialog_windows.go).
let prodShown = '';
function renderProductions() {
  const p = state.production, list = $('#prodList');
  const key = JSON.stringify([p.list, p.current]);
  if (list.dataset.key !== key) { // rebuilt only when something changes, so a selection stays
    const chosen = p.current !== prodShown ? p.current : list.value;
    list.innerHTML = '';
    for (const n of p.list) list.appendChild(new Option((n === p.current ? '● ' : '○ ') + n, n));
    list.value = p.list.includes(chosen) ? chosen : p.current;
    list.dataset.key = key;
    prodShown = p.current;
  }
  const m = $('#prodMsg');
  if (!sayTimer.has(m)) {
    m.textContent = p.current ? `${p.current} · ${p.changed ? 'changed' : 'saved'}` : 'no production loaded';
    m.title = m.textContent;
    m.className = 'gNote' + (p.current && p.changed ? ' wait' : ' calm');
  }
  $('#prodLoad').disabled = $('#prodDelete').disabled = !list.value;
}
const activeStreams = () => state.tiles.filter(t => t.config.on).length + state.recv.filter(r => r.on).length;
async function prodDo(action, done) {
  try { const r = await action(); const text = typeof done === 'function' ? done(r) : done; if (text) say($('#prodMsg'), text); }
  catch (e) { say($('#prodMsg'), e.message, true); }
  await refresh();
}
$('#prodSave').onclick = () => {
  const name = state.production.current;
  if (!name) { say($('#prodMsg'), 'no production loaded: use New first', true); return; }
  prodDo(() => api('PUT', `/api/productions/${encodeURIComponent(name)}`, {}), '✓ saved');
};
// New: only a name, the production goes into the list. "Save as" is for files in other places.
floatWindow($('#newDlg'), $('#prodNew'), () => { $('#newName').value = ''; setTimeout(() => $('#newName').focus()); });
$('#newForm').onsubmit = async ev => {
  ev.preventDefault();
  const name = $('#newName').value.trim();
  if (!name) { say($('#newNote'), 'enter a name', true); return; }
  if (state.production.list.some(n => n.toLowerCase() === name.toLowerCase())) { say($('#newNote'), 'this name exists already', true); return; }
  try { await api('PUT', `/api/productions/${encodeURIComponent(name)}`, {}); }
  catch (e) { say($('#newNote'), e.message, true); return; }
  $('#newDlg').close();
  say($('#prodMsg'), '✓ created');
  refresh();
};
$('#prodSaveAs').onclick = () => prodDo(() => api('POST', '/api/save-production-as', {}), r => !r.path ? '' : r.listed ? '✓ saved' : `✓ written to ${r.path}`);
$('#prodImport').onclick = () => prodDo(() => api('POST', '/api/import-production', {}), r => !r.path ? '' : r.name ? `✓ "${r.name}" imported, not loaded yet` : 'not imported');
$('#prodLoad').onclick = () => {
  const name = $('#prodList').value;
  if (!name) return;
  const warn = [];
  if (activeStreams()) warn.push(`${activeStreams()} stream(s) are active and will be STOPPED.`);
  if (state.production.changed) warn.push(`The changes since "${state.production.current}" was saved are lost.`);
  if (!state.production.current) warn.push('The current setup is not stored as a production and will be replaced.');
  if (warn.length && !confirm(`Load "${name}"?\n\n${warn.join('\n')}`)) return;
  prodDo(() => api('POST', `/api/productions/${encodeURIComponent(name)}/load`, {}), '✓ loaded, all streams are stopped');
};
$('#prodList').ondblclick = () => $('#prodLoad').click();
$('#prodList').onchange = () => { $('#prodLoad').disabled = $('#prodDelete').disabled = !$('#prodList').value; };
$('#prodDelete').onclick = () => {
  const name = $('#prodList').value;
  if (name) sure($('#prodDelete'), () => {
    if ($('#prodList').value !== name && $('#prodList').value) return; // another one was marked in between
    prodDo(() => api('DELETE', `/api/productions/${encodeURIComponent(name)}`, {}), '✓ deleted');
  });
};

floatWindow($('#encDlg'), $('#encShow'), () => {});

// ---- help window (text in help.html, loaded when first opened) ----
let helpLoaded = false;
$('#helpOpen').onclick = async () => {
  const dlg = $('#helpDlg'), body = $('#helpBody');
  dlg.showModal();
  if (helpLoaded) return;
  try {
    const r = await fetch('help.html');
    if (!r.ok) throw new Error(r.statusText);
    body.innerHTML = await r.text();
    for (const b of body.querySelectorAll('[data-help]')) b.onclick = () => $('#' + b.dataset.help).scrollIntoView();
    body.scrollTop = 0;
    helpLoaded = true;
  } catch (e) { body.textContent = 'The help text could not be loaded: ' + e.message; }
};
$('#helpClose').onclick = () => $('#helpDlg').close();

// Date and time under the version, as in the other programs.
function tickClock() {
  const now = new Date();
  $('#clock').textContent = now.toLocaleDateString('de-CH', { day: '2-digit', month: '2-digit', year: 'numeric' }) + '  ' + now.toLocaleTimeString('de-CH');
}
tickClock();
setInterval(tickClock, 500);
buildRecvTiles();
buildTiles();
// ?settings=1..4 opens a receiver's settings, ?settings=send the send tile's (for the help pictures).
refresh().then(() => {
  loadFirewall();
  const q = new URLSearchParams(location.search).get('settings'), n = Number(q);
  if (state && q === 'send') openDialog(false, 0);
  else if (state && n >= 1 && n <= 4) openDialog(true, n - 1);
});
setInterval(refresh, 1000);
pollPreviews();

// Short text of the key picture setting for the Codec fact.
// "On request" needs a receiver that asks (fastvideo receiver, also through SRT Bridge). vMix and OBS never do: after lost
// data their picture stays broken. A fastvideo receiver asks as soon as it is connected, so 10 s are plenty.
function keyWarning(c, s, live) {
  if (!live || s.key_asked || ['key1', 'key2', 'refresh'].includes(c.keyframes) || Date.now() / 1000 - s.since < 10) return '';
  return '▲ No receiver asks for key pictures: for vMix or OBS choose "Key picture every 2 s"';
}
function keyframesText(k) {
  return ({ key1: 'key 1 s', key2: 'key 2 s', refresh: 'intra refresh' })[k] || 'key on request';
}
