// Package svg parses and renders SVG documents.
//
// A document goes through three stages: the XML is parsed into a DOM
// (dom.go) and styled by a CSS cascade (css.go, style.go: presentation
// attributes, <style> sheets, style attributes, inheritance); build.go
// turns the styled DOM into an immutable render tree (use / symbol /
// nested viewports instantiated, shapes as paths, paint servers, clip
// paths, masks and markers resolved); render.go draws the tree through
// internal/vraster, the sparse-strip rasterizer with GPU-shaped layers.
//
// Behavior follows SVG 2 and the CSS specifications it builds on, with
// Chrome as the reference where they leave room;
// tools/svgsuite measures the package against Chrome on the resvg test
// suite (docs/rfc/0011-svg-rebuild.zh.md).
//
//	doc, err := svg.ParseFile("icon.svg")
//	img := doc.Rasterize(48, 48, qui.Color{}) // zero tint keeps colors
//
// Document satisfies qui.VectorSource. svg.Canvas is a separate
// qui.Canvas that records drawing as SVG markup (vector export).
package svg

// Icon is an alias of Document.
type Icon = Document
