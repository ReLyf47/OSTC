"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");

function setup(dialog = false) {
  let now = 0, tick, closed = 0;
  const label = {textContent: "0.82 s"}, button = {hidden: true};
  const context = vm.createContext({
    Date: {now: () => now},
    document: {querySelector: () => dialog},
    setInterval(fn) { tick = fn; return 1; },
    clearInterval() { tick = undefined; },
    window: {close() { closed++; }}
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "ui/countdown.js"), "utf8"), context);
  return {
    ...context.makeCountdown(button, label), button, label,
    advance(ms) { now += ms; tick?.(); return closed; }
  };
}

test("success closes exactly once after five seconds", () => {
  const ui = setup();
  ui.closeAfterSuccess({done: true});
  assert.equal(ui.button.hidden, false);
  assert.equal(ui.label.textContent, "Closing in 5 s");
  assert.equal(ui.advance(4999), 0);
  assert.equal(ui.label.textContent, "Closing in 1 s");
  assert.equal(ui.advance(1), 1);
  assert.equal(ui.advance(5000), 1);
  assert.equal(ui.label.textContent, "Safe to close");
});

test("Keep open cancels the countdown and restores elapsed time", () => {
  const ui = setup();
  ui.closeAfterSuccess({done: true});
  ui.advance(2000);
  ui.keepOpen();
  assert.equal(ui.advance(10000), 0);
  assert.equal(ui.button.hidden, true);
  assert.equal(ui.label.textContent, "0.82 s");
});

test("remaining work, problems and open dialogs keep the window open", () => {
  for (const flags of [{done: false}, {cancelled: true}, {failed: 1}, {skipped: 1}, {dialog: true}]) {
    const ui = setup(flags.dialog);
    ui.closeAfterSuccess({done: true, ...flags});
    assert.equal(ui.button.hidden, true);
    assert.equal(ui.advance(10000), 0);
  }
});
