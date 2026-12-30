// Package ui renders the public pages with elem-go. It takes plain view data
// and never reads the database; every user value is rendered as text.
package ui

import (
	"fmt"
	"strings"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	"github.com/kradalby/kra/assets"
	"github.com/kradalby/kra/htmx"
	"github.com/kradalby/kra/htmxjs"
	"github.com/kradalby/kra/seo"
)

// SiteName is the brand. The venue is data, so the quiz can move.
const SiteName = "Leiden Pub Quiz"

// Site is what every page needs.
type Site struct {
	Assets *assets.Set
	// BaseURL is the public origin without a trailing slash.
	BaseURL string
	// Umami is off when either is empty.
	UmamiScript string
	UmamiSiteID string
}

// Nav names the page a header link points at, to mark it current.
type Nav string

const (
	NavBoard Nav = "leaderboard"
	NavMusic Nav = "music"
	NavNone  Nav = ""
)

// htmx 4: no indicator CSS (the CSP has no 'unsafe-inline' styles) and no
// settle delay.
const htmxConfig = `{"includeIndicatorCSS":false,"defaultSettleDelay":0}`

// Shared across pages; attrs has no constant for inputmode.
const (
	stackClass = "flex flex-col gap-3"
	boldClass  = "font-semibold"
	inputMode  = "inputmode"
)

// Page wraps a page body in the document.
func Page(site Site, meta seo.Meta, nav Nav, body ...elem.Node) (*elem.Element, error) {
	meta = withSite(meta)

	tags, err := seo.Tags(site.BaseURL, meta)
	if err != nil {
		return nil, err
	}

	head := []elem.Node{
		elem.Meta(attrs.Props{attrs.Charset: "utf-8"}),
		elem.Meta(attrs.Props{attrs.Name: "viewport", attrs.Content: "width=device-width, initial-scale=1"}),
	}
	head = append(head, tags...)
	head = append(head,
		elem.Meta(attrs.Props{attrs.Name: "theme-color", attrs.Content: "#faf8f4"}),
		elem.Meta(attrs.Props{attrs.Name: "htmx-config", attrs.Content: htmxConfig}),
		elem.Link(attrs.Props{attrs.Rel: "icon", attrs.Href: site.Assets.URL("favicon.svg"), attrs.Type: "image/svg+xml"}),
	)

	// The faces every page shows in its header; Caveat loads on use.
	for _, u := range site.Assets.FontURLs("site.css") {
		if !strings.Contains(u, "/Caveat.woff2") {
			head = append(head, elem.Link(attrs.Props{
				attrs.Rel: "preload", attrs.Href: u, "as": "font", attrs.Type: "font/woff2", "crossorigin": "",
			}))
		}
	}

	head = append(head,
		elem.Link(attrs.Props{attrs.Rel: "stylesheet", attrs.Href: site.Assets.URL("site.css")}),
		htmxjs.Script(),
	)

	if site.UmamiScript != "" && site.UmamiSiteID != "" {
		head = append(head, elem.Script(attrs.Props{
			attrs.Src: site.UmamiScript, attrs.Defer: "true", "data-website-id": site.UmamiSiteID,
		}))
	}

	return elem.Html(attrs.Props{attrs.Lang: "en"},
		elem.Head(nil, head...),
		elem.Body(attrs.Props{attrs.Class: "min-h-screen antialiased"},
			elem.A(attrs.Props{
				attrs.Href:  "#content",
				attrs.Class: "sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-10 focus:rounded-lg focus:bg-ink focus:px-4 focus:py-2 focus:text-paper",
			}, elem.Text("Skip to content")),
			header(nav),
			elem.Div(attrs.Props{attrs.ID: "content"}, body...),
			footer(),
		),
	), nil
}

func header(nav Nav) elem.Node {
	link := func(href, label string, n Nav) elem.Node {
		p := attrs.Props{attrs.Href: href, attrs.Class: "p-3 text-ink no-underline hover:text-red"}
		if n != NavNone && n == nav {
			p[attrs.Class] = "p-3 font-semibold text-red no-underline"
			p["aria-current"] = "page"
		}

		return elem.A(p, elem.Text(label))
	}

	return elem.Header(attrs.Props{attrs.Class: "mx-auto flex max-w-[1080px] flex-wrap items-center justify-between gap-4 px-4 py-4 sm:px-6"},
		elem.A(attrs.Props{attrs.Href: "/", attrs.Class: "font-display flex items-center gap-2.5 text-2xl font-semibold text-ink no-underline hover:text-ink"},
			logo(),
			elem.Text(SiteName),
		),
		elem.Nav(attrs.Props{attrs.AriaLabel: "Main", attrs.Class: "-mx-3 flex flex-wrap text-[15px]"},
			link("/#format", "Format", NavNone),
			link("/leaderboard", "Leaderboard", NavBoard),
			link("/music", "Music rounds", NavMusic),
			link("/#visit", "Location", NavNone),
		),
	)
}

func logo() elem.Node {
	return elem.Span(attrs.Props{
		attrs.AriaHidden: "true",
		attrs.Class:      "inline-flex size-[34px] items-center justify-center rounded-full border-2 border-ink text-xl italic text-red",
	}, elem.Text("?"))
}

func footer() elem.Node {
	return elem.Footer(attrs.Props{attrs.Class: "border-t border-line"},
		elem.Div(attrs.Props{attrs.Class: "mx-auto flex max-w-[1080px] flex-wrap justify-between gap-3 px-4 py-6 text-sm text-muted sm:px-6"},
			elem.Span(nil, elem.Text(SiteName+". Run by a dedicated group of quiz enthusiasts.")),
		),
	)
}

// withSite fills in what every page's meta shares.
func withSite(m seo.Meta) seo.Meta {
	m.SiteName = SiteName
	m.Locale = "en_GB"

	return m
}

// container is the page's centred column.
func container(class string, children ...elem.Node) *elem.Element {
	return elem.Main(attrs.Props{attrs.Class: "mx-auto flex max-w-[1080px] flex-col px-4 sm:px-6 " + class}, children...)
}

func h1(children ...elem.Node) elem.Node {
	return elem.H1(attrs.Props{attrs.Class: "font-display m-0 text-[clamp(40px,5.5vw,64px)] leading-[1.02] font-medium"}, children...)
}

func h2(text string) elem.Node {
	return elem.H2(attrs.Props{attrs.Class: "font-display m-0 text-[32px] font-medium sm:text-[40px]"}, elem.Text(text))
}

func em(text string) elem.Node {
	return elem.Em(attrs.Props{attrs.Class: "text-red"}, elem.Text(text))
}

// pillLink is a toggle button that is a plain link without JS and swaps
// target in place with htmx, pushing the URL so Back works. The id lets htmx
// give focus back to it after the swap.
func pillLink(id, href, label, target string, on bool) elem.Node {
	class := "inline-flex min-h-10 items-center rounded-full px-4 text-[15px] font-semibold no-underline "
	if on {
		class += "bg-ink text-paper hover:text-paper"
	} else {
		class += "text-ink hover:text-red"
	}

	p := htmx.HX{Get: href, Target: target, Swap: "outerHTML", PushURL: "true"}.Apply(attrs.Props{
		attrs.ID:    id,
		attrs.Href:  href,
		attrs.Class: class,
	})
	if on {
		p["aria-current"] = "true"
	}

	return elem.A(p, elem.Text(label))
}

// external is a link that leaves the site.
func external(href, class string, children ...elem.Node) elem.Node {
	return elem.A(attrs.Props{attrs.Href: href, attrs.Class: class, attrs.Rel: "noopener"}, children...)
}

// NotFound is the 404 page.
func NotFound(site Site) (*elem.Element, error) {
	return Page(site, seo.Meta{Title: "Not found", NoIndex: true}, NavNone,
		container("gap-6 pt-10 pb-20",
			h1(elem.Text("Not found")),
			elem.P(attrs.Props{attrs.Class: "m-0 text-lg text-body"},
				elem.Text("This page does not exist. "),
				elem.A(attrs.Props{attrs.Href: "/"}, elem.Text("Go to the front page")),
				elem.Text("."),
			),
		),
	)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}

	return fmt.Sprintf("%d %s", n, many)
}
