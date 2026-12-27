// Shows the QR code and follows it: waiting for the scan, then the digits to type, then on to the next page. On the way
// the key of the profile goes from the phone to this browser, or the other way round when a phone is added.
import { forget, keep, mineOrNew } from "./keys.js";
import { draw } from "./qr.js";
import { newLock, proofOf } from "./seal.js";

const box = document.querySelector("[data-link]");
const qr = box.querySelector(".qr");
const digits = box.querySelector(".digits");
const over = box.querySelector(".link-over");
const left = box.querySelector(".link-left .hc");
const pairing = box.dataset.link === "pair";
const end = Date.now() + box.dataset.seconds * 1000;
let finished = false;

const step = (name) => box.querySelectorAll("[data-step]").forEach((s) => s.classList.toggle("is-on", s.dataset.step === name));
const stop = (text) => {
  finished = true;
  digits.hidden = true;
  qr.style.display = "";
  qr.classList.add("is-over");
  if (text) over.querySelector("p").textContent = text;
  over.hidden = false;
  left.textContent = "";
};
const post = async (path, body) => {
  const answer = await fetch(path, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  if (!answer.ok) throw Object.assign(new Error(`${path} answered ${answer.status}`), { status: answer.status });
  return answer;
};

const follow = async (lock, own) => {
  let phoneKey;
  const poll = async () => {
    if (finished) return;
    try {
      const status = await (await fetch("/link/status", { cache: "no-store" })).json();
      if (status.state === "expired") return stop();
      if (status.state === "scanned" && !phoneKey) {
        // The digits come after the box, so the phone always gets the key along with its answer.
        if (own) await post("/link/box", { box: await lock.give(status.publicKey, own.code), proof: own.proof });
        phoneKey = status.publicKey;
        qr.style.display = "none";
        digits.hidden = false;
        digits.setAttribute("aria-label", status.code.split("").join(" "));
        digits.replaceChildren(...status.code.split("").map((d) => Object.assign(document.createElement("span"), { textContent: d })));
        step("scanned");
      }
      if (status.state === "done") {
        finished = true;
        step("done");
        keep(own ?? await proofOf(await lock.take(phoneKey, status.box)));
        location.replace(status.next);
        return;
      }
    } catch (e) {
      if (e.status) return stop("That did not work."); // otherwise offline for a moment: try again
    }
    setTimeout(poll, 1200);
  };
  poll();
};

const tick = () => {
  if (finished) return;
  const seconds = Math.max(0, Math.round((end - Date.now()) / 1000));
  left.textContent = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")} left`;
  if (seconds === 0) return stop();
  setTimeout(tick, 1000);
};

const start = async () => {
  if (!globalThis.crypto?.subtle) return stop("This needs HTTPS.");
  if (!pairing) forget(); // of whoever was logged in before
  const own = pairing ? await mineOrNew() : undefined;
  if (own === null) {
    return stop("This browser does not have the key of your routes. Log out, and log in with your phone or your recovery code.");
  }
  const lock = await newLock();
  await post("/link/key", { publicKey: lock.publicKey });
  const address = `${box.dataset.address}.${lock.secret}`;
  draw(qr, address);
  box.querySelector(".link-app a").href = `pacer:${address}`;
  follow(lock, own);
  tick();
};
start().catch(() => stop("That did not work."));

// ---------- the recovery code ----------

const form = document.querySelector("[data-recover]");
form?.addEventListener("submit", async (e) => {
  e.preventDefault();
  const said = form.querySelector("[role=alert]");
  said.textContent = "";
  const mine = await proofOf(form.elements.code.value);
  if (!mine) {
    said.textContent = "There is a typing error in that code.";
    return;
  }
  try {
    const { next } = await (await post("/recover", { proof: mine.proof })).json();
    keep(mine);
    location.replace(next);
  } catch (problem) {
    said.textContent = problem.status === 404 ? "No profile on this server has that code." : "The server cannot be reached.";
  }
});
