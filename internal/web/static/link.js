// Follows the QR code: waiting for the scan, then the digits to type, then on to the next page.
(() => {
  const box = document.querySelector("[data-link]");
  const qr = box.querySelector(".qr");
  const digits = box.querySelector(".digits");
  const over = box.querySelector(".link-over");
  const left = box.querySelector(".link-left .hc");
  const end = Date.now() + box.dataset.seconds * 1000;
  let finished = false;

  const step = (name) => box.querySelectorAll("[data-step]").forEach((s) => s.classList.toggle("is-on", s.dataset.step === name));
  const expire = () => {
    finished = true;
    digits.hidden = true;
    qr.removeAttribute("hidden");
    qr.classList.add("is-over");
    over.hidden = false;
    left.textContent = "";
  };
  const poll = async () => {
    if (finished) return;
    try {
      const status = await (await fetch("/link/status", { cache: "no-store" })).json();
      if (status.state === "expired") return expire();
      if (status.state === "scanned" && digits.hidden) {
        qr.style.display = "none";
        digits.hidden = false;
        digits.setAttribute("aria-label", status.code.split("").join(" "));
        digits.replaceChildren(...status.code.split("").map((d) => Object.assign(document.createElement("span"), { textContent: d })));
        step("scanned");
      }
      if (status.state === "done") {
        finished = true;
        step("done");
        location.replace(status.next);
        return;
      }
    } catch (e) { /* offline for a moment: try again */ }
    setTimeout(poll, 1200);
  };
  const tick = () => {
    if (finished) return;
    const seconds = Math.max(0, Math.round((end - Date.now()) / 1000));
    left.textContent = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")} left`;
    if (seconds === 0) return expire();
    setTimeout(tick, 1000);
  };
  poll();
  tick();
})();
