package main

const galleryHTML = `<!doctype html>
<html lang="es">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Whats-GoCLI · Galería</title>
<style>
:root{--bg:#14121c;--panel:#1d1a2b;--line:#2f2a45;--text:#ece8fa;--dim:#9a93b8;--acc:#a78bfa;--acc2:#7c5cf0;color-scheme:dark}
*{box-sizing:border-box}
html,body{margin:0;background:var(--bg);color:var(--text);font:15px/1.4 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
header{position:sticky;top:0;z-index:5;background:rgba(20,18,28,.92);backdrop-filter:blur(8px);border-bottom:1px solid var(--line);padding:12px 18px}
.top{display:flex;align-items:baseline;gap:12px;flex-wrap:wrap}
h1{margin:0;font-size:20px;color:var(--acc)}
#count,#pend{color:var(--dim);font-size:13px}
.bar{display:flex;align-items:center;gap:10px;margin-top:10px;flex-wrap:wrap}
.bar label{color:var(--dim);font-size:14px;display:flex;align-items:center;gap:6px;cursor:pointer}
button,.btn{font:inherit;color:var(--text);background:var(--panel);border:1px solid var(--line);border-radius:8px;padding:6px 12px;cursor:pointer;text-decoration:none;display:inline-block}
button:hover,.btn:hover{border-color:var(--acc)}
button.primary{background:var(--acc2);border-color:var(--acc2);color:#fff}
button:disabled{opacity:.45;cursor:default}
main{padding:6px 18px 40px}
h2.day{font-size:13px;font-weight:600;color:var(--dim);text-transform:capitalize;margin:22px 0 10px}
.row{display:grid;grid-template-columns:repeat(auto-fill,minmax(190px,1fr));gap:10px}
.cell{position:relative;aspect-ratio:1;border-radius:10px;overflow:hidden;background:var(--panel);border:2px solid transparent}
.cell img{width:100%;height:100%;object-fit:cover;display:block;cursor:zoom-in}
.cell.on{border-color:var(--acc)}
.cell.on img{opacity:.8}
.ck{position:absolute;top:8px;left:8px;width:26px;height:26px;padding:0;border-radius:50%;background:rgba(0,0,0,.45);border:2px solid rgba(255,255,255,.8);color:#fff;font-weight:700;line-height:1}
.cell.on .ck{background:var(--acc2);border-color:var(--acc2)}
.meta{position:absolute;left:0;right:0;bottom:0;padding:18px 8px 6px;font-size:12px;color:#fff;background:linear-gradient(transparent,rgba(0,0,0,.7));white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.badge{position:absolute;top:8px;right:8px;font-size:11px;background:rgba(0,0,0,.6);padding:2px 8px;border-radius:99px;color:var(--dim)}
.empty{color:var(--dim);text-align:center;margin-top:80px}
#lb{position:fixed;inset:0;z-index:20;background:rgba(8,6,14,.96);display:flex;flex-direction:column;align-items:center;justify-content:center}
#lb[hidden]{display:none}
.stage{max-width:94vw;max-height:80vh;display:flex;flex-direction:column;align-items:center;gap:10px}
#lbimg{max-width:94vw;max-height:74vh;object-fit:contain;border-radius:6px}
#lbimg.soft{filter:blur(1px)}
#lbcap{color:var(--dim);font-size:14px;text-align:center;max-width:70ch}
.lbbtn{position:absolute;background:rgba(255,255,255,.08);border:none;font-size:26px;width:46px;height:46px;border-radius:50%;padding:0}
.lbbtn.x{top:16px;right:16px}
.lbbtn.p{left:16px;top:50%}
.lbbtn.n{right:16px;top:50%}
.lbbar{display:flex;gap:10px;margin-top:14px}
</style>
</head>
<body>
<header>
  <div class="top"><h1 id="title">Galería</h1><span id="count"></span><span id="pend"></span></div>
  <div class="bar">
    <label><input type="checkbox" id="stk"> Stickers</label>
    <button id="all" type="button">Seleccionar todas</button>
    <button id="none" type="button">Limpiar</button>
    <button id="zip" type="button" class="primary" disabled>Descargar ZIP (0)</button>
  </div>
</header>
<main id="grid"></main>

<div id="lb" hidden>
  <button class="lbbtn x" id="lbx" type="button" aria-label="Cerrar">✕</button>
  <button class="lbbtn p" id="lbp" type="button" aria-label="Anterior">‹</button>
  <button class="lbbtn n" id="lbn" type="button" aria-label="Siguiente">›</button>
  <div class="stage"><img id="lbimg" alt=""><div id="lbcap"></div></div>
  <div class="lbbar"><a class="btn" id="lbdl">Descargar</a><button type="button" id="lbsel"></button></div>
</div>

<form id="zf" method="POST" hidden><input type="hidden" name="ids" id="zids"></form>

<script>
(function () {
  'use strict';
  var base = location.pathname;
  var chat = new URLSearchParams(location.search).get('c') || '';
  var q = '?c=' + encodeURIComponent(chat);
  var items = [], sel = new Set(), showStk = false, idsSig = null;
  var cells = {}, known = {}, cur = -1, lastIdx = -1, stopped = false, pending = 0;

  function $(id) { return document.getElementById(id); }
  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }
  function imgURL(it, k, extra) {
    return base + 'img' + q + '&id=' + encodeURIComponent(it.id) + '&k=' + k + (extra || '');
  }
  function visible() {
    return items.filter(function (i) { return showStk || i.kind !== 'sticker'; });
  }
  function dayLabel(ts) {
    return new Date(ts * 1000).toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
  }
  function timeLabel(ts) {
    return new Date(ts * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  }
  function who(it) { return it.me ? 'Yo' : (it.who || ''); }

  function paintCell(id) {
    var c = cells[id];
    if (!c) return;
    var on = sel.has(id);
    c.cell.className = 'cell' + (on ? ' on' : '');
    c.ck.textContent = on ? '✓' : '';
  }

  function updateBar() {
    var vis = visible();
    $('count').textContent = vis.length + (vis.length === 1 ? ' imagen' : ' imágenes');
    $('pend').textContent = pending > 0 ? 'Descargando ' + pending + ' en segundo plano…' : '';
    var n = 0;
    vis.forEach(function (i) { if (sel.has(i.id)) n++; });
    var z = $('zip');
    z.textContent = 'Descargar ZIP (' + n + ')';
    z.disabled = n === 0;
  }

  function toggle(id, idx, shift) {
    var vis = visible();
    if (shift && lastIdx >= 0 && lastIdx < vis.length) {
      var a = Math.min(lastIdx, idx), b = Math.max(lastIdx, idx);
      var on = !sel.has(id);
      for (var i = a; i <= b; i++) {
        if (on) sel.add(vis[i].id); else sel.delete(vis[i].id);
        paintCell(vis[i].id);
      }
    } else {
      if (sel.has(id)) sel.delete(id); else sel.add(id);
      paintCell(id);
    }
    lastIdx = idx;
    updateBar();
    if (cur >= 0) paintLB();
  }

  function render() {
    var g = $('grid');
    g.textContent = '';
    cells = {};
    known = {};
    var vis = visible();
    if (!vis.length) {
      g.appendChild(el('p', 'empty', 'No hay imágenes en este chat.'));
      updateBar();
      return;
    }
    var lastDay = '', wrap = null;
    vis.forEach(function (it, idx) {
      var d = dayLabel(it.ts);
      if (d !== lastDay) {
        lastDay = d;
        g.appendChild(el('h2', 'day', d));
        wrap = el('div', 'row');
        g.appendChild(wrap);
      }
      var c = el('div', 'cell' + (sel.has(it.id) ? ' on' : ''));
      var im = el('img');
      im.loading = 'lazy';
      im.alt = '';
      im.src = imgURL(it, 'thumb');
      im.addEventListener('click', function () { openLB(idx); });
      var ck = el('button', 'ck', sel.has(it.id) ? '✓' : '');
      ck.type = 'button';
      ck.setAttribute('aria-label', 'Seleccionar');
      ck.addEventListener('click', function (ev) { ev.stopPropagation(); toggle(it.id, idx, ev.shiftKey); });
      var who_ = who(it);
      c.appendChild(im);
      c.appendChild(ck);
      c.appendChild(el('div', 'meta', timeLabel(it.ts) + (who_ ? ' · ' + who_ : '')));
      var badge = null;
      if (!it.full) {
        badge = el('span', 'badge', it.pend ? 'descargando…' : 'solo miniatura');
        c.appendChild(badge);
      }
      wrap.appendChild(c);
      cells[it.id] = { cell: c, ck: ck, img: im, badge: badge };
      known[it.id] = it.full;
    });
    updateBar();
  }

  // Actualiza sin redibujar todo cuando solo ha cambiado el estado de descarga.
  function patch() {
    items.forEach(function (it) {
      var c = cells[it.id];
      if (!c) return;
      if (it.full && !known[it.id]) {
        known[it.id] = true;
        c.img.src = imgURL(it, 'thumb', '&t=' + Date.now());
        if (c.badge) { c.badge.remove(); c.badge = null; }
      } else if (c.badge && !it.full) {
        c.badge.textContent = it.pend ? 'descargando…' : 'solo miniatura';
      }
    });
  }

  function load() {
    if (stopped) return;
    fetch(base + 'list' + q, { cache: 'no-store' })
      .then(function (r) { if (!r.ok) throw new Error('http ' + r.status); return r.json(); })
      .then(function (d) {
        $('title').textContent = d.name || 'Galería';
        document.title = (d.name || 'Galería') + ' · Whats-GoCLI';
        items = d.items || [];
        pending = d.pending || 0;
        var sig = items.map(function (i) { return i.id; }).join(',');
        if (sig !== idsSig) { idsSig = sig; render(); } else { patch(); updateBar(); }
        setTimeout(load, pending > 0 ? 3000 : 15000);
      })
      .catch(function () {
        stopped = true;
        $('pend').textContent = 'La galería se cerró. Vuelve a abrirla con Ctrl+E en Whats-GoCLI.';
      });
  }

  /* ---------- visor ---------- */
  function paintLB() {
    var vis = visible();
    var it = vis[cur];
    if (!it) return;
    var im = $('lbimg');
    im.className = it.full ? '' : 'soft';
    im.src = it.full ? imgURL(it, 'full') : imgURL(it, 'thumb');
    var cap = new Date(it.ts * 1000).toLocaleString() + (who(it) ? ' · ' + who(it) : '');
    if (it.body) cap += ' — ' + it.body;
    if (!it.full) cap += it.pend ? '  (descargando la imagen completa…)' : '  (la imagen completa ya no está disponible)';
    $('lbcap').textContent = cap;
    var dl = $('lbdl');
    if (it.full) { dl.href = imgURL(it, 'full', '&dl=1'); dl.style.display = ''; } else { dl.removeAttribute('href'); dl.style.display = 'none'; }
    $('lbsel').textContent = sel.has(it.id) ? 'Quitar de la selección' : 'Seleccionar';
  }
  function openLB(i) { cur = i; $('lb').hidden = false; paintLB(); }
  function closeLB() { cur = -1; $('lb').hidden = true; $('lbimg').removeAttribute('src'); }
  function step(d) {
    var n = visible().length;
    if (cur < 0 || !n) return;
    cur = (cur + d + n) % n;
    paintLB();
  }

  $('lbx').addEventListener('click', closeLB);
  $('lbp').addEventListener('click', function () { step(-1); });
  $('lbn').addEventListener('click', function () { step(1); });
  $('lb').addEventListener('click', function (e) { if (e.target === $('lb') || e.target.className === 'stage') closeLB(); });
  $('lbsel').addEventListener('click', function () {
    var it = visible()[cur];
    if (it) toggle(it.id, cur, false);
  });
  document.addEventListener('keydown', function (e) {
    if (cur < 0) return;
    if (e.key === 'Escape') closeLB();
    else if (e.key === 'ArrowLeft') step(-1);
    else if (e.key === 'ArrowRight') step(1);
    else if (e.key === ' ') { e.preventDefault(); $('lbsel').click(); }
  });

  /* ---------- barra ---------- */
  $('stk').addEventListener('change', function () { showStk = this.checked; render(); });
  $('all').addEventListener('click', function () {
    visible().forEach(function (i) { sel.add(i.id); paintCell(i.id); });
    updateBar();
  });
  $('none').addEventListener('click', function () {
    sel.forEach(function (id) { sel.delete(id); paintCell(id); });
    updateBar();
  });
  $('zip').addEventListener('click', function () {
    var ids = visible().filter(function (i) { return sel.has(i.id); }).map(function (i) { return i.id; });
    if (!ids.length) return;
    var f = $('zf');
    f.action = base + 'zip' + q;
    $('zids').value = ids.join(',');
    f.submit();
  });

  load();
})();
</script>
</body>
</html>
`
