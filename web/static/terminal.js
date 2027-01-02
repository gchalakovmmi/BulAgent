// BulAgent browser terminal (xterm.js over the gateway WebSocket).
// The page declares #term-host and #term-container-id; xterm + css are
// vendored from jsDelivr (allowed by CSP) so no build step is needed.
(function () {
  var host = document.getElementById("term-host");
  if (!host) return;
  var containerID = host.getAttribute("data-container-id");
  if (!containerID) return;

  var css = document.createElement("link");
  css.rel = "stylesheet";
  css.href = "https://cdn.jsdelivr.net/npm/@xterm/xterm@5.5.0/css/xterm.min.css";
  document.head.appendChild(css);

  var script = document.createElement("script");
  script.src = "https://cdn.jsdelivr.net/npm/@xterm/xterm@5.5.0/lib/xterm.min.js";
  script.onload = function () {
    try {
      start(host, containerID);
    } catch (err) {
      host.textContent = "terminal failed to start: " + err;
    }
  };
  document.body.appendChild(script);

  function start(hostEl, id) {
    var term = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",
      convertEol: true,
      scrollback: 2000,
    });
    term.open(hostEl);

    var proto = location.protocol === "https:" ? "wss:" : "ws:";
    var ws = new WebSocket(proto + "//" + location.host + "/containers/" + id + "/terminal/ws");
    ws.binaryType = "arraybuffer";

    ws.onmessage = function (evt) {
      term.write(new Uint8Array(evt.data));
    };
    term.onData(function (data) {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(data);
      }
    });
    ws.onclose = function () {
      term.write("\r\n[connection closed]\r\n");
    };
    ws.onerror = function () {
      term.write("\r\n[connection error]\r\n");
    };

    term.focus();
  }
})();