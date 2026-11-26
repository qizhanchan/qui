package htmlcss

import (
	"slices"
	"sort"
	"strings"

	"github.com/qizhanchan/qui/htmlcss/internal/csssyntax"
	"github.com/qizhanchan/qui/htmlcss/internal/selector"
)

// The stylesheet front end: css-syntax-3 parses the source into a rule
// tree (htmlcss/internal/csssyntax), and this file turns the tree into the
// engine's Stylesheet — style rules with their selectors and validated
// declarations, conditional group rules evaluated, layers ranked, nested
// rules (css-nesting-1) expanded in source order.

// parseCSSIn parses a stylesheet for a document's viewport: @media and
// vw / vh units evaluate against vp.
func parseCSSIn(src string, vp viewportSize) *Stylesheet {
	if vp[0] <= 0 {
		vp[0] = defaultViewportWidth
	}
	if vp[1] <= 0 {
		vp[1] = defaultViewport()[1]
	}
	sheet := &Stylesheet{}
	ctx := &cssParseCtx{viewportW: vp[0], viewportH: vp[1], layers: map[string]int{}}
	ss := csssyntax.ParseStylesheet(src, nil)
	ctx.src = ss.Source
	ctx.rules(ss.Rules, sheet, 0, nil)
	ctx.rankLayers(sheet)
	sheet.layered = len(ctx.layerNames) > 0 || ctx.anonLayer > 0
	return sheet
}

// text returns the source text of component values, comments removed
// (the engine's value code reads declaration text).
func (c *cssParseCtx) text(vs []csssyntax.ComponentValue) string {
	if len(vs) == 0 {
		return ""
	}
	s := c.src[vs[0].Start:vs[len(vs)-1].End]
	if strings.Contains(s, "/*") {
		s = stripComments(s)
	}
	return strings.TrimSpace(s)
}

// declaration converts a css-syntax declaration: the name ASCII-lowercased
// unless it is a custom property, the value as source text.
func (c *cssParseCtx) declaration(d *csssyntax.Declaration) Declaration {
	name := d.Name
	// The declaration's own span (name through its last value token) is
	// in c.src even where the value's tokens were re-read from a substring
	// (the unicode-range descriptor).
	val := ""
	full := c.src[d.Start:d.End]
	if i := strings.IndexByte(full, ':'); i >= 0 {
		val = full[i+1:]
		if strings.Contains(val, "/*") {
			val = stripComments(val)
		}
		val = strings.TrimSpace(val)
	}
	if strings.HasPrefix(name, "--") {
		val = strings.TrimSpace(d.OriginalText)
	} else {
		name = strings.ToLower(name)
	}
	return Declaration{Property: name, Value: val, Important: d.Important}
}

// propertyDecls converts a run of style declarations, dropping the ones
// Chrome would reject (validDeclaration) and applying the value rewrites.
func (c *cssParseCtx) propertyDecls(ds []csssyntax.Declaration) []Declaration {
	out := make([]Declaration, 0, len(ds))
	for i := range ds {
		d := c.declaration(&ds[i])
		if d.Value == "" && !strings.HasPrefix(d.Property, "--") {
			continue
		}
		if !validDeclaration(d.Property, d.Value) {
			continue
		}
		d.Value = finishDeclValue(d.Property, d.Value, c.vp())
		out = append(out, d)
	}
	return out
}

// descriptorDecls converts an at-rule's descriptors (no property check).
func (c *cssParseCtx) descriptorDecls(b *csssyntax.Block) []Declaration {
	var out []Declaration
	add := func(ds []csssyntax.Declaration) {
		for i := range ds {
			d := c.declaration(&ds[i])
			d.Value = finishDeclValue(d.Property, d.Value, c.vp())
			out = append(out, d)
		}
	}
	add(b.Decls)
	for _, r := range b.Rules {
		if nd, ok := r.(*csssyntax.NestedDeclarations); ok {
			add(nd.Decls)
		}
	}
	return out
}

// propertyDescriptors lists an at-rule block's declarations in order.
func (c *cssParseCtx) propertyDescriptors(b *csssyntax.Block) []*csssyntax.Declaration {
	var out []*csssyntax.Declaration
	for i := range b.Decls {
		out = append(out, &b.Decls[i])
	}
	for _, r := range b.Rules {
		if nd, ok := r.(*csssyntax.NestedDeclarations); ok {
			for i := range nd.Decls {
				out = append(out, &nd.Decls[i])
			}
		}
	}
	return out
}

// rules adds a list of rules: a stylesheet's, a conditional group rule's
// body or — with parent — the rules nested in a style rule.
func (c *cssParseCtx) rules(rs []csssyntax.Rule, sheet *Stylesheet, layer int, parent *selector.List) {
	for _, r := range rs {
		switch r := r.(type) {
		case *csssyntax.QualifiedRule:
			c.styleRule(r.Prelude, &r.Block, sheet, layer, parent)
		case *csssyntax.NestedDeclarations:
			// Declarations after a nested rule keep their place in the
			// cascade order (css-nesting-1 §3.3): a rule of their own.
			if parent != nil {
				c.addStyleRule(parent, r.Decls, sheet, layer)
			}
		case *csssyntax.AtRule:
			c.atRule(r, sheet, layer, parent)
		}
	}
}

// styleRule adds a style rule and the rules nested in it. The prelude is
// parsed as a <selector-list> — relative to parent for a nested rule
// (css-nesting-1 §2) — and a list with any invalid selector makes the
// whole rule, nested rules included, invalid (selectors-4 §3.9).
func (c *cssParseCtx) styleRule(prelude []csssyntax.ComponentValue, b *csssyntax.Block, sheet *Stylesheet, layer int, parent *selector.List) {
	opt := selector.Options{}
	if parent != nil {
		opt.Nest = &selector.NestParent{List: parent}
	}
	list, err := selector.Parse(c.src, selector.FromSyntax(prelude), opt)
	if err != nil || list == nil || len(list.Items) == 0 {
		return
	}
	c.addStyleRule(list, b.Decls, sheet, layer)
	if len(b.Rules) > 0 {
		c.rules(b.Rules, sheet, layer, list)
	}
}

// addStyleRule adds a rule for list's selectors. The matcher reads them
// as text, '&' resolved to :is(<parent selectors>).
func (c *cssParseCtx) addStyleRule(list *selector.List, ds []csssyntax.Declaration, sheet *Stylesheet, layer int) {
	if len(ds) == 0 {
		return
	}
	rule := Rule{
		Containers:   append([]string(nil), c.containers...),
		Selectors:    parseSelectorList(list.ResolvedString()),
		Declarations: c.propertyDecls(ds),
		Layer:        layer,
		Starting:     c.starting,
	}
	if len(rule.Selectors) > 0 && len(rule.Declarations) > 0 {
		sheet.addRule(rule)
	}
}

// group adds a conditional group rule's body: rules at top level, or —
// inside a style rule — declarations for the parent selectors plus more
// nested rules (css-nesting-1 §3.2).
func (c *cssParseCtx) group(b *csssyntax.Block, sheet *Stylesheet, layer int, parent *selector.List) {
	if b == nil {
		return
	}
	if parent != nil {
		c.addStyleRule(parent, b.Decls, sheet, layer)
	}
	c.rules(b.Rules, sheet, layer, parent)
}

// atRule handles an at-rule: conditional group rules recurse when their
// condition holds, @layer opens (or orders) cascade layers, @font-face,
// @property and @keyframes are collected, the rest is skipped.
func (c *cssParseCtx) atRule(r *csssyntax.AtRule, sheet *Stylesheet, layer int, parents *selector.List) {
	cond := c.text(r.Prelude)
	switch strings.ToLower(r.Name) {
	case "media":
		if r.Block != nil && mediaMatchesSize(strings.ToLower(cond), c.viewportW, c.viewportH) {
			c.group(r.Block, sheet, layer, parents)
		}
	case "supports":
		if r.Block != nil && supportsMatches(cond) {
			c.group(r.Block, sheet, layer, parents)
		}
	case "container":
		if r.Block == nil {
			return
		}
		cond = strings.ToLower(cond)
		if !slices.Contains(sheet.ContainerConditions, cond) {
			sheet.ContainerConditions = append(sheet.ContainerConditions, cond)
		}
		c.containers = append(c.containers, cond)
		c.group(r.Block, sheet, layer, parents)
		c.containers = c.containers[:len(c.containers)-1]
	case "layer":
		if r.Block == nil {
			if parents != nil {
				// Inside a style rule only group rules holding style
				// rules are valid (css-nesting-1 §3.2): a statement
				// @layer there is ignored.
				return
			}
			// `@layer a, b;` fixes the layers' order.
			for _, n := range strings.Split(cond, ",") {
				if n = strings.TrimSpace(n); n != "" {
					c.layerID(n, layer)
				}
			}
			return
		}
		c.group(r.Block, sheet, c.layerID(strings.TrimSpace(cond), layer), parents)
	case "font-face":
		if r.Block != nil {
			var kept []Declaration
			for _, d := range c.descriptorDecls(r.Block) {
				if v, ok := fontFaceDescriptor(d.Property, d.Value); ok {
					d.Value = v
					kept = append(kept, d)
				}
			}
			sheet.FontFaces = append(sheet.FontFaces, kept)
		}
	case "property":
		// css-properties-values-api-1 §3: the prelude is one
		// <custom-property-name>; syntax (a <string>) and inherits are
		// required, initial-value as the syntax demands. An invalid rule
		// registers nothing.
		if r.Block == nil || !isDashedIdent(cond) {
			return
		}
		var syntax, inherits, initial string
		var hasSyntax, hasInitial bool
		for _, ds := range c.propertyDescriptors(r.Block) {
			d := c.declaration(ds)
			switch d.Property {
			case "syntax":
				vs := csssyntax.ParseComponentValues(d.Value)
				hasSyntax = len(vs) == 1 && vs[0].Type == csssyntax.String
				if hasSyntax {
					syntax = vs[0].Value
				}
			case "inherits":
				inherits = strings.ToLower(d.Value)
			case "initial-value":
				initial, hasInitial = d.Value, true
			}
		}
		if !hasSyntax {
			return
		}
		if def, ok := registerPropertyRule(syntax, inherits, initial, hasInitial); ok {
			if sheet.Properties == nil {
				sheet.Properties = map[string]PropertyDef{}
			}
			sheet.Properties[cond] = def
		}
	case "keyframes", "-webkit-keyframes":
		if r.Block == nil {
			return
		}
		if name := strings.Trim(strings.TrimSpace(cond), `"'`); name != "" {
			if sheet.Keyframes == nil {
				sheet.Keyframes = map[string][]keyframe{}
			}
			sheet.Keyframes[name] = c.keyframes(r.Block)
		}
	case "position-try":
		// css-anchor-position-1 §5.3: a named set of inset, margin, size
		// and self-alignment declarations for position-try-fallbacks.
		name := strings.TrimSpace(cond)
		if r.Block == nil || !strings.HasPrefix(name, "--") {
			return
		}
		decls := map[string]string{}
		for _, ds := range c.propertyDescriptors(r.Block) {
			d := c.declaration(ds)
			decls[d.Property] = d.Value
		}
		if sheet.PositionTry == nil {
			sheet.PositionTry = map[string]map[string]string{}
		}
		sheet.PositionTry[name] = decls
	case "starting-style":
		// css-transitions-2 §3.1: its rules style an element's starting
		// style only — the before-change style of an element styled for
		// the first time — so it can transition in.
		if r.Block == nil {
			return
		}
		was := c.starting
		c.starting = true
		sheet.HasStarting = true
		c.group(r.Block, sheet, layer, parents)
		c.starting = was
	default:
		// @scope is not modeled; @import is the
		// host's; @page, @counter-style, … do not style elements here.
	}
}

// keyframes reads an @keyframes body (css-animations-1 §3).
func (c *cssParseCtx) keyframes(b *csssyntax.Block) []keyframe {
	var out []keyframe
	for _, r := range b.Rules {
		q, ok := r.(*csssyntax.QualifiedRule)
		if !ok {
			continue
		}
		decls := map[string]string{}
		for _, d := range c.propertyDecls(q.Decls) {
			decls[d.Property] = d.Value
		}
		for _, s := range strings.Split(c.text(q.Prelude), ",") {
			s = strings.ToLower(strings.TrimSpace(s))
			var off float32
			switch {
			case s == "from":
				off = 0
			case s == "to":
				off = 1
			case strings.HasSuffix(s, "%"):
				f, ok := parseFloat(strings.TrimSuffix(s, "%"))
				if !ok {
					continue
				}
				off = f / 100
			default:
				continue
			}
			out = append(out, keyframe{offset: off, decls: decls})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].offset < out[j].offset })
	return out
}
