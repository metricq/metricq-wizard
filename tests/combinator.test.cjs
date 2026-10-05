const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
class Element {
 constructor(tag) { this.tag=tag;this.children=[];this.attrs={}; }
 setAttribute(k,v) { this.attrs[k]=v; }
 append(...nodes) { this.children.push(...nodes); }
 replaceChildren(...nodes) { this.children=nodes; }
}
function editor(expression) {
 const output={value:JSON.stringify(expression)}, tree=new Element('div');
 const root={dataset:{},querySelector:s=>s.startsWith('textarea')?output:tree};
 const document={createElement:tag=>new Element(tag),addEventListener:()=>{},querySelectorAll:()=>[root]};
 vm.runInNewContext(fs.readFileSync('web/combinator.js','utf8'),{document});
 return {output,tree};
}
function elements(root, tag) { return [...(root.tag===tag?[root]:[]),...root.children.flatMap(x=>elements(x,tag))]; }
const expression={operation:'+',left:'a',right:{operation:'throttle',input:'b',cooldown_period:'10s'}};
let e=editor(expression);
assert.deepEqual(JSON.parse(e.output.value),expression);
const cooldown=elements(e.tree,'input').find(x=>x.attrs.title);
cooldown.value='20s';cooldown.oninput();
assert.equal(JSON.parse(e.output.value).right.cooldown_period,'20s');
const metric=elements(e.tree,'input').find(x=>x.attrs.value==='a');
metric.value='c';metric.oninput();
assert.equal(JSON.parse(e.output.value).left,'c');
e=editor({operation:'sum',inputs:['a','b']});
const operation=elements(e.tree,'select')[1];
operation.value='/';operation.onchange();
assert.deepEqual(JSON.parse(e.output.value),{operation:'/',left:'a',right:'b'});
const nextOperation=elements(e.tree,'select')[1];
nextOperation.value='throttle';nextOperation.onchange();
assert.deepEqual(JSON.parse(e.output.value),{operation:'throttle',input:'a',cooldown_period:'10s'});
console.log('Combinator editor: nested expressions, edits and operation changes passed');
