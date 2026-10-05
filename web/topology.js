(() => {
  if (window.metricqTopologyScan) { window.metricqTopologyScan(document); return; }
  const NS = 'http://www.w3.org/2000/svg';
  const svgEl = (name, attrs = {}) => { const element = document.createElementNS(NS, name); Object.entries(attrs).forEach(([key, value]) => element.setAttribute(key, value)); return element; };
  const point = (angle, radius) => ({x: 400 + Math.cos(angle) * radius, y: 400 + Math.sin(angle) * radius});
  const arcPath = (start, end, radius) => { const a=point(start,radius), b=point(end,radius); return `M ${a.x} ${a.y} A ${radius} ${radius} 0 ${end-start>Math.PI?1:0} 1 ${b.x} ${b.y}`; };
  const colors = ['#1769aa','#13a08d','#d77a16','#8c5bb3','#cf4d6f','#497a3e','#2d8fbd','#9b6b35','#5d6bc4','#bb4b42'];
  function dependencyHash(value) {
    const params = new URLSearchParams(location.hash.slice(1));
    if (value) params.set('dependency', value); else params.delete('dependency');
    history.replaceState(history.state, '', `${location.pathname}${location.search}${params.size ? `#${params}` : ''}`);
  }
  function filterClients(names, label, hashValue) {
    const list = document.querySelector('[data-client-list]');
    if (!list) return;
    const visible = new Set(names);
    let shown = 0;
    list.querySelectorAll('[data-client-token]').forEach(row => { row.hidden = !visible.has(row.dataset.clientToken); if (!row.hidden) shown += 1; });
    const status = list.querySelector('[data-topology-filter]');
    if (status) {
      status.hidden = false;
      status.replaceChildren();
      const text = document.createElement('span'); text.textContent = `${label} · ${shown} listed clients`;
      const clear = document.createElement('button'); clear.type = 'button'; clear.className = 'compact secondary'; clear.textContent = 'Clear topology filter';
      clear.addEventListener('click', () => {
        list.querySelectorAll('[data-client-token]').forEach(row => { row.hidden = false; });
        status.hidden = true; dependencyHash('');
      });
      status.append(text, clear);
    }
    dependencyHash(hashValue);
  }
  function init(container) {
    if (container.dataset.ready) return; container.dataset.ready = 'true';
    let edges;
    try {
      edges = JSON.parse(container.dataset.dependencies);
    } catch (error) {
      container.dataset.ready = '';
      container.classList.add('error');
      container.textContent = 'Dependency topology could not be decoded.';
      console.error('MetricQ dependency topology:', error, container.dataset.dependencies);
      return;
    }
    if (!edges.length) { container.textContent = 'No dependencies found.'; return; }
    const weights = new Map(); edges.forEach(edge => { weights.set(edge.source,(weights.get(edge.source)||0)+edge.count); weights.set(edge.consumer,(weights.get(edge.consumer)||0)+edge.count); });
    const nodes = [...weights].sort((a,b) => b[1]-a[1] || a[0].localeCompare(b[0]));
    const total = nodes.reduce((sum,node)=>sum+node[1],0), gap = Math.min(.035, Math.PI/(nodes.length*8)), available = Math.PI*2-gap*nodes.length;
    let angle = -Math.PI/2; const layout = new Map();
    nodes.forEach(([name,weight],index) => { const span=available*weight/total, start=angle, end=angle+span, mid=(start+end)/2; layout.set(name,{name,weight,start,end,mid,color:colors[index%colors.length]}); angle=end+gap; });
    const svg=svgEl('svg',{viewBox:'0 0 800 800','aria-hidden':'true'}), edgeLayer=svgEl('g'), nodeLayer=svgEl('g'); svg.append(edgeLayer,nodeLayer);
    const maxEdge=Math.max(...edges.map(edge=>edge.count));
    edges.slice().sort((a,b)=>b.count-a.count).forEach(edge => { const from=layout.get(edge.source), to=layout.get(edge.consumer); if(!from||!to)return; const a=point(from.mid,300), b=point(to.mid,300), path=svgEl('path',{d:`M ${a.x} ${a.y} C 400 400 400 400 ${b.x} ${b.y}`,fill:'none',stroke:from.color,'stroke-width':String(1+18*Math.sqrt(edge.count/maxEdge)),'stroke-opacity':'.38',class:'wheel-edge','data-from':edge.source,'data-to':edge.consumer,tabindex:'0',role:'button','aria-label':`${edge.source} to ${edge.consumer}, ${edge.count} metrics`}); const title=svgEl('title'); title.textContent=`${edge.source} → ${edge.consumer}: ${edge.count} metrics`; path.append(title); const select=()=>filterClients([edge.source,edge.consumer],`${edge.source} → ${edge.consumer}`,`link:${edge.source}:${edge.consumer}`); path.addEventListener('click',select); path.addEventListener('keydown',event=>{if(event.key==='Enter'||event.key===' '){event.preventDefault();select();}}); edgeLayer.append(path); });
    layout.forEach(node => { const group=svgEl('g',{class:'wheel-node',tabindex:'0',role:'button','aria-label':`${node.name}, ${node.weight} metric connections`}), arc=svgEl('path',{d:arcPath(node.start,node.end,320),fill:'none',stroke:node.color,'stroke-width':'24','stroke-linecap':'butt'}), labelPoint=point(node.mid,354), right=Math.cos(node.mid)>=0, text=svgEl('text',{x:labelPoint.x,y:labelPoint.y,'text-anchor':right?'start':'end','dominant-baseline':'middle',fill:'#263746','font-size':'12'}); text.textContent=node.name; group.append(arc,text); const highlight=active=>edgeLayer.querySelectorAll('.wheel-edge').forEach(edge=>edge.setAttribute('stroke-opacity',active?(edge.dataset.from===node.name||edge.dataset.to===node.name?'.72':'.06'):'.38')); group.addEventListener('mouseenter',()=>highlight(true));group.addEventListener('mouseleave',()=>highlight(false));group.addEventListener('focus',()=>highlight(true));group.addEventListener('blur',()=>highlight(false)); const select=()=>{const related=new Set([node.name]);edges.forEach(edge=>{if(edge.source===node.name)related.add(edge.consumer);if(edge.consumer===node.name)related.add(edge.source);});filterClients(related,`Dependencies of ${node.name}`,`node:${node.name}`);}; group.addEventListener('click',select); group.addEventListener('dblclick',()=>{if(document.querySelector(`[data-client-token="${CSS.escape(node.name)}"]`))location.href=`/clients/${encodeURIComponent(node.name)}`;}); group.addEventListener('keydown',event=>{if(event.key==='Enter'||event.key===' '){event.preventDefault();select();}}); nodeLayer.append(group); });
    container.replaceChildren(svg);
    const selected = new URLSearchParams(location.hash.slice(1)).get('dependency');
    if (selected?.startsWith('node:')) {
      const name = selected.slice(5), related = new Set([name]);
      edges.forEach(edge=>{if(edge.source===name)related.add(edge.consumer);if(edge.consumer===name)related.add(edge.source);});
      filterClients(related,`Dependencies of ${name}`,selected);
    } else if (selected?.startsWith('link:')) {
      const pair = selected.slice(5).split(':');
      if (pair.length === 2) filterClients(pair,`${pair[0]} → ${pair[1]}`,selected);
    }
  }
  const scan = scope => {
    if (scope?.matches?.('.dependency-wheel')) init(scope);
    scope?.querySelectorAll?.('.dependency-wheel').forEach(init);
  };
  window.metricqTopologyScan = scan;
  document.addEventListener('DOMContentLoaded',()=>scan(document)); document.addEventListener('htmx:afterSwap',event=>scan(event.detail.target)); scan(document);
})();
