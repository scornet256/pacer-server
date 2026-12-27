// The recovery code in the settings. The server does not have it, so this browser has to show it.
import { mine } from "./keys.js";

const show = document.querySelector("[data-show]");
const part = document.querySelector("#recovery");
const code = part.dataset.example || mine(); // a demo has none
if (code) {
  const text = part.querySelector(".recovery-code");
  const copy = part.querySelector("[data-copy]");
  show.hidden = false;
  show.addEventListener("click", () => {
    const on = part.hidden;
    text.replaceChildren(...(on ? code.split("-").map((piece) => Object.assign(document.createElement("span"), { textContent: piece })) : []));
    part.hidden = !on;
    show.setAttribute("aria-expanded", on);
    show.textContent = on ? "hide recovery code" : "show recovery code";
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
} else {
  document.querySelector("[data-lacks]").hidden = false;
}
