package main

import (
	"encoding/json"
	"net/url"
)

// backLinkScript is what the GodCLI window runs on every page it opens. On a page
// that is not GodCLI's (a site the window ended up on, though links to other
// sites open in the browser) it puts a button in a corner that goes back to
// GodCLI: the window has no address bar or back button of its own.
// home is the address GodCLI opens at; only its origin is kept, so no sign-in
// token of the start address ends up in another site's page.
func backLinkScript(home string) string {
	u, err := url.Parse(home)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	o, _ := json.Marshal(u.Scheme + "://" + u.Host)
	return `(function () {
  var home = ` + string(o) + `;
  if (location.origin === home) return;
  function add() {
    if (!document.body || document.getElementById("godcli-back")) return;
    var b = document.createElement("button");
    b.id = "godcli-back";
    b.type = "button";
    b.textContent = "← GodCLI";
    b.title = "Torna a GodCLI";
    b.style.cssText = "all:initial;position:fixed;z-index:2147483647;left:12px;bottom:12px;padding:8px 14px;border-radius:999px;background:#5b5bd6;color:#fff;font:600 14px/1.2 system-ui,sans-serif;cursor:pointer;box-shadow:0 2px 10px rgba(0,0,0,.35)";
    b.addEventListener("click", function () { location.href = home + "/"; });
    document.body.appendChild(b);
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", add);
  else add();
})();`
}
