package htmlcss

import "sync"

// The user-agent stylesheet as CSS (RFC 0006 P7, audit 05 S10), written
// for qui after HTML §15 Rendering — not a copy of any browser's sheet.
// uaBaseCSS applies to every document; uaWebCSS adds the browser-compat
// values (Chrome's control metrics, nested lists, abbr[title]) for web
// documents. Matched declarations join the cascade at tier 0 with zero
// specificity, in source order, ahead of the framework sheet — so any
// framework or author rule overrides them, as before.
//
// Display defaults stay in defaultDisplay: the box tree builder reads
// them for nodes the cascade never styles.

const uaBaseCSS = `
[hidden] { display: none }
input[type=hidden i] { display: none !important }
audio:not([controls]) { display: none !important }
dialog:not([open]) { display: none }

body { margin: 8px }
h1 { font-size: 2em; font-weight: bold; margin: 0.67em 0 }
h2 { font-size: 1.5em; font-weight: bold; margin: 0.83em 0 }
h3 { font-size: 1.17em; font-weight: bold; margin: 1em 0 }
h4 { font-weight: bold; margin: 1.33em 0 }
h5 { font-size: 0.83em; font-weight: bold; margin: 1.67em 0 }
h6 { font-size: 0.67em; font-weight: bold; margin: 2.33em 0 }
p, dl, pre { margin: 1em 0 }
ul, ol, menu { margin: 1em 0; padding-left: 40px }
dd { margin-left: 40px }
figure, blockquote { margin: 1em 40px }
hr { margin: 0.5em 0 }
fieldset { border: 2px solid #c0c0c0; padding: 0.35em 0.75em 0.625em; margin: 0 2px }
legend { padding: 0 2px }

b, strong { font-weight: bolder }
em, i, cite, dfn, var, address { font-style: italic }
code, kbd, samp, tt, pre { font-family: monospace }
pre { white-space: pre }
big { font-size: 1.2em }
small { font-size: 0.8333em }
sup { vertical-align: super; font-size: smaller }
sub { vertical-align: sub; font-size: smaller }
nobr { white-space: nowrap }
mark { background-color: yellow; color: black }
a[href] { color: #0000ee; text-decoration: underline; cursor: pointer }
s, del, strike { text-decoration: line-through }
ins, u { text-decoration: underline }

table { border-spacing: 2px; box-sizing: border-box }
thead, tbody, tfoot { vertical-align: middle }
tr { vertical-align: inherit }
td { padding: 1px; vertical-align: inherit }
th { font-weight: bold; text-align: center; padding: 1px; vertical-align: inherit }
caption { text-align: center }

button, input[type=submit], input[type=reset], input[type=button], input[type=file], input[type=color] {
	padding: 2px 7px; background-color: #efefef; border: 1px solid #767676; border-radius: 3px;
	text-align: center; box-sizing: border-box; font-size: 13.3333px; line-height: normal
}
input, textarea { font-size: 13.3333px; line-height: normal }
select { font-size: 13.3333px; line-height: normal; box-sizing: border-box }
input[type=checkbox], input[type=radio] { margin: 3px 3px 3px 4px; box-sizing: border-box }
`

const uaWebCSS = `
:is(ul, ol, menu) :is(ul, ol, menu) { margin: 0 }
abbr[title] { text-decoration: underline dotted }
button, input[type=submit], input[type=reset], input[type=button], input[type=file], input[type=color] {
	padding: 1px 6px; border: 2px solid #767676; font-family: Arial
}
input:not([type=submit], [type=reset], [type=button], [type=file], [type=color], [type=checkbox], [type=radio], [type=image]) {
	font-family: Arial; padding: 1px 2px; border: 2px solid #767676
}
select { font-family: Arial; border: 1px solid #767676; padding: 0 }
input[type=image] { cursor: pointer }
`

var uaSheets struct {
	once      sync.Once
	base, web *Stylesheet
}

func uaStylesheets() (*Stylesheet, *Stylesheet) {
	uaSheets.once.Do(func() {
		uaSheets.base = ParseCSS(uaBaseCSS)
		uaSheets.web = ParseCSS(uaWebCSS)
	})
	return uaSheets.base, uaSheets.web
}

// uaDecls returns the UA declarations matching n in cascade order.
func uaDecls(n *Node, web bool) []matchedDecl {
	base, webSheet := uaStylesheets()
	var out []matchedDecl
	add := func(sheet *Stylesheet) {
		for _, ri := range sheet.candidateRules(n) {
			rule := &sheet.Rules[ri]
			for _, sel := range rule.Selectors {
				if sel.matches(n, selectorState{}) {
					for _, d := range rule.Declarations {
						out = append(out, matchedDecl{decl: d, tier: 0})
					}
					break
				}
			}
		}
	}
	add(base)
	if web {
		add(webSheet)
	}
	return out
}
