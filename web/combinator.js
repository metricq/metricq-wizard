(() => {
  const ops = ['+', '-', '*', '/', 'sum', 'min', 'max', 'throttle'];
  const el = (tag, attrs = {}, text = '') => { const x = document.createElement(tag); Object.entries(attrs).forEach(([k,v]) => k === 'class' ? x.className = v : x.setAttribute(k,v)); x.textContent = text; return x; };
  const kind = n => typeof n === 'number' ? 'number' : typeof n === 'string' ? 'metric' : 'operation';
  function init(root) {
    if (root.dataset.ready) return; root.dataset.ready = 'true';
    const output = root.querySelector('textarea[name=expression]'), tree = root.querySelector('.expression-tree');
    let model; try { model = JSON.parse(output.value); } catch (_) { model = {operation:'sum', inputs:[]}; }
    const sync = () => output.value = JSON.stringify(model);
    function nodeView(node, replace, removable = true) {
      const box = el('div',{class:'expression-node'}), controls = el('div',{class:'expression-controls'}), type = el('select');
      [['metric','Metric'],['number','Number'],['operation','Operation']].forEach(([v,t]) => { const o=el('option',{value:v},t); o.selected=kind(node)===v; type.append(o); }); controls.append(type);
      if (kind(node)==='metric') { const x=el('input',{type:'text',value:node,placeholder:'metric.name'}); x.oninput=()=>{node=x.value;replace(node);sync();}; controls.append(x); }
      else if (kind(node)==='number') { const x=el('input',{type:'number',step:'any',value:node}); x.oninput=()=>{node=Number(x.value);replace(node);sync();}; controls.append(x); }
      else { const s=el('select'); ops.forEach(v=>{const o=el('option',{value:v},v);o.selected=node.operation===v;s.append(o);}); s.onchange=()=>{node.operation=s.value;draw();sync();}; controls.append(s); if(node.operation==='throttle'){const x=el('input',{type:'number',min:'0',step:'any',value:node.cooldown_period??0,title:'Cooldown period'});x.oninput=()=>{node.cooldown_period=Number(x.value);sync();};controls.append(x);} }
      if(removable){const b=el('button',{type:'button',class:'danger compact'},'Remove');b.onclick=()=>replace(undefined);controls.append(b);} type.onchange=()=>{node=type.value==='metric'?'':type.value==='number'?0:{operation:'sum',inputs:[]};replace(node);draw();sync();}; box.append(controls);
      if(kind(node)==='operation'){const children=el('div',{class:'expression-children'});node.inputs ||= [];const fixed=['+','-','*','/'].includes(node.operation)?2:node.operation==='throttle'?1:Infinity;while(node.inputs.length<fixed)node.inputs.push(0);if(fixed!==Infinity&&node.inputs.length>fixed)node.inputs.length=fixed;node.inputs.forEach((child,i)=>children.append(nodeView(child,v=>{v===undefined?node.inputs.splice(i,1):node.inputs[i]=v;draw();sync();})));if(fixed===Infinity){const b=el('button',{type:'button',class:'compact'},'Add input');b.onclick=()=>{node.inputs.push('');draw();sync();};children.append(b);}box.append(children);} return box;
    }
    function draw(){tree.replaceChildren(nodeView(model,v=>{model=v??'';draw();sync();},false));} draw();sync();
  }
  const scan = scope => scope.querySelectorAll?.('[data-expression-editor]').forEach(init);
  document.addEventListener('DOMContentLoaded',()=>scan(document)); document.addEventListener('htmx:afterSwap',e=>scan(e.detail.target)); scan(document);
})();
