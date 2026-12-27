import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { gunzipSync } from "node:zlib";
import { countryAt, parse } from "../static/countries.js";
import { cleanName, countryName, flag, weatherText } from "../static/place.js";

test("finds the country of a place", () => {
  const all = parse(gunzipSync(readFileSync(new URL("../static/borders/borders.bin.gz", import.meta.url))));
  for (const [place, lat, lon, want] of [
    ["Amsterdam", 52.3615, 4.8800, "NL"],
    ["the beach of Zandvoort", 52.3750, 4.5230, "NL"],
    ["Nijmegen", 51.8290, 5.8690, "NL"],
    ["Kleve, just over the border", 51.7880, 6.1390, "DE"],
    ["Paris", 48.8635, 2.3270, "FR"],
    ["Oslo", 59.91, 10.75, "NO"],
    ["Lesotho, inside South Africa", -29.6, 28.2, "LS"],
    ["Cape Town", -33.9000, 18.4080, "ZA"],
    ["Vatican City", 41.9034, 12.4530, "VA"],
    ["Monaco", 43.7385, 7.4246, "MC"],
    ["Singapore", 1.2868, 103.8545, "SG"],
    ["Hong Kong", 22.2820, 114.1580, "HK"],
    ["Honolulu", 21.2710, -157.8220, "US"],
    ["the Golden Gate Bridge", 37.8200, -122.4785, "US"],
    ["Auckland", -36.8430, 174.7660, "NZ"],
    ["Fiji", -17.7765, 177.4356, "FJ"],
    ["the middle of the Atlantic", 30, -40, undefined],
    ["null island", 0, 0, undefined],
  ]) assert.equal(countryAt(all, lat, lon), want, place);
});

test("flags and names of countries", () => {
  assert.equal(flag("NL") + countryName("NL"), "🇳🇱Netherlands");
  assert.equal(flag("VA"), "⛪");
  for (const none of [undefined, "", "N", "nl", "<b>"]) assert.equal(flag(none), "");
});

test("a name is one line, and not too long", () => {
  assert.equal(cleanName("  with\tmy \n dad\u0000 "), "with my dad");
  assert.equal(cleanName(" \n "), "");
  assert.equal(cleanName("🏃".repeat(200)), "🏃".repeat(100));
});

test("the weather in words", () => {
  const w = { code: 2, tempC: -0.4, windKmh: 16.1, windFrom: 350, day: true };
  assert.deepEqual(weatherText(w, {}), { emoji: "⛅", words: "partly cloudy", temperature: "0 °C", wind: "16 km/h", from: "N", arrow: 170 });
  const odd = weatherText({ ...w, code: 95, windFrom: 225 }, { fahrenheit: true, imperial: true });
  assert.deepEqual(odd, { emoji: "⛈️", words: "thunderstorm", temperature: "31 °F", wind: "10 mph", from: "SW", arrow: 45 });
  for (const [code, day, emoji, words] of [
    [0, false, "🌙", "clear"], [45, true, "🌫️", "fog"], [53, true, "🌦️", "drizzle"], [53, false, "🌧️", "drizzle"],
    [63, true, "🌧️", "rain"], [73, true, "🌨️", "snow"], [80, true, "🌦️", "showers"], [82, true, "🌧️", "showers"], [86, true, "🌨️", "snow"],
  ]) assert.deepEqual([weatherText({ ...w, code, day }, {}).emoji, weatherText({ ...w, code, day }, {}).words], [emoji, words]);
});
