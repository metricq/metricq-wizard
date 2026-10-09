const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const listeners = new Map();
const on = (name, fn) => listeners.set(name, [...(listeners.get(name) || []), fn]);
const emit = (name, event) => { for (const fn of listeners.get(name) || []) fn(event); };
let modalClears = 0, observer, activeDialog = null, stored = new Map();
const emptyRoot = { querySelector: () => null, querySelectorAll: () => [], focus() {} };
const modal = { ...emptyRoot, querySelector: () => activeDialog, replaceChildren: () => modalClears++ };
const content = { ...emptyRoot };
const document = {
  ...emptyRoot, addEventListener: on, dispatchEvent() {},
  getElementById: id => ({ modal, content, 'change-feedback': emptyRoot }[id]),
};
const context = {
  document, window: { addEventListener: on, confirm: () => false },
  location: { pathname: '/clients/source-http', hash: '', href: 'https://wizard.test/clients/source-http' },
  sessionStorage: { setItem: (k, v) => stored.set(k, v), getItem: k => stored.get(k) || null },
  MutationObserver: class { constructor(fn) { observer = fn; } observe() {} },
  Event: class {}, URL, URLSearchParams,
};
vm.runInNewContext(fs.readFileSync('web/workspace.js', 'utf8'), context);

// Switching tabs by keyboard must expose exactly one panel and one tab stop.
const panels = [{ dataset: { tabPanel: 'overview' } }, { dataset: { tabPanel: 'configuration' } }];
const tabs = ['overview', 'configuration'].map(name => ({
  dataset: { tab: name }, setAttribute(k, v) { this[k] = v; }, focus() { this.focused = true; },
}));
const container = { querySelector: () => true, querySelectorAll: q => q === '[data-tab]' ? tabs : panels };
tabs.forEach(t => { t.closest = () => container; });
emit('keydown', { key: 'ArrowRight', target: { closest: () => tabs[0] }, preventDefault() {} });
assert.equal(tabs[1]['aria-selected'], 'true');
assert.equal(tabs[0].tabIndex, -1);
assert.equal(tabs[1].tabIndex, 0);
assert.equal(panels[0].hidden, true);
assert.equal(panels[1].hidden, false);
assert.equal(tabs[1].focused, true);

// The native dialog's cancel (Escape) must not close an apply dialog while it is busy.
const dialogEvents = {};
activeDialog = { open: false, addEventListener: (n, f) => { dialogEvents[n] = f; }, showModal() { this.open = true; }, querySelector: () => null, setAttribute() {} };
modal.querySelector = q => q === 'dialog' ? activeDialog : null;
modal.contains = el => el === activeDialog;
observer();
assert.equal(activeDialog.open, true);
emit('htmx:beforeRequest', { detail: { elt: { closest: () => true } } });
emit('htmx:afterRequest', { detail: { elt: { closest: () => false } } });
let cancelled = false;
dialogEvents.cancel({ preventDefault() { cancelled = true; } });
assert.equal(cancelled, true);
emit('htmx:afterRequest', { detail: { elt: { closest: () => true } } });
cancelled = false;
dialogEvents.cancel({ preventDefault() { cancelled = true; } });
assert.equal(cancelled, false);
dialogEvents.close();
assert.equal(modalClears, 1);

// Declining navigation keeps edits; beforeunload must still warn afterwards.
emit('input', { target: { closest: () => true } });
let prevented = false, stopped = false;
const link = { dataset: {}, getAttribute: () => '#content' };
emit('click', {
  target: { matches: () => false, closest: selector => selector === 'a[href]' ? link : null },
  preventDefault() { prevented = true; }, stopImmediatePropagation() { stopped = true; },
});
assert.equal(prevented, true);
assert.equal(stopped, true);
let unloadWarned = false;
emit('beforeunload', { preventDefault() { unloadWarned = true; } });
assert.equal(unloadWarned, true);
console.log('Workspace: keyboard tabs, apply-dialog guard and unsaved-edit navigation passed');
