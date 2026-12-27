package web

import "html/template"

// The line icons of simoncor.net, plus a few in the same style.
var icons = map[string]string{
	"home":    `<path d="M4 11 12 4l8 7v8a1 1 0 0 1-1 1h-4v-6H9v6H5a1 1 0 0 1-1-1z"/>`,
	"runs":    `<path d="M3 12h4l3-7 4 14 3-7h4"/>`,
	"sliders": `<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>`,
	"phone":   `<rect x="7" y="3" width="10" height="18" rx="2"/><path d="M11 18h2"/>`,
	"branch":  `<circle cx="7" cy="5" r="2"/><circle cx="7" cy="19" r="2"/><circle cx="17" cy="7" r="2"/><path d="M7 7v10M17 9c0 4-10 2-10 6"/>`,
	"restore": `<path d="M12 4v10M8 10l4 4 4-4M5 19h14"/>`,
	"trash":   `<path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5"/>`,
	"exit":    `<path d="M10 4H5v16h5M9 12h11M16 8l4 4-4 4"/>`,
	"pencil":  `<path d="M4 20l1-4.5L16.5 4 20 7.5 8.5 19zM14 6.5l3.5 3.5"/>`,
	"key":     `<circle cx="8" cy="15" r="4"/><path d="M11 12l8.500-8.500M16 7l3 3M13.500 9.500l2 2"/>`,
	"look":    `<path d="M2.5 12S6 5.5 12 5.500 21.500 12 21.500 12 18 18.500 12 18.500 2.500 12 2.500 12z"/><circle cx="12" cy="12" r="2.500"/>`,
	"screen":  `<rect x="3" y="5" width="18" height="12" rx="1.500"/><path d="M9 21h6"/>`,
}

func icon(name string) template.HTML {
	//nolint:gosec // fixed text from the map above
	return template.HTML(`<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" ` +
		`stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + icons[name] + `</svg>`)
}
