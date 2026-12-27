// How the things that tell a place are written.

// The emoji for the code of a country: the same two letters, in the alphabet for flags. Vatican City gets a church.
export const flag = (code) => {
  if (!/^[A-Z]{2}$/.test(code ?? "")) return "";
  if (code === "VA") return "⛪";
  return String.fromCodePoint(...[...code].map((letter) => 0x1f1e6 + letter.charCodeAt(0) - 65));
};

export const countryName = (code) => {
  try {
    return new Intl.DisplayNames("en", { type: "region" }).of(code);
  } catch (e) {
    return code;
  }
};

export const maxName = 100;

// A name as it is kept: one line, without spaces around it, and not too long.
export const cleanName = (name) =>
  [...name.split(/[\s\p{Cc}]+/u).filter(Boolean).join(" ")].slice(0, maxName).join("").trim();

// The codes are WMO 4677, as Open-Meteo uses them.
const emoji = ({ code, day }) => {
  if (code === 0) return day ? "☀️" : "🌙";
  if (code === 1) return day ? "🌤️" : "🌙";
  if (code === 2) return day ? "⛅" : "☁️";
  if (code === 3) return "☁️";
  if (code <= 48) return "🌫️";
  if (day && (code <= 57 || code === 80)) return "🌦️";
  if (code <= 67 || (code >= 80 && code <= 82)) return "🌧️";
  if (code <= 77 || code === 85 || code === 86) return "🌨️";
  return "⛈️";
};

const words = (code) => {
  if (code < 4) return ["clear", "mostly clear", "partly cloudy", "overcast"][code];
  if (code <= 48) return "fog";
  if (code <= 57) return "drizzle";
  if (code <= 67) return "rain";
  if (code <= 77 || code === 85 || code === 86) return "snow";
  return code <= 82 ? "showers" : "thunderstorm";
};

const points = ["N", "NE", "E", "SE", "S", "SW", "W", "NW"];

// Adding zero turns -0 into 0.
const whole = (n) => String(Math.round(n) + 0);

export const weatherText = (w, { fahrenheit, imperial }) => ({
  emoji: emoji(w),
  words: words(w.code),
  temperature: fahrenheit ? `${whole(w.tempC * 9 / 5 + 32)} °F` : `${whole(w.tempC)} °C`,
  wind: imperial ? `${whole(w.windKmh / 1.609344)} mph` : `${whole(w.windKmh)} km/h`,
  from: points[Math.floor((w.windFrom % 360 * 2 + 45) / 90) % 8],
  arrow: (w.windFrom + 180) % 360, // where it blows to
});
