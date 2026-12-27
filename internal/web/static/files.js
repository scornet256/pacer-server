// Backing up and restoring: the buttons in the settings, on the login page and on the page of a run.
import { isRun, read, whole, wholeExport } from "./backup.js";
import { keep, mine, missing, opener, sealer } from "./keys.js";
import { split } from "./parts.js";
import { newCode, proofOf } from "./seal.js";

const noKey = "This browser does not have the key of your routes. Log out, and log in with your phone or your recovery code.";

const ask = async (path, method = "GET", body = undefined) => {
  const answer = await fetch(path, {
    method, body: body && JSON.stringify(body), headers: body ? { "Content-Type": "application/json" } : {}, cache: "no-store",
  });
  if (!answer.ok || answer.redirected) {
    const { error } = await answer.json().catch(() => ({}));
    throw Object.assign(new Error(`${path} answered ${answer.status}`), { status: answer.status, reason: error });
  }
  return answer;
};

const save = (content, name) => {
  const link = Object.assign(document.createElement("a"), {
    href: URL.createObjectURL(new Blob([content], { type: "application/json" })), download: name,
  });
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(link.href), 60_000);
};

// Where the button says what goes on. It gets its own text back.
const busy = async (button, work) => {
  const label = button.querySelector("span") ?? button;
  const text = label.textContent;
  const said = button.closest("section").querySelector("[data-said]");
  const say = (now) => { label.textContent = now; };
  button.classList.add("is-busy");
  if (said) said.hidden = true;
  try {
    await work(say);
  } catch (e) {
    console.warn(e);
    if (said) {
      said.textContent = e.reason === "key" ? noKey : "That did not work. Is the server there?";
      said.hidden = false;
    }
  } finally {
    say(text);
    button.classList.remove("is-busy");
  }
};

const today = () => {
  const now = new Date();
  return [now.getFullYear(), now.getMonth() + 1, now.getDate()].map((n) => String(n).padStart(2, "0")).join("-");
};

document.querySelectorAll("[data-export]").forEach((button) => button.addEventListener("click", () => busy(button, async (say) => {
  say("exporting…");
  const all = await (await ask("/settings/export")).json();
  save(await wholeExport(all, await opener()), `pacer-runs-${today()}.json`);
})));

document.querySelectorAll("[data-download]").forEach((button) => button.addEventListener("click", () => busy(button, async () => {
  const id = button.dataset.download;
  const run = await (await ask(`/runs/${id}/sealed`)).json();
  save(JSON.stringify(await whole(run, await opener())), `pacer-run-${id}.json`);
})));

const atOnce = 4;

// Sends the runs of a file that the server does not have. Gives what the page after it tells about that.
const send = async ({ runs, units }, code, isDemo, say) => {
  const good = runs.filter(isRun);
  const wanted = good.filter((r) => isDemo || !r.demo);
  let refused = runs.length - good.length;
  const answer = await (await ask("/settings/import", "POST", { ids: wanted.map((r) => r.id), units })).json();
  const todo = new Map(wanted.map((r) => [r.id, r]));
  const next = answer.new.values();
  const { countryAt, load } = await import("./countries.js");
  const borders = answer.new.length ? await load() : [];
  const seal = await sealer(code);
  let added = answer.back;
  let done = 0;
  const work = async () => {
    for (const id of next) {
      const run = todo.get(id);
      const { lat, lon } = run.track;
      const { open, place, route } = split(run, lat.length ? countryAt(borders, lat[0], lon[0]) : undefined);
      try {
        await ask(`/settings/import/${id}`, "PUT", {
          schema: "pacer.sealed/v1", open, place: await seal("place", id, place), route: await seal("route", id, route),
        });
        added++;
      } catch (e) {
        if (e.status !== 422) throw e;
        refused++;
      }
      say(`${++done} of ${answer.new.length}`);
    }
  };
  await Promise.all(Array.from({ length: atOnce }, work));
  return `${added}.${answer.known}.${refused}${answer.units ? ".units" : ""}${wanted.length < good.length ? ".demo" : ""}`;
};

const chosen = (form, page, work) => {
  const input = form.querySelector("input[type=file]");
  form.addEventListener("submit", (e) => e.preventDefault());
  input.addEventListener("change", async () => {
    const [file] = input.files;
    if (!file) return;
    await busy(form.querySelector("label"), async (say) => {
      say("reading…");
      let result;
      try {
        result = await work(await read(file), say);
      } catch (e) {
        if (!["broken", "other", "demo", "full", "busy"].includes(e.reason)) throw e;
        result = e.reason;
      }
      location.assign(result.includes(".") ? `/settings?import=${result}` : `${page}?import=${result}`);
    });
    input.value = "";
  });
};

const importing = document.querySelector("[data-import]");
if (importing) {
  chosen(importing, "/settings", (file, say) => {
    if (missing() || !mine()) throw Object.assign(new Error("no key"), { reason: "key" });
    return send(file, mine(), Boolean(document.body.dataset.code), say);
  });
}

const restoring = document.querySelector("[data-restore]");
if (restoring) {
  chosen(restoring, "/login", async (file, say) => {
    const good = file.runs.filter(isRun);
    if (!good.some((r) => !r.demo)) throw Object.assign(new Error("no runs"), { reason: good.length ? "demo" : "other" });
    const own = await proofOf(await newCode());
    await ask("/restore", "POST", { proof: own.proof });
    keep(own);
    return send(file, own.code, false, say);
  });
}
