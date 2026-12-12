// The "Starting..." page asks the desktop app for the message to show, such
// as which process it waits for, until the app has started. The client UI
// then answers /starting/status instead, with no status, and the page loads
// the UI. The app also loads it itself; this is in case that load is lost.
(() => {
  const status = document.getElementById("status");
  const poll = async () => {
    try {
      const resp = await fetch("/starting/status", { cache: "no-store" });
      const type = resp.headers.get("Content-Type") || "";
      if (!resp.ok || !type.startsWith("application/json")) {
        window.location.replace("/");
        return;
      }
      const body = await resp.json();
      status.textContent = body.message || "";
    } catch (_) {
      // The window is closing, or the app is between handlers: try again.
    }
    setTimeout(poll, 250);
  };
  setTimeout(poll, 250);
})();
