"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");

const context = vm.createContext({});
vm.runInContext(fs.readFileSync(path.join(__dirname, "ui/path.js"), "utf8"), context);
const {fitPath} = context;
const monospace = s => s.length;

test("short paths and roots are unchanged at their exact width", () => {
  for (const p of ["", "D:\\", "/", "\\\\nas\\share\\", "/a/file.txt", "E:\\图像\\照片.jpg"]) {
    assert.equal(fitPath(p, p.length, monospace), p);
  }
  assert.equal(fitPath("D:\\", 2, monospace), "D:");
  assert.equal(fitPath("x.zip", 0, monospace), "");
  assert.equal(fitPath("x.zip", 0.5, monospace), "");
});

test("omit middle directories, preferring the drive, first folder and filename", () => {
  for (const [original, expected] of [
    ["D:\\Games\\Silver Palace\\Saved\\Paks\\chunk.zip", "D:\\Games\\…\\Paks\\chunk.zip"],
    ["D:/Games/Palace/Downloads/pack.zip", "D:/Games/…/pack.zip"],
    ["D:\\VeryLongDirectoryName\\another\\pack.zip", "D:\\…\\pack.zip"],
    ["\\\\nas\\share\\some\\long\\folder\\doc.txt", "\\\\nas\\share\\…\\doc.txt"],
    ["/Users/me/apps/archives/documents/", "/Users/…/documents/"],
    ["/a/path\\with\\backslashes/notes.txt", "/a/…/notes.txt"],
  ]) {
    assert.equal(fitPath(original, expected.length, monospace), expected);
  }
});

test("use actual glyph widths and retain the extension of an overlong filename", () => {
  const measure = s => Array.from(s).reduce((n, c) => n + (c === "W" ? 14 : 4.25), 0);
  const original = "D:\\files\\first" + "W".repeat(90) + "last.zip";
  const result = fitPath(original, 155, measure);
  assert.match(result, /^D:\\…\\firstW*…W*last\.zip$/);
  assert.ok(measure(result) <= 155);
  for (let width = 0; width < 200; width++) {
    const value = fitPath(original, width, measure);
    assert.ok(measure(value) <= width);
    if (width >= measure("….zip")) assert.ok(value.endsWith(".zip"));
  }
});

test("middle ellipsis never splits a combining mark or a joined emoji", () => {
  const group = "👨‍👨‍👧‍👦e\u0301";
  const original = group.repeat(12) + ".txt";
  for (let width = 1; width < original.length; width++) {
    const value = fitPath(original, width, monospace);
    assert.ok(value.length <= width);
    if (width >= 5) assert.match(value, /^(?:👨‍👨‍👧‍👦|e\u0301)*…(?:👨‍👨‍👧‍👦|e\u0301)*\.txt$/u);
  }
});

test("a deep directory tree takes a logarithmic number of measurements", () => {
  let calls = 0;
  const original = "C:\\first\\" + "x\\".repeat(15000) + "file.pak";
  const value = fitPath(original, 50, s => { calls++; return s.length; });
  assert.ok(calls < 25);
  assert.ok(value.length <= 50);
  assert.match(value, /^C:\\first\\…\\(?:x\\)+file\.pak$/);
});
