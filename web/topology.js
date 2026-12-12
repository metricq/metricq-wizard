// Topology graph: the data flow between MetricQ clients as a layered graph,
// sources on the left, transformers in between, databases and other
// consumers on the right. Edge widths show the number of metrics or the
// values per second; a click on a client opens its page.
(() => {
  if (window.metricqTopologyScan) { window.metricqTopologyScan(document); return; }
  const NS = 'http://www.w3.org/2000/svg';
  const NODE_W = 220, NODE_H = 26, ROW_GAP = 8, COL_GAP = 170, SUB_GAP = 14, MIN_ROWS = 16;
  const el = (name, attrs = {}) => {
    const element = document.createElementNS(NS, name);
    Object.entries(attrs).forEach(([key, value]) => element.setAttribute(key, value));
    return element;
  };
  const number = new Intl.NumberFormat();
  const compact = new Intl.NumberFormat(undefined, {notation: 'compact', maximumFractionDigits: 1});
  const rateText = hz => hz <= 0 ? '0/s' : hz < 1 ? `${Number(hz.toPrecision(2))}/s` : `${compact.format(hz)}/s`;
  const measureText = (measure, value) => measure === 'rate' ? rateText(value) : `${number.format(value)} metric${value === 1 ? '' : 's'}`;
  const shorten = (text, max = 30) => text.length > max ? `${text.slice(0, max - 1)}…` : text;

  function kindOf(token, hasIn, hasOut) {
    if (token.startsWith('db-')) return 'db';
    if (hasIn && hasOut) return 'transformer';
    if (hasOut) return 'source';
    return 'sink';
  }

  // Layers: the longest path from a client without inputs; consumers that
  // forward nothing go to the last layer so all of them line up on the right.
  function layout(nodes, edges, aspect) {
    const out = new Map(), inc = new Map();
    nodes.forEach(n => { out.set(n.token, []); inc.set(n.token, []); });
    edges.forEach(e => { out.get(e.source)?.push(e.consumer); inc.get(e.consumer)?.push(e.source); });
    const layer = new Map(nodes.map(n => [n.token, 0]));
    for (let pass = 0; pass < nodes.length; pass++) {
      let changed = false;
      edges.forEach(e => {
        if (e.source === e.consumer) return;
        const next = layer.get(e.source) + 1;
        if (next > layer.get(e.consumer) && next < nodes.length) { layer.set(e.consumer, next); changed = true; }
      });
      if (!changed) break;
    }
    nodes.forEach(n => { n.kind = kindOf(n.token, inc.get(n.token).length > 0, out.get(n.token).length > 0); });
    const last = Math.max(1, ...nodes.filter(n => n.kind !== 'db' && n.kind !== 'sink').map(n => layer.get(n.token) + 1));
    nodes.forEach(n => { if (n.kind === 'db' || n.kind === 'sink') layer.set(n.token, last); });
    const columns = [];
    nodes.forEach(n => { const l = layer.get(n.token); (columns[l] ||= []).push(n); });
    const filled = columns.filter(Boolean);
    // order: by weight first, then a few barycenter sweeps against crossings
    filled.forEach(col => col.sort((a, b) => b.weight - a.weight || a.token.localeCompare(b.token)));
    const position = new Map();
    const index = () => filled.forEach(col => col.forEach((n, i) => position.set(n.token, i / Math.max(1, col.length - 1))));
    index();
    for (let sweep = 0; sweep < 6; sweep++) {
      const order = sweep % 2 ? [...filled].reverse() : filled;
      order.forEach(col => {
        const center = n => {
          const neighbours = [...out.get(n.token), ...inc.get(n.token)].filter(t => position.has(t) && t !== n.token);
          return neighbours.length ? neighbours.reduce((s, t) => s + position.get(t), 0) / neighbours.length : position.get(n.token);
        };
        const centers = new Map(col.map(n => [n.token, center(n)]));
        col.sort((a, b) => centers.get(a.token) - centers.get(b.token) || b.weight - a.weight);
      });
      index();
    }
    // A long column (hundreds of sources) wraps into sub-columns so the
    // graph keeps roughly the shape of the canvas instead of a tall strip.
    const longest = Math.max(...filled.map(col => col.length));
    const cellW = NODE_W + SUB_GAP, cellH = NODE_H + ROW_GAP;
    const rows = Math.max(MIN_ROWS, Math.min(longest, Math.ceil(Math.sqrt(longest * cellW / cellH * aspect))));
    let x = 0;
    filled.forEach(col => {
      const subs = Math.ceil(col.length / rows), height = Math.min(rows, col.length);
      const offset = (Math.min(rows, longest) - height) * cellH / 2;
      const right = x + subs * cellW - SUB_GAP;
      // edges leave at the right of the whole block and enter at its left,
      // instead of crossing the neighbouring sub-columns
      col.forEach((n, i) => { n.x = x + Math.floor(i / rows) * cellW; n.y = offset + (i % rows) * cellH; n.outX = right; n.inX = x; });
      x = right + COL_GAP;
    });
    return {width: x - COL_GAP, height: Math.min(rows, longest) * cellH - ROW_GAP, columns: filled.length};
  }

  function init(container) {
    if (container.dataset.ready) return;
    container.dataset.ready = 'true';
    let graph;
    try {
      graph = JSON.parse(container.dataset.topology);
    } catch (error) {
      container.querySelector('.topology-canvas').textContent = 'The topology could not be decoded.';
      console.error('MetricQ topology:', error);
      return;
    }
    const edges = graph.edges || [];
    const byToken = new Map((graph.nodes || []).map(n => [n.token, {...n, weight: 0}]));
    edges.forEach(e => {
      [e.source, e.consumer].forEach(t => { if (!byToken.has(t)) byToken.set(t, {token: t, declared: 0, rate: 0, known: false, weight: 0}); });
      byToken.get(e.source).weight += e.count;
      byToken.get(e.consumer).weight += e.count;
    });
    const nodes = [...byToken.values()];
    const canvas = container.querySelector('.topology-canvas');
    const size = layout(nodes, edges, (canvas.clientHeight || 600) / (canvas.clientWidth || 1200));
    const status = container.querySelector('.topology-status');
    const tooltip = document.createElement('div');
    tooltip.className = 'topology-tooltip';
    tooltip.hidden = true;

    const svg = el('svg', {class: 'topology-svg'});
    const view = el('g'), edgeLayer = el('g', {class: 'topology-edges'}), nodeLayer = el('g', {class: 'topology-nodes'});
    view.append(edgeLayer, nodeLayer);
    svg.append(view);
    canvas.replaceChildren(svg, tooltip);

    // edges, widest first so thin ones stay visible on top
    const edgeEls = edges.map(e => {
      const a = byToken.get(e.source), b = byToken.get(e.consumer);
      const x1 = a.outX, y1 = a.y + NODE_H / 2, x2 = b.inX, y2 = b.y + NODE_H / 2;
      const bend = Math.max(60, Math.abs(x2 - x1) / 2);
      const d = x2 > x1
        ? `M ${x1} ${y1} C ${x1 + bend} ${y1} ${x2 - bend} ${y2} ${x2} ${y2}`
        : `M ${x1} ${y1} C ${x1 + 160} ${y1 + 80} ${x2 - 160} ${y2 + 80} ${x2} ${y2}`; // backwards: loop below
      const path = el('path', {d, class: `topology-edge kind-${a.kind}`});
      path.__edge = e;
      return path;
    });

    const nodeEls = nodes.map(n => {
      const group = el(n.known ? 'a' : 'g', {class: `topology-node kind-${n.kind}${n.known ? '' : ' unknown'}`, transform: `translate(${n.x} ${n.y})`});
      if (n.known) group.setAttribute('href', `/clients/${encodeURIComponent(n.token)}`);
      group.setAttribute('aria-label', n.known ? `${n.token}, open client` : `${n.token}, anonymous consumer`);
      const box = el('rect', {width: NODE_W, height: NODE_H, rx: 5});
      const bar = el('rect', {class: 'kind-bar', width: 5, height: NODE_H, rx: 2});
      const label = el('text', {x: 12, y: NODE_H / 2, 'dominant-baseline': 'central'});
      label.textContent = shorten(n.token);
      const value = el('text', {class: 'node-value', x: NODE_W - 8, y: NODE_H / 2, 'dominant-baseline': 'central', 'text-anchor': 'end'});
      group.append(box, bar, label, value);
      group.__node = n;
      n.el = group;
      n.valueEl = value;
      return group;
    });
    nodeLayer.append(...nodeEls);

    // --- measure ---
    let measure = 'count';
    const valueOf = e => measure === 'rate' ? e.rate : e.count;
    const sums = n => {
      const ins = edges.filter(e => e.consumer === n.token), outs = edges.filter(e => e.source === n.token);
      return {ins, outs, inValue: ins.reduce((s, e) => s + valueOf(e), 0), outValue: outs.reduce((s, e) => s + valueOf(e), 0)};
    };
    function applyMeasure() {
      const max = Math.max(...edges.map(valueOf), Number.MIN_VALUE);
      edgeEls.forEach(p => p.setAttribute('stroke-width', (1.2 + 15 * Math.sqrt(valueOf(p.__edge) / max)).toFixed(2)));
      edgeLayer.replaceChildren(...[...edgeEls].sort((a, b) => valueOf(b.__edge) - valueOf(a.__edge)));
      nodes.forEach(n => {
        const s = sums(n);
        const v = s.outs.length ? s.outValue : s.inValue;
        n.valueEl.textContent = measure === 'rate' ? rateText(v) : compact.format(v);
      });
      const unrated = edges.reduce((s, e) => s + (e.unrated || 0), 0);
      status.textContent = measure === 'rate' && unrated ? `${number.format(unrated)} bound metrics have no rate in their metadata and count as 0/s.` : '';
    }
    container.querySelectorAll('input[name="topology-measure"]').forEach(input => input.addEventListener('change', () => {
      if (input.checked) { measure = input.value; applyMeasure(); }
    }));
    applyMeasure();

    // --- view: wheel scrolls, ctrl+wheel zooms, drag pans ---
    let scale = 1, tx = 0, ty = 0;
    const apply = () => {
      view.setAttribute('transform', `translate(${tx} ${ty}) scale(${scale})`);
      svg.classList.toggle('far', scale < 0.5);
    };
    const zoomAt = (factor, cx, cy) => {
      const next = Math.min(3, Math.max(0.05, scale * factor));
      tx = cx - (cx - tx) * next / scale;
      ty = cy - (cy - ty) * next / scale;
      scale = next;
      apply();
    };
    const fit = (all) => {
      const w = canvas.clientWidth, h = canvas.clientHeight, pad = 24;
      scale = Math.min(1.2, (w - 2 * pad) / size.width);
      if (all) scale = Math.min(scale, (h - 2 * pad) / size.height);
      tx = (w - size.width * scale) / 2;
      ty = all ? (h - size.height * scale) / 2 : pad;
      apply();
    };
    svg.addEventListener('wheel', event => {
      event.preventDefault();
      const r = svg.getBoundingClientRect();
      if (event.ctrlKey || event.metaKey) zoomAt(Math.exp(-event.deltaY / 300), event.clientX - r.left, event.clientY - r.top);
      else { tx -= event.shiftKey ? event.deltaY : event.deltaX; ty -= event.shiftKey ? 0 : event.deltaY; apply(); }
    }, {passive: false});
    let drag = null, moved = false;
    svg.addEventListener('pointerdown', event => {
      if (event.button !== 0) return;
      drag = {x: event.clientX, y: event.clientY, tx, ty};
      moved = false;
    });
    window.addEventListener('pointermove', event => {
      if (!drag) return;
      const dx = event.clientX - drag.x, dy = event.clientY - drag.y;
      if (!moved && Math.hypot(dx, dy) < 4) return;
      if (!moved) svg.classList.add('dragging');
      moved = true;
      tx = drag.tx + dx; ty = drag.ty + dy;
      apply();
    });
    window.addEventListener('pointerup', () => { drag = null; svg.classList.remove('dragging'); });
    // a drag that ends on a client must not open it
    svg.addEventListener('click', event => { if (moved) { event.preventDefault(); event.stopPropagation(); moved = false; } }, true);
    container.querySelectorAll('[data-zoom]').forEach(button => button.addEventListener('click', () => {
      const w = canvas.clientWidth / 2, h = canvas.clientHeight / 2;
      if (button.dataset.zoom === 'in') zoomAt(1.3, w, h);
      else if (button.dataset.zoom === 'out') zoomAt(1 / 1.3, w, h);
      else fit(true);
    }));

    // --- hover: highlight a client's connections ---
    const show = (event, html) => {
      tooltip.innerHTML = html;
      tooltip.hidden = false;
      const r = canvas.getBoundingClientRect();
      const x = Math.min(event.clientX - r.left + 14, r.width - tooltip.offsetWidth - 8);
      tooltip.style.left = `${Math.max(8, x)}px`;
      tooltip.style.top = `${event.clientY - r.top + 14}px`;
    };
    const esc = text => String(text).replace(/[&<>"]/g, c => ({'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;'}[c]));
    const kindName = {source: 'source', transformer: 'transformer', db: 'database', sink: 'consumer'};
    const focus = token => {
      svg.classList.toggle('focused', !!token);
      const related = new Set([token]);
      edgeEls.forEach(p => {
        const on = token && (p.__edge.source === token || p.__edge.consumer === token);
        p.classList.toggle('on', !!on);
        if (on) { related.add(p.__edge.source); related.add(p.__edge.consumer); }
      });
      nodes.forEach(n => n.el.classList.toggle('on', !!token && related.has(n.token)));
    };
    nodeEls.forEach(group => {
      const n = group.__node;
      group.addEventListener('pointerenter', event => {
        focus(n.token);
        const s = sums(n);
        const lines = [`<b>${esc(n.token)}</b> <span>${kindName[n.kind]}</span>`];
        if (n.declared) lines.push(`declares ${number.format(n.declared)} metrics · ${rateText(n.rate)}`);
        if (s.ins.length) lines.push(`receives ${measureText(measure, s.inValue)} from ${s.ins.length} client${s.ins.length === 1 ? '' : 's'}`);
        if (s.outs.length) lines.push(`sends ${measureText(measure, s.outValue)} to ${s.outs.length} client${s.outs.length === 1 ? '' : 's'}`);
        lines.push(n.known ? '<em>click to open the client</em>' : '<em>anonymous consumer, no client page</em>');
        show(event, lines.join('<br>'));
      });
      group.addEventListener('pointermove', event => { if (!tooltip.hidden) show(event, tooltip.innerHTML); });
      group.addEventListener('pointerleave', () => { focus(null); tooltip.hidden = true; });
      group.addEventListener('focus', () => focus(n.token));
      group.addEventListener('blur', () => focus(null));
    });
    edgeEls.forEach(path => {
      const e = path.__edge;
      path.addEventListener('pointerenter', event => {
        path.classList.add('hover');
        const rate = `${rateText(e.rate)}${e.unrated ? ` (${number.format(e.unrated)} without rate)` : ''}`;
        show(event, `<b>${esc(e.source)}</b> → <b>${esc(e.consumer)}</b><br>${number.format(e.count)} metrics · ${rate}`);
      });
      path.addEventListener('pointermove', event => { if (!tooltip.hidden) show(event, tooltip.innerHTML); });
      path.addEventListener('pointerleave', () => { path.classList.remove('hover'); tooltip.hidden = true; });
    });

    // --- search: mark matches, Enter centres the first one ---
    const search = container.querySelector('.topology-search');
    search?.addEventListener('input', () => {
      const words = search.value.toLowerCase().split(/\s+/).filter(Boolean);
      svg.classList.toggle('searching', words.length > 0);
      nodes.forEach(n => n.el.classList.toggle('match', words.length > 0 && words.every(w => n.token.toLowerCase().includes(w))));
    });
    search?.addEventListener('keydown', event => {
      if (event.key !== 'Enter') return;
      event.preventDefault();
      const hit = nodes.find(n => n.el.classList.contains('match'));
      if (!hit) return;
      scale = Math.max(scale, 1);
      tx = canvas.clientWidth / 2 - (hit.x + NODE_W / 2) * scale;
      ty = canvas.clientHeight / 2 - (hit.y + NODE_H / 2) * scale;
      apply();
    });

    fit(true);
  }

  const scan = scope => {
    if (scope?.matches?.('.topology')) init(scope);
    scope?.querySelectorAll?.('.topology').forEach(init);
  };
  window.metricqTopologyScan = scan;
  document.addEventListener('DOMContentLoaded', () => scan(document));
  document.addEventListener('htmx:afterSwap', event => scan(event.detail.target));
  scan(document);
})();
