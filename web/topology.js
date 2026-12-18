// Topology graph: the data flow between MetricQ clients as a layered graph,
// sources on the left, transformers in between, databases and other
// consumers on the right. Edge widths show the number of metrics or the
// values per second; a click on a client highlights its connections until the
// next click, a double click opens its page.
(() => {
  if (window.metricqTopologyScan) { window.metricqTopologyScan(document); return; }
  const NS = 'http://www.w3.org/2000/svg';
  const NODE_W = 260, NODE_H = 26, ROW_GAP = 8, COL_GAP = 170, SUB_GAP = 14, MIN_ROWS = 16;
  const el = (name, attrs = {}) => {
    const element = document.createElementNS(NS, name);
    Object.entries(attrs).forEach(([key, value]) => element.setAttribute(key, value));
    return element;
  };
  const number = new Intl.NumberFormat();
  const compact = new Intl.NumberFormat(undefined, {notation: 'compact', maximumFractionDigits: 1});
  const small = new Intl.NumberFormat(undefined, {maximumSignificantDigits: 2});
  const rateText = hz => hz <= 0 ? '0/s' : hz < 1 ? `${small.format(hz)}/s` : `${compact.format(hz)}/s`;
  const measureText = (measure, value) => measure === 'rate' ? rateText(value) : `${number.format(value)} metric${value === 1 ? '' : 's'}`;
  const shorten = (text, max = 30) => text.length > max ? `${text.slice(0, max - 1)}…` : text;

  function kindOf(token, hasIn, hasOut) {
    if (token.startsWith('db-')) return 'db';
    if (hasIn && hasOut) return 'transformer';
    if (hasOut) return 'source';
    return 'sink';
  }

  // Columns by kind: sources, transformers (one column, also when one feeds
  // another: their edges arc on the right of the column), then databases and
  // other consumers.
  const COLUMN = {source: 0, transformer: 1, db: 2, sink: 2};
  function layout(nodes, edges, aspect) {
    const out = new Map(), inc = new Map();
    nodes.forEach(n => { out.set(n.token, []); inc.set(n.token, []); });
    edges.forEach(e => { out.get(e.source)?.push(e.consumer); inc.get(e.consumer)?.push(e.source); });
    const layer = new Map(nodes.map(n => [n.token, COLUMN[n.kind] ?? 1]));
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
    // a transformer fed by other transformers follows them directly, so a
    // chain reads from top to bottom; otherwise the order above is kept
    const middle = columns[1];
    if (middle && middle.length > 1) {
      const inColumn = new Set(middle.map(n => n.token));
      const ups = n => inc.get(n.token).filter(t => inColumn.has(t) && t !== n.token);
      const ordered = [], placed = new Set();
      const place = n => {
        if (placed.has(n.token)) return;
        placed.add(n.token);
        ordered.push(n);
        middle.filter(m => !placed.has(m.token) && ups(m).includes(n.token) && ups(m).every(t => placed.has(t))).forEach(place);
      };
      middle.filter(n => ups(n).length === 0).forEach(place);
      middle.forEach(place); // cycles
      middle.splice(0, middle.length, ...ordered);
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
    const allEdges = graph.edges || [];
    const byToken = new Map((graph.nodes || []).map(n => [n.token, {...n, weight: 0}]));
    allEdges.forEach(e => {
      [e.source, e.consumer].forEach(t => { if (!byToken.has(t)) byToken.set(t, {token: t, declared: 0, rate: 0, known: false, weight: 0}); });
      byToken.get(e.source).weight += e.count;
      byToken.get(e.consumer).weight += e.count;
    });
    const allNodes = [...byToken.values()];
    // the kind comes from the whole graph, so a filtered transformer stays one
    const outs = new Map(allNodes.map(n => [n.token, []])), ins = new Map(allNodes.map(n => [n.token, []]));
    allEdges.forEach(e => { outs.get(e.source).push(e.consumer); ins.get(e.consumer).push(e.source); });
    allNodes.forEach(n => { n.kind = kindOf(n.token, ins.get(n.token).length > 0, outs.get(n.token).length > 0); });
    const canvas = container.querySelector('.topology-canvas');
    const status = container.querySelector('.topology-status');
    const tooltip = document.createElement('div');
    tooltip.className = 'topology-tooltip';
    tooltip.hidden = true;

    const svg = el('svg', {class: 'topology-svg'});
    const view = el('g'), edgeLayer = el('g', {class: 'topology-edges'}), nodeLayer = el('g', {class: 'topology-nodes'});
    view.append(edgeLayer, nodeLayer);
    svg.append(view);
    canvas.replaceChildren(svg, tooltip);

    let nodes = [], edges = [], edgeEls = [], size = {width: 1, height: 1}, matched = new Set(), note = '';
    const edgeElement = e => {
      const a = byToken.get(e.source), b = byToken.get(e.consumer);
      const x1 = a.outX, y1 = a.y + NODE_H / 2, x2 = b.inX, y2 = b.y + NODE_H / 2;
      const bend = Math.max(60, Math.abs(x2 - x1) / 2);
      // within a column (transformer to transformer): an arc on its right,
      // wider for clients further apart
      const arc = Math.min(COL_GAP - 20, 40 + Math.abs(y2 - y1) / 4);
      const d = a.outX === b.outX
        ? `M ${x1} ${y1} C ${x1 + arc} ${y1} ${x1 + arc} ${y2} ${x1} ${y2}`
        : x2 > x1
          ? `M ${x1} ${y1} C ${x1 + bend} ${y1} ${x2 - bend} ${y2} ${x2} ${y2}`
          : `M ${x1} ${y1} C ${x1 + 160} ${y1 + 80} ${x2 - 160} ${y2 + 80} ${x2} ${y2}`; // backwards: loop below
      const path = el('path', {d, class: `topology-edge kind-${a.kind}`});
      path.__edge = e;
      bindEdge(path);
      return path;
    };
    const nodeElement = n => {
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
      group.classList.toggle('match', matched.has(n.token));
      n.el = group;
      n.valueEl = value;
      n.labelEl = label;
      bindNode(group);
      return group;
    };
    // (re)draw a part of the graph: layout, elements, current measure, fit
    function draw(subNodes, subEdges) {
      nodes = subNodes;
      edges = subEdges;
      tooltip.hidden = true;
      if (!nodes.length) {
        edgeEls = [];
        edgeLayer.replaceChildren();
        nodeLayer.replaceChildren();
        applyMeasure();
        return;
      }
      size = layout(nodes, edges, (canvas.clientHeight || 600) / (canvas.clientWidth || 1200));
      edgeEls = edges.map(edgeElement);
      nodeLayer.replaceChildren(...nodes.map(nodeElement));
      if (pinned) pin(nodes.some(n => n.token === pinned) ? pinned : null);
      applyMeasure();
      fit(true);
    }

    // --- measure ---
    let measure = container.querySelector('input[name="topology-measure"]:checked')?.value || 'count';
    const valueOf = e => measure === 'rate' ? e.rate : e.count;
    const sums = n => {
      const ins = edges.filter(e => e.consumer === n.token), outs = edges.filter(e => e.source === n.token);
      return {ins, outs, inValue: ins.reduce((s, e) => s + valueOf(e), 0), outValue: outs.reduce((s, e) => s + valueOf(e), 0)};
    };
    // shorten the token so it does not run into the value on the right
    function fitLabel(n) {
      const label = n.labelEl;
      label.textContent = n.token;
      const avail = NODE_W - 12 - 10 - n.valueEl.getComputedTextLength();
      const width = label.getComputedTextLength();
      if (width > avail && width > 0) label.textContent = shorten(n.token, Math.max(6, Math.floor(n.token.length * avail / width)));
    }
    function applyMeasure() {
      const max = Math.max(...edges.map(valueOf), Number.MIN_VALUE);
      edgeEls.forEach(p => p.setAttribute('stroke-width', (1.2 + 15 * Math.sqrt(valueOf(p.__edge) / max)).toFixed(2)));
      edgeLayer.replaceChildren(...[...edgeEls].sort((a, b) => valueOf(b.__edge) - valueOf(a.__edge)));
      nodes.forEach(n => {
        const s = sums(n);
        const v = s.outs.length ? s.outValue : s.inValue;
        n.valueEl.textContent = measure === 'rate' ? rateText(v) : compact.format(v);
        // measured messages: what a sender publishes, what a consumer receives
        const msgs = s.outs.length ? n.sent : n.received;
        if (msgs !== undefined) {
          const tspan = el('tspan', {class: 'node-msgs'});
          tspan.textContent = ` · ${rateText(msgs).replace('/s', '')} msg/s`;
          n.valueEl.append(tspan);
        }
        fitLabel(n);
      });
      const unrated = edges.reduce((s, e) => s + (e.unrated || 0), 0);
      const parts = [note, graph.measured_error];
      if (measure === 'rate' && unrated) parts.push(`${number.format(unrated)} bound metrics have no rate in their metadata and count as 0/s.`);
      status.textContent = parts.filter(Boolean).join(' · ');
    }
    container.querySelectorAll('input[name="topology-measure"]').forEach(input => input.addEventListener('change', () => {
      if (input.checked) { measure = input.value; applyMeasure(); }
    }));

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
    // a click on the background releases a pinned highlight
    svg.addEventListener('click', event => { if (!event.target.closest('.topology-node')) pin(null); });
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
    // a click pins a client's highlight until another click; hovering
    // previews other clients meanwhile
    let pinned = null;
    const pin = token => {
      pinned = token;
      nodes.forEach(n => n.el.classList.toggle('pinned', n.token === token));
      focus(token);
    };
    const focus = token => {
      token = token || (nodes.some(n => n.token === pinned) ? pinned : null);
      svg.classList.toggle('focused', !!token);
      const related = new Set([token]);
      edgeEls.forEach(p => {
        const on = token && (p.__edge.source === token || p.__edge.consumer === token);
        p.classList.toggle('on', !!on);
        if (on) { related.add(p.__edge.source); related.add(p.__edge.consumer); }
      });
      nodes.forEach(n => n.el.classList.toggle('on', !!token && related.has(n.token)));
    };
    function bindNode(group) {
      const n = group.__node;
      group.addEventListener('pointerenter', event => {
        focus(n.token);
        const s = sums(n);
        const lines = [`<b>${esc(n.token)}</b> <span>${kindName[n.kind]}</span>`];
        if (n.declared) lines.push(`declares ${number.format(n.declared)} metrics · ${rateText(n.rate)}`);
        if (s.ins.length) lines.push(`receives ${measureText(measure, s.inValue)} from ${s.ins.length} client${s.ins.length === 1 ? '' : 's'}`);
        if (s.outs.length) lines.push(`sends ${measureText(measure, s.outValue)} to ${s.outs.length} client${s.outs.length === 1 ? '' : 's'}`);
        const measured = [];
        if (n.sent !== undefined) measured.push(`publishes ${rateText(n.sent)}`);
        if (n.received !== undefined) measured.push(`receives ${rateText(n.received)}`);
        if (measured.length) lines.push(`messages measured by RabbitMQ: ${measured.join(' · ')}`);
        lines.push(n.known ? '<em>click to highlight, double-click to open the client</em>' : '<em>anonymous consumer, no client page</em>');
        show(event, lines.join('<br>'));
      });
      group.addEventListener('pointermove', event => { if (!tooltip.hidden) show(event, tooltip.innerHTML); });
      group.addEventListener('pointerleave', () => { focus(null); tooltip.hidden = true; });
      group.addEventListener('focus', () => focus(n.token));
      group.addEventListener('blur', () => focus(null));
      group.addEventListener('click', event => {
        // keyboard (Enter, detail 0) and modified clicks keep the link behaviour
        if (event.detail === 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.button !== 0) return;
        event.preventDefault();
        pin(pinned === n.token ? null : n.token);
      });
      if (n.known) group.addEventListener('dblclick', event => {
        event.preventDefault();
        location.assign(group.getAttribute('href'));
      });
    }
    function bindEdge(path) {
      const e = path.__edge;
      path.addEventListener('pointerenter', event => {
        path.classList.add('hover');
        const rate = `${rateText(e.rate)}${e.unrated ? ` (${number.format(e.unrated)} without rate)` : ''}`;
        show(event, `<b>${esc(e.source)}</b> → <b>${esc(e.consumer)}</b><br>${number.format(e.count)} metrics · ${rate}`);
      });
      path.addEventListener('pointermove', event => { if (!tooltip.hidden) show(event, tooltip.innerHTML); });
      path.addEventListener('pointerleave', () => { path.classList.remove('hover'); tooltip.hidden = true; });
    }

    // --- filter: only the matching clients with their direct connections,
    // or with everything upstream and downstream of them ---
    const search = container.querySelector('.topology-search');
    const flow = container.querySelector('.topology-flow');
    const reachable = (start, next) => {
      const seen = new Set(start), queue = [...start];
      while (queue.length) next.get(queue.pop()).forEach(t => { if (!seen.has(t)) { seen.add(t); queue.push(t); } });
      return seen;
    };
    function filter() {
      const words = (search?.value || '').toLowerCase().split(/\s+/).filter(Boolean);
      const chain = flow?.value === 'chain';
      const url = new URL(location.href);
      url.searchParams.delete('client');
      url.searchParams.delete('flow');
      if (words.length) url.searchParams.set('client', search.value.trim());
      if (words.length && chain) url.searchParams.set('flow', 'chain');
      if (url.href !== location.href) history.replaceState(history.state, '', url);
      if (!words.length) {
        matched = new Set();
        note = '';
        draw(allNodes, allEdges);
        return;
      }
      // an exact token (as linked from a client page) selects only that client
      const exact = search.value.trim();
      matched = byToken.has(exact) ? new Set([exact])
        : new Set(allNodes.filter(n => words.every(w => n.token.toLowerCase().includes(w))).map(n => n.token));
      let subEdges;
      if (chain) {
        const up = reachable(matched, ins), down = reachable(matched, outs);
        subEdges = allEdges.filter(e => (up.has(e.source) && up.has(e.consumer)) || (down.has(e.source) && down.has(e.consumer)));
      } else {
        subEdges = allEdges.filter(e => matched.has(e.source) || matched.has(e.consumer));
      }
      const shown = new Set(matched);
      subEdges.forEach(e => { shown.add(e.source); shown.add(e.consumer); });
      note = matched.size
        ? `${number.format(matched.size)} matching client${matched.size === 1 ? '' : 's'}, ${number.format(shown.size)} shown of ${number.format(allNodes.length)}`
        : 'No client matches the filter.';
      draw(allNodes.filter(n => shown.has(n.token)), subEdges);
    }
    let pending;
    search?.addEventListener('input', () => { clearTimeout(pending); pending = setTimeout(filter, 150); });
    search?.addEventListener('keydown', event => { if (event.key === 'Enter') { event.preventDefault(); clearTimeout(pending); filter(); } });
    flow?.addEventListener('change', filter);
    filter();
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
