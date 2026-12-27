// Fills in what tells a place in the lists of runs: the flag, the name and the shape of the route. The server only has
// those sealed.
import { missing, opener } from "./keys.js";
import { countryName, flag } from "./place.js";

const fill = (row, { country, name, outline }) => {
  const slot = row.querySelector("[data-flag]");
  if (slot && flag(country)) {
    slot.textContent = flag(country);
    slot.title = countryName(country);
    slot.setAttribute("aria-label", slot.title);
    slot.hidden = false;
  }
  const label = row.querySelector("[data-name]");
  if (label && name) {
    label.textContent = name;
    label.classList.add("is-named");
  }
  if (outline) row.querySelector(".shape path")?.setAttribute("d", outline);
};

if (missing()) document.querySelector("[data-no-key]").hidden = false;
const open = await opener();
await Promise.all([...document.querySelectorAll("[data-run][data-place]")].map(async (row) => {
  try {
    if (open && row.dataset.place) fill(row, await open("place", row.dataset.run, row.dataset.place));
  } catch (e) {
    console.warn("a run does not open", row.dataset.run, e); // it was sealed with another key, or damaged
  }
}));
