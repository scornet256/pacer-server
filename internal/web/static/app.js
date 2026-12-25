(() => {
  const root = document.documentElement;
  const toggle = document.querySelector(".palette-toggle");
  const panel = document.getElementById("palette-panel");
  const options = [...panel.querySelectorAll(".palette-option")];
  if (!options.some((o) => o.dataset.palette === root.dataset.palette)) root.dataset.palette = "noctalia";

  // show the active palette, and give the browser chrome on phones its background
  const sync = () => {
    toggle.querySelector(".palette-name").textContent = root.dataset.palette;
    options.forEach((o) => o.setAttribute("aria-pressed", o.dataset.palette === root.dataset.palette));
    document.querySelector('meta[name="theme-color"]').content = getComputedStyle(root).getPropertyValue("--crust").trim();
  };
  const setOpen = (open) => {
    panel.hidden = !open;
    toggle.setAttribute("aria-expanded", open);
    if (open) options.find((o) => o.dataset.palette === root.dataset.palette)?.focus();
  };
  toggle.addEventListener("click", () => setOpen(panel.hidden));
  // the panel stays open after a pick, so palettes are easy to compare
  options.forEach((o) => o.addEventListener("click", () => {
    root.dataset.palette = o.dataset.palette;
    try { localStorage.setItem("palette", o.dataset.palette); } catch (e) { /* not kept */ }
    sync();
    document.dispatchEvent(new Event("palette"));
  }));
  panel.addEventListener("keydown", (e) => {
    const step = { ArrowDown: 1, j: 1, ArrowUp: -1, k: -1 }[e.key];
    if (step) {
      e.preventDefault();
      options[(options.indexOf(document.activeElement) + step + options.length) % options.length].focus();
    } else if (e.key === "Escape") {
      setOpen(false);
      toggle.focus();
    }
  });
  for (const type of ["click", "focusin"]) {
    document.addEventListener(type, (e) => { if (!panel.hidden && !e.target.closest(".palette")) setOpen(false); });
  }
  sync();

  // ask before anything that can't be undone
  document.querySelectorAll("form[data-confirm]").forEach((form) => form.addEventListener("submit", (e) => {
    if (form.dataset.sure) return;
    e.preventDefault();
    const dialog = document.createElement("dialog");
    dialog.className = "confirm";
    const text = document.createElement("p");
    text.textContent = form.dataset.confirm;
    const no = Object.assign(document.createElement("button"), { className: "button", textContent: "cancel" });
    const yes = Object.assign(document.createElement("button"), {
      className: "button is-danger", textContent: form.querySelector("button").textContent,
    });
    no.addEventListener("click", () => dialog.close());
    yes.addEventListener("click", () => { form.dataset.sure = "1"; form.submit(); });
    dialog.addEventListener("close", () => dialog.remove());
    const row = document.createElement("div");
    row.append(no, yes);
    dialog.append(text, row);
    document.body.append(dialog);
    dialog.showModal();
  }));

  // as many of the latest runs as fit beside the other tiles; on a phone the stylesheet keeps the first six
  const log = document.querySelector(".t-log .gitlog");
  if (log) {
    const wide = matchMedia("(min-width: 1000px)");
    const items = [...log.children];
    const fit = () => {
      items.forEach((li) => li.classList.remove("is-out", "is-last"));
      let count = Math.min(6, items.length);
      if (wide.matches) {
        log.classList.add("is-measuring");
        const heights = items.map((li) => li.offsetHeight);
        log.classList.remove("is-measuring");
        let room = log.clientHeight;
        count = 0;
        while (count < items.length && (room -= heights[count]) >= 0) count++;
        count = Math.max(1, count);
      }
      items.forEach((li, i) => li.classList.toggle("is-out", i >= count));
      items[count - 1].classList.add("is-last");
      document.querySelector(".log-count").textContent = count;
    };
    new ResizeObserver(fit).observe(log);
    document.fonts.ready.then(fit);
    fit();
  }

  // choices are saved in place, one after the other; the distance in the bar is the only thing here that changes with them
  const units = document.querySelector("form[data-in-place]");
  if (units) {
    let saving = Promise.resolve();
    const save = async () => {
      try {
        const answer = await fetch(units.action, { method: "POST", body: new URLSearchParams(new FormData(units)) });
        // Anything else, such as the login page, has to be seen.
        if (!answer.ok || new URL(answer.url).pathname !== "/settings") throw new Error("not saved");
        const page = new DOMParser().parseFromString(await answer.text(), "text/html");
        const total = page.querySelector(".odometer strong");
        if (total) document.querySelector(".odometer strong").textContent = total.textContent;
      } catch (e) {
        units.submit();
      }
    };
    units.addEventListener("change", () => { saving = saving.then(save); });
  }

  // a chosen file is sent right away
  document.querySelectorAll("form[data-instant]").forEach((form) => form.addEventListener("change", () => form.submit()));

  // just paired: show the runs once the phone has sent them
  if (document.querySelector("[data-wait-runs]")) {
    let tries = 60;
    const look = async () => {
      try {
        if ((await (await fetch("/", { cache: "no-store" })).text()).includes('class="gitlog')) {
          setTimeout(() => location.reload(), 2000); // the first one is in, the others follow quickly
          return;
        }
      } catch (e) { /* offline for a moment */ }
      if (--tries > 0) setTimeout(look, 3000);
    };
    setTimeout(look, 1500);
  }

  // the QR code was scanned with the camera: hand it on to the app
  const open = document.querySelector("[data-open-app]");
  if (open && location.hash.length > 1) {
    open.querySelector("a").href = `pacer:${location.href}`;
    open.hidden = false;
  }

  // the bars tell their week
  const tip = Object.assign(document.createElement("div"), { className: "tip", hidden: true });
  document.body.append(tip);
  document.querySelectorAll("[data-tip]").forEach((mark) => {
    const show = () => {
      const value = document.createElement("strong");
      value.textContent = mark.dataset.tip;
      tip.replaceChildren(value, mark.dataset.tipLabel);
      tip.hidden = false;
      const box = mark.getBoundingClientRect();
      const left = box.left + box.width / 2 - tip.offsetWidth / 2;
      tip.style.left = `${Math.max(8, Math.min(left, root.clientWidth - tip.offsetWidth - 8))}px`;
      tip.style.top = `${box.top - tip.offsetHeight - 6}px`;
    };
    const hide = () => { tip.hidden = true; };
    mark.addEventListener("pointerenter", show);
    mark.addEventListener("focus", show);
    mark.addEventListener("pointerleave", hide);
    mark.addEventListener("blur", hide);
  });
  addEventListener("scroll", () => { tip.hidden = true; }, { passive: true });
})();
