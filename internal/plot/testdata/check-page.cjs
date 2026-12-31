// Executes the emitted page script with a small DOM/Plotly boundary double.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const html = fs.readFileSync(process.argv[2], 'utf8');
const charts = new Map();
for (const match of html.matchAll(/<details class="metric"( open)?>[\s\S]*?<div class="chart" id="([^"]+)">/g)) {
  const section = {
    open: Boolean(match[1]),
    addEventListener(name, callback) { assert.equal(name, 'toggle'); this.toggle = callback; },
  };
  charts.set(match[2], {parentElement: section, on(name, callback) { assert.equal(name, 'plotly_click'); this.click = callback; }});
}
assert.ok(charts.size > 0, 'page has no chart sections');
const plotted = new Set();
let resizes = 0;
let opened;
const context = {
  document: {getElementById(id) { assert.ok(charts.has(id)); return charts.get(id); }},
  Plotly: {
    newPlot(id, data, layout) {
      assert.ok(!plotted.has(id), 'chart initialized twice');
      assert.ok(data.length > 0);
      assert.equal(layout.xaxis.type, 'category');
      for (const trace of data) {
        assert.equal(trace.x.length, trace.y.length);
        assert.equal(trace.x.length, trace.customdata.length);
        assert.ok(trace.y.some(y => y !== null && Number.isFinite(y)));
      }
      plotted.add(id);
    },
    Plots: {resize() { resizes++; }},
  },
  window: {open(...args) { opened = args; }},
};
const scripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)];
assert.equal(scripts.length, 1);
vm.runInNewContext(scripts[0][1], context);
assert.equal(plotted.size, [...charts.values()].filter(c => c.parentElement.open).length, 'closed charts initialized eagerly');
for (const [id, chart] of charts) {
  const section = chart.parentElement;
  section.open = true;
  section.toggle();
  assert.ok(plotted.has(id), 'opened chart not drawn');
  const size = plotted.size;
  section.open = false;
  section.toggle();
  assert.equal(plotted.size, size);
  section.open = true;
  section.toggle();
  chart.click({points: [{customdata: 'https://example.test/run/1'}]});
  assert.deepEqual(opened, ['https://example.test/run/1', '_blank', 'noopener']);
}
assert.equal(plotted.size, charts.size);
assert.ok(resizes >= charts.size, 'reopened charts not resized');
console.log(`${charts.size} charts: lazy initialization, reopen and run links verified`);
