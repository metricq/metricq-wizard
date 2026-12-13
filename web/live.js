(() => {
  // Live data of one metric: a WebSocket feeds a uPlot chart (vendor/uplot).
  const MAX_POINTS = 300;
  let socket, chart, observer, generation = 0;
  const fmt = n => Number(n).toLocaleString(undefined, { maximumFractionDigits: 4 });
  function start(root = document) {
    const panel = root.querySelector?.('[data-live-metric]');
    if (!panel) return;
    generation += 1; const current = generation;
    socket?.close(); chart?.destroy(); observer?.disconnect();
    const metric = panel.dataset.liveMetric, unit = panel.dataset.liveUnit || 'value';
    const holder = panel.querySelector('.live-chart'), value = panel.querySelector('.live-value'), stamp = panel.querySelector('.live-time');
    const data = [[], []];
    holder.replaceChildren();
    const size = () => ({ width: Math.max(holder.clientWidth, 200), height: 220 });
    chart = new uPlot({
      ...size(),
      legend: { show: false },
      cursor: { drag: { x: false, y: false } },
      scales: { x: { time: true, range: (u, min, max) => {
          if (!data[0].length) { const now = Date.now() / 1000; return [now - 60, now]; }
          return max - min < 20 ? [max - 30, max + 30] : [min, max];
        } },
        // without data uPlot hides the value axis, and the first time label
        // is then cut off at the left edge
        y: { range: (u, min, max) => min == null ? [0, 1] : uPlot.rangeNum(min, max, 0.1, true) } },
      axes: [{}, { label: unit, size: 70, values: (u, ticks) => ticks.map(fmt) }],
      series: [{}, { stroke: '#1b587e', width: 2, points: { show: u => u.data[0].length < 40 } }],
    }, data, holder);
    observer = new ResizeObserver(() => chart.setSize(size()));
    observer.observe(holder);
    const connect = () => {
      if (current !== generation || !panel.isConnected) return;
      const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
      socket = new WebSocket(`${protocol}//${location.host}/api/live?metric=${encodeURIComponent(metric)}`);
      socket.onopen = () => { stamp.textContent = 'Connected, waiting for data…'; };
      socket.onmessage = event => {
        const p = JSON.parse(event.data);
        if (p.error) { stamp.textContent = p.error; return; }
        data[0].push(p.time / 1000); data[1].push(p.value);
        if (data[0].length > MAX_POINTS) { data[0].shift(); data[1].shift(); }
        value.textContent = fmt(p.value); stamp.textContent = new Date(p.time).toLocaleString();
        chart.setData(data);
      };
      socket.onerror = () => { stamp.textContent = 'Live connection error'; };
      socket.onclose = () => { if (current === generation && panel.isConnected) { stamp.textContent = 'Disconnected, reconnecting…'; setTimeout(connect, 1000); } };
    };
    connect();
  }
  document.addEventListener('DOMContentLoaded', () => start());
  document.addEventListener('htmx:afterSwap', e => start(e.detail.target));
})();
