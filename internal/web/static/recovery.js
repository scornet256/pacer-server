// The recovery code in the settings. The server does not have it, so this browser has to show it.
import { mine } from "./keys.js";

const box = document.querySelector("[data-recovery]");
const code = mine();
box.querySelectorAll(code ? "[data-has]" : "[data-lacks]").forEach((part) => { part.hidden = false; });
if (code) {
  const show = box.querySelector("[data-show]");
  const copy = box.querySelector("[data-copy]");
  const text = box.querySelector(".recovery-code");
  show.addEventListener("click", () => {
    const on = text.hidden;
    text.replaceChildren(...(on ? code.split("-").map((part) => Object.assign(document.createElement("span"), { textContent: part })) : []));
    text.hidden = !on;
    copy.hidden = !on;
    show.textContent = on ? "hide it" : "show my code";
  });
  copy.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(code);
      copy.textContent = "copied";
    } catch (e) {
      getSelection().selectAllChildren(text); // to copy by hand
    }
    setTimeout(() => { copy.textContent = "copy"; }, 2000);
  });
}
