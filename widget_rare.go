package qui

// The fields of BaseWidget few widgets set, in a struct a widget allocates
// on its first write to one: an id, size overrides, a tooltip, an
// accessible name, grid and absolute placement. Every widget carried them
// inline — 184 bytes — and a web page is tens of thousands of widgets
// (htmlcss elements) of which under 1% set any. Read through b.rare(),
// write through b.rareMut(); never write through rare() (it hands out a
// shared zero value), and compare before a setter writes a zero, or
// every widget a stylesheet touches allocates the struct to hold one.

type widgetRare struct {
	synthIDs  map[string]NodeID
	id        string
	minSize   Size
	maxSize   Size // zero = unconstrained on that axis
	preferred Size // zero = no override on that axis; non-zero replaces Measure on that axis
	tooltip   string
	// tooltipKey, when set, resolves the tooltip from the catalog each
	// time it is shown (tooltip is the fallback).
	tooltipKey string
	// axName overrides the widget's accessible name (SetAccessibleName).
	axName   string
	grid     GridItem
	absolute AbsolutePosition
}

var zeroWidgetRare widgetRare

func (b *BaseWidget) rare() *widgetRare {
	if b.rarep != nil {
		return b.rarep
	}
	return &zeroWidgetRare
}

func (b *BaseWidget) rareMut() *widgetRare {
	if b.rarep == nil {
		b.rarep = new(widgetRare)
	}
	return b.rarep
}
