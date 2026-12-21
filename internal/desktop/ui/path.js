"use strict";

const pathGraphemes = typeof Intl.Segmenter === "function"
  ? new Intl.Segmenter(undefined, {granularity: "grapheme"}) : null;

// For display only. Measure the complete candidate so variable-width fonts,
// kerning and fallback glyphs use the same budget as the rendered text.
function fitPath(path, width, measure) {
  if (!path || !(width > 0)) return "";
  const fits = value => measure(value) <= width;
  if (fits(path)) return path;
  if (/^[a-z]:[\\/]$/i.test(path) && fits(path.slice(0, 2))) return path.slice(0, 2);

  // Find the largest fitting number of directories or graphemes.
  function longest(low, high, candidate) {
    while (low < high) {
      const mid = Math.ceil((low + high) / 2);
      if (fits(candidate(mid))) low = mid;
      else high = mid - 1;
    }
    return candidate(low);
  }

  const windows = /^(?:[a-z]:[\\/]|\\\\)/i.test(path);
  const sep = windows ? path.match(/[\\/]/)[0] : path.includes("/") ? "/" : "\\";
  const dirs = path.split(windows ? /[\\/]/ : sep);
  const trailing = dirs.at(-1) === "" ? sep : "";
  while (dirs.length && !dirs.at(-1)) dirs.pop();
  const leaf = dirs.pop() || "";
  const name = leaf + trailing;
  let root = "";
  if (dirs[0] === "" && dirs[1] === "") {
    root = dirs.splice(0, 3).join(sep) + sep; // UNC host
  } else if (dirs[0] === "" || /^[a-z]:$/i.test(dirs[0])) {
    root = dirs.shift() + sep;
  }

  // Keep the drive and first folder if possible, then show as much of
  // the parent hierarchy next to the filename as the remaining space allows.
  for (const first of [1, 0]) {
    if (dirs.length <= first) continue;
    const prefix = root + (first ? dirs[0] + sep : "") + "…" + sep;
    if (fits(prefix + name)) {
      return longest(0, dirs.length - first - 1, n =>
        prefix + (n ? dirs.slice(-n).join(sep) + sep : "") + name);
    }
  }
  if (fits("…" + sep + name)) return "…" + sep + name;
  if (fits(name)) return name;
  if (!fits("…")) return "";
  if (!leaf || (!pathGraphemes && /[^\x20-\x7e]/.test(leaf))) return "…";

  // A filename can exceed the entire row. Retain its extension and both
  // ends of the stem without splitting combining characters or emoji.
  const chars = pathGraphemes
    ? Array.from(pathGraphemes.segment(leaf), part => part.segment)
    : Array.from(leaf);
  const dot = chars.lastIndexOf(".");
  const ext = dot > 0 ? chars.length - dot : 0;
  const branch = root + (dirs.length ? "…" + sep : "");
  const shorten = n => {
    const end = Math.min(n, ext + Math.floor(Math.max(0, n - ext) / 3));
    return chars.slice(0, n - end).join("") + "…" + chars.slice(chars.length - end).join("") + trailing;
  };
  const min = Math.min(ext + 2, chars.length - 1);
  if (branch && fits(branch + shorten(min))) {
    return longest(min, chars.length - 1, n => branch + shorten(n));
  }
  return fits(shorten(0)) ? longest(0, chars.length - 1, shorten) : "…";
}
