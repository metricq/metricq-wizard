(() => {
  let socket, generation = 0;
  function start(root = document) {
    const panel = root.querySelector?.('[data-live-metric]');
    if (!panel) return;
    generation += 1; const current = generation; socket?.close();
    const metric = panel.dataset.liveMetric, unit = panel.dataset.liveUnit || 'value';
    const svg = panel.querySelector('.live-chart'), value = panel.querySelector('.live-value'), stamp = panel.querySelector('.live-time');
    const points = [];
    svg.innerHTML = `<g stroke="#cbd5df"><line x1="82" y1="15" x2="82" y2="150"/><line x1="82" y1="150" x2="785" y2="150"/><line x1="82" y1="82" x2="785" y2="82" stroke-dasharray="4 4"/></g><g fill="#667085" font-size="12"><text data-y="max" x="74" y="19" text-anchor="end">–</text><text data-y="mid" x="74" y="86" text-anchor="end">–</text><text data-y="min" x="74" y="154" text-anchor="end">–</text><text x="15" y="82" text-anchor="middle" transform="rotate(-90 15 82)">${unit}</text><text data-x="start" x="82" y="174">–</text><text data-x="end" x="785" y="174" text-anchor="end">–</text><text x="433" y="174" text-anchor="middle">Time</text></g><polyline fill="none" stroke="#1769aa" stroke-width="3" vector-effect="non-scaling-stroke"/>`;
    const connect = () => {
      if (current !== generation || !panel.isConnected) return;
      const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
      socket = new WebSocket(`${protocol}//${location.host}/api/live?metric=${encodeURIComponent(metric)}`);
      socket.onopen = () => { stamp.textContent = 'Connected, waiting for data…'; };
      socket.onmessage = event => {
      const p = JSON.parse(event.data); points.push(p); if (points.length > 100) points.shift();
      const vals=points.map(x=>x.value), min=Math.min(...vals), max=Math.max(...vals), span=max-min||1, fmt=n=>Number(n).toLocaleString(undefined,{maximumFractionDigits:4});
      value.textContent=fmt(p.value); stamp.textContent=new Date(p.time).toLocaleString();
      svg.querySelector('[data-y=max]').textContent=fmt(max); svg.querySelector('[data-y=mid]').textContent=fmt((min+max)/2); svg.querySelector('[data-y=min]').textContent=fmt(min);
      svg.querySelector('[data-x=start]').textContent=new Date(points[0].time).toLocaleTimeString(); svg.querySelector('[data-x=end]').textContent=new Date(points.at(-1).time).toLocaleTimeString();
      svg.querySelector('polyline').setAttribute('points',points.map((x,i)=>`${82+i*703/Math.max(1,points.length-1)},${max===min?82:145-(x.value-min)*125/span}`).join(' '));
      };
      socket.onerror = () => { stamp.textContent = 'Live connection error'; };
      socket.onclose = () => { if (current === generation && panel.isConnected) { stamp.textContent = 'Disconnected, reconnecting…'; setTimeout(connect, 1000); } };
    };
    connect();
  }
  document.addEventListener('DOMContentLoaded',()=>start()); document.addEventListener('htmx:afterSwap',e=>start(e.detail.target));
})();
