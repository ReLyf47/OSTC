"use strict";

function makeCountdown(button, label) {
  let timer, original;
  function keepOpen() {
    if (timer == null) return;
    clearInterval(timer);
    timer = undefined;
    button.hidden = true;
    label.textContent = original;
  }
  function closeAfterSuccess(job) {
    if (!job.done || job.cancelled || job.failed || job.skipped || document.querySelector("dialog[open]")) return;
    const deadline = Date.now() + 5000;
    original = label.textContent;
    button.hidden = false;
    label.textContent = "Closing in 5 s";
    timer = setInterval(() => {
      const seconds = Math.ceil((deadline - Date.now()) / 1000);
      if (seconds > 0) {
        label.textContent = "Closing in " + seconds + " s";
        return;
      }
      keepOpen();
      // This remains visible in browsers that refuse to close an OS-opened tab.
      label.textContent = "Safe to close";
      if (window.chrome?.webview) window.chrome.webview.postMessage("close");
      else window.close();
    }, 100);
  }
  return {keepOpen, closeAfterSuccess};
}
