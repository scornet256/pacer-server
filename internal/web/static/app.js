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
  document.addEventListener("submit", (e) => {
    const form = e.target;
    const question = e.submitter?.dataset.confirm || form.dataset.confirm;
    if (!question || form.dataset.sure) return;
    e.preventDefault();
    const dialog = document.createElement("dialog");
    dialog.className = "confirm";
    const text = document.createElement("p");
    text.textContent = question;
    const no = Object.assign(document.createElement("button"), { className: "button", textContent: "cancel" });
    const yes = Object.assign(document.createElement("button"), {
      className: "button is-danger", textContent: e.submitter?.textContent || "yes",
    });
    no.addEventListener("click", () => dialog.close());
    yes.addEventListener("click", () => { form.dataset.sure = "1"; form.requestSubmit(e.submitter); });
    dialog.addEventListener("close", () => dialog.remove());
    const row = document.createElement("div");
    row.append(no, yes);
    dialog.append(text, row);
    document.body.append(dialog);
    dialog.showModal();
  });

  // ticking runs: on the runs page after "select", in the trash always
  const picker = document.querySelector("[data-picker]");
  const boxes = picker ? [...picker.querySelectorAll('input[name="run"]')] : [];
  if (boxes.length) {
    const start = document.querySelector("[data-pick]");
    const all = picker.querySelector("[data-pick-all]");
    const update = () => {
      const count = boxes.filter((b) => b.checked).length;
      all.checked = count === boxes.length;
      all.indeterminate = count > 0 && count < boxes.length;
      picker.querySelector("[data-pick-count]").textContent = count ? `${count} selected` : "";
      picker.querySelectorAll("[data-pick-go]").forEach((b) => { b.disabled = count === 0; });
    };
    const setPicking = (on) => {
      picker.classList.toggle("is-picking", on);
      start.setAttribute("aria-pressed", on);
      if (!on) boxes.forEach((b) => { b.checked = false; });
      update();
    };
    picker.addEventListener("change", (e) => {
      if (e.target === all) boxes.forEach((b) => { b.checked = all.checked; });
      update();
    });
    if (start) {
      start.hidden = false;
      start.addEventListener("click", () => setPicking(!picker.classList.contains("is-picking")));
      picker.querySelector("[data-pick-off]").addEventListener("click", () => { setPicking(false); start.focus(); });
      document.addEventListener("keydown", (e) => {
        if (e.key === "Escape" && picker.classList.contains("is-picking")) setPicking(false);
      });
      // while selecting, a run is ticked instead of opened
      picker.addEventListener("click", (e) => {
        const row = e.target.closest("a.run-row");
        if (!row || !picker.classList.contains("is-picking") || e.ctrlKey || e.metaKey) return;
        e.preventDefault();
        const box = row.parentElement.querySelector("input");
        box.checked = !box.checked;
        update();
      });
    }
    // coming back with the back button can bring old ticks along
    addEventListener("pageshow", () => (start ? setPicking(false) : update()));
    update();
  }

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

  // choices are saved in place, one after the other; the distance in the bar and the dates below change with them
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
        const dates = page.querySelectorAll("[data-date]");
        document.querySelectorAll("[data-date]").forEach((el, i) => { if (dates[i]) el.textContent = dates[i].textContent; });
      } catch (e) {
        units.submit();
      }
    };
    units.addEventListener("change", () => { saving = saving.then(save); });
  }

  // renaming a run: start typing right away, and Escape changes nothing
  const rename = document.querySelector("[data-rename]");
  if (rename) {
    const name = rename.querySelector("input");
    rename.addEventListener("toggle", () => { if (rename.open) name.select(); });
    name.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      name.value = name.defaultValue;
      rename.open = false;
      rename.querySelector("summary").focus();
    });
  }

  // the key of the routes does not stay behind in a browser that logs out
  document.querySelectorAll('form[action="/logout"], form[action="/settings/profile/delete"]').forEach((form) => {
    form.addEventListener("submit", () => {
      if (!form.dataset.confirm || form.dataset.sure) localStorage.removeItem("pacer-key");
    });
  });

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

  // a login link: the code in it is only for the form
  const enter = document.querySelector("[data-enter]");
  if (enter && location.hash.length > 1) {
    enter.elements.code.value = location.hash.slice(1);
    enter.elements.code.hidden = true;
    history.replaceState(null, "", location.pathname);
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
