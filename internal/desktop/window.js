// Runs on every page in the window of the program. A browser does not need it.
(() => {
  let signingIn = false;
  const follow = event => {
    const link = event.target instanceof Element && event.target.closest("a[href]");
    if (!link || event.button > 1) return;
    const address = new URL(link.href.baseVal ?? link.href, location.href);
    // Other sites belong in the browser, where the person is signed in. Google
    // does not even let anybody sign in from a window like this one.
    const google = address.origin === location.origin && address.pathname === "/connect/google";
    if (address.origin === location.origin && !google) {
      if (event.button === 0 && !event.ctrlKey && !event.shiftKey) return;
      location.assign(address); // one window is enough
    } else if (/^https?:$/.test(address.protocol)) {
      signingIn ||= google;
      window.chrome.webview.postMessage("open " + address.href);
    }
    event.preventDefault();
  };
  addEventListener("click", follow, true);
  addEventListener("auxclick", follow, true);
  addEventListener("focus", () => { if (signingIn) location.assign("/connect"); });
})();
