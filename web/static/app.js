// BulAgent minimal JS (§14): theme toggle + composer focus. Interactivity is
// htmx's job; SSE events arrive as full slot re-renders and are swapped by
// the sse extension itself, so no stream handling is needed here (§11.4).
(function () {
  var root = document.documentElement;
  var stored = localStorage.getItem("bulagent-theme");
  if (stored) root.setAttribute("data-theme", stored);

  var toggle = document.getElementById("theme-toggle");
  if (toggle) {
    toggle.addEventListener("click", function () {
      var next = root.getAttribute("data-theme") === "dark" ? "light" : "dark";
      root.setAttribute("data-theme", next);
      localStorage.setItem("bulagent-theme", next);
    });
  }

  var composer = document.querySelector(".composer textarea");
  if (composer) composer.focus();
})();
// CSRF: send the session CSRF token header on state-changing non-htmx requests.
document.addEventListener("htmx:configRequest", (evt) => {
	const m = document.cookie.match(/(?:^|;\s*)bulagent_csrf=([^;]+)/);
	if (m) {
		evt.detail.headers["X-CSRF-Token"] = decodeURIComponent(m[1]);
	}
});
