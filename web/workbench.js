(() => {
  // Filters a list of links or table rows by the text typed into an input
  // with data-filter-list / data-filter-rows (a selector of the container).
  const filter = (input) => {
    const container = document.querySelector(input.dataset.filterList || input.dataset.filterRows);
    if (!container) return;
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    const rows = input.dataset.filterRows ? container.querySelectorAll('tr') : container.querySelectorAll('a, [data-filter-item]');
    const hideStored = document.querySelector('[data-hide-stored]')?.checked;
    const onlyUnbound = document.querySelector('[data-only-unbound]')?.checked;
    rows.forEach(row => {
      const text = row.textContent.toLowerCase() + ' ' + [...row.querySelectorAll('input')].map(i => i.value.toLowerCase()).join(' ');
      row.hidden = !words.every(w => text.includes(w)) || (hideStored && row.classList.contains('row-stored')) ||
        (onlyUnbound && !row.classList.contains('row-unbound'));
    });
  };
  document.addEventListener('input', event => {
    const input = event.target;
    if (input.matches?.('[data-filter-list], [data-filter-rows]')) filter(input);
  });
  // "hide stored metrics" in the workshop table re-applies the row filter.
  document.addEventListener('change', event => {
    if (!event.target.matches?.('[data-hide-stored], [data-only-unbound]')) return;
    const input = document.querySelector('[data-filter-rows="#workshop-table tbody"], [data-filter-rows="#db-metrics tbody"]');
    if (input) filter(input);
  });

  // Counts active metrics of a metric table.
  const count = (table) => {
    const pane = table.closest('.metrics-pane');
    const label = pane?.querySelector('[data-active-count]');
    if (!label) return;
    const boxes = [...table.querySelectorAll('tbody input[name=metric]')];
    label.textContent = boxes.filter(b => b.checked).length + ' of ' + boxes.length + ' active';
  };
  document.addEventListener('change', event => {
    const box = event.target;
    if (box.matches?.('[data-check-all]')) {
      const table = box.closest('table');
      table.querySelectorAll('tbody tr').forEach(row => {
        const input = row.querySelector('input[name=metric]');
        if (input && !row.hidden && !input.disabled) input.checked = box.checked;
      });
      count(table);
    } else if (box.matches?.('input[name=metric]') && box.closest('.metrics-pane')) {
      count(box.closest('table'));
    }
  });

  // Marks the selected item of the workbench list.
  document.addEventListener('click', event => {
    const link = event.target.closest?.('[data-item-link]');
    if (!link) return;
    link.parentElement.querySelectorAll('[data-item-link]').forEach(a => a.classList.toggle('active', a === link));
  });
})();
